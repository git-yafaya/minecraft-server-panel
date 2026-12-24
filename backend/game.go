package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
)

type gameStatus struct {
	Online, Managed, PlayersKnown bool
	AwaitingReady                 bool
	StartFailure                  string
	StartedAt                     int64
	LastInactiveAtMS              int64
	Count, Limit                  int
	Names                         []string
	Version                       string
	PublicName                    string
	CountSource                   string
}

func (s gameStatus) availability(active bool) string {
	switch {
	case s.Online:
		return "online"
	case s.StartFailure != "":
		return "startup-failed"
	case !active:
		return "offline"
	case s.AwaitingReady:
		return "starting"
	default:
		return "unresponsive"
	}
}

type gameControl interface {
	Status() gameStatus
	Holder(string) (string, error)
	Session() (bool, error)
	Launch(string) error
	Send(string) error
}
type gameEndpoint struct {
	address string
	query   bool
}

type localGame struct {
	activeEndpoint atomic.Pointer[gameEndpoint]
	bedrockMu      sync.Mutex
	tryRakNet      bool
	worldProbe     struct {
		sync.Mutex
		path    string
		checked time.Time
		reason  string
	}
	mu                                                               sync.Mutex
	root, address, configPath, edition, entry, stopCommand, software string
	args                                                             []string
	query                                                            bool
	panelHome                                                        string
	launchOverride                                                   bool
}
type statusReply struct {
	Players *struct {
		Online int `json:"online"`
		Max    int `json:"max"`
		Sample []struct {
			Name string `json:"name"`
		} `json:"sample"`
	} `json:"players"`
	Version struct {
		Name string `json:"name"`
	} `json:"version"`
	Description json.RawMessage `json:"description"`
}

func varint(r io.ByteReader) (int, error) {
	var value uint32
	for shift := 0; shift < 35; shift += 7 {
		b, e := r.ReadByte()
		if e != nil {
			return 0, e
		}
		value |= uint32(b&127) << shift
		if b&128 == 0 {
			return int(value), nil
		}
	}
	return 0, errors.New("状态包格式异常")
}
func statusHandshake(host string, port uint16) []byte {
	body := binary.AppendUvarint([]byte{0, 0xff, 5}, uint64(len(host)))
	body = append(body, host...)
	body = binary.BigEndian.AppendUint16(body, port)
	body = append(body, 1)
	packet := binary.AppendUvarint(nil, uint64(len(body)))
	packet = append(packet, body...)
	return append(packet, 1, 0)
}

func queryGame(address string, ping bool) (statusReply, float64, error) {
	var data statusReply
	host, rawPort, e := net.SplitHostPort(address)
	if e != nil {
		return data, 0, e
	}
	port, e := strconv.ParseUint(rawPort, 10, 16)
	if e != nil {
		return data, 0, e
	}
	timeout := 1500 * time.Millisecond
	if ping {
		timeout = 4 * time.Second
	}
	conn, e := net.DialTimeout("tcp", address, timeout)
	if e != nil {
		return data, 0, e
	}
	defer conn.Close()
	if e = conn.SetDeadline(time.Now().Add(timeout)); e != nil {
		return data, 0, e
	}
	if _, e = conn.Write(statusHandshake(host, uint16(port))); e != nil {
		return data, 0, e
	}
	r := bufio.NewReader(conn)
	length, e := varint(r)
	if e != nil {
		return data, 0, e
	}
	if length <= 0 || length > 1<<20 {
		return data, 0, errors.New("状态包大小异常")
	}
	raw := make([]byte, length)
	if _, e = io.ReadFull(r, raw); e != nil {
		return data, 0, e
	}
	frame := bytes.NewReader(raw)
	kind, e := varint(frame)
	if e != nil || kind != 0 {
		return data, 0, errors.New("无效状态响应")
	}
	size, e := varint(frame)
	if e != nil || size != frame.Len() {
		return data, 0, errors.New("无效的状态数据长度")
	}
	if e = json.Unmarshal(raw[len(raw)-size:], &data); e != nil {
		return data, 0, e
	}
	if !ping {
		return data, 0, nil
	}
	challenge := make([]byte, 10)
	challenge[0], challenge[1] = 9, 1
	if _, e = rand.Read(challenge[2:]); e != nil {
		return data, 0, e
	}
	start := time.Now()
	if _, e = conn.Write(challenge); e != nil {
		return data, 0, e
	}
	length, e = varint(r)
	response := make([]byte, 9)
	if e != nil || length != 9 {
		return data, 0, errors.New("服务端 Ping 回包异常")
	}
	if _, e = io.ReadFull(r, response); e != nil {
		return data, 0, e
	}
	if !bytes.Equal(response, challenge[1:]) {
		return data, 0, errors.New("服务端 Ping 回包异常")
	}
	return data, math.Round(float64(time.Since(start).Microseconds())/100) / 10, nil
}
func (g *localGame) currentHolder() (string, error) {
	settings, err := (&panel{game: g.root}).settings()
	if err != nil || !localWorldName(settings["name"]) {
		return "", err
	}
	return g.Holder(filepath.Join(g.root, settings["name"]))
}
func (g *localGame) worldPID() string { pid, _ := g.currentHolder(); return pid }
func (g *localGame) endpoint() gameEndpoint {
	if ep := g.activeEndpoint.Load(); ep != nil {
		return *ep
	}
	return gameEndpoint{g.address, g.query}
}

