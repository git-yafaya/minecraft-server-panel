package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"
)

const crashRestartDelay = 10 * time.Second
const crashRestartWindow = 10 * time.Minute
const crashRestartLimit = 3

type managedExit struct {
	LaunchID      string
	At            int64
	ReportID      string
	Normal        bool
	StartupFailed bool `json:",omitempty"`
}

// 只有持有监管锁、实际等到游戏进程退出的一方能给面板留下重启依据。
func recordManagedExit(path, id string, at time.Time, run *crashRun, code int, stop crashStopIntent, exitErr error) error {
	reportErr := run.finish(code, stop, exitErr)
	normal := code == 0 || stop.direct || run != nil && run.intentional
	if run == nil && !stop.conditionalAt.IsZero() && at.Sub(stop.conditionalAt) <= stopLimit {
		// 采集日志不可用时，保留刚发出的空服停机意图。
		normal = true
	}
	if run != nil && run.crashed {
		normal = false
	}
	event := managedExit{LaunchID: id, At: at.UnixMilli(), Normal: normal}
	if run != nil {
		event.ReportID = run.reportID
		event.StartupFailed = !run.ready.Load() && !run.intentional && !stop.direct
	}
	raw, err := json.Marshal(event)
	if err == nil {
		err = atomicWrite(path+".exit", raw)
	}
	return errors.Join(reportErr, err)
}

type restartNotice struct {
	ID     int64  `json:"id"`
	At     int64  `json:"at"`
	File   string `json:"file,omitempty"`
	Offset int64  `json:"offset,omitempty"`
	Number int    `json:"number"`
}

type restartPreferences struct {
	Disabled bool            `json:"disabled,omitempty"`
	Limited  string          `json:"limited,omitempty"`
	Attempts []int64         `json:"attempts,omitempty"`
	Notices  []restartNotice `json:"notices,omitempty"`
}

type crashRestart struct {
	mu      sync.Mutex
	stored  restartPreferences
	path    string
	seen    managedExit
	pending bool
	// 上次自动开服连进程都没启动起来的时刻，从这里重新倒计时。
	failedAt int64
}

func (r *crashRestart) dueAt() int64 {
	return max(r.seen.At, r.failedAt) + crashRestartDelay.Milliseconds()
}

func (p *panel) loadCrashRestart() error {
	r := &p.restarts
	var raw string
	err := p.db.QueryRow("SELECT data FROM crash_restart WHERE id=1").Scan(&raw)
	switch {
	case err == nil:
		if err = json.Unmarshal([]byte(raw), &r.stored); err != nil {
			return fmt.Errorf("读取崩溃重启设置：%w", err)
		}
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	path, err := supervisorPath(p.game)
	if err != nil {
		return err
	}
	r.path = path + ".exit"
	// 面板程序关闭期间、移除前或重新接入前的退出不补开服。
	r.seen, err = r.readExit()
	// 旧回执仍用于重启限流，但不能把重新接入的实例标为本次启动失败。
	r.seen.StartupFailed = false
	if err == nil && r.seen.Normal {
		err = p.resetCrashStreak()
	}
	return err
}

func (r *crashRestart) readExit() (managedExit, error) {
	var exit managedExit
	if r.path == "" {
		return exit, nil
	}
	raw, err := regularData(r.path, 4096)
	if os.IsNotExist(err) {
		return exit, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &exit)
	}
	if err == nil && (!panelCrashName.MatchString("exit-"+exit.LaunchID+".txt") || exit.At <= 0) {
		err = invalid("监管器的退出回执无效")
	}
	if err == nil && exit.ReportID != "" {
		_, _, err = crashLocation(exit.ReportID)
	}
	return exit, err
}

// 调用方持有重启锁。先落盘再公布，保存失败时仍能重试。
func (p *panel) storeCrashRestart(next restartPreferences) error {
	raw, err := json.Marshal(next)
	if err == nil {
		_, err = p.db.Exec("INSERT OR REPLACE INTO crash_restart(id,data) VALUES(1,?)", string(raw))
	}
	if err == nil {
		p.restarts.stored = next
	}
	return err
}

func (s restartPreferences) recentAttempts(now time.Time) int {
	var count int
	cutoff := now.Add(-crashRestartWindow).UnixMilli()
	for _, attempt := range s.Attempts {
		if attempt > cutoff {
			count++
		}
	}
	return count
}

