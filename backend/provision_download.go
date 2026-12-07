package main

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type officialFile struct {
	URL, SHA1, SHA256 string
	Size              int64
}

type downloadProgress struct {
	Downloaded int64 `json:"downloaded"`
	Total      int64 `json:"total"`
	Speed      int64 `json:"speed"`
}

var errDownloadCanceled = errors.New("用户已取消下载")
var errRangeUnsupported = errors.New("上游不支持可靠的 Range")
var errDownloadChecksum = errors.New("下载文件校验不符")
var temurinRelease = regexp.MustCompile(`^/adoptium/temurin(8|17|21|25)-binaries/releases/download/[^/]+/[^/]+$`)

// 各进程始终锁同一 inode。关闭文件即释放锁，等待者随后可检查已安装版本或复用分段。
func lockOfficialArtifact(ctx context.Context, path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	for {
		ok, err := tryFileLock(f)
		if err != nil {
			f.Close()
			return nil, err
		}
		if ok {
			return f, nil
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, context.Cause(ctx)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func officialURL(u *url.URL) error {
	if u.Scheme == "https" && u.User == nil && (u.Port() == "" || u.Port() == "443") {
		switch strings.ToLower(u.Hostname()) {
		case "piston-meta.mojang.com", "piston-data.mojang.com", "fill.papermc.io", "fill-data.papermc.io",
			"meta.fabricmc.net", "maven.fabricmc.net", "maven.neoforged.net", "api.adoptium.net":
			return nil
		case "github.com":
			if temurinRelease.MatchString(u.Path) && !strings.Contains(u.Path, "/../") {
				return nil
			}
		}
	}
	return invalid("下载地址需要使用受支持的官方 HTTPS 来源：" + u.Hostname())
}

var officialClient = &http.Client{
	Timeout: 15 * time.Minute,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("官方来源重定向过多")
		}
		if len(via) > 0 && via[len(via)-1].URL.Hostname() == "github.com" && req.URL.Scheme == "https" && req.URL.User == nil && (req.URL.Port() == "" || req.URL.Port() == "443") {
			switch req.URL.Hostname() {
			case "release-assets.githubusercontent.com", "objects.githubusercontent.com":
				return nil
			}
		}
		return officialURL(req.URL)
	},
}

func officialRequest(ctx context.Context, method, rawURL string, header http.Header, body ...io.Reader) (*http.Response, error) {
	var input io.Reader
	if len(body) > 0 {
		input = body[0]
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, input)
	if err != nil {
		return nil, err
	}
	if err := officialURL(req.URL); err != nil {
		return nil, err
	}
	if header != nil {
		req.Header = header.Clone()
	}
	req.Header.Set("User-Agent", panelUserAgent())
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := officialClient.Do(req)
	if err != nil {
		// GitHub 重定向可带临时签名，只向调用方报告原始来源和底层错误。
		var detail *url.Error
		if errors.As(err, &detail) {
			return nil, fmt.Errorf("访问官方来源 %s：%w", req.URL.Hostname(), detail.Err)
		}
	}
	return resp, err
}

// 每段的实际文件长度就是断点，进程退出无需依赖额外的进度落盘。
type downloadState struct {
	File      officialFile
	Total     int64
	Validator string
}
type transferMeter struct{ n atomic.Int64 }

func (m *transferMeter) Write(b []byte) (int, error) { m.n.Add(int64(len(b))); return len(b), nil }

func (m *transferMeter) watch(total int64, report func(downloadProgress)) func() {
	if report == nil {
		return func() {}
	}
	previous, then := m.n.Load(), time.Now()
	report(downloadProgress{previous, total, 0})
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			finished := false
			select {
			case <-stop:
				finished = true
			case <-ticker.C:
			}
			n, now := m.n.Load(), time.Now()
			rate := int64(float64(n-previous) / now.Sub(then).Seconds())
			report(downloadProgress{n, total, rate})
			previous, then = n, now
			if finished {
				return
			}
		}
	}()
	return func() { close(stop); <-done }
}

func downloadOfficial(ctx context.Context, dest string, file officialFile, report func(downloadProgress)) error {
	return downloadOfficialParts(ctx, dest, dest+".parts", file, report)
}

