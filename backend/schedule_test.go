package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestOverviewNextSchedule(t *testing.T) {
	p, _ := testPanel(t)
	now := time.Now()
	earlier, later, expired := now.Add(time.Hour), now.Add(2*time.Hour), now.Add(-time.Hour)
	p.schedules.tasks = map[string]scheduledTask{}
	add := func(id string, enabled bool, at *time.Time) {
		p.schedules.tasks[id] = scheduledTask{ID: id, NextAt: at, scheduleSpec: scheduleSpec{Name: id, Action: "backup", Enabled: enabled}}
	}
	add("past", true, &expired)
	add("disabled", false, &earlier)
	add("finished", true, nil)
	if next := p.schedules.nextSummary(now); next != nil {
		t.Fatalf("不应显示已结束或禁用的任务：%v", next)
	}
	add("later", true, &later)
	add("b", true, &earlier)
	add("a", true, &earlier)
	state, err := p.state(url.Values{"nextSchedule": {"1"}})
	must(t, err)
	next := state["nextSchedule"].(object)
	if next["name"] != "a" || next["action"] != "backup" || !next["nextAt"].(*time.Time).Equal(earlier) {
		t.Fatalf("最近任务错误：%v", next)
	}
}

func TestScheduleCalendarRules(t *testing.T) {
	for _, tc := range []struct {
		name, zone, after string
		rule              scheduleRule
		want              []string
	}{
		{"daily year boundary", "Asia/Tokyo", "2025-12-31T22:50:00+09:00", scheduleRule{Type: "daily", Times: []string{"23:05", "00:10", "23:05"}},
			[]string{"2025-12-31T23:05:00+09:00", "2026-01-01T00:10:00+09:00", "2026-01-01T23:05:00+09:00"}},
		{"weekly multiple days", "UTC", "2026-01-30T08:00:00Z", scheduleRule{Type: "weekly", Weekdays: []int{5, 1}, Times: []string{"08:00"}},
			[]string{"2026-02-02T08:00:00Z", "2026-02-06T08:00:00Z", "2026-02-09T08:00:00Z"}},
		{"interval anchored before month change", "UTC", "2026-01-31T22:00:00Z", scheduleRule{Type: "interval", StartAt: "2026-01-30T23:30", IntervalHours: 5},
			[]string{"2026-02-01T00:30:00Z", "2026-02-01T05:30:00Z", "2026-02-01T10:30:00Z"}},
		{"interval starts in future", "UTC", "2026-01-01T00:00:00Z", scheduleRule{Type: "interval", StartAt: "2026-02-28T23:30", IntervalHours: 24},
			[]string{"2026-02-28T23:30:00Z", "2026-03-01T23:30:00Z"}},
		{"once", "UTC", "2026-02-28T06:30:00Z", scheduleRule{Type: "once", At: "2026-03-01T05:30"}, []string{"2026-03-01T05:30:00Z"}},
		{"New York spring gap coalesces", "America/New_York", "2026-03-08T01:59:59-05:00", scheduleRule{Type: "daily", Times: []string{"02:15", "02:30", "03:00"}},
			[]string{"2026-03-08T03:00:00-04:00", "2026-03-09T02:15:00-04:00"}},
		{"New York fall fold", "America/New_York", "2026-11-01T00:59:59-04:00", scheduleRule{Type: "interval", StartAt: "2026-10-31T23:30", IntervalHours: 1},
			[]string{"2026-11-01T01:30:00-04:00", "2026-11-01T02:30:00-05:00", "2026-11-01T03:30:00-05:00"}},
		{"Berlin interval gap retains alignment", "Europe/Berlin", "2026-03-29T01:30:00+01:00", scheduleRule{Type: "interval", StartAt: "2026-03-28T23:30", IntervalHours: 1},
			[]string{"2026-03-29T03:00:00+02:00", "2026-03-29T03:30:00+02:00"}},
		{"Berlin once gap", "Europe/Berlin", "2026-03-29T01:50:00+01:00", scheduleRule{Type: "once", At: "2026-03-29T02:40"},
			[]string{"2026-03-29T03:00:00+02:00"}},
		{"Berlin weekly fall fold", "Europe/Berlin", "2026-10-25T01:59:00+02:00", scheduleRule{Type: "weekly", Weekdays: []int{0}, Times: []string{"02:30"}},
			[]string{"2026-10-25T02:30:00+02:00", "2026-11-01T02:30:00+01:00"}},
		{"second fold cannot replay", "America/New_York", "2026-11-01T01:05:00-05:00", scheduleRule{Type: "once", At: "2026-11-01T01:30"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.zone)
			must(t, err)
			start, err := time.Parse(time.RFC3339, tc.after)
			must(t, err)
			after := start.In(loc)
			must(t, tc.rule.validate())
			for _, want := range tc.want {
				got := tc.rule.next(after)
				if got == nil || got.Format(time.RFC3339) != want {
					t.Fatalf("next(%s) = %v, want %s", after, got, want)
				}
				after = *got
			}
			if tc.rule.Type == "once" && tc.rule.next(after) != nil {
				t.Fatal("一次性任务出现了额外的触发点")
			}
		})
	}
}

