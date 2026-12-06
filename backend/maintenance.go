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
	var deadline time.Time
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
		next, events, e := logEvents(p.logPath(), cursor)
		if e != nil {
			return e
		}
		cursor = next
		for _, row := range events {
			if row.name != "" && row.reason == "" {
				deadline = time.Time{}
			}
		}
		game := p.control.Status()
		switch {
		case !game.Online || !game.PlayersKnown:
			deadline = time.Time{}
			update("waiting", "等待游戏服响应")
		case game.Count != 0:
			deadline = time.Time{}
			update("waiting", fmt.Sprintf("当前 %d 人在线，等待大家离开", game.Count))
		default:
			if deadline.IsZero() {
				deadline = time.Now().Add(delay)
			}
			remaining := int(math.Ceil(time.Until(deadline).Seconds()))
			switch {
			case remaining > 0:
				update("countdown", fmt.Sprintf("当前空服，%d 秒后%s", remaining, operation))
			case !backup && p.backupPlan.pending():
				update("waiting", "已空服，等待备份计划完成")
			case !p.claim():
				update("waiting", "已空服，等待当前服务器操作完成")
			default:
				e := func() error {
					defer p.release()
					if backup {
						if !update("backing-up", "正在核对空服并制作恢复点") {
							return context.Canceled
						}
						if e := p.backupWorld(name, pid); e != nil {
							return e
						}
						update("done", p.getProgress())
						return nil
					}
					if !update("restarting", "正在核对空服并重新载入当前存档") {
						return context.Canceled
					}
					if _, e := p.folder(name); e != nil {
						return e
					}
					holder, e := p.control.Holder(folder)
					if e != nil {
						return e
					}
					if holder != pid {
						return errors.New("当前游戏进程已变化")
					}
					if e = p.stopWorld(folder, true); e != nil {
						return e
					}
					p.setProgress("空服维护正在载入 " + name)
					if e = p.launchWorld(folder); e != nil {
						return e
					}
					p.setProgress("空服维护完成，原存档已上线")
					update("done", p.getProgress())
					return nil
				}()
				if errors.Is(e, errPlayersJoined) {
					deadline = time.Time{}
					p.setProgress("游戏服保持在线，重新等待空服")
					update("waiting", p.getProgress())
				} else {
					return e
				}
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
