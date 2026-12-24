package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func skipHeldRename(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不能给正在读取的日志改名")
	}
}

func TestFollowLogAcrossMidnightRotation(t *testing.T) {
	skipHeldRename(t)
	path := filepath.Join(t.TempDir(), "logs", "latest.log")
	put(t, path, "昨天早些时候\n")
	f, err := followLog(path)
	must(t, err)
	defer func() { f.Close() }()
	var got []string
	visit := func(line string) { got = append(got, line) }
	must(t, addLine(path, "23:59"))
	must(t, f.lines(visit))
	must(t, addLine(path, "换文件前最后一行"))
	must(t, os.Rename(path, filepath.Join(filepath.Dir(path), "old.log")))
	must(t, f.lines(visit))
	put(t, path, "00:00\n")
	must(t, f.lines(visit))
	must(t, addLine(path, "00:01"))
	must(t, f.lines(visit))
	if !slices.Equal(got, []string{"23:59", "换文件前最后一行", "00:00", "00:01"}) {
		t.Fatal(got)
	}
}

func TestBackupConfirmedInLogOpenedAtMidnight(t *testing.T) {
	skipHeldRename(t)
	p, g := testPanel(t)
	g.online = true
	g.onSend = func(command string) error {
		if command == "save-all flush" {
			must(t, os.Rename(p.logPath(), filepath.Join(p.game, "logs", "yesterday.log")))
			put(t, p.logPath(), savedLine+"\n")
		}
		return nil
	}
	must(t, p.backup("world"))
}
