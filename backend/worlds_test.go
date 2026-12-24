package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func put(t *testing.T, path, text string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	must(t, os.WriteFile(path, []byte(text), 0600))
}
func read(t *testing.T, path string) string {
	t.Helper()
	b, e := os.ReadFile(path)
	must(t, e)
	return string(b)
}
func addLine(path, text string) error {
	f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.WriteString(text + "\n")
	return errors.Join(e, f.Close())
}
func compressed(t *testing.T, text string) string {
	t.Helper()
	var b bytes.Buffer
	g := gzip.NewWriter(&b)
	_, e := io.WriteString(g, text)
	must(t, e)
	must(t, g.Close())
	return b.String()
}
func encode(t *testing.T, v any) string {
	t.Helper()
	b, e := json.Marshal(v)
	must(t, e)
	return string(b)
}

type fixtureGame struct {
	mu           sync.Mutex
	online       bool
	players      int
	folder       string
	sent         []string
	launches     int
	failLaunches int
	onSend       func(string) error
	onLaunch     func(string) error
}

func (f *fixtureGame) Status() gameStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return gameStatus{Online: f.online, Managed: f.online, PlayersKnown: f.online, Count: f.players, Limit: 20, Names: []string{}, Version: "1.21.1"}
}
func (f *fixtureGame) Session() (bool, error) { return f.Status().Online, nil }
func (f *fixtureGame) Holder(folder string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.online && folder == f.folder {
		return "123", nil
	}
	return "", nil
}
func (f *fixtureGame) Launch(dir string) error {
	f.mu.Lock()
	f.launches++
	if f.failLaunches > 0 {
		f.failLaunches--
		f.mu.Unlock()
		return errors.New("fixture startup failed")
	}
	cb := f.onLaunch
	f.mu.Unlock()
	if cb != nil {
		if e := cb(dir); e != nil {
			return e
		}
	}
	f.mu.Lock()
	f.online = true
	f.mu.Unlock()
	return nil
}
func (f *fixtureGame) Send(s string) error {
	f.mu.Lock()
	if !f.online {
		f.mu.Unlock()
		return errors.New("offline")
	}
	f.sent = append(f.sent, s)
	cb := f.onSend
	f.mu.Unlock()
	if cb != nil {
		if e := cb(s); e != nil {
			return e
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if s == "stop" || s == "execute unless entity @a run stop" && f.players == 0 {
		f.online = false
	}
	return nil
}
func testPanel(t *testing.T) (*panel, *fixtureGame) {
	t.Helper()
	base := t.TempDir()
	game := filepath.Join(base, "game")
	folder := filepath.Join(game, "world")
	put(t, filepath.Join(folder, "level.dat"), compressed(t, "\x0a\x00\x00\x0a\x00\x04Data\x00\x00"))
	put(t, filepath.Join(folder, "session.lock"), "lock")
	put(t, filepath.Join(game, "logs/latest.log"), "")
	must(t, os.MkdirAll(filepath.Join(game, "local"), 0700))
	put(t, filepath.Join(game, "user_jvm_args.txt"), "# preserve\n-Xms4G\n-Xmx12G # heap\n")
	put(t, filepath.Join(game, "ops.json"), "[]")
	put(t, filepath.Join(game, "server.properties"), "level-name=world\nview-distance=16\nsimulation-distance=12\ngamemode=survival\ndifficulty=hard\n")
	db, e := openHistory(filepath.Join(base, "history.db"))
	must(t, e)
	t.Cleanup(func() { db.Close() })
	f := &fixtureGame{folder: folder}
	return newPanel(game, db, 8765, f), f
}
func TestPowerStartupRollbackAndStaleWorld(t *testing.T) {
	p, g := testPanel(t)
	ctx := context.Background()
	_, _, e := p.action(ctx, object{"action": "restart-server", "current": "other"})
	if e == nil || p.busy() {
		t.Fatal("stale world accepted")
	}
	old := read(t, filepath.Join(p.game, "user_jvm_args.txt"))
	updates := map[string]string{"view-distance": "10", "simulation-distance": "8"}
	must(t, p.restartSettings("world", updates, &heapConfig{2048, 8192}, true))
	if !g.online || len(g.sent) != 0 || !strings.Contains(read(t, filepath.Join(p.game, "user_jvm_args.txt")), "-Xmx8G # heap") {
		t.Fatal("offline configuration")
	}
	must(t, p.power("world", "stop-server"))
	if g.online {
		t.Fatal("stop")
	}
	must(t, p.power("world", "start-server"))
	must(t, p.power("world", "restart-server"))
	g.failLaunches = 1
	if e := p.restartSettings("world", map[string]string{"view-distance": "20", "simulation-distance": "16"}, &heapConfig{1024, 4096}, false); e == nil || !g.online {
		t.Fatal("startup rollback", e)
	}
	settings, e := p.settings()
	must(t, e)
	if settings["view"] != "10" || settings["simulation"] != "8" || read(t, filepath.Join(p.game, "user_jvm_args.txt")) != strings.ReplaceAll(strings.ReplaceAll(old, "4G", "2G"), "12G", "8G") {
		t.Fatal(settings)
	}
	before := read(t, filepath.Join(p.game, "server.properties"))
	if p.properties(map[string]string{"level-name": "other", "unknown": "1"}) == nil || read(t, filepath.Join(p.game, "server.properties")) != before {
		t.Fatal("partly written properties")
	}
	for _, text := range []string{"-Xms2G\n-Xmx2G\n-Xmx4G", "-Xms4G -Xmx4G", "-Xms4096\n-Xmx4G"} {
		if _, _, e := heapFile(text, nil, nil); e == nil {
			t.Fatal(text)
		}
	}
	for _, x := range []any{true, 32.5, json.Number("2"), json.Number("33")} {
		if _, e := distances(object{"view": x, "simulation": json.Number("12")}); e == nil {
			t.Fatal(x)
		}
	}
}

const savedLine = "[now] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: Saved the game"

func TestLiveRulesFlightAndSave(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	base := object{"mode": "survival", "difficulty": "hard", "keepInventory": true, "allowFlight": false, "protectExplosionBlocks": false}
	path := filepath.Join(p.game, "local/panel-world-rules.json")
	stamp := time.Now().Add(-time.Second).Truncate(time.Second)
	writeSample := func(r object) {
		data := maps.Clone(r)
		data["world"] = "world"
		data["savedAllowFlight"] = r["allowFlight"]
		put(t, path, encode(t, data))
		must(t, os.Chtimes(path, stamp, stamp))
	}
	writeSample(base)
	desired := maps.Clone(base)
	desired["allowFlight"] = true
	g.onSend = func(cmd string) error {
		if cmd != "data modify storage mc_panel:settings allowFlight set value 1b" {
			return errors.New(cmd)
		}
		writeSample(desired)
		return nil
	}
	must(t, p.saveRules(object{"current": "world", "rules": desired, "previous": base}))
	if len(g.sent) != 1 || !strings.Contains(read(t, filepath.Join(p.game, "server.properties")), "allow-flight=true") {
		t.Fatal(g.sent)
	}
	next := maps.Clone(desired)
	next["difficulty"] = "normal"
	g.onSend = func(cmd string) error {
		if cmd == "save-all flush" {
			go func() {
				time.Sleep(20 * time.Millisecond)
				data := maps.Clone(next)
				data["world"] = "world"
				data["savedAllowFlight"] = true
				b, _ := json.Marshal(data)
				_ = atomicWrite(path, b)
			}()
			return addLine(p.logPath(), savedLine)
		}
		return nil
	}
	if e := p.saveRules(object{"current": "world", "rules": next, "previous": base}); e == nil {
		t.Fatal("stale snapshot")
	}
	must(t, p.saveRules(object{"current": "world", "rules": next, "previous": desired}))
	if !slices.Equal(g.sent[1:], []string{"difficulty normal", "save-all flush"}) {
		t.Fatal(g.sent)
	}
}
func TestNewWorldConfirmsSaveBeforeRetiring(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	original := g.folder
	g.onLaunch = func(dir string) error {
		config, e := p.settings()
		if e != nil {
			return e
		}
		g.folder = filepath.Join(dir, config["name"])
		put(t, filepath.Join(g.folder, "level.dat"), "generated")
		return nil
	}
	g.onSend = func(cmd string) error {
		switch cmd {
		case "gamerule keepInventory true":
			return addLine(p.logPath(), "[now] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: Gamerule keepInventory is now set to: true")
		case "save-all flush":
			return addLine(p.logPath(), savedLine)
		}
		return nil
	}
	dest := filepath.Join(filepath.Dir(p.game), "trash")
	must(t, p.newWorld("world", func(old string) error {
		if old != original || g.folder == original || !exists(filepath.Join(g.folder, "level.dat")) {
			t.Fatal("wrong world")
		}
		return os.Rename(old, dest)
	}))
	if !exists(filepath.Join(dest, "level.dat")) || !g.online || !slices.Equal(g.sent, []string{"stop", "gamerule keepInventory true", "save-all flush"}) {
		t.Fatal(g.sent)
	}
}
func TestNewWorldWhileStoppedKeepsSeedAndRollsBackWithoutStarting(t *testing.T) {
	p, g := testPanel(t)
	original := g.folder
	g.failLaunches = 1
	if e := p.newWorldWithSeed("world", "12345", func(string) error { t.Fatal("不应归档"); return nil }); e == nil || g.online {
		t.Fatal("停服新档失败后不应开服", e)
	}
	props := read(t, filepath.Join(p.game, "server.properties"))
	if !strings.Contains(props, "level-name=world") || strings.Contains(props, "level-seed=12345") || slices.Contains(g.sent, "stop") {
		t.Fatal("失败后须恢复原存档名和种子", props, g.sent)
	}
	g.onLaunch = func(dir string) error {
		config, e := p.settings()
		if e != nil {
			return e
		}
		g.folder = filepath.Join(dir, config["name"])
		put(t, filepath.Join(g.folder, "level.dat"), "generated")
		return nil
	}
	g.onSend = func(cmd string) error {
		switch cmd {
		case "gamerule keepInventory true":
			return addLine(p.logPath(), "[now] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: Gamerule keepInventory is now set to: true")
		case "save-all flush":
			return addLine(p.logPath(), savedLine)
		}
		return nil
	}
	dest := filepath.Join(filepath.Dir(p.game), "trash")
	must(t, p.newWorldWithSeed("world", "12345", func(old string) error {
		if old != original {
			t.Fatal("wrong world")
		}
		return os.Rename(old, dest)
	}))
	props = read(t, filepath.Join(p.game, "server.properties"))
	if !g.online || !strings.Contains(props, "level-seed=12345") || !slices.Equal(g.sent, []string{"gamerule keepInventory true", "save-all flush"}) {
		t.Fatal("停服时应直接生成新档", props, g.sent)
	}
	for _, bad := range []any{3, "一\n二", strings.Repeat("种", 65)} {
		if _, e := worldSeed(bad); e == nil {
			t.Fatal("应拒绝种子", bad)
		}
	}
	if seed, e := worldSeed("  -42 "); e != nil || seed != "-42" {
		t.Fatal(seed, e)
	}
}

func TestNewWorldWithBlankSeedDropsPreviousSeed(t *testing.T) {
	p, g := testPanel(t)
	must(t, p.properties(map[string]string{"level-seed": "12345"}))
	launched := ""
	g.onLaunch = func(string) error {
		launched = read(t, filepath.Join(p.game, "server.properties"))
		return errors.New("到此为止")
	}
	if e := p.newWorld("world", func(string) error { return nil }); e == nil {
		t.Fatal("启动失败应报错")
	}
	if !strings.Contains(launched, "level-seed=\n") {
		t.Fatal("留空种子时沿用了旧种子", launched)
	}
	if props := read(t, filepath.Join(p.game, "server.properties")); !strings.Contains(props, "level-seed=12345") {
		t.Fatal("失败后须恢复原种子", props)
	}
}

func TestSaveStartupOnlyWritesFilesWithoutLaunching(t *testing.T) {
	p, g := testPanel(t)
	ctx := context.Background()
	body := object{"action": "save-startup", "current": "world", "saveOnly": true, "view": json.Number("10"), "simulation": json.Number("8"),
		"heap": object{"initialMiB": json.Number("2048"), "maxMiB": json.Number("6144")}}
	code, _, e := p.action(ctx, body)
	must(t, e)
	props := read(t, filepath.Join(p.game, "server.properties"))
	if code != 200 || g.launches != 0 || g.online || !strings.Contains(read(t, filepath.Join(p.game, "user_jvm_args.txt")), "-Xmx6G # heap") ||
		!strings.Contains(props, "view-distance=10") || !strings.Contains(props, "simulation-distance=8") {
		t.Fatal("只保存不应开服", code, g.launches, props)
	}
	g.online = true
	_, _, e = p.action(ctx, object{"action": "save-distances", "current": "world", "saveOnly": true, "view": json.Number("12"), "simulation": json.Number("9")})
	must(t, e)
	if g.launches != 0 || len(g.sent) != 0 || !strings.Contains(read(t, filepath.Join(p.game, "server.properties")), "view-distance=12") {
		t.Fatal("运行中只保存不应重启", g.sent)
	}
	if _, _, e = p.action(ctx, object{"action": "save-startup", "current": "other", "saveOnly": true, "heap": object{"initialMiB": json.Number("1024"), "maxMiB": json.Number("2048")}}); e == nil {
		t.Fatal("过期的存档名应被拒绝")
	}
}

func TestBackupRestoreAndFailedLaunch(t *testing.T) {
	p, g := testPanel(t)
	player := filepath.Join(g.folder, "playerdata/test.dat")
	put(t, player, "earlier")
	put(t, filepath.Join(g.folder, "dimensions/example/region/r.0.mca"), "chunks")
	g.online = true
	g.onSend = func(cmd string) error {
		if cmd == "save-all flush" {
			return addLine(p.logPath(), savedLine)
		}
		return nil
	}
	must(t, p.backup("world"))
	points, e := p.pointsList()
	must(t, e)
	id := str(points["points"].([]object)[0]["id"])
	if !slices.Equal(g.sent, []string{"save-off", "save-all flush", "save-on"}) || exists(p.autosavePath()) {
		t.Fatal(g.sent)
	}
	put(t, player, "later")
	if e = p.restore("world", id, false); e == nil || len(g.sent) != 3 {
		t.Fatal("stale confirmation")
	}
	if runtime.GOOS == "windows" {
		if e := p.restore("world", id, true); e == nil || !g.online || len(g.sent) != 3 {
			t.Fatal("不支持的恢复必须在停服前拒绝", e)
		}
		return
	}
	g.failLaunches = 1
	if e = p.restore("world", id, true); e == nil || !g.online || read(t, player) != "later" {
		t.Fatal("rollback", e)
	}
	must(t, p.power("world", "stop-server"))
	must(t, p.restore("world", id, false))
	if g.online || read(t, player) != "earlier" || exists(filepath.Join(g.folder, "session.lock")) {
		t.Fatal("offline restore")
	}
	points, e = p.pointsList()
	must(t, e)
	items := points["points"].([]object)
	if len(items) != 3 || points["damaged"] != 0 {
		t.Fatal(points)
	}
	var safety int
	for _, pt := range items {
		if pt["reason"] == "before-restore" {
			path, e := p.pointPath(str(pt["id"]))
			must(t, e)
			z, e := zip.OpenReader(path)
			must(t, e)
			r, e := z.Open("playerdata/test.dat")
			must(t, e)
			b, e := io.ReadAll(r)
			r.Close()
			z.Close()
			must(t, e)
			if string(b) != "later" {
				t.Fatal(string(b))
			}
			safety++
		}
	}
	if safety != 2 {
		t.Fatal(safety)
	}
}
func TestRankGuardsAndAcknowledgement(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	ops := filepath.Join(p.game, "ops.json")
	put(t, ops, `[{"uuid":"one","name":"Alex","level":4},{"uuid":"two","name":"Other","level":3}]`)
	dir := filepath.Join(p.game, "local")
	put(t, filepath.Join(dir, "panel-ranks.json"), `{"world":"world","session":"s1","catalog":{"teleport":[]},"members":[]}`)
	req := filepath.Join(dir, "panel-rank-request.json")
	prior := []any{json.Number("4"), nil}
	b := object{"current": "world", "session": "s1", "uuid": "one", "previous": prior, "commands": []any{"teleport"}, "replaceOp": true}
	for _, edit := range []object{{"replaceOp": false}, {"session": "old"}, {"current": "other"}, {"commands": []any{}}, {"commands": []any{"op"}}, {"previous": []any{nil, nil}}, {"uuid": "unknown"}} {
		bad := maps.Clone(b)
		maps.Copy(bad, edit)
		if _, e := p.saveRank(bad); e == nil || exists(req) {
			t.Fatal(edit)
		}
	}
	var check sync.WaitGroup
	check.Add(1)
	go func() {
		defer check.Done()
		for range 500 {
			var r object
			if readJSON(req, &r) == nil {
				if r["previous"] != "[4,null]" || r["uuid"] != "one" {
					t.Error("unexpected mailbox")
				}
				if e := atomicWrite(ops, []byte(`[{"uuid":"two","name":"Other","level":3}]`)); e != nil {
					t.Error(e)
				}
				out, _ := json.Marshal(object{"ticket": r["ticket"], "error": ""})
				if e := atomicWrite(filepath.Join(dir, "panel-rank-result.json"), out); e != nil {
					t.Error(e)
				}
				return
			}
			time.Sleep(4 * time.Millisecond)
		}
		t.Error("missing request")
	}()
	msg, e := p.saveRank(b)
	check.Wait()
	must(t, e)
	if !strings.Contains(msg, "Alex") || exists(req) {
		t.Fatal(msg)
	}
	remaining, e := p.operators()
	must(t, e)
	if len(remaining) != 1 || remaining[0]["name"] != "Other" {
		t.Fatal(remaining)
	}
}

func TestNewWorldSurvivesRenamedGamerule(t *testing.T) {
	for _, known := range []bool{true, false} {
		p, g := testPanel(t)
		g.online = true
		g.onLaunch = func(string) error {
			settings, err := p.settings()
			must(t, err)
			g.folder = filepath.Join(p.game, settings["name"])
			put(t, filepath.Join(g.folder, "level.dat"), read(t, filepath.Join(p.game, "world", "level.dat")))
			return nil
		}
		replies := map[string]string{"save-all flush": "Saved the game"}
		if known {
			replies["gamerule keep_inventory true"] = "Gamerule minecraft:keep_inventory is now set to: true"
		}
		g.onSend = replyTo(p, replies)
		must(t, p.newWorld("world", func(path string) error { return os.Rename(path, path+"-retired") }))
		if !g.online || strings.Contains(p.getProgress(), "没能确认") == known {
			t.Fatal(known, p.getProgress())
		}
	}
}
