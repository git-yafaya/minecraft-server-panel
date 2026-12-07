package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func instanceFiles(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	files := map[string][32]byte{}
	must(t, filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		// Windows 禁止用第二个句柄读取 panel.lock 的锁区；空文件的摘要由长度即可确定。
		if info.Size() == 0 {
			files[path] = sha256.Sum256(nil)
			return nil
		}
		b, err := os.ReadFile(path)
		files[path] = sha256.Sum256(b)
		return err
	}))
	return files
}

func TestRemoveInstanceAndRebind(t *testing.T) {
	home := t.TempDir()
	store, err := openInstanceStore(home, 8766)
	must(t, err)
	defer store.close()
	m := &instanceManager{ctx: context.Background(), port: 8766, store: store, sessions: map[string]*managedPanel{}}
	defer func() {
		for _, s := range m.sessions {
			s.close()
		}
	}()
	newProfile := func(name string) instanceProfile {
		dir := t.TempDir()
		put(t, filepath.Join(dir, "start.sh"), "exit 0")
		put(t, filepath.Join(dir, "start.bat"), "exit /b 0")
		put(t, filepath.Join(dir, "world", "level.dat"), "玩家的存档")
		p, err := inspectInstance(dir)
		must(t, err)
		p.Name = name
		return p
	}
	remove := func(name, dir string, want int) {
		raw, err := json.Marshal(object{"name": name})
		must(t, err)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8766/api/instances/remove", strings.NewReader(string(raw)))
		req.Header.Set("Origin", "http://127.0.0.1:8766")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-MC-Instance", url.PathEscape(dir))
		w := httptest.NewRecorder()
		m.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("remove %q: %d %s", name, w.Code, w.Body.String())
		}
	}

	first, old := newProfile("列表下一台"), newProfile("旧名字")
	must(t, m.activate(first, true))
	// 旧版本的实例历史库和资料均在游戏目录内。
	legacy := filepath.Join(old.Dir, ".mc-panel", "performance.sqlite3")
	must(t, saveInstanceProfile(old))
	previous, err := openHistory(legacy)
	must(t, err)
	_, err = previous.Exec("INSERT INTO warnings VALUES(unixepoch()*1000,100,2)")
	must(t, err)
	must(t, previous.Close())
	must(t, store.remember(old.Dir, old.Name, legacy, filepath.Join(old.Dir, "backups")))
	must(t, m.activate(old, false))
	s := m.sessions[old.Dir]
	path := s.database
	var count int
	must(t, s.db.QueryRow("SELECT COUNT(*) FROM warnings WHERE behindMs=100 AND ticks=2").Scan(&count))
	if path == legacy || count != 1 {
		t.Fatal("未迁移旧版历史", path, count)
	}
	s.stopCollection()
	fake := &fixtureGame{online: true}
	s.control = fake
	s.start(m.ctx)
	remove(old.Name, first.Dir, 412)
	remove(first.Name, old.Dir, 400)
	remove(old.Name, old.Dir, 400)
	if m.active != old.Dir {
		t.Fatal("运行中的实例被移除")
	}
	fake.mu.Lock()
	fake.online = false
	fake.mu.Unlock()
	_, err = s.db.Exec(`INSERT INTO samples(at) VALUES(unixepoch()*1000);
		INSERT INTO disconnects VALUES(unixepoch()*1000,'x','bye'); INSERT INTO player_joins VALUES(unixepoch()*1000,'x'); INSERT INTO player_samples VALUES(unixepoch()*1000,'x',0,'local');
		INSERT INTO profiles VALUES(unixepoch()*1000,unixepoch()*1000,'{}'); INSERT INTO scheduled_tasks VALUES('old','{}');
		INSERT INTO collection_lines VALUES('log',0,0,'list',X'00'); UPDATE entry_settings SET settings='{}',revision=42;
		INSERT INTO crash_restart VALUES(1,'{"disabled":true}');
		CREATE TABLE unrelated(x); INSERT INTO unrelated VALUES(1);`)
	must(t, err)
	before := instanceFiles(t, old.Dir)
	pickedJava := filepath.Join(home, "java-selection", instanceDigest(old.Dir)+".json")
	put(t, pickedJava, `"/test/bin/java"`)
	_, err = s.db.Exec("CREATE TRIGGER fail_remove BEFORE DELETE ON scheduled_tasks BEGIN SELECT RAISE(ABORT,'test rollback'); END")
	must(t, err)
	remove(old.Name, old.Dir, 503)
	if m.active != old.Dir || store.current() != old.Dir {
		t.Fatal("事务失败丢失实例")
	}
	if !exists(pickedJava) {
		t.Fatal("移除失败丢失 Java 选择")
	}
	must(t, s.db.QueryRow("SELECT COUNT(*) FROM player_joins WHERE name='x'").Scan(&count))
	if count != 1 {
		t.Fatal("事务只清了部分历史")
	}
	_, err = s.db.Exec("DROP TRIGGER fail_remove")
	must(t, err)
	remove(old.Name, old.Dir, 200)
	if exists(pickedJava) {
		t.Fatal("移除后仍保留 Java 选择")
	}
	if m.active != first.Dir || store.current() != first.Dir || len(store.recent()) != 1 {
		t.Fatal("没有切到下一台")
	}
	if !reflect.DeepEqual(before, instanceFiles(t, old.Dir)) {
		t.Fatal("服务端目录文件或内容有变化")
	}
	check, err := historyConnection(path, true)
	must(t, err)
	defer check.Close()
	for _, table := range append(append([]string{}, historyTables...), "scheduled_tasks", "entry_settings", "collection_lines", "crash_restart") {
		must(t, check.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&count))
		if count != 0 {
			t.Fatal(table, count)
		}
	}
	must(t, check.QueryRow("SELECT COUNT(*) FROM unrelated").Scan(&count))
	if count != 1 {
		t.Fatal("误清了其他表")
	}
	must(t, store.db.QueryRow("SELECT (SELECT COUNT(*) FROM instances WHERE dirKey=?)+(SELECT COUNT(*) FROM panels WHERE dirKey=?)", old.Dir, old.Dir).Scan(&count))
	if count != 0 {
		t.Fatal("实例目录仍留在面板库")
	}

	remove(first.Name, first.Dir, 200)
	if m.active != "" || store.current() != "" || len(store.recent()) != 0 || len(m.sessions) != 0 {
		t.Fatal("最后一台移除后非空")
	}
	fresh, err := m.inspectDir(old.Dir)
	must(t, err)
	if fresh.Confirmed || fresh.Name == old.Name {
		t.Fatal("重新接入复用了旧资料", fresh)
	}
	fresh.Name = "重新接入"
	must(t, m.activate(fresh, true))
	if len(m.sessions[old.Dir].schedules.tasks) != 0 {
		t.Fatal("恢复了已移除的计划")
	}
}
