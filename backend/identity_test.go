package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestDashboardUsesProcessStartInSampleMilliseconds(t *testing.T) {
	p, game := testPanel(t)
	start := time.Now().Add(-2 * time.Minute).Truncate(time.Second)
	p.observed = observedGame{folder: game.folder, at: time.Now(), active: true, probed: true,
		status: gameStatus{Online: true, Managed: true, StartedAt: start.Unix()}}
	state, err := p.state(nil)
	must(t, err)
	if got := state["game"].(object)["startedAt"]; got != start.UnixMilli() {
		t.Fatalf("开服时间戳 %v，期望 %d 毫秒", got, start.UnixMilli())
	}
}

func TestDashboardRemembersOnlyConfirmedInactiveProcess(t *testing.T) {
	p, game := testPanel(t)
	status, _, err := p.observedStatus(game.folder, false)
	must(t, err)
	if status.LastInactiveAtMS != 0 {
		t.Fatal("单凭游戏未响应不能断定停服")
	}
	status, active, err := p.observedStatus(game.folder, true)
	must(t, err)
	if active || status.LastInactiveAtMS <= 0 {
		t.Fatal("没有记录已确认空闲的会话和存档", status.LastInactiveAtMS)
	}
	game.online = true
	p.observed.at = time.Now().Add(-time.Minute)
	state, err := p.state(nil)
	must(t, err)
	reported := state["game"].(object)
	if reported["startedAt"] != nil || reported["lastInactiveAt"] != status.LastInactiveAtMS {
		t.Fatal("未提供开服时刻的进程应保留停服边界", reported)
	}
}

func TestStateDistinguishesStoppedStartingAndUnresponsive(t *testing.T) {
	p, game := testPanel(t)
	for _, tc := range []struct {
		status gameStatus
		active bool
		state  string
		hint   string
	}{
		{gameStatus{}, false, "offline", "开服后可修改指令权限"},
		{gameStatus{Managed: true, AwaitingReady: true}, true, "starting", "开服完成后可修改指令权限"},
		{gameStatus{Managed: true}, true, "unresponsive", "服务端未响应"},
		{gameStatus{}, true, "unresponsive", "服务端未响应"},
		{gameStatus{Online: true, AwaitingReady: true}, true, "online", "尚未连接 FTB Ranks"},
	} {
		p.observed = observedGame{folder: game.folder, at: time.Now(), probed: true, active: tc.active, status: tc.status}
		state, err := p.state(nil)
		must(t, err)
		if got := state["game"].(object)["state"]; got != tc.state {
			t.Errorf("game.state = %v, want %s", got, tc.state)
		}
		if got := state["ranks"].(rankSnapshot).Message; got != tc.hint {
			t.Errorf("%s: ranks.message = %q, want %q", tc.state, got, tc.hint)
		}
	}
}

