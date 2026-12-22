package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOptionalExtensionsReflectLiveDataAndEdition(t *testing.T) {
	p, game := testPanel(t)
	query := url.Values{"extensions": {"1"}, "access": {"0"}}
	state, err := p.state(query)
	must(t, err)
	states := state["extensions"].(map[string]string)
	if states["network"] != "missing" || states["rules"] != "missing" || states["ranks"] != "missing" || states["chunky"] != "missing" {
		t.Fatal(states)
	}
	if _, ok := state["backups"]; ok || state["ops"] != nil || state["ranks"] != nil || state["chunky"] != nil {
		t.Fatal("扩展页请求读取了额外目录", state)
	}
	for _, script := range []string{"panel_player_network.js", "panel_rank_bridge.js", "panel_chunky.js"} {
		put(t, filepath.Join(p.game, "kubejs/server_scripts", script), "")
	}
	state, err = p.state(query)
	must(t, err)
	for _, status := range state["extensions"].(map[string]string) {
		if status != "offline" {
			t.Fatal("停服时报告了错误的连接状态", status)
		}
	}
	game.online = true
	p.observed.at = time.Time{}
	local := filepath.Join(p.game, "local")
	put(t, filepath.Join(local, "panel-player-network.json"), "[]")
	put(t, filepath.Join(local, "panel-ranks.json"), `{"world":"other","session":"old"}`)
	put(t, filepath.Join(local, "panel-chunky-status.json"), `{"world":"world","session":"live","installed":false}`)
	state, err = p.state(query)
	must(t, err)
	states = state["extensions"].(map[string]string)
	if states["network"] != "connected" || states["rules"] != "waiting" || states["ranks"] != "waiting" || states["chunky"] != "missing" {
		t.Fatal(states)
	}
	put(t, filepath.Join(local, "panel-world-rules.json"), `{"world":"world","mode":"survival","difficulty":"hard","keepInventory":false}`)
	put(t, filepath.Join(local, "panel-ranks.json"), `{"world":"world","session":"live"}`)
	put(t, filepath.Join(local, "panel-chunky-status.json"), `{"world":"world","session":"live","installed":true}`)
	state, err = p.state(query)
	must(t, err)
	for _, status := range state["extensions"].(map[string]string) {
		if status != "connected" {
			t.Fatal("有效的实时数据未接入", status)
		}
	}
	stale := time.Now().Add(-time.Minute)
	must(t, os.Chtimes(filepath.Join(local, "panel-world-rules.json"), stale, stale))
	state, err = p.state(query)
	must(t, err)
	if state["extensions"].(map[string]string)["rules"] != "waiting" {
		t.Fatal("把过期规则标为已连接")
	}
	state, err = p.state(url.Values{"chunky": {"1"}, "access": {"0"}})
	must(t, err)
	if state["chunky"].(object)["ready"] != true || state["backups"] != nil {
		t.Fatal("世界页应只读取预生成任务")
	}
	must(t, os.Remove(filepath.Join(p.game, "kubejs/server_scripts/panel_player_network.js")))
	put(t, filepath.Join(local, "panel-chunky-status.json"), `{"world":"world","session":"live","installed":true,"fault":"API unavailable"}`)
	state, err = p.state(query)
	must(t, err)
	states = state["extensions"].(map[string]string)
	if states["rules"] != "unknown" || states["network"] != "connected" || states["chunky"] != "fault" {
		t.Fatal("应区分旧快照、仍在采集的自定义脚本与桥接故障", states)
	}
	p.control = &localGame{edition: "bedrock"}
	for _, status := range p.extensionStates("world", true, true, true, object{"ready": true}) {
		if status != "unsupported" {
			t.Fatal("其他版本出现 Java 扩展", status)
		}
	}
}

