package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLauncherWorkerFixture(t *testing.T) {
	if os.Getenv("MC_PANEL_WATCH_FIXTURE") != "1" {
		return
	}
	fmt.Println("worker-ready")
	in := bufio.NewScanner(os.Stdin)
	if !in.Scan() || in.Text() != "exit-worker" {
		os.Exit(2)
	}
	fmt.Println("worker-exit")
	os.Exit(7)
}

func TestStartupFailureInPanelState(t *testing.T) {
	p, g := restartFixture(t)
	failure := "当前没有可用的 Java"
	p.startFailure.Store(&failure)
	state, err := p.state(nil)
	must(t, err)
	game := state["game"].(object)
	if game["state"] != "startup-failed" || game["startFailure"] != failure {
		t.Fatal(game)
	}
	p.startFailure.Store(nil)
	id := strings.Repeat("c", 32)
	r, err := beginCrashRun(p.game, id)
	must(t, err)
	defer r.close()
	r.tailWait = true
	must(t, recordManagedExit(strings.TrimSuffix(p.restarts.path, ".exit"), id, time.Now(), r, 0, crashStopIntent{}, nil))
	must(t, p.observeCrashExit(time.Now()))
	state, err = p.state(nil)
	must(t, err)
	game = state["game"].(object)
	if game["state"] != "startup-failed" || !strings.Contains(str(game["startFailure"]), pausedLauncherReason) {
		t.Fatal(game)
	}
	reopened := newPanel(p.game, p.db, p.port, g)
	must(t, reopened.loadCrashRestart())
	state, err = reopened.state(nil)
	must(t, err)
	if game = state["game"].(object); game["state"] == "startup-failed" || game["startFailure"] != nil {
		t.Fatal("重新接入后仍报告上一次启动失败", game)
	}
	g.online = true
	p.observed = observedGame{}
	state, err = p.state(nil)
	must(t, err)
	if game = state["game"].(object); game["state"] != "online" || game["startFailure"] != nil {
		t.Fatal(game)
	}
}

func TestLauncherNativeCrashAfterRedirectedReady(t *testing.T) {
	p, _ := restartFixture(t)
	id := strings.Repeat("a", 32)
	run, err := beginCrashRun(p.game, id)
	must(t, err)
	defer run.close()
	put(t, filepath.Join(p.game, "logs", "latest.log"), "[12:00:00] [Server thread/INFO]: Done (1.3s)! For help, type \"help\"\n")
	put(t, filepath.Join(p.game, "crash-reports", "native.txt"), "Description: runtime failure")
	must(t, recordManagedExit(strings.TrimSuffix(p.restarts.path, ".exit"), id, time.Now(), run, 7, crashStopIntent{}, nil))
	exit, err := p.restarts.readExit()
	must(t, err)
	if exit.StartupFailed || exit.ReportID != "minecraft/native.txt" {
		t.Fatal(exit)
	}
}

func TestPausedLauncherReleasesOnlyAfterWorkerExits(t *testing.T) {
	script := "#!/bin/sh\necho preparing\nwhile [ ! -f proceed ]; do :; done\n/bin/sh prepare.sh\n\"$MC_PANEL_TEST_WORKER\" -test.run=^TestLauncherWorkerFixture$\nread -r key\n"
	if runtime.GOOS == "windows" {
		script = "@echo off\r\necho preparing\r\n:prepare\r\nif not exist proceed goto prepare\r\ncmd.exe /d /c prepare.bat\r\n\"%MC_PANEL_TEST_WORKER%\" -test.run=TestLauncherWorkerFixture\r\npause\r\n"
	}
	runPausedLauncher(t, script, true, false)
}

func TestPausedLauncherWithMissingJava(t *testing.T) {
	script := "#!/bin/sh\n./missing-java -jar server.jar\nread -r key\n"
	if runtime.GOOS == "windows" {
		script = "@echo off\r\n.\\missing-java.exe -jar server.jar\r\npause\r\n"
	}
	runPausedLauncher(t, script, false, false)
}

func TestWindowsLauncherPendingRead(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows cmd.exe 重定向输入")
	}
	// 无提示的 set /p 不会因为 CI 没有交互控制台就略过，必须真的解除读取。
	runPausedLauncher(t, "@echo off\r\nset /p key=\r\n", false, true)
}

