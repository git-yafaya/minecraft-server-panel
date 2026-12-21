package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const warnLog = "[0512月2026 01:52:13.624] [Server thread/WARN] [net.minecraft.server.MinecraftServer/]: Can't keep up! Is the server overloaded? Running 2201ms or 44 ticks behind"
const dropLog = "[0512月2026 01:52:13.624] [Server thread/INFO] [net.minecraft.server.network.ServerGamePacketListenerImpl/]: 小王 lost connection: Timed out"
const joinLog = "[0512月2026 01:52:13.624] [Server thread/INFO] [net.minecraft.server.players.PlayerList/]: 小王[/127.0.0.1:50100] logged in with entity id 12 at (0.0, 64.0, 1.0)"

func TestLogsRotationPartialArchiveAndContext(t *testing.T) {
	p, _ := testPanel(t)
	path := p.logPath()
	put(t, path, "<Alex> "+warnLog+"\n"+strings.Replace(warnLog, "thread/WARN", "thread/INFO", 1)+"\n"+warnLog[:55])
	ui, e := p.logUpdate("", false)
	must(t, e)
	if len(ui["lines"].([]string)) != 2 {
		t.Fatal(ui)
	}
	cur, rows, e := logEvents(path, logCursor{})
	must(t, e)
	if len(rows) != 0 {
		t.Fatal(rows)
	}
	must(t, addLine(path, warnLog[55:]))
	must(t, addLine(path, dropLog))
	must(t, addLine(path, joinLog))
	ui, e = p.logUpdate(str(ui["cursor"]), false)
	must(t, e)
	if ui["reset"] != false || len(ui["lines"].([]string)) != 3 {
		t.Fatal(ui)
	}
	cur, rows, e = logEvents(path, cur)
	must(t, e)
	if len(rows) != 3 || rows[0].ticks != 44 || rows[1].reason != "Timed out" || rows[2].name != "小王" {
		t.Fatal(rows)
	}
	if _, ok := parseEvent(strings.Replace(warnLog, "0512月", "3111月", 1)); ok {
		t.Fatal("invalid day")
	}
	must(t, os.Rename(path, path+".old"))
	archive := filepath.Join(filepath.Dir(path), "2026-12-05-1.log.gz")
	put(t, archive, compressed(t, "before\n"+warnLog+"\nafter\n"+dropLog+"\n"+joinLog+"\n"))
	put(t, path, "new\n")
	ui, e = p.logUpdate(str(ui["cursor"]), false)
	must(t, e)
	if ui["reset"] != true {
		t.Fatal(ui)
	}
	got := logContext(path, rows[0])
	if got == nil || got["index"] != 1 || got["source"] != filepath.Base(archive) {
		t.Fatal(got)
	}
	indexed, backfill := archivedEvents(path, nil, time.UnixMilli(rows[0].at))
	if len(backfill) != 2 {
		t.Fatal(backfill)
	}
	_, again := archivedEvents(path, indexed, time.UnixMilli(rows[0].at))
	if len(again) != 0 {
		t.Fatal(again)
	}
	_, rows, e = logEvents(path, cur)
	must(t, e)
	if len(rows) != 0 {
		t.Fatal(rows)
	}
}
func TestLegacySQLitePlayerReconnectAndRetention(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, e := sql.Open("sqlite3", path)
	must(t, e)
	at := time.Now().UnixMilli() - 120000
	_, e = db.Exec("CREATE TABLE samples(at INTEGER PRIMARY KEY,tps REAL,mspt REAL,rssMiB REAL)")
	must(t, e)
	_, e = db.Exec("INSERT INTO samples VALUES(?,12.5,NULL,NULL)", at-45000)
	must(t, e)
	must(t, db.Close())
	db, e = openHistory(path)
	must(t, e)
	defer db.Close()
	p := panel{db: db}
	route := "枣庄"
	ms := 48
	tps := 19.9
	record := func(offset int64, events ...logEvent) {
		now := at + offset
		tpsAt := now - 1
		must(t, p.record(now+2000, measurement{linksAt: now, links: map[string]linkSample{"小王": {&ms, &route}}, tps: &tps, tpsAt: &tpsAt}, events))
	}
	var oldCount *int
	must(t, db.QueryRow("SELECT players FROM samples WHERE at=?", at-45000).Scan(&oldCount))
	if oldCount != nil {
		t.Fatal("旧采样不能推断在线人数")
	}
	zero := 0
	must(t, p.record(at-30000, measurement{players: &zero}, nil))
	must(t, db.QueryRow("SELECT players FROM samples WHERE at=?", at-30000).Scan(&oldCount))
	if oldCount == nil || *oldCount != 0 {
		t.Fatal("在线空服应实测为零")
	}
	record(-20000)
	record(15000, logEvent{at: at - 15000, name: "小王", reason: "previous"}, logEvent{at: at, name: "小王"}, logEvent{at: at + 7000, behind: 2000, ticks: 40})
	drop := at + 50000
	must(t, p.record(drop+1000, measurement{}, []logEvent{{at: drop, name: "小王", reason: "Timed out"}, {at: drop, name: "小王", reason: "Timed out"}}))
	closed, e := p.disconnect("小王", drop, drop+1000)
	must(t, e)
	if len(closed["player"].([]object)) != 1 || len(closed["server"].([]object)) < 3 || len(closed["warnings"].([]object)) != 1 {
		t.Fatal(closed)
	}
	recent, e := p.recentDisconnects(drop + 1000)
	must(t, e)
	if *recent["total"].(*int64) != 2 {
		t.Fatal(recent)
	}
	if joins := recent["joins"].([]object); len(joins) != 1 || joins[0]["name"] != "小王" {
		t.Fatal("动态须包含进服记录", recent["joins"])
	}
	live, e := p.playerHistory("小王", 15, drop+1000)
	must(t, e)
	if *live["closedAt"].(*int64) != drop {
		t.Fatal(live)
	}
	record(65000, logEvent{at: drop + 5000, name: "小王"})
	live, e = p.playerHistory("小王", 15, drop+20000)
	must(t, e)
	if live["closedAt"].(*int64) != nil || len(live["player"].([]object)) != 1 {
		t.Fatal(live)
	}
	must(t, p.record(drop+dayMS+99999, measurement{}, nil))
	expired, e := p.disconnect("小王", drop, drop+dayMS+99999)
	must(t, e)
	if expired != nil {
		t.Fatal(expired)
	}
}