func TestSchedulePreviewLocalCalendar(t *testing.T) {
	for _, tc := range []struct {
		zone, asOf string
		rule       scheduleRule
		labels     []string
	}{
		{"Asia/Tokyo", "2026-12-07T23:59:00+09:00", scheduleRule{Type: "daily", Times: []string{"04:00"}},
			[]string{"明天 04:00（周二）", "12 月 9 日 04:00（周三）", "12 月 10 日 04:00（周四）"}},
		{"UTC", "2026-12-31T00:01:00Z", scheduleRule{Type: "daily", Times: []string{"23:00"}},
			[]string{"今天 23:00（周四）", "明天 23:00（周五）", "1 月 2 日 23:00（周六）"}},
		{"America/New_York", "2026-03-07T23:30:00-05:00", scheduleRule{Type: "once", At: "2026-03-08T02:30"},
			[]string{"明天 03:00（周日）"}},
		{"UTC", "2026-12-31T00:01:00Z", scheduleRule{Type: "once", At: "2026-12-30T04:00"}, []string{}},
	} {
		now, err := time.Parse(time.RFC3339, tc.asOf)
		must(t, err)
		loc, err := time.LoadLocation(tc.zone)
		must(t, err)
		status, result, err := new(panel).scheduleRequest(t.Context(), object{"op": "preview", "task": object{"rule": tc.rule}}, now.In(loc))
		must(t, err)
		data := result.(object)
		if status != 200 || data["timezone"] != tc.zone || !slices.Equal(data["labels"].([]string), tc.labels) || len(data["times"].([]time.Time)) != len(tc.labels) {
			t.Fatalf("%s %s 预览得到 %v", tc.zone, tc.asOf, data)
		}
	}
}

