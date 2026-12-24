package main

import (
	"archive/zip"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func splitWorldProgress(t *testing.T, dir, name, progress string) {
	t.Helper()
	put(t, filepath.Join(dir, name+"_nether", "DIM-1", "region", "r.0.0.mca"), progress)
	put(t, filepath.Join(dir, name+"_the_end", "level.dat"), read(t, filepath.Join(dir, name, "level.dat")))
	for _, dim := range worldDimensions {
		put(t, filepath.Join(dir, name+dim.suffix, "data", "progress"), progress)
	}
}

func checkSplitProgress(t *testing.T, dir, name, progress string) {
	t.Helper()
	for _, dim := range worldDimensions {
		if got := read(t, filepath.Join(dir, name+dim.suffix, "data", "progress")); got != progress {
			t.Fatalf("%s 的进度为 %q，需要 %q", name+dim.suffix, got, progress)
		}
	}
}

func TestSplitWorldLayoutBoundaries(t *testing.T) {
	p, _ := testPanel(t)
	const name = "私人 世界"
	must(t, os.Rename(filepath.Join(p.game, "world"), filepath.Join(p.game, name)))
	must(t, p.properties(map[string]string{"level-name": name}))
	put(t, filepath.Join(p.game, "config", "paper-global.yml"), "")
	put(t, filepath.Join(p.game, "world_nether", "DIM-1", "unrelated"), "")
	put(t, filepath.Join(p.game, name+"_nether_copy", "level.dat"), "unrelated")
	folders, err := p.worldFolders(name)
	must(t, err)
	if len(folders) != 1 || !p.compatibility().Capabilities.Worlds {
		t.Fatal(folders)
	}
	splitWorldProgress(t, p.game, name, "initial")
	folders, err = p.worldFolders(name)
	must(t, err)
	if got := slices.Sorted(maps.Keys(folders)); !slices.Equal(got, []string{name, name + "_nether", name + "_the_end"}) {
		t.Fatal(got)
	}
	for _, invalid := range []string{"../" + name, name + "/.", filepath.Join(p.game, name), "../game/" + name} {
		if _, err = p.worldFolders(invalid); err == nil {
			t.Fatal(invalid)
		}
	}
	for _, part := range []string{name + "_nether", name + "_nether/DIM-1", name + "_the_end/level.dat", name + "/session.lock"} {
		t.Run(part, func(t *testing.T) {
			path := filepath.Join(p.game, part)
			must(t, os.Rename(path, path+".original"))
			defer os.Rename(path+".original", path)
			must(t, os.Symlink(path+".original", path))
			defer os.Remove(path)
			if p.compatibility().Capabilities.Worlds || p.backup(name) == nil {
				t.Fatal("接受了链接", part)
			}
		})
	}
	p.backupDir = filepath.Join(p.game, name+"_nether", "backups")
	if p.backup(name) == nil {
		t.Fatal("允许恢复点位于下界内部")
	}
}

func TestSplitWorldBackupRestoreAndSafetyCopy(t *testing.T) {
	p, g := testPanel(t)
	splitWorldProgress(t, p.game, "world", "earlier")
	put(t, filepath.Join(p.game, "world_nether", "session.lock"), "lock")
	put(t, filepath.Join(p.game, "world_the_end", "session.lock"), "lock")
	put(t, filepath.Join(p.game, "world_nether_extra", "level.dat"), "unrelated")
	g.online = true
	g.onSend = func(cmd string) error {
		if cmd == "save-all flush" {
			return addLine(p.logPath(), "[12:34:56 INFO]: Saved the game")
		}
		return nil
	}
	must(t, p.backup("world"))
	list, err := p.pointsList()
	must(t, err)
	item := list["points"].([]object)[0]
	if !slices.Equal(item["dimensions"].([]string), []string{"主世界", "下界", "末地"}) || !slices.Equal(g.sent, []string{"save-off", "save-all flush", "save-on"}) {
		t.Fatal(item, g.sent)
	}
	id := str(item["id"])
	checkArchive := func(id, progress string) {
		t.Helper()
		path, err := p.pointPath(id)
		must(t, err)
		z, err := zip.OpenReader(path)
		must(t, err)
		defer z.Close()
		m, err := pointMetadata(&z.Reader)
		must(t, err)
		if m.Format != 2 {
			t.Fatal(m)
		}
		for _, dim := range worldDimensions {
			r, err := z.Open("world" + dim.suffix + "/data/progress")
			must(t, err)
			b, err := io.ReadAll(r)
			r.Close()
			must(t, err)
			if string(b) != progress {
				t.Fatal(dim.label, string(b))
			}
		}
		for _, f := range z.File {
			if strings.Contains(f.Name, "session.lock") || strings.Contains(f.Name, "_extra") {
				t.Fatal("误收入 ZIP", f.Name)
			}
		}
	}
	checkArchive(id, "earlier")
	if runtime.GOOS == "windows" {
		return
	}
	splitWorldProgress(t, p.game, "world", "later")
	g.failLaunches = 1
	if p.restore("world", id, true) == nil || !g.online {
		t.Fatal("启动失败后没有恢复原世界")
	}
	checkSplitProgress(t, p.game, "world", "later")
	g.onLaunch = func(string) error {
		if exists(filepath.Join(p.game, worldRestoreRecord)) {
			t.Error("目录换好后，等待开服期间不应再留着恢复记录")
		}
		return nil
	}
	must(t, p.restore("world", id, true))
	checkSplitProgress(t, p.game, "world", "earlier")
	list, err = p.pointsList()
	must(t, err)
	items := list["points"].([]object)
	if len(items) != 3 || list["damaged"] != 0 || exists(filepath.Join(p.game, worldRestoreRecord)) {
		t.Fatal(list)
	}
	for _, item := range items {
		if item["reason"] == "before-restore" {
			checkArchive(str(item["id"]), "later")
		}
	}
}

func TestSplitWorldCopyOnlyCatchesUpChangedFiles(t *testing.T) {
	p, _ := testPanel(t)
	splitWorldProgress(t, p.game, "world", "before")
	put(t, filepath.Join(p.game, "world", "gone.dat"), "temporary")
	folders, err := p.worldFolders("world")
	must(t, err)
	calls := 0
	clone := func(src, dest string, files map[string]fileMark) error {
		err := cloneWorld(src, dest, files)
		calls++
		if calls == 2 {
			// 主世界已经复制完毕，正在复制下界时又有玩家数据落盘。
			put(t, filepath.Join(p.game, "world", "data", "progress"), "changed")
			put(t, filepath.Join(p.game, "world", "advancements", "new.json"), "{}")
			must(t, os.Remove(filepath.Join(p.game, "world", "gone.dat")))
		}
		return err
	}
	staged, names, err := p.captureFiles("world", t.TempDir(), folders, clone)
	must(t, err)
	// 只补变过的文件，不把每个维度整份再复制一遍。
	if calls != len(folders) || read(t, filepath.Join(staged, "world", "data", "progress")) != "changed" ||
		read(t, filepath.Join(staged, "world", "advancements", "new.json")) != "{}" || !slices.Contains(names, filepath.Join("world", "advancements", "new.json")) ||
		exists(filepath.Join(staged, "world", "gone.dat")) {
		t.Fatal(calls, names)
	}
}

type worldHolderHook struct {
	*fixtureGame
	onHolder func(string)
}

func (h worldHolderHook) Holder(folder string) (string, error) {
	h.onHolder(folder)
	return h.fixtureGame.Holder(folder)
}

func TestSplitWorldSecondExchangeFailureRollsBack(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不提供自动恢复")
	}
	p, g := testPanel(t)
	splitWorldProgress(t, p.game, "world", "first")
	must(t, p.backup("world"))
	list, err := p.pointsList()
	must(t, err)
	id := str(list["points"].([]object)[0]["id"])
	splitWorldProgress(t, p.game, "world", "current")
	injected := false
	p.control = worldHolderHook{g, func(string) {
		if injected {
			return
		}
		points, _ := filepath.Glob(filepath.Join(p.pointDir(), "*.zip"))
		if len(points) == 2 {
			staging, err := filepath.Glob(filepath.Join(p.game, ".面板恢复-*"))
			must(t, err)
			if len(staging) != 1 {
				t.Fatal(staging)
			}
			src := filepath.Join(staging[0], "world_nether")
			must(t, os.Rename(src, src+"-moved"))
			injected = true
		}
	}}
	if err = p.restore("world", id, false); err == nil || !injected || exists(filepath.Join(p.game, worldRestoreRecord)) {
		t.Fatal(injected, err)
	}
	checkSplitProgress(t, p.game, "world", "current")
}