func downloadOfficialParts(ctx context.Context, dest, parts string, file officialFile, report func(downloadProgress)) (err error) {
	started := time.Now()
	parsed, err := url.Parse(file.URL)
	if err != nil {
		return err
	}
	if err = officialURL(parsed); err != nil {
		return err
	}
	if file.Size < 0 {
		return errors.New("官方文件大小无效")
	}
	for size, sum := range map[int]string{sha1.Size: file.SHA1, sha256.Size: file.SHA256} {
		if sum != "" {
			raw, e := hex.DecodeString(sum)
			if e != nil || len(raw) != size {
				return errors.New("官方文件摘要格式无效")
			}
		}
	}
	if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	// 部分文件仅在用户显式取消时清除，进程停止和网络故障都保留断点。
	defer func() {
		if errors.Is(context.Cause(ctx), errDownloadCanceled) {
			err = errors.Join(errDownloadCanceled, os.RemoveAll(parts))
		}
	}()
	for attempt := 0; attempt < 2; attempt++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		err = fetchOfficial(ctx, dest, parts, file, report)
		if err == nil {
			if info, e := os.Stat(dest); e == nil {
				log.Printf("下载完成 %s，%d 字节，耗时 %s，官方 SHA-256=%s SHA-1=%s", filepath.Base(dest), info.Size(), time.Since(started).Round(time.Millisecond), file.SHA256, file.SHA1)
			}
		}
		if !errors.Is(err, errDownloadChecksum) {
			return err
		}
		if e := os.RemoveAll(parts); e != nil {
			return errors.Join(err, e)
		}
	}
	return err
}

func parseHTTPRange(s string) (from, to, total int64, ok bool) {
	span, ok := strings.CutPrefix(s, "bytes ")
	if !ok {
		return
	}
	bounds, count, _ := strings.Cut(span, "/")
	a, b, _ := strings.Cut(bounds, "-")
	from, e1 := strconv.ParseInt(a, 10, 64)
	to, e2 := strconv.ParseInt(b, 10, 64)
	total, e3 := strconv.ParseInt(count, 10, 64)
	return from, to, total, e1 == nil && e2 == nil && e3 == nil && from >= 0 && from <= to && to < total
}

func fetchOfficial(ctx context.Context, dest, parts string, file officialFile, report func(downloadProgress)) error {
	resp, err := officialRequest(ctx, http.MethodGet, file.URL, http.Header{"Range": {"bytes=0-0"}})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent, http.StatusRequestedRangeNotSatisfiable, http.StatusBadRequest, http.StatusMethodNotAllowed, http.StatusNotImplemented:
	default:
		return fmt.Errorf("官方来源 %s 返回 HTTP %d", resp.Request.URL.Hostname(), resp.StatusCode)
	}
	state := downloadState{File: file, Total: file.Size}
	validator := resp.Header.Get("ETag")
	if validator == "" || strings.HasPrefix(validator, "W/") {
		validator = resp.Header.Get("Last-Modified")
	}
	state.Validator = validator
	from, to, total, ok := parseHTTPRange(resp.Header.Get("Content-Range"))
	partial := resp.StatusCode == http.StatusPartialContent && ok && from == 0 && to == 0
	if partial {
		state.Total = total
		if file.Size > 0 && file.Size != total {
			return fmt.Errorf("%w：官方大小 %d，收到 %d", errDownloadChecksum, file.Size, total)
		}
	} else if resp.StatusCode == http.StatusOK && resp.ContentLength >= 0 {
		state.Total = resp.ContentLength
	}
	meta := filepath.Join(parts, "state.json")
	var prior downloadState
	if err := readJSON(meta, &prior); err != nil || prior != state || !partial || validator == "" && file.SHA1 == "" && file.SHA256 == "" {
		if err := os.RemoveAll(parts); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(parts, 0700); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err = atomicWrite(meta, data); err != nil {
		return err
	}
	var segments []string
	if partial {
		resp.Body.Close()
		segments, err = downloadRanges(ctx, parts, file.URL, state, report)
		if err != nil && !errors.Is(err, errRangeUnsupported) {
			return err
		}
	}
	if !partial || errors.Is(err, errRangeUnsupported) {
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			resp, err = officialRequest(ctx, http.MethodGet, file.URL, nil)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("官方来源 %s 返回 HTTP %d", resp.Request.URL.Hostname(), resp.StatusCode)
			}
		}
		size := file.Size
		if resp.ContentLength >= 0 {
			if size > 0 && size != resp.ContentLength {
				return fmt.Errorf("%w：官方大小 %d，收到 %d", errDownloadChecksum, size, resp.ContentLength)
			}
			size = resp.ContentLength
		}
		name := filepath.Join(parts, "full")
		var m transferMeter
		stop := m.watch(size, report)
		err = writeDownloadPart(name, resp.Body, size, &m, false)
		stop()
		if err != nil {
			return err
		}
		segments = []string{name}
	}
	joinDir := filepath.Dir(dest)
	if filepath.Dir(parts) == joinDir {
		// Java 缓存同盘，将合并中断留下的文件也纳入分段的清理范围。
		joinDir = parts
	}
	if err := joinDownload(ctx, dest, joinDir, segments, file); err != nil {
		return err
	}
	return os.RemoveAll(parts)
}

