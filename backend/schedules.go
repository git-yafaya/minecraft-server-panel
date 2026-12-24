package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

type scheduledTask struct {
	scheduleSpec
	ID      string          `json:"id"`
	NextAt  *time.Time      `json:"nextAt"`
	Last    *scheduleResult `json:"last"`
	Running bool            `json:"running"`
	dirty   bool
}

type scheduledRun struct {
	id     string
	cancel context.CancelFunc
}

type scheduleBook struct {
	mu      sync.Mutex
	tasks   map[string]scheduledTask
	runs    map[*scheduledRun]bool
	workers sync.WaitGroup
}

func (b *scheduleBook) nextSummary(now time.Time) object {
	b.mu.Lock()
	defer b.mu.Unlock()
	var next scheduledTask
	for _, task := range b.tasks {
		if !task.Enabled || task.NextAt == nil || task.NextAt.Before(now) {
			continue
		}
		if next.NextAt == nil || task.NextAt.Before(*next.NextAt) || (task.NextAt.Equal(*next.NextAt) && task.ID < next.ID) {
			next = task
		}
	}
	if next.NextAt == nil {
		return nil
	}
	return object{"name": next.Name, "action": next.Action, "nextAt": next.NextAt, "now": now}
}

func (b *scheduleBook) active() (running, upcoming bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, t := range b.tasks {
		if t.NextAt != nil || t.dirty {
			upcoming = true
			break
		}
	}
	return len(b.runs) > 0, upcoming
}