func TestScheduleExecutorClock(t *testing.T) {
	for _, tc := range []struct {
		name, action, wait, status, message string
		online, claimed, failLaunch         bool
		starting, loading                   bool
		readyAt                             time.Duration
		players                             int
		elapsed, releaseAt                  time.Duration
	}{
		{name: "start", action: "start", status: "success", message: "已启动"},
		{name: "restart", action: "restart", online: true, status: "success", message: "已启动"},
		{name: "offline backup", action: "backup", status: "success", message: "备份"},
		{name: "launch failure", action: "start", failLaunch: true, status: "failed", message: "fixture startup failed"},
		{name: "busy recovers", action: "start", claimed: true, releaseAt: 3*time.Minute + time.Second, elapsed: 3*time.Minute + 2*time.Second, status: "success", message: "已启动"},
		{name: "busy timeout", action: "start", claimed: true, elapsed: 10 * time.Minute, status: "skipped", message: "面板正忙"},
		{name: "offline command ignores lock", action: "command", claimed: true, wait: "30m", status: "skipped", message: "已停服"},
		{name: "start while running", action: "start", online: true, status: "skipped", message: "已在运行"},
		{name: "stop while stopped", action: "stop", status: "skipped", message: "无需再停服"},
		{name: "restart while stopped", action: "restart", status: "skipped", message: "没有重启"},
		{name: "backup waits for restart to finish loading", action: "backup", starting: true, readyAt: 3*time.Minute - time.Second, elapsed: 3 * time.Minute, status: "success", message: "备份"},
		{name: "backup gives up on endless loading", action: "backup", starting: true, elapsed: 10 * time.Minute, status: "skipped", message: "一直在开服或停服"},
		{name: "occupied half hour", action: "stop", online: true, players: 1, wait: "30m", elapsed: 30 * time.Minute, status: "skipped", message: "一直有玩家在线"},
		{name: "occupied two hours", action: "restart", online: true, players: 3, wait: "2h", elapsed: 2 * time.Hour, status: "skipped", message: "一直有玩家在线"},
		{name: "wait to next trigger", action: "backup", online: true, players: 2, wait: "next", elapsed: 4 * time.Minute, status: "skipped", message: "一直有玩家在线"},
		{name: "starting server never confirms players", action: "stop", starting: true, wait: "next", elapsed: 4 * time.Minute, status: "skipped", message: "无法确认在线人数"},
		{name: "stopped counts as empty for backup", action: "backup", wait: "30m", status: "success", message: "备份"},
		{name: "stopped empty backup waits for busy panel", action: "backup", wait: "30m", claimed: true, releaseAt: 3*time.Minute - time.Second, elapsed: 3 * time.Minute, status: "success", message: "备份"},
		{name: "stopped empty restart is not needed", action: "restart", wait: "2h", status: "skipped", message: "已停服"},
		{name: "stopped empty stop is not needed", action: "stop", wait: "24h", status: "skipped", message: "无需再停服"},
		{name: "loading server is not a stopped one for restart", action: "restart", loading: true, wait: "next", elapsed: 4 * time.Minute, status: "skipped", message: "无法确认在线人数"},
		{name: "loading server is not a stopped one for stop", action: "stop", loading: true, wait: "next", elapsed: 4 * time.Minute, status: "skipped", message: "无法确认在线人数"},
		{name: "occupied one day", action: "backup", online: true, players: 1, wait: "24h", elapsed: 24 * time.Hour, status: "skipped", message: "一直有玩家在线"},
		{name: "conditional stop", action: "stop", online: true, wait: "30m", elapsed: time.Minute, status: "success", message: "空服停服完成"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, g := testPanel(t)
			synctest.Test(t, func(t *testing.T) {
				g.online, g.players = tc.online, tc.players
				if tc.starting {
					p.control = startingFixture{g}
				}
				if tc.loading {
					p.control = loadingFixture{g}
				}
				if tc.readyAt != 0 {
					g.onSend = replyTo(p, map[string]string{"save-all flush": "Saved the game"})
					time.AfterFunc(tc.readyAt, func() { g.mu.Lock(); g.online = true; g.mu.Unlock() })
				}
				if tc.failLaunch {
					g.failLaunches = 1
				}
				if tc.claimed {
					if !p.claim() {
						t.Fatal("无法占用操作槽")
					}
					if tc.releaseAt != 0 {
						time.AfterFunc(tc.releaseAt, p.release)
					} else {
						defer p.release()
					}
				}
				begin := time.Now()
				next := begin.Add(4 * time.Minute)
				spec := scheduleSpec{Action: tc.action, EmptyOnly: tc.wait != "", EmptyWait: tc.wait}
				result := p.runScheduled(context.Background(), spec, begin, &next)
				if result.Status != tc.status || !strings.Contains(result.Message, tc.message) || result.At.Sub(begin) != tc.elapsed {
					t.Fatalf("%+v, elapsed %v", result, result.At.Sub(begin))
				}
				if tc.status == "skipped" && (len(g.sent) != 0 || g.launches != 0) {
					t.Fatal("已跳过的任务操作了服务端", g.sent, g.launches)
				}
				if tc.name == "conditional stop" && !slices.Equal(g.sent, []string{"execute unless entity @a run stop"}) {
					t.Fatal(g.sent)
				}
			})
		})
	}
}

