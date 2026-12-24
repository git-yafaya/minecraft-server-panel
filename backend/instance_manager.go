package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type managedPanel struct {
	*panel
	lock    *os.File
	handler http.Handler
	stop    context.CancelFunc
	workers sync.WaitGroup
	// 正在处理的网页请求。只在持有管理锁时增加，关闭或更换入口前须归零。
	requests atomic.Int32
}

const requestDrainLimit = 5 * time.Second

// 调用方持有管理写锁，此时不会再有新请求进来。
func (s *managedPanel) drainRequests() error {
	for end := time.Now().Add(requestDrainLimit); s.requests.Load() > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			return invalid("还有操作没有处理完，请稍后再试")
		}
	}
	return nil
}

func (s *managedPanel) start(ctx context.Context) {
	ctx, s.stop = context.WithCancel(ctx)
	s.handler = s.instanceHandler(ctx)
	s.schedules.workers.Go(func() { s.scheduleLoop(ctx) })
	s.workers.Go(func() { s.cleanStages(time.Now()) })
	s.workers.Go(func() { s.collect(ctx) })
	s.workers.Go(func() { s.watchCrashRestarts(ctx) })
}

func (s *managedPanel) stopCollection() {
	s.stop()
	s.workers.Wait()
	s.plan.workers.Wait()
	s.backupPlan.workers.Wait()
	s.schedules.workers.Wait()
	s.operation <- struct{}{}
	<-s.operation
}

func (s *managedPanel) close() {
	// 等停服最长 10 分钟，退出面板不必陪着等完。
	s.closing.Store(true)
	if s.stop != nil {
		s.stopCollection()
	}
	s.db.Close()
	s.lock.Close()
}

func (s *managedPanel) hasWork() bool {
	running, _ := s.schedules.active()
	return running || s.plan.pending() || s.backupPlan.pending() || s.crashRestartPending() || s.busy()
}

type instanceManager struct {
	catalog                                           catalogCache
	provision                                         *provisionJob
	mu                                                sync.RWMutex
	ctx                                               context.Context
	port                                              int
	initial, initialDB, initialBackups, initialConfig string
	store                                             *instanceStore
	active                                            string
	sessions                                          map[string]*managedPanel
	picker                                            []string
	picking                                           chan struct{}
}

func (m *instanceManager) panelPaths(dir string) (dbPath, backups string) {
	dbPath, backups = m.store.paths(dir)
	if dir == m.initial {
		if m.initialDB != "" {
			dbPath = m.initialDB
		}
		if m.initialBackups != "" {
			backups = m.initialBackups
		}
	}
	return dbPath, backups
}

func (m *instanceManager) open(profile instanceProfile, g *localGame) (*managedPanel, error) {
	g.panelHome = m.store.home
	dbPath, backups := m.panelPaths(profile.Dir)
	lock, err := lockPanelDirectory(profile.Dir)
	if err != nil {
		return nil, err
	}
	if profile.portable && dbPath == m.store.historyPath(profile.Dir) {
		dbPath = filepath.Join(profile.Dir, ".mc-panel", "performance.sqlite3")
	}
	dbPath, err = m.store.separateHistory(profile.Dir, dbPath)
	if err != nil {
		lock.Close()
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(dbPath), 0700); err != nil {
		lock.Close()
		return nil, err
	}
	db, repaired, err := openRepaired(dbPath, historySettings, openHistory)
	if err != nil {
		lock.Close()
		return nil, err
	}
	p := newPanel(profile.Dir, db, m.port, g)
	p.setProgress(repaired)
	if err = p.loadCrashRestart(); err == nil {
		err = p.loadSchedules(time.Now())
	}
	if err != nil {
		db.Close()
		lock.Close()
		return nil, err
	}
	p.database, p.backupDir = dbPath, backups
	_, p.gamePort, _ = net.SplitHostPort(g.address)
	return &managedPanel{panel: p, lock: lock}, nil
}

// 有定时任务的离线实例也须继续计时，才能在切走后按期开服。
func (m *instanceManager) releaseIdle() {
	for dir, s := range m.sessions {
		_, upcoming := s.schedules.active()
		if dir == m.active || upcoming || s.requests.Load() > 0 {
			continue
		}
		running, err := s.control.Session()
		if err != nil || running || s.hasWork() {
			continue
		}
		s.close()
		delete(m.sessions, dir)
	}
}

