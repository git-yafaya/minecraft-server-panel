package main

import (
	"bufio"
	"bytes"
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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

type gameStatus struct {
	Online       bool
	Count, Limit int
	Names        []string
	Version      string
}
type gameControl interface {
	Status() gameStatus
	Holder(string) (string, error)
	Session() (bool, error)
	Launch(string) error
	Send(string) error
}
type macGame struct{ mu sync.Mutex }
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
	body := []byte{0, 0xff, 5, byte(len(host))}
	body = append(body, host...)
	body = binary.BigEndian.AppendUint16(body, uint16(port))
	body = append(body, 1)
	packet := append([]byte{byte(len(body))}, body...)
	packet = append(packet, 1, 0)
	if _, e = conn.Write(packet); e != nil {
		return data, 0, e
	}
	r := bufio.NewReader(conn)
	length, e := varint(r)
	if e != nil || length <= 0 || length > 1<<20 {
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
	var desc any
	if e = json.Unmarshal(data.Description, &desc); e != nil {
		return data, 0, e
	}
	text, _ := json.Marshal(desc)
	if !strings.Contains(string(text), "新生异土") {
		return data, 0, errors.New("入口未返回新生异土的服名")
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
		return data, 0, errors.New("游戏服 Ping 回包异常")
	}
	if _, e = io.ReadFull(r, response); e != nil {
		return data, 0, e
	}
	if !bytes.Equal(response, challenge[1:]) {
		return data, 0, errors.New("游戏服 Ping 回包异常")
	}
	return data, math.Round(float64(time.Since(start).Microseconds())/100) / 10, nil
}
func (g *macGame) Status() gameStatus {
	reply, _, e := queryGame("127.0.0.1:25565", false)
	if e != nil || reply.Players == nil {
		return gameStatus{Names: []string{}}
	}
	names := []string{}
	for _, row := range reply.Players.Sample {
		names = append(names, row.Name)
	}
	return gameStatus{true, reply.Players.Online, reply.Players.Max, names, reply.Version.Name}
}
func (g *macGame) Holder(folder string) (string, error) {
	lock := filepath.Join(folder, "session.lock")
	if _, err := os.Stat(lock); os.IsNotExist(err) {
		return "", nil
	}
	out, e := run("", 4*time.Second, "/usr/sbin/lsof", "-t", lock)
	var ex *exec.ExitError
	if errors.As(e, &ex) && ex.ExitCode() == 1 && len(ex.Stderr) == 0 {
		return "", nil
	}
	return strings.TrimSpace(out), e
}

var screenSession = regexp.MustCompile(`\d+\.tno-mc\s`)

func (g *macGame) Session() (bool, error) {
	out, e := run("", 4*time.Second, "/usr/bin/screen", "-ls")
	if screenSession.MatchString(out) {
		return true, nil
	}
	var ex *exec.ExitError
	if errors.As(e, &ex) && ex.ExitCode() == 1 {
		return false, nil
	}
	return false, e
}
func (g *macGame) Launch(game string) error {
	_, e := run(game, 10*time.Second, "/usr/bin/screen", "-dmS", "tno-mc", filepath.Join(game, "启动服务器.command"))
	return e
}
func (g *macGame) Send(command string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.Status().Online {
		return errors.New("游戏服未响应，命令未发送")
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
	_, e = run("", 3*time.Second, "/usr/bin/screen", "-S", "tno-mc", "-p", "0", "-X", "eval", "readreg Z "+f.Name(), "paste Z", "register Z ''")
	if e != nil {
		return wrap("游戏控制台会话 tno-mc 不可用", e)
	}
	return nil
}
func consoleCommand(body object) (string, error) {
	action := str(body["action"])
	if action == "op" || action == "deop" {
		name := str(body["name"])
		if !playerName.MatchString(name) {
			return "", invalid("请输入有效的玩家昵称（最多 16 个字符）")
		}
		return action + " " + name, nil
	}
	cmd, ok := body["command"].(string)
	if action != "command" || !ok {
		return "", invalid("未知操作")
	}
	for _, c := range cmd {
		if unicode.In(c, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return "", invalid("每次只能发送一行命令")
		}
	}
	cmd = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(cmd), "/"))
	if cmd == "" || len(cmd) > 2048 {
		return "", invalid("命令为空或超过 2048 字节")
	}
	return cmd, nil
}

type routeProbe struct {
	mu     sync.Mutex
	addr   string
	at     time.Time
	result object
}