func (p *panel) observeCrashExit(now time.Time) error {
	r := &p.restarts
	event, err := r.readExit()
	if err != nil || r.seen.LaunchID == event.LaunchID {
		return err
	}
	next := r.stored
	if event.Normal {
		next.Attempts = nil
	}
	pending := event.LaunchID != "" && !event.Normal && !next.Disabled
	if pending {
		number := next.recentAttempts(now) + 1
		if number > crashRestartLimit {
			next.Limited = event.LaunchID
			pending, number = false, 0
		} else {
			next.Limited = ""
		}
		note := restartNotice{ID: 1, At: event.At, Number: number}
		if last := len(next.Notices) - 1; last >= 0 {
			note.ID = next.Notices[last].ID + 1
		}
		if pos, err := logCursorAt(p.logPath()); err == nil {
			note.File, note.Offset = strconv.FormatUint(pos.inode, 10), pos.offset
		}
		// 控制台最多显示 400 行；取消倒计时也保留已经公布的原因。
		next.Notices = append(slices.Clone(next.Notices[max(0, len(next.Notices)-399):]), note)
	} else {
		next.Limited = ""
	}
	if pending || next.Limited != r.stored.Limited || len(next.Attempts) != len(r.stored.Attempts) {
		if err := p.storeCrashRestart(next); err != nil {
			return err
		}
	}
	r.seen, r.pending = event, pending
	p.forgetObserved()
	return nil
}

func (p *panel) crashRestartPending() bool {
	r := &p.restarts
	r.mu.Lock()
	defer r.mu.Unlock()
	// 切换页面可能正好遇到监管器退出，在释放空闲实例之前先接收最后的回执。
	if err := p.observeCrashExit(time.Now()); err != nil {
		log.Printf("核对崩溃重启：%v", err)
		return true
	}
	return r.pending
}

// 监管器记下的真实退出时间。之后在面板外又开过服的不算数，存档锁文件会更新。
func (p *panel) stoppedAt(folder string) int64 {
	r := &p.restarts
	r.mu.Lock()
	at := r.seen.At
	r.mu.Unlock()
	const lockSlack = 5 * time.Second
	if st, err := os.Stat(filepath.Join(folder, "session.lock")); err == nil && st.ModTime().UnixMilli() > at+lockSlack.Milliseconds() {
		return 0
	}
	return at
}

func (p *panel) crashRestartStatus(now time.Time) object {
	r := &p.restarts
	r.mu.Lock()
	defer r.mu.Unlock()
	status := object{"enabled": !r.stored.Disabled}
	if r.seen.StartupFailed {
		status["startupReport"] = r.seen.ReportID
	}
	if r.pending {
		status["id"] = r.seen.LaunchID
		status["remainingMs"] = max(int64(0), r.dueAt()-now.UnixMilli())
	}
	if r.seen.LaunchID != "" && r.seen.LaunchID == r.stored.Limited {
		status["limited"] = true
		status["reportId"] = r.seen.ReportID
	}
	return status
}

func (p *panel) setCrashRestart(enabled bool) error {
	r := &p.restarts
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := p.observeCrashExit(time.Now()); err != nil {
		return err
	}
	next := r.stored
	next.Disabled = !enabled
	if err := p.storeCrashRestart(next); err != nil {
		return err
	}
	if !enabled {
		r.pending = false
	}
	return nil
}

func (p *panel) cancelCrashRestart(id string) error {
	r := &p.restarts
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := p.observeCrashExit(time.Now()); err != nil {
		return err
	}
	if !r.pending || id == "" || r.seen.LaunchID != id {
		return invalid("本次自动重启已结束或已取消")
	}
	r.pending = false
	return nil
}

// 正常退出或主动重新开服开始新一串尝试；保留控制台已经显示过的面板事件。
func (p *panel) resetCrashStreak() error {
	r := &p.restarts
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.stored
	if len(next.Attempts) == 0 && next.Limited == "" {
		return nil
	}
	next.Attempts, next.Limited = nil, ""
	return p.storeCrashRestart(next)
}

// 主动开停服或恢复已经接管了后续的运行状态，不再执行之前的倒计时。
func (p *panel) clearCrashRestartWait() {
	r := &p.restarts
	r.mu.Lock()
	defer r.mu.Unlock()
	if event, err := r.readExit(); err == nil {
		r.seen = event
		r.seen.StartupFailed = false
	} else {
		log.Printf("清除待重启回执：%v", err)
	}
	r.pending = false
}