func (m *instanceManager) activate(profile instanceProfile, edited bool) error {
	profile.Name = strings.TrimSpace(profile.Name)
	if profile.Name == "" {
		return invalid("请输入这份服务端的服名")
	}
	if entry, ok := relativeEntry(profile.Entry); ok {
		profile.Entry = entry
	}
	if profile.Entry != configuredLaunchEntry {
		profile.LaunchConfig = ""
	}
	g, err := prepareInstance(profile)
	if err != nil {
		return err
	}
	s := m.sessions[profile.Dir]
	fresh := s == nil
	changedEntry := !fresh && (s.instanceProfile.Entry != profile.Entry || s.instanceProfile.LaunchConfig != profile.LaunchConfig)
	if changedEntry {
		if s.hasWork() {
			return invalid("操作完成后可更换启动入口，期间仍可切换服务端")
		}
		running, err := s.control.Session()
		if err != nil {
			return err
		}
		if running {
			return invalid("停服后可更换启动入口，期间仍可切换服务端")
		}
		if err = s.drainRequests(); err != nil {
			return err
		}
	}
	if fresh {
		s, err = m.open(profile, g)
		if err != nil {
			return err
		}
	}
	committed := false
	defer func() {
		if fresh && !committed {
			s.close()
		}
	}()
	if err := m.persistSelection(profile, s, edited); err != nil {
		return err
	}
	if changedEntry {
		s.stopCollection()
		g.panelHome = m.store.home
		s.control = g
		s.observed = observedGame{}
		_, s.gamePort, _ = net.SplitHostPort(g.address)
	}
	profile.Confirmed = true
	s.instanceProfile = &profile
	if fresh || changedEntry {
		s.start(m.ctx)
	}
	m.sessions[profile.Dir] = s
	m.active = profile.Dir
	if instanceKey(profile.Dir) == instanceKey(m.initial) {
		m.initialConfig = ""
	}
	committed = true
	m.releaseIdle()
	return nil
}

// 当前实例和显示资料分开存储，记忆库写入失败时一起退回上一个选择。
func (m *instanceManager) persistSelection(profile instanceProfile, s *managedPanel, edited bool) error {
	remember := func() error { return m.store.remember(profile.Dir, profile.Name, s.database, s.backupDir) }
	if !edited && profile.registration == instanceDigest(profile.Dir) {
		return remember()
	}
	path := filepath.Join(profile.Dir, ".mc-panel", "profile.json")
	previous, err := regularData(path, 65536)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err = saveInstanceProfile(profile); err != nil {
		return err
	}
	if err = remember(); err == nil {
		return nil
	}
	var rollback error
	if previous == nil {
		rollback = os.Remove(path)
	} else {
		rollback = atomicWrite(path, previous)
	}
	return errors.Join(wrap("无法记住本次切换，请重试", err), rollback)
}

func (m *instanceManager) matches(w http.ResponseWriter, r *http.Request, required bool) bool {
	values := r.Header.Values("X-MC-Instance")
	if len(values) == 0 && !required {
		return true
	}
	if len(values) == 1 {
		dir, err := url.PathUnescape(values[0])
		if err == nil && dir == m.active {
			return true
		}
	}
	panelJSON(w, http.StatusPreconditionFailed, object{"code": "instance_changed", "error": "面板已切换服务端，请刷新页面后再操作"})
	return false
}

func (m *instanceManager) inspectDir(value string) (instanceProfile, error) {
	if !filepath.IsAbs(value) {
		return instanceProfile{}, invalid("请填写服务端在面板主机上的绝对路径")
	}
	dir, err := instanceDirectory(value)
	if err != nil {
		return instanceProfile{}, err
	}
	var registered bool
	if err := m.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM instances WHERE dirKey=?)", instanceKey(dir)).Scan(&registered); err != nil {
		return instanceProfile{}, err
	}
	override := ""
	if instanceKey(dir) == instanceKey(m.initial) {
		override = m.initialConfig
	}
	return inspectProfile(dir, override, registered)
}

// 切换器只读取已确认入口的版本，不打开实例历史库或探测其他游戏进程。
func (m *instanceManager) menuIdentity(record instanceRecord) *serverIdentity {
	dir := record.Dir
	var p *panel
	var status gameStatus
	if s := m.sessions[dir]; s != nil {
		p = s.panel
		s.observed.mu.Lock()
		status = s.observed.status
		s.observed.mu.Unlock()
	} else {
		root, err := instanceDirectory(dir)
		if err != nil || root != dir {
			return nil
		}
		saved, err := savedInstance(dir)
		if err != nil || saved == nil {
			return nil
		}
		game, err := bindSelected(dir, saved.LaunchConfig, saved.Entry)
		if err != nil {
			return nil
		}
		p = &panel{game: dir, control: game}
	}
	identity := p.displayIdentity(p.detectedBuild(status), record.Name, status.Version)
	return &identity
}

