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

	roots      [len(worldDimensions)]bool
	dimensions []string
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
		return "", invalid("请选择有效的备份")
	}
	path := filepath.Join(p.pointDir(), id+".zip")
	s, e := os.Lstat(path)
	if e != nil || !s.Mode().IsRegular() {
		return "", invalid("备份已移走或不存在，请重新选择")
	}
	return path, nil
}

// 第一版平铺主世界；第二版每个顶层只允许是 level-name 及其两个标准维度。
func (m pointMeta) member(f *zip.File) (int, string, error) {
	name := strings.TrimSuffix(f.Name, "/")
	mode := f.Mode()
	_, err := filepath.Localize(name)
	if err != nil || name == "." || strings.ContainsAny(name, "\\\x00") || !mode.IsRegular() && mode.Type() != fs.ModeDir {
		return 0, "", errors.New("备份含有无效的存档路径")
	}
	dimension := 0
	if m.Format == 2 {
		top, rest, _ := strings.Cut(name, "/")
		dimension = -1
		for i, dim := range worldDimensions {
			if top == m.World+dim.suffix {
				dimension = i
				break
			}
		}
		if dimension < 0 || rest == "" && !mode.IsDir() {
			return 0, "", errors.New("备份含有未识别的顶层存档目录")
		}
		name = rest
	}
	first, _, _ := strings.Cut(name, "/")
	if strings.EqualFold(first, "session.lock") {
		return 0, "", errors.New("备份含有运行中的存档锁")
	}
	return dimension, name, nil
}

