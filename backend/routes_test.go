package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func routeBody(t *testing.T, settings entrySettings) object {
	t.Helper()
	var b object
	must(t, decode([]byte(encode(t, settings)), &b))
	return b
}
func TestLocalFrpSeparateFromGameReachability(t *testing.T) {
	home := "/Users/test"
	ps := "100 " + home + "/Library/Application Support/frp-mc/frpc\n200 /volume/SakuraLauncher.app/Contents/MacOS/natfrp-service.app/Contents/MacOS/frpc\n201 /volume/SakuraLauncher.app/Contents/MacOS/natfrp-service.app/Contents/MacOS/frpc\n300 /tmp/other/frpc\n"
	processes := relayProcesses(ps, home)
	sockets := "p100\nn198.18.0.1:9900->192.0.2.10:7000\nn127.0.0.1:50101->127.0.0.1:25565\np200\nn[::1]:50103->[::1]:80\nn127.0.0.1:50102->127.0.0.1:25565\np300\nn198.18.0.1:50001->192.0.2.12:7000\n"
	got := classifyRelays(processes, sockets, true, true, "25565")
	if got.Clients[0].State != "connected" || got.Clients[0].ExternalTCP != 1 || got.Clients[1].State != "running" || !slices.Equal(got.Clients[1].PIDs, []int{200, 201}) || got.ports[50101] != "tencent" || got.ports[50102] != "sakura" {
		t.Fatal(got)
	}
	if generic := got.Clients[2]; generic.ID != "frpc" || generic.State != "connected" || !slices.Equal(generic.PIDs, []int{300}) {
		t.Fatal(generic)
	}
	if g := classifyRelays(processes, "", true, false, "25565"); g.Clients[0].State != "unverified" || len(g.ports) != 0 {
		t.Fatal(g)
	}
	if g := classifyRelays(nil, "", false, false, "25565"); g.Clients[0].State != "unknown" {
		t.Fatal(g)
	}
	if g := classifyRelays(nil, "", true, true, "25565"); g.Clients[0].State != "stopped" || g.Clients[1].State != "stopped" {
		t.Fatal(g)
	}
}
func TestEntryAddressAndLongHandshake(t *testing.T) {
	if got, err := gameAddress("mc.example.org", "19132"); err != nil || got != "mc.example.org:19132" {
		t.Fatal(got, err)
	}
	for in, want := range map[string]string{"Example.org": "example.org:25565", " 203.0.113.10:25566 ": "203.0.113.10:25566", "[2001:db8::5]:00123": "[2001:db8::5]:123", "2001:db8::7": "[2001:db8::7]:25565", "[::1]": "[::1]:25565", "mc.example.org.": "mc.example.org.:25565"} {
		got, e := gameAddress(in, "25565")
		must(t, e)
		if got != want {
			t.Fatalf("%s -> %s", in, got)
		}
	}
	for _, bad := range []string{"", "https://example.org/game", "mc.example.org:0", "255.999.2.0", "host:65536", "[broken]:8000", "host:", "mc..example", "someone@host", "name/endpoint", "*.example.com", "[::]", "[ff02::1]:25565"} {
		if _, e := gameAddress(bad, "25565"); e == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	host := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + ".example.org"
	r := bytes.NewReader(statusHandshake(host, 28032))
	size, e := varint(r)
	must(t, e)
	if size != r.Len()-2 {
		t.Fatalf("frame length %d", size)
	}
	kind, e := varint(r)
	must(t, e)
	protocol, e := varint(r)
	must(t, e)
	n, e := varint(r)
	must(t, e)
	if kind != 0 || protocol != 767 || n != len(host) {
		t.Fatal(kind, protocol, n)
	}
	raw := make([]byte, n)
	_, e = r.Read(raw)
	must(t, e)
	if string(raw) != host {
		t.Fatal(string(raw))
	}
	var port uint16
	must(t, binary.Read(r, binary.BigEndian, &port))
	if port != 28032 {
		t.Fatal(port)
	}
}
func TestEntryPersistenceConflictsAndHistory(t *testing.T) {
	p, g := testPanel(t)
	s, e := p.entrySettings()
	must(t, e)
	if s.Entries == nil || len(s.Entries) != 0 || s.Revision != 0 {
		t.Fatal(s)
	}
	s.Entries = []gameEntry{
		{ID: "chengdu", Name: "成都", Address: "chengdu.example.org:25565", Relay: "tencent"},
		{ID: "zaozhuang", Name: "枣庄", Address: "zaozhuang.example.org:25565", Relay: "sakura"},
	}
	s, e = p.saveEntries(routeBody(t, s))
	must(t, e)
	original := s.Entries[0]
	p.routes[original.ID] = &routeProbe{addr: original.Address, at: time.Now(), result: object{"online": true}}
	p.routes["zaozhuang"] = &routeProbe{addr: s.Entries[1].Address}
	path := filepath.Join(p.game, "local/panel-player-network.json")
	put(t, path, `[{"name":"Alex","ms":37,"port":40100}]`)
	p.relays = classifyRelays(map[string]string{"100": "tencent"}, "p100\nn127.0.0.1:40100->127.0.0.1:25565", true, true, "25565")
	at, links, _ := p.freshNetwork()
	if *links["Alex"].Route != "成都" {
		t.Fatal(links)
	}
	must(t, p.record(at+1, measurement{linksAt: at, links: links}, nil))
	s.Title = "朋友联机"
	s.Entries = s.Entries[:1]
	s.Entries[0].Name = "华西"
	updated, e := p.saveEntries(routeBody(t, s))
	must(t, e)
	if updated.Revision != s.Revision+1 || p.routes["zaozhuang"] != nil || p.routes[original.ID] == nil {
		t.Fatal(updated)
	}
	other := newPanel(p.game, p.db, p.port, g)
	reopened, e := other.entrySettings()
	must(t, e)
	if reopened.Title != s.Title || reopened.Entries[0].Name != "华西" {
		t.Fatal(reopened)
	}
	_, links, _ = p.freshNetwork()
	if *links["Alex"].Route != "华西" {
		t.Fatal(links)
	}
	var old string
	must(t, p.db.QueryRow("SELECT route FROM player_samples WHERE name='Alex'").Scan(&old))
	if old != "成都" {
		t.Fatal(old)
	}
	if _, e = p.saveEntries(routeBody(t, s)); !errors.Is(e, errEntryConflict) {
		t.Fatal(e)
	}
	changed := updated
	changed.Entries = slices.Clone(updated.Entries)
	changed.Entries[0].Address = "localhost:35566"
	changed.Entries[0].Relay = ""
	changed, e = p.saveEntries(routeBody(t, changed))
	must(t, e)
	if p.routes[original.ID] != nil {
		t.Fatal("stale cached route")
	}
	_, links, _ = p.freshNetwork()
	if links["Alex"].Route != nil || *links["Alex"].MS != 37 {
		t.Fatal(links)
	}
	bad := changed
	bad.Entries = []gameEntry{original, original}
	if _, e = p.saveEntries(routeBody(t, bad)); e == nil {
		t.Fatal("duplicate id")
	}
	bad.Entries[1].ID = "extra"
	if _, e = p.saveEntries(routeBody(t, bad)); e == nil {
		t.Fatal("ambiguous binding")
	}
	if _, e = p.probeEntry("zaozhuang", false); e == nil {
		t.Fatal("removed entry still accessible")
	}
	stale := routeBody(t, changed)
	var wg sync.WaitGroup
	out := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := p.saveEntries(stale); out <- err }()
	}
	wg.Wait()
	close(out)
	var saved, conflicts int
	for err := range out {
		if err == nil {
			saved++
		} else if errors.Is(err, errEntryConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if saved != 1 || conflicts != 1 {
		t.Fatal(saved, conflicts)
	}
}
func TestRouteHTTPAndPublicExport(t *testing.T) {
	p, _ := testPanel(t)
	handler := p.httpHandler(context.Background())
	const base = "http://127.0.0.1:8765"
	request := func(method, path, body, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, base+path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	light := request("GET", "/api/routes?frp=0", "", "")
	var entriesOnly object
	must(t, json.Unmarshal(light.Body.Bytes(), &entriesOnly))
	if light.Code != 200 || entriesOnly["settings"] == nil || entriesOnly["frp"] != nil || p.relays.Checked != 0 {
		t.Fatal("折叠的本机 FRP 面板触发了进程采集", entriesOnly)
	}
	r := request("GET", "/api/routes", "", "")
	if r.Code != 200 {
		t.Fatal(r.Code)
	}
	var payload struct {
		Settings entrySettings
		Frp      relaySnapshot
	}
	must(t, json.Unmarshal(r.Body.Bytes(), &payload))
	wantClients := 0
	if runtime.GOOS == "darwin" {
		wantClients = 3
	}
	if len(payload.Frp.Clients) != wantClients {
		t.Fatal(payload)
	}
	cfg := payload.Settings
	cfg.Entries = []gameEntry{{ID: "custom", Name: "北线", Provider: "自建", Address: "127.0.0.1:1", Note: "<自定义说明>"}}
	data := encode(t, cfg)
	if r = request("POST", "/api/routes", data, "http://other"); r.Code != 403 {
		t.Fatal(r.Code)
	}
	if r = request("POST", "/api/routes", data, base); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	if r = request("POST", "/api/routes", data, base); r.Code != 409 {
		t.Fatal(r.Code)
	}
	if r = request("POST", "/api/probe", `{"route":"custom","force":true}`, base); r.Code != 200 || !strings.Contains(r.Body.String(), `"address":"127.0.0.1:1"`) || !strings.Contains(r.Body.String(), `"online":false`) {
		t.Fatal(r.Code, r.Body.String())
	}
	if r = request("POST", "/api/probe", `{"route":"chengdu"}`, base); r.Code != 400 {
		t.Fatal(r.Code)
	}
	put(t, p.logPath(), " Mod List:\n  Minecraft 1.21.1 (minecraft)\n  NeoForge 21 (neoforge)\n[now] [Server thread/INFO] [net.minecraft.server.dedicated.DedicatedServer/]: Done (1.0s)!\n")
	r = request("GET", "/api/join-check.html", "", "")
	body := r.Body.String()
	if r.Code != 200 || !strings.Contains(body, "127.0.0.1:1") || !strings.Contains(body, `\u003c自定义说明\u003e`) || strings.Contains(body, `"pids":`) {
		t.Fatal("export did not isolate public entries", r.Code)
	}
	dbPath := filepath.Join(t.TempDir(), "history.db")
	db, e := openHistory(dbPath)
	must(t, e)
	first := newPanel(p.game, db, p.port, p.control)
	_, e = first.saveEntries(routeBody(t, cfg))
	must(t, e)
	must(t, db.Close())
	db, e = openHistory(dbPath)
	must(t, e)
	defer db.Close()
	again := newPanel(p.game, db, p.port, p.control)
	s, e := again.entrySettings()
	must(t, e)
	if s.Entries[0].ID != "custom" || s.Revision != 1 {
		t.Fatal(s)
	}
	// 尚未保存入口的数据库应从空列表开始。
	legacy := filepath.Join(t.TempDir(), "legacy.db")
	must(t, os.WriteFile(legacy, nil, 0600))
	old, e := openHistory(legacy)
	must(t, e)
	defer old.Close()
	defaults, e := newPanel(p.game, old, p.port, p.control).entrySettings()
	must(t, e)
	if defaults.Entries == nil || len(defaults.Entries) != 0 {
		t.Fatal(defaults)
	}
}
