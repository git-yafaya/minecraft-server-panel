package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCrashRuleEvidence(t *testing.T) {
	tests := []struct{ title, hit, miss string }{
		// https://docs.oracle.com/en/java/javase/12/troubleshoot/troubleshoot-memory-leaks.html
		{"JVM 内存不足", "Caused by: java.lang.OutOfMemoryError: Java heap space", "JVM Flags: -XX:+HeapDumpOnOutOfMemoryError"},
		// https://github.com/openjdk/jdk21u/blob/master/src/hotspot/share/classfile/classFileParser.cpp
		{"Java 字节码版本不兼容", "java.lang.UnsupportedClassVersionError: example/Server has been compiled by a more recent version of the Java Runtime (class file version 65.0)", "Java Runtime Version: 21.0.3+9"},
		// https://github.com/openjdk/jdk21u/blob/master/src/java.base/unix/native/libnio/ch/Net.c (EADDRINUSE, EACCES)
		{"服务端口已被占用", "The exception was: java.net.BindException: Address already in use: bind", "The exception was: java.net.BindException: Permission denied"},
		// https://github.com/FabricMC/fabric-loader/blob/master/src/main/resources/net/fabricmc/loader/Messages.properties (depends / recommends)
		{"必需模组依赖缺失或版本不匹配", " - Mod 'Example' (example) 2 requires any version of mod 'Library' (library), which is missing!", " - Mod 'Example' (example) 2 recommends any version of mod 'Library' (library), which is missing!"},
		// https://github.com/NeoForged/FancyModLoader/blob/4.0/loader/src/main/java/net/neoforged/fml/common/asm/RuntimeDistCleaner.java
		{"专用服务端加载了客户端类", "java.lang.RuntimeException: Attempted to load class net/minecraft/client/gui/Screen for invalid dist DEDICATED_SERVER", "java.lang.RuntimeException: Attempted to load class sample/Server for invalid dist CLIENT"},
		// https://github.com/MinecraftForge/MinecraftForge/blob/1.20.x/fmlcore/src/main/java/net/minecraftforge/fml/config/ConfigFileTypeHandler.java
		{"配置文件解析失败", "\tFailed loading config file example.toml of type COMMON for modid example", "Loading config file type COMMON at /srv/config/example.toml for example"},
	}
	var hits []string
	for _, tc := range tests {
		t.Run(tc.title, func(t *testing.T) {
			got := parseCrash(crashReport{}, tc.hit, false)
			if len(got.Causes) != 1 || got.Causes[0].Title != tc.title || !slices.Equal(got.Causes[0].Evidence, []string{tc.hit}) {
				t.Fatal(got.Causes)
			}
			if got = parseCrash(crashReport{}, tc.miss, false); len(got.Causes) != 0 {
				t.Fatal(got.Causes)
			}
		})
		hits = append(hits, tc.hit)
	}
	all := parseCrash(crashReport{}, strings.Join(hits, "\n"), false)
	if len(all.Causes) != 3 {
		t.Fatal(all.Causes)
	}
	mods := parseCrash(crashReport{}, tests[3].hit, false).Causes[0].Mods
	if !slices.Equal(mods, []crashMod{{ID: "example"}, {ID: "library"}}) {
		t.Fatal(mods)
	}
	// https://github.com/NeoForged/FancyModLoader/blob/4.0/loader/src/main/resources/lang/en_us.json (missingdependency)
	requires := "\tFailure message: Mod machine requires gears 3 or above"
	d := parseCrash(crashReport{}, requires+"\n\t\tCurrently, gears is not installed", false)
	if len(d.Causes) != 1 || !slices.Equal(d.Causes[0].Evidence, []string{requires}) || !slices.Equal(d.Causes[0].Mods, []crashMod{{ID: "machine"}, {ID: "gears"}}) {
		t.Fatal(d.Causes)
	}
	if d = parseCrash(crashReport{}, requires+"\nOptional dependencies: gears", false); len(d.Causes) != 0 {
		t.Fatal(d.Causes)
	}
	// https://github.com/NeoForged/FancyModLoader/blob/4.0/loader/src/main/java/net/neoforged/fml/loading/ModSorter.java
	const versions = "\tMod ID: 'gear', Requested by: 'engine', Expected range: '[1,)', Actual version: '[MISSING]'"
	d = parseCrash(crashReport{}, "Missing or unsupported mandatory dependencies:\n"+versions, false)
	if len(d.Causes) != 1 || d.Causes[0].Evidence[0] != versions || !slices.Equal(d.Causes[0].Mods, []crashMod{{ID: "gear"}, {ID: "engine"}}) {
		t.Fatal(d.Causes)
	}
	if d = parseCrash(crashReport{}, "Optional dependencies:\n"+versions, false); len(d.Causes) != 0 {
		t.Fatal(d.Causes)
	}
	d = parseCrash(crashReport{}, "Caused by: com.electronwill.nightconfig.core.io.ParsingException: invalid entry ~[example-config.jar]", false)
	if len(d.Causes) != 1 || !slices.Equal(d.Causes[0].Mods, []crashMod{{Jar: "example-config.jar"}}) {
		t.Fatal(d.Causes)
	}
	if d = parseCrash(crashReport{}, "[09:00:00] [Server thread/INFO]: <Alex> "+tests[0].hit, false); len(d.Causes) != 0 {
		t.Fatal("聊天被识别为诊断")
	}
}

