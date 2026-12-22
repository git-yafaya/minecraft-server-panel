package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

const crashAlertFile = "crash-alert.id"

type crashRun struct {
	root, dir   *os.Root
	id          string
	reportID    string
	intentional bool
	crashed     bool
	tailWait    bool
	before      map[string]fileMark
	previousLog fileMark
	ready       atomic.Bool
	output      []byte
}

func beginCrashRun(game, id string) (*crashRun, error) {
	if !panelCrashName.MatchString("startup-" + id + ".txt") {
		return nil, invalid("启动标识无效")
	}
	root, err := configRoot(game)
	if err != nil {
		return nil, err
	}
	dir, err := crashDirectory(root, ".mc-panel")
	if err != nil {
		root.Close()
		return nil, err
	}
	run := &crashRun{root: root, dir: dir, id: id, before: map[string]fileMark{}}
	files, err := crashFiles(root, false)
	if err != nil {
		run.close()
		return nil, err
	}
	for _, f := range files {
		run.before[f.ID] = f.mark
	}
	if f, st, err := run.latestLog(); err == nil {
		run.previousLog = mark(st)
		f.Close()
	}
	return run, nil
}

func (r *crashRun) close() {
	r.dir.Close()
	r.root.Close()
}

func (r *crashRun) latestLog() (*os.File, os.FileInfo, error) {
	dir, err := crashDirectory(r.root, "logs")
	if err != nil {
		return nil, nil, err
	}
	defer dir.Close()
	return crashRegular(dir, "latest.log")
}

