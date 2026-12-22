// 给存档做一份前后一致的副本：检查空间、暂停自动存盘、复制、清理中断后的残留。
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	captureStarts  = 3
	captureCatchUp = 10
	capturePause   = 300 * time.Millisecond

	backupStagePrefix  = ".制作中-"
	restoreStagePrefix = ".面板恢复-"
	stageMarker        = ".面板暂存"
	autosavePauseFile  = "autosave-paused.json"
)

// 旧版面板的暂存目录没有占用标记，放过一天才认定是断电留下的。
const unmarkedStageAge = 24 * time.Hour

type worldSnapshot map[string]map[string]fileMark

func (s worldSnapshot) equal(other worldSnapshot) bool {
	return maps.EqualFunc(s, other, maps.Equal[map[string]fileMark, map[string]fileMark])
}

func (s worldSnapshot) names() []string {
	var names []string
	for dir, files := range s {
		names = append(names, dir)
		for file := range files {
			names = append(names, filepath.Join(dir, file))
		}
	}
	slices.Sort(names)
	return names
}

func isDiskFull(err error) bool {
	const windowsDiskFull = syscall.Errno(112)
	return errors.Is(err, syscall.ENOSPC) || runtime.GOOS == "windows" && errors.Is(err, windowsDiskFull)
}

func diskError(err error) error {
	if isDiskFull(err) {
		return errors.New("备份目录所在的磁盘已满，请先腾出空间或删除旧备份")
	}
	return err
}

func readableSize(bytes uint64) string {
	if gib := float64(bytes) / (1 << 30); gib >= 1 {
		return fmt.Sprintf("%.1f GB", gib)
	}
	return fmt.Sprintf("%d MB", bytes>>20)
}

// 只拦下肯定放不下的情况。压缩率事先不知道，按一半估；macOS 的克隆副本不占空间。
func (p *panel) checkBackupSpace(folders worldFolders) error {
	if err := os.MkdirAll(p.pointDir(), 0700); err != nil {
		return err
	}
	var size uint64
	for dir := range folders {
		files, err := worldFiles(filepath.Join(p.game, dir))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, file := range files {
			size += uint64(file.size)
		}
	}
	need := size / 2
	if runtime.GOOS != "darwin" {
		need += size
	}
	free, err := availableBytes(p.pointDir())
	if err != nil {
		return err
	}
	if free < need {
		return invalid(fmt.Sprintf("备份目录所在的磁盘只剩 %s，当前存档有 %s，请先腾出空间或删除旧备份", readableSize(free), readableSize(size)))
	}
	return nil
}

func (p *panel) worldSnapshot(name string, folders worldFolders) (worldSnapshot, error) {
	if err := p.confirmFolders(name, folders); err != nil {
		return nil, err
	}
	files := make(worldSnapshot, len(folders))
	for dir := range folders {
		found, err := worldFiles(filepath.Join(p.game, dir))
		if err != nil {
			return nil, err
		}
		files[dir] = found
	}
	return files, nil
}

