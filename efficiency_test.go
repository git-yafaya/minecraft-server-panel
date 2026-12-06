package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type countedControl struct {
	gameControl
	statusCalls, sessionCalls atomic.Int32
}

func (g *countedControl) Status() gameStatus {
	g.statusCalls.Add(1)
	return g.gameControl.Status()
}

func (g *countedControl) Session() (bool, error) {
	g.sessionCalls.Add(1)
	return g.gameControl.Session()
}

func TestSharedReadOnlyStatus(t *testing.T) {
	p, game := testPanel(t)
	c := &countedControl{gameControl: game}
	p.control = c
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.state(nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	p.measure()
	if c.statusCalls.Load() != 1 || c.sessionCalls.Load() != 1 {
		t.Fatalf("12 status requests and 1 collector tick: %d status probes, %d session probes", c.statusCalls.Load(), c.sessionCalls.Load())
	}
	game.online = true
	if !p.control.Status().Online {
		t.Fatal("control operations must see a freshly started process")
	}
	if !p.claim() {
		t.Fatal("failed to claim fixture operation")
	}
	p.release()
	if status, active, err := p.observedStatus(game.folder, true); err != nil || !active || !status.Online {
		t.Fatal("completed operation did not refresh display", status, active, err)
	}
	game.online = false
	p.observed.at = time.Now().Add(-time.Minute)
	if status, active, err := p.observedStatus(game.folder, true); err != nil || active || status.Online {
		t.Fatal("expired display status did not refresh", status, active, err)
	}
}

func TestIdleHistoryWrites(t *testing.T) {
	p, _ := testPanel(t)
	ctx := context.Background()
	observer, err := p.db.Conn(ctx)
	must(t, err)
	defer observer.Close()
	version := func() int {
		t.Helper()
		var n int
		must(t, observer.QueryRowContext(ctx, "PRAGMA data_version").Scan(&n))
		return n
	}
	last := version()
	now := time.Now().Add(-time.Hour).UnixMilli()
	commits := 0
	for range 40 {
		now += intervalSeconds * 1000
		must(t, p.record(now, measurement{}, nil))
		if n := version(); n != last {
			commits++
			last = n
		}
	}
	var rows int
	must(t, p.db.QueryRow("SELECT count(*) FROM samples").Scan(&rows))
	if commits != 1 || rows != 1 {
		t.Fatalf("40 idle ticks: %d disk changes, %d sample rows", commits, rows)
	}
	page, err := p.performance(15, now)
	must(t, err)
	samples := page["samples"].([]object)
	if len(samples) == 0 || samples[len(samples)-1]["at"] != now || samples[len(samples)-1]["tps"] != nil {
		t.Fatalf("idle sampling timestamp missing: %v", samples)
	}
	tps := 20.0
	now += intervalSeconds * 1000
	must(t, p.record(now, measurement{tps: &tps}, nil))
	must(t, p.record(now+15000, measurement{}, nil))
	must(t, p.record(now+30000, measurement{}, []logEvent{{at: now + 30000, name: "Alex", reason: "left"}}))
	must(t, p.db.QueryRow("SELECT count(*) FROM samples").Scan(&rows))
	if rows != 4 {
		t.Fatalf("expected idle boundary, real sample, new gap and event, got %d", rows)
	}
	must(t, p.record(now+dayMS+60000, measurement{}, nil))
	must(t, p.db.QueryRow("SELECT count(*) FROM samples").Scan(&rows))
	if rows != 0 {
		t.Fatal("idle sampler retained expired samples")
	}
}

func TestHistoryDatabasePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "历史 #1% 采样.sqlite3")
	db, err := openHistory(path)
	must(t, err)
	must(t, db.Close())
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database did not use the selected path: %v", err)
	}
}

func TestStartupLogCacheRotation(t *testing.T) {
	p, _ := testPanel(t)
	path := p.logPath()
	stamp := time.Now().Add(-time.Minute).Truncate(time.Second)
	for _, version := range []string{"1.20.1", "1.21.1"} {
		put(t, path, strings.Repeat("x", 70000)+"\nStarting minecraft server version "+version+"\n")
		must(t, os.Chtimes(path, stamp, stamp))
		if got := p.configuredBuild(); got.minecraft != version {
			t.Fatalf("rotated log has the same size and timestamp: got %q, want %q", got.minecraft, version)
		}
		must(t, os.Rename(path, path+"."+version))
	}
}

func BenchmarkUnchangedStartupLog(b *testing.B) {
	p := &panel{game: b.TempDir()}
	if err := os.Mkdir(filepath.Dir(p.logPath()), 0700); err != nil {
		b.Fatal(err)
	}
	log := "Starting minecraft server version 1.21.4\n" + strings.Repeat("[Server thread/INFO] fixture event\n", 10000)
	if err := os.WriteFile(p.logPath(), []byte(log), 0600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if got := p.configuredBuild(); got.minecraft != "1.21.4" {
			b.Fatal(got)
		}
	}
}

func TestOverviewCanOmitAccessData(t *testing.T) {
	p, _ := testPanel(t)
	put(t, filepath.Join(p.game, "usercache.json"), `[{"name":"Alex","uuid":"test-user"}]`)
	full, err := p.state(nil)
	must(t, err)
	if full["ranks"].(rankSnapshot).Profiles["test-user"] != "Alex" {
		t.Fatal("完整状态未加载权限资料")
	}
	light, err := p.state(map[string][]string{"access": {"0"}})
	must(t, err)
	if _, ok := light["ranks"]; ok {
		t.Fatal("概览包含完整的权限目录")
	}
	if _, ok := light["ops"]; ok {
		t.Fatal("概览包含管理员资料")
	}
}
