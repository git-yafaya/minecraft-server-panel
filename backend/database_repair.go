// 断电可能写坏 SQLite 文件。把坏文件另存一份，新建后尽量抄回设置，服务端照常能打开。
package main

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mattn/go-sqlite3"
)

var errDatabaseDamaged = errors.New("数据库文件已损坏")

// 采样和玩家进出记录只留 24 小时，不值得从坏文件里抢救。
var historySettings = []string{"scheduled_tasks", "entry_settings", "crash_restart", "backup_policy", "timed_bans"}

func databaseDamaged(err error) bool {
	var failure sqlite3.Error
	return errors.Is(err, errDatabaseDamaged) || errors.As(err, &failure) && (failure.Code == sqlite3.ErrCorrupt || failure.Code == sqlite3.ErrNotADB)
}

func checkDatabase(db *sql.DB) error {
	var result string
	if err := db.QueryRow("PRAGMA quick_check(1)").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return fmt.Errorf("%w：%s", errDatabaseDamaged, result)
	}
	return nil
}

// 返回的说明供页面展示，没有修复时为空。
func openRepaired(path string, tables []string, open func(string) (*sql.DB, error)) (*sql.DB, string, error) {
	checked := func() (*sql.DB, error) {
		db, err := open(path)
		if err != nil {
			return nil, err
		}
		if err = checkDatabase(db); err != nil {
			db.Close()
			return nil, err
		}
		return db, nil
	}
	db, err := checked()
	if err == nil || !databaseDamaged(err) {
		return db, "", err
	}
	aside := path + time.Now().Format(".damaged-20060102-150405")
	if renameErr := os.Rename(path, aside); renameErr != nil {
		return nil, "", errors.Join(err, renameErr)
	}
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if e := os.Rename(path+suffix, aside+suffix); e != nil && !os.IsNotExist(e) {
			return nil, "", errors.Join(err, e)
		}
	}
	log.Printf("%s 已损坏，另存为 %s：%v", path, aside, err)
	if db, err = checked(); err != nil {
		return nil, "", err
	}
	lost := salvageTables(db, aside, tables)
	notice := "面板数据曾经损坏，已自动修复，原文件另存为 " + filepath.Base(aside)
	if lost {
		notice += "。部分设置没能找回，请核对定时任务"
	}
	return db, notice, nil
}

func salvageTables(db *sql.DB, aside string, tables []string) (lost bool) {
	old, err := historyConnection(aside, true)
	if err != nil {
		log.Printf("打开损坏的数据库：%v", err)
		return true
	}
	defer old.Close()
	for _, table := range tables {
		if err := copyTable(db, old, table); err != nil {
			log.Printf("找回 %s：%v", table, err)
			lost = true
		}
	}
	return lost
}

// 逐行写入，读到坏页之前的行都能保住。
func copyTable(db, old *sql.DB, table string) error {
	rows, err := old.Query("SELECT * FROM " + table)
	if err != nil {
		return err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return err
	}
	insert := "INSERT OR REPLACE INTO " + table + "(" + strings.Join(columns, ",") + ") VALUES(?" + strings.Repeat(",?", len(columns)-1) + ")"
	for rows.Next() {
		values, refs := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			refs[i] = &values[i]
		}
		if err = rows.Scan(refs...); err != nil {
			return err
		}
		if _, err = db.Exec(insert, values...); err != nil {
			return err
		}
	}
	return rows.Err()
}