func TestCrashGameAndJVM(t *testing.T) {
	// Forge 报告中的可疑项有独立段落。https://github.com/MinecraftForge/MinecraftForge/blob/1.20.x/src/main/java/net/minecraftforge/logging/CrashReportAnalyser.java
	raw := read(t, "testdata/crash-neoforge-sample.txt")
	row := crashReport{Type: "minecraft"}
	var err error
	row.Summary, err = crashSummary(row.Type, strings.NewReader(raw), "sample.txt", fileCodePage)
	must(t, err)
	detail := parseCrash(row, raw, false)
	if !strings.Contains(row.Summary, "Exception in server tick loop · java.lang.RuntimeException:") || !strings.HasPrefix(detail.Exception, "java.lang.RuntimeException:") || len(detail.Stack) != 13 {
		t.Fatal(row.Summary, detail.Exception, detail.Stack)
	}
	if !slices.Equal(detail.Suspected, []crashMod{{ID: "example_ui", Name: "Example UI", Version: "1.4.2", Jar: "example-ui-1.4.2.jar"}}) {
		t.Fatal(detail.Suspected)
	}
	if len(detail.Causes) != 2 || !slices.Equal(detail.Causes[1].Mods, []crashMod{{ID: "example_ui", Jar: "example-ui-1.4.2.jar"}}) {
		t.Fatal(detail.Causes)
	}
	if !slices.Equal(detail.Causes[0].Mods, detail.Suspected) || !strings.Contains(detail.Causes[0].Advice, "example_ui") || !strings.Contains(detail.Causes[1].Advice, "example-ui-common.toml") {
		t.Fatal(detail.Causes)
	}
	// https://docs.oracle.com/en/java/javase/24/troubleshoot/location-fatal-error-log.html
	const fatal = "# A fatal error has been detected by the Java Runtime Environment:\n#\n#  SIGSEGV (0xb) at pc=0x1000, pid=123, tid=17\n#\n# Problematic frame:\n# C  [libsample.so+0x23]\n#\nNative frames: (J=compiled Java code, j=interpreted)\nC  print()+0x12\n\nOther details\n"
	summary, err := crashSummary("jvm", strings.NewReader(fatal), "hs_err_pid123.log", fileCodePage)
	must(t, err)
	jvm := parseCrash(crashReport{Type: "jvm", Summary: summary}, fatal, false)
	if !strings.HasPrefix(summary, "SIGSEGV") || !strings.Contains(jvm.Exception, "SIGSEGV") || !slices.Contains(jvm.Stack, "# C  [libsample.so+0x23]") || !slices.Contains(jvm.Stack, "C  print()+0x12") || slices.Contains(jvm.Stack, "Other details") || len(jvm.Causes) != 0 {
		t.Fatal(jvm)
	}
	// https://github.com/openjdk/jdk21u/blob/master/src/hotspot/share/utilities/vmError.cpp
	oom := parseCrash(crashReport{Type: "jvm"}, "# Native memory allocation (malloc) failed to allocate 4096 bytes.", false)
	if len(oom.Causes) != 1 || len(oom.Causes[0].Mods) != 0 {
		t.Fatal(oom.Causes)
	}
}