func TestConfiguredServerIdentity(t *testing.T) {
	p, _ := testPanel(t)
	props := filepath.Join(p.game, "server.properties")
	base := read(t, props)
	readIdentity := func() serverIdentity {
		t.Helper()
		state, err := p.state(nil)
		must(t, err)
		return state["identity"].(serverIdentity)
	}
	launcher := filepath.Join(p.game, "run.sh")
	const neo = "libraries/net/neoforged/neoforge/21.1.265/unix_args.txt"
	const forge = "libraries/net/minecraftforge/forge/1.20.1-47.3.0/unix_args.txt"
	put(t, filepath.Join(p.game, neo), "--fml.mcVersion 1.21.1\n--fml.neoForgeVersion 21.1.265\n")
	put(t, filepath.Join(p.game, forge), "--fml.mcVersion\n1.20.1\n--fml.forgeVersion=47.3.0\n")
	put(t, launcher, "# java @"+forge+"\njava @user_jvm_args.txt \"@"+neo+"\" \"$@\"\n")
	put(t, props, base+"motd : "+`\u00a7a\u661f\u6d77\uD83C\uDF1F | Minecraft 1.21.1\n欢迎`+"\n")
	if got := readIdentity(); got != (serverIdentity{Name: "星海🌟", Software: "Minecraft Java 1.21.1 · NeoForge 21.1.265", Platform: "neoforge", MinecraftVersion: "1.21.1"}) {
		t.Fatal(got)
	}
	put(t, props, base+"motd=春日\\\n  小岛 | 朋友服\n")
	put(t, launcher, "java @"+forge+" nogui\n")
	if got := readIdentity(); got != (serverIdentity{Name: "春日小岛 | 朋友服", Software: "Minecraft Java 1.20.1 · Forge 47.3.0", Platform: "forge", MinecraftVersion: "1.20.1"}) {
		t.Fatal(got)
	}
	must(t, os.Remove(launcher))
	put(t, p.logPath(), "[main/INFO]: Loading Minecraft 1.20.4 with Fabric Loader 0.15.7\n")
	if got := readIdentity(); got.Software != "Minecraft Java 1.20.4 · Fabric 0.15.7" {
		t.Fatal(got)
	}
	put(t, p.logPath(), "[main/INFO]: Starting minecraft server version 1.21.4\n")
	if got := readIdentity(); got.Software != "Minecraft Java 1.21.4" {
		t.Fatal(got)
	}
	put(t, p.logPath(), "")
	put(t, props, base)
	if got := readIdentity(); got != (serverIdentity{Name: "Minecraft 服务器", Software: "Minecraft Java", Platform: "java"}) {
		t.Fatal(got)
	}
}

func TestPublicNameAndExportedIdentity(t *testing.T) {
	for wire, expected := range map[string]string{
		`"§a新星 | Minecraft 1.21.1\n公告"`:                           "新星",
		`["新",{"text":"星","extra":[{"text":"服","color":"red"}]}]`: "新星服",
		`{"text":"别的服","hoverEvent":{"contents":"新星服"}}`:          "别的服",
		`{"text":"","color":"新星服"}`:                               "",
	} {
		if got := statusName(json.RawMessage(wire)); got != expected {
			t.Fatalf("%s → %q", wire, got)
		}
	}
	p, _ := testPanel(t)
	path := filepath.Join(p.game, "server.properties")
	put(t, path, read(t, path)+"motd=秋岛 </script>\nunrelated-option=PRIVATE_MARKER\n")
	put(t, filepath.Join(p.game, "run.sh"), "java @libraries/net/neoforged/neoforge/22.1/unix_args.txt\n")
	put(t, p.logPath(), " Mod List:\n  Minecraft 1.20.1 (minecraft)\n  Forge 47.3.0 (forge)\n[now] [Server thread/INFO] [net.minecraft.server.dedicated.DedicatedServer/]: Done (1.0s)!\n")
	b, filename, err := p.joinCheck()
	must(t, err)
	if filename != "秋岛 __script_-朋友进服自检.html" {
		t.Fatal(filename)
	}
	if strings.Contains(string(b), "PRIVATE_MARKER") || strings.Contains(string(b), "秋岛 </script>") {
		t.Fatal("自检页带入了内部配置或未转义的 HTML")
	}
	data := regexp.MustCompile(`<script id="baseline" type="application/json">([^<]+)</script>`).FindSubmatch(b)
	if len(data) != 2 {
		t.Fatal("缺少自检清单")
	}
	var baseline struct{ Identity serverIdentity }
	must(t, json.Unmarshal(data[1], &baseline))
	if baseline.Identity != (serverIdentity{Name: "秋岛 </script>", Software: "Minecraft Java 1.20.1 · Forge 47.3.0", Platform: "forge", MinecraftVersion: "1.20.1"}) {
		t.Fatal(baseline.Identity)
	}
}

func TestPaperBootstrapIdentity(t *testing.T) {
	p, _ := testPanel(t)
	put(t, p.logPath(), "[12:00:00 INFO]: [bootstrap] Loading Paper 1.21.1-125 (release) for Minecraft 1.21.1\n")
	if got := p.configuredBuild().identity("").Software; got != "Minecraft Java 1.21.1 · Paper 1.21.1-125" {
		t.Fatal(got)
	}
}