// 进程已在但还没开好服：有持有者，却读不到人数。
type startingFixture struct{ *fixtureGame }

func (s startingFixture) Holder(folder string) (string, error) {
	if folder == s.folder {
		return "123", nil
	}
	return "", nil
}

// 进程刚启动，还没占用存档。
type loadingFixture struct{ *fixtureGame }

func (loadingFixture) Session() (bool, error) { return true, nil }

func TestScheduleCommandOrderAndGameThreadCheck(t *testing.T) {
	p, g := testPanel(t)
	synctest.Test(t, func(t *testing.T) {
		g.online = true
		tries := 0
		g.onSend = func(cmd string) error {
			if marker, ok := strings.CutPrefix(cmd, "execute unless entity @a run data get storage "); ok {
				tries++
				if tries == 1 {
					return nil
				}
				return addLine(p.logPath(), strings.Replace(savedLine, "Saved the game", "Storage "+marker+" has the following contents: {}", 1))
			}
			if marker, ok := strings.CutPrefix(cmd, "data get storage "); ok {
				return addLine(p.logPath(), strings.Replace(savedLine, "Saved the game", "Storage "+marker+" has the following contents: {}", 1))
			}
			return nil
		}
		before := time.Now()
		spec := scheduleSpec{Action: "command", Commands: []string{"say first", "say second"}, EmptyOnly: true, EmptyWait: "30m"}
		result := p.runScheduled(context.Background(), spec, before, nil)
		want := []string{"execute unless entity @a run say first", "execute unless entity @a run say second"}
		if result.Status != "success" || result.At.Sub(before) < 2*time.Minute || tries != 2 || len(g.sent) != 6 || !slices.Equal(g.sent[4:], want) {
			t.Fatal(result, g.sent)
		}
		spec.EmptyOnly = false
		spec.Commands = []string{"say one", "say two", "say three"}
		g.sent = nil
		g.onSend = func(cmd string) error {
			if cmd == "say two" {
				return errors.New("fixture console failure")
			}
			return nil
		}
		result = p.runScheduled(context.Background(), spec, time.Now(), nil)
		if result.Status != "failed" || !strings.Contains(result.Message, "第 2 条") || !slices.Equal(g.sent, spec.Commands[:2]) {
			t.Fatal(result, g.sent)
		}
	})
}

func createScheduledFixture(t *testing.T, p *panel, spec scheduleSpec, now time.Time) scheduledTask {
	t.Helper()
	status, result, err := p.scheduleRequest(context.Background(), object{"op": "create", "task": spec}, now)
	must(t, err)
	if status != 200 {
		t.Fatal(status, result)
	}
	return result.(object)["task"].(scheduledTask)
}

func TestScheduleLoopAnnouncesThenExecutes(t *testing.T) {
	p, g := testPanel(t)
	synctest.Test(t, func(t *testing.T) {
		g.online = true
		var at []time.Time
		g.onSend = func(cmd string) error {
			at = append(at, time.Now())
			return nil
		}
		begin := time.Now()
		due := begin.Add(10 * time.Minute)
		spec := scheduleSpec{Enabled: true, Action: "restart", Rule: scheduleRule{Type: "once", At: due.Format(scheduleDateTime)},
			Announcements: []scheduleNotice{{300, ""}, {60, "还有 {剩余}"}, {10, "还有 {剩余}"}}}
		task := createScheduledFixture(t, p, spec, begin)
		if !p.claim() {
			t.Fatal("无法模拟正在备份的服务端")
		}
		time.AfterFunc(9*time.Minute+55*time.Second, p.release)
		ctx, stop := context.WithCancel(context.Background())
		p.schedules.workers.Go(func() { p.scheduleLoop(ctx) })
		synctest.Wait()
		time.Sleep(10*time.Minute + time.Second)
		synctest.Wait()
		stop()
		p.schedules.workers.Wait()
		task = p.schedules.tasks[task.ID]
		if task.Running || task.Enabled || task.NextAt != nil || task.Last == nil || task.Last.Status != "success" || g.launches != 1 {
			t.Fatal(task, g.launches)
		}
		commands := []string{"say 服务器将在 5 分钟 后重启", "say 还有 1 分钟", "say 还有 10 秒", "stop"}
		if !slices.Equal(g.sent, commands) {
			t.Fatal(g.sent)
		}
		for i, advance := range []time.Duration{5 * time.Minute, time.Minute, 10 * time.Second, 0} {
			if !at[i].Equal(due.Add(-advance)) {
				t.Fatalf("第 %d 步于 %v 执行，计划时刻 %v", i+1, at[i], due)
			}
		}
	})
}