func pointMetadata(z *zip.Reader) (pointMeta, error) {
	var m pointMeta
	e := json.Unmarshal([]byte(z.Comment), &m)
	if e != nil || (m.Format != 1 && m.Format != 2) || m.At == nil || !localWorldName(m.World) || (m.Reason != "manual" && m.Reason != "empty" && m.Reason != "before-restore") {
		return m, errors.New("备份信息不完整")
	}
	var identified, included [len(worldDimensions)]bool
	for _, f := range z.File {
		i, name, err := m.member(f)
		if err != nil {
			return m, err
		}
		m.roots[i] = true
		if strings.HasPrefix(name, "level.dat/") {
			return m, errors.New("备份含有无效的 level.dat")
		}
		if name == "level.dat" {
			if !f.Mode().IsRegular() {
				return m, errors.New("备份含有无效的 level.dat")
			}
			identified[i] = true
		}
		for j, dim := range worldDimensions {
			if j == 0 || i != 0 && i != j {
				continue
			}
			if i == j && name == dim.marker && !f.Mode().IsDir() {
				return m, fmt.Errorf("备份含有无效的维度目录：%s", name)
			}
			if name == dim.marker && f.Mode().IsDir() || strings.HasPrefix(name, dim.marker+"/") {
				included[j] = true
				if i == j {
					identified[i] = true
				}
			}
		}
	}
	if !identified[0] {
		return m, errors.New("备份缺少 level.dat")
	}
	for i, dim := range worldDimensions {
		if m.roots[i] && !identified[i] {
			return m, fmt.Errorf("备份缺少%s的维度标记", dim.label)
		}
		if m.roots[i] || included[i] {
			m.dimensions = append(m.dimensions, dim.label)
		}
	}
	return m, nil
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
			item = cachedPoint{sig, object{"id": id, "world": m.World, "reason": m.Reason, "at": *m.At, "bytes": st.Size(), "dimensions": m.dimensions}}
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

// 删除单份备份。占用操作槽，避免和正在读取同一文件的恢复、正在写入的备份交错。
func (p *panel) deleteBackup(id string) error {
	path, e := p.pointPath(id)
	if e != nil {
		return e
	}
	if !p.claim() {
		return invalid("正在执行存档操作，请稍后再删除备份")
	}
	defer p.release()
	p.pointsMu.Lock()
	defer p.pointsMu.Unlock()
	if e = os.Remove(path); e != nil {
		if os.IsNotExist(e) {
			return invalid("备份已移走或不存在，请刷新")
		}
		return e
	}
	delete(p.points, id)
	return nil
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
		return errors.New("level.dat 不是有效的存档数据")
	}
	_, e = io.Copy(io.Discard, g)
	return e
}
func (p *panel) captureFiles(name, temp string, folders worldFolders, clone func(string, string, map[string]fileMark) error) (string, []string, error) {
	snapshot := func() (map[string]map[string]fileMark, error) {
		if err := p.confirmFolders(name, folders); err != nil {
			return nil, err
		}
		files := make(map[string]map[string]fileMark, len(folders))
		for dir := range folders {
			found, err := worldFiles(filepath.Join(p.game, dir))
			if err != nil {
				return nil, err
			}
			files[dir] = found
		}
		return files, nil
	}
	for attempt := range 3 {
		before, e := snapshot()
		if e != nil && !os.IsNotExist(e) {
			return "", nil, e
		}
		target := filepath.Join(temp, fmt.Sprintf("world-%d", attempt))
		if e == nil {
			if e = os.Mkdir(target, 0700); e != nil {
				return "", nil, e
			}
			for _, dir := range slices.Sorted(maps.Keys(folders)) {
				e = clone(filepath.Join(p.game, dir), filepath.Join(target, dir), before[dir])
				if e != nil {
					break
				}
			}
			if e == nil {
				after, e := snapshot()
				if e != nil && !os.IsNotExist(e) {
					return "", nil, e
				}
				if e == nil && maps.EqualFunc(before, after, maps.Equal[map[string]fileMark, map[string]fileMark]) {
					var names []string
					for dir, files := range before {
						names = append(names, dir)
						for file := range files {
							names = append(names, filepath.Join(dir, file))
						}
					}
					slices.Sort(names)
					return target, names, nil
				}
			} else if attempt == 2 {
				return "", nil, wrap("复制存档失败，请检查磁盘空间", e)
			}
			if e = os.RemoveAll(target); e != nil {
				return "", nil, e
			}
		}
		if attempt < 2 {
			time.Sleep(300 * time.Millisecond)
		}
	}
	return "", nil, errors.New("存档文件在复制期间持续变化，请稍后再备份")
}
func packWorld(file, clone string, files []string, m pointMeta) error {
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
	root, e := os.OpenRoot(clone)
	if e != nil {
		return e
	}
	defer root.Close()
	for _, name := range files {
		entryName := filepath.ToSlash(name)
		if m.Format == 1 {
			if name == m.World {
				continue
			}
			entryName = strings.TrimPrefix(entryName, m.World+"/")
		}
		st, e := root.Lstat(name)
		if e != nil {
			return e
		}
		if !st.IsDir() && !st.Mode().IsRegular() {
			return fmt.Errorf("存档副本含有链接或特殊文件：%s", name)
		}
		h, e := zip.FileInfoHeader(st)
		if e != nil {
			return e
		}
		h.Name = entryName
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
			f, e := root.Open(name)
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
	m, e := pointMetadata(&z.Reader)
	if e != nil {
		return e
	}
	for _, f := range z.File {
		r, e := f.Open()
		if e != nil {
			return e
		}
		_, name, _ := m.member(f)
		if name == "level.dat" {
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
func (p *panel) writePoint(name, reason string, folders worldFolders) (string, error) {
	base := p.pointDir()
	if e := os.MkdirAll(base, 0700); e != nil {
		return "", e
	}
	game, e := filepath.EvalSymlinks(p.game)
	if e != nil {
		return "", e
	}
	resolvedBase, e := filepath.EvalSymlinks(base)
	if e != nil {
		return "", e
	}
	for dir := range folders {
		rel, err := filepath.Rel(filepath.Join(game, dir), resolvedBase)
		if err == nil && (rel == "." || filepath.IsLocal(rel)) {
			return "", invalid("备份目录请放在所有存档目录之外")
		}
	}
	temp, e := os.MkdirTemp(base, ".制作中-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(temp)
	clone, files, e := p.captureFiles(name, temp, folders, cloneWorld)
	if e != nil {
		return "", e
	}
	now := time.Now()
	at := now.UnixMilli()
	suffix, e := uniqueID()
	if e != nil {
		return "", e
	}
	id := now.Format("20060102-150405") + "-" + suffix[:8]
	path := filepath.Join(temp, "world.zip")
	format := 1
	if len(folders) > 1 {
		format = 2
	}
	if e = packWorld(path, clone, files, pointMeta{Format: format, World: name, At: &at, Reason: reason}); e != nil {
		return "", e
	}
	if e = checkPoint(path); e != nil {
		return "", wrap("新备份校验失败，请检查存档后重试。详情", e)
	}
	if e = p.currentWorld(name); e != nil {
		return "", e
	}
	if e = p.confirmFolders(name, folders); e != nil {
		return "", e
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
	folders, e := p.worldFolders(name)
	if e != nil {
		return e
	}
	folder, e := p.folder(name)
	if e != nil {
		return e
	}
	pid, e := p.runtimePID(folder)
	if e != nil {
		return e
	}
	if emptyPID != "" && pid != emptyPID {
		return errors.New("服务端运行状态已变化，本次空服备份已取消。")
	}
	if e = p.checkWorldOwners(folders, pid); e != nil {
		return e
	}
	reason := "manual"
	if pid != "" {
		var joinCursor logCursor
		if emptyPID != "" {
			joinCursor, e = logCursorAt(p.logPath())
			if e != nil {
				return e
			}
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
			if holder != emptyPID || p.currentWorld(name) != nil || p.confirmFolders(name, folders) != nil {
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
		e = waitFor(100*time.Second, "未确认存档已落盘，本次备份已取消", func() (bool, error) {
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
	p.setProgress("正在复制并校验存档备份")
	again, e := p.runtimePID(folder)
	if e != nil {
		return e
	}
	if again != pid || p.currentWorld(name) != nil || p.confirmFolders(name, folders) != nil {
		return errors.New("游戏进程或存档已变化，请重新备份")
	}
	if e = p.checkWorldOwners(folders, pid); e != nil {
		return e
	}
	if _, e = p.writePoint(name, reason, folders); e != nil {
		return e
	}
	p.setProgress("当前存档已备份并通过校验")
	return nil
}

// 只有备份内容校验失败才建议换一份备份，磁盘错误保留实际原因。
func restoreContentError(err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return err
	}
	return wrap("所选备份无法恢复，请改选其他备份。详情", err)
}

func unpackWorld(path, target, world string) (pointMeta, error) {
	z, e := zip.OpenReader(path)
	if e != nil {
		return pointMeta{}, restoreContentError(e)
	}
	defer z.Close()
	m, e := pointMetadata(&z.Reader)
	if e != nil {
		return m, restoreContentError(e)
	}
	return m, extractWorld(&z.Reader, m, target, world)
}

func extractWorld(z *zip.Reader, m pointMeta, target, world string) error {
	left, e := availableBytes(target)
	if e != nil {
		return e
	}
	for _, f := range z.File {
		if f.UncompressedSize64 > left {
			return errors.New("磁盘剩余空间不足，请清理磁盘空间后再恢复备份")
		}
		left -= f.UncompressedSize64
	}
	for _, f := range z.File {
		i, name, _ := m.member(f)
		dest := filepath.Join(target, world+worldDimensions[i].suffix, filepath.FromSlash(name))
		if f.Mode().IsDir() {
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
			return restoreContentError(e)
		}
		out, e := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			src.Close()
			return e
		}
		if name == "level.dat" {
			e = checkLevel(io.TeeReader(src, out))
		}
		if e == nil {
			_, e = io.Copy(out, src)
		}
		ce := out.Close()
		src.Close()
		if e != nil {
			return restoreContentError(e)
		}
		if ce != nil {
			return ce
		}
	}
	return nil
}
func (p *panel) restore(name, id string, wasOnline bool) (result error) {
	folders, e := p.worldFolders(name)
	if e != nil {
		return e
	}
	if runtime.GOOS == "windows" {
		return invalid("Windows 请停服后手动解压备份，保留原存档备份")
	}
	source, e := p.pointPath(id)
	if e != nil {
		return e
	}
	folder, e := p.folder(name)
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
	if e = p.checkWorldOwners(folders, pid); e != nil {
		return e
	}
	p.clearCrashRestartWait()
	temp, e := os.MkdirTemp(p.game, ".面板恢复-")
	if e != nil {
		return e
	}
	keepTemp, marked := false, false
	record := filepath.Join(p.game, worldRestoreRecord)
	defer func() {
		if marked && !keepTemp {
			if err := os.Remove(record); err != nil {
				keepTemp = true
				result = errors.Join(result, wrap("无法清理恢复记录 "+record, err))
			}
		}
		if !keepTemp {
			os.RemoveAll(temp)
		}
	}()
	p.setProgress("正在解包并校验所选备份")
	point, e := unpackWorld(source, temp, name)
	if e != nil {
		return e
	}
	again, e := p.runtimePID(folder)
	if e != nil {
		return e
	}
	if again != pid || p.currentWorld(name) != nil || p.confirmFolders(name, folders) != nil {
		return errors.New("当前存档或进程已变化，恢复已取消")
	}
	if wasOnline {
		if e = p.stopWorld(folder, false); e != nil {
			return e
		}
	}
	var moved []worldMove
	var stopNew func() error
	apply := func() error {
		if e := p.checkWorldOwners(folders, ""); e != nil {
			return e
		}
		p.setProgress("正在创建恢复前备份")
		safety, e := p.writePoint(name, "before-restore", folders)
		if e != nil {
			return e
		}
		again, e := p.runtimePID(folder)
		if e != nil {
			return e
		}
		if again != "" || p.currentWorld(name) != nil || p.confirmFolders(name, folders) != nil {
			return errors.New("其他程序正在占用存档或存档已变化，已取消恢复")
		}
		if e = p.checkWorldOwners(folders, ""); e != nil {
			return e
		}
		var moves []worldMove
		for i, dim := range worldDimensions {
			key := name + dim.suffix
			live, staged := filepath.Join(p.game, key), filepath.Join(temp, key)
			switch {
			case folders[key] != nil && point.roots[i]:
				moves = append(moves, worldMove{live, staged, true})
			case folders[key] != nil:
				moves = append(moves, worldMove{live, staged, false})
			case point.roots[i]:
				moves = append(moves, worldMove{staged, live, false})
			}
		}
		if len(moves) > 1 {
			// 每组目录只能逐一交换。若面板在两次移动间退出，记录会阻止下次开服。
			data, err := json.MarshalIndent(object{"world": name, "stagingDirectory": temp, "restorePoint": source,
				"beforeRestorePoint": filepath.Join(p.pointDir(), safety+".zip"), "originalFolders": slices.Sorted(maps.Keys(folders))}, "", "  ")
			if err != nil {
				return err
			}
			file := filepath.Join(temp, worldRestoreRecord)
			if err = atomicWrite(file, data); err != nil {
				return err
			}
			if err = os.Link(file, record); err != nil {
				return err
			}
			marked = true
		}
		moved, e = applyWorldMoves(moves)
		if e != nil {
			return e
		}
		if wasOnline {
			p.setProgress("正在载入恢复后的存档")
			stopNew, e = p.launchWorldAttempt(folder)
			return e
		}
		return nil
	}
	if cause := apply(); cause != nil {
		if stopNew != nil {
			if err := stopNew(); err != nil {
				keepTemp = true
				return wrap("无法确认本次启动的进程已退出，切换前的目录保留在 "+temp, errors.Join(cause, err))
			}
		}
		live, err := p.runtimePID(folder)
		if err != nil || live != "" {
			if len(moved) > 0 {
				keepTemp = true
				return wrap("请核对游戏进程和启动日志，切换前的目录保留在 "+temp, errors.Join(cause, err))
			}
			return wrap("请核对游戏进程和启动日志", errors.Join(cause, err))
		}
		if len(moved) > 0 {
			e = p.rollbackRestore(name, temp, point, moved, stopNew != nil)
		} else {
			e = nil
		}
		if e != nil {
			keepTemp = true
			return wrap("回滚未完成，存档目录保留在 "+temp, errors.Join(cause, e))
		}
		if wasOnline {
			if e = p.currentWorld(name); e != nil {
				return errors.Join(cause, e)
			}
			if !marked {
				if e = p.confirmFolders(name, folders); e != nil {
					return errors.Join(cause, e)
				}
			}
			if e = p.checkWorldOwners(folders, ""); e != nil {
				return wrap("原存档已保留，无法安全重新开服", errors.Join(cause, e))
			}
			if e = p.launchWorld(folder); e != nil {
				return errors.Join(cause, e)
			}
		}
		return wrap("恢复未完成，原存档已保留", cause)
	}
	message := "恢复完成，已创建恢复前备份。"
	if wasOnline {
		message += "服务端已重新开服。"
	} else {
		message += "服务端保持停服。"
	}
	p.setProgress(message)
	return nil
}
