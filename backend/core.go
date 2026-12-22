package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type object = map[string]any

type panel struct {
	addons          addonCache
	game            string
	instanceProfile *instanceProfile
	database        string
	backupDir       string
	gamePort        string
	db              *sql.DB
	control         gameControl
	port            int
	hostMiB         int
	operation       chan struct{}
	closing         atomic.Bool
	stopStalled     atomic.Bool
	progressMu      sync.RWMutex
	progress        string
	startFailure    atomic.Pointer[string]
	plan            maintenancePlan
	backupPlan      maintenancePlan
	schedules       scheduleBook
	restarts        crashRestart
	observed        observedGame
	buildLog        cachedBuild
	buildJar        cachedBuild
	commandMetrics  cachedCommandMetrics
	collection      collectionLog
	idleSampleAt    atomic.Int64
	networkMu       sync.Mutex
	networkStamp    int64
	networkRevision int64
	networkNames    []string
	network         map[string]linkSample
	rssMu           sync.Mutex
	rssFolder       string
	rssAt           time.Time
	rss             *float64
	routesMu        sync.Mutex
	routes          map[string]*routeProbe
	relayMu         sync.Mutex
	relays          relaySnapshot
	pointsMu        sync.Mutex
	points          map[string]cachedPoint
}

type inputError struct{ message string }

func (e inputError) Error() string { return e.message }
func invalid(message string) error { return inputError{message} }
func checkInput(err error) int {
	var e inputError
	if errors.As(err, &e) {
		return 400
	}
	return 503
}

var playerName = regexp.MustCompile(`^[\pL\pN_.-]{1,16}$`)

func str(v any) string { s, _ := v.(string); return s }
func integer(v any) (int, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, e := strconv.Atoi(string(n))
	return i, e == nil
}
func decimal(v any) *float64 {
	n, ok := v.(json.Number)
	if !ok {
		return nil
	}
	f, e := n.Float64()
	if e != nil || f < 0 {
		return nil
	}
	return &f
}
func decode(data []byte, into any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(into); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return errors.New("需要单个 JSON 值")
	}
	return nil
}
func readJSON(path string, into any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return decode(data, into)
}
func stableJSON(path string, notBefore int64, into any) (time.Time, error) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, err
	}
	defer f.Close()
	return stableJSONFile(f, notBefore, into)
}
func stableJSONFile(f *os.File, notBefore int64, into any) (time.Time, error) {
	st, err := f.Stat()
	if err != nil {
		return time.Time{}, err
	}
	stamp := st.ModTime()
	age := time.Since(stamp)
	if age < 0 || age >= 15*time.Second || stamp.UnixNano() < notBefore {
		return time.Time{}, errors.New("采样已过期")
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return time.Time{}, err
	}
	if err = decode(b, into); err != nil {
		return time.Time{}, err
	}
	last, err := f.Stat()
	if err != nil || !last.ModTime().Equal(stamp) {
		return time.Time{}, errors.New("采样已更新")
	}
	return stamp, nil
}
func atomicWrite(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".panel-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if st, e := os.Stat(path); e == nil {
		err = f.Chmod(st.Mode().Perm())
	} else if !os.IsNotExist(e) {
		err = e
	}
	if err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), path)
}
func uniqueID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return hex.EncodeToString(b[:]), nil
}
func run(dir string, timeout time.Duration, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return string(out), err
}
func waitFor(limit time.Duration, message string, check func() (bool, error)) error {
	end := time.Now().Add(limit)
	for {
		done, err := check()
		if err != nil || done {
			return err
		}
		if !time.Now().Before(end) {
			return errors.New(message)
		}
		time.Sleep(time.Second)
	}
}
func (p *panel) logPath() string {
	path := filepath.Join(p.game, "logs", "latest.log")
	console := filepath.Join(p.game, ".mc-panel", "console.log")
	if p.serverEdition() != "java" || !exists(path) && exists(console) {
		return console
	}
	return path
}
func (p *panel) setProgress(s string) { p.progressMu.Lock(); p.progress = s; p.progressMu.Unlock() }
func (p *panel) getProgress() string {
	p.progressMu.RLock()
	defer p.progressMu.RUnlock()
	return p.progress
}
func (p *panel) claim() bool {
	select {
	case p.operation <- struct{}{}:
		return true
	default:
		return false
	}
}
func (p *panel) release() {
	p.forgetObserved()
	<-p.operation
}

