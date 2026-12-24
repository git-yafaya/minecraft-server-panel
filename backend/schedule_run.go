package main

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type scheduleResult struct {
	Status  string    `json:"status"`
	At      time.Time `json:"at"`
	Message string    `json:"message"`
}

// 到点时已经无事可做，不算失败。
type scheduleSkip string

func (s scheduleSkip) Error() string { return string(s) }

const errScheduledCommandOffline scheduleSkip = "服务端已停服，本次指令已跳过"

// 服主已经手动停服或开服时，定时任务不该留下一条红色的失败记录。
func scheduleNoop(action string, live bool) error {
	switch {
	case action == "start" && live:
		return scheduleSkip("服务端已在运行，无需再开服")
	case action == "stop" && !live:
		return scheduleSkip("服务端已停服，无需再停服")
	case action == "restart" && !live:
		return scheduleSkip("服务端已停服，本次没有重启")
	case action == "command" && !live:
		return errScheduledCommandOffline
	}
	return nil
}

const scheduleBusyLimit = 10 * time.Minute

func finishedSchedule(status, message string) scheduleResult {
	return scheduleResult{Status: status, At: time.Now(), Message: message}
}

func (p *panel) runScheduled(ctx context.Context, s scheduleSpec, trigger time.Time, next *time.Time) scheduleResult {
	failed := func(err error) scheduleResult { return finishedSchedule("failed", err.Error()) }
	settings, err := p.settings()
	if err != nil {
		return failed(err)
	}
	name := settings["name"]
	var emptyUntil, busyUntil time.Time
	busyReason := "面板正忙"
	var folder, pid string
	var observation emptyObservation
	var sawUnknown, sawOccupied, sawEmpty bool
	if s.EmptyOnly {
		switch s.EmptyWait {
		case "next":
			if next == nil {
				return failed(errors.New("没有下一次空服等待截止时间"))
			}
			emptyUntil = *next
		case "2h":
			emptyUntil = trigger.Add(2 * time.Hour)
		case "24h":
			emptyUntil = trigger.Add(24 * time.Hour)
		default:
			emptyUntil = trigger.Add(30 * time.Minute)
		}
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		now := time.Now()
		if !emptyUntil.IsZero() && busyUntil.IsZero() && !now.Before(emptyUntil) {
			reason := "未能确认连续空服满 60 秒"
			if sawOccupied && !sawUnknown && !sawEmpty {
				reason = "一直有玩家在线"
			} else if !sawOccupied && !sawEmpty {
				reason = "服务端离线或无法确认在线人数"
			}
			return finishedSchedule("skipped", reason)
		}
		if !busyUntil.IsZero() && !now.Before(busyUntil) {
			return finishedSchedule("skipped", busyReason)
		}
		if s.Action == "command" {
			live, e := p.control.Session()
			if e != nil {
				return failed(e)
			}
			if !live {
				return finishedSchedule("skipped", errScheduledCommandOffline.Error())
			}
		}
		ready := true
		if s.EmptyOnly {
			if folder == "" {
				if err = p.checkAction("schedule-empty-restart"); err != nil {
					return failed(err)
				}
				if folder, err = p.folder(name); err != nil {
					return failed(err)
				}
			}
			if err = p.currentWorld(name); err != nil {
				return failed(err)
			}
			holder, e := p.control.Holder(folder)
			if e != nil {
				return failed(e)
			}
			stopped := !validPID(holder) && !p.busy()
			if stopped {
				live, e := p.control.Session()
				if e != nil {
					return failed(e)
				}
				// 进程已在、还没占用存档，说明正在加载，等它开好再判断人数。
				stopped = !live
			}
			if stopped {
				// 停服也算空服：备份直接做停服备份，重启和停服已无事可做。
				if e := scheduleNoop(s.Action, false); e != nil {
					return finishedSchedule("skipped", e.Error())
				}
				pid, observation = "", emptyObservation{}
			} else if pid != "" && holder != pid {
				return finishedSchedule("skipped", "游戏进程已切换，原空服任务已跳过")
			}
			ready = validPID(holder) || stopped
			if ready && !stopped {
				if pid == "" {
					// 先从此进程的日志末端观察，避免旧会话的进服广播影响倒计时。
					observation.cursor, e = logCursorAt(p.logPath())
					if e != nil {
						return failed(e)
					}
					pid = holder
				}
				ready, _, _, err = observation.ready(p, time.Minute, "执行计划任务")
				if err != nil {
					return failed(err)
				}
				state := observation.last
				sawUnknown = sawUnknown || !state.Online || !state.PlayersKnown
				sawEmpty = sawEmpty || state.Online && state.PlayersKnown && state.Count == 0
				sawOccupied = sawOccupied || state.Online && state.PlayersKnown && state.Count > 0
			} else if !ready {
				sawUnknown = true
			}
		}
		switch {
		case !ready:
			busyUntil = time.Time{}
		case p.claim():
			message, e := func() (string, error) {
				defer p.release()
				if err := ctx.Err(); err != nil {
					return "", err
				}
				return p.performScheduled(ctx, s, name, pid)
			}()
			if errors.Is(e, errPlayersJoined) {
				observation.since, busyUntil = time.Time{}, time.Time{}
				break
			}
			if errors.Is(e, context.Canceled) {
				return finishedSchedule("skipped", "等待中的计划已取消")
			}
			if errors.As(e, new(scheduleSkip)) {
				return finishedSchedule("skipped", e.Error())
			}
			// 重启和备份常定在同一时刻。重启一放手，备份就会撞上还在加载的服务端，等它开好再做。
			if errors.Is(e, errServerSettling) {
				busyReason = "服务端一直在开服或停服"
				if busyUntil.IsZero() {
					busyUntil = now.Add(scheduleBusyLimit)
				}
				break
			}
			if e != nil {
				return failed(e)
			}
			return finishedSchedule("success", message)
		case busyUntil.IsZero():
			busyUntil = now.Add(scheduleBusyLimit)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return finishedSchedule("skipped", "面板关闭或计划已变更，等待中的本次执行已取消")
}

// 调用方必须持有实例操作槽。空服动作额外核对存档、进程和游戏线程上的玩家条件。
func (p *panel) performScheduled(ctx context.Context, s scheduleSpec, name, pid string) (string, error) {
	if err := p.currentWorld(name); err != nil {
		return "", err
	}
	live, err := p.control.Session()
	if err != nil {
		return "", err
	}
	if err = scheduleNoop(s.Action, live); err != nil {
		return "", err
	}
	if s.Action == "backup" {
		if err := p.checkAction("backup-world"); err != nil {
			return "", err
		}
		reason := "scheduled"
		if pid != "" {
			reason = "empty"
		}
		err := p.backupWorld(name, pid, reason)
		return p.getProgress(), err
	}
	if pid != "" {
		folder, err := p.folder(name)
		if err != nil {
			return "", err
		}
		holder, err := p.runtimePID(folder)
		if err != nil {
			return "", err
		}
		if holder != pid {
			return "", errors.New("游戏进程已切换，空服操作已取消")
		}
		if s.Action == "command" {
			if err = p.confirmScheduleEmpty(ctx); err != nil {
				return "", err
			}
		} else {
			if err = p.stopWorld(folder, true); err != nil {
				return "", err
			}
			if s.Action == "stop" {
				p.setProgress("空服停服完成")
			} else {
				p.setProgress("空服维护正在载入 " + name)
				if err = p.launchWorld(folder); err != nil {
					return "", err
				}
				p.setProgress("空服维护完成，服务端已重新开服")
			}
			return p.getProgress(), nil
		}
	}
	if s.Action == "command" {
		for i, cmd := range s.Commands {
			if pid != "" {
				cmd = "execute unless entity @a run " + cmd
			}
			if err := p.sendConsoleCommand(cmd); err != nil {
				return "", fmt.Errorf("第 %d 条指令发送失败，已发送 %d 条：%w", i+1, i, err)
			}
		}
		return fmt.Sprintf("已按顺序发送 %d 条指令", len(s.Commands)), nil
	}
	err = p.power(name, s.Action+"-server")
	return p.getProgress(), err
}

// 附条件的标记与无条件的结束标记按序处理。人数突变时只重试尚未发送的整批指令。
func (p *panel) confirmScheduleEmpty(ctx context.Context) error {
	f, err := followLog(p.logPath())
	if err != nil {
		return err
	}
	defer f.Close()
	id, err := uniqueID()
	if err != nil {
		return err
	}
	marker := "mc_panel:empty_" + id
	if err = p.control.Send("execute unless entity @a run data get storage " + marker); err != nil {
		return err
	}
	if err = p.control.Send("data get storage " + marker + "_end"); err != nil {
		return err
	}
	empty, done := false, false
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		if err = f.lines(func(line string) {
			empty = empty || serverSaid(line, "Storage "+marker+" has the following contents: {}")
			done = done || serverSaid(line, "Storage "+marker+"_end has the following contents: {}")
		}); err != nil {
			return err
		}
		if done {
			if !empty {
				return errPlayersJoined
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("未能确认当前空服，本次指令未发送。")
		case <-tick.C:
		}
	}
}
