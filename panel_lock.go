package main

import (
	"errors"
	"os"
	"path/filepath"
)

// 同一存档的备份、恢复和停服须由同一个面板串行执行，即使使用不同的网页端口。
func lockPanelDirectory(game string) (*os.File, error) {
	dir := filepath.Join(game, ".mc-panel")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "panel.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	ok, err := tryFileLock(f)
	if err != nil || !ok {
		f.Close()
		if err != nil {
			return nil, wrap("无法锁定服务端目录", err)
		}
		return nil, errors.New("已有面板正在管理这份服务端，请打开原面板或先将其退出")
	}
	return f, nil
}
