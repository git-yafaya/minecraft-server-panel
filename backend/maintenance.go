package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type emptyObservation struct {
	cursor logCursor
	since  time.Time
	last   gameStatus
}

// 两种空服计划共用连续观察。两次采样之间有人进服又离开，也须从头计时。
func (o *emptyObservation) ready(p *panel, delay time.Duration, operation string) (bool, string, string, error) {
	next, events, err := logEvents(p.logPath(), o.cursor)
	if err != nil {
		return false, "", "", err
	}
	o.cursor = next
	for _, event := range events {
		if event.name != "" && event.reason == "" {
			o.since = time.Time{}
		}
	}
	game := p.control.Status()
	o.last = game
	if !game.Online || !game.PlayersKnown {
		o.since = time.Time{}
		return false, "waiting", "等待游戏服响应", nil
	}
	if game.Count != 0 {
		o.since = time.Time{}
		return false, "waiting", fmt.Sprintf("当前 %d 人在线，等待大家离开", game.Count), nil
	}
	now := time.Now()
	if o.since.IsZero() {
		o.since = now
	}
	remaining := int(math.Ceil(o.since.Add(delay).Sub(now).Seconds()))
	if remaining > 0 {
		return false, "countdown", fmt.Sprintf("当前空服，%d 秒后%s", remaining, operation), nil
	}
	return true, "", "", nil
}

type maintenancePlan struct {
	workers sync.WaitGroup
	mu      sync.Mutex
	state   object
	stop    context.CancelFunc
}

func (m *maintenancePlan) snapshot() object {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == nil {
		return object{"phase": "idle", "message": "当前没有维护计划"}
	}
	return maps.Clone(m.state)
}
func (m *maintenancePlan) pending() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch m.state["phase"] {
	case "waiting", "countdown", "backing-up":
		return true
	}
	return false
}
func (m *maintenancePlan) cancel(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id == "" || m.state["id"] != id || (m.state["phase"] != "waiting" && m.state["phase"] != "countdown") {
		return invalid("这次计划已执行或结束，请刷新")
	}
	m.stop()
	m.state["phase"], m.state["message"] = "cancelled", "本次计划已取消"
	return nil
}
func (m *maintenancePlan) update(ctx context.Context, id, phase, msg string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil || m.state["id"] != id {
		return false
	}
	m.state["phase"], m.state["message"] = phase, msg
	return true
}
func (p *panel) schedule(ctx context.Context, name string, m *maintenancePlan) error {
	folder, e := p.folder(name)
	if e != nil {
		return e
	}
	st, e := os.Stat(p.logPath())
	if e != nil {
		return e
	}
	pid, e := p.control.Holder(folder)
	if e != nil {
		return e
	}
	state := p.control.Status()
	if !validPID(pid) || !state.Online || !state.PlayersKnown || p.busy() {
		return errors.New("请等当前游戏服正常运行，且存档操作完成后再安排维护")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch m.state["phase"] {
	case "waiting", "countdown", "restarting", "backing-up":
		return invalid("已有同类空服计划")
	}
	id, e := uniqueID()
	if e != nil {
		return e
	}
	ctx, stop := context.WithCancel(ctx)
	m.stop = stop
	m.state = object{"id": id, "world": name, "phase": "waiting", "message": "正在核对游戏服人数"}
	m.workers.Add(1)
	go func() {
		defer m.workers.Done()
		defer stop()
		if e := p.watchEmpty(ctx, m, folder, pid, id, cursorFor(st), 60*time.Second, 2*time.Second); e != nil {
			m.update(ctx, id, "error", "空服计划未完成："+e.Error())
		}
	}()
	return nil
}
func (p *panel) watchEmpty(ctx context.Context, m *maintenancePlan, folder, pid, id string, cursor logCursor, delay, poll time.Duration) error {
	name := filepath.Base(folder)
	observation := emptyObservation{cursor: cursor}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	update := func(phase, msg string) bool { return m.update(ctx, id, phase, msg) }
	backup := m == &p.backupPlan
	operation := "保存并重启"
	if backup {
		operation = "备份当前存档"
	}
	for ctx.Err() == nil {
		settings, e := p.settings()
		if e != nil {
			return e
		}
		holder, e := p.control.Holder(folder)
		if e != nil {
			return e
		}
		if settings["name"] != name || holder != pid {
			update("cancelled", "存档或游戏进程已切换，原维护计划已取消")
			return nil
		}
		ready, phase, message, e := observation.ready(p, delay, operation)
		if e != nil {
			return e
		}
		switch {
		case !ready:
			update(phase, message)
		case !backup && p.backupPlan.pending():
			update("waiting", "已空服，等待备份计划完成")
		case !p.claim():
			update("waiting", "已空服，等待当前服务器操作完成")
		default:
			e := func() error {
				defer p.release()
				action, phase, message := "restart", "restarting", "正在核对空服并重新载入当前存档"
				if backup {
					action, phase, message = "backup", "backing-up", "正在核对空服并制作恢复点"
				}
				if !update(phase, message) {
					return context.Canceled
				}
				result, e := p.performScheduled(ctx, scheduleSpec{Action: action}, name, pid)
				if e == nil {
					update("done", result)
				}
				return e
			}()
			if errors.Is(e, errPlayersJoined) {
				observation.since = time.Time{}
				p.setProgress("游戏服保持在线，重新等待空服")
				update("waiting", p.getProgress())
			} else {
				return e
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
	return nil
}
