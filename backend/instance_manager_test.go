package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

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
