package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestCatalogCacheSharesRequestsAndExpires(t *testing.T) {
	var cache catalogCache
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	fetch := func(ctx context.Context, engine, game string) (serverCatalog, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return serverCatalog{Versions: []string{"26.3"}, selected: mojangGame{ID: "26.3"}}, nil
	}
	key := catalogKey{"fabric", ""}
	first, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { _, err := cache.get(first, t.Context(), key, fetch); result <- err }()
	<-entered
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
	v, err := cache.get(t.Context(), t.Context(), key, fetch)
	if err != nil || calls.Load() != 1 || len(v.Versions) != 1 {
		t.Fatal(v, err, calls.Load())
	}
	_, err = cache.get(t.Context(), t.Context(), catalogKey{"fabric", "26.3"}, fetch)
	if err != nil || calls.Load() != 1 {
		t.Fatal("创建时重新加载了默认版本", err)
	}
	cache.mu.Lock()
	entry := cache.entries[key]
	if remaining := time.Until(entry.expires); remaining < 9*time.Minute || remaining > 10*time.Minute {
		t.Errorf("缓存期限 %v", remaining)
	}
	entry.expires = time.Now().Add(-time.Second)
	cache.mu.Unlock()
	_, err = cache.get(t.Context(), t.Context(), key, fetch)
	if err != nil || calls.Load() != 2 {
		t.Fatal(err, calls.Load())
	}
	fail := func(context.Context, string, string) (serverCatalog, error) {
		return serverCatalog{}, errors.New("未能取得版本")
	}
	key.game = "1.21.1"
	if _, err = cache.get(t.Context(), t.Context(), key, fail); err == nil {
		t.Fatal("读取失败未返回错误")
	}
	if _, err = cache.get(t.Context(), t.Context(), key, fetch); err != nil || calls.Load() != 3 {
		t.Fatal("失败后无法重试", err)
	}
}
