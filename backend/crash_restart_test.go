package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func restartFixture(t *testing.T) (*panel, *fixtureGame) {
	t.Helper()
	t.Setenv("MC_PANEL_HOME", t.TempDir())
	p, game := testPanel(t)
	must(t, p.loadCrashRestart())
	must(t, os.MkdirAll(filepath.Dir(p.restarts.path), 0700))
	must(t, os.MkdirAll(filepath.Join(p.game, ".mc-panel"), 0700))
	return p, game
}

func fixtureExit(t *testing.T, p *panel, id string, now time.Time, code int, stop crashStopIntent, output, native string) {
	t.Helper()
	// 和新监管器一样，先使上一个启动标识失效，再记录本次子进程的 Wait 结果。
	if err := os.Remove(p.restarts.path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	run, err := beginCrashRun(p.game, id)
	must(t, err)
	defer run.close()
	_, err = run.Write([]byte(output))
	must(t, err)
	if native != "" {
		put(t, filepath.Join(p.game, "crash-reports", native), "Description: native "+id)
	}
	var exitErr error
	if code != 0 {
		exitErr = errors.New("abnormal exit")
	}
	must(t, recordManagedExit(strings.TrimSuffix(p.restarts.path, ".exit"), id, now, run, code, stop, exitErr))
}

func TestCrashRestartExitReasons(t *testing.T) {
	const ready = "[12:00:00] [Server thread/INFO]: Done (1.0s)! For help, type \"help\"\n"
	const stopped = "[12:00:04] [Server thread/INFO]: Stopping the server\n"
	const stoppedByPlayer = "[12:00:04] [Server thread/INFO]: [Alex: Stopping the server]\n"
	const crashed = "[12:00:04] [Server thread/ERROR]: Encountered an unexpected exception\n[12:00:04] [Server thread/INFO]: Stopping server\n"
	for _, c := range []struct {
		name, command, output string
		code                  int
		native, retry         bool
	}{
		{"启动崩溃", "", "", 7, false, true},
		{"信号杀死", "", ready, -1, false, true},
		{"运行中崩溃生成报告", "", ready, 5, true, true},
		{"游戏内正常停服", "", ready + stopped, 0, false, false},
		{"提前退出码零且有原生报告", "", "", 0, true, false},
		{"原版游戏线程崩溃后以退出码零结束", "", ready + crashed, 0, true, true},
		{"运行中写过报告后由玩家停服", "", ready + stoppedByPlayer, 0, true, false},
		{"面板停服或普通计划重启", "stop", ready, 9, true, false},
		{"控制台命名空间停服", "minecraft:stop", ready, 0, false, false},
		{"空服维护及仅空服计划", emptyStopCommand, ready + stopped, 9, true, false},
		{"空服条件未满足随即崩溃", emptyStopCommand, ready + "[12:00:04] [Server thread/INFO]: <Alex> Stopping the server\n", 9, false, true},
		{"空服条件未满足，之后崩溃以退出码零结束", emptyStopCommand, ready + crashed, 0, true, true},
		{"空服停服没有回执也没有报告", emptyStopCommand, ready, 0, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, g := restartFixture(t)
			now := time.Now()
			stop := crashStopIntent{}
			if c.command != "" {
				stop.sent(c.command, &localGame{edition: "java", stopCommand: "stop"})
			}
			native := ""
			if c.native {
				native = "exact native #.txt"
			}
			id := strings.Repeat("d", 32)
			fixtureExit(t, p, id, now, c.code, stop, c.output, native)
			must(t, p.crashRestartTick(context.Background(), now))
			status := p.crashRestartStatus(now)
			if status["enabled"] != true || (status["id"] == id) != c.retry {
				t.Fatal(status)
			}
			if c.retry {
				if p.restarts.seen.ReportID == "" || c.native && p.restarts.seen.ReportID != "minecraft/"+native {
					t.Fatal(p.restarts.seen)
				}
				if p.restarts.seen.ReportID != p.latestCrashAlert().ID || status["remainingMs"] != int64(10000) {
					t.Fatal(status, p.restarts.seen)
				}
			}
			must(t, p.crashRestartTick(context.Background(), now.Add(9999*time.Millisecond)))
			if g.launches != 0 {
				t.Fatal("提前开服")
			}
			must(t, p.crashRestartTick(context.Background(), now.Add(crashRestartDelay)))
			must(t, p.crashRestartTick(context.Background(), now.Add(2*crashRestartDelay)))
			if (g.launches == 1) != c.retry || g.launches > 1 {
				t.Fatal("开服次数", g.launches)
			}
		})
	}
}