type downloadSegment struct {
	name       string
	start, end int64
	have       int64
}

func downloadRanges(ctx context.Context, parts, rawURL string, state downloadState, report func(downloadProgress)) ([]string, error) {
	count := min(state.Total, int64(8))
	var jobs []downloadSegment
	var files []string
	var meter transferMeter
	for i := int64(0); i < count; i++ {
		// 避免 total*i 在大文件上溢出。
		width, extra := state.Total/count, state.Total%count
		start := i*width + min(i, extra)
		end := start + width - 1
		if i < extra {
			end++
		}
		name := filepath.Join(parts, strconv.FormatInt(i, 10))
		var have int64
		if st, err := os.Stat(name); err == nil {
			have = st.Size()
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		if have > end-start+1 {
			return nil, errDownloadChecksum
		}
		meter.n.Add(have)
		files = append(files, name)
		if have < end-start+1 {
			jobs = append(jobs, downloadSegment{name, start, end, have})
		}
	}
	stop := meter.watch(state.Total, report)
	defer stop()
	group, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	for _, part := range jobs {
		wg.Go(func() {
			start := part.start + part.have
			header := http.Header{"Range": {fmt.Sprintf("bytes=%d-%d", start, part.end)}}
			if state.Validator != "" {
				header.Set("If-Range", state.Validator)
			}
			resp, err := officialRequest(group, http.MethodGet, rawURL, header)
			if err != nil {
				cancel(err)
				return
			}
			defer resp.Body.Close()
			from, to, total, ok := parseHTTPRange(resp.Header.Get("Content-Range"))
			if resp.StatusCode != http.StatusPartialContent {
				if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
					cancel(errRangeUnsupported)
				} else {
					cancel(fmt.Errorf("官方分段下载返回 HTTP %d", resp.StatusCode))
				}
				return
			}
			if !ok || from != start || to != part.end || total != state.Total {
				cancel(errRangeUnsupported)
				return
			}
			if err := writeDownloadPart(part.name, resp.Body, to-from+1, &meter, true); err != nil {
				cancel(err)
			}
		})
	}
	wg.Wait()
	return files, context.Cause(group)
}

func writeDownloadPart(name string, input io.Reader, size int64, meter *transferMeter, appendMode bool) error {
	flags := os.O_CREATE | os.O_WRONLY
	if appendMode {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(name, flags, 0600)
	if err != nil {
		return err
	}
	if size > 0 {
		input = io.LimitReader(input, size+1)
	}
	n, err := io.Copy(io.MultiWriter(f, meter), input)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && size > 0 && n != size {
		return fmt.Errorf("下载内容长度 %d，预期 %d：%w", n, size, io.ErrUnexpectedEOF)
	}
	return err
}

func joinDownload(ctx context.Context, dest, joinDir string, segments []string, file officialFile) error {
	// 服务端目录与面板缓存可能在不同磁盘，合并文件放到目标同目录再原子发布。
	f, err := os.CreateTemp(joinDir, ".mc-panel-assemble-*")
	if err != nil {
		return err
	}
	joined := f.Name()
	defer os.Remove(joined)
	defer f.Close()
	writers := []io.Writer{f}
	type check struct {
		digest hash.Hash
		want   string
	}
	var checks []check
	if file.SHA256 != "" {
		checks = append(checks, check{sha256.New(), file.SHA256})
	}
	if file.SHA1 != "" {
		checks = append(checks, check{sha1.New(), file.SHA1})
	}
	for _, c := range checks {
		writers = append(writers, c.digest)
	}
	out := io.MultiWriter(writers...)
	var written int64
	for _, s := range segments {
		if err := ctx.Err(); err != nil {
			return err
		}
		part, err := os.Open(s)
		if err != nil {
			return err
		}
		n, err := io.Copy(out, part)
		part.Close()
		if err != nil {
			return err
		}
		written += n
	}
	if err := f.Close(); err != nil {
		return err
	}
	if file.Size > 0 && file.Size != written {
		return fmt.Errorf("%w：文件长度应为 %d，实际 %d", errDownloadChecksum, file.Size, written)
	}
	for _, c := range checks {
		if actual := hex.EncodeToString(c.digest.Sum(nil)); !strings.EqualFold(actual, c.want) {
			return fmt.Errorf("%w：应为 %s，实际 %s", errDownloadChecksum, c.want, actual)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(joined, dest)
}
