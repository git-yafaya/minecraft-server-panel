package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

// 接入旧实例时复制一致的 SQLite 快照，移除时只清理面板实际使用的数据库。
func (s *instanceStore) separateHistory(dir, path string) (string, error) {
	target := s.historyPath(dir)
	if path == target {
		return path, nil
	}
	real, err := filepath.EvalSymlinks(path)
	if os.IsNotExist(err) {
		real = path
	} else if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(dir, real)
	if err != nil || !filepath.IsLocal(rel) {
		return path, nil
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return target, nil
	} else if err != nil {
		return "", err
	}
	// 使用 -db 指向旧位置的启动器也应继续打开上次迁移后的库。
	var migrated bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM instances WHERE dirKey=? AND db=?)", instanceKey(dir), target).Scan(&migrated); err != nil {
		return "", err
	}
	if migrated {
		return target, nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".history-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Close(); err != nil {
		return "", err
	}
	old, err := historyConnection(path, true)
	if err != nil {
		return "", err
	}
	defer old.Close()
	if _, err = old.Exec("VACUUM INTO ?", tmp.Name()); err != nil {
		return "", wrap("无法迁移服务端历史库", err)
	}
	if err = os.Rename(tmp.Name(), target); err != nil {
		return "", err
	}
	// 后台恢复计划任务也会打开实例，此时不能顺带改变当前选择。
	_, err = s.db.Exec("UPDATE instances SET db=? WHERE dirKey=? AND db=?", target, instanceKey(dir), path)
	return target, err
}

func (s *instanceStore) forget(dir, path string) error {
	// 使用独立连接，将历史与所有端口的绑定放进同一个 SQLite 事务。
	db, err := historyConnection(path, false)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("ATTACH DATABASE ? AS registry", filepath.Join(s.home, "instances.sqlite3")); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var shared bool
	key := instanceKey(dir)
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM registry.instances WHERE db=? AND dirKey<>?)", path, key).Scan(&shared); err != nil {
		return err
	}
	if shared {
		return invalid("其他服务端也在使用这份历史库，请先为它们指定独立的数据库")
	}
	for _, table := range []string{"samples", "warnings", "disconnects", "player_joins", "player_samples", "profiles", "scheduled_tasks", "collection_lines", "entry_settings", "crash_restart", "backup_policy", "timed_bans"} {
		if _, err = tx.Exec("DELETE FROM main." + table); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("DELETE FROM registry.panels WHERE dirKey=?", key); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM registry.instances WHERE dirKey=?", key); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *instanceManager) remove(name string) error {
	s := m.sessions[m.active]
	if s == nil || name == "" || name != s.instanceProfile.Name {
		return invalid("请输入当前服名以确认移除")
	}
	if s.hasWork() {
		return invalid("请先等待当前操作结束或取消待执行的操作")
	}
	if err := s.requireOffline(); err != nil {
		return err
	}
	if err := s.drainRequests(); err != nil {
		return err
	}
	// 停止调度后再查一次，避免计划任务恰好在确认期间开服。
	s.stopCollection()
	removed := false
	defer func() {
		if !removed {
			s.start(m.ctx)
		}
	}()
	if err := s.requireOffline(); err != nil {
		return err
	}
	if err := m.store.forget(m.active, s.database); err != nil {
		return fmt.Errorf("移除服务端：%w", err)
	}
	removed = true
	clearJavaErr := saveJavaSelection(m.ctx, m.store.home, m.active, "")
	delete(m.sessions, m.active)
	if m.initial == m.active {
		m.initial, m.initialDB, m.initialBackups, m.initialConfig = "", "", "", ""
	}
	m.active = ""
	if err := errors.Join(s.db.Close(), s.lock.Close()); err != nil {
		log.Printf("关闭已移除实例：%v", err)
	}
	for _, next := range m.store.recent() {
		profile, err := m.inspectDir(next.Dir)
		if err == nil && profile.Confirmed {
			err = m.activate(profile, false)
			if err == nil {
				break
			}
		}
		if err != nil {
			log.Printf("切换到 %s：%v", next.Name, err)
		}
	}
	if clearJavaErr != nil {
		return fmt.Errorf("已移除服务端，清理 Java 选择失败：%w", clearJavaErr)
	}
	return nil
}

func (s *managedPanel) requireOffline() error {
	active, err := s.control.Session()
	if err != nil {
		return err
	}
	if active {
		return invalid("请先停服")
	}
	settings, err := s.settings()
	if err != nil {
		return err
	}
	holder, err := s.control.Holder(s.monitorFolder(settings["name"]))
	if err != nil {
		return err
	}
	if holder != "" || s.control.Status().Online {
		return invalid("请先停服")
	}
	return nil
}