func TestRestoreWorldNamesAndDimensionMembership(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不提供自动恢复")
	}
	p, g := testPanel(t)
	level := read(t, filepath.Join(g.folder, "level.dat"))
	put(t, filepath.Join(p.game, "world_the_end", "DIM1", "region", "old"), "keep in safety copy")
	const id = "20261205-010101-abcddcba"
	zipPath := filepath.Join(p.pointDir(), id+".zip")
	zipFixture(t, zipPath, `{"format":2,"at":1,"world":"from","reason":"manual"}`, map[string]string{
		"from/level.dat": level, "from_nether/DIM-1/region/new": "restored",
	})
	must(t, p.restore("world", id, false))
	if read(t, filepath.Join(p.game, "world_nether/DIM-1/region/new")) != "restored" || exists(filepath.Join(p.game, "world_the_end")) || exists(filepath.Join(p.game, "from")) {
		t.Fatal("跨存档恢复残留或遗漏维度")
	}
	const legacy = "20261205-010102-abcddcba"
	zipFixture(t, filepath.Join(p.pointDir(), legacy+".zip"), `{"format":1,"at":2,"world":"older","reason":"manual"}`, map[string]string{
		"level.dat": level, "DIM-1/region/legacy": "nether", "DIM1/region/legacy": "end",
	})
	list, err := p.pointsList()
	must(t, err)
	for _, item := range list["points"].([]object) {
		if item["id"] == legacy && !slices.Equal(item["dimensions"].([]string), []string{"主世界", "下界", "末地"}) {
			t.Fatal(item)
		}
	}
	must(t, p.restore("world", legacy, false))
	if exists(filepath.Join(p.game, "world_nether")) || read(t, filepath.Join(g.folder, "DIM1/region/legacy")) != "end" {
		t.Fatal("旧格式的内置维度恢复有误")
	}
}