func TestCrashRestartRollingLimitAndReport(t *testing.T) {
	p, game := restartFixture(t)
	ctx := context.Background()
	base := time.Now()
	crash := func(n int, at time.Time) string {
		game.online = false
		id := fmt.Sprintf("%032x", n)
		name := fmt.Sprintf("run %d.txt", n)
		fixtureExit(t, p, id, at, 10, crashStopIntent{}, "", name)
		must(t, p.crashRestartTick(ctx, at))
		return "minecraft/" + name
	}
	for i := 0; i < 3; i++ {
		at := base.Add(time.Duration(i) * 30 * time.Second)
		crash(i+1, at)
		must(t, p.crashRestartTick(ctx, at.Add(crashRestartDelay)))
	}
	at := base.Add(2 * time.Minute)
	want := crash(4, at)
	must(t, p.crashRestartTick(ctx, at.Add(crashRestartDelay)))
	if game.launches != 3 || game.online {
		t.Fatalf("触及上限仍在开服：%d", game.launches)
	}
	state, err := p.state(url.Values{"access": {"0"}})
	must(t, err)
	status := state["crashRestart"].(object)
	if status["limited"] != true || status["reportId"] != want || status["id"] != nil {
		t.Fatal(status)
	}
	report, err := p.crashReportForTest(want)
	must(t, err)
	if !strings.Contains(report, fmt.Sprintf("%032x", 4)) {
		t.Fatal(report)
	}
	// 切走一段时间再打开仍说明阻断原因；十分钟过去也不补执行此前已阻断的启动。
	reopened := newPanel(p.game, p.db, p.port, game)
	must(t, reopened.loadCrashRestart())
	must(t, reopened.crashRestartTick(ctx, base.Add(time.Hour)))
	if s := reopened.crashRestartStatus(at); s["reportId"] != want || s["limited"] != true || game.launches != 3 {
		t.Fatal(s, game.launches)
	}
	p = reopened
	firstAttempt := base.Add(crashRestartDelay)
	if s := p.restarts.stored.recentAttempts(firstAttempt.Add(crashRestartWindow - time.Millisecond)); s != 3 {
		t.Fatal(s)
	}
	boundary := firstAttempt.Add(crashRestartWindow)
	crash(5, boundary)
	if p.crashRestartStatus(boundary)["id"] == nil {
		t.Fatal("十分钟边界未释放第一次名额")
	}
	must(t, p.crashRestartTick(ctx, boundary.Add(crashRestartDelay)))
	if game.launches != 4 {
		t.Fatal(game.launches)
	}
}

func (p *panel) crashReportForTest(id string) (string, error) {
	root, err := configRoot(p.game)
	if err != nil {
		return "", err
	}
	defer root.Close()
	_, raw, _, err := readCrash(root, id, false)
	return raw, err
}

