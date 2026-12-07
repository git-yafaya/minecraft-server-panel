package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mc-panel/web"
)

func sendPanelResponse(w http.ResponseWriter, code int, kind string, data []byte) {
	if strings.HasPrefix(kind, "text/") || kind == "application/json" {
		kind += "; charset=utf-8"
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(code)
	_, _ = w.Write(data)
}

func panelJSON(w http.ResponseWriter, code int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		sendPanelResponse(w, 500, "application/json", []byte(`{"error":"无法编码响应"}`))
		return
	}
	sendPanelResponse(w, code, "application/json", data)
}

func panelError(w http.ResponseWriter, code int, message string) {
	panelJSON(w, code, object{"error": message})
}

func panelRequest(w http.ResponseWriter, r *http.Request, port int) bool {
	h := w.Header()
	h.Set("Server", "mc-panel-go")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
	portText := strconv.Itoa(port)
	if r.Host != "127.0.0.1:"+portText && r.Host != "localhost:"+portText {
		panelError(w, 403, "仅允许本机访问")
		return false
	}
	if r.Method == http.MethodPost && r.Header.Get("Origin") != "http://"+r.Host {
		panelError(w, 403, "仅允许本机面板发起操作")
		return false
	}
	return true
}

func panelBody(w http.ResponseWriter, r *http.Request) (object, bool) {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "application/json" {
		panelError(w, 415, "请求格式无效，请刷新页面后重试")
		return nil, false
	}
	if r.ContentLength <= 0 || r.ContentLength > 16384 {
		panelError(w, 400, "请求大小无效")
		return nil, false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	var b object
	if err != nil || decode(data, &b) != nil || b == nil {
		panelError(w, 400, "请求格式无效，请刷新页面后重试")
		return nil, false
	}
	return b, true
}

type panelAsset struct {
	data    []byte
	version string
}

// 哈希针对实际返回的字节，包括下拉组件引用的样式版本。
func assetVersion(data []byte) string {
	return fmt.Sprintf("%s-%x", panelVersion, sha256.Sum256(data))
}

var panelAssets = sync.OnceValue(func() map[string]panelAsset {
	return buildPanelAssets(web.Assets)
})

func buildPanelAssets(source fs.FS) map[string]panelAsset {
	files, err := fs.ReadDir(source, ".")
	if err != nil {
		panic(err)
	}
	assets := make(map[string]panelAsset)
	for _, file := range files {
		name := file.Name()
		if file.IsDir() || name == "joincheck.js" || name == "joincheck.html" {
			continue
		}
		data, err := fs.ReadFile(source, name)
		if err != nil {
			panic(err)
		}
		assets[name] = panelAsset{data, assetVersion(data)}
	}
	reference := regexp.MustCompile(`(?:href|src)="/([a-zA-Z0-9_.-]+\.(?:js|css|png))"`)
	for _, name := range []string{"controls.js", "index.html"} {
		data := reference.ReplaceAllFunc(assets[name].data, func(ref []byte) []byte {
			target := string(reference.FindSubmatch(ref)[1])
			asset, ok := assets[target]
			if !ok {
				panic("缺少嵌入资源 " + target)
			}
			return []byte(string(ref[:len(ref)-1]) + "?v=" + asset.version + "\"")
		})
		assets[name] = panelAsset{data, assetVersion(data)}
	}
	return assets
}

func serveAsset(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	asset, ok := panelAssets()[name]
	if !ok {
		return false
	}
	cache := "no-cache"
	if name != "index.html" && r.URL.Query().Get("v") == asset.version {
		cache = "public, max-age=31536000, immutable"
	}
	w.Header().Set("Cache-Control", cache)
	w.Header().Set("ETag", strconv.Quote(asset.version))
	w.Header().Set("Content-Type", mime.TypeByExtension(filepath.Ext(name)))
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(asset.data))
	return true
}