func TestSchedulesPersistMissedTriggersAndInstanceIsolation(t *testing.T) {
	p, g := testPanel(t)
	other, _ := testPanel(t)
	synctest.Test(t, func(t *testing.T) {
		begin := time.Now()
		first := begin.Add(time.Hour)
		spec := scheduleSpec{Enabled: true, Action: "command", Commands: []string{"say missed"}, Rule: scheduleRule{Type: "daily", Times: []string{first.Format("15:04")}}}
		task := createScheduledFixture(t, p, spec, begin)
		once := createScheduledFixture(t, p, scheduleSpec{Enabled: true, Action: "start", Rule: scheduleRule{Type: "once", At: first.Format(scheduleDateTime)}}, begin)
		var dbPath string
		must(t, p.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&dbPath))
		found, err := storedSchedules(dbPath)
		must(t, err)
		if !found {
			t.Fatal("未发现应恢复的实例")
		}
		time.Sleep(49*time.Hour + time.Minute)
		db, err := openHistory(dbPath)
		must(t, err)
		defer db.Close()
		reopened := newPanel(p.game, db, p.port, g)
		now := time.Now()
		must(t, reopened.scheduleTick(context.Background(), now, now))
		reopened.schedules.workers.Wait()
		saved := reopened.schedules.tasks[task.ID]
		if saved.Last == nil || saved.Last.Status != "missed" || !saved.NextAt.Equal(first.Add(72*time.Hour)) || saved.Name != "定时指令" ||
			!slices.Equal(saved.Commands, spec.Commands) || len(g.sent) != 0 || g.launches != 0 {
			t.Fatal(saved, g.sent, g.launches)
		}
		expired := reopened.schedules.tasks[once.ID]
		if expired.Enabled || expired.NextAt != nil || expired.Last == nil || expired.Last.Status != "missed" {
			t.Fatal(expired)
		}
		must(t, other.loadSchedules(now))
		if len(other.schedules.tasks) != 0 {
			t.Fatal("另一个实例读到了任务")
		}
		status, _, err := reopened.scheduleRequest(context.Background(), object{"op": "run", "id": task.ID}, now)
		must(t, err)
		reopened.schedules.workers.Wait()
		if status != 202 || reopened.schedules.tasks[task.ID].Last.Status != "skipped" || !reopened.schedules.tasks[task.ID].NextAt.Equal(*saved.NextAt) {
			t.Fatal(reopened.schedules.tasks[task.ID])
		}
	})
}