func TestCrashAdviceUsesReportedValues(t *testing.T) {
	const bind = "The exception was: java.net.BindException: Address already in use"
	const client = "java.lang.RuntimeException: Attempted to load class net/minecraft/client/gui/Screen for invalid dist DEDICATED_SERVER"
	const java = "Caused by: java.lang.UnsupportedClassVersionError: Server has been compiled by a more recent version of the Java Runtime (class file version 65.0), this version of the Java Runtime only recognizes class file versions up to 61.0"
	cases := []struct {
		kind string
		raw  string
		want []string
	}{
		{"memory", "java.lang.OutOfMemoryError: Java heap space", []string{"调高最大堆内存"}},
		{"memory", "# Native memory allocation (malloc) failed to allocate 1234 bytes.", []string{"调低最大堆内存"}},
		{"java", java, []string{"Java 21", "当前是 Java 17"}},
		{"java", java + "\nJava Version: 17.0.9, Eclipse Adoptium", []string{"Java 21", "当前是 Java 17.0.9"}},
		{"port", "[12:00:00] [Server thread/INFO]: Starting Minecraft server on *:35577\n" + bind + "\n[12:00:01] [Server thread/INFO]: <Alex> server-port=44444", []string{"端口 35577", "server-port"}},
		{"port", "server-port=25565\n" + bind + ": /127.0.0.1:35678", []string{"端口 35678"}},
		{"dependency", " - Mod 'Engine' (engine) 2 requires version 1.4 or later of mod 'Library' (library), which is missing!", []string{"library", "1.4"}},
		{"dependency", "Failure message: Mod machine requires gears 3 or above\nCurrently, gears is not installed", []string{"gears", "3 或更高"}},
		{"dependency", "Missing or unsupported mandatory dependencies:\nMod ID: 'gear', Requested by: 'engine', Expected range: '[1,2)', Actual version: '[MISSING]'", []string{"gear", "[1,2)"}},
		{"client", client + "\n  at TRANSFORMER/minecraft@1.21/a.b()\n  at TRANSFORMER/widget_ui@1.2/a.b()", []string{"widget_ui", "服务端停用"}},
		{"config", "-- MOD example --\nCaused by: com.electronwill.nightconfig.core.io.ParsingException: invalid entry\nFailure message: Failed loading config file config/sub/example.toml of type COMMON for modid example", []string{"config/sub/example.toml", "修正"}},
	}
	for _, tc := range cases {
		d := parseCrash(crashReport{}, tc.raw, false)
		if len(d.Causes) != 1 || d.Causes[0].Kind != tc.kind {
			t.Fatalf("%s: %+v", tc.kind, d.Causes)
		}
		for _, want := range tc.want {
			if !strings.Contains(d.Causes[0].Advice, want) {
				t.Errorf("%s: %q 缺少 %q", tc.kind, d.Causes[0].Advice, want)
			}
		}
	}
	d := parseCrash(crashReport{}, "[12:00:00] [main/ERROR]: "+java, false)
	if !strings.HasPrefix(d.Exception, "java.lang.UnsupportedClassVersionError:") {
		t.Fatal(d.Exception)
	}
	d = parseCrash(crashReport{}, "Starting Minecraft server on *:99999\n"+bind, false)
	if strings.Contains(d.Causes[0].Advice, "99999") || strings.Contains(d.Causes[0].Advice, "25565") {
		t.Fatal(d.Causes)
	}
	d = parseCrash(crashReport{}, client+"\n\nOther error:\n  at TRANSFORMER/unrelated@1/a.b()", false)
	if len(d.Causes[0].Mods) != 0 {
		t.Fatal(d.Causes)
	}
}

