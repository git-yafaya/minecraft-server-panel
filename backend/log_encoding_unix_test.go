//go:build darwin || linux

package main

import (
	"os/exec"
	"testing"
)

func TestUnixConsoleKeepsUTF8(t *testing.T) {
	const text = "say 你好🙂\n"
	for _, cp := range []logCodePage{consoleCodePage, fileCodePage} {
		if got := cp.decode([]byte(text + "\xff\n")); got != text+"�\n" {
			t.Fatalf("日志解码 = %q", got)
		}
	}
	g := &localGame{edition: "java", software: "Paper"}
	if encode := g.consoleInputEncoder(exec.Command("java", "-jar", "fixture.jar")); encode != nil {
		t.Fatal("Unix 控制台应直接写入 UTF-8")
	}
}
