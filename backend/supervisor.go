package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// 每个系统用户独立保存控制口令。可共享的游戏目录只留实例锁和控制台输出。
func supervisorPath(root string) (string, error) {
	dir := os.Getenv("MC_PANEL_HOME")
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, "MC Server Panel")
	}
	key := root
	if runtime.GOOS == "windows" {
		key = strings.ToLower(root)
	}
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(dir, "runtime", hex.EncodeToString(sum[:])+".json"), nil
}

var errSupervisorTransition = errors.New("面板暂时无法控制服务端，请稍后重试。")

type supervisorRecord struct {
	Port  int
	Token string
}
type supervisorRequest struct {
	Token, Root, Command, ReadyID, CommandLaunchID string
	Kill                                           bool `json:",omitempty"`
}
type supervisorReply struct {
	PID             int
	StartedAt       int64
	LaunchID, Error string
	AwaitingReady   bool
	StartFailure    string
	Killed          bool `json:",omitempty"`
}

func (g *localGame) managed(command string) (supervisorReply, error) {
	return g.supervisorCall(supervisorRequest{Command: command})
}

func (g *localGame) supervisorCall(req supervisorRequest) (supervisorReply, error) {
	var reply supervisorReply
	path, err := supervisorPath(g.root)
	if err != nil {
		return reply, err
	}
	var record supervisorRecord
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return reply, nil
	}
	if err != nil {
		return reply, err
	}
	// 残留记录的端口可能已被复用，先检查对应实例仍持有监管锁。
	lock, err := os.OpenFile(filepath.Join(g.root, ".mc-panel", "supervisor.lock"), os.O_RDWR, 0)
	if os.IsNotExist(err) {
		return reply, nil
	}
	if err != nil {
		return reply, err
	}
	free, err := tryFileLock(lock)
	closeErr := lock.Close()
	if err != nil {
		return reply, err
	}
	if closeErr != nil {
		return reply, closeErr
	}
	if free {
		return reply, nil
	}
	raw, err = protectControlRecord(raw, false)
	if err == nil {
		err = json.Unmarshal(raw, &record)
	}
	if err != nil {
		return reply, fmt.Errorf("读取本机进程监管信息：%w", err)
	}
	if record.Port < 1 || record.Port > 65535 || len(record.Token) != 32 {
		return reply, errors.New("本机进程监管信息无效")
	}
	conn, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(record.Port)), time.Second)
	if err != nil {
		return reply, errSupervisorTransition
	}
	defer conn.Close()
	if err = conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return reply, err
	}
	req.Token, req.Root = record.Token, g.root
	err = json.NewEncoder(conn).Encode(req)
	if err == nil {
		err = json.NewDecoder(io.LimitReader(conn, 4096)).Decode(&reply)
	}
	if err != nil {
		// 停服后监管器可能恰在状态探测期间关闭连接，下次探测以进程锁为准。
		if req.Command == "" && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)) {
			return reply, errSupervisorTransition
		}
		return reply, err
	}
	if reply.Error != "" {
		return reply, errors.New(reply.Error)
	}
	if reply.PID <= 0 || reply.LaunchID == "" {
		return reply, errors.New("进程监管器返回了无效状态")
	}
	return reply, nil
}

// 强制结束整棵进程树。旧版面板启动的监管器不认识这个请求，会照常回复状态。
func (g *localGame) Kill() error {
	live, err := g.managed("")
	if err != nil {
		return err
	}
	if live.PID <= 0 {
		return invalid("当前服务端不是由面板启动的，或已经停服")
	}
	reply, err := g.supervisorCall(supervisorRequest{Kill: true, CommandLaunchID: live.LaunchID})
	if err != nil {
		return err
	}
	if !reply.Killed {
		return errors.New("这次开服用的是旧版面板，不支持强制结束，请在系统里结束 Java 进程")
	}
	return waitFor(15*time.Second, "已要求系统结束进程，但还没有确认退出，请稍后刷新", func() (bool, error) {
		now, err := g.managed("")
		if errors.Is(err, errSupervisorTransition) {
			return false, nil
		}
		// 正在等停服的重启可能已经开了下一次。
		return now.LaunchID != live.LaunchID, err
	})
}

func (g *localGame) checkBeforeLaunch() error {
	if g.edition == "java" {
		pid, err := g.currentHolder()
		if err != nil {
			return err
		}
		if pid != "" {
			return errors.New("其他程序正在运行当前存档，请先在原控制台停服后再开服")
		}
	}
	return g.checkGamePort()
}
func (g *localGame) checkGamePort() error {
	return availableGamePort(g.edition, g.endpoint().address)
}