func TestCrashAPIListDetailDownloadAndBoundaries(t *testing.T) {
	p, _ := testPanel(t)
	h := p.httpHandler(context.Background())
	query := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://localhost:8765"+path, nil)
		req.Header.Set("Origin", "http://localhost:8765")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	for i := 0; i < 51; i++ {
		name := filepath.Join(p.game, "crash-reports", fmt.Sprintf("r%02d.txt", i))
		put(t, name, "Description: report\njava.lang.Exception: sample")
		at := time.Unix(1000+int64(i), 0)
		must(t, os.Chtimes(name, at, at))
	}
	id := "jvm/hs_err_pid101.log"
	file := filepath.Join(p.game, "hs_err_pid101.log")
	head := "#  SIGBUS (0x7) at pc=1\n"
	wantHead := head + strings.Repeat("h", crashEdge-len(head))
	wantTail := strings.Repeat("t", crashEdge-9) + "TAIL-ONLY"
	raw := wantHead + "MIDDLE-OMITTED" + strings.Repeat("m", 3<<20) + wantTail
	put(t, file, raw)
	put(t, filepath.Join(p.game, "private.txt"), "PRIVATE-CONTENT")
	put(t, filepath.Join(p.game, "crash-reports", "wrong.log"), "PRIVATE-CONTENT")
	w := query("GET", "/api/crashes")
	var list struct{ Reports []crashReport }
	must(t, json.Unmarshal(w.Body.Bytes(), &list))
	if w.Code != 200 || len(list.Reports) != 50 || list.Reports[0].ID != id || list.Reports[0].Size != int64(len(raw)) || list.Reports[49].ID != "minecraft/r02.txt" {
		t.Fatal(w.Code, list.Reports)
	}
	w = query("GET", "/api/crashes/detail?id="+url.QueryEscape(id))
	var detail crashDetail
	must(t, json.Unmarshal(w.Body.Bytes(), &detail))
	if w.Code != 200 || !detail.Truncated || detail.Raw != wantHead+crashGap+wantTail || detail.Summary != list.Reports[0].Summary || !strings.Contains(detail.Exception, "SIGBUS") {
		t.Fatal(w.Code, detail.Truncated, len(detail.Raw))
	}
	w = query("GET", "/api/crashes/download?id="+url.QueryEscape(id))
	if w.Code != 200 || w.Body.String() != detail.Raw || !strings.Contains(w.Header().Get("Content-Disposition"), ".excerpt.txt") {
		t.Fatal(w.Code, w.Header())
	}
	small := "minecraft/r50.txt"
	w = query("GET", "/api/crashes/download?id="+url.QueryEscape(small))
	if w.Code != 200 || w.Body.String() != "Description: report\njava.lang.Exception: sample" {
		t.Fatal(w.Code, w.Body)
	}
	for _, bad := range []string{"minecraft/../private.txt", "minecraft//private.txt", "minecraft/C:\\private.txt", "minecraft/wrong.log", "jvm/private.txt", "startup/anything.txt", ".mc-panel/crash-alert.id"} {
		for _, path := range []string{"detail", "download"} {
			w = query("GET", "/api/crashes/"+path+"?id="+url.QueryEscape(bad))
			if w.Code == 200 || strings.Contains(w.Body.String(), "PRIVATE-CONTENT") {
				t.Fatal(bad, w.Code, w.Body)
			}
		}
	}
	if w = query("POST", "/api/crashes"); w.Code != 405 {
		t.Fatal(w.Code)
	}
	if w = query("GET", "/api/crashes/detail?id=x&id=y"); w.Code != 400 {
		t.Fatal(w.Code)
	}
}

