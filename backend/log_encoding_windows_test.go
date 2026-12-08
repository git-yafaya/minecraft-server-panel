package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWindowsLogCodePagesAndCommandBytes(t *testing.T) {
	const legacy = "\xc4\xe3\xba\xc3"
	const mixed = "UTF-8 中文🙂\r\n" + legacy + "\n"
	if got := logCodePage(936).decode([]byte(mixed)); got != "UTF-8 中文🙂\r\n你好\n" {
		t.Fatal(got)
	}
	if got := logCodePage(437).decode([]byte{0x80, 0, 0x82}); got != "Ç\x00é" {
		t.Fatal(got)
	}
	got, err := logCodePage(936).encodeCommand("say 你好\n")
	if err != nil || got != "say "+legacy+"\n" {
		t.Fatalf("%x %v", got, err)
	}
	if _, err := logCodePage(1252).encodeCommand("say 你好\n"); err == nil {
		t.Fatal("无法表示的字符被替换后发送")
	}
}

func TestWindowsPaperPipeProbeCachedPerLaunch(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "java.exe")
	exe, err := os.Executable()
	must(t, err)
	// Windows 不允许删除运行中程序的硬链接，复制一份才能让 TempDir 清理成功。
	data, err := os.ReadFile(exe)
	must(t, err)
	must(t, os.WriteFile(bin, data, 0700))
	journal := filepath.Join(root, "args")
	t.Setenv("MC_PANEL_TEST_CHARSET_PROBE", journal)
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	for _, key := range []string{"JDK_JAVA_OPTIONS", "JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS"} {
		t.Setenv(key, "")
	}
	game := exec.Command(bin, "-Dfile.encoding=GBK", "-jar", "must-not-run.jar")
	game.Dir = root
	g := &localGame{root: root, edition: "java", software: "Paper"}
	encode := g.consoleInputEncoder(game)
	if encode == nil {
		t.Fatal("未识别直接启动的 Paper Java 入口")
	}
	_, err = encode("list\n")
	must(t, err)
	if _, err = os.Stat(journal); !os.IsNotExist(err) {
		t.Fatal("ASCII 指令触发了属性探针", err)
	}
	for range 2 {
		got, err := encode("say 你好\n")
		must(t, err)
		if got != "say \xc4\xe3\xba\xc3\n" {
			t.Fatalf("%x", got)
		}
	}
	if args := read(t, journal); args != "-Dfile.encoding=GBK -XshowSettings:properties -version\n" {
		t.Fatal(args)
	}
	g.software = ""
	if g.consoleInputEncoder(game) != nil {
		t.Fatal("原版管道不应使用 Paper 编码")
	}
}
