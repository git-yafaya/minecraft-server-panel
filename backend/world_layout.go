package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

var worldDimensions = [...]struct{ suffix, marker, label string }{
	{"", "", "主世界"},
	{"_nether", "DIM-1", "下界"},
	{"_the_end", "DIM1", "末地"},
}

type worldFolders map[string]os.FileInfo

const worldRestoreRecord = ".mc-panel-world-restore.json"

func (p *panel) pendingWorldRestore() error {
	path := filepath.Join(p.game, worldRestoreRecord)
	_, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return invalid("存档恢复尚未确认完成，请先核对 " + path + " 记录的恢复前备份和暂存目录")
}

func (p *panel) worldFolders(name string) (worldFolders, error) {
	if p.serverEdition() != "java" || !exists(filepath.Join(p.game, "server.properties")) {
		return nil, invalid("未找到可核对的 Java 存档配置")
	}
	if _, err := os.Lstat(filepath.Join(p.game, "level.dat")); !os.IsNotExist(err) {
		return nil, invalid("服务端根目录含有独立存档数据，无法确认存档目录")
	}
	if !localWorldName(name) {
		return nil, invalid("当前存档路径不在服务端根目录的直属子目录内")
	}
	if err := p.pendingWorldRestore(); err != nil {
		return nil, err
	}
	folders := worldFolders{}
	for _, dim := range worldDimensions {
		key := name + dim.suffix
		folder := filepath.Join(p.game, key)
		info, err := os.Lstat(folder)
		if dim.suffix != "" && os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.IsDir() {
			return nil, invalid("无法确认存档目录：" + key)
		}
		level, err := os.Lstat(filepath.Join(folder, "level.dat"))
		if err != nil && !os.IsNotExist(err) || err == nil && !level.Mode().IsRegular() {
			return nil, invalid("无法确认存档数据：" + key + "/level.dat")
		}
		identified := err == nil
		if dim.marker != "" {
			marker, err := os.Lstat(filepath.Join(folder, dim.marker))
			if err != nil && !os.IsNotExist(err) || err == nil && !marker.IsDir() {
				return nil, invalid("无法确认维度目录：" + key + "/" + dim.marker)
			}
			identified = identified || err == nil
		}
		if !identified {
			return nil, invalid("目录缺少可识别的存档数据：" + key)
		}
		if err := checkWorldLockFile(folder); err != nil {
			return nil, err
		}
		folders[key] = info
	}
	return folders, nil
}

func checkWorldLockFile(folder string) error {
	lock, err := os.Lstat(filepath.Join(folder, "session.lock"))
	if err != nil && !os.IsNotExist(err) || err == nil && !lock.Mode().IsRegular() {
		return invalid("无法确认存档锁：" + filepath.Base(folder))
	}
	return nil
}

func (p *panel) confirmFolders(name string, original worldFolders) error {
	now, err := p.worldFolders(name)
	if err != nil {
		return err
	}
	if !maps.EqualFunc(now, original, os.SameFile) {
		return errors.New("存档目录已变化，请刷新后重试")
	}
	return nil
}

func (p *panel) checkWorldOwners(folders worldFolders, pid string) error {
	for name := range folders {
		folder := filepath.Join(p.game, name)
		if !sameDir(folder, folders[name]) {
			return errors.New("存档目录已变化：" + name)
		}
		if err := checkWorldLockFile(folder); err != nil {
			return err
		}
		owner, err := p.control.Holder(folder)
		if err != nil {
			return err
		}
		if owner != "" && owner != pid {
			return fmt.Errorf("存档目录 %s 正由其他进程占用", name)
		}
	}
	return nil
}

type worldMove struct {
	from, to string
	exchange bool
}

func (m worldMove) apply() error {
	if m.exchange {
		return swapWorlds(m.from, m.to)
	}
	if _, err := os.Lstat(m.to); !os.IsNotExist(err) {
		return fmt.Errorf("目标目录已存在或无法访问：%s", m.to)
	}
	return os.Rename(m.from, m.to)
}

// 已经移动的目录保留在同一磁盘，失败时按相反顺序移回。
func applyWorldMoves(moves []worldMove) ([]worldMove, error) {
	for i, move := range moves {
		if err := move.apply(); err != nil {
			return moves[:i], err
		}
	}
	return moves, nil
}

func undoWorldMoves(moves []worldMove) error {
	var err error
	for _, move := range slices.Backward(moves) {
		reverse := worldMove{move.to, move.from, move.exchange}
		if reverse.exchange {
			if _, e := os.Lstat(reverse.to); os.IsNotExist(e) {
				reverse.exchange = false
			}
		}
		err = errors.Join(err, reverse.apply())
	}
	return err
}

func (p *panel) rollbackRestore(name, stage string, point pointMeta, moved []worldMove, started bool) error {
	dirs := worldFolders{}
	var generated []worldMove
	for i, dim := range worldDimensions {
		key := name + dim.suffix
		folder := filepath.Join(p.game, key)
		info, err := os.Lstat(folder)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.IsDir() {
			return invalid("回滚前无法确认存档目录：" + key)
		}
		dirs[key] = info
		// 失败的启动可能补建恢复点里没有的维度，先腾出它的位置才能移回原目录。
		if started && !point.roots[i] {
			generated = append(generated, worldMove{folder, filepath.Join(stage, ".启动时生成", key), false})
		}
	}
	if err := p.checkWorldOwners(dirs, ""); err != nil {
		return err
	}
	if len(generated) != 0 {
		if err := os.Mkdir(filepath.Join(stage, ".启动时生成"), 0700); err != nil {
			return err
		}
		if _, err := applyWorldMoves(generated); err != nil {
			return err
		}
	}
	return undoWorldMoves(moved)
}

func (p *panel) retireWorldFolders(name string, folders worldFolders, retire func(string) error) error {
	if len(folders) == 1 {
		return retire(filepath.Join(p.game, name))
	}
	group, err := os.MkdirTemp(p.game, name+"-归档-")
	if err != nil {
		return err
	}
	var moves []worldMove
	for _, key := range slices.Sorted(maps.Keys(folders)) {
		moves = append(moves, worldMove{filepath.Join(p.game, key), filepath.Join(group, key), false})
	}
	moved, err := applyWorldMoves(moves)
	if err == nil {
		err = retire(group)
	}
	if err == nil {
		return nil
	}
	if undo := undoWorldMoves(moved); undo != nil {
		return wrap("归档未完成，请保留并核对 "+group, errors.Join(err, undo))
	}
	return errors.Join(err, os.Remove(group))
}
