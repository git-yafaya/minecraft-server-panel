package main

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"path/filepath"

	"mc-panel/web"
	"strconv"
	"strings"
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
		panelError(w, 415, "需要 JSON 请求")
		return nil, false
	}
	if r.ContentLength <= 0 || r.ContentLength > 16384 {
		panelError(w, 400, "请求大小无效")
		return nil, false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	var b object
	if err != nil || decode(data, &b) != nil || b == nil {
		panelError(w, 400, "需要 JSON 对象")
		return nil, false
	}
	return b, true
}

func serveAsset(w http.ResponseWriter, path string) bool {
	asset := strings.TrimPrefix(path, "/")
	if path == "/" {
		asset = "index.html"
	}
	// 自检模板只通过实例导出，公开页面资源均在嵌入目录顶层。
	if strings.Contains(asset, "/") || asset == "joincheck.js" || asset != "favicon.png" && asset != "index.html" && !strings.HasSuffix(asset, ".js") && !strings.HasSuffix(asset, ".css") {
		return false
	}
	data, err := web.Assets.ReadFile(asset)
	if err != nil {
		return false
	}
	kind := "text/javascript"
	switch filepath.Ext(asset) {
	case ".png":
		kind = "image/png"
	case ".html":
		kind = "text/html"
	case ".css":
		kind = "text/css"
	}
	sendPanelResponse(w, 200, kind, data)
	return true
}