func (p *panel) watchCrashRestarts(ctx context.Context) {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if err := p.crashRestartTick(ctx, time.Now()); err != nil {
				log.Printf("崩溃后自动重启：%v", err)
			}
			delay := time.Second
			r := &p.restarts
			r.mu.Lock()
			if left := time.Until(time.UnixMilli(r.dueAt())); r.pending && left > 0 {
				delay = min(left, delay)
			}
			r.mu.Unlock()
			timer.Reset(delay)
		}
	}
}

func (p *panel) crashRestartTick(ctx context.Context, now time.Time) error {
	r := &p.restarts
	r.mu.Lock()
	if err := p.observeCrashExit(now); err != nil {
		r.mu.Unlock()
		return err
	}
	if !r.pending || ctx.Err() != nil || now.UnixMilli() < r.dueAt() || !p.claim() {
		r.mu.Unlock()
		return nil
	}
	defer p.release()
	next := r.stored
	// 每次实际尝试才占用名额，按时间而非崩溃次数滚动限流。
	next.Attempts = slices.DeleteFunc(slices.Clone(next.Attempts), func(at int64) bool {
		return at <= now.Add(-crashRestartWindow).UnixMilli()
	})
	next.Attempts = append(next.Attempts, now.UnixMilli())
	if err := p.storeCrashRestart(next); err != nil {
		r.mu.Unlock()
		return err
	}
	r.pending = false
	event := r.seen
	r.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	config, err := p.settings()
	if err == nil {
		err = p.performPower(config["name"], "start-server", true)
	}
	if err != nil {
		message := "自动重启未完成：" + err.Error()
		again, retryErr := p.retryCrashRestart(event, now)
		if again {
			message += "，稍后再试"
		}
		p.setProgress(message)
		err = errors.Join(err, retryErr)
	}
	return err
}

// 崩溃后端口或存档锁可能过一会儿才释放。没启动起来就再等一轮，仍受 10 分钟 3 次的限制。
func (p *panel) retryCrashRestart(event managedExit, now time.Time) (bool, error) {
	live, err := p.control.Session()
	if err != nil || live {
		return false, err
	}
	r := &p.restarts
	r.mu.Lock()
	defer r.mu.Unlock()
	latest, err := r.readExit()
	if err != nil || latest.LaunchID != event.LaunchID || r.stored.Disabled {
		// 进程启动后又退出的，由新的退出回执决定。
		return false, err
	}
	if r.stored.recentAttempts(now) >= crashRestartLimit {
		next := r.stored
		next.Limited = event.LaunchID
		return false, p.storeCrashRestart(next)
	}
	r.failedAt, r.pending = now.UnixMilli(), true
	return true, nil
}

// 面板事件单独保存在历史库。按当时的游戏日志游标合并，导出和显示共用来源标记。
func withRestartLog(page object, notices []restartNotice, after int64, file string, offsets []int64) object {
	if len(notices) == 0 {
		return page
	}
	last := notices[len(notices)-1].ID
	page["cursor"] = str(page["cursor"]) + "|" + strconv.FormatInt(last, 10)
	if page["reset"] == false && last == after {
		return page
	}
	lines := page["lines"].([]string)
	insert := make(map[int][]string)
	for _, a := range notices {
		if page["reset"] == false && a.ID <= after {
			continue
		}
		pos := 0
		if a.File == file {
			pos, _ = slices.BinarySearch(offsets, a.Offset)
		}
		message := "服务端连续异常退出，10 分钟内已自动开服 3 次，已保持停服"
		if a.Number > 0 {
			message = fmt.Sprintf("服务端异常退出，10 秒后自动开服（第 %d/%d 次）", a.Number, crashRestartLimit)
		}
		line := fmt.Sprintf("[%s WARN]: 面板：%s", time.UnixMilli(a.At).Format("15:04:05"), message)
		insert[pos] = append(insert[pos], line)
	}
	if len(insert) == 0 {
		return page
	}
	var merged []string
	var panelRows, queryRows []int
	query := page["collection"].([]int)
	for i := 0; i <= len(lines); i++ {
		for _, message := range insert[i] {
			panelRows = append(panelRows, len(merged))
			merged = append(merged, message)
		}
		if i < len(lines) {
			if len(query) > 0 && query[0] == i {
				queryRows = append(queryRows, len(merged))
				query = query[1:]
			}
			merged = append(merged, lines[i])
		}
	}
	drop := max(0, len(merged)-400)
	trim := func(rows []int) []int {
		cut, _ := slices.BinarySearch(rows, drop)
		rows = rows[cut:]
		for i := range rows {
			rows[i] -= drop
		}
		return rows
	}
	page["lines"], page["panel"], page["collection"] = merged[drop:], trim(panelRows), trim(queryRows)
	return page
}