func TestOnlineSessionStarts(t *testing.T) {
	p, _ := testPanel(t)
	started := time.Now().Unix() - 120
	base := started * 1000
	names := []string{"重连", "已掉线", "前次进程", "无记录", "同刻"}
	must(t, p.record(base+60000, measurement{}, []logEvent{
		{at: base - 20, name: "前次进程"}, {at: base + 1, name: "重连"},
		{at: base + 2, name: "重连", reason: "Timed out"}, {at: base + 3, name: "重连"},
		{at: base + 4, name: "已掉线"}, {at: base + 5, name: "已掉线", reason: "Disconnected"},
		{at: base + 6, name: "名单之外"}, {at: base + 7, name: "同刻"}, {at: base + 7, name: "同刻", reason: "Disconnected"},
	}))
	joins, e := p.onlineJoins(names, started, base+60000)
	must(t, e)
	if len(joins) != 1 || joins["重连"] != base+3 {
		t.Fatalf("返回了错误的本次在线起点：%v", joins)
	}
	joins, e = p.onlineJoins(names, 0, base+60000)
	must(t, e)
	if len(joins) != 0 {
		t.Fatalf("无法核对进程起点时返回了时长：%v", joins)
	}
}

func zipFixture(t *testing.T, path, comment string, files map[string]string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	f, e := os.Create(path)
	must(t, e)
	z := zip.NewWriter(f)
	must(t, z.SetComment(comment))
	for key, body := range files {
		entry, e := z.Create(key)
		must(t, e)
		_, e = io.WriteString(entry, body)
		must(t, e)
	}
	must(t, z.Close())
	must(t, f.Close())
}
func TestRejectedRestoreBeforeStopAndBackupFailure(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	id := "20261205-000000-aabbccdd"
	path := filepath.Join(p.pointDir(), id+".zip")
	level := read(t, filepath.Join(g.folder, "level.dat"))
	meta := `{"format":1,"at":1,"world":"world","reason":"manual"}`
	zipFixture(t, path, meta, map[string]string{"level.dat": level, "session.lock": "old process lock"})
	if e := p.restore("world", id, true); e == nil || !g.online || len(g.sent) != 0 {
		t.Fatal("invalid archive was used", e)
	}
	zipFixture(t, path, meta, map[string]string{"level.dat": "corrupt"})
	if e := p.restore("world", id, true); e == nil || len(g.sent) != 0 {
		t.Fatal("bad NBT", e)
	}
	put(t, path, "broken")
	lst, e := p.pointsList()
	must(t, e)
	if lst["damaged"] != 1 {
		t.Fatal(lst)
	}
	if _, e = p.pointPath("../world"); e == nil {
		t.Fatal("bad point ID")
	}
	g.online = false
	must(t, os.Symlink(filepath.Join(g.folder, "level.dat"), filepath.Join(g.folder, "linked-file")))
	if e = p.backup("world"); e == nil {
		t.Fatal("captured symlink")
	}
	if read(t, filepath.Join(g.folder, "level.dat")) != level {
		t.Fatal("changed world")
	}
}