func (g *localGame) loadConfiguredEndpoint() error {
	if g.edition != "java" && g.edition != "bedrock" {
		return nil
	}
	props, err := (&panel{game: g.root, control: g}).serverProperties()
	if err != nil {
		return err
	}
	address, err := configuredGameAddress(props, g.edition)
	if err != nil {
		return err
	}
	query := g.edition == "java" && g.hasJavaServerFiles() && !strings.EqualFold(props["enable-status"], "false")
	g.activeEndpoint.Store(&gameEndpoint{address, query})
	return nil
}

func (p *panel) runtimeGamePort() string {
	if g, ok := p.control.(*localGame); ok {
		_, port, _ := net.SplitHostPort(g.endpoint().address)
		return port
	}
	return p.gamePort
}

func (g *localGame) Status() gameStatus {
	status := gameStatus{Names: []string{}}
	r, err := g.managed("")
	if err != nil {
		return status
	}
	status.Managed = r.PID > 0
	status.StartedAt = r.StartedAt
	status.AwaitingReady = r.AwaitingReady
	status.StartFailure = r.StartFailure
	if status.StartFailure != "" {
		return status
	}
	if !status.Managed {
		if g.edition != "java" {
			return status
		}
		pid := g.worldPID()
		if !validPID(pid) {
			return status
		}
		id, _ := g.screenID()
		status.Managed = processBelongs(pid, id)
		if !status.Managed && !g.listens(pid) {
			return status
		}
	}
	if g.edition == "bedrock" && status.Managed {
		if pong, ok := g.bedrockStatus(); ok {
			g.confirmReady(r)
			pong.StartedAt = status.StartedAt
			return pong
		}
	}
	ep := g.endpoint()
	if !ep.query {
		status.Online = status.Managed
		return status
	}
	reply, _, err := queryGame(ep.address, false)
	if err != nil || reply.Players == nil && reply.Version.Name == "" && len(reply.Description) == 0 {
		return status
	}
	status.Online = true
	g.confirmReady(r)
	status.Version, status.PublicName = reply.Version.Name, statusName(reply.Description)
	if reply.Players != nil {
		status.PlayersKnown = true
		status.CountSource = "Java 状态协议"
		status.Count, status.Limit = reply.Players.Online, reply.Players.Max
		for _, row := range reply.Players.Sample {
			status.Names = append(status.Names, row.Name)
		}
	}
	return status
}