func TestCrashRestartCancellationSettingsAndSources(t *testing.T) {
	p, game := restartFixture(t)
	ctx := context.Background()
	now := time.Now()
	id := strings.Repeat("1", 32)
	plain := "[12:00:00 WARN]: 面板：服务端异常退出，10 秒后自动开服（第 1/3 次）"
	must(t, addLine(p.logPath(), plain))
	prior, err := p.logUpdate("", false)
	must(t, err)
	fixtureExit(t, p, id, now, -1, crashStopIntent{}, "", "")
	session := &managedPanel{panel: p}
	if !session.hasWork() {
		t.Fatal("切换前丢失尚未轮询的监管器退出")
	}
	must(t, addLine(p.logPath(), "next game line"))
	state, err := p.state(url.Values{"access": {"0"}})
	must(t, err)
	if state["game"].(object)["state"] != "restart-pending" {
		t.Fatal(state["game"])
	}
	_, _, err = p.action(ctx, object{"action": "cancel-crash-restart", "id": strings.Repeat("2", 32)})
	if err == nil {
		t.Fatal("旧页面取消了其他启动")
	}
	_, _, err = p.action(ctx, object{"action": "cancel-crash-restart", "id": id})
	must(t, err)
	must(t, p.crashRestartTick(ctx, now.Add(time.Minute)))
	if game.launches != 0 || session.hasWork() || p.restarts.stored.recentAttempts(now) != 0 {
		t.Fatal("取消仍占名额或保持待办")
	}
	for _, all := range []bool{false, true} {
		page, err := p.logUpdate("", all)
		must(t, err)
		lines := page["lines"].([]string)
		if len(lines) != 3 || lines[0] != plain || !strings.Contains(lines[1], "10 秒后自动开服（第 1/3 次）") || lines[2] != "next game line" ||
			!slices.Equal(page["panel"].([]int), []int{1}) || len(page["collection"].([]int)) != 0 {
			t.Fatal(page)
		}
		inc, err := p.logUpdate(str(prior["cursor"]), all)
		must(t, err)
		if !slices.Equal(inc["lines"].([]string), lines[1:]) || !slices.Equal(inc["panel"].([]int), []int{0}) {
			t.Fatal(inc)
		}
		repeat, err := p.logUpdate(str(inc["cursor"]), all)
		must(t, err)
		if len(repeat["lines"].([]string)) != 0 {
			t.Fatal("重复记录", repeat)
		}
	}
	if raw := read(t, p.logPath()); raw != plain+"\nnext game line\n" {
		t.Fatal(raw)
	}
	_, _, err = p.action(ctx, object{"action": "set-crash-restart", "enabled": false})
	must(t, err)
	reopened := newPanel(p.game, p.db, p.port, game)
	must(t, reopened.loadCrashRestart())
	if reopened.crashRestartStatus(now)["enabled"] != false || len(reopened.restarts.stored.Notices) != 1 {
		t.Fatal("设置或取消后的日志没有保存")
	}
	fixtureExit(t, reopened, strings.Repeat("3", 32), now, 1, crashStopIntent{}, "", "")
	_, _, err = reopened.action(ctx, object{"action": "set-crash-restart", "enabled": true})
	must(t, err)
	must(t, reopened.crashRestartTick(ctx, now.Add(time.Hour)))
	if game.launches != 0 {
		t.Fatal("打开开关补执行了关闭期间的崩溃")
	}
	fixtureExit(t, reopened, strings.Repeat("4", 32), now, 1, crashStopIntent{}, "", "")
	must(t, reopened.crashRestartTick(ctx, now))
	must(t, reopened.setCrashRestart(false))
	must(t, reopened.crashRestartTick(ctx, now.Add(time.Hour)))
	if game.launches != 0 {
		t.Fatal("关闭开关未取消待执行重启")
	}
	_, err = p.db.Exec("DELETE FROM crash_restart")
	must(t, err)
	added := newPanel(p.game, p.db, p.port, game)
	must(t, added.loadCrashRestart())
	must(t, added.crashRestartTick(ctx, now.Add(time.Hour)))
	if s := added.crashRestartStatus(now); game.launches != 0 || len(s) != 1 || s["enabled"] != true || len(added.restarts.stored.Notices) != 0 {
		t.Fatal("重新接入复用了旧回执、日志或偏好", s)
	}
}

func TestCrashRestartOperationAndShutdown(t *testing.T) {
	p, game := restartFixture(t)
	now := time.Now()
	ctx := context.Background()
	id := strings.Repeat("5", 32)
	fixtureExit(t, p, id, now, 6, crashStopIntent{}, "", "")
	if !p.claim() {
		t.Fatal("fixture busy")
	}
	must(t, p.crashRestartTick(ctx, now.Add(crashRestartDelay)))
	if game.launches != 0 || !p.crashRestartPending() {
		t.Fatal("自动重启抢占了存档操作")
	}
	p.release()
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	must(t, p.crashRestartTick(stopped, now.Add(crashRestartDelay)))
	if game.launches != 0 {
		t.Fatal("面板退出后启动了进程")
	}
	entered, resume := make(chan struct{}), make(chan struct{})
	game.onLaunch = func(string) error { close(entered); <-resume; return nil }
	finished := make(chan error, 1)
	go func() { finished <- p.crashRestartTick(ctx, now.Add(crashRestartDelay)) }()
	<-entered
	if !(&managedPanel{panel: p}).hasWork() || p.cancelCrashRestart(id) == nil {
		t.Fatal("执行中的自动开服被释放或取消")
	}
	must(t, p.crashRestartTick(ctx, now.Add(time.Minute)))
	close(resume)
	must(t, <-finished)
	if game.launches != 1 {
		t.Fatal(game.launches)
	}
}

