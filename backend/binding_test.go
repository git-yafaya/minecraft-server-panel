package main

import (
	"archive/zip"
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestBindInitializedServer(t *testing.T) {
	p, _ := testPanel(t)
	if _, err := bindGame(p.game); err == nil {
		t.Fatal("接收了没有启动入口的目录")
	}
	jar := filepath.Join(p.game, "server.jar")
	put(t, jar, "")
	g, err := bindGame(p.game)
	must(t, err)
	args := []string{"java", "@user_jvm_args.txt", "-jar", jar, "nogui"}
	if runtime.GOOS != "windows" {
		args = append([]string{"/usr/bin/env"}, args...)
	}
	if !slices.Equal(g.args, args) {
		t.Fatal(g.args)
	}
	script := "run.sh"
	if runtime.GOOS == "windows" {
		script = "run.bat"
	}
	script = filepath.Join(p.game, script)
	put(t, script, "exit 0")
	must(t, os.Chmod(script, 0755))
	g, err = bindGame(p.game)
	must(t, err)
	if !slices.Equal(g.args, []string{script, "nogui"}) {
		t.Fatal(g.args)
	}
	props := filepath.Join(p.game, "server.properties")
	original := read(t, props)
	put(t, props, original+"server-port=35566\nserver-ip=0.0.0.0\n")
	g, err = bindGame(p.game)
	must(t, err)
	if g.address != "127.0.0.1:35566" || !g.query {
		t.Fatal(g)
	}
	for _, invalid := range []string{"server-port=99999", "server-ip=203.0.113.123"} {
		put(t, props, original+invalid+"\n")
		if _, err := bindGame(p.game); err == nil {
			t.Fatal(invalid)
		}
	}
	put(t, props, "enable-status=false\nlevel-name=Fresh World\n")
	g, err = bindGame(p.game)
	must(t, err)
	p.control = g
	if g.query || p.compatibility().Capabilities.Worlds {
		t.Fatal("尚未生成的世界错误启用了查询或存档操作")
	}
	const tree = " 21 11\n 33 21\n 11 1\n 99 1"
	if !hasAncestor(tree, "33", "11") || hasAncestor(tree, "99", "11") || hasAncestor(tree, "", "11") {
		t.Fatal("控制台归属判断错误")
	}
}

func TestRecognizeJarAndSplitWorlds(t *testing.T) {
	for _, variant := range []struct{ main, edition, stop string }{
		{"com.velocitypowered.proxy.Velocity", "custom", "shutdown"}, {"net.md_5.bungee.Bootstrap", "custom", "end"}, {"cn.nukkit.Nukkit", "bedrock", "stop"},
	} {
		root := t.TempDir()
		f, e := os.Create(filepath.Join(root, "my server.jar"))
		must(t, e)
		z := zip.NewWriter(f)
		manifest, e := z.Create("META-INF/MANIFEST.MF")
		must(t, e)
		_, e = fmt.Fprintln(manifest, "Main-Class: "+variant.main)
		must(t, e)
		must(t, z.Close())
		must(t, f.Close())
		g, e := bindGame(root)
		must(t, e)
		if g.edition != variant.edition || g.stopCommand != variant.stop || slices.Contains(g.args, "nogui") {
			t.Fatal(g)
		}
		put(t, filepath.Join(root, "other.jar"), "")
		if _, e = bindGame(root); e == nil {
			t.Fatal("歧义 JAR 被自动运行")
		}
	}
	p, _ := testPanel(t)
	if !p.compatibility().Capabilities.Worlds {
		t.Fatal("单目录世界未识别")
	}
	must(t, os.Mkdir(filepath.Join(p.game, "world_nether"), 0700))
	if p.compatibility().Capabilities.Worlds || p.checkAction("restore-world") == nil {
		t.Fatal("分目录世界被当作单一恢复点")
	}
}

// 测试二进制复用正式的守护入口及进程创建代码，只提供一个标准输入/输出夹具。
func TestMain(m *testing.M) {
	if file := os.Getenv("MC_PANEL_TEST_CHARSET_PROBE"); file != "" && slices.Contains(os.Args[1:], "-XshowSettings:properties") {
		out, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			os.Exit(2)
		}
		_, err = fmt.Fprintln(out, strings.Join(os.Args[1:], " "))
		if closeErr := out.Close(); err != nil || closeErr != nil {
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "    file.encoding = GBK")
		os.Exit(0)
	}
	if len(os.Args) == 5 && os.Args[1] == "-supervise" {
		main()
		return
	}
	os.Exit(m.Run())
}
func TestStdioFixture(t *testing.T) {
	if os.Getenv("MC_PANEL_STDIO_FIXTURE") != "1" {
		t.Skip("仅供子进程测试")
	}
	fmt.Println("ready", os.Args[len(os.Args)-1])
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		fmt.Println("received", in.Text())
		if in.Text() == "halt fixture" {
			return
		}
	}
}
func TestIndependentSupervisorAndConsole(t *testing.T) {
	t.Setenv("MC_PANEL_HOME", t.TempDir())
	t.Setenv("MC_PANEL_STDIO_FIXTURE", "1")
	root := t.TempDir()
	exe, e := os.Executable()
	must(t, e)
	put(t, filepath.Join(root, ".mc-panel", "launch.json"), encode(t, launchConfig{Edition: "custom", Command: []string{exe, "-test.run=^TestStdioFixture$", "--", "two words"}, StopCommand: "halt fixture"}))
	g, e := bindGame(root)
	must(t, e)
	must(t, g.Launch(root))
	t.Cleanup(func() { _ = g.Send("halt fixture") })
	if e = g.Launch(root); e == nil {
		t.Fatal("重复开服成功")
	}
	reopened, e := bindGame(root)
	must(t, e)
	status := reopened.Status()
	if !status.Online || !status.Managed {
		t.Fatal(status)
	}
	p := newPanel(root, nil, 8765, reopened)
	if _, e = reopened.supervisorCall(supervisorRequest{Command: "halt fixture", CommandLaunchID: "previous-launch"}); e == nil {
		t.Fatal("过期的启动标识能向新监管进程发送指令")
	}
	state, e := p.state(nil)
	must(t, e)
	compat := state["compatibility"].(serverCompatibility)
	if compat.Edition != "custom" || compat.Capabilities.Worlds || compat.Capabilities.Players || compat.Capabilities.Restore {
		t.Fatal(compat)
	}
	for _, op := range []string{"save-rules", "save-distances", "op", "backup-world", "restore-world", "new-world"} {
		if p.checkAction(op) == nil {
			t.Fatal(op)
		}
	}
	must(t, reopened.Send("say 你好 & b"))
	must(t, p.power("world", "stop-server"))
	text := read(t, p.logPath())
	for _, want := range []string{"ready two words", "received say 你好 & b", "received halt fixture"} {
		if !strings.Contains(text, want) {
			t.Fatalf("日志未收到 %q, %q", want, text)
		}
	}
	alive, e := reopened.Session()
	must(t, e)
	if alive {
		t.Fatal("进程退出后仍被识别为在线")
	}
	must(t, p.power("world", "start-server"))
	must(t, p.power("world", "restart-server"))
	must(t, p.power("world", "stop-server"))
	if e = reopened.Send("list"); e == nil {
		t.Fatal("离线进程收到命令")
	}
	if _, e = os.Stat(filepath.Join(root, "world")); !os.IsNotExist(e) {
		t.Fatal("意外创建了 Java 世界")
	}
}
func TestConsoleLogRotation(t *testing.T) {
	dir := t.TempDir()
	c, err := openConsoleLog(dir)
	must(t, err)
	defer c.Close()
	_, err = c.Write(make([]byte, 8<<20))
	must(t, err)
	_, err = c.Write([]byte("new"))
	must(t, err)
	if st, err := os.Stat(filepath.Join(dir, "console.log.1")); err != nil || st.Size() != 8<<20 {
		t.Fatal(st, err)
	}
	if read(t, filepath.Join(dir, "console.log")) != "new" {
		t.Fatal("缺少最新输出")
	}
}
