package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// 脚本带起的子进程不理会停服指令，用来模拟卡死的服务端。
func stuckServer(t *testing.T) (*panel, *localGame) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX 脚本夹具")
	}
	t.Setenv("MC_PANEL_HOME", t.TempDir())
	root := t.TempDir()
	put(t, filepath.Join(root, "start.sh"), "echo up >> starts.txt\n(trap '' TERM; while :; do sleep 0.2; echo tick > alive.txt; done) &\nwait\n")
	put(t, filepath.Join(root, ".mc-panel", "launch.json"), encode(t, launchConfig{Edition: "custom", Command: []string{"/bin/sh", "start.sh"}}))
	g, err := bindGame(root)
	must(t, err)
	db, err := openHistory(filepath.Join(t.TempDir(), "history.db"))
	must(t, err)
	t.Cleanup(func() { db.Close() })
	p := newPanel(g.root, db, 0, g)
	must(t, p.loadCrashRestart())
	t.Cleanup(func() { _ = g.Kill() })
	return p, g
}

func TestForceStopKillsWholeTreeAndLetsRestartContinue(t *testing.T) {
	p, g := stuckServer(t)
	ctx := context.Background()
	if err := p.forceStop(); err == nil || checkInput(err) != 400 {
		t.Fatal("停服时没有可结束的进程", err)
	}
	must(t, p.power("world", "start-server"))
	alive := filepath.Join(p.game, "alive.txt")
	must(t, waitFor(5*time.Second, "子进程没有运行", func() (bool, error) { return exists(alive), nil }))

	_, _, err := p.action(ctx, object{"action": "restart-server", "current": "world"})
	must(t, err)
	time.Sleep(300 * time.Millisecond)
	if !p.busy() {
		t.Fatal("卡住的重启应仍在等停服", p.getProgress())
	}
	first, err := g.managed("")
	must(t, err)
	_, _, err = p.action(ctx, object{"action": "force-stop-server", "current": "world"})
	must(t, err)
	must(t, waitFor(10*time.Second, "重启没有继续", func() (bool, error) { return !p.busy(), nil }))
	second, err := g.managed("")
	must(t, err)
	if second.PID <= 0 || second.LaunchID == first.LaunchID || strings.Count(read(t, filepath.Join(p.game, "starts.txt")), "up") != 2 {
		t.Fatal(first, second, p.getProgress())
	}

	must(t, p.forceStop())
	must(t, os.Remove(alive))
	time.Sleep(600 * time.Millisecond)
	if exists(alive) {
		t.Fatal("脚本带起的子进程还在运行")
	}
	must(t, waitFor(3*time.Second, "没有退出回执", func() (bool, error) {
		exit, err := p.restarts.readExit()
		return exit.LaunchID == second.LaunchID, err
	}))
	must(t, p.crashRestartTick(ctx, time.Now()))
	if p.crashRestartStatus(time.Now())["id"] != nil {
		t.Fatal("强制结束不应触发崩溃重启")
	}
}

func TestClosingPanelStopsWaitingForStuckServer(t *testing.T) {
	p, _ := stuckServer(t)
	must(t, p.power("world", "start-server"))
	done := make(chan error, 1)
	go func() { done <- p.power("world", "restart-server") }()
	time.Sleep(200 * time.Millisecond)
	p.closing.Store(true)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("没有停下就报成功")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("退出面板仍在等停服")
	}
}

// 正常停服不出现强制结束；等久了才标记，停下后随即撤掉。
func TestSlowStopIsFlaggedOnlyWhileWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &panel{}
		var stopped atomic.Bool
		done := make(chan error, 1)
		go func() { done <- p.waitStopped(func() (bool, error) { return stopped.Load(), nil }) }()
		time.Sleep(stopPatience - 2*time.Second)
		synctest.Wait()
		if p.stopStalled.Load() {
			t.Fatal("刚开始等就提示强制结束")
		}
		time.Sleep(4 * time.Second)
		synctest.Wait()
		if !p.stopStalled.Load() || !strings.Contains(p.getProgress(), "还没停下来") {
			t.Fatal("等久了没有标记", p.getProgress())
		}
		stopped.Store(true)
		if err := <-done; err != nil || p.stopStalled.Load() {
			t.Fatal("停下后仍标记为卡住", err)
		}
	})
}

func TestConsoleLogSurvivesWriteFailures(t *testing.T) {
	dir := t.TempDir()
	c, err := openConsoleLog(dir)
	must(t, err)
	write := func(text string) {
		t.Helper()
		if n, err := c.Write([]byte(text)); n != len(text) || err != nil {
			t.Fatal("日志故障不应中断游戏输出", n, err)
		}
	}
	write("one\n")
	must(t, c.file.Close()) // 句柄失效等同于磁盘写入失败。
	write("lost\n")
	c.file = nil
	write("two\n")
	if text := read(t, c.path); text != "one\ntwo\n" {
		t.Fatal(text)
	}
	// 目标名被目录占用时轮转失败，日志继续写在原文件。
	must(t, os.MkdirAll(filepath.Join(c.path+".1", "x"), 0700))
	c.size = consoleLogLimit
	write("three\n")
	if text := read(t, c.path); text != "one\ntwo\nthree\n" {
		t.Fatal(text)
	}
	must(t, os.RemoveAll(c.path+".1"))
	c.size = consoleLogLimit
	write("four\n")
	if read(t, c.path) != "four\n" || read(t, c.path+".1") != "one\ntwo\nthree\n" {
		t.Fatal("恢复后没有轮转")
	}
	must(t, c.Close())
}