func (m *instanceManager) instanceRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/api/instances/icon" {
		m.mu.RLock()
		defer m.mu.RUnlock()
		for _, record := range m.store.recent() {
			if !record.Icon || record.Dir != r.URL.Query().Get("dir") {
				continue
			}
			dir, err := filepath.EvalSymlinks(record.Dir)
			if err != nil || dir != record.Dir {
				break
			}
			icon, err := readServerIcon(dir)
			if err == nil && http.DetectContentType(icon) == "image/png" {
				sendPanelResponse(w, 200, "image/png", icon)
				return
			}
			break
		}
		panelError(w, 404, "服务端图标不可用")
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/instances" {
		m.mu.RLock()
		defer m.mu.RUnlock()
		// 列表只展示现有采样的运行状态。
		states := map[string]string{}
		for dir, session := range m.sessions {
			o := &session.observed
			o.mu.Lock()
			if !o.at.IsZero() && o.probed && o.err == nil {
				states[dir] = o.status.availability(o.active)
			}
			o.mu.Unlock()
			if session.crashRestartStatus(time.Now())["id"] != nil {
				states[dir] = "restart-pending"
			}
		}
		recent := m.store.recent()
		if r.URL.Query().Get("versions") == "1" {
			for i, record := range recent {
				recent[i].Identity = m.menuIdentity(record)
			}
		}
		data := object{"active": m.active, "dataDirectory": m.store.home, "initialDir": m.initial, "recent": recent, "canBrowse": len(m.picker) > 0, "canProvision": canProvision, "canManageJava": canManageJava, "canReveal": runtime.GOOS == "darwin", "states": states, "version": panelVersion}
		if session := m.sessions[m.active]; session != nil {
			data["database"] = session.database
		}
		panelJSON(w, 200, data)
		return
	}
	if r.Method != http.MethodPost || r.URL.RawQuery != "" {
		panelError(w, 405, "不支持的接入请求")
		return
	}
	b, ok := panelBody(w, r)
	if !ok {
		return
	}
	if r.URL.Path == "/api/instances/remove" {
		m.mu.Lock()
		defer m.mu.Unlock()
		if !m.matches(w, r, true) {
			return
		}
		if err := m.remove(str(b["name"])); err != nil {
			panelError(w, checkInput(err), err.Error())
			return
		}
		panelJSON(w, 200, object{"active": m.active})
		return
	}
	if r.URL.Path == "/api/instances/select" {
		m.mu.Lock()
		defer m.mu.Unlock()
		if !m.matches(w, r, true) {
			return
		}
		profile, err := m.inspectDir(str(b["dir"]))
		if err != nil {
			panelError(w, 400, err.Error())
			return
		}
		edited := len(b) != 1
		if edited {
			for _, k := range []string{"entry", "name", "packName", "packVersion"} {
				if _, ok := b[k].(string); !ok {
					panelError(w, 400, "服务端资料不完整，请重新确认启动入口、服名和整合包资料")
					return
				}
			}
			profile.Entry = str(b["entry"])
			profile.Name = strings.TrimSpace(str(b["name"]))
			profile.PackName = strings.TrimSpace(str(b["packName"]))
			profile.PackVersion = strings.TrimSpace(str(b["packVersion"]))
		} else if !profile.Confirmed {
			panelError(w, 400, "请先确认启动入口和服名")
			return
		}
		if err = m.activate(profile, edited); err != nil {
			panelError(w, checkInput(err), err.Error())
			return
		}
		panelJSON(w, 200, object{"active": m.active})
		return
	}
	m.mu.RLock()
	if !m.matches(w, r, false) {
		m.mu.RUnlock()
		return
	}
	if r.URL.Path == "/api/instances/inspect" {
		defer m.mu.RUnlock()
		profile, err := m.inspectDir(str(b["dir"]))
		if err != nil {
			panelError(w, 400, err.Error())
			return
		}
		panelJSON(w, 200, struct {
			instanceProfile
			ConfigPath string `json:"configPath,omitempty"`
		}{profile, profile.LaunchConfig})
		return
	}
	m.mu.RUnlock()
	switch r.URL.Path {
	case "/api/instances/browse":
		select {
		case m.picking <- struct{}{}:
			defer func() { <-m.picking }()
		default:
			panelError(w, 409, "已有目录选择窗口打开")
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		end := context.AfterFunc(m.ctx, cancel)
		defer end()
		dir, err := pickGameDirectory(ctx, m.picker)
		if err != nil {
			panelError(w, 400, err.Error())
			return
		}
		panelJSON(w, 200, object{"dir": dir})
	default:
		panelError(w, 404, "接入接口不存在")
	}
}

