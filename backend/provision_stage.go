package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// 每个面板端口持有独立记录。重启时只清理带有本次随机标记的暂存目录。
type createStageRecord struct {
	Path, Token string
}

const createMarker = ".mc-panel-creating"

func (m *instanceManager) stageRecordPath() string {
	return filepath.Join(m.store.home, "creating-"+strconv.Itoa(m.port)+".json")
}

func (m *instanceManager) recordStage(dir, token string) error {
	if err := os.WriteFile(filepath.Join(dir, createMarker), []byte(token), 0600); err != nil {
		return err
	}
	data, err := json.Marshal(createStageRecord{dir, token})
	if err != nil {
		return err
	}
	return atomicWrite(m.stageRecordPath(), data)
}

func (m *instanceManager) recoverStage() error {
	record := m.stageRecordPath()
	var saved createStageRecord
	if err := readJSON(record, &saved); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if !filepath.IsAbs(saved.Path) || !strings.HasPrefix(filepath.Base(saved.Path), ".mc-panel-create-") || len(saved.Token) < 16 {
		return errors.New("创建记录无效")
	}
	info, err := os.Lstat(saved.Path)
	if os.IsNotExist(err) {
		return os.Remove(record)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("暂存目录已被替换")
	}
	token, err := regularData(filepath.Join(saved.Path, createMarker), 128)
	if err != nil || string(token) != saved.Token {
		return errors.New("暂存目录归属已变化，已保留文件")
	}
	if err = os.RemoveAll(saved.Path); err != nil {
		return err
	}
	return os.Remove(record)
}