// 入口重定向游戏日志时，真实状态协议回包也能确认本次启动完成。
func (g *localGame) confirmReady(r supervisorReply) {
	if r.AwaitingReady {
		_, _ = g.supervisorCall(supervisorRequest{ReadyID: r.LaunchID})
	}
}
func (g *localGame) listens(pid string) bool {
	_, port, _ := net.SplitHostPort(g.endpoint().address)
	if runtime.GOOS == "darwin" {
		out, err := run("", 2*time.Second, "/usr/sbin/lsof", "-nP", "-a", "-p", pid, "-iTCP:"+port, "-sTCP:LISTEN", "-t")
		return err == nil && strings.TrimSpace(out) == pid
	}
	// 外部启动的服务只有在能确认监听进程属于该存档时才报告在线。
	if runtime.GOOS == "linux" {
		fds, err := os.ReadDir(filepath.Join("/proc", pid, "fd"))
		if err != nil {
			return false
		}
		socket := map[string]bool{}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join("/proc", pid, "fd", fd.Name()))
			if err != nil {
				continue
			}
			if inode, ok := strings.CutPrefix(target, "socket:["); ok {
				socket[strings.TrimSuffix(inode, "]")] = true
			}
		}
		n, _ := strconv.Atoi(port)
		for _, family := range []string{"tcp", "tcp6"} {
			data, err := os.ReadFile(filepath.Join("/proc", pid, "net", family))
			if err != nil {
				continue
			}
			for line := range strings.SplitSeq(string(data), "\n") {
				f := strings.Fields(line)
				if len(f) > 9 && f[3] == "0A" && strings.HasSuffix(f[1], fmt.Sprintf(":%04X", n)) && socket[f[9]] {
					return true
				}
			}
		}
	} else if runtime.GOOS == "windows" {
		out, err := run("", 2*time.Second, "netstat.exe", "-ano", "-p", "tcp")
		if err != nil {
			return false
		}
		for line := range strings.SplitSeq(out, "\n") {
			f := strings.Fields(line)
			if len(f) != 5 || f[0] != "TCP" || f[4] != pid {
				continue
			}
			_, local, _ := net.SplitHostPort(f[1])
			_, remote, _ := net.SplitHostPort(f[2])
			if local == port && remote == "0" {
				return true
			}
		}
	}
	return false
}
func (g *localGame) Holder(folder string) (string, error) {
	if g.edition != "java" {
		r, err := g.managed("")
		if r.PID > 0 {
			return strconv.Itoa(r.PID), err
		}
		return "", err
	}
	if filepath.Dir(folder) != g.root || !localWorldName(filepath.Base(folder)) {
		return "", nil
	}
	return javaLockOwner(filepath.Join(folder, "session.lock"))
}
func (g *localGame) ownsPID(pid string) bool {
	r, err := g.managed("")
	if err != nil {
		return false
	}
	if r.PID > 0 {
		return processBelongs(pid, strconv.Itoa(r.PID))
	}
	id, err := g.screenID()
	return err == nil && processBelongs(pid, id)
}

var screenSession = regexp.MustCompile(`(?m)^\s*(\d+)\.tno-mc\s+\((?:At|De)tached\)`)

func screenIDs() ([]string, error) {
	out, e := run("", 4*time.Second, "/usr/bin/screen", "-ls")
	var ex *exec.ExitError
	if e != nil && !(errors.As(e, &ex) && ex.ExitCode() == 1) {
		return nil, e
	}
	var ids []string
	for _, m := range screenSession.FindAllStringSubmatch(out, -1) {
		ids = append(ids, m[1])
	}
	return ids, nil
}
func (g *localGame) screenID() (string, error) {
	if runtime.GOOS != "darwin" || g.edition != "java" {
		return "", nil
	}
	ids, err := screenIDs()
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	for _, id := range ids {
		out, err := run("", 2*time.Second, "/usr/sbin/lsof", "-a", "-p", id, "-d", "cwd", "-Fn")
		if err != nil {
			return "", fmt.Errorf("无法核对游戏控制台目录：%w", err)
		}
		for line := range strings.SplitSeq(out, "\n") {
			if line == "n"+g.root {
				return id, nil
			}
		}
	}
	return "", nil
}
func (g *localGame) Session() (bool, error) {
	r, err := g.managed("")
	if errors.Is(err, errSupervisorTransition) {
		return true, nil
	}
	if err != nil || r.PID > 0 {
		return r.PID > 0, err
	}
	id, err := g.screenID()
	return id != "", err
}
func (g *localGame) Launch(game string) error {
	_, err := g.launch(game)
	return err
}
func (g *localGame) launch(game string) (string, error) {
	if game != g.root {
		return "", invalid("服务端根目录已变化")
	}
	live, err := g.Session()
	if err != nil {
		return "", err
	}
	if live {
		return "", errors.New("当前服务端已有控制台会话")
	}
	if err = g.loadConfiguredEndpoint(); err != nil {
		return "", err
	}
	if err = g.checkBeforeLaunch(); err != nil {
		return "", err
	}
	if _, err = g.preflightJava(context.Background()); err != nil {
		return "", err
	}
	return g.launchSupervisor()
}
func (g *localGame) Send(command string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, err := consoleCommand(object{"action": "command", "command": command}); err != nil {
		return err
	}
	r, err := g.managed(command)
	if err != nil {
		return err
	}
	if r.PID > 0 {
		return nil
	}
	id, e := g.screenID()
	if e != nil {
		return e
	}
	if id == "" || !processBelongs(g.worldPID(), id) {
		return errors.New("当前服务端没有可核对归属的控制台，请先用原方式正常停服，再从面板开服")
	}
	f, e := os.CreateTemp("/tmp", "mc-command-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.WriteString(command + "\r")
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	_, e = run("", 3*time.Second, "/usr/bin/screen", "-S", id+".tno-mc", "-p", "0", "-X", "eval", "readreg Z "+f.Name(), "paste Z", "register Z ''")
	if e != nil {
		return wrap("当前服务端的 screen 控制台不可用", e)
	}
	return nil
}
func hasAncestor(tree, pid, ancestor string) bool {
	parents := map[string]string{}
	for line := range strings.SplitSeq(tree, "\n") {
		if fields := strings.Fields(line); len(fields) == 2 {
			parents[fields[0]] = fields[1]
		}
	}
	for steps := 0; pid != "" && steps < len(parents); steps++ {
		pid = parents[pid]
		if pid == ancestor && pid != "" {
			return true
		}
	}
	return false
}
func consoleCommand(body object) (string, error) {
	action := str(body["action"])
	if action == "op" || action == "deop" {
		name := str(body["name"])
		if !playerName.MatchString(name) {
			return "", invalid("请输入有效的玩家名（最多 16 个字符）")
		}
		return action + " " + name, nil
	}
	cmd, ok := body["command"].(string)
	if action != "command" || !ok {
		return "", invalid("未知操作")
	}
	for _, c := range cmd {
		if unicode.In(c, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return "", invalid("每次只能发送一行指令")
		}
	}
	cmd = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(cmd), "/"))
	if cmd == "" || len(cmd) > 2048 {
		return "", invalid("指令为空或超过 2048 字节")
	}
	return cmd, nil
}