func TestCrashRejectsLinkedFilesAndDirectories(t *testing.T) {
	game, outside := t.TempDir(), t.TempDir()
	put(t, filepath.Join(outside, "sample.txt"), "PRIVATE-CONTENT")
	root, err := configRoot(game)
	must(t, err)
	defer root.Close()
	if err := os.Symlink(outside, filepath.Join(game, "crash-reports")); err != nil {
		t.Skip("宿主无法创建符号链接", err)
	}
	must(t, os.Symlink(filepath.Join(outside, "sample.txt"), filepath.Join(game, "hs_err_pid88.log")))
	must(t, os.Symlink(outside, filepath.Join(game, ".mc-panel")))
	reports, err := crashList(root)
	must(t, err)
	if len(reports) != 0 {
		t.Fatal(reports)
	}
	for _, id := range []string{"minecraft/sample.txt", "jvm/hs_err_pid88.log", "startup/startup-11111111111111111111111111111111.txt"} {
		if _, raw, _, err := readCrash(root, id, false); !errors.Is(err, fs.ErrInvalid) || raw != "" {
			t.Fatal(id, raw, err)
		}
	}
	if _, err := beginCrashRun(game, strings.Repeat("a", 32)); err == nil {
		t.Fatal("启动记录接受了链接目录")
	}
}

func TestFinderTargets(t *testing.T) {
	game, err := instanceDirectory(t.TempDir())
	must(t, err)
	put(t, filepath.Join(game, "crash-reports", "sample #1.txt"), "example")
	put(t, filepath.Join(game, "hs_err_pid88.log"), "example")
	for _, tc := range []struct {
		request object
		args    []string
	}{
		{object{"target": "directory"}, []string{"-a", "Finder", game}},
		{object{"target": "report", "id": "minecraft/sample #1.txt"}, []string{"-R", filepath.Join(game, "crash-reports", "sample #1.txt")}},
		{object{"target": "report", "id": "jvm/hs_err_pid88.log"}, []string{"-R", filepath.Join(game, "hs_err_pid88.log")}},
	} {
		args, err := finderArgs(game, tc.request)
		if err != nil || !slices.Equal(args, tc.args) {
			t.Fatalf("%v: %v %v", tc.request, args, err)
		}
	}
	for _, request := range []object{
		{"target": "directory", "dir": game}, {"target": "other"}, {"target": "report"},
		{"target": "report", "id": game}, {"target": "report", "id": "minecraft/missing.txt"},
		{"target": "report", "id": "x/sample.txt"},
	} {
		if _, err := finderArgs(game, request); err == nil {
			t.Fatal("未拒绝无效访达目标", request)
		}
	}
	linked := filepath.Join(game, "hs_err_pid99.log")
	if err := os.Symlink(filepath.Join(game, "hs_err_pid88.log"), linked); err != nil {
		t.Skip("宿主无法创建符号链接", err)
	}
	if _, err := finderArgs(game, object{"target": "report", "id": "jvm/hs_err_pid99.log"}); err == nil {
		t.Fatal("接受了符号链接报告")
	}
	alias := filepath.Join(t.TempDir(), "alias")
	must(t, os.Symlink(game, alias))
	if _, err := finderArgs(alias, object{"target": "directory"}); err == nil {
		t.Fatal("接受了已被替换成链接的实例路径")
	}
}

