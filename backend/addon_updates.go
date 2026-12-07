package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const addonUpdateTTL = 6 * time.Hour

var errAddonUpdatesChanged = errors.New("可更新文件已变化，请核对最新清单后重试")

type modrinthService struct {
	api, cdn string
	client   *http.Client
}

var officialModrinth = modrinthService{"https://api.modrinth.com/v2", "https://cdn.modrinth.com", &http.Client{Timeout: 2 * time.Minute}}

func (p *panel) modrinth() *modrinthService {
	if p.addons.service != nil {
		return p.addons.service
	}
	return &officialModrinth
}

func addonOrigin(raw, trusted string) bool {
	u, err := url.Parse(raw)
	base, e := url.Parse(trusted)
	return err == nil && e == nil && u.User == nil && u.Scheme == base.Scheme && u.Host != "" && strings.EqualFold(u.Host, base.Host)
}

func (m *modrinthService) request(ctx context.Context, method, rawURL, origin string, body io.Reader) (*http.Response, error) {
	if !addonOrigin(rawURL, origin) {
		return nil, invalid("Modrinth 返回了非受信的下载地址")
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", panelUserAgent())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := *m.client
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !addonOrigin(next.URL.String(), origin) {
			return errors.New("Modrinth 重定向地址无效")
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		if resp != nil { // 重定向被拒时，Do 同时返回响应和具体原因。
			return nil, err
		}
		return nil, fmt.Errorf("无法访问 Modrinth，请检查面板主机的网络后重试。详情：%w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("Modrinth 返回 HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

type modrinthFile struct {
	Filename string `json:"filename"`
	URL      string `json:"url"`
	Hashes   struct {
		SHA1, SHA512 string
	} `json:"hashes"`
	Primary  bool   `json:"primary"`
	FileType string `json:"file_type"`
	Size     int64  `json:"size"`
}
type modrinthVersion struct {
	Version      string         `json:"version_number"`
	Loaders      []string       `json:"loaders"`
	GameVersions []string       `json:"game_versions"`
	Files        []modrinthFile `json:"files"`
}

func (m *modrinthService) lookup(ctx context.Context, target addonTarget, hashes []string) (map[string]modrinthVersion, error) {
	data, err := json.Marshal(object{"hashes": hashes, "algorithm": "sha1", "loaders": target.loaders, "game_versions": []string{target.gameVersion}})
	if err != nil {
		return nil, err
	}
	resp, err := m.request(ctx, http.MethodPost, m.api+"/version_files/update", m.api, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	const limit = 12 << 20
	payload, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(payload) > limit {
		return nil, invalid("Modrinth 响应过大")
	}
	var versions map[string]modrinthVersion
	if err = decode(payload, &versions); err != nil || versions == nil {
		return nil, errors.New("无法读取 Modrinth 的版本响应")
	}
	return versions, nil
}

type addonResult struct {
	File    string `json:"file"`
	State   string `json:"state"`
	Version string `json:"version,omitempty"`
	Message string `json:"message,omitempty"`
}

type addonUpdateKey struct{ profile, sha1 string }

func (t addonTarget) key(hash string) addonUpdateKey {
	return addonUpdateKey{t.kind + "|" + strings.Join(t.loaders, ",") + "|" + t.gameVersion, hash}
}

type cachedAddonUpdate struct {
	state, version, message string
	download                modrinthFile
	at                      time.Time
}

func (u cachedAddonUpdate) result(name string) addonResult {
	return addonResult{File: name, State: u.state, Version: u.version, Message: u.message}
}

type addonUpdateSnapshot struct {
	results             []addonResult
	files               map[string]cachedAddonUpdate
	checkedAt, revision string
}

func (cache *addonCache) snapshot(target addonTarget, items []addonInfo) addonUpdateSnapshot {
	cache.updatesMu.Lock()
	defer cache.updatesMu.Unlock()
	snapshot := addonUpdateSnapshot{results: []addonResult{}, files: map[string]cachedAddonUpdate{}}
	digest := sha256.New()
	var oldest time.Time
	now := time.Now()
	for _, a := range items {
		entry, ok := cache.updates[target.key(a.SHA1)]
		if !ok || now.Sub(entry.at) >= addonUpdateTTL {
			continue
		}
		snapshot.results = append(snapshot.results, entry.result(a.File))
		snapshot.files[a.File] = entry
		if entry.state == "available" {
			fmt.Fprintf(digest, "%q %s %q %q %s\n", a.File, a.SHA1, entry.version, entry.download.Filename, entry.download.Hashes.SHA512)
		}
		if oldest.IsZero() || entry.at.Before(oldest) {
			oldest = entry.at
		}
	}
	if !oldest.IsZero() {
		snapshot.checkedAt = oldest.Format(time.RFC3339)
	}
	snapshot.revision = hex.EncodeToString(digest.Sum(nil))
	return snapshot
}

func (m *modrinthService) chooseUpdate(target addonTarget, hash string, v modrinthVersion, now time.Time) cachedAddonUpdate {
	update := cachedAddonUpdate{state: "unknown", message: "Modrinth 未找到兼容版本", at: now}
	if v.Version == "" || !slices.Contains(v.GameVersions, target.gameVersion) {
		return update
	}
	if !slices.ContainsFunc(v.Loaders, func(loader string) bool { return slices.Contains(target.loaders, loader) }) {
		return update
	}
	update.version = v.Version
	for _, f := range v.Files {
		if strings.EqualFold(hash, f.Hashes.SHA1) {
			update.state, update.message = "current", "已是当前兼容版本"
			return update
		}
	}
	for _, f := range v.Files {
		if f.FileType != "" || !plainAddonFile(f.Filename, false) {
			continue
		}
		if update.download.Filename == "" || f.Primary {
			update.download = f
		}
		if f.Primary {
			break
		}
	}
	f := update.download
	digest, err := hex.DecodeString(f.Hashes.SHA512)
	if len(digest) != 64 || err != nil || f.Size < 0 || f.Size > maxAddonSize || !addonOrigin(f.URL, m.cdn) {
		update.state, update.message = "error", "此版本没有可验证的主 JAR、SHA-512 或安全下载地址"
		return update
	}
	update.state, update.message = "available", "有兼容更新"
	return update
}

func (p *panel) checkAddonUpdates(ctx context.Context, root *os.Root, target addonTarget) (object, error) {
	items, err := p.addonList(root, target.kind)
	if err != nil {
		return nil, err
	}
	cache := &p.addons
	// 同时检查的页面共用查询结果，读取已有缓存无需等待网络。
	cache.checkMu.Lock()
	defer cache.checkMu.Unlock()
	cache.updatesMu.Lock()
	now := time.Now()
	if cache.updates == nil {
		cache.updates = make(map[addonUpdateKey]cachedAddonUpdate)
	}
	for key, entry := range cache.updates {
		if now.Sub(entry.at) >= addonUpdateTTL {
			delete(cache.updates, key)
		}
	}
	knownTarget := target.gameVersion != "" && len(target.loaders) != 0
	pending := []string{}
	seen := map[string]bool{}
	if knownTarget {
		for _, a := range items {
			if a.SHA1 == "" || seen[a.SHA1] {
				continue
			}
			seen[a.SHA1] = true
			if _, ok := cache.updates[target.key(a.SHA1)]; !ok {
				pending = append(pending, a.SHA1)
			}
		}
	}
	cache.updatesMu.Unlock()
	service := p.modrinth()
	failed := map[string]string{}
	for chunk := range slices.Chunk(pending, 100) {
		versions, err := service.lookup(ctx, target, chunk)
		cache.updatesMu.Lock()
		for _, hash := range chunk {
			if err != nil {
				failed[hash] = err.Error()
				continue
			}
			cache.updates[target.key(hash)] = service.chooseUpdate(target, hash, versions[hash], now)
		}
		cache.updatesMu.Unlock()
	}
	snapshot := cache.snapshot(target, items)
	checkedAt := snapshot.checkedAt
	if checkedAt == "" {
		checkedAt = now.Format(time.RFC3339)
	}
	results := make([]addonResult, 0, len(items))
	for _, a := range items {
		r := addonResult{File: a.File, State: "unknown"}
		switch {
		case a.SHA1 == "":
			r.State, r.Message = "error", "无法计算本地 JAR 的 SHA-1"
		case !knownTarget:
			r.Message = "未识别游戏版本或加载器，请核对启动配置后重新检查更新。"
		case failed[a.SHA1] != "":
			r.State, r.Message = "error", failed[a.SHA1]
		default:
			if entry, ok := snapshot.files[a.File]; ok {
				r = entry.result(a.File)
			}
		}
		results = append(results, r)
	}
	return object{"results": results, "cached": knownTarget && len(seen) > 0 && len(pending) == 0, "checkedAt": checkedAt, "updateRevision": snapshot.revision}, nil
}

func verifyInstalledAddon(root *os.Root, path, expected string) error {
	st, err := addonRegular(root, path)
	if err != nil {
		return err
	}
	file, err := root.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(opened, st) || !opened.Mode().IsRegular() {
		return invalid("本地 JAR 已变化，请重新检查更新")
	}
	digest := sha1.New()
	if _, err := io.Copy(digest, file); err != nil {
		return err
	}
	last, err := root.Lstat(path)
	if err != nil || !os.SameFile(last, st) || mark(last) != mark(st) || hex.EncodeToString(digest.Sum(nil)) != expected {
		return invalid("本地 JAR 已变化，请重新检查更新")
	}
	return nil
}

func (p *panel) installAddonUpdate(ctx context.Context, root *os.Root, target addonTarget, a addonInfo, candidate cachedAddonUpdate) (string, error) {
	service, f := p.modrinth(), candidate.download
	resp, err := service.request(ctx, http.MethodGet, f.URL, service.cdn, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.ContentLength > maxAddonSize {
		return "", errAddonTooLarge
	}
	tmp, warning, err := addonTemp(root, target.kind, resp.Body, f.Hashes.SHA512)
	if err != nil {
		return "", err
	}
	defer root.Remove(tmp)
	if err := p.requireStoppedForFiles(); err != nil {
		return "", err
	}
	if err := verifyInstalledAddon(root, filepath.Join(target.kind, a.File), a.SHA1); err != nil {
		return "", err
	}
	next := f.Filename
	if !a.Enabled {
		next += ".disabled"
	}
	location, err := p.replaceAddon(root, target.kind, tmp, a.File, next)
	if err != nil {
		return "", err
	}
	msg := "已安装 " + next + "，原文件已移至 " + location
	if warning != "" {
		msg += "。" + warning
	}
	return msg, nil
}

func (p *panel) applyAddonUpdates(ctx context.Context, root *os.Root, target addonTarget, name string, all bool, revision string) (object, error) {
	items, err := p.addonList(root, target.kind)
	if err != nil {
		return nil, err
	}
	snapshot := p.addons.snapshot(target, items)
	if revision != "" && revision != snapshot.revision {
		return nil, errAddonUpdatesChanged
	}
	results := []addonResult{}
	for _, a := range items {
		if !all && a.File != name {
			continue
		}
		entry, found := snapshot.files[a.File]
		if all && revision != "" && entry.state != "available" {
			continue
		}
		r := addonResult{File: a.File, State: "skipped"}
		switch {
		case !found || time.Since(entry.at) >= addonUpdateTTL:
			r.Message = "请先为此 JAR 检查更新"
		case entry.state != "available":
			r.Message = entry.message
		default:
			r.Version = entry.version
			r.Message, err = p.installAddonUpdate(ctx, root, target, a, entry)
			if err != nil {
				r.State, r.Message = "error", err.Error()
			} else {
				r.State = "updated"
			}
		}
		results = append(results, r)
	}
	if !all && len(results) == 0 {
		results = append(results, addonResult{File: name, State: "error", Message: "未找到原 JAR，请刷新清单"})
	}
	return object{"results": results}, nil
}