func TestInvalidSplitArchiveRejectedBeforeStopping(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不提供自动恢复")
	}
	p, g := testPanel(t)
	g.online = true
	const id = "20261205-010101-abcddcba"
	level := read(t, filepath.Join(g.folder, "level.dat"))
	for _, bad := range []string{"world_nether/../level.dat", "world_nether/level.dat", "world_nether/session.lock", "world_nether/readme", "elsewhere/level.dat", "world_the_end/DIM1"} {
		files := map[string]string{"world/level.dat": level, bad: "broken"}
		if bad == "world_the_end/DIM1" {
			files["world_the_end/level.dat"] = level
		}
		zipFixture(t, filepath.Join(p.pointDir(), id+".zip"), `{"format":2,"at":1,"world":"world","reason":"manual"}`, files)
		if p.restore("world", id, true) == nil || len(g.sent) != 0 || !g.online {
			t.Fatal("未在停服前拒绝", bad)
		}
	}
}

func TestInterruptedSplitRestoreBlocksNextLaunch(t *testing.T) {
	p, g := testPanel(t)
	put(t, filepath.Join(p.game, worldRestoreRecord), `{"world":"world"}`)
	if p.power("world", "start-server") == nil || p.backup("world") == nil || p.compatibility().Capabilities.Worlds || g.launches != 0 {
		t.Fatal("未核对已中断的切换就再次使用世界")
	}
	g.online = true
	must(t, p.power("world", "stop-server"))
}

func TestNewWorldRetiresDimensionsTogether(t *testing.T) {
	for _, outcome := range []string{"success", "retire-error", "startup-error"} {
		t.Run(outcome, func(t *testing.T) {
			p, g := testPanel(t)
			splitWorldProgress(t, p.game, "world", "original")
			g.online = true
			level := read(t, filepath.Join(g.folder, "level.dat"))
			g.onLaunch = func(dir string) error {
				settings, err := p.settings()
				if err != nil {
					return err
				}
				name := settings["name"]
				g.folder = filepath.Join(dir, name)
				if name != "world" {
					put(t, filepath.Join(g.folder, "level.dat"), level)
					splitWorldProgress(t, dir, name, "new")
				}
				return nil
			}
			g.onSend = func(cmd string) error {
				switch cmd {
				case "gamerule keepInventory true":
					return addLine(p.logPath(), "[12:34:56 INFO]: Gamerule keepInventory is now set to: true")
				case "save-all flush":
					return addLine(p.logPath(), "[12:34:56 INFO]: Saved the game")
				}
				return nil
			}
			if outcome == "startup-error" {
				g.failLaunches = 1
			}
			archive := filepath.Join(t.TempDir(), "old-group")
			calls := 0
			err := p.newWorld("world", func(group string) error {
				calls++
				checkSplitProgress(t, group, "world", "original")
				if outcome == "retire-error" {
					return errors.New("归档夹具失败")
				}
				return os.Rename(group, archive)
			})
			if !g.online || (err != nil) != (outcome != "success") {
				t.Fatal(err, g.online)
			}
			if outcome == "startup-error" {
				settings, err := p.settings()
				must(t, err)
				if calls != 0 || settings["name"] != "world" {
					t.Fatal(calls, settings)
				}
				checkSplitProgress(t, p.game, "world", "original")
				return
			}
			if calls != 1 {
				t.Fatal(calls)
			}
			checkSplitProgress(t, p.game, filepath.Base(g.folder), "new")
			if outcome == "retire-error" {
				checkSplitProgress(t, p.game, "world", "original")
				return
			}
			checkSplitProgress(t, archive, "world", "original")
			for _, dim := range worldDimensions {
				if exists(filepath.Join(p.game, "world"+dim.suffix)) {
					t.Fatal(dim.label)
				}
			}
		})
	}
}

