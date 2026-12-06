//go:build darwin || linux

package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestJavaLockFixture(t *testing.T) {
	if os.Getenv("MC_PANEL_JAVA_LOCK_FIXTURE") != "1" {
		t.Skip("仅供子进程测试")
	}
	f, e := os.OpenFile("world/session.lock", os.O_CREATE|os.O_RDWR, 0600)
	must(t, e)
	defer f.Close()
	must(t, syscall.FcntlFlock(f.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK, Whence: 0}))
	fmt.Println("ready")
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		if in.Text() == "stop" {
			return
		}
	}
}
func TestManagedJavaWithDisabledStatusAndRealWorldLock(t *testing.T) {
	t.Setenv("MC_PANEL_HOME", t.TempDir())
	t.Setenv("MC_PANEL_JAVA_LOCK_FIXTURE", "1")
	p, _ := testPanel(t)
	exe, e := os.Executable()
	must(t, e)
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	must(t, e)
	reserved := l.Addr().(*net.TCPAddr).Port
	must(t, l.Close())
	put(t, filepath.Join(p.game, "server.properties"), fmt.Sprintf("level-name=world\nserver-port=%d\nenable-status=false\n", reserved))
	put(t, filepath.Join(p.game, ".mc-panel", "launch.json"), encode(t, launchConfig{Edition: "java", Command: []string{exe, "-test.run=^TestJavaLockFixture$"}}))
	g, e := bindGame(p.game)
	must(t, e)
	p.control = g
	must(t, p.power("world", "start-server"))
	t.Cleanup(func() { _ = g.Send("stop") })
	folder := filepath.Join(p.game, "world")
	must(t, waitFor(5*time.Second, "夹具未持有 Java 存档锁", func() (bool, error) { id, e := g.Holder(folder); return validPID(id), e }))
	pid, e := p.runtimePID(folder)
	must(t, e)
	if !validPID(pid) || !g.ownsPID(pid) {
		t.Fatal("无法确认受管进程是世界持有者", pid)
	}
	state, e := p.state(nil)
	must(t, e)
	game := state["game"].(object)
	if game["online"] != true || game["managed"] != true || game["count"] != nil {
		t.Fatal(game)
	}
	must(t, p.power("world", "stop-server"))
	free, e := p.runtimePID(folder)
	must(t, e)
	if free != "" {
		t.Fatal("停止后仍有持有者", free)
	}
}