func TestCrashRestartManualRecoveryStartsNewStreak(t *testing.T) {
	for _, byCommand := range []bool{false, true} {
		t.Run(fmt.Sprintf("主动开服=%t", byCommand), func(t *testing.T) {
			p, game := restartFixture(t)
			now := time.Now()
			ctx := context.Background()
			for i := range 4 {
				game.online = false
				at := now.Add(time.Duration(i) * 20 * time.Second)
				fixtureExit(t, p, fmt.Sprintf("%032x", i+1), at, 7, crashStopIntent{}, "", "")
				must(t, p.crashRestartTick(ctx, at))
				must(t, p.crashRestartTick(ctx, at.Add(crashRestartDelay)))
			}
			if !p.crashRestartStatus(now)["limited"].(bool) || len(p.restarts.stored.Attempts) != 3 {
				t.Fatal("自动开服清除了自己的连续计数")
			}
			if byCommand {
				must(t, p.power("world", "start-server"))
			} else {
				// 游戏内正常停服，面板收到退出码 0，随后接管这次重新开服。
				fixtureExit(t, p, strings.Repeat("5", 32), now.Add(89*time.Second), 0, crashStopIntent{}, "", "")
				must(t, p.crashRestartTick(ctx, now.Add(89*time.Second)))
			}
			game.online = false
			at := now.Add(90 * time.Second)
			fixtureExit(t, p, strings.Repeat("6", 32), at, -1, crashStopIntent{}, "", "")
			must(t, p.crashRestartTick(ctx, at))
			if s := p.crashRestartStatus(at); s["limited"] == true || s["id"] == nil || len(p.restarts.stored.Attempts) != 0 {
				t.Fatal("主动恢复后的首次崩溃被旧连续计数拦截", s)
			}
			if n := p.restarts.stored.Notices; n[len(n)-1].Number != 1 || len(n) != 5 {
				t.Fatal("新一串从第 1 次开始，原有操作记录仍须保留", n)
			}
		})
	}
}

func TestCrashRestartRetriesWhenProcessCannotStart(t *testing.T) {
	p, g := restartFixture(t)
	ctx, now := context.Background(), time.Now()
	id := strings.Repeat("e", 32)
	fixtureExit(t, p, id, now, 1, crashStopIntent{}, "", "")
	g.failLaunches = 1
	at := now.Add(crashRestartDelay)
	if err := p.crashRestartTick(ctx, at); err == nil || g.launches != 1 {
		t.Fatal(err, g.launches)
	}
	if status := p.crashRestartStatus(at); status["id"] != id || status["remainingMs"] != crashRestartDelay.Milliseconds() || !strings.Contains(p.getProgress(), "稍后再试") {
		t.Fatal(status, p.getProgress())
	}
	must(t, p.crashRestartTick(ctx, at.Add(crashRestartDelay-time.Second)))
	must(t, p.crashRestartTick(ctx, at.Add(crashRestartDelay)))
	if g.launches != 2 || !g.online {
		t.Fatal(g.launches, p.getProgress())
	}
	g.online = false
	must(t, p.resetCrashStreak())
	fixtureExit(t, p, strings.Repeat("f", 32), now, 1, crashStopIntent{}, "", "")
	g.failLaunches, g.launches = 9, 0
	for i := range 6 {
		_ = p.crashRestartTick(ctx, now.Add(time.Duration(i+1)*crashRestartDelay))
	}
	if status := p.crashRestartStatus(now); g.launches != crashRestartLimit || status["limited"] != true || status["id"] != nil {
		t.Fatal(g.launches, status)
	}
}

func TestStoppedAtUsesRealExitTime(t *testing.T) {
	p, g := restartFixture(t)
	exit := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(filepath.Join(g.folder, "session.lock"), exit.Add(-time.Hour), exit.Add(-time.Hour)))
	fixtureExit(t, p, strings.Repeat("a", 32), exit, 0, crashStopIntent{direct: true}, "", "")
	must(t, p.crashRestartTick(context.Background(), time.Now()))
	game := func() object {
		state, err := p.state(nil)
		must(t, err)
		return state["game"].(object)
	}
	if got := game()["stoppedAt"]; got != exit.UnixMilli() {
		t.Fatal(got)
	}
	// 之后在面板外又开过服，旧时间就不准了。
	must(t, os.Chtimes(filepath.Join(g.folder, "session.lock"), time.Now(), time.Now()))
	if got := game()["stoppedAt"]; got != nil {
		t.Fatal(got)
	}
}

func TestPowerButtonsRightAfterCrash(t *testing.T) {
	for action, online := range map[string]bool{"restart-server": true, "stop-server": false} {
		p, g := restartFixture(t)
		now := time.Now()
		fixtureExit(t, p, strings.Repeat("c", 32), now, 1, crashStopIntent{}, "", "")
		must(t, p.crashRestartTick(context.Background(), now))
		must(t, p.power("world", action))
		must(t, p.crashRestartTick(context.Background(), now.Add(crashRestartDelay)))
		if g.online != online || p.crashRestartStatus(now)["id"] != nil {
			t.Fatal(action, g.online, g.launches)
		}
	}
}
