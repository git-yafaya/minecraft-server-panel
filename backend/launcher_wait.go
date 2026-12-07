package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const pausedLauncherReason = "启动脚本已退出，服务端未完成启动。请在概览点「查看原因」查看本次启动日志，再到「设置 → 服务端资料 → Java」核对运行环境。"
const waitingLauncherReason = "启动脚本仍在等待输入，尚未检测到运行中的 Java。请查看 .mc-panel/console.log 末尾的输出，并在「设置 → 服务端资料 → Java」核对运行环境。"

var launcherInputCommand = regexp.MustCompile(`\b(read|pause|choice|set[ \t]+/p)\b`)

// 启动脚本可能先读取用户配置，只自动应答唯一、明确位于末尾的交互命令。
func (g *localGame) waitsForKey() bool {
	if g.edition != "java" {
		return false
	}
	p := &panel{game: g.root, control: g}
	script := p.launchScriptText()
	entry := strings.ToLower(filepath.Base(p.launchScriptName()))
	delegated := false
	tailWait := false
	for line := range strings.SplitSeq(script, "\n") {
		line = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "@")))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "::") {
			continue
		}
		fields := strings.Fields(line)
		command, _, _ := strings.Cut(fields[0], ">")
		switch command {
		case "rem", "endlocal", "exit", "fi", ")":
			continue
		case "goto":
			if len(fields) == 2 && fields[1] == ":eof" {
				continue
			}
		case ".", "source", "eval":
			return false
		case "call":
			if len(fields) < 2 {
				return false
			}
			target := strings.TrimPrefix(strings.Trim(fields[1], `"`), "./")
			if exe := filepath.Base(target); exe != "java" && exe != "java.exe" {
				// launchScriptText 只展开一层明确调用的本目录标准入口。
				if delegated || entry == "run.bat" || entry == "run.cmd" || entry == "run.sh" || (target != "run.bat" && target != "run.cmd") {
					return false
				}
				delegated = true
			}
		}
		// 同一个入口还有交互配置时，无法仅由读取 stdin 断定当前已到末尾。
		if tailWait {
			return false
		}
		tailWait = !strings.ContainsAny(line, "<&|;") && (command == "pause" || command == "read" ||
			command == "set" && len(fields) > 1 && fields[1] == "/p")
		if !tailWait && launcherInputCommand.MatchString(line) {
			return false
		}
	}
	return tailWait
}

// cmd 的按键提示没有换行，而且随 Windows 显示语言和代码页改变。
type launcherPrompt struct {
	text, tail []byte
	printed    atomic.Bool
}

func (p *launcherPrompt) Write(data []byte) (int, error) {
	limit := len(p.text) + 16
	end := data[max(0, len(data)-limit):]
	keep := min(len(p.tail), limit-len(end))
	copy(p.tail, p.tail[len(p.tail)-keep:])
	p.tail = append(p.tail[:keep], end...)
	p.printed.Store(bytes.HasSuffix(bytes.TrimSpace(p.tail), p.text))
	return len(data), nil
}

func launcherShell(name string) bool {
	switch strings.ToLower(filepath.Base(name)) {
	case "cmd.exe", "sh", "bash", "dash", "zsh", "ksh", "conhost.exe", "openconsole.exe":
		return true
	}
	return false
}

// 任何非 shell 进程（包括已 exec 为 Java 的入口）、探测失败或不完整的进程树都保留输入。
func onlyLauncherShells(pid int, lookup func(int) (string, []int)) bool {
	root := pid
	seen := map[int]bool{}
	pending := []int{pid}
	for len(pending) > 0 {
		i := len(pending) - 1
		pid, pending = pending[i], pending[:i]
		if seen[pid] {
			return false
		}
		seen[pid] = true
		name, children := lookup(pid)
		if !launcherShell(name) {
			return false
		}
		if base := strings.ToLower(filepath.Base(name)); pid != root && base != "conhost.exe" && base != "openconsole.exe" {
			// 子 shell 可能在读取安装参数；只有当前入口及 Windows 控制台宿主可以应答。
			return false
		}
		pending = append(pending, children...)
	}
	return true
}

func releaseWaitingLauncher(pid int, stdin *os.File, writing *sync.Mutex, done <-chan struct{}, prompt *launcherPrompt, stalled *atomic.Bool, interval, grace time.Duration) bool {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var waitingSince time.Time
	released := false
	sent := false
	for {
		select {
		case <-done:
			return released
		case now := <-ticker.C:
			writing.Lock()
			if !launcherWaitingForInput(pid, stdin, prompt != nil && prompt.printed.Load()) {
				waitingSince = time.Time{}
				sent = false
				stalled.Store(false)
			} else if waitingSince.IsZero() {
				waitingSince = now
			} else if !sent && now.Sub(waitingSince) >= grace {
				// 和按一次回车相同，保留控制台供后续命令使用。
				_ = stdin.SetWriteDeadline(time.Now().Add(time.Second))
				_, err := stdin.WriteString("\n")
				sent = err == nil
				released = released || sent
				stalled.Store(err != nil)
			} else if sent && now.Sub(waitingSince) >= 2*grace {
				stalled.Store(true)
			}
			writing.Unlock()
		}
	}
}