func TestSchedulesHTTPContract(t *testing.T) {
	p, _ := testPanel(t)
	m := instanceManager{active: p.game, port: p.port, sessions: map[string]*managedPanel{p.game: {panel: p, handler: p.instanceHandler(context.Background())}}}
	call := func(method string, body object, instance, origin string) (int, object) {
		t.Helper()
		req := httptest.NewRequest(method, "http://127.0.0.1:8765/api/schedules", strings.NewReader(encode(t, body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		req.Header.Set("X-MC-Instance", url.PathEscape(instance))
		resp := httptest.NewRecorder()
		m.ServeHTTP(resp, req)
		var result object
		must(t, json.Unmarshal(resp.Body.Bytes(), &result))
		return resp.Code, result
	}
	const origin = "http://127.0.0.1:8765"
	post := func(body object) (int, object) { return call(http.MethodPost, body, p.game, origin) }
	spec := scheduleSpec{Action: "command", Commands: []string{"/say 1", "say 2"}, Enabled: true, Rule: scheduleRule{Type: "daily", Times: []string{"13:30", "03:00"}}}
	body := object{"op": "create", "task": spec}
	if status, _ := call("POST", body, p.game, "http://other"); status != 403 {
		t.Fatal(status)
	}
	if status, _ := call("POST", body, filepath.Dir(p.game), origin); status != 412 {
		t.Fatal(status)
	}
	if status, _ := call("DELETE", body, p.game, origin); status != 405 {
		t.Fatal(status)
	}
	if status, result := post(object{"op": "preview", "task": object{"rule": spec.Rule}}); status != 200 || len(result["times"].([]any)) != 3 || len(result["labels"].([]any)) != 3 {
		t.Fatal(status, result)
	}
	status, result := post(body)
	if status != 200 {
		t.Fatal(status, result)
	}
	task := result["task"].(object)
	id := str(task["id"])
	if id == "" || task["name"] != "定时指令" || task["nextAt"] == nil || task["last"] != nil || task["commands"].([]any)[0] != "say 1" {
		t.Fatal(task)
	}
	if status, result = call("GET", nil, p.game, origin); status != 200 || result["timezone"] == "" || result["now"] == nil || result["maintenance"] == nil || result["emptyBackup"] == nil || len(result["tasks"].([]any)) != 1 {
		t.Fatal(status, result)
	}
	spec.Name, spec.Enabled = "暂停任务", false
	if status, result = post(object{"op": "update", "id": id, "task": spec}); status != 200 || result["task"].(object)["nextAt"] != nil {
		t.Fatal(status, result)
	}
	if status, result = post(object{"op": "delete", "id": id}); status != 200 {
		t.Fatal(status, result)
	}
	if status, result = post(object{"op": "run", "id": id}); status != 404 {
		t.Fatal(status, result)
	}
	for _, change := range []func(*scheduleSpec){
		func(s *scheduleSpec) { s.Commands = []string{"say test\nstop"} },
		func(s *scheduleSpec) { s.EmptyOnly, s.Action, s.Commands = true, "start", nil },
		func(s *scheduleSpec) { s.Rule.Times = []string{"24:01"} },
		func(s *scheduleSpec) { s.Rule = scheduleRule{Type: "once", At: "2027-02-29T04:00"} },
		func(s *scheduleSpec) {
			s.Rule = scheduleRule{Type: "interval", StartAt: "2026-12-07T09:00", IntervalHours: 25}
		},
		func(s *scheduleSpec) {
			s.Rule = scheduleRule{Type: "weekly", Times: []string{"01:00"}, Weekdays: []int{7}}
		},
		func(s *scheduleSpec) {
			s.Action, s.Commands, s.EmptyOnly, s.Announcements = "stop", nil, true, []scheduleNotice{{10, "还有十秒"}}
		},
		func(s *scheduleSpec) {
			s.Rule, s.EmptyOnly, s.EmptyWait = scheduleRule{Type: "once", At: "2040-11-11T03:00"}, true, "next"
		},
	} {
		bad := spec
		change(&bad)
		if status, result = post(object{"op": "create", "task": bad}); status != 400 {
			t.Fatal(status, result, bad)
		}
	}
}

func TestScheduledInstanceSurvivesSwitchAndPanelRestart(t *testing.T) {
	store, err := openInstanceStore(t.TempDir(), 8765)
	must(t, err)
	defer store.close()
	manager := func() *instanceManager {
		return &instanceManager{ctx: context.Background(), port: 8765, store: store, sessions: map[string]*managedPanel{}}
	}
	m := manager()
	closeSessions := func(m *instanceManager) {
		for dir, s := range m.sessions {
			s.close()
			delete(m.sessions, dir)
		}
	}
	defer closeSessions(m)
	profile := func(name string) instanceProfile {
		t.Helper()
		dir := t.TempDir()
		put(t, filepath.Join(dir, "start.sh"), "exit 0")
		put(t, filepath.Join(dir, "start.bat"), "exit /b 0")
		info, err := inspectInstance(dir)
		must(t, err)
		info.Name = name
		return info
	}
	a, b := profile("计划实例"), profile("当前实例")
	must(t, m.activate(a, true))
	spec := scheduleSpec{Enabled: true, Action: "start", Rule: scheduleRule{Type: "once", At: time.Now().Add(48 * time.Hour).Format(scheduleDateTime)}}
	task := createScheduledFixture(t, m.sessions[a.Dir].panel, spec, time.Now())
	must(t, m.activate(b, true))
	if m.sessions[a.Dir] == nil || m.sessions[b.Dir] == nil {
		t.Fatal("切换实例释放了尚待定时开服的实例")
	}
	closeSessions(m)
	reopened := manager()
	defer closeSessions(reopened)
	must(t, reopened.activate(b, false))
	reopened.resumeScheduledInstances()
	if reopened.sessions[a.Dir] == nil || reopened.active != b.Dir || store.current() != b.Dir {
		t.Fatal("恢复后台计划改动了当前选择或漏载离线实例")
	}
	p := reopened.sessions[a.Dir].panel
	status, _, err := p.scheduleRequest(context.Background(), object{"op": "delete", "id": task.ID}, time.Now())
	must(t, err)
	reopened.releaseIdle()
	if status != 200 || reopened.sessions[a.Dir] != nil {
		t.Fatal("删除最后一个任务后未释放离线实例")
	}
}

func TestScheduleCreateCannotInheritOrCancelOriginalRun(t *testing.T) {
	p, g := testPanel(t)
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		spec := scheduleSpec{Enabled: false, Action: "command", Commands: []string{"say hello"}, Rule: scheduleRule{Type: "daily", Times: []string{"03:00"}}}
		original := createScheduledFixture(t, p, spec, now)
		_, _, err := p.scheduleRequest(context.Background(), object{"op": "run", "id": original.ID}, now)
		must(t, err)
		p.schedules.workers.Wait()
		if p.schedules.tasks[original.ID].Last.Status != "skipped" {
			t.Fatal("未生成对照结果")
		}
		spec.Action, spec.Commands = "start", nil
		_, _, err = p.scheduleRequest(context.Background(), object{"op": "update", "id": original.ID, "task": spec}, now)
		must(t, err)
		if !p.claim() {
			t.Fatal("无法占用操作槽")
		}
		_, _, err = p.scheduleRequest(context.Background(), object{"op": "run", "id": original.ID}, now)
		must(t, err)
		synctest.Wait()
		_, v, err := p.scheduleRequest(context.Background(), object{"op": "create", "id": original.ID, "task": spec}, now)
		must(t, err)
		copied := v.(object)["task"].(scheduledTask)
		p.release()
		p.schedules.workers.Wait()
		if copied.ID == original.ID || copied.Running || copied.Last != nil || g.launches != 1 || p.schedules.tasks[original.ID].Last.Status != "success" {
			t.Fatal("复制影响了既有任务", copied, p.schedules.tasks[original.ID], g.launches)
		}
	})
}

func TestBrokenScheduleRowDoesNotBlockServer(t *testing.T) {
	p, _ := testPanel(t)
	now := time.Now()
	must(t, p.loadSchedules(now))
	good := createScheduledFixture(t, p, scheduleSpec{Enabled: true, Action: "stop", Rule: scheduleRule{Type: "daily", Times: []string{"01:00"}}}, now)
	_, err := p.db.Exec(`INSERT INTO scheduled_tasks(id,data) VALUES('bad','{"id":"bad","action":"explode"}'),('worse','{')`)
	must(t, err)
	reopened := newPanel(p.game, p.db, 0, p.control)
	must(t, reopened.loadSchedules(now))
	if len(reopened.schedules.tasks) != 1 || reopened.schedules.tasks[good.ID].ID == "" || !strings.Contains(reopened.getProgress(), "2 个") {
		t.Fatal(reopened.schedules.tasks, reopened.getProgress())
	}
	var kept int
	must(t, p.db.QueryRow("SELECT count(*) FROM scheduled_tasks").Scan(&kept))
	if kept != 3 {
		t.Fatal("坏记录应原样保留", kept)
	}
}
