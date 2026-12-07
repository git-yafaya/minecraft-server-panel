package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestInstanceIconOnlyFromKnownRegularPNG(t *testing.T) {
	store, err := openInstanceStore(t.TempDir(), 8765)
	must(t, err)
	defer store.close()
	m := &instanceManager{ctx: context.Background(), store: store, port: 8765}
	dir, err := instanceDirectory(t.TempDir())
	must(t, err)
	other := t.TempDir()
	file := filepath.Join(dir, "server-icon.png")
	bytes := "\x89PNG\r\n\x1a\n"
	put(t, file, bytes)
	put(t, filepath.Join(other, "server-icon.png"), bytes)
	must(t, store.remember(dir, "测试", filepath.Join(dir, "history.db"), filepath.Join(dir, "backups")))
	request := func(root string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/api/instances/icon?dir="+url.QueryEscape(root), nil))
		return rec
	}
	if r := request(dir); r.Code != 200 || r.Body.String() != bytes {
		t.Fatalf("图标响应 %d", r.Code)
	}
	if r := request(other); r.Code != 404 {
		t.Fatal(r.Code)
	}
	must(t, os.Remove(file))
	if err := os.Symlink(filepath.Join(other, "server-icon.png"), file); err == nil && request(dir).Code != 404 {
		t.Fatal("读取了链接图标")
	}
}
