package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type transferRoundTrip func(*http.Request) (*http.Response, error)

func (f transferRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func mockOfficialTransfer(t *testing.T, serve transferRoundTrip) {
	t.Helper()
	before := officialClient
	testClient := *before
	testClient.Transport = serve
	officialClient = &testClient
	t.Cleanup(func() { officialClient = before })
}
func transferResponse(req *http.Request, status int, data []byte) *http.Response {
	h := make(http.Header)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data)), Request: req}
}

const transferFixture = "https://piston-data.mojang.com/server.jar"

func transferFile(data []byte) officialFile {
	digest := sha256.Sum256(data)
	return officialFile{URL: transferFixture, Size: int64(len(data)), SHA256: hex.EncodeToString(digest[:])}
}
func rangeResponse(t *testing.T, req *http.Request, data []byte) (*http.Response, int, int) {
	t.Helper()
	header := req.Header.Get("Range")
	var from, to int
	if _, err := fmt.Sscanf(header, "bytes=%d-%d", &from, &to); err != nil || from < 0 || to >= len(data) || to < from {
		t.Errorf("非法 Range %q", header)
		return transferResponse(req, 416, nil), 0, 0
	}
	r := transferResponse(req, 206, data[from:to+1])
	r.Header.Set("ETag", `"r1"`)
	r.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, len(data)))
	return r, from, to
}

