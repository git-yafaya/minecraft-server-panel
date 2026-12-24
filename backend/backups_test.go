package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestDeleteBackupRemovesOnlyThatPoint(t *testing.T) {
	p, _ := testPanel(t)
	must(t, p.backup("world"))
	must(t, p.backup("world"))
	points, err := p.pointsList()
	must(t, err)
	items := points["points"].([]object)
	if len(items) != 2 {
		t.Fatal(points)
	}
	gone, kept := str(items[0]["id"]), str(items[1]["id"])

	if !p.claim() {
		t.Fatal("无法占用操作槽")
	}
	if _, _, err = p.action(context.Background(), object{"action": "delete-backup", "current": "world", "point": gone}); err == nil {
		t.Fatal("存档操作进行中不应删除备份")
	}
	p.release()

	status, message, err := p.action(context.Background(), object{"action": "delete-backup", "current": "world", "point": gone})
	must(t, err)
	if status != 200 || message != "备份已删除" {
		t.Fatal(status, message)
	}
	points, err = p.pointsList()
	must(t, err)
	items = points["points"].([]object)
	if len(items) != 1 || str(items[0]["id"]) != kept {
		t.Fatal(points)
	}
	if _, _, err = p.action(context.Background(), object{"action": "delete-backup", "current": "world", "point": gone}); err == nil {
		t.Fatal("重复删除应提示备份不存在")
	}
	if _, _, err = p.action(context.Background(), object{"action": "delete-backup", "current": "world", "point": "../world"}); err == nil {
		t.Fatal("不应接受备份目录外的路径")
	}
}

func replyTo(p *panel, replies map[string]string) func(string) error {
	return func(command string) error {
		if text, ok := replies[command]; ok {
			return addLine(p.logPath(), "[12:34:56] [Server thread/INFO]: "+text)
		}
		return nil
	}
}

func TestOnlineBackupKeepsOwnersAutosaveChoice(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	// 1.12 的回执和句号写法。
	g.onSend = replyTo(p, map[string]string{"save-off": "Saving is already turned off.", "save-all flush": "Saved the world"})
	must(t, p.backup("world"))
	if !slices.Equal(g.sent, []string{"save-off", "save-all flush"}) || exists(p.autosavePath()) {
		t.Fatal(g.sent)
	}
}

func TestBackupReopensAutosaveLeftOffByInterruptedBackup(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	put(t, p.autosavePath(), `{"StartedAt":0}`)
	g.onSend = replyTo(p, map[string]string{"save-off": "Saving is already turned off", "save-all flush": "Saved the game"})
	must(t, p.backup("world"))
	if !slices.Equal(g.sent, []string{"save-off", "save-all flush", "save-on"}) || exists(p.autosavePath()) {
		t.Fatal(g.sent)
	}
}

func TestAutosaveComesBackAfterFailureOrPanelExit(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	g.onSend = func(command string) error {
		if command == "save-all flush" {
			return errors.New("控制台断开")
		}
		return nil
	}
	if err := p.backup("world"); err == nil || !slices.Contains(g.sent, "save-on") || exists(p.autosavePath()) {
		t.Fatal(err, g.sent)
	}
	// 面板在备份途中退出：记录还在，下次后台采样补开。
	g.sent = nil
	put(t, p.autosavePath(), `{"StartedAt":0}`)
	must(t, p.recoverAutosave())
	if !slices.Equal(g.sent, []string{"save-on"}) || exists(p.autosavePath()) {
		t.Fatal(g.sent)
	}
	// 游戏已经重开过，自动存盘本来就是开的。
	g.sent = nil
	put(t, p.autosavePath(), `{"StartedAt":77}`)
	must(t, p.recoverAutosave())
	if len(g.sent) != 0 || exists(p.autosavePath()) {
		t.Fatal(g.sent)
	}
}