// 先整份复制，再只补复制期间变过的文件，直到前后两次清点一致。
// 玩家进出总会改几个小文件，每次都整份重来的话，大存档永远备份不完。
func (p *panel) captureFiles(name, temp string, folders worldFolders, clone func(string, string, map[string]fileMark) error) (string, []string, error) {
	var target string
	var copied worldSnapshot
	for attempt := range captureStarts {
		if attempt > 0 {
			time.Sleep(capturePause)
		}
		before, err := p.worldSnapshot(name, folders)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		target = filepath.Join(temp, fmt.Sprintf("world-%d", attempt))
		if err = os.Mkdir(target, 0700); err != nil {
			return "", nil, diskError(err)
		}
		for _, dir := range slices.Sorted(maps.Keys(folders)) {
			if err = clone(filepath.Join(p.game, dir), filepath.Join(target, dir), before[dir]); err != nil {
				break
			}
		}
		if err == nil {
			copied = before
			break
		}
		if isDiskFull(err) {
			return "", nil, diskError(err)
		}
		if attempt == captureStarts-1 {
			return "", nil, wrap("复制存档失败，请检查磁盘空间", err)
		}
		if err = os.RemoveAll(target); err != nil {
			return "", nil, err
		}
	}
	if copied == nil {
		return "", nil, errors.New("存档文件在清点期间持续变化，请稍后再备份")
	}
	moving := ""
	for attempt := range captureCatchUp {
		if attempt > 0 {
			time.Sleep(capturePause)
		}
		now, err := p.worldSnapshot(name, folders)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		if now.equal(copied) {
			return target, now.names(), nil
		}
		for dir := range folders {
			changed, err := recopyChanged(filepath.Join(p.game, dir), filepath.Join(target, dir), copied[dir], now[dir])
			if err != nil {
				return "", nil, diskError(err)
			}
			if changed != "" {
				moving = filepath.ToSlash(filepath.Join(dir, changed))
			}
		}
		copied = now
	}
	if moving == "" {
		return "", nil, errors.New("存档文件在复制期间持续变化，请稍后再备份")
	}
	return "", nil, fmt.Errorf("存档文件一直在变化（最近是 %s），请稍后再备份", moving)
}

