package main

import (
	"context"
	"sync"
	"time"
)

type catalogKey struct{ engine, game string }

type catalogResult struct {
	ready   chan struct{}
	expires time.Time
	catalog serverCatalog
	err     error
}

type catalogCache struct {
	mu      sync.Mutex
	entries map[catalogKey]*catalogResult
}

func (m *instanceManager) cachedCatalog(ctx context.Context, engine, game string) (serverCatalog, error) {
	return m.catalog.get(ctx, m.ctx, catalogKey{engine, game}, listServerCatalog)
}

// 同一目录的预取与打开下拉共享请求。失败后可立即重试，各平台独立加载。
func (c *catalogCache) get(ctx, panelCtx context.Context, key catalogKey, fetch func(context.Context, string, string) (serverCatalog, error)) (serverCatalog, error) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[catalogKey]*catalogResult)
	}
	now := time.Now()
	for k, v := range c.entries {
		if !v.expires.IsZero() && !v.expires.After(now) {
			delete(c.entries, k)
		}
	}
	entry := c.entries[key]
	if entry == nil {
		entry = &catalogResult{ready: make(chan struct{})}
		c.entries[key] = entry
		go func() {
			// 关闭向导仅取消当前等待；同一面板内的其他网页仍可复用这次预取。
			fetchCtx, cancel := context.WithTimeout(panelCtx, time.Minute)
			defer cancel()
			catalog, err := fetch(fetchCtx, key.engine, key.game)
			c.mu.Lock()
			defer c.mu.Unlock()
			entry.catalog, entry.err = catalog, err
			if err != nil {
				delete(c.entries, key)
			} else {
				entry.expires = time.Now().Add(10 * time.Minute)
				// 默认版本与创建时显式指定的同一版本使用同一份官方目录。
				selected := catalogKey{key.engine, catalog.selected.ID}
				if key.game == "" && catalog.selected.ID != "" && c.entries[selected] == nil {
					c.entries[selected] = entry
				}
			}
			close(entry.ready)
		}()
	}
	c.mu.Unlock()
	select {
	case <-entry.ready:
		return entry.catalog, entry.err
	case <-ctx.Done():
		return serverCatalog{}, ctx.Err()
	}
}
