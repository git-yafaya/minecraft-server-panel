package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func damagedFiles(t *testing.T, path string) []string {
	t.Helper()
	files, err := filepath.Glob(path + ".damaged-*")
	must(t, err)
	return files
}

func TestDamagedHistoryKeepsSchedulesAndStillOpens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "performance.sqlite3")
	db, err := openHistory(path)
	must(t, err)
	p := newPanel(t.TempDir(), db, 0, &fixtureGame{})
	now := time.Now()
	must(t, p.loadSchedules(now))
	task := createScheduledFixture(t, p, scheduleSpec{Name: "每日备份", Enabled: true, Action: "backup", Rule: scheduleRule{Type: "daily", Times: []string{"04:00"}}}, now)
	for i := range 3000 {
		_, err = db.Exec("INSERT INTO samples(at,tpsSource) VALUES(?,?)", i, strings.Repeat("x", 60))
		must(t, err)
	}
	must(t, db.Close())
	// 写坏文件末尾的采样页，模拟断电。
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	must(t, err)
	st, err := f.Stat()
	must(t, err)
	_, err = f.WriteAt([]byte(strings.Repeat("\xff", 8192)), st.Size()-16384)
	must(t, err)
	must(t, f.Close())

	db, notice, err := openRepaired(path, historySettings, openHistory)
	must(t, err)
	defer db.Close()
	if !strings.Contains(notice, "已自动修复") || strings.Contains(notice, "没能找回") || len(damagedFiles(t, path)) != 1 {
		t.Fatal(notice, damagedFiles(t, path))
	}
	reopened := newPanel(p.game, db, 0, &fixtureGame{})
	must(t, reopened.loadSchedules(now))
	if reopened.schedules.tasks[task.ID].Name != "每日备份" {
		t.Fatal(reopened.schedules.tasks)
	}
}

func TestUnreadableDatabasesAreReplacedNotFatal(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "instances.sqlite3")
	put(t, path, strings.Repeat("not a database ", 100))
	store, err := openInstanceStore(home, 8765)
	must(t, err)
	defer store.close()
	if len(damagedFiles(t, path)) != 1 || len(store.recent()) != 0 {
		t.Fatal(damagedFiles(t, path))
	}
	// 健康的库再次打开时不会被动。
	again, err := openInstanceStore(home, 8766)
	must(t, err)
	must(t, again.close())
	if len(damagedFiles(t, path)) != 1 {
		t.Fatal("误判了正常的数据库")
	}
}
