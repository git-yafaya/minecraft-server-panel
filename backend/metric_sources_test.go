package main

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const consoleInfo = "[12:00:00] [Server thread/INFO]: "

func readMetrics(command string, lines ...string) tickMetrics {
	reply := metricReply{command: command}
	var result tickMetrics
	for _, line := range lines {
		got, _, _ := reply.observe(line)
		result.fill(got)
	}
	return result
}

func checkMetric(t *testing.T, got *float64, want float64) {
	t.Helper()
	if want == -1 {
		if got != nil {
			t.Fatalf("需要缺测，实际 %.3f", *got)
		}
		return
	}
	if got == nil || math.Abs(*got-want) > .000001 {
		t.Fatalf("采样 %v，需要 %.6f", got, want)
	}
}

func TestNeoForgeCapturedTPS(t *testing.T) {
	// 2026-12-07，测试服 Minecraft 1.21.1 + NeoForge 21.1.265 实际命令 neoforge tps 的完整日志。
	// https://github.com/neoforged/NeoForge/blob/2ffbdab6d4ef41bce895fbeb14cca0795af239f0/src/main/java/net/neoforged/neoforge/server/command/TPSCommand.java
	lines := strings.Split(strings.TrimSuffix(read(t, "testdata/neoforge-21.1.265-tps.log"), "\n"), "\n")
	if len(lines) != 20 {
		t.Fatal(len(lines))
	}
	for _, line := range lines[:19] {
		r := readMetrics("neoforge tps", line)
		if r.tps != nil || r.mspt != nil {
			t.Fatal("单维度进入了整服采样", line)
		}
	}
	result := readMetrics("neoforge tps", lines...)
	checkMetric(t, result.tps, 20)
	checkMetric(t, result.mspt, 4.297)
	if result.primarySource() != "neoforge tps" {
		t.Fatal(result)
	}
}

func TestCapturedPaperAndFabricMetrics(t *testing.T) {
	// 2026-12-07，以下裸服命令回执从两份测试服的 logs/ 原样摘取。
	for _, tc := range []struct {
		file                  string
		commands              []string
		lines                 int
		tps, mspt             float64
		tpsSource, msptSource string
	}{
		{"paper-1.21.1-133-ticks.log", []string{"tps", "mspt"}, 3, 20, .5, "tps / mspt", "tps / mspt"},
		{"fabric-0.20.1-tick-query.log", []string{"tick query"}, 4, 20, .1, "tick query（估算）", "tick query"},
		{"fabric-0.20.1-idle-tick-query.log", []string{"tick query"}, 4, 20, 0, "tick query（估算）", "tick query"},
		{"vanilla-26.3-tick-query.log", []string{"tick query"}, 4, 20, .2, "tick query（估算）", "tick query"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			lines := strings.Split(strings.TrimSuffix(read(t, filepath.Join("testdata", tc.file)), "\n"), "\n")
			if len(lines) != tc.lines {
				t.Fatal(len(lines))
			}
			var m tickMetrics
			for _, cmd := range tc.commands {
				m.fill(readMetrics(cmd, lines...))
			}
			checkMetric(t, m.tps, tc.tps)
			checkMetric(t, m.mspt, tc.mspt)
			if m.tpsSource != tc.tpsSource || m.msptSource != tc.msptSource {
				t.Fatal(m.tpsSource, m.msptSource)
			}
		})
	}
}