func (m *instanceManager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !panelRequest(w, r, m.port) {
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/provision/") {
		m.provisionRequest(w, r)
		return
	}
	if r.URL.Path == "/api/instances" || strings.HasPrefix(r.URL.Path, "/api/instances/") {
		m.instanceRequest(w, r)
		return
	}
	if serveAsset(w, r) {
		return
	}
	if s := m.requestTarget(w, r); s != nil {
		defer s.requests.Add(-1)
		s.handler.ServeHTTP(w, r)
	}
}

// 只在选定实例时持锁。保存规则、上传模组可能要几十秒，一直占着锁会让切换和后台清理排队，连带所有页面都卡住。
func (m *instanceManager) requestTarget(w http.ResponseWriter, r *http.Request) *managedPanel {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := m.sessions[m.active]
	if r.Method == http.MethodGet && r.URL.Path == "/api/binding" {
		m.binding(w, s)
		return nil
	}
	if !m.matches(w, r, r.Method == http.MethodPost) {
		return nil
	}
	if s == nil {
		panelError(w, 409, "请先选择并确认服务端")
		return nil
	}
	s.requests.Add(1)
	return s
}

func (m *instanceManager) binding(w http.ResponseWriter, s *managedPanel) {
	ok := m.provision == nil || m.provision.snapshot().Status != "running"
	for _, session := range m.sessions {
		if session.hasWork() {
			ok = false
			break
		}
	}
	b := object{"pid": os.Getpid(), "canQuit": ok, "game": m.active}
	if s != nil {
		b["database"], b["backups"], b["gamePort"] = s.database, s.backupDir, s.runtimeGamePort()
	}
	panelJSON(w, 200, b)
}

func serveInstances(port int, initial, db, backups, config string, openPage bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		if db == "" && backups == "" && config == "" && port != 0 && reuseManager(port, initial, openPage) {
			return nil
		}
		return err
	}
	defer listener.Close()
	port = listener.Addr().(*net.TCPAddr).Port
	store, err := openInstanceStore("", port)
	if err != nil {
		return err
	}
	defer store.close()
	for _, path := range []*string{&initial, &db, &backups, &config} {
		if *path != "" {
			*path, err = filepath.Abs(*path)
			if err != nil {
				return err
			}
		}
	}
	if initial == "" && (db != "" || backups != "" || config != "") {
		return errors.New("指定启动配置、数据库或恢复点时，请用 -game 给出对应的服务端目录")
	}
	remembered := store.current()
	suffix := setupQuery(initial)
	if initial == "" {
		initial = remembered
	}
	if real, err := filepath.EvalSymlinks(initial); initial != "" && err == nil {
		initial = real
	}
	m := &instanceManager{ctx: ctx, port: port, initial: initial, initialDB: db, initialBackups: backups, initialConfig: config, store: store, sessions: map[string]*managedPanel{}, picker: pickerCommand(), picking: make(chan struct{}, 1)}
	if err := m.recoverStage(); err != nil {
		log.Printf("上次创建的暂存目录未能清理：%v", err)
	}
	if remembered != "" {
		if profile, e := m.inspectDir(remembered); e == nil && profile.Confirmed {
			if e = m.activate(profile, false); e != nil {
				log.Printf("需要重新确认服务端：%v", e)
			}
		}
	}
	m.resumeScheduledInstances()
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.mu.Lock()
				m.releaseIdle()
				m.mu.Unlock()
			}
		}
	}()
	err = servePanelHTTP(ctx, stop, listener, m, openPage, suffix)
	stop()
	<-cleanupDone
	if j := m.provision; j != nil {
		<-j.done
	}
	for _, s := range m.sessions {
		s.close()
	}
	return err
}

func reuseManager(port int, dir string, openPage bool) bool {
	address := "http://127.0.0.1:" + strconv.Itoa(port)
	client := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(address + "/api/instances")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var info struct {
		Active *string `json:"active"`
	}
	if resp.StatusCode != 200 || resp.Header.Get("Server") != "mc-panel-go" || json.NewDecoder(resp.Body).Decode(&info) != nil || info.Active == nil {
		return false
	}
	if dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return false
		}
		address += setupQuery(abs)
	}
	fmt.Println(address)
	if openPage {
		openBrowser(address)
	}
	return true
}

func setupQuery(dir string) string {
	if dir == "" {
		return ""
	}
	return "/?" + url.Values{"setup": {"1"}, "dir": {dir}}.Encode()
}
