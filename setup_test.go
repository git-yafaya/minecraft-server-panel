package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupRemembersChosenEntry(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"first.jar", "second.jar"} {
		put(t, filepath.Join(root, name), "fixture")
	}
	var out bytes.Buffer
	file := filepath.Join(root, ".mc-panel", "launch.json")
	if _, err := setupGame(root, strings.NewReader("99\n"), &out); err == nil || exists(file) {
		t.Fatal("无效选择写入了配置", err)
	}
	g, err := setupGame(root, strings.NewReader("2\n3\nend\n"), &out)
	must(t, err)
	if g.entry != "second.jar" || g.edition != "custom" || g.stopCommand != "end" {
		t.Fatal(g.entry, g.edition, g.stopCommand)
	}
	before, err := os.ReadFile(file)
	must(t, err)
	g, err = setupGame(root, strings.NewReader("1\n"), &out)
	must(t, err)
	if g.entry != "second.jar" || string(before) != read(t, file) {
		t.Fatal("重新接入覆盖了已有选择")
	}
}