func TestEmptyBackupWaitsAndRecoversFromLastMomentLogin(t *testing.T) {
	p, g := testPanel(t)
	g.online, g.players = true, 1
	plan := &p.backupPlan
	plan.state = object{"id": "backup", "phase": "waiting"}
	attempts := 0
	g.onSend = func(cmd string) error {
		switch {
		case cmd == "execute unless entity @a run save-all flush":
			attempts++
			if attempts == 1 {
				return addLine(p.logPath(), joinLog)
			}
			return addLine(p.logPath(), savedLine)
		case strings.HasPrefix(cmd, "data get storage "):
			marker := strings.TrimPrefix(cmd, "data get storage ")
			return addLine(p.logPath(), strings.Replace(savedLine, "Saved the game", "Storage "+marker+" has the following contents: {}", 1))
		case cmd == "save-off" || cmd == "save-on":
			return nil
		default:
			return errors.New("unexpected command: " + cmd)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ch := make(chan error, 1)
	go func() {
		ch <- p.watchEmpty(ctx, plan, g.folder, "123", "backup", logCursor{}, 8*time.Millisecond, 3*time.Millisecond)
	}()
	time.Sleep(24 * time.Millisecond)
	g.mu.Lock()
	early := len(g.sent)
	g.players = 0
	g.mu.Unlock()
	if early != 0 {
		t.Fatal("saved while occupied")
	}
	must(t, <-ch)
	list, e := p.pointsList()
	must(t, e)
	points := list["points"].([]object)
	if plan.snapshot()["phase"] != "done" || attempts != 2 || len(points) != 1 || points[0]["reason"] != "empty" || !g.Status().Online || g.launches != 0 {
		t.Fatal(plan.snapshot(), points, attempts, g.sent)
	}
	if e = p.backupWorld("world", "999", "empty"); e == nil {
		t.Fatal("backed up a different process")
	}
	ctx2, stop := context.WithCancel(context.Background())
	defer stop()
	must(t, p.schedule(ctx2, "world", plan))
	if e = p.schedule(ctx2, "world", plan); e == nil {
		t.Fatal("duplicate backup plan")
	}
	must(t, plan.cancel(str(plan.snapshot()["id"])))
}

func TestChunkyRequestsRequireLiveMatchingBridge(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	cmd := object{"action": "start-chunky", "current": "world", "session": "live", "x": json.Number("-42"), "z": json.Number("5"), "radius": json.Number("160")}
	if p.changeChunky(cmd) == nil {
		t.Fatal("no bridge")
	}
	put(t, filepath.Join(p.game, "kubejs/server_scripts/panel_chunky.js"), "// installed")
	status := filepath.Join(p.game, "local/panel-chunky-status.json")
	bridge := object{"session": "live", "world": "world", "installed": false}
	put(t, status, encode(t, bridge))
	if s := p.chunkyState("world", true); s["ready"] != false || !strings.Contains(str(s["message"]), "未安装 Chunky") {
		t.Fatal(s)
	}
	if p.changeChunky(cmd) == nil {
		t.Fatal("missing mod")
	}
	bridge["installed"] = true
	put(t, status, encode(t, bridge))
	cmd["session"] = "stale"
	if p.changeChunky(cmd) == nil {
		t.Fatal("stale session accepted")
	}
	cmd["session"] = "live"
	for _, v := range []json.Number{"0", "-1", "1.1", "29999984", "99999999999999999999"} {
		cmd["radius"] = v
		if p.changeChunky(cmd) == nil {
			t.Fatal("bad region", v)
		}
	}
	cmd["radius"] = json.Number("160")
	request := filepath.Join(p.game, "local/panel-chunky-request.json")
	ch := make(chan error, 1)
	go func() { ch <- p.changeChunky(cmd) }()
	deadline := time.Now().Add(time.Second)
	var req object
	for readJSON(request, &req) != nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if req["x"] != cmd["x"] || req["radius"] != cmd["radius"] || req["session"] != "live" || str(req["ticket"]) == "" {
		t.Fatal(req)
	}
	bridge["ticket"] = req["ticket"]
	bridge["job"] = object{"id": req["ticket"], "phase": "waiting"}
	must(t, atomicWrite(status, []byte(encode(t, bridge))))
	must(t, <-ch)
	if exists(request) {
		t.Fatal("request not consumed")
	}
	cmd["action"], cmd["id"] = "cancel-chunky", "obsolete"
	if p.changeChunky(cmd) == nil {
		t.Fatal("stale cancellation")
	}
	hold := filepath.Join(p.game, "local/panel-chunky-backup.json")
	held := make(chan func(), 1)
	go func() { release, e := p.holdChunky("world"); ch <- e; held <- release }()
	deadline = time.Now().Add(2 * time.Second)
	var lease object
	for readJSON(hold, &lease) != nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if str(lease["id"]) == "" {
		t.Fatal("backup didn't request pause")
	}
	bridge["backup"] = lease["id"]
	must(t, atomicWrite(status, []byte(encode(t, bridge))))
	must(t, <-ch)
	(<-held)()
	if exists(hold) {
		t.Fatal("stale backup pause")
	}
	old := time.Now().Add(-time.Minute)
	must(t, os.Chtimes(status, old, old))
	if p.chunkyState("world", true)["ready"] == true {
		t.Fatal("stale bridge")
	}
	if p.chunkyState("world", false)["ready"] == true {
		t.Fatal("offline controls")
	}
}
