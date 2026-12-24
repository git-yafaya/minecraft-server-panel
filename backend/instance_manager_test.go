package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestInstanceMenuRequestsSavedPlatformOnDemand(t *testing.T) {
	store, err := openInstanceStore(t.TempDir(), 8765)
	must(t, err)
	defer store.close()
	dir, err := instanceDirectory(t.TempDir())
	must(t, err)
	const entry = "paper-1.21.1-133.jar"
	put(t, filepath.Join(dir, entry), "")
	put(t, filepath.Join(dir, "logs", "latest.log"), "[bootstrap] Loading Paper 1.21.1-133-ver/1.21.1@3cb8529 for Minecraft 1.21.1\n")
	must(t, saveInstanceProfile(instanceProfile{Dir: dir, Entry: entry, Name: "测试服"}))
	must(t, store.remember(dir, "测试服", filepath.Join(dir, "history.db"), filepath.Join(dir, "backups")))
	manager := &instanceManager{port: 8765, store: store}
	for _, query := range []string{"", "?versions=1"} {
		rec := httptest.NewRecorder()
		manager.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/api/instances"+query, nil))
		var list struct {
			Recent    []instanceRecord
			CanReveal bool
		}
		must(t, json.Unmarshal(rec.Body.Bytes(), &list))
		if rec.Code != 200 || len(list.Recent) != 1 || list.Recent[0].Dir != dir {
			t.Fatalf("实例列表 %d: %+v", rec.Code, list)
		}
		if list.CanReveal != (runtime.GOOS == "darwin") {
			t.Fatal("访达入口与面板主机不一致")
		}
		got := list.Recent[0].Identity
		if query == "" {
			if got != nil {
				t.Fatal("常规发现请求加载了其它实例版本", got)
			}
		} else if got == nil || got.Name != "测试服" || got.Platform != "paper" || got.MinecraftVersion != "1.21.1" || got.Software != "Minecraft Java 1.21.1 · Paper 1.21.1-133-ver/1.21.1@3cb8529" {
			t.Fatalf("未运行的已保存实例版本：%+v", got)
		}
	}
}

func TestSwitchKeepsPendingWorkAndRejectsPreviousTab(t *testing.T) {
	home := t.TempDir()
	store, err := openInstanceStore(home, 8765)
	must(t, err)
	defer store.close()
	m := &instanceManager{ctx: context.Background(), port: 8765, store: store, sessions: map[string]*managedPanel{}}
	defer func() {
		for _, s := range m.sessions {
			s.close()
		}
	}()
	profiles := make([]instanceProfile, 0, 2)
	for _, name := range []string{"A", "B"} {
		dir := t.TempDir()
		put(t, filepath.Join(dir, "start.sh"), "exit 0")
		put(t, filepath.Join(dir, "start.bat"), "exit /b 0")
		profile, err := inspectInstance(dir)
		must(t, err)
		profile.Name = name
		profiles = append(profiles, profile)
	}
	a, b := profiles[0], profiles[1]
	blank := a
	blank.Name = "  "
	if err := m.activate(blank, true); err == nil || store.current() != "" {
		t.Fatal("empty name confirmed")
	}
	must(t, m.activate(a, true))
	old := m.sessions[a.Dir]
	if !old.claim() {
		t.Fatal("cannot start isolated operation")
	}
	func() {
		defer old.release()
		must(t, m.activate(b, true))
		if m.sessions[a.Dir] != old || m.sessions[b.Dir] == nil || m.active != b.Dir {
			t.Fatal("lost a running operation when switching")
		}
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8765/api/routes", strings.NewReader("{}"))
		req.Header.Set("Origin", "http://127.0.0.1:8765")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-MC-Instance", url.PathEscape(a.Dir))
		res := httptest.NewRecorder()
		m.ServeHTTP(res, req)
		if res.Code != http.StatusPreconditionFailed {
			t.Fatalf("stale request: %d %s", res.Code, res.Body.String())
		}
		req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8765/api/finder", strings.NewReader(`{"target":"report","id":"missing"}`))
		req.Header.Set("Origin", "http://127.0.0.1:8765")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-MC-Instance", url.PathEscape(a.Dir))
		res = httptest.NewRecorder()
		m.ServeHTTP(res, req)
		if res.Code != http.StatusPreconditionFailed {
			t.Fatalf("旧页的访达请求未被拒绝: %d", res.Code)
		}
	}()
	m.releaseIdle()
	if _, ok := m.sessions[a.Dir]; ok {
		t.Fatal("old idle instance still held")
	}
	must(t, m.activate(a, false))
	if m.active != a.Dir || store.current() != a.Dir {
		t.Fatal("switch back was not remembered")
	}
}

func TestSlowRequestDoesNotBlockSwitchingOrOtherPages(t *testing.T) {
	store, err := openInstanceStore(t.TempDir(), 8765)
	must(t, err)
	defer store.close()
	m := &instanceManager{ctx: context.Background(), port: 8765, store: store, sessions: map[string]*managedPanel{}}
	defer func() {
		for _, s := range m.sessions {
			s.close()
		}
	}()
	var dirs []string
	for _, name := range []string{"A", "B"} {
		dir := t.TempDir()
		put(t, filepath.Join(dir, "start.sh"), "exit 0")
		put(t, filepath.Join(dir, "start.bat"), "exit /b 0")
		profile, err := inspectInstance(dir)
		must(t, err)
		profile.Name = name
		must(t, m.activate(profile, true))
		dirs = append(dirs, profile.Dir)
	}
	slow := m.sessions[dirs[1]]
	started, finish, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	slow.handler = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { close(started); <-finish })
	go func() {
		defer close(finished)
		m.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/api/state", nil))
	}()
	<-started
	switched := make(chan error, 1)
	go func() {
		profile, err := m.inspectDir(dirs[0])
		m.mu.Lock()
		defer m.mu.Unlock()
		if err == nil {
			err = m.activate(profile, false)
		}
		switched <- err
	}()
	select {
	case err := <-switched:
		must(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("慢请求挡住了切换")
	}
	if m.sessions[dirs[1]] != slow {
		t.Fatal("请求没处理完就关掉了实例")
	}
	close(finish)
	<-finished
	m.mu.Lock()
	m.releaseIdle()
	m.mu.Unlock()
	if m.sessions[dirs[1]] != nil {
		t.Fatal("请求结束后应释放空闲实例")
	}
}