// 只读检查历史库。仅恢复有待执行任务的已确认实例，不改变面板当前选中的实例。
func storedSchedules(path string) (bool, error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	db, err := historyConnection(path, true)
	if err != nil {
		return false, err
	}
	defer db.Close()
	var found bool
	err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='scheduled_tasks')").Scan(&found)
	if err != nil || !found {
		return false, err
	}
	err = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM scheduled_tasks WHERE json_extract(data,'$.nextAt') IS NOT NULL OR json_extract(data,'$.running')=1)`).Scan(&found)
	return found, err
}

func (m *instanceManager) resumeScheduledInstances() {
	for _, record := range m.store.recent() {
		if m.sessions[record.Dir] != nil {
			continue
		}
		if err := m.resumeScheduledInstance(record.Dir); err != nil {
			log.Printf("恢复 %s 的后台管理：%v", record.Name, err)
		}
	}
}

func (m *instanceManager) resumeScheduledInstance(dir string) error {
	path, _ := m.panelPaths(dir)
	found, err := storedSchedules(path)
	if err != nil {
		return err
	}
	if !found {
		// 无计划的服务端只在本机有监管记录时才检查，离线目录不获取面板锁。
		controlPath, err := supervisorPath(dir)
		if err != nil {
			return err
		}
		if _, err = os.Stat(controlPath); os.IsNotExist(err) {
			return nil
		} else if err != nil {
			return err
		}
	}
	profile, err := m.inspectDir(dir)
	if err != nil || !profile.Confirmed {
		return err
	}
	g, err := prepareInstance(profile)
	if err != nil {
		return err
	}
	var liveID string
	if !found {
		live, err := g.managed("")
		if err != nil || live.PID == 0 {
			return err
		}
		liveID = live.LaunchID
	}
	s, err := m.open(profile, g)
	if err != nil {
		return err
	}
	if liveID != "" && s.restarts.seen.LaunchID == liveID {
		// 接管已核实的运行进程时，保留探测与打开历史库之间发生的退出。
		s.restarts.seen = managedExit{}
	}
	s.instanceProfile = &profile
	m.sessions[dir] = s
	s.start(m.ctx)
	return nil
}

func (p *panel) storeSchedule(t scheduledTask) error {
	raw, err := json.Marshal(t)
	if err != nil {
		return err
	}
	_, err = p.db.Exec("INSERT INTO scheduled_tasks(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", t.ID, string(raw))
	if err == nil {
		t.dirty = false
		p.schedules.tasks[t.ID] = t
	}
	return err
}

// 首次打开实例时恢复持久化游标。已过期的触发点和中断的执行均不重新发给游戏。
func (p *panel) loadSchedules(now time.Time) error {
	b := &p.schedules
	if b.tasks != nil {
		return nil
	}
	rows, err := p.db.Query("SELECT id,data FROM scheduled_tasks")
	if err != nil {
		return err
	}
	defer rows.Close()
	tasks := map[string]scheduledTask{}
	damaged := 0
	for rows.Next() {
		var id, data string
		var t scheduledTask
		if err = rows.Scan(&id, &data); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(data), &t); err == nil {
			err = t.validate()
		}
		if err != nil || id != t.ID {
			// 一条坏记录不该让整台服务端打不开，原样留在库里。
			log.Printf("跳过无效的计划任务 %s：%v", id, err)
			damaged++
			continue
		}
		tasks[id] = t
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if damaged > 0 {
		p.setProgress(fmt.Sprintf("有 %d 个定时任务的记录已损坏，没有载入，请到定时任务页核对", damaged))
	}
	b.tasks = tasks
	b.runs = map[*scheduledRun]bool{}
	for _, t := range tasks {
		previous := t.NextAt
		if previous != nil && !previous.After(now) {
			t.Last = &scheduleResult{"missed", previous.In(now.Location()), "面板未运行，已错过触发时间"}
		}
		if t.Running {
			t.Last = &scheduleResult{"missed", now, "面板上次退出前未记录执行结果，本次未重试"}
		}
		if t.Enabled {
			t.NextAt = t.Rule.next(now)
			t.Enabled = t.NextAt != nil
		}
		changed := t.Running || !jsonEqual(previous, t.NextAt)
		t.Running = false
		if changed {
			if err = p.storeSchedule(t); err != nil {
				b.tasks = nil
				return err
			}
		}
	}
	return nil
}

func (p *panel) scheduleLoop(ctx context.Context) {
	last := time.Now()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			if err := p.scheduleTick(ctx, last, now); err != nil {
				log.Printf("计划任务调度：%v", err)
			}
			last = now
		}
	}
}

func (p *panel) scheduleTick(ctx context.Context, previous, now time.Time) error {
	b := &p.schedules
	b.mu.Lock()
	if err := p.loadSchedules(previous); err != nil {
		b.mu.Unlock()
		return err
	}
	var notices []string
	var errs []error
	for _, t := range b.tasks {
		if t.dirty {
			if err := p.storeSchedule(t); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		if t.NextAt == nil || ctx.Err() != nil {
			continue
		}
		// 相邻的多时刻计划可相距不足五分钟，每档公告独立查到它对应的触发点。
		for _, n := range t.Announcements {
			lead := time.Duration(n.Seconds) * time.Second
			if t.NextAt.After(now.Add(lead)) {
				continue
			}
			from := previous
			if now.Sub(from) > 2*time.Second {
				from = now.Add(-2 * time.Second)
			}
			due := t.Rule.next(from.Add(lead))
			if due != nil && !due.Before(*t.NextAt) && due.After(now) && !due.After(now.Add(lead)) {
				notices = append(notices, n.command())
			}
		}
		if t.NextAt.After(now) {
			continue
		}
		due := *t.NextAt
		t.NextAt = t.Rule.next(now)
		t.Enabled = t.NextAt != nil
		if now.Sub(due) >= time.Minute && now.Sub(previous) >= time.Minute {
			t.Last = &scheduleResult{"missed", due, "面板暂停期间已错过触发时间"}
			if err := p.storeSchedule(t); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if err := p.startScheduleRun(ctx, t, due, t.NextAt); err != nil {
			errs = append(errs, err)
		}
	}
	b.mu.Unlock()
	for _, cmd := range notices {
		if ctx.Err() != nil {
			continue
		}
		// say 只发广播；控制台逐行串行写入，备份占用操作槽时也应准点通知玩家。
		live, err := p.control.Session()
		if err == nil && live {
			err = p.control.Send(cmd)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("发送计划公告：%w", err))
		}
	}
	return errors.Join(errs...)
}

func (p *panel) startScheduleRun(ctx context.Context, t scheduledTask, due time.Time, next *time.Time) error {
	// 先写入下一触发点和运行状态。即使游戏收到了指令后面板异常退出，也不会重复发送。
	t.Running = true
	if err := p.storeSchedule(t); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	run := &scheduledRun{t.ID, cancel}
	b := &p.schedules
	b.runs[run] = true
	b.workers.Go(func() {
		defer cancel()
		result := p.runScheduled(ctx, t.scheduleSpec, due, next)
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.runs, run)
		current, ok := b.tasks[t.ID]
		if !ok {
			return
		}
		current.Last = &result
		current.Running = false
		for other := range b.runs {
			if other.id == current.ID {
				current.Running = true
				break
			}
		}
		if err := p.storeSchedule(current); err != nil {
			current.dirty = true
			b.tasks[current.ID] = current
			log.Printf("计划执行结果等待写回：%v", err)
		}
	})
	return nil
}

var errScheduleRunning = errors.New("此任务已有一次执行正在进行")

func scheduleZone(now time.Time) string {
	if name := now.Location().String(); name != "Local" {
		return name
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(target, "/zoneinfo/"); ok {
			return name
		}
	}
	return now.Format("MST (UTC-07:00)")
}

func schedulePreviewLabel(at, now time.Time) string {
	day := at.Format("1 月 2 日")
	switch at.Format(time.DateOnly) {
	case now.Format(time.DateOnly):
		day = "今天"
	case now.AddDate(0, 0, 1).Format(time.DateOnly):
		day = "明天"
	}
	weekdays := [...]string{"日", "一", "二", "三", "四", "五", "六"}
	return fmt.Sprintf("%s %s（周%s）", day, at.Format("15:04"), weekdays[at.Weekday()])
}

func (p *panel) scheduleRequest(ctx context.Context, body object, now time.Time) (int, any, error) {
	var s scheduleSpec
	op := str(body["op"])
	if body != nil && (op == "create" || op == "update" || op == "preview") {
		raw, err := json.Marshal(body["task"])
		if err != nil || json.Unmarshal(raw, &s) != nil {
			return 0, nil, invalid("计划任务的字段格式无效")
		}
		if op == "preview" {
			if err := s.Rule.validate(); err != nil {
				return 0, nil, err
			}
			times := []time.Time{}
			labels := []string{}
			for after := now; len(times) < 3; {
				at := s.Rule.next(after)
				if at == nil || at.Year() > 9999 {
					break
				}
				times = append(times, *at)
				labels = append(labels, schedulePreviewLabel(*at, now))
				after = *at
			}
			return 200, object{"times": times, "labels": labels, "timezone": scheduleZone(now)}, nil
		}
		if err := s.validate(); err != nil {
			return 0, nil, err
		}
	}
	b := &p.schedules
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := p.loadSchedules(now); err != nil {
		return 0, nil, err
	}
	if body == nil {
		tasks := make([]scheduledTask, 0, len(b.tasks))
		for _, task := range b.tasks {
			tasks = append(tasks, task)
		}
		slices.SortFunc(tasks, func(a, b scheduledTask) int {
			if a.Name == b.Name {
				return strings.Compare(a.ID, b.ID)
			}
			return strings.Compare(a.Name, b.Name)
		})
		return 200, object{"tasks": tasks, "timezone": scheduleZone(now), "now": now,
			"maintenance": p.plan.snapshot(), "emptyBackup": p.backupPlan.snapshot()}, nil
	}
	id := str(body["id"])
	task, exists := b.tasks[id]
	switch op {
	case "create", "update":
		if op == "create" {
			var err error
			task = scheduledTask{}
			if task.ID, err = uniqueID(); err != nil {
				return 0, nil, err
			}
		} else if !exists {
			return 0, nil, sql.ErrNoRows
		}
		if !s.Enabled {
			task.NextAt = nil
		} else if !task.Enabled || !jsonEqual(task.Rule, s.Rule) {
			task.NextAt = s.Rule.next(now)
			if task.NextAt == nil {
				return 0, nil, invalid("启用的一次性任务须选择将来的时刻")
			}
		}
		task.scheduleSpec = s
		if err := p.storeSchedule(task); err != nil {
			return 0, nil, err
		}
	case "delete":
		if !exists {
			return 0, nil, sql.ErrNoRows
		}
		if _, err := p.db.Exec("DELETE FROM scheduled_tasks WHERE id=?", id); err != nil {
			return 0, nil, err
		}
		delete(b.tasks, id)
	case "run":
		if !exists {
			return 0, nil, sql.ErrNoRows
		}
		if task.Running {
			return 0, nil, errScheduleRunning
		}
		if err := p.startScheduleRun(ctx, task, now, task.Rule.next(now)); err != nil {
			return 0, nil, err
		}
		return 202, object{"message": "已受理本次立即执行"}, nil
	default:
		return 0, nil, invalid("未知的计划任务操作")
	}
	if op != "create" {
		for run := range b.runs {
			if run.id == id {
				run.cancel()
			}
		}
	}
	if op == "delete" {
		return 200, object{"message": "计划任务已删除"}, nil
	}
	return 200, object{"task": task}, nil
}

func (p *panel) serveSchedules(ctx context.Context, w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/api/schedules" {
		return false
	}
	if r.URL.RawQuery != "" {
		panelError(w, 400, "未知的计划任务查询参数")
		return true
	}
	var body object
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var ok bool
		if body, ok = panelBody(w, r); !ok {
			return true
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		panelError(w, 405, "不支持的计划任务请求")
		return true
	}
	status, result, err := p.scheduleRequest(ctx, body, time.Now())
	switch {
	case errors.Is(err, sql.ErrNoRows):
		panelError(w, 404, "计划任务已删除或不存在")
	case errors.Is(err, errScheduleRunning):
		panelError(w, 409, err.Error())
	case err != nil:
		panelError(w, checkInput(err), err.Error())
	default:
		panelJSON(w, status, result)
	}
	return true
}