func TestOfficialRangeResumeAndCancel(t *testing.T) {
	data := bytes.Repeat([]byte("abcdefgh01234567"), 1024)
	dest := filepath.Join(t.TempDir(), "server.jar")
	var phase atomic.Int32
	var mu sync.Mutex
	requested := map[int]int{}
	var arrived atomic.Int32
	allRanges := make(chan struct{})
	mockOfficialTransfer(t, func(req *http.Request) (*http.Response, error) {
		if req.UserAgent() != "mc-panel/"+panelVersion {
			t.Errorf("UA %q", req.UserAgent())
		}
		if phase.Load() == 1 {
			return transferResponse(req, 503, nil), nil
		}
		r, from, to := rangeResponse(t, req, data)
		if from == 0 && to == 0 {
			return r, nil
		}
		if phase.Load() == 0 {
			// 八段均返回部分字节后断开；实际已写长度取决于哪个协程首先观察到失败。
			r.Body = io.NopCloser(bytes.NewReader(data[from : from+15]))
		} else {
			if arrived.Add(1) == 8 {
				close(allRanges)
			}
			select {
			case <-allRanges:
			case <-time.After(2 * time.Second):
				return nil, errors.New("八段请求没有同时到达")
			}
			if req.Header.Get("If-Range") != `"r1"` {
				t.Error("未绑定原文件版本")
			}
			mu.Lock()
			requested[to] = from
			mu.Unlock()
		}
		return r, nil
	})
	if err := downloadOfficial(t.Context(), dest, transferFile(data), nil); err == nil {
		t.Fatal("断线仍被判成功")
	}
	var resumed int64
	expected := map[int]int{}
	for i := range 8 {
		part := filepath.Join(dest+".parts", strconv.Itoa(i))
		var have int64
		if st, e := os.Stat(part); e == nil {
			have = st.Size()
			resumed += have
		}
		start := i * len(data) / 8
		expected[(i+1)*len(data)/8-1] = start + int(have)
	}
	if resumed == 0 {
		t.Fatal("分段断点丢失")
	}
	phase.Store(1)
	if err := downloadOfficial(t.Context(), dest, transferFile(data), nil); err == nil {
		t.Fatal("503 应保留原断点")
	}
	phase.Store(2)
	var metrics []downloadProgress
	must(t, downloadOfficial(t.Context(), dest, transferFile(data), func(p downloadProgress) { metrics = append(metrics, p) }))
	if len(requested) != 8 || metrics[0].Downloaded != resumed || metrics[len(metrics)-1].Downloaded != int64(len(data)) || metrics[len(metrics)-1].Total != int64(len(data)) || !bytes.Equal([]byte(read(t, dest)), data) {
		t.Fatalf("续传不完整：%v %v", requested, metrics)
	}
	for to, from := range expected {
		if requested[to] != from {
			t.Fatalf("区段 %d 起点 %d，预期 %d", to, requested[to], from)
		}
	}
	if _, err := os.Stat(dest + ".parts"); !os.IsNotExist(err) {
		t.Fatal("成功后分段仍在")
	}
	cancelDest := dest + "-canceled"
	phase.Store(0)
	if err := downloadOfficial(t.Context(), cancelDest, transferFile(data), nil); err == nil {
		t.Fatal("应断线")
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errDownloadCanceled)
	if err := downloadOfficial(ctx, cancelDest, transferFile(data), nil); !errors.Is(err, errDownloadCanceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(cancelDest + ".parts"); !os.IsNotExist(err) {
		t.Fatal("取消后分段仍在")
	}
}

func TestOfficialRangeFallback(t *testing.T) {
	data := []byte("test file with enough bytes for eight parts")
	for _, mode := range []string{"probe ignored", "segments ignored", "wrong range"} {
		t.Run(mode, func(t *testing.T) {
			var full atomic.Int32
			mockOfficialTransfer(t, func(req *http.Request) (*http.Response, error) {
				if mode == "probe ignored" || req.Header.Get("Range") == "" {
					full.Add(1)
					return transferResponse(req, 200, data), nil
				}
				r, from, to := rangeResponse(t, req, data)
				if from == 0 && to == 0 {
					return r, nil
				}
				if mode == "wrong range" {
					r.Header.Set("Content-Range", fmt.Sprintf("bytes 0-0/%d", len(data)))
					return r, nil
				}
				return transferResponse(req, 200, data), nil
			})
			dest := filepath.Join(t.TempDir(), "file")
			must(t, downloadOfficial(t.Context(), dest, transferFile(data), nil))
			if full.Load() != 1 || read(t, dest) != string(data) {
				t.Fatal("单连接回退失败")
			}
		})
	}
}

func TestOfficialChecksumRetry(t *testing.T) {
	good, bad := []byte("correct"), []byte("damaged")
	for _, always := range []bool{false, true} {
		t.Run(strconv.FormatBool(always), func(t *testing.T) {
			requests := 0
			mockOfficialTransfer(t, func(req *http.Request) (*http.Response, error) {
				requests++
				if requests == 1 || always {
					return transferResponse(req, 200, bad), nil
				}
				return transferResponse(req, 200, good), nil
			})
			dest := filepath.Join(t.TempDir(), "archive")
			err := downloadOfficial(t.Context(), dest, transferFile(good), nil)
			if requests != 2 || always != errors.Is(err, errDownloadChecksum) {
				t.Fatal(requests, err)
			}
			if always {
				if _, e := os.Stat(dest); !os.IsNotExist(e) {
					t.Fatal("发布了无效文件")
				}
			} else if err != nil || read(t, dest) != string(good) {
				t.Fatal(err)
			}
			if _, e := os.Stat(dest + ".parts"); !os.IsNotExist(e) {
				t.Fatal("校验后分段仍在")
			}
		})
	}
}

func TestOfficialDownloadHostsAndRedirects(t *testing.T) {
	for _, raw := range []string{"http://piston-meta.mojang.com/file", "https://user@piston-meta.mojang.com/file", "https://piston-meta.mojang.com:123/file", "https://piston-meta.mojang.com.example/file", "https://github.com/someone/temurin21-binaries/releases/download/v/java", "https://github.com/adoptium/temurin21-binaries-unrelated-binaries/releases/download/v/x", "https://release-assets.githubusercontent.com/arbitrary"} {
		u, e := url.Parse(raw)
		must(t, e)
		if officialURL(u) == nil {
			t.Fatal(raw)
		}
	}
	const gh = "https://github.com/adoptium/temurin21-binaries/releases/download/v/OpenJDK.tar.gz"
	bad := false
	mockOfficialTransfer(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Hostname() == "github.com" {
			resp := transferResponse(req, 302, nil)
			location := "https://release-assets.githubusercontent.com/github-production-release-asset/x"
			if bad {
				location = "https://local.invalid/file"
			}
			resp.Header.Set("Location", location)
			return resp, nil
		}
		if req.URL.Hostname() != "release-assets.githubusercontent.com" {
			t.Fatal("实际访问了白名单外的地址", req.URL)
		}
		return transferResponse(req, 200, []byte("OK")), nil
	})
	r, e := officialRequest(t.Context(), "GET", gh, nil)
	must(t, e)
	r.Body.Close()
	bad = true
	if _, e = officialRequest(t.Context(), "GET", gh, nil); e == nil || !strings.Contains(e.Error(), "官方 HTTPS") {
		t.Fatal(e)
	}
}