func TestVanillaSystemChatTickReplySource(t *testing.T) {
	lines := capturedLines(t, "vanilla-26.3-tick-query")
	parser := metricReply{command: "tick query"}
	for i, line := range lines {
		_, matched, last := parser.observe(line)
		if !matched || last != (i == len(lines)-1) {
			t.Fatalf("第 %d 行未组成完整回执", i+1)
		}
	}
	for _, framing := range []string{
		consoleInfo + "<Alex> System chat: ",
		consoleInfo + "Player chat: <Alex> System chat: ",
		"[12:00:00] [Async Chat Thread/INFO]: System chat: ",
		"[12:00:00] [Server thread/INFO] [example/Logger]: System chat: ",
		"[12:00:00 INFO]: System chat: ",
	} {
		forged := make([]string, len(lines))
		for i, line := range lines {
			_, body, ok := strings.Cut(line, "System chat: ")
			forged[i] = line
			if ok {
				forged[i] = framing + body
			}
		}
		got := readMetrics("tick query", forged...)
		if got.tps != nil || got.mspt != nil {
			t.Fatalf("接纳了非主线程命令回执 %q", framing)
		}
	}
}

func TestMetricSourceTemplates(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		lines         []string
		tps, mspt     float64
	}{
		// NeoForge 的 zh_cn 输出模板并非对英语夹具的手译。
		// https://github.com/neoforged/NeoForge/blob/2ffbdab6d4ef41bce895fbeb14cca0795af239f0/src/main/resources/assets/neoforge/lang/zh_cn.json
		{"NeoForge Chinese with style", "neoforge tps", []string{consoleInfo + "主世界：20.000TPS (1.000毫秒/刻)", consoleInfo + "\x1b[32m总体：§a19.999TPS (50.002毫秒/刻)§r\x1b[0m"}, 19.999, 50.002},
		// https://github.com/MinecraftForge/MinecraftForge/blob/8bdaec882b9bfd76e9dfdf67a22a924f677b1062/src/main/java/net/minecraftforge/server/command/TPSCommand.java
		// https://github.com/MinecraftForge/MinecraftForge/blob/8bdaec882b9bfd76e9dfdf67a22a924f677b1062/src/main/resources/assets/forge/lang/en_us.json
		{"Forge summary", "forge tps", []string{consoleInfo + "Dim minecraft:overworld (minecraft:overworld): Mean tick time: 13.451 ms. Mean TPS: 20.000", consoleInfo + "Overall: Mean tick time: 51.853 ms. Mean TPS: 19.285"}, 19.285, 51.853},
		// https://github.com/lucko/spark/blob/cfcea95859d89d6c70048337e345491808d1fb69/spark-common/src/main/java/me/lucko/spark/common/command/modules/HealthModule.java
		// https://github.com/lucko/spark/blob/cfcea95859d89d6c70048337e345491808d1fb69/spark-common/src/main/java/me/lucko/spark/common/command/CommandResponseHandler.java
		// https://github.com/lucko/spark/blob/cfcea95859d89d6c70048337e345491808d1fb69/spark-common/src/main/java/me/lucko/spark/common/util/StatisticFormatter.java
		{"spark numeric windows", "spark tps", []string{consoleInfo + "§8[§e§l⚡§8] §7TPS from last 5s, 10s, 1m, 5m, 15m:", consoleInfo + "[⚡]  *20.0, 19.98, *20.0, 20.0, 19.35", consoleInfo + "[⚡] Tick durations (min/med/95%ile/max ms) from last 10s, 1m:", consoleInfo + "[⚡]  1.0/2.1/4.0/7.0;  1.0/3.0/5.0/9.0"}, 20, -1},
		// https://github.com/PaperMC/Paper/blob/73116ac9dd1d55c59db411a55de7e91e025a0c80/paper-server/src/main/java/org/spigotmc/TicksPerSecondCommand.java
		{"Paper TPS", "tps", []string{"[12:00:00 INFO]: TPS from last 1m, 5m, 15m: 20.0*, 19.87, 19.45"}, 20, -1},
		// https://github.com/PurpurMC/Purpur/blob/51aafbc731b33dfebc4b6180970570cfbbd14d3c/purpur-server/paper-patches/files/src/main/java/org/spigotmc/TicksPerSecondCommand.java.patch
		{"Purpur TPS", "tps", []string{consoleInfo + "TPS from last 5s, 1m, 5m, 15m: 19.75, 19.97, 20.0, 20.0"}, 19.75, -1},
		// https://github.com/PaperMC/Paper/blob/73116ac9dd1d55c59db411a55de7e91e025a0c80/paper-server/src/main/java/io/papermc/paper/command/MSPTCommand.java
		{"Paper mean", "mspt", []string{consoleInfo + "Server tick times (avg/min/max) from last 5s, 10s, 1m:", consoleInfo + "◴ 8.5/1.3/21.1, 9.3/1.2/32.7, 9.1/1.0/48.5"}, -1, 8.5},
		// 下面两个语言资源是从同版本 Mojang 游戏资源生成的，原版命令将目标与均值写在同一消息的两行。
		// https://github.com/misode/mcmeta/blob/451045f224aefbb4d2f91b1adf04f9a04df40820/assets/minecraft/lang/en_us.json
		// https://github.com/misode/mcmeta/blob/451045f224aefbb4d2f91b1adf04f9a04df40820/assets/minecraft/lang/zh_cn.json
		// https://github.com/mahtomedi/minecraft/blob/6ac5fe18be48a7395be84148be051908111d6772/src/main/java/net/minecraft/server/commands/TickCommand.java
		// Mojang 当前 1.21.1 资产索引中的 zh_cn（含“无法维持目标速率”）。
		// https://resources.download.minecraft.net/a8/a89aca01fd0955d28441b062821040acb7233902
		{"vanilla running", "tick query", []string{consoleInfo + "The game is running normally", consoleInfo + "Target tick rate: 20.0 per second.", "Average time per tick: 4.3ms (Target: 50.0ms)"}, 20, 4.3},
		{"vanilla lagging custom tick rate", "tick query", []string{consoleInfo + "游戏正在运行，但无法达到目标速率", consoleInfo + "目标速率：40.0刻每秒。", "每刻平均时间：40.0毫秒（目标：25.0毫秒）"}, 25, 40},
		{"vanilla current zh_cn", "tick query", []string{consoleInfo + "游戏正在运行，但无法维持目标速率", consoleInfo + "目标速率：20.0刻每秒。", "每刻平均时间：80.0毫秒（目标：50.0毫秒）"}, 12.5, 80},
		{"vanilla frozen", "tick query", []string{consoleInfo + "The game is frozen", consoleInfo + "Target tick rate: 20.0 per second.", "Average time per tick: 4.3ms (Target: 50.0ms)"}, -1, 4.3},
		{"rounded zero at unresolved target", "tick query", []string{consoleInfo + "The game is running normally", consoleInfo + "Target tick rate: 50000.0 per second.", "Average time per tick: 0.0ms (Target: 0.0ms)"}, -1, 0},
		{"rounded zero while lagging", "tick query", []string{consoleInfo + "The game is running, but can't keep up with the target tick rate", consoleInfo + "Target tick rate: 20.0 per second.", "Average time per tick: 0.0ms (Target: 50.0ms)"}, -1, 0},
		{"rounded zero while frozen", "tick query", []string{consoleInfo + "The game is frozen", consoleInfo + "Target tick rate: 20.0 per second.", "Average time per tick: 0.0ms (Target: 50.0ms)"}, -1, 0},
		{"rounded zero without status", "tick query", []string{consoleInfo + "Target tick rate: 20.0 per second.", "Average time per tick: 0.0ms (Target: 50.0ms)"}, -1, 0},
		{"vanilla sprinting", "tick query", []string{consoleInfo + "游戏加速运行中", consoleInfo + "目标速率：20.0刻每秒（已忽略，仅供参考）。", "每刻平均时间：3.7毫秒"}, -1, 3.7},
		{"chat cannot inject packet", "neoforge tps", []string{consoleInfo + "<Alex> Overall: 20.000 TPS (4.297 ms/tick)", "Overall: 20.000 TPS (4.297 ms/tick)"}, -1, -1},
		{"plugin cannot impersonate summary", "neoforge tps", []string{"[12:00:00] [Server thread/INFO] [example/Logger]: Overall: 20.000 TPS (4.297 ms/tick)"}, -1, -1},
		{"independent continuation refused", "tick query", []string{consoleInfo + "<Alex> Target tick rate: 20.0 per second.", "Average time per tick: 4.3ms (Target: 50.0ms)"}, -1, -1},
		{"spark naked numbers refused", "spark tps", []string{consoleInfo + "[⚡]  *20.0, 20.0, 20.0, 20.0, 20.0"}, -1, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := readMetrics(tc.command, tc.lines...)
			checkMetric(t, m.tps, tc.tps)
			checkMetric(t, m.mspt, tc.mspt)
			if tc.command == "tick query" && tc.tps >= 0 && m.tpsSource != "tick query（估算）" {
				t.Fatal(m.tpsSource)
			}
		})
	}
}