type routeProbe struct {
	mu     sync.Mutex
	addr   string
	name   string
	at     time.Time
	result object
}

func (r *routeProbe) check(force bool, expectedName string) object {
	requested := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	ttl := time.Minute
	if force {
		ttl = time.Second
	}
	if r.result != nil && r.name == expectedName && requested.Sub(r.at) < ttl {
		return r.result
	}
	reply, ms, e := queryGame(r.addr, true)
	identityMismatch := false
	if e == nil {
		name := statusName(reply.Description)
		switch {
		case expectedName == "":
			e = errors.New("未读到本机公告中的服名，请检查服务器公告。")
		case name == "":
			e = errors.New("未读到入口公告中的服名，请核对联机地址和服务器公告。")
		case name != expectedName:
			identityMismatch = true
			e = errors.New("入口公告中的服名与本机不符，请核对联机地址和端口。")
		}
	}
	value := object{"online": e == nil, "checked": time.Now().UnixMilli()}
	if identityMismatch {
		value["identityMismatch"] = true
	}
	if e == nil {
		value["ms"] = ms
	} else {
		var ne net.Error
		switch {
		case errors.Is(e, io.EOF), errors.Is(e, io.ErrUnexpectedEOF), errors.Is(e, syscall.ECONNRESET):
			value["error"] = "连接已关闭，未收到完整的服务端回包"
		case errors.As(e, &ne) && ne.Timeout():
			value["error"] = "连接或回包超时"
		case errors.As(e, &ne):
			value["error"] = "无法连接入口"
		default:
			value["error"] = e.Error()
		}
	}
	r.at = time.Now()
	r.name = expectedName
	r.result = value
	return value
}

type linkSample struct {
	MS    *int    `json:"ms"`
	Route *string `json:"route"`
}

var localPeer = regexp.MustCompile(`^n(?:127\.0\.0\.1|\[::1\]):(\d+)->(?:127\.0\.0\.1|\[::1\]):(\d+)$`)