const sampleProfile = "Time span: 10000 ms\nTick span: 200 ticks\n[00] tick(200/1) - 20.00%/20.00%\n[01] | levels(200/1) - 80.00%/16.00%\n[02] |   | entities(200/1) - 62.50%/10.00%\n[02] |   | chunks(200/1) - 37.50%/6.00%\n[01] | misc(200/1) - 20.00%/4.00%\n[00] nextTickWait(200/1) - 80.00%/80.00%\n"

func TestProfileCaptureAndExactOverlap(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	zipFixture(t, filepath.Join(p.game, "debug/profiling/sample.zip"), "", map[string]string{"server/profiling.txt": sampleProfile, "server/metrics/ticking.csv": "@tick,ticktime\n1,5.0E7\n2,1.12E8\n"})
	begin := "[0512月2026 05:00:00.000] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: Started 10 second performance profiling run"
	end := "[0512月2026 05:00:10.000] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: Stopped performance profiling after 10.00 second(s)"
	created := "[0512月2026 05:00:15.000] [IO-Worker-1/INFO] [net.minecraft.server.MinecraftServer/]: Created debug report in sample.zip"
	var run profileRun
	must(t, run.observe(strings.Replace(begin, "Started", "<Alex> Started", 1)))
	must(t, run.observe(created))
	if run.at != 0 || run.file != "" {
		t.Fatal(run)
	}
	must(t, run.observe(begin))
	must(t, run.observe(end))
	must(t, run.observe(strings.Replace(created, "sample.zip", "../bad.zip", 1)))
	if run.file != "" {
		t.Fatal(run)
	}
	g.onSend = func(cmd string) error {
		if cmd != "perf start" {
			return errors.New(cmd)
		}
		return addLine(p.logPath(), strings.Join([]string{begin, end, created}, "\n"))
	}
	must(t, p.captureProfile("world"))
	now := run.end + 3000
	must(t, p.record(now+1, measurement{}, []logEvent{{at: now, behind: 4000, ticks: 80}, {at: now + 1, behind: 1, ticks: 1}}))
	data, e := p.incident(now, now+1)
	must(t, e)
	reports := data["profiles"].([]object)
	if len(reports) != 1 || reports[0]["longestMs"] != 112.0 || reports[0]["idlePct"] != 80.0 {
		t.Fatal(reports)
	}
	hot := reports[0]["hot"].([]any)
	if len(hot) != 3 || hot[0].(map[string]any)["share"] != 50.0 {
		t.Fatal(hot)
	}
	data, e = p.incident(now+1, now+1)
	must(t, e)
	if len(data["profiles"].([]object)) != 0 {
		t.Fatal(data)
	}
}
func TestMaintenanceDeadlineAndCancellation(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	must(t, p.schedule(ctx, "world", &p.plan))
	id := str(p.plan.snapshot()["id"])
	if e := p.schedule(ctx, "world", &p.plan); e == nil {
		t.Fatal("duplicate plan")
	}
	if e := p.plan.cancel("stale"); e == nil {
		t.Fatal("stale ticket")
	}
	must(t, p.plan.cancel(id))
	if p.plan.snapshot()["phase"] != "cancelled" {
		t.Fatal("cancel")
	}
	p.plan.mu.Lock()
	p.plan.state = object{"id": "new", "phase": "waiting"}
	p.plan.mu.Unlock()
	must(t, addLine(p.logPath(), joinLog))
	must(t, p.watchEmpty(ctx, &p.plan, g.folder, "123", "new", logCursor{}, 8*time.Millisecond, 3*time.Millisecond))
	if p.plan.snapshot()["phase"] != "done" || len(g.sent) != 1 || g.sent[0] != "execute unless entity @a run stop" || g.launches != 1 {
		t.Fatal(p.plan.snapshot(), g.sent)
	}
	g.onSend = func(cmd string) error { g.mu.Lock(); g.players = 1; g.mu.Unlock(); return nil }
	if e := p.stopWorld(g.folder, true); !errors.Is(e, errPlayersJoined) || !g.online {
		t.Fatal(e)
	}
	must(t, p.schedule(ctx, "world", &p.plan))
	id = str(p.plan.snapshot()["id"])
	must(t, p.plan.cancel(id))
}
func TestHTTPActionsAndOfflineSelfcheck(t *testing.T) {
	p, g := testPanel(t)
	handler := p.httpHandler(context.Background())
	request := func(method, path, body, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:8765"+path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	const local = "http://127.0.0.1:8765"
	if got := request("GET", "/api/state?backups=1&disconnects=1", "", ""); got.Code != 200 || !strings.Contains(got.Body.String(), `"processActive":false`) {
		t.Fatal(got.Body.String())
	}
	for _, path := range []string{"/api/performance?minutes=15&minutes=60", "/api/player-history?name=Alex&minutes=1440", "/api/disconnect?name=Alex&at=no", "/api/performance/warning?at=-1"} {
		if r := request("GET", path, "", ""); r.Code != 400 {
			t.Fatalf("%s: %d", path, r.Code)
		}
	}
	if r := request("GET", "/api/performance/warning?at=123", "", ""); r.Code != 404 {
		t.Fatal(r.Code)
	}
	if r := request("POST", "/api/action", `{"action":"start-server","current":"world"}`, "http://elsewhere"); r.Code != 403 || g.online {
		t.Fatal(r.Code)
	}
	if r := request("POST", "/api/probe", `{"route":"unknown"}`, local); r.Code != 400 {
		t.Fatal(r.Code)
	}
	if r := request("POST", "/api/action", `{"action":"command","command":"abc\nxyz"}`, local); r.Code != 400 {
		t.Fatal(r.Code)
	}
	g.online = true
	r := request("POST", "/api/action", `{"action":"command","command":"/list"}`, local)
	if r.Code != 200 || !slices.Equal(g.sent, []string{"list"}) {
		t.Fatal(r.Code, g.sent)
	}
	g.online = false
	r = request("POST", "/api/action", `{"action":"start-server","current":"world"}`, local)
	if r.Code != 202 {
		t.Fatal(r.Code, r.Body.String())
	}
	must(t, waitFor(2*time.Second, "action running", func() (bool, error) { return !p.busy(), nil }))
	if !g.Status().Online {
		t.Fatal("start action")
	}
	put(t, p.logPath(), "[boot] client-private-data\n Mod List:\n  Minecraft 1.21.1 (minecraft)\n  NeoForge 21.1.265 (neoforge)\n  A </script> mod 1.0 (example)\n[boot] ...\n")
	if r = request("GET", "/api/join-check.html", "", ""); r.Code != 503 {
		t.Fatal(r.Code)
	}
	must(t, addLine(p.logPath(), "[now] [Server thread/INFO] [net.minecraft.server.dedicated.DedicatedServer/]: Done (1.0s)!"))
	r = request("GET", "/api/join-check.html", "", "")
	if r.Code != http.StatusOK || !strings.Contains(r.Header().Get("Content-Disposition"), "attachment") || bytes.Contains(r.Body.Bytes(), []byte("client-private-data")) || !strings.Contains(r.Body.String(), `A \u003c/script\u003e mod`) {
		t.Fatal(r.Code)
	}
	var payload object
	must(t, json.Unmarshal(request("GET", "/api/performance?minutes=15", "", "").Body.Bytes(), &payload))
	if n := payload["interval"]; n != 15.0 {
		t.Fatal(n)
	}
}