func TestMetricFallbackAndStateUsesCache(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	put(t, filepath.Join(p.game, "mods/spark-1.10.53-neoforge.jar"), "")
	put(t, filepath.Join(p.game, "run.sh"), "java @libraries/net/neoforged/neoforge/21.1.265/unix_args.txt\n")
	put(t, p.logPath(), consoleInfo+"Overall: 1.000 TPS (999.000 ms/tick)\n")
	g.onSend = func(cmd string) error {
		switch cmd {
		case "spark tps":
			return addLine(p.logPath(), consoleInfo+"[⚡] TPS from last 5s, 10s, 1m, 5m, 15m:\n"+consoleInfo+"[⚡]  18.0, 18.7, 19.5, 19.8, 20.0")
		case "neoforge tps":
			return addLine(p.logPath(), consoleInfo+"Overall: 20.000 TPS (4.297 ms/tick)")
		default:
			return errors.New("fixture: unavailable")
		}
	}
	m := p.measure()
	checkMetric(t, m.tps, 18)
	checkMetric(t, m.mspt, 4.297)
	if m.tpsSource != "spark" || m.msptSource != "neoforge tps" || !slices.Equal(g.sent, []string{"spark tps", "neoforge tps"}) {
		t.Fatal(m, g.sent)
	}
	rss := 256.0
	p.rss, p.rssAt, p.rssFolder = &rss, time.Now(), g.folder
	got, err := p.state(nil)
	must(t, err)
	perf := got["game"].(object)["performance"].(object)
	checkMetric(t, perf["tps"].(*float64), 18)
	if perf["source"] != "spark" || perf["msptSource"] != "neoforge tps" || perf["rssSource"] != "系统进程" || len(g.sent) != 2 {
		t.Fatal(perf, g.sent)
	}
	now := time.Now().UnixMilli()
	must(t, p.record(now, m, nil))
	h, err := p.performance(15, now)
	must(t, err)
	values := h["samples"].([]object)
	if len(values) != 1 || values[0]["tpsSource"] != "spark" || values[0]["msptSource"] != "neoforge tps" {
		t.Fatal(values)
	}
	tps, mspt := 17.0, 58.8
	reading := worldReading{TPS: &tps, MSPT: &mspt, At: time.Now()}
	v := p.sampleMetrics("world", g.Status(), reading)
	if v.tpsSource != "KubeJS" || v.msptSource != "KubeJS" || len(g.sent) != 2 {
		t.Fatal(v, g.sent)
	}
	g.sent = nil
	g.onSend = func(cmd string) error {
		if cmd != "tick query" {
			return errors.New("fixture: unsupported")
		}
		return addLine(p.logPath(), consoleInfo+"The game is running normally\n"+consoleInfo+"Target tick rate: 20.0 per second.\nAverage time per tick: 3.5ms (Target: 50.0ms)")
	}
	m = p.measure()
	if !slices.Equal(g.sent, []string{"spark tps", "neoforge tps", "tick query"}) || m.tpsSource != "tick query（估算）" || m.msptSource != "tick query" {
		t.Fatal(m, g.sent)
	}
	checkMetric(t, m.mspt, 3.5)
	g.sent = nil
	g.onSend = func(cmd string) error { return errors.New("unavailable") }
	m = p.measure()
	if m.tps != nil || m.mspt != nil || m.tpsSource != "" || m.msptSource != "" {
		t.Fatal("全失败时返回了旧值", m)
	}
	if got := p.currentMetrics("world", g.Status(), worldReading{}); got.tps != nil || got.mspt != nil {
		t.Fatal(got)
	}
	before := len(g.sent)
	p.sampleMetrics("world", gameStatus{Online: true}, worldReading{})
	if len(g.sent) != before {
		t.Fatal("向未接管的进程发了命令")
	}
}