func TestCleanStagesRemovesOnlyInterruptedCopies(t *testing.T) {
	p, _ := testPanel(t)
	now := time.Now()
	must(t, os.MkdirAll(p.pointDir(), 0700))
	interrupted := func(base, prefix string) string {
		s, err := newStage(base, prefix)
		must(t, err)
		put(t, filepath.Join(s.dir, "world", "level.dat"), "copy")
		must(t, s.lock.Close())
		return s.dir
	}
	halfBackup, halfRestore := interrupted(p.pointDir(), backupStagePrefix), interrupted(p.game, restoreStagePrefix)
	active, err := newStage(p.pointDir(), backupStagePrefix)
	must(t, err)
	defer active.remove()
	switching, err := newStage(p.game, restoreStagePrefix)
	must(t, err)
	must(t, switching.precious())
	oldStyle, fresh := filepath.Join(p.pointDir(), backupStagePrefix+"old"), filepath.Join(p.pointDir(), backupStagePrefix+"fresh")
	must(t, os.Mkdir(oldStyle, 0700))
	must(t, os.Mkdir(fresh, 0700))
	must(t, os.Chtimes(oldStyle, now, now.Add(-2*unmarkedStageAge)))
	p.cleanStages(now)
	for path, kept := range map[string]bool{halfBackup: false, halfRestore: false, oldStyle: false, active.dir: true, switching.dir: true, fresh: true} {
		if exists(path) != kept {
			t.Error(filepath.Base(path), "应保留：", kept)
		}
	}
}

func TestBackupKeepPrunesOnlyAutomaticPointsOfThisWorld(t *testing.T) {
	p, _ := testPanel(t)
	level := read(t, filepath.Join(p.game, "world", "level.dat"))
	old := func(n int, world, reason string) string {
		id := fmt.Sprintf("20260101-00000%d-aabbccdd", n)
		zipFixture(t, filepath.Join(p.pointDir(), id+".zip"), fmt.Sprintf(`{"format":1,"at":%d,"world":%q,"reason":%q}`, n, world, reason), map[string]string{"level.dat": level})
		return id
	}
	oldest, older, newer := old(1, "world", "scheduled"), old(2, "world", "empty"), old(3, "world", "scheduled")
	manual, safety, other := old(4, "world", "manual"), old(5, "world", "before-restore"), old(6, "other", "scheduled")
	ids := func() []string {
		list, err := p.pointsList()
		must(t, err)
		var out []string
		for _, point := range list["points"].([]object) {
			out = append(out, str(point["id"]))
		}
		return out
	}
	ctx := context.Background()
	run := func() {
		t.Helper()
		if _, err := p.performScheduled(ctx, scheduleSpec{Action: "backup"}, "world", ""); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if len(ids()) != 7 {
		t.Fatal("没设置过时不能删任何备份", ids())
	}
	for _, bad := range []any{json.Number("-1"), json.Number("501"), "3", nil} {
		if _, _, err := p.action(ctx, object{"action": "set-backup-keep", "keep": bad}); err == nil {
			t.Fatal(bad)
		}
	}
	_, _, err := p.action(ctx, object{"action": "set-backup-keep", "keep": json.Number("3")})
	must(t, err)
	must(t, p.backup("world"))
	if len(ids()) != 8 {
		t.Fatal("手动备份不应触发清理", ids())
	}
	run()
	left := ids()
	if len(left) != 7 || slices.Contains(left, oldest) || slices.Contains(left, older) {
		t.Fatal(left)
	}
	for _, id := range []string{newer, manual, safety, other} {
		if !slices.Contains(left, id) {
			t.Fatal("误删", id, left)
		}
	}
	state, err := p.state(url.Values{"backups": {"1"}})
	must(t, err)
	if state["backups"].(object)["keep"] != 3 {
		t.Fatal(state["backups"])
	}
}

func TestFullDiskIsReportedBeforeStoppingServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NTFS 会真的分配空间")
	}
	p, g := testPanel(t)
	must(t, p.backup("world"))
	list, err := p.pointsList()
	must(t, err)
	id := str(list["points"].([]object)[0]["id"])
	// 稀疏文件：账面 8 TB，实际不占空间。
	f, err := os.Create(filepath.Join(g.folder, "huge.mca"))
	must(t, err)
	must(t, errors.Join(f.Truncate(8<<40), f.Close()))
	g.online = true
	for name, err := range map[string]error{"备份": p.backup("world"), "恢复": p.restore("world", id, true)} {
		if err == nil || checkInput(err) != 400 {
			t.Error(name, err)
		}
	}
	if !g.online || len(g.sent) != 0 {
		t.Fatal("空间不足时不该动服务端", g.sent)
	}
}