func TestLauncherPromptAcrossWrites(t *testing.T) {
	p := &launcherPrompt{text: []byte("请按任意键继续. . .")}
	for _, chunk := range []string{"一段输出\r\n请按", "任意键继", "续. . . "} {
		_, err := p.Write([]byte(chunk))
		must(t, err)
	}
	if !p.printed.Load() {
		t.Fatal("漏掉跨块且未换行的原生按键提示")
	}
	_, err := p.Write([]byte("\r\n正在准备"))
	must(t, err)
	if p.printed.Load() {
		t.Fatal("重新开始工作后仍沿用了旧提示")
	}
}

func runPausedLauncher(t *testing.T, body string, worker, mustBlock bool) {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	dir := t.TempDir()
	name := "run.sh"
	if runtime.GOOS == "windows" {
		name = "run.bat"
		if worker {
			put(t, filepath.Join(dir, "prepare.bat"), "@echo off\r\necho config-ready\r\nset /p value=\r\nif \"%value%\"==\"required\" echo config-ok\r\n")
		}
	} else if worker {
		put(t, filepath.Join(dir, "prepare.sh"), "echo config-ready\nread -r value\n[ \"$value\" = required ] && echo config-ok\n")
	}
	script := filepath.Join(dir, name)
	put(t, script, body)
	must(t, os.Chmod(script, 0755))
	g := &localGame{root: dir, edition: "java", args: []string{script}}
	if !g.waitsForKey() {
		t.Fatal("未识别启动脚本的交互等待")
	}
	cmd, err := serverCommand(g.args)
	must(t, err)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "MC_PANEL_WATCH_FIXTURE=1", "MC_PANEL_TEST_WORKER="+exe)
	in, err := cmd.StdinPipe()
	must(t, err)
	out, output, err := os.Pipe()
	must(t, err)
	defer out.Close()
	defer output.Close()
	cmd.Stdout = output
	prompt := windowsPausePrompt()
	if prompt != nil {
		cmd.Stdout = io.MultiWriter(cmd.Stdout, prompt)
	}
	cmd.Stderr = cmd.Stdout
	cmd.WaitDelay = time.Second
	must(t, cmd.Start())
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		_ = output.Close()
		close(done)
	}()
	t.Cleanup(func() {
		_ = in.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	})
	if mustBlock {
		select {
		case <-done:
			t.Fatal("夹具没有阻塞到实际的标准输入读取")
		case <-time.After(200 * time.Millisecond):
		}
	}
	watched := make(chan bool, 1)
	var writing sync.Mutex
	var stalled atomic.Bool
	go func() {
		watched <- releaseWaitingLauncher(cmd.Process.Pid, in.(*os.File), &writing, done, prompt, &stalled, 20*time.Millisecond, 100*time.Millisecond)
	}()
	if worker {
		lines := make(chan string, 8)
		go func() {
			defer close(lines)
			scan := bufio.NewScanner(out)
			for scan.Scan() {
				lines <- strings.TrimSpace(scan.Text())
			}
		}()
		next := func(want string) {
			t.Helper()
			select {
			case line := <-lines:
				if line != want {
					t.Fatalf("输出 %q，预期 %q", line, want)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("等待输出 %q 超时", want)
			}
		}
		next("preparing")
		time.Sleep(250 * time.Millisecond)
		put(t, filepath.Join(dir, "proceed"), "1")
		next("config-ready")
		time.Sleep(250 * time.Millisecond)
		writing.Lock()
		_, err = fmt.Fprintln(in, "required")
		writing.Unlock()
		must(t, err)
		next("config-ok")
		next("worker-ready")
		time.Sleep(250 * time.Millisecond)
		if stalled.Load() {
			t.Fatal("仍在运行的工作进程被误报为等待输入")
		}
		writing.Lock()
		_, err = fmt.Fprintln(in, "exit-worker")
		_ = in.(*os.File).SetWriteDeadline(time.Now().Add(-time.Second))
		writing.Unlock()
		must(t, err)
		next("worker-exit")
	}
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("只剩等待按键的启动脚本，未能退出")
	}
	if !<-watched && (mustBlock || runtime.GOOS != "windows") {
		t.Fatal("夹具没有走到交互等待的释放流程")
	}
}

