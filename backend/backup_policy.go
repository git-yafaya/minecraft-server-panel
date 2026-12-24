// 自动备份的保留份数。
package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
)

const maxBackupKeep = 500

// 0 表示全部保留，也是没设置过时的默认值。
func (p *panel) backupKeep() (int, error) {
	var keep int
	err := p.db.QueryRow("SELECT keep FROM backup_policy WHERE id=1").Scan(&keep)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return keep, err
}

func (p *panel) setBackupKeep(value any) (string, error) {
	keep, ok := integer(value)
	if !ok || keep < 0 || keep > maxBackupKeep {
		return "", invalid(fmt.Sprintf("保留份数须为 0–%d 的整数，0 表示全部保留", maxBackupKeep))
	}
	if _, err := p.db.Exec("INSERT OR REPLACE INTO backup_policy(id,keep) VALUES(1,?)", keep); err != nil {
		return "", err
	}
	if keep == 0 {
		return "自动备份会全部保留", nil
	}
	return fmt.Sprintf("已保存，下次自动备份完成后只保留最近 %d 份自动备份", keep), nil
}

// 新备份通过校验后才清理。手动备份、恢复前备份和其他存档的备份一律不动。
func (p *panel) pruneBackups(world string) error {
	keep, err := p.backupKeep()
	if err != nil || keep == 0 {
		return err
	}
	list, err := p.pointsList()
	if err != nil {
		return err
	}
	points := slices.DeleteFunc(slices.Clone(list["points"].([]object)), func(point object) bool {
		reason := str(point["reason"])
		return point["world"] != world || reason != "scheduled" && reason != "empty"
	})
	if len(points) <= keep {
		return nil
	}
	removed := 0
	for _, point := range points[keep:] {
		path, err := p.pointPath(str(point["id"]))
		if err == nil {
			err = os.Remove(path)
		}
		if err != nil {
			return wrap("备份已完成，清理旧的自动备份时出错", err)
		}
		removed++
	}
	p.setProgress(fmt.Sprintf("当前存档已备份并通过校验，清理了 %d 份旧的自动备份", removed))
	return nil
}