func availableGamePort(edition, address string) error {
	if address == "" {
		return nil
	}
	var listener io.Closer
	var err error
	if edition == "bedrock" {
		listener, err = net.ListenPacket("udp", address)
	} else {
		listener, err = net.Listen("tcp", address)
	}
	if err != nil {
		return fmt.Errorf("本地监听地址 %s 无法绑定，请检查是否已有服务：%w", address, err)
	}
	return listener.Close()
}

func (g *localGame) launchSupervisor() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	id, err := uniqueID()
	if err != nil {
		return "", err
	}
	logDir := filepath.Join(g.root, ".mc-panel")
	if err = os.MkdirAll(logDir, 0700); err != nil {
		return "", err
	}
	logFile, err := os.OpenFile(filepath.Join(logDir, "supervisor.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer logFile.Close()
	cmd := exec.Command(executable, "-supervise", g.root, g.configPath, id)
	cmd.Dir = g.root
	if override := os.Getenv("MC_PANEL_HOME"); override != "" {
		dir, err := filepath.Abs(override)
		if err != nil {
			return "", err
		}
		cmd.Env = append(os.Environ(), "MC_PANEL_HOME="+dir)
	}
	if g.panelHome != "" {
		cmd.Env = append(cmd.Environ(), "MC_PANEL_JAVA_STORE_DIR="+g.panelHome)
	}
	cmd.Stdout, cmd.Stderr = logFile, logFile
	detachSupervisor(cmd)
	if err = cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			if report := (&panel{game: g.root}).latestCrashAlert(); report != nil && report.ID == "startup/startup-"+id+".txt" {
				return id, errors.New(report.Summary)
			}
			if err == nil {
				err = errors.New("服务端入口已退出")
			}
			return id, fmt.Errorf("启动失败，请查看 .mc-panel/supervisor.log 或 console.log：%w", err)
		case <-timeout.C:
			return id, errors.New("尚未收到进程监管器启动确认，请查看 .mc-panel/supervisor.log")
		case <-ticker.C:
			r, err := g.managed("")
			if err == nil && r.LaunchID == id {
				return id, nil
			}
		}
	}
}

