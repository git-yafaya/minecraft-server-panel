package main

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

func TestVersionedAssetURLsAndCache(t *testing.T) {
	// 模拟同版本二进制的两次构建。只改下拉样式，也须级联改变页面引用的脚本 URL。
	urls := func(style string) (string, string) {
		input := fstest.MapFS{
			"dropdown.css": {Data: []byte(style)},
			"controls.js":  {Data: []byte(`href="/dropdown.css"`)},
			"index.html":   {Data: []byte(`<script src="/controls.js"></script>`)},
		}
		assets := buildPanelAssets(input)
		return string(assets["controls.js"].data), string(assets["index.html"].data)
	}
	firstStyle, firstScript := urls("body{}")
	secondStyle, secondScript := urls("input{}")
	if firstStyle == secondStyle || firstScript == secondScript {
		t.Fatal("资源内容变化未更新引用 URL", firstStyle, secondStyle, firstScript, secondScript)
	}
	request := func(method, path, tag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		if !serveAsset(w, r) {
			t.Fatalf("未找到 %s", path)
		}
		return w
	}
	index := request("GET", "/index.html", "")
	tag := index.Header().Get("ETag")
	if index.Header().Get("Cache-Control") != "no-cache" || tag == "" || request("GET", "/", tag).Code != 304 {
		t.Fatal(index.Header())
	}
	html := index.Body.String()
	refs := regexp.MustCompile(`(?:src|href)="(/[^"]+\.(?:js|css)[^"]*)"`).FindAllStringSubmatch(html, -1)
	if len(refs) < 2 {
		t.Fatal("没有页面资源引用")
	}
	for _, ref := range refs {
		url := ref[1]
		if !strings.Contains(url, "?v="+panelVersion+"-") {
			t.Fatal(url)
		}
		resp := request("HEAD", url, "")
		if resp.Code != 200 || !strings.Contains(resp.Header().Get("Cache-Control"), "immutable") || resp.Body.Len() != 0 {
			t.Fatal(url, resp.Header())
		}
	}
	if request("GET", "/controls.js?v=old", "").Header().Get("Cache-Control") != "no-cache" {
		t.Fatal("旧版本参数被长缓存")
	}
}