type failedWorldStartup struct {
	*fixtureGame
	failReady bool
}

func (g *failedWorldStartup) Holder(folder string) (string, error) {
	if g.failReady && g.launches == 1 && g.online {
		g.failReady = false
		return "", errors.New("本次启动未能确认世界锁")
	}
	return g.fixtureGame.Holder(folder)
}

func TestRestoreStopsFailedStartupAndReturnsRegeneratedDimension(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不提供自动恢复")
	}
	p, g := testPanel(t)
	splitWorldProgress(t, p.game, "world", "original")
	id := "20261205-010101-abcddcba"
	zipFixture(t, filepath.Join(p.pointDir(), id+".zip"), `{"format":1,"at":1,"world":"world","reason":"manual"}`, map[string]string{
		"level.dat": read(t, filepath.Join(g.folder, "level.dat")),
	})
	p.control = &failedWorldStartup{g, true}
	g.online = true
	g.onLaunch = func(string) error {
		if g.launches == 1 {
			put(t, filepath.Join(p.game, "world_nether", "DIM-1", "created-while-starting"), "new")
		}
		return nil
	}
	if err := p.restore("world", id, true); err == nil || !g.online || g.launches != 2 || !slices.Equal(g.sent, []string{"stop", "stop"}) {
		t.Fatal(err, g.online, g.launches, g.sent)
	}
	checkSplitProgress(t, p.game, "world", "original")
	if exists(filepath.Join(p.game, worldRestoreRecord)) || exists(filepath.Join(p.game, "world_nether", "DIM-1", "created-while-starting")) {
		t.Fatal("失败的恢复残留了新生成的维度或恢复标记")
	}
}

func TestIncompleteSplitRollbackRetainsStagingAndSafetyPoint(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不提供自动恢复")
	}
	p, g := testPanel(t)
	splitWorldProgress(t, p.game, "world", "earlier")
	must(t, p.backup("world"))
	points, err := p.pointsList()
	must(t, err)
	id := str(points["points"].([]object)[0]["id"])
	splitWorldProgress(t, p.game, "world", "later")
	g.online, g.failLaunches = true, 1
	record := filepath.Join(p.game, worldRestoreRecord)
	var recovery struct {
		StagingDirectory, BeforeRestorePoint string
	}
	missing := ""
	p.control = worldHolderHook{g, func(string) {
		if missing == "" && exists(record) {
			must(t, readJSON(record, &recovery))
			path := filepath.Join(recovery.StagingDirectory, "world_nether")
			missing = path + "-moved"
			must(t, os.Rename(path, missing))
		}
	}}
	if p.restore("world", id, true) == nil || missing == "" || !exists(record) || !exists(recovery.StagingDirectory) || g.online {
		t.Fatal("未保留回滚材料", recovery)
	}
	must(t, checkPoint(recovery.BeforeRestorePoint))
	if read(t, filepath.Join(missing, "data/progress")) != "later" || p.power("world", "start-server") == nil {
		t.Fatal("未能保留并保护原维度")
	}
}

type lockedAfterStop struct {
	*fixtureGame
	folder string
}

func (g lockedAfterStop) Holder(folder string) (string, error) {
	if !g.online && folder == g.folder {
		return "456", nil
	}
	return g.fixtureGame.Holder(folder)
}

func TestForeignDimensionLockAfterStopKeepsOriginalOffline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不提供自动恢复")
	}
	p, g := testPanel(t)
	splitWorldProgress(t, p.game, "world", "original")
	must(t, p.backup("world"))
	points, err := p.pointsList()
	must(t, err)
	id := str(points["points"].([]object)[0]["id"])
	g.online = true
	p.control = lockedAfterStop{g, filepath.Join(p.game, "world_nether")}
	if p.restore("world", id, true) == nil || g.launches != 0 || g.online {
		t.Fatal("维度被其他进程占用时仍然重新开服")
	}
	checkSplitProgress(t, p.game, "world", "original")
}
