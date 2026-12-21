package main

import (
	"context"
	"testing"
)

func TestDeleteBackupRemovesOnlyThatPoint(t *testing.T) {
	p, _ := testPanel(t)
	must(t, p.backup("world"))
	must(t, p.backup("world"))
	points, err := p.pointsList()
	must(t, err)
	items := points["points"].([]object)
	if len(items) != 2 {
		t.Fatal(points)
	}
	gone, kept := str(items[0]["id"]), str(items[1]["id"])

	if !p.claim() {
		t.Fatal("无法占用操作槽")
	}
	if _, _, err = p.action(context.Background(), object{"action": "delete-backup", "current": "world", "point": gone}); err == nil {
		t.Fatal("存档操作进行中不应删除备份")
	}
	p.release()

	status, message, err := p.action(context.Background(), object{"action": "delete-backup", "current": "world", "point": gone})
	must(t, err)
	if status != 200 || message != "备份已删除" {
		t.Fatal(status, message)
	}
	points, err = p.pointsList()
	must(t, err)
	items = points["points"].([]object)
	if len(items) != 1 || str(items[0]["id"]) != kept {
		t.Fatal(points)
	}
	if _, _, err = p.action(context.Background(), object{"action": "delete-backup", "current": "world", "point": gone}); err == nil {
		t.Fatal("重复删除应提示备份不存在")
	}
	if _, _, err = p.action(context.Background(), object{"action": "delete-backup", "current": "world", "point": "../world"}); err == nil {
		t.Fatal("不应接受备份目录外的路径")
	}
}