func recopyChanged(source, target string, before, now map[string]fileMark) (string, error) {
	root, err := os.OpenRoot(source)
	if err != nil {
		return "", err
	}
	defer root.Close()
	for name := range before {
		if _, kept := now[name]; !kept {
			if err := os.RemoveAll(filepath.Join(target, name)); err != nil {
				return "", err
			}
		}
	}
	changed := ""
	for _, name := range slices.Sorted(maps.Keys(now)) {
		if was, ok := before[name]; ok && was == now[name] {
			continue
		}
		dest := filepath.Join(target, name)
		st, err := root.Lstat(name)
		switch {
		case os.IsNotExist(err):
			// 刚清点完就被删掉，下一轮会再核对。
			continue
		case err != nil:
			return "", err
		case st.IsDir():
			if err = os.MkdirAll(dest, 0700); err != nil {
				return "", err
			}
			continue
		case !st.Mode().IsRegular():
			return "", invalid("存档含有链接或特殊文件：" + name)
		}
		changed = name
		if err = os.RemoveAll(dest); err == nil {
			err = copyWorldFile(root, name, dest)
		}
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	return changed, nil
}

func copyWorldFile(root *os.Root, name, target string) error {
	src, err := root.Open(name)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	return errors.Join(err, dst.Close())
}

func worldFiles(folder string) (map[string]fileMark, error) {
	files := map[string]fileMark{}
	e := filepath.WalkDir(folder, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if path == folder {
			return nil
		}
		name, e := filepath.Rel(folder, path)
		if e != nil {
			return e
		}
		if name == "session.lock" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if strings.Contains(filepath.ToSlash(name), `\`) {
			return errors.New("存档文件名中含有不支持的反斜杠")
		}
		st, e := d.Info()
		if e != nil {
			return e
		}
		if !st.IsDir() && !st.Mode().IsRegular() {
			return fmt.Errorf("存档含有链接或特殊文件：%s", name)
		}
		files[name] = mark(st)
		return nil
	})
	return files, e
}

// 1.12 及更早的版本说「Saved the world」。
func worldSaved(line string) bool {
	return serverSaid(line, "Saved the game") || serverSaid(line, "Saved the world")
}

type autosavePause struct {
	StartedAt int64
}

// 复制期间区块文件必须不动。服主自己关掉的自动存盘不去打开。
type autosaveHold struct {
	p          *panel
	leftover   bool
	alreadyOff bool
	once       sync.Once
}

func (p *panel) autosavePath() string { return filepath.Join(p.game, ".mc-panel", autosavePauseFile) }

func (p *panel) pausedAutosave() (autosavePause, error) {
	var paused autosavePause
	raw, err := regularData(p.autosavePath(), 4096)
	if err == nil {
		err = json.Unmarshal(raw, &paused)
	}
	return paused, err
}

// 先留下记录再关闭自动存盘，面板中途退出后还能补开。
func (p *panel) pauseAutosave() (*autosaveHold, error) {
	current := autosavePause{p.control.Status().StartedAt}
	previous, err := p.pausedAutosave()
	// 上次备份还没来得及补开，这时的「已关闭」是面板造成的，不是服主的选择。
	leftover := err == nil && previous == current
	raw, err := json.Marshal(current)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(p.autosavePath()), 0700); err != nil {
		return nil, err
	}
	if err = atomicWrite(p.autosavePath(), raw); err != nil {
		return nil, err
	}
	hold := &autosaveHold{p: p, leftover: leftover}
	if err = p.control.Send("save-off"); err != nil {
		hold.release()
		return nil, err
	}
	return hold, nil
}

func (h *autosaveHold) observe(line string) {
	h.alreadyOff = h.alreadyOff || !h.leftover && serverSaid(strings.TrimSuffix(line, "."), "Saving is already turned off")
}

func (h *autosaveHold) release() {
	h.once.Do(func() {
		if !h.alreadyOff {
			if err := h.p.control.Send("save-on"); err != nil {
				log.Printf("备份后恢复自动存盘，稍后重试：%v", err)
				return
			}
		}
		if err := os.Remove(h.p.autosavePath()); err != nil && !os.IsNotExist(err) {
			log.Printf("清除自动存盘记录：%v", err)
		}
	})
}

// 面板在备份途中退出或当时发不出指令时，由后台采样补上「save-on」。游戏重开后自动存盘本来就是开的。
func (p *panel) recoverAutosave() error {
	paused, err := p.pausedAutosave()
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !p.claim() {
		return nil
	}
	defer p.release()
	live, err := p.control.Session()
	if err != nil {
		return err
	}
	if live && p.control.Status().StartedAt == paused.StartedAt {
		if err = p.control.Send("save-on"); err != nil {
			return err
		}
	}
	return os.Remove(p.autosavePath())
}

// 占用标记被锁住表示正在使用；标记还在但没锁，说明面板中途退出，里面都是可以重做的副本。
type stage struct {
	dir  string
	lock *os.File
}

func newStage(base, prefix string) (*stage, error) {
	dir, err := os.MkdirTemp(base, prefix)
	if err != nil {
		return nil, diskError(err)
	}
	s := &stage{dir: dir}
	s.lock, err = os.OpenFile(filepath.Join(dir, stageMarker), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err == nil {
		var ok bool
		if ok, err = tryFileLock(s.lock); err == nil && !ok {
			err = errors.New("暂存目录被占用，请重试")
		}
	}
	if err != nil {
		s.remove()
		return nil, err
	}
	return s, nil
}

// 从这里起目录里会有原存档，断电后只能由人核对，不能自动清理。
func (s *stage) precious() error {
	if s.lock == nil {
		return nil
	}
	err := errors.Join(s.lock.Close(), os.Remove(s.lock.Name()))
	s.lock = nil
	return err
}

func (s *stage) remove() {
	if s.lock != nil {
		s.lock.Close()
		s.lock = nil
	}
	if err := os.RemoveAll(s.dir); err != nil {
		log.Printf("清理暂存目录：%v", err)
	}
}

// 断电或强退会留下和存档一样大的半成品，积几次就能占满磁盘。
func (p *panel) cleanStages(now time.Time) {
	for base, prefix := range map[string]string{p.pointDir(): backupStagePrefix, p.game: restoreStagePrefix} {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
				continue
			}
			s := &stage{dir: filepath.Join(base, entry.Name())}
			s.lock, err = os.OpenFile(filepath.Join(s.dir, stageMarker), os.O_RDWR, 0)
			if err != nil {
				st, e := entry.Info()
				if os.IsNotExist(err) && prefix == backupStagePrefix && e == nil && now.Sub(st.ModTime()) > unmarkedStageAge {
					s.lock = nil
					s.remove()
				}
				continue
			}
			if free, err := tryFileLock(s.lock); err != nil || !free {
				s.lock.Close()
				continue
			}
			s.remove()
		}
	}
}