func relayOwners(sockets, gamePort string) map[int]string {
	owners := map[int]string{}
	pid := ""
	for line := range strings.SplitSeq(sockets, "\n") {
		if strings.HasPrefix(line, "p") {
			pid = line[1:]
			continue
		}
		m := localPeer.FindStringSubmatch(line)
		if len(m) > 0 && m[2] == gamePort && validPID(pid) {
			port, _ := strconv.Atoi(m[1])
			owners[port] = pid
		}
	}
	return owners
}
func validPID(pid string) bool {
	n, e := strconv.Atoi(pid)
	return e == nil && n > 0 && strconv.Itoa(n) == pid
}
func (p *panel) freshNetwork() (int64, map[string]linkSample, []string) {
	p.networkMu.Lock()
	defer p.networkMu.Unlock()
	f, e := adapterFile(p.game, "local/panel-player-network.json")
	if e != nil {
		return 0, nil, nil
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || time.Since(st.ModTime()) < 0 || time.Since(st.ModTime()) >= 15*time.Second {
		return 0, nil, nil
	}
	stamp := st.ModTime().UnixNano()
	settings, configErr := p.entrySettings()
	if configErr != nil {
		settings.Revision = -1
	}
	if stamp == p.networkStamp && settings.Revision == p.networkRevision {
		return stamp / 1e6, p.network, p.networkNames
	}
	var rows []object
	t, e := stableJSONFile(f, 0, &rows)
	if e != nil || rows == nil {
		return 0, nil, nil
	}
	labels := settings.relayNames()
	var ports map[int]string
	players := map[string]linkSample{}
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		name, ok := row["name"].(string)
		if !ok {
			return 0, nil, nil
		}
		sample := linkSample{}
		if n, ok := integer(row["ms"]); ok && n > 0 && n <= math.MaxInt32 {
			sample.MS = &n
		}
		if port, ok := integer(row["port"]); ok && len(labels) > 0 {
			if ports == nil {
				ports = p.localRelays(true).ports
			}
			if name := labels[ports[port]]; name != "" {
				sample.Route = &name
			}
		}
		if _, present := players[name]; !present {
			names = append(names, name)
		}
		players[name] = sample
	}
	p.network, p.networkStamp, p.networkNames, p.networkRevision = players, t.UnixNano(), names, settings.Revision
	return t.UnixMilli(), players, names
}
func (p *panel) resident(folder string) *float64 {
	p.rssMu.Lock()
	defer p.rssMu.Unlock()
	if folder == p.rssFolder && time.Since(p.rssAt) < 5*time.Second {
		return p.rss
	}
	p.rssFolder, p.rssAt, p.rss = folder, time.Now(), nil
	var pid string
	if g, ok := p.control.(*localGame); ok {
		r, _ := g.managed("")
		if r.PID > 0 {
			shell := false
			switch strings.ToLower(filepath.Ext(g.entry)) {
			case ".sh", ".command", ".cmd", ".bat", ".ps1":
				shell = true
			}
			switch strings.TrimSuffix(strings.ToLower(g.entry), ".exe") {
			case "sh", "bash", "zsh", "cmd", "pwsh", "powershell", "env":
				shell = true
			}
			if !shell {
				pid = strconv.Itoa(r.PID)
			}
		}
	}
	// 有可确认的世界锁时计量游戏进程本身，包装脚本的常驻内存可能很小。
	if p.serverEdition() == "java" && (runtime.GOOS != "windows" || pid == "") {
		if holder, e := p.control.Holder(folder); e == nil && validPID(holder) {
			pid = holder
		}
	}
	if validPID(pid) {
		p.rss = processRSS(pid)
	}
	return p.rss
}

var errServerSettling = errors.New("服务端正在开服或停服，请稍后重试")

func (p *panel) runtimePID(folder string) (string, error) {
	if _, real := p.control.(*localGame); real && runtime.GOOS == "windows" {
		st, err := os.Lstat(filepath.Join(folder, "session.lock"))
		if err != nil || !st.Mode().IsRegular() || st.Size() == 8 {
			return "", errors.New("无法核对当前存档的 Java 存档锁")
		}
	}
	pid, e := p.control.Holder(folder)
	if e != nil {
		return "", e
	}
	session, e := p.control.Session()
	if e != nil {
		return "", e
	}
	online := p.control.Status().Online
	if online && session && validPID(pid) {
		if g, ok := p.control.(*localGame); ok && !g.ownsPID(pid) {
			return "", errors.New("无法核对存档占用进程的归属")
		}
		return pid, nil
	}
	if online || session || pid != "" {
		return "", errServerSettling
	}
	if g, ok := p.control.(*localGame); ok {
		if err := g.checkGamePort(); err != nil {
			return "", err
		}
	}
	return "", nil
}
