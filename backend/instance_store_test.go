package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

func TestStoreImportsMatchingBinding(t *testing.T) {
	home := filepath.Join(t.TempDir(), "面板 #1%")
	t.Setenv("MC_PANEL_HOME", home)
	dir := filepath.Join(t.TempDir(), "服务端")
	db, backups := filepath.Join(home, "旧记录.db"), filepath.Join(home, "历史恢复点")
	file := fmt.Sprintf("%x.json", sha256.Sum256([]byte(dir)))
	put(t, filepath.Join(home, "servers", file), encode(t, object{"game": dir, "database": db, "backups": backups}))
	put(t, filepath.Join(home, "servers", fmt.Sprintf("%064x.json", 0)), encode(t, object{"game": dir + "2", "database": db, "backups": backups}))
	current := "当前服务端"
	switch runtime.GOOS {
	case "linux":
		current = "current"
	case "windows":
		current = "current.txt"
	}
	put(t, filepath.Join(home, current), dir+"\n")
	s, err := openInstanceStore("", 8765)
	must(t, err)
	defer s.close()
	if s.current() != dir || len(s.recent()) != 0 {
		t.Fatal(s.current(), s.recent())
	}
	if d, b := s.paths(dir); d != db || b != backups {
		t.Fatal(d, b)
	}
	other := dir + "2"
	if d, b := s.paths(other); d != filepath.Join(other, ".mc-panel", "performance.sqlite3") || b != filepath.Join(other, ".mc-panel", "存档恢复点") {
		t.Fatal(d, b)
	}
	another, err := openInstanceStore(home, 8766)
	must(t, err)
	defer another.close()
	if another.current() != "" {
		t.Fatal("a new port reused the old global suggestion")
	}
}

func TestStoreConcurrentPorts(t *testing.T) {
	if home := os.Getenv("MC_TEST_INSTANCE_STORE"); home != "" {
		port, err := strconv.Atoi(os.Getenv("MC_TEST_INSTANCE_PORT"))
		must(t, err)
		s, err := openInstanceStore(home, port)
		must(t, err)
		defer s.close()
		for i := range 5 {
			dir := filepath.Join(home, fmt.Sprintf("%d-%d", port, i))
			db, backups := s.paths(dir)
			must(t, s.remember(dir, fmt.Sprintf("服务器 %d", i), db, backups))
		}
		return
	}
	home := t.TempDir()
	var workers []*exec.Cmd
	for _, port := range []string{"8765", "8766"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestStoreConcurrentPorts$")
		cmd.Env = append(os.Environ(), "MC_TEST_INSTANCE_STORE="+home, "MC_TEST_INSTANCE_PORT="+port)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		must(t, cmd.Start())
		workers = append(workers, cmd)
	}
	for _, cmd := range workers {
		must(t, cmd.Wait())
	}
	for _, port := range []int{8765, 8766} {
		s, err := openInstanceStore(home, port)
		must(t, err)
		dir := filepath.Join(home, fmt.Sprintf("%d-4", port))
		if s.current() != dir || len(s.recent()) != 10 {
			t.Fatalf("port %d: %q, %d recent", port, s.current(), len(s.recent()))
		}
		must(t, s.close())
	}
}
