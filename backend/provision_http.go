package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

type provisionState struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	Stage      string `json:"stage"`
	Error      string `json:"error,omitempty"`
	Dir        string `json:"dir,omitempty"`
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
	Speed      int64  `json:"speed"`
}

type provisionJob struct {
	mu     sync.Mutex
	state  provisionState
	cancel context.CancelCauseFunc
	done   chan struct{}
}

func (j *provisionJob) snapshot() provisionState {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.state
}
func (j *provisionJob) step(stage string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.state.Stage = stage
	j.state.Downloaded, j.state.Total, j.state.Speed = 0, 0, 0
}
func (j *provisionJob) progress(p downloadProgress) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.state.Downloaded, j.state.Total, j.state.Speed = p.Downloaded, p.Total, p.Speed
}
func (j *provisionJob) committed(dir string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.state.Dir = dir
}

var provisionSteps = map[string]string{"server": "下载服务端", "java": "准备 Java", "install": "安装服务端", "config": "写入配置"}

func (m *instanceManager) beginJob(stage string, run func(context.Context, *provisionJob) error) (*provisionJob, error) {
	if m.provision != nil && m.provision.snapshot().Status == "running" {
		return nil, invalid("已有下载或创建任务在执行，请等待完成或取消")
	}
	ctx, cancel := context.WithCancelCause(m.ctx)
	j := &provisionJob{state: provisionState{ID: rand.Text(), Status: "running", Stage: stage}, cancel: cancel, done: make(chan struct{})}
	m.provision = j
	go func() {
		defer close(j.done)
		defer cancel(nil)
		err := run(ctx, j)
		j.mu.Lock()
		defer j.mu.Unlock()
		switch {
		case err == nil:
			j.state.Status = "done"
		case errors.Is(context.Cause(ctx), errDownloadCanceled):
			j.state.Status = "cancelled"
		default:
			j.state.Status = "error"
			advice := "，请检查存放位置后重试"
			if j.state.Stage != "config" {
				advice = "，请检查网络和可用磁盘空间后重试"
			}
			var input inputError
			if errors.As(err, &input) {
				advice = ""
			}
			j.state.Error = provisionSteps[j.state.Stage] + "失败：" + err.Error() + advice
		}
	}()
	return j, nil
}

func (m *instanceManager) jobRead(w http.ResponseWriter, r *http.Request, events bool) {
	m.mu.RLock()
	j := m.provision
	m.mu.RUnlock()
	if j == nil || j.snapshot().ID != r.URL.Query().Get("id") {
		panelError(w, 404, "任务不存在")
		return
	}
	if !events {
		panelJSON(w, 200, j.snapshot())
		return
	}
	flush, ok := w.(http.Flusher)
	if !ok {
		panelError(w, 503, "无法读取任务进度")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		s := j.snapshot()
		b, _ := json.Marshal(s)
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return
		}
		flush.Flush()
		if s.Status != "running" {
			return
		}
		select {
		case <-tick.C:
		case <-j.done:
		case <-m.ctx.Done():
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (m *instanceManager) provisionRequest(w http.ResponseWriter, r *http.Request) {
	endpoint := strings.TrimPrefix(r.URL.Path, "/api/provision/")
	switch endpoint {
	case "defaults", "versions", "loaders", "validate", "create":
		if !canProvision {
			panelError(w, 400, "新建服务端目前支持 Apple Silicon Mac")
			return
		}
	case "java", "java/select", "java/download", "events", "job", "cancel":
		if !canManageJava {
			panelError(w, 400, "Java 管理目前支持 "+javaPlatforms)
			return
		}
	}
	q := r.URL.Query()
	if r.Method == http.MethodGet {
		switch endpoint {
		case "events", "job":
			m.jobRead(w, r, endpoint == "events")
			return
		case "defaults":
			parent, err := defaultCreateParent()
			if err != nil {
				panelError(w, 500, "无法取得主目录："+err.Error())
				return
			}
			memory, limit := provisionMemory()
			port := suggestGamePort(m.usedGamePorts(), 25565)
			panelJSON(w, 200, object{"parent": parent, "port": port, "memoryGiB": memory, "maxMemoryGiB": limit})
			return
		case "versions", "loaders":
			v, err := m.cachedCatalog(r.Context(), q.Get("type"), q.Get("version"))
			if err != nil {
				panelError(w, checkInput(err), "读取官方版本列表失败，请检查网络后重试："+err.Error())
				return
			}
			disabled := []string{}
			if endpoint == "versions" {
				for _, version := range v.Versions {
					if requiredJava(version) == 8 {
						disabled = append(disabled, version)
					}
				}
				if len(disabled) > 0 {
					has, err := m.hasJava8(r.Context())
					if err != nil {
						panelError(w, 500, "无法识别本机 Java："+err.Error())
						return
					}
					if has {
						disabled = disabled[:0]
					}
				}
			}
			panelJSON(w, 200, object{"versions": v.Versions, "loaders": v.Loaders, "disabledVersions": disabled})
			return
		case "java":
			m.mu.RLock()
			defer m.mu.RUnlock()
			if !m.matches(w, r, false) {
				return
			}
			s := m.sessions[m.active]
			if s == nil {
				panelError(w, 409, "请先选择服务端")
				return
			}
			g, ok := s.control.(*localGame)
			if !ok {
				panelError(w, 400, "启动入口无效")
				return
			}
			v, err := javaStatus(r.Context(), m.store.home, g)
			if err != nil {
				panelError(w, checkInput(err), err.Error())
				return
			}
			panelJSON(w, 200, v)
			return
		}
	}
	if r.Method != http.MethodPost || r.URL.RawQuery != "" {
		panelError(w, 405, "请求方式无效")
		return
	}
	b, ok := panelBody(w, r)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.matches(w, r, true) {
		return
	}
	var err error
	var job *provisionJob
	switch endpoint {
	case "create", "validate":
		var c createServer
		c, err = m.checkCreate(r.Context(), b, endpoint == "create")
		if err == nil && endpoint == "create" {
			job, err = m.beginJob("server", func(ctx context.Context, j *provisionJob) error { return m.create(ctx, c, j) })
		}
	case "cancel":
		j := m.provision
		if j == nil || j.snapshot().ID != str(b["id"]) {
			err = invalid("任务已变化，请刷新后重试")
		} else {
			j.cancel(errDownloadCanceled)
		}
	case "java/select":
		path, ok := b["path"].(string)
		if !ok || m.active == "" {
			err = invalid("请选择服务端和 Java")
		} else {
			err = saveJavaSelection(r.Context(), m.store.home, m.active, path)
		}
	case "java/download":
		major, _ := integer(b["major"])
		switch major {
		case 8, 17, 21, 25:
			job, err = m.beginJob("java", func(ctx context.Context, j *provisionJob) error {
				_, e := installJava(ctx, m.store.home, major, j.progress)
				return e
			})
		default:
			err = invalid("请选择受支持的 Java 主版本")
		}
	default:
		panelError(w, 404, "接口不存在")
		return
	}
	if err != nil {
		panelError(w, checkInput(err), err.Error())
		return
	}
	if job != nil {
		panelJSON(w, 202, object{"id": job.snapshot().ID})
		return
	}
	panelJSON(w, 200, object{"ok": true})
}