func TestCrashRunLifecycle(t *testing.T) {
	game := t.TempDir()
	must(t, os.Mkdir(filepath.Join(game, ".mc-panel"), 0700))
	oldNative := filepath.Join(game, "crash-reports", "reused.txt")
	put(t, oldNative, "Description: previous run")
	gameLog := filepath.Join(game, "logs", "latest.log")
	put(t, gameLog, "[12:00:00] [Server thread/INFO]: Done (1.0s)! For help, type \"help\"\nold-private-output\n")
	p := &panel{game: game}
	newRun := func(letter string) *crashRun {
		r, err := beginCrashRun(game, strings.Repeat(letter, 32))
		must(t, err)
		t.Cleanup(r.close)
		return r
	}
	r := newRun("1")
	var log strings.Builder
	for i := 1; i <= 85; i++ {
		fmt.Fprintf(&log, "line-%02d\n", i)
	}
	_, err := r.Write([]byte(log.String()))
	must(t, err)
	must(t, r.finish(7, crashStopIntent{}, errors.New("exit status 7")))
	alert := p.latestCrashAlert()
	if alert == nil || alert.Type != "startup" || !strings.Contains(alert.Summary, "退出码 7") {
		t.Fatal(alert)
	}
	_, raw, _, err := readCrash(r.root, alert.ID, false)
	must(t, err)
	if strings.Contains(raw, "line-05") || !strings.Contains(raw, "line-06\n") || !strings.HasSuffix(raw, "line-85\n") || strings.Contains(raw, "old-private-output") {
		t.Fatal(raw)
	}
	// 再次发起启动仍显示上次失败，直到实际收到启动完成回执。
	r = newRun("2")
	if p.latestCrashAlert() == nil {
		t.Fatal("开进程时过早清除崩溃提示")
	}
	_, err = r.Write([]byte("[12:00:00] [Server thread/INFO]: <Alex> Done (1.2s)! For help, type \"help\"\n"))
	must(t, err)
	if r.ready.Load() {
		t.Fatal("玩家聊天冒充就绪")
	}
	_, err = r.Write([]byte("[12:01:00] [Server thread/INFO] [minecraft/DedicatedServer]: Do"))
	must(t, err)
	_, err = r.Write([]byte("ne (1.2s)! For help, type \"help\"\nlast runtime output\n"))
	must(t, err)
	if !r.ready.Load() || p.latestCrashAlert() != nil {
		t.Fatal("分块就绪输出未能清除提示")
	}
	must(t, r.finish(9, crashStopIntent{}, errors.New("exit status 9")))
	alert = (&panel{game: game}).latestCrashAlert()
	if alert == nil || !strings.HasPrefix(alert.ID, "exit/") || alert.Type != "minecraft" || !strings.Contains(alert.Summary, "退出码 9") {
		t.Fatal(alert)
	}
	r = newRun("3")
	stop := crashStopIntent{}
	g := &localGame{edition: "java", stopCommand: "stop"}
	stop.sent("stop", g)
	must(t, r.finish(9, stop, errors.New("exit status 9")))
	if p.latestCrashAlert() != nil {
		t.Fatal("主动停服显示了崩溃")
	}
	// 某些启动脚本返回 0，生成的新原生报告仍能在概览解释这次退出。
	r = newRun("4")
	put(t, oldNative, "Description: new native report\njava.lang.Exception: failure")
	must(t, r.finish(0, crashStopIntent{}, nil))
	alert = p.latestCrashAlert()
	if alert == nil || alert.ID != "minecraft/reused.txt" || !strings.Contains(alert.Summary, "new native report") {
		t.Fatal(alert)
	}
	if _, err := os.Stat(filepath.Join(game, ".mc-panel", "startup-"+r.id+".txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("原生报告被重复记录", err)
	}
	// 没有成功启动信号也没有新报告时，退出码 0 仍是启动失败。
	r = newRun("5")
	must(t, addLine(gameLog, "Caused by: java.lang.IllegalStateException: early failure"))
	must(t, r.finish(0, crashStopIntent{}, nil))
	alert = p.latestCrashAlert()
	if alert == nil || alert.Type != "startup" {
		t.Fatal(alert)
	}
	_, raw, _, err = readCrash(r.root, alert.ID, false)
	must(t, err)
	if strings.Contains(raw, "old-private-output") || !strings.Contains(raw, "early failure") {
		t.Fatal(raw)
	}
	r = newRun("6")
	r.markReady()
	must(t, r.finish(0, crashStopIntent{}, nil))
	if p.latestCrashAlert() != nil {
		t.Fatal("正常退出显示了崩溃")
	}
}

func TestCrashConditionalStop(t *testing.T) {
	stop := crashStopIntent{}
	stop.sent(emptyStopCommand, &localGame{edition: "java", stopCommand: "stop"})
	ack := []byte("[12:15:00] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: Stopping the server\n")
	if stop.direct || !stop.conditionalExit(0, nil, nil, consoleCodePage) || !stop.conditionalExit(1, errors.New("wrapper exit"), ack, consoleCodePage) ||
		stop.conditionalExit(1, errors.New("crash"), []byte("[12:15:00] [Server thread/INFO]: <Alex> Stopping the server"), consoleCodePage) {
		t.Fatal(stop)
	}
	stop.conditionalAt = time.Now().Add(-3 * time.Hour)
	if stop.conditionalExit(1, errors.New("later crash"), ack, consoleCodePage) {
		t.Fatal("未满足的空服条件屏蔽了后来的真实崩溃")
	}
}