func (r *crashRun) clearAlert() error {
	err := r.dir.Remove(crashAlertFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (r *crashRun) markReady() {
	if r != nil && r.ready.CompareAndSwap(false, true) {
		if err := r.clearAlert(); err != nil {
			log.Printf("清除上一次崩溃提示：%v", err)
		}
	}
}

var startupDone = regexp.MustCompile(`^Done \([0-9.,]+s\)!(?:\s|$)`)
var bedrockStarted = regexp.MustCompile(`^\[[0-9:. -]+ INFO\]\s+Server started\.?$`)

func startupComplete(raw []byte, cp logCodePage) bool {
	for line := range bytes.SplitSeq(raw, []byte{'\n'}) {
		if !bytes.Contains(line, []byte("Done (")) && !bytes.Contains(line, []byte("Server started")) {
			continue
		}
		text := strings.TrimSpace(stripGameFormatting(cp.decode(line)))
		if bedrockStarted.MatchString(text) {
			return true
		}
		c, ok := splitConsoleLine(text)
		if ok && c.level == "INFO" && (c.thread == "" || c.thread == "Server thread") &&
			(c.from("dedicated.DedicatedServer") || c.from("MinecraftServer")) && startupDone.MatchString(c.message) {
			return true
		}
	}
	return false
}

// stdout/stderr 共用同一个 Writer，os/exec 会串行写入。只保留本次进程的有界尾部。
func (r *crashRun) Write(data []byte) (int, error) {
	previous := len(r.output)
	r.output = append(r.output, data...)
	if !r.ready.Load() {
		begin := max(0, previous-1024)
		window := r.output[begin:]
		if end := bytes.LastIndexByte(window, '\n'); end >= 0 && startupComplete(window[:end], consoleCodePage) {
			r.markReady()
		}
	}
	if len(r.output) > 2*crashEdge {
		_, start := logRuneBounds(r.output, len(r.output)-crashEdge)
		n := copy(r.output, r.output[start:])
		r.output = r.output[:n]
	}
	return len(data), nil
}

// 包装脚本有时将游戏输出直接重定向至 latest.log。只采用本次启动后新增的字节。
func (r *crashRun) currentLog() ([]byte, error) {
	f, st, err := r.latestLog()
	if errors.Is(err, fs.ErrInvalid) || errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	now := mark(st)
	if now == r.previousLog {
		return nil, nil
	}
	start := max(int64(0), st.Size()-crashEdge)
	if now.inode == r.previousLog.inode && now.size > r.previousLog.size {
		start = max(start, r.previousLog.size)
	}
	if start > 0 {
		_, start, err = fileRuneBounds(f, start)
		if err != nil {
			return nil, err
		}
	}
	return io.ReadAll(io.NewSectionReader(f, start, st.Size()-start))
}

func lastCrashLines(data []byte, cp logCodePage) string {
	data = bytes.TrimSuffix(data, []byte{'\n'})
	start := len(data)
	for range 80 {
		start = bytes.LastIndexByte(data[:start], '\n')
		if start < 0 {
			break
		}
	}
	return cp.decode(data[start+1:])
}

type crashStopIntent struct {
	direct        bool
	conditionalAt time.Time
}

func (s *crashStopIntent) sent(cmd string, g *localGame) {
	if cmd == g.stopCommand || g.edition == "java" && cmd == "minecraft:stop" {
		s.direct = true
	} else if cmd == emptyStopCommand {
		s.conditionalAt = time.Now()
	}
}

func (s crashStopIntent) conditionalExit(code int, err error, output []byte, cp logCodePage) bool {
	if s.conditionalAt.IsZero() || time.Since(s.conditionalAt) > 120*time.Second {
		return false
	}
	if code == 0 && err == nil {
		return true
	}
	return stopEchoed(output, cp, false)
}

// 游戏执行 stop 时的回执。游戏内管理员发出的会写成「[名字: Stopping the server]」，崩溃收尾只有「Stopping server」。
func stopEchoed(output []byte, cp logCodePage, byPlayer bool) bool {
	for raw := range bytes.SplitSeq(output, []byte{'\n'}) {
		line, ok := splitConsoleLine(strings.TrimSpace(stripGameFormatting(cp.decode(raw))))
		if !ok || line.level != "INFO" || line.thread != "" && line.thread != "Server thread" || !line.from("MinecraftServer") {
			continue
		}
		message := line.message
		if byPlayer && strings.HasPrefix(message, "[") && strings.HasSuffix(message, "]") {
			_, message, _ = strings.Cut(message[1:len(message)-1], ": ")
		}
		if message == "Stopping the server" || message == "正在停止服务器" {
			return true
		}
	}
	return false
}

// 原版和 Fabric 的游戏线程崩溃后，JVM 仍以退出码 0 结束，只能从本次新生成的报告认出来。
func (r *crashRun) crashedQuietly() bool {
	if !r.ready.Load() || stopEchoed(r.output, consoleCodePage, true) {
		return false
	}
	gameLog, err := r.currentLog()
	if err != nil {
		log.Printf("读取本次游戏日志：%v", err)
	}
	return !stopEchoed(gameLog, fileCodePage, true)
}

func (r *crashRun) finish(code int, stop crashStopIntent, exitErr error) error {
	if r == nil {
		return nil
	}
	if stop.direct || stop.conditionalExit(code, exitErr, r.output, consoleCodePage) {
		r.intentional = true
		return r.clearAlert()
	}
	if !stop.conditionalAt.IsZero() {
		// 包装脚本可能只把游戏线程的停服回执写入 latest.log。
		gameLog, err := r.currentLog()
		if err != nil {
			log.Printf("读取空服停服回执：%v", err)
		}
		if stop.conditionalExit(code, exitErr, gameLog, fileCodePage) {
			r.intentional = true
			return r.clearAlert()
		}
	}
	files, err := crashFiles(r.root, false)
	if err != nil {
		return err
	}
	id := ""
	for _, f := range files {
		if old, existed := r.before[f.ID]; !existed || old != f.mark {
			id = f.ID
			break
		}
	}
	nativeReport := id != ""
	tail, cp := r.output, consoleCodePage
	if !r.ready.Load() || id == "" && len(tail) == 0 {
		gameLog, err := r.currentLog()
		if err != nil {
			log.Printf("读取本次游戏日志：%v", err)
		}
		if !r.ready.Load() && (startupComplete(gameLog, fileCodePage) || startupComplete(tail, consoleCodePage)) {
			r.markReady()
		}
		if len(bytes.TrimSpace(tail)) == 0 {
			tail, cp = gameLog, fileCodePage
		}
	}
	if id == "" {
		if r.ready.Load() && code == 0 && exitErr == nil {
			return r.clearAlert()
		}
		kind, description := "startup", "启动完成前进程已退出"
		if r.ready.Load() {
			kind, description = "exit", "运行中的服务端异常退出"
		} else if r.tailWait {
			description = pausedLauncherReason
		}
		exit := fmt.Sprintf("退出码 %d", code)
		if code < 0 && exitErr != nil {
			exit = "未取得退出码，" + exitErr.Error()
		}
		name := kind + "-" + r.id + ".txt"
		text := "Description: " + description + "（" + exit + "）\n本次退出未生成新的 Minecraft 或 JVM 崩溃报告。\n\n"
		if len(tail) == 0 {
			text += "本次启动没有记录到日志输出。\n"
		} else {
			text += "本次日志末尾（最多 80 行）：\n" + lastCrashLines(tail, cp) + "\n"
		}
		if err = replaceConfigFile(r.dir, name, nil, []byte(text), true); err != nil {
			return err
		}
		id = kind + "/" + name
	}
	r.reportID = id
	if nativeReport && code == 0 && exitErr == nil {
		r.crashed = r.crashedQuietly()
	}
	old, err := readConfigFile(r.dir, crashAlertFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return replaceConfigFile(r.dir, crashAlertFile, old, []byte(id), true)
}

func (p *panel) latestCrashAlert() *crashReport {
	root, err := configRoot(p.game)
	if err != nil {
		return nil
	}
	defer root.Close()
	dir, err := crashDirectory(root, ".mc-panel")
	if err != nil {
		return nil
	}
	defer dir.Close()
	f, st, err := crashRegular(dir, crashAlertFile)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st.Size() > 512 {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(f, 513))
	if err != nil {
		return nil
	}
	row, _, _, err := readCrash(root, string(b), true)
	if err != nil {
		return nil
	}
	return &row
}
