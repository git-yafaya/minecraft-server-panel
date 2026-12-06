package main

import (
	"archive/zip"
	"compress/flate"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

var pointID = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{8}$`)

type pointMeta struct {
	Format int    `json:"format"`
	World  string `json:"world"`
	At     *int64 `json:"at"`
	Reason string `json:"reason"`
}
type fileMark struct {
	inode                   uint64
	size, modified, changed int64
}

type cachedPoint struct {
	signature fileMark
	data      object
}

func (p *panel) pointDir() string { return p.backupDir }
func (p *panel) pointPath(id string) (string, error) {
	if !pointID.MatchString(id) {
		return "", invalid("请选择有效的恢复点")
	}
	path := filepath.Join(p.pointDir(), id+".zip")
	s, e := os.Lstat(path)
	if e != nil || !s.Mode().IsRegular() {
		return "", invalid("恢复点已移走或不存在，请重新选择")
	}
	return path, nil
}
func pointMetadata(z *zip.Reader) (pointMeta, error) {
	var m pointMeta
	e := json.Unmarshal([]byte(z.Comment), &m)
	if e != nil || m.Format != 1 || m.At == nil || !localWorldName(m.World) || (m.Reason != "manual" && m.Reason != "empty" && m.Reason != "before-restore") {
		return m, errors.New("恢复点信息不完整")
	}
	f, e := z.Open("level.dat")
	if e != nil {
		return m, errors.New("恢复点缺少 level.dat")
	}
	return m, f.Close()
}
func (p *panel) pointsList() (object, error) {
	p.pointsMu.Lock()
	defer p.pointsMu.Unlock()
	entries, e := os.ReadDir(p.pointDir())
	if e != nil && !os.IsNotExist(e) {
		return nil, e
	}
	points := []object{}
	damaged := 0
	cache := map[string]cachedPoint{}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".zip")
		if !ok || !pointID.MatchString(id) || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		st, e := entry.Info()
		if e != nil || !st.Mode().IsRegular() {
			damaged++
			continue
		}
		sig := mark(st)
		item, ok := p.points[id]
		if !ok || item.signature != sig {
			z, e := zip.OpenReader(filepath.Join(p.pointDir(), entry.Name()))
			if e != nil {
				damaged++
				continue
			}
			m, e := pointMetadata(&z.Reader)
			z.Close()
			if e != nil {
				damaged++
				continue
			}
			item = cachedPoint{sig, object{"id": id, "world": m.World, "reason": m.Reason, "at": *m.At, "bytes": st.Size()}}
		}
		cache[id] = item
		points = append(points, item.data)
	}
	p.points = cache
	slices.SortFunc(points, func(a, b object) int {
		if a["at"].(int64) > b["at"].(int64) {
			return -1
		}
		if a["at"] == b["at"] {
			return strings.Compare(str(b["id"]), str(a["id"]))
		}
		return 1
	})
	return object{"points": points, "damaged": damaged}, nil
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
func checkLevel(r io.Reader) error {
	g, e := gzip.NewReader(r)
	if e != nil {
		return e
	}
	defer g.Close()
	var tag [3]byte
	if _, e = io.ReadFull(g, tag[:]); e != nil {
		return e
	}
	if tag != [3]byte{10, 0, 0} {
		return errors.New("level.dat 不是有效的世界数据")
	}
	_, e = io.Copy(io.Discard, g)
	return e
}
func captureFiles(folder, temp string) (string, map[string]fileMark, error) {
	for attempt := range 3 {
		before, e := worldFiles(folder)
		if e != nil && !os.IsNotExist(e) {
			return "", nil, e
		}
		target := filepath.Join(temp, fmt.Sprintf("world-%d", attempt))
		if e == nil {
			e = cloneWorld(folder, target, before)
			if e == nil {
				after, e := worldFiles(folder)
				if e != nil && !os.IsNotExist(e) {
					return "", nil, e
				}
				if e == nil && maps.Equal(before, after) {
					return target, before, nil
				}
			} else if attempt == 2 {
				return "", nil, wrap("复制世界失败，请检查磁盘空间", e)
			}
		}
		if attempt < 2 {
			time.Sleep(300 * time.Millisecond)
		}
	}
	return "", nil, errors.New("世界文件在复制期间持续变化，请稍后再备份")
}
func packWorld(file, clone string, files map[string]fileMark, m pointMeta) error {
	out, e := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer out.Close()
	z := zip.NewWriter(out)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	meta, e := json.Marshal(m)
	if e != nil {
		return e
	}
	if e = z.SetComment(string(meta)); e != nil {
		return e
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		path := filepath.Join(clone, name)
		st, e := os.Lstat(path)
		if e != nil {
			return e
		}
		h, e := zip.FileInfoHeader(st)
		if e != nil {
			return e
		}
		h.Name = filepath.ToSlash(name)
		if st.IsDir() {
			h.Name += "/"
		} else {
			h.Method = zip.Deflate
		}
		w, e := z.CreateHeader(h)
		if e != nil {
			return e
		}
		if !st.IsDir() {
			f, e := os.Open(path)
			if e != nil {
				return e
			}
			_, e = io.Copy(w, f)
			f.Close()
			if e != nil {
				return e
			}
		}
	}
	if e = z.Close(); e != nil {
		return e
	}
	return out.Sync()
}
func checkPoint(path string) error {
	z, e := zip.OpenReader(path)
	if e != nil {
		return e
	}
	defer z.Close()
	if _, e = pointMetadata(&z.Reader); e != nil {
		return e
	}
	for _, f := range z.File {
		r, e := f.Open()
		if e != nil {
			return e
		}
		if f.Name == "level.dat" {
			e = checkLevel(r)
		}
		if e == nil {
			_, e = io.Copy(io.Discard, r)
		}
		ce := r.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
	}
	return nil
}
func (p *panel) originalWorld(folder string, st os.FileInfo) bool {
	path, e := p.folder(filepath.Base(folder))
	return e == nil && sameDir(path, st)
}
func (p *panel) writePoint(folder, reason string) (string, error) {
	base := p.pointDir()
	if e := os.MkdirAll(base, 0700); e != nil {
		return "", e
	}
	st, e := requireFolder(folder)
	if e != nil {
		return "", e
	}
	resolvedBase, e := filepath.EvalSymlinks(base)
	if e != nil {
		return "", e
	}
	rel, e := filepath.Rel(folder, resolvedBase)
	if e == nil && (rel == "." || filepath.IsLocal(rel)) {
		return "", invalid("恢复点目录请放在当前世界目录之外")
	}
	temp, e := os.MkdirTemp(base, ".制作中-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(temp)
	clone, files, e := captureFiles(folder, temp)
	if e != nil {
		return "", e
	}
	if !p.originalWorld(folder, st) {
		return "", errors.New("备份期间当前存档已变化")
	}
	now := time.Now()
	at := now.UnixMilli()
	suffix, e := uniqueID()
	if e != nil {
		return "", e
	}
	id := now.Format("20060102-150405") + "-" + suffix[:8]
	path := filepath.Join(temp, "world.zip")
	if e = packWorld(path, clone, files, pointMeta{1, filepath.Base(folder), &at, reason}); e != nil {
		return "", e
	}
	if e = checkPoint(path); e != nil {
		return "", wrap("备份文件校验失败", e)
	}
	if e = os.Link(path, filepath.Join(base, id+".zip")); e != nil {
		return "", e
	}
	return id, nil
}
func (p *panel) backup(name string) error {
	return p.backupWorld(name, "")
}

func (p *panel) backupWorld(name, emptyPID string) error {
	if reason := p.worldLayout(name); reason != "" {
		return invalid(reason)
	}
	folder, e := p.folder(name)
	if e != nil {
		return e
	}
	original, e := requireFolder(folder)
	if e != nil {
		return e
	}
	pid, e := p.runtimePID(folder)
	if e != nil {
		return e
	}
	if emptyPID != "" && pid != emptyPID {
		return errors.New("游戏进程已切换，空服备份已取消")
	}
	reason := "manual"
	if pid != "" {
		var joinCursor logCursor
		if emptyPID != "" {
			st, err := os.Stat(p.logPath())
			if err != nil {
				return err
			}
			joinCursor = cursorFor(st)
		}
		resume, e := p.holdChunky(name)
		if e != nil {
			return e
		}
		defer resume()
		if emptyPID != "" {
			holder, err := p.control.Holder(folder)
			if err != nil {
				return err
			}
			if holder != emptyPID || !p.originalWorld(folder, original) {
				return errors.New("游戏进程或存档已切换，空服备份已取消")
			}
			_, events, err := logEvents(p.logPath(), joinCursor)
			if err != nil {
				return err
			}
			for _, event := range events {
				if event.name != "" && event.reason == "" {
					return errPlayersJoined
				}
			}
		}
		p.setProgress("正在等待游戏保存玩家和区块")
		f, e := logTail(p.logPath())
		if e != nil {
			return e
		}
		defer f.Close()
		cmd, marker := "save-all flush", ""
		if emptyPID != "" {
			id, e := uniqueID()
			if e != nil {
				return e
			}
			reason, cmd, marker = "empty", "execute unless entity @a run save-all flush", "mc_panel:backup_"+id
		}
		if e = p.control.Send(cmd); e != nil {
			return e
		}
		// 游戏线程按序执行。若先读到查询回执，说明有玩家抢先加入，条件保存被跳过。
		if marker != "" {
			if e = p.control.Send("data get storage " + marker); e != nil {
				return e
			}
		}
		saved, checked := false, false
		e = waitFor(100*time.Second, "未确认世界已落盘，本次备份已取消", func() (bool, error) {
			err := completeLines(f, func(line string) {
				if !checked {
					saved = saved || serverSaid(line, "Saved the game")
					checked = marker != "" && serverSaid(line, "Storage "+marker+" has the following contents: {}")
				}
			})
			if err == nil && checked && !saved {
				return false, errPlayersJoined
			}
			return saved, err
		})
		if e != nil {
			return e
		}
	}
	p.setProgress("正在复制并校验世界恢复点")
	again, e := p.runtimePID(folder)
	if e != nil {
		return e
	}
	if again != pid || !p.originalWorld(folder, original) {
		return errors.New("游戏进程或存档已变化，请重新备份")
	}
	if _, e = p.writePoint(folder, reason); e != nil {
		return e
	}
	p.setProgress("当前存档已备份并通过校验")
	return nil
}
func unpackWorld(path, target string) error {
	z, e := zip.OpenReader(path)
	if e != nil {
		return e
	}
	defer z.Close()
	if _, e = pointMetadata(&z.Reader); e != nil {
		return e
	}
	left, e := availableBytes(target)
	if e != nil {
		return e
	}
	for _, f := range z.File {
		if f.UncompressedSize64 > left {
			return errors.New("磁盘剩余空间不足，无法展开所选恢复点")
		}
		left -= f.UncompressedSize64
	}
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		root, _, _ := strings.Cut(name, "/")
		mode := f.Mode()
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") || root == "session.lock" || (!mode.IsRegular() && !mode.IsDir()) {
			return errors.New("恢复点含有无效的存档路径")
		}
		local, err := filepath.Localize(name)
		if err != nil {
			return fmt.Errorf("无效的恢复点路径：%w", err)
		}
		dest := filepath.Join(target, local)
		if mode.IsDir() {
			if e = os.MkdirAll(dest, 0700); e != nil {
				return e
			}
			continue
		}
		if e = os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
			return e
		}
		src, e := f.Open()
		if e != nil {
			return e
		}
		out, e := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			src.Close()
			return e
		}
		_, e = io.Copy(out, src)
		ce := out.Close()
		src.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
	}
	f, e := os.Open(filepath.Join(target, "level.dat"))
	if e != nil {
		return e
	}
	defer f.Close()
	return checkLevel(f)
}
func (p *panel) restore(name, id string, wasOnline bool) error {
	if reason := p.worldLayout(name); reason != "" {
		return invalid(reason)
	}
	if runtime.GOOS == "windows" {
		return invalid("Windows 请停服后手动解压恢复点，保留原世界备份")
	}
	source, e := p.pointPath(id)
	if e != nil {
		return e
	}
	folder, e := p.folder(name)
	if e != nil {
		return e
	}
	original, e := requireFolder(folder)
	if e != nil {
		return e
	}
	pid, e := p.runtimePID(folder)
	if e != nil {
		return e
	}
	if (pid != "") != wasOnline {
		return errors.New("开服状态已变化，请核对后重新恢复")
	}
	temp, e := os.MkdirTemp(p.game, ".面板恢复-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(temp)
	staged := filepath.Join(temp, "world")
	if e = os.Mkdir(staged, 0700); e != nil {
		return e
	}
	p.setProgress("正在解包并校验所选恢复点")
	if e = unpackWorld(source, staged); e != nil {
		return e
	}
	again, e := p.runtimePID(folder)
	if e != nil {
		return e
	}
	if again != pid || !p.originalWorld(folder, original) {
		return errors.New("当前世界或进程已变化，恢复已取消")
	}
	if wasOnline {
		if e = p.stopWorld(folder, false); e != nil {
			return e
		}
	}
	swapped := false
	apply := func() error {
		p.setProgress("正在为恢复前的进度制作安全副本")
		if _, e := p.writePoint(folder, "before-restore"); e != nil {
			return e
		}
		again, e := p.runtimePID(folder)
		if e != nil {
			return e
		}
		if again != "" || !p.originalWorld(folder, original) {
			return errors.New("世界被其他进程使用或已变化，恢复已取消")
		}
		if e = swapWorlds(folder, staged); e != nil {
			return e
		}
		swapped = true
		if wasOnline {
			p.setProgress("正在载入恢复后的世界")
			return p.launchWorld(folder)
		}
		return nil
	}
	if cause := apply(); cause != nil {
		live, err := p.runtimePID(folder)
		if err != nil || live != "" {
			return wrap("请核对游戏进程和启动日志，已完成的恢复点仍可使用", cause)
		}
		if swapped {
			if e = swapWorlds(folder, staged); e != nil {
				return errors.Join(cause, e)
			}
		}
		if wasOnline {
			if e = p.launchWorld(folder); e != nil {
				return errors.Join(cause, e)
			}
		}
		return wrap("恢复未完成，原存档已保留", cause)
	}
	message := "恢复完成，已保留恢复前的进度。"
	if wasOnline {
		message += "游戏服已上线"
	} else {
		message += "游戏服已停服，可按需开启"
	}
	p.setProgress(message)
	return nil
}