// 下一次页面刷新立刻看到刚结束的开停服或存档操作。
func (p *panel) forgetObserved() {
	p.observed.mu.Lock()
	p.observed.at = time.Time{}
	p.observed.mu.Unlock()
	p.rssMu.Lock()
	p.rssAt = time.Time{}
	p.rssMu.Unlock()
}
func (p *panel) busy() bool { return len(p.operation) > 0 }
func (p *panel) background(world string, work func() error) error {
	if !p.claim() {
		return invalid("已有服务端操作正在执行")
	}
	if err := p.currentWorld(world); err != nil {
		p.release()
		return err
	}
	p.setProgress("正在准备操作")
	go func() {
		defer p.release()
		if err := work(); err != nil {
			p.setProgress("操作未完成：" + err.Error())
		}
	}()
	return nil
}

// 从末尾开始跟读一份日志，等游戏的回执。
type logFollower struct {
	path  string
	file  *os.File
	inode uint64
}

func followLog(path string) (*logFollower, error) {
	l := &logFollower{path: path}
	if err := l.open(); err != nil {
		return nil, err
	}
	if _, err := l.file.Seek(0, io.SeekEnd); err != nil {
		l.file.Close()
		return nil, err
	}
	return l, nil
}

func (l *logFollower) open() error {
	f, err := openInstanceLog(l.path)
	if err != nil {
		return err
	}
	pos, _, err := statLogFile(f)
	if err != nil {
		f.Close()
		return err
	}
	l.file, l.inode = f, pos.inode
	return nil
}

func (l *logFollower) Close() error { return l.file.Close() }

// 游戏在零点后的第一条日志会换新文件，定在零点的备份正好等在这里。旧文件读完再接着读新文件。
func (l *logFollower) lines(visit func(string)) error {
	if err := completeLines(l.file, visit); err != nil {
		return err
	}
	old := *l
	if err := l.open(); err != nil {
		*l = old
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if l.inode == old.inode {
		l.file.Close()
		*l = old
		return nil
	}
	err := completeLines(old.file, visit)
	old.file.Close()
	if err != nil {
		return err
	}
	return completeLines(l.file, visit)
}

// 未完成的行留到下一轮读取，避免分次写入导致丢失保存确认。
func completeLines(f *os.File, visit func(string)) error {
	pos, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	r := bufio.NewReader(f)
	cp := logFileCodePage(f.Name())
	for {
		line, e := r.ReadBytes('\n')
		if e == io.EOF {
			_, err = f.Seek(pos, io.SeekStart)
			return err
		}
		if e != nil {
			return e
		}
		pos += int64(len(line))
		visit(cp.decode(bytes.TrimRight(line, "\r\n")))
	}
}
func serverMessage(line string) (string, bool) {
	entry, ok := splitConsoleLine(stripGameFormatting(line))
	return entry.message, ok && entry.level == "INFO" && (entry.thread == "" || entry.thread == "Server thread") &&
		(entry.from("MinecraftServer") || entry.from("dedicated.DedicatedServer"))
}
func serverSaid(line, message string) bool {
	said, ok := serverMessage(line)
	return ok && said == message
}
func serverSaidMatch(line string, pattern *regexp.Regexp) bool {
	said, ok := serverMessage(line)
	return ok && pattern.MatchString(said)
}
func exists(path string) bool { _, err := os.Stat(path); return err == nil }
func sameDir(path string, was os.FileInfo) bool {
	st, e := os.Lstat(path)
	return e == nil && st.IsDir() && os.SameFile(st, was)
}
func requireFolder(path string) (os.FileInfo, error) {
	st, e := os.Lstat(path)
	if e != nil || !st.IsDir() {
		return nil, invalid("无法确认当前存档目录")
	}
	info, e := os.Lstat(filepath.Join(path, "level.dat"))
	if e != nil || !info.Mode().IsRegular() {
		return nil, invalid("无法确认当前存档目录")
	}
	return st, nil
}
func jsonEqual(a, b any) bool {
	x, ea := json.Marshal(a)
	y, eb := json.Marshal(b)
	return ea == nil && eb == nil && bytes.Equal(x, y)
}
func wrap(message string, err error) error { return fmt.Errorf("%s：%w", message, err) }