func supervise(root, configPath, id string) error {
	g, err := bindGameConfig(root, configPath)
	if err != nil {
		return err
	}
	g.panelHome = os.Getenv("MC_PANEL_JAVA_STORE_DIR")
	dir := filepath.Join(root, ".mc-panel")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "supervisor.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	ok, err := tryFileLock(lock)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("这份服务端已有受管进程")
	}
	if err = g.checkBeforeLaunch(); err != nil {
		return err
	}
	path, err := supervisorPath(root)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	token, err := uniqueID()
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer l.Close()
	output, err := openConsoleLog(dir)
	if err != nil {
		return err
	}
	defer output.Close()
	java, err := g.preflightJava(context.Background())
	if err != nil {
		return err
	}
	cmd, err := g.javaServerCommand(java)
	if err != nil {
		return err
	}
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = output, output
	crashes, captureErr := beginCrashRun(root, id)
	if captureErr != nil {
		log.Printf("初始化本次崩溃记录：%v", captureErr)
	} else {
		defer crashes.close()
		combined := io.MultiWriter(output, crashes)
		cmd.Stdout, cmd.Stderr = combined, combined
	}
	waits := g.waitsForKey()
	if crashes != nil {
		crashes.tailWait = waits
	}
	var prompt *launcherPrompt
	if waits {
		if prompt = windowsPausePrompt(); prompt != nil {
			cmd.Stdout = io.MultiWriter(cmd.Stdout, prompt)
			cmd.Stderr = cmd.Stdout
		}
	}
	if isBedrockBinary(g.entry) && runtime.GOOS == "linux" {
		path := root
		if prior := os.Getenv("LD_LIBRARY_PATH"); prior != "" {
			path += string(os.PathListSeparator) + prior
		}
		cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+path)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer stdin.Close()
	data, _ := json.Marshal(supervisorRecord{l.Addr().(*net.TCPAddr).Port, token})
	data, err = protectControlRecord(data, true)
	if err != nil {
		return err
	}
	if err = atomicWrite(path, data); err != nil {
		return err
	}
	defer os.Remove(path)
	// 新的启动接管此标识后，旧进程的退出回执不能再触发重启。
	if err = os.Remove(path + ".exit"); err != nil && !os.IsNotExist(err) {
		return err
	}
	cmd.WaitDelay = 3 * time.Second
	groupServerProcess(cmd)
	if err = cmd.Start(); err != nil {
		return errors.Join(fmt.Errorf("执行启动入口：%w", err), crashes.finish(-1, crashStopIntent{}, err))
	}
	startedAt := time.Now().Unix()
	var exitErr error
	var exitedAt time.Time
	done := make(chan struct{})
	go func() {
		exitErr = cmd.Wait()
		exitedAt = time.Now()
		close(done)
		l.Close()
	}()
	var writing sync.Mutex
	var stalled atomic.Bool
	var watch sync.WaitGroup
	if input, ok := stdin.(*os.File); ok && waits {
		watch.Add(1)
		go func() {
			defer watch.Done()
			releaseWaitingLauncher(cmd.Process.Pid, input, &writing, done, prompt, &stalled, 2*time.Second, 4*time.Second)
		}()
	}
	encodeInput := g.consoleInputEncoder(cmd)
	var stopIntent crashStopIntent
	var handles sync.WaitGroup
	handle := func(conn net.Conn) {
		defer handles.Done()
		defer conn.Close()
		if conn.SetDeadline(time.Now().Add(3*time.Second)) != nil {
			return
		}
		var req supervisorRequest
		if json.NewDecoder(io.LimitReader(conn, 32768)).Decode(&req) != nil || subtle.ConstantTimeCompare([]byte(req.Token), []byte(token)) != 1 || req.Root != root {
			return
		}
		if req.ReadyID == id {
			crashes.markReady()
		}
		reply := supervisorReply{PID: cmd.Process.Pid, LaunchID: id, StartedAt: startedAt, AwaitingReady: crashes != nil && !crashes.ready.Load()}
		if stalled.Load() && (crashes == nil || !crashes.ready.Load()) {
			reply.AwaitingReady, reply.StartFailure = false, waitingLauncherReason
		}
		if req.Kill {
			err := errors.New("游戏进程已切换，没有强制结束")
			if req.CommandLaunchID == id {
				writing.Lock()
				// 先记下是主动结束，退出后才不会当成崩溃再开服。
				stopIntent.direct = true
				err = killServerProcess(cmd)
				writing.Unlock()
			}
			if reply.Killed = err == nil; err != nil {
				reply.Error = err.Error()
			}
		} else if req.Command != "" {
			line, err := consoleCommand(object{"action": "command", "command": req.Command})
			if req.CommandLaunchID != "" && req.CommandLaunchID != id {
				err = errors.New("游戏进程已切换，本次指令已取消")
			}
			if err == nil {
				writing.Lock()
				if f, ok := stdin.(*os.File); ok {
					_ = f.SetWriteDeadline(time.Now().Add(2 * time.Second))
				}
				input := line + "\n"
				if encodeInput != nil {
					input, err = encodeInput(input)
				}
				if err == nil {
					_, err = io.WriteString(stdin, input)
				}
				if err == nil {
					stopIntent.sent(line, g)
				}
				// Forge 的 Windows 批处理常在 Java 正常退出后执行 pause。
				if ext := strings.ToLower(filepath.Ext(g.args[0])); err == nil && line == g.stopCommand && (ext == ".cmd" || ext == ".bat") {
					_ = stdin.Close()
				}
				writing.Unlock()
			}
			if err != nil {
				reply.Error = err.Error()
			}
		}
		_ = json.NewEncoder(conn).Encode(reply)
	}
	for {
		conn, err := l.Accept()
		if err != nil {
			break
		}
		handles.Add(1)
		go handle(conn)
	}
	handles.Wait()
	<-done
	watch.Wait()
	return errors.Join(exitErr, recordManagedExit(path, id, exitedAt, crashes, cmd.ProcessState.ExitCode(), stopIntent, exitErr))
}

// Java 原生日志由游戏轮转。控制台用于原生服务和早期开服诊断，每个实例保留两段。
type consoleLog struct {
	file   *os.File
	size   int64
	path   string
	failed bool
}

const consoleLogLimit = 8 << 20

func openConsoleLog(dir string) (*consoleLog, error) {
	c := &consoleLog{path: filepath.Join(dir, "console.log")}
	return c, c.open()
}

func (c *consoleLog) open() error {
	f, err := os.OpenFile(c.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	c.file, c.size = f, st.Size()
	return nil
}

func (c *consoleLog) Close() error {
	if c.file == nil {
		return nil
	}
	return c.file.Close()
}

// 写不进日志只丢这一段。把错误交给 os/exec 会让它不再接收游戏输出，磁盘腾出空间后控制台也不会恢复。
func (c *consoleLog) Write(data []byte) (int, error) {
	err := c.append(data)
	if err != nil && !c.failed {
		log.Printf("控制台日志暂时写不进去：%v", err)
	}
	c.failed = err != nil
	return len(data), nil
}

func (c *consoleLog) append(data []byte) error {
	if c.file != nil && c.size >= consoleLogLimit {
		c.file.Close()
		c.file = nil
		if err := os.Rename(c.path, c.path+".1"); err != nil {
			// 轮转不了就接着写原文件，再写满一段后重试。
			log.Printf("轮转控制台日志：%v", err)
			if err = c.open(); err != nil {
				return err
			}
			c.size = 0
		}
	}
	if c.file == nil {
		if err := c.open(); err != nil {
			return err
		}
	}
	n, err := c.file.Write(data)
	c.size += int64(n)
	return err
}