func (r *routeProbe) check(force bool) object {
	requested := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	ttl := time.Minute
	if force {
		ttl = time.Second
	}
	if r.result != nil && requested.Sub(r.at) < ttl {
		return r.result
	}
	_, ms, e := queryGame(r.addr, true)
	value := object{"online": e == nil, "checked": time.Now().UnixMilli()}
	if e == nil {
		value["ms"] = ms
	} else {
		var ne net.Error
		switch {
		case errors.As(e, &ne) && ne.Timeout():
			value["error"] = "连接或回包超时"
		case errors.As(e, &ne):
			value["error"] = "无法连接入口"
		default:
			value["error"] = e.Error()
		}
	}
	r.at = time.Now()
	r.result = value
	return value
}

type linkSample struct {
	MS    *int    `json:"ms"`
	Route *string `json:"route"`
}

var localPeer = regexp.MustCompile(`^n127\.0\.0\.1:(\d+)->127\.0\.0\.1:25565$`)

func relayOwners(sockets string) map[int]string {
	owners := map[int]string{}
	pid := ""
	for line := range strings.SplitSeq(sockets, "\n") {
		if strings.HasPrefix(line, "p") {
			pid = line[1:]
			continue
		}
		m := localPeer.FindStringSubmatch(line)
		if len(m) > 0 && validPID(pid) {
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
func relayPorts() map[int]string {
	out, _ := run("", time.Second, "/usr/sbin/lsof", "-nP", "-a", "-c", "frpc", "-iTCP:25565", "-sTCP:ESTABLISHED", "-Fpn")
	owners := relayOwners(out)
	routes := map[int]string{}
	if len(owners) == 0 {
		return routes
	}
	pids := []string{}
	for _, pid := range owners {
		pids = append(pids, pid)
	}
	slices.Sort(pids)
	out, _ = run("", time.Second, "/bin/ps", "-ww", "-p", strings.Join(slices.Compact(pids), ","), "-o", "pid=,comm=")
	home, _ := os.UserHomeDir()
	for line := range strings.SplitSeq(out, "\n") {
		pid, path, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		path = strings.TrimSpace(path)
		city := ""
		if path == filepath.Join(home, "Library/Application Support/frp-mc/frpc") {
			city = "成都"
		} else if strings.HasSuffix(path, "/SakuraLauncher.app/Contents/MacOS/natfrp-service.app/Contents/MacOS/frpc") {
			city = "枣庄"
		}
		if city != "" {
			for port, p := range owners {
				if p == pid {
					routes[port] = city
				}
			}
		}
	}
	return routes
}
func (p *panel) freshNetwork() (int64, map[string]linkSample, []string) {
	p.networkMu.Lock()
	defer p.networkMu.Unlock()
	path := filepath.Join(p.game, "local/panel-player-network.json")
	st, e := os.Stat(path)
	if e != nil || time.Since(st.ModTime()) < 0 || time.Since(st.ModTime()) >= 15*time.Second {
		return 0, nil, nil
	}
	stamp := st.ModTime().UnixNano()
	if stamp == p.networkStamp {
		return stamp / 1e6, p.network, p.networkNames
	}
	var rows []object
	t, e := stableJSON(path, 0, &rows)
	if e != nil || rows == nil {
		return 0, nil, nil
	}
	ports := map[int]string{}
	if len(rows) > 0 {
		ports = relayPorts()
	}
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
		if port, ok := integer(row["port"]); ok {
			if city, yes := ports[port]; yes {
				sample.Route = &city
			}
		}
		if _, present := players[name]; !present {
			names = append(names, name)
		}
		players[name] = sample
	}
	p.network, p.networkStamp, p.networkNames = players, t.UnixNano(), names
	return t.UnixMilli(), players, names
}
func (p *panel) resident(folder string) *float64 {
	p.rssMu.Lock()
	defer p.rssMu.Unlock()
	if folder == p.rssFolder && time.Since(p.rssAt) < 5*time.Second {
		return p.rss
	}
	p.rssFolder, p.rssAt, p.rss = folder, time.Now(), nil
	pid, e := p.control.Holder(folder)
	if e != nil || !validPID(pid) {
		return nil
	}
	out, e := run("", 2*time.Second, "/bin/ps", "-p", pid, "-o", "rss=,comm=")
	if e != nil {
		return nil
	}
	size, path, ok := strings.Cut(strings.TrimSpace(out), " ")
	if !ok || filepath.Base(strings.TrimSpace(path)) != "java" {
		return nil
	}
	kb, e := strconv.Atoi(size)
	if e == nil && kb >= 0 {
		v := float64(kb) / 1024
		p.rss = &v
	}
	return p.rss
}
func (p *panel) runtimePID(folder string) (string, error) {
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
		return pid, nil
	}
	if online || session || pid != "" {
		return "", fmt.Errorf("游戏服正在启动或停止，请等状态稳定后再操作")
	}
	return "", nil
}