func TestLauncherWaitOnlyAtTail(t *testing.T) {
	dir := t.TempDir()
	name := "run.sh"
	if runtime.GOOS == "windows" {
		name = "run.bat"
	}
	path := filepath.Join(dir, name)
	g := &localGame{root: dir, edition: "java", args: []string{path}}
	for _, tc := range []struct {
		script string
		wait   bool
	}{
		{"java -jar server.jar\r\n@pause>nul\r\nexit /b\r\n", true},
		{"@echo off\r\nREM Forge server\r\njava -jar shim.jar --onlyCheckJava\r\nif %ERRORLEVEL% NEQ 0 (\r\ngoto :exit\r\n)\r\njava @user_jvm_args.txt @libraries/example/win_args.txt %*\r\n:exit\r\npause\r\n", true},
		{"java -jar server.jar\nread -r key\n# end\n", true},
		{"read -r config < options\nexec java -jar server.jar\n", false},
		{"read -r required\njava -jar server.jar\nread -r key\n", false},
		{"if read -r required; then\njava -jar server.jar\nfi\nread -r key\n", false},
		{"set /p config=Name: \r\njava -jar server.jar\r\npause\r\n", false},
		{"echo pause\n", false},
	} {
		put(t, path, tc.script)
		if g.waitsForKey() != tc.wait {
			t.Fatal(tc.script)
		}
	}
}

func TestLauncherWaitThroughDirectoryAliases(t *testing.T) {
	base, err := instanceDirectory(t.TempDir())
	must(t, err)
	real := filepath.Join(base, "volume", "game")
	name, wait := "run.sh", "read -r key"
	if runtime.GOOS == "windows" {
		name, wait = "run.bat", "pause"
	}
	const jar = "paper-1.21.1-133.jar"
	put(t, filepath.Join(real, name), "java -jar "+jar+"\n"+wait+"\n")
	put(t, filepath.Join(real, jar), "fixture")
	put(t, filepath.Join(base, "outside", name), wait+"\n")
	put(t, filepath.Join(base, "outside", jar), "fixture")
	linkDir := func(dir, link, target string) {
		t.Helper()
		err := os.Symlink(target, filepath.Join(dir, link))
		if err != nil && runtime.GOOS == "windows" {
			// 普通 Windows 用户也可以用目录联接测试同一目录的两种路径。
			cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, target)
			cmd.Dir = dir
			err = cmd.Run()
		}
		must(t, err)
	}
	linkDir(base, "root-link", filepath.Join("volume", "game"))
	linkDir(base, "volume-link", "volume")
	linkDir(real, "outside-link", filepath.Join("..", "..", "outside"))
	alias := filepath.Join(base, "root-link")
	viaParent := filepath.Join(base, "volume-link", "game")

	for _, tc := range []struct{ root, argsDir string }{
		{alias, alias}, {viaParent, viaParent}, {real, alias}, {alias, real}, {alias, viaParent},
	} {
		g := &localGame{root: tc.root, edition: "java", args: []string{filepath.Join(tc.argsDir, name)}}
		if !g.waitsForKey() {
			t.Fatalf("根目录 %q 未识别 %q 的末尾等待", tc.root, g.args[0])
		}
		if known, _, _ := g.javaEntry(); !known {
			t.Fatal("未识别脚本中的 Java", g.args)
		}
		g.args = []string{"java", "-jar", filepath.Join(tc.argsDir, jar)}
		if b := (&panel{game: tc.root, control: g}).launchBuild(); b.minecraft != "1.21.1" || b.loader != "Paper" {
			t.Fatal("未识别 JAR", g.args, b)
		}
		if scriptJavaSource(tc.root, filepath.Join(tc.argsDir, "jre", "bin", "java")) != "服务端自带" {
			t.Fatal("Java 来源因目录别名而变化", tc)
		}
		g.args = []string{filepath.Join(tc.argsDir, "outside-link", name)}
		if validInstanceEntry(tc.root, filepath.Join("outside-link", name)) || g.waitsForKey() {
			t.Fatal("接受了从实例内部指向外部的入口", g.args)
		}
		g.args = []string{"java", "-jar", filepath.Join(tc.argsDir, "outside-link", jar)}
		if b := (&panel{game: tc.root, control: g}).launchBuild(); b.minecraft != "" {
			t.Fatal("接受了实例外的 JAR", g.args, b)
		}
	}
	put(t, filepath.Join(real, configuredLaunchEntry), encode(t, launchConfig{
		Edition: "java", Command: []string{filepath.Join(viaParent, name)},
	}))
	profile, err := inspectInstance(alias)
	must(t, err)
	g, err := prepareInstance(profile)
	must(t, err)
	if !g.waitsForKey() {
		t.Fatal("接入后未识别 launch.json 中使用目录别名的脚本", g.args)
	}
}