func TestMetricCommandAvailability(t *testing.T) {
	for _, tc := range []struct {
		b     serverBuild
		spark bool
		want  []string
	}{
		{serverBuild{loader: "NeoForge", minecraft: "1.21.1"}, true, []string{"spark tps", "neoforge tps", "tick query"}},
		{serverBuild{loader: "Forge", minecraft: "1.20.1"}, false, []string{"forge tps"}},
		{serverBuild{loader: "Paper", minecraft: "1.20.3"}, false, []string{"tps", "mspt", "tick query"}},
		{serverBuild{loader: "Purpur", minecraft: "1.19.4"}, false, []string{"tps", "mspt"}},
		{serverBuild{loader: "Spigot", minecraft: "1.20.2"}, false, nil},
		{serverBuild{minecraft: "26.1"}, false, []string{"tick query"}},
		{serverBuild{minecraft: "1.20"}, true, []string{"spark tps"}},
		{serverBuild{minecraft: "1.7.10"}, false, nil},
		{serverBuild{minecraft: "unknown"}, false, nil},
	} {
		if got := metricCommands(tc.b, tc.spark); !slices.Equal(got, tc.want) {
			t.Fatalf("%+v %v", tc, got)
		}
	}
	p := &panel{game: t.TempDir()}
	for _, name := range []string{"mods/sparkle.jar", "plugins/spark.jar.disabled", "mods/sparkly.jar"} {
		put(t, filepath.Join(p.game, name), "")
	}
	if p.hasSpark() {
		t.Fatal("探测到已禁用或其他插件")
	}
	for _, name := range []string{"mods/spark-1.10.53-fabric.jar", "plugins/spark.jar"} {
		file := filepath.Join(p.game, name)
		put(t, file, "")
		if !p.hasSpark() {
			t.Fatal(file)
		}
		must(t, os.Remove(file))
	}
}

func TestUnrecognizedCommandReplyFallsThrough(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	put(t, filepath.Join(p.game, "run.sh"), "java @libraries/net/neoforged/neoforge/21.1.265/unix_args.txt\n")
	started := make(chan struct{})
	g.onSend = func(cmd string) error {
		if cmd == "neoforge tps" {
			close(started)
			return addLine(p.logPath(), consoleInfo+"<Alex> Overall: 2.000 TPS (500.000 ms/tick)")
		}
		return addLine(p.logPath(), consoleInfo+"The game is running normally\n"+consoleInfo+"Target tick rate: 20.0 per second.\nAverage time per tick: 7.3ms (Target: 50.0ms)")
	}
	done := make(chan tickMetrics, 1)
	go func() { done <- p.sampleMetrics("world", g.Status(), worldReading{}) }()
	<-started
	if snapshot := p.currentMetrics("world", g.Status(), worldReading{}); snapshot.tps != nil {
		t.Fatal("等待期误接纳了聊天中的数值", snapshot)
	}
	result := <-done
	if !slices.Equal(g.sent, []string{"neoforge tps", "tick query"}) || result.msptSource != "tick query" {
		t.Fatal(result, g.sent)
	}
	checkMetric(t, result.mspt, 7.3)
}
