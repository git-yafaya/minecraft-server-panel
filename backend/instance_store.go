package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type instanceRecord struct {
	Dir      string          `json:"dir"`
	Name     string          `json:"name"`
	Icon     bool            `json:"icon,omitempty"`
	Identity *serverIdentity `json:"identity,omitempty"`
}

type instanceStore struct {
	home string
	port int
	db   *sql.DB
}

func panelDataHome(home string) (string, error) {
	if home == "" {
		home = os.Getenv("MC_PANEL_HOME")
	}
	if home == "" {
		var base string
		var err error
		if runtime.GOOS == "windows" {
			base, err = os.UserCacheDir() // Windows 的本地用户目录 LOCALAPPDATA。
		} else {
			base, err = os.UserConfigDir()
		}
		if err != nil {
			return "", err
		}
		app := "MC Server Panel"
		if runtime.GOOS == "linux" {
			app = "mc-panel"
		}
		home = filepath.Join(base, app)
	}
	return filepath.Abs(home)
}

func openInstanceStore(home string, port int) (*instanceStore, error) {
	home, err := panelDataHome(home)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(home, 0700); err != nil {
		return nil, err
	}
	db, _, err := openRepaired(filepath.Join(home, "instances.sqlite3"), []string{"instances", "panels"}, openInstanceTables)
	if err != nil {
		return nil, err
	}
	s := &instanceStore{home, port, db}
	if err = s.migrateLegacy(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func openInstanceTables(path string) (*sql.DB, error) {
	path = filepath.ToSlash(path)
	u := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(path, "/"), RawQuery: "_busy_timeout=5000&_txlock=immediate"}
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS instances(
		dirKey TEXT PRIMARY KEY, dir TEXT NOT NULL, name TEXT NOT NULL, db TEXT NOT NULL, backups TEXT NOT NULL, lastUsed INTEGER NOT NULL);
		CREATE TABLE IF NOT EXISTS panels(port INTEGER PRIMARY KEY, dirKey TEXT NOT NULL);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func (s *instanceStore) close() error { return s.db.Close() }

func instanceKey(dir string) string {
	dir = filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		// 采用文件系统返回的大小写，也能区分启用了大小写敏感的两个游戏目录。
		if canonical, err := filepath.EvalSymlinks(dir); err == nil {
			return canonical
		}
	}
	return dir
}

// 旧版 macOS 按规范目录的 SHA-256 保存绑定，只有目录和文件名互相匹配才继承路径。
func (s *instanceStore) migrateLegacy() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version > 0 {
		return err
	}
	if err := s.importLegacy(tx); err != nil {
		return err
	}
	file := "当前服务端"
	switch runtime.GOOS {
	case "linux":
		file = "current"
	case "windows":
		file = "current.txt"
	}
	if b, err := os.ReadFile(filepath.Join(s.home, file)); err == nil {
		dir := strings.TrimRight(string(b), "\r\n")
		if filepath.IsAbs(dir) {
			key := instanceKey(dir)
			base := filepath.Join(dir, ".mc-panel")
			if _, err = tx.Exec("INSERT OR IGNORE INTO instances VALUES(?,?,?,?,?,0)", key, dir, filepath.Base(dir), filepath.Join(base, "performance.sqlite3"), filepath.Join(base, "存档恢复点")); err != nil {
				return err
			}
			if _, err = tx.Exec("INSERT OR IGNORE INTO panels(port,dirKey) VALUES(8765,?)", key); err != nil {
				return err
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if _, err = tx.Exec("PRAGMA user_version=1"); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *instanceStore) importLegacy(tx *sql.Tx) error {
	entries, err := os.ReadDir(filepath.Join(s.home, "servers"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		file := entry.Name()
		if !entry.Type().IsRegular() || len(file) != 64+len(".json") || !strings.HasSuffix(file, ".json") {
			continue
		}
		var old struct{ Game, Database, Backups string }
		if err := readJSON(filepath.Join(s.home, "servers", file), &old); err != nil {
			continue
		}
		sum := sha256.Sum256([]byte(old.Game))
		if file != hex.EncodeToString(sum[:])+".json" || !filepath.IsAbs(old.Game) || !filepath.IsAbs(old.Database) || !filepath.IsAbs(old.Backups) {
			continue
		}
		if _, err = tx.Exec("INSERT OR IGNORE INTO instances VALUES(?,?,?,?,?,0)", instanceKey(old.Game), old.Game, filepath.Base(old.Game), old.Database, old.Backups); err != nil {
			return err
		}
	}
	return nil
}

func (s *instanceStore) current() string {
	var dir string
	err := s.db.QueryRow("SELECT dir FROM instances JOIN panels USING (dirKey) WHERE port=?", s.port).Scan(&dir)
	if err == nil {
		return dir
	}
	return ""
}

// 只允许从实例根读取普通 PNG，打开文件时也约束路径。
func readServerIcon(dir string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	const name = "server-icon.png"
	st, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil, os.ErrInvalid
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(st, actual) {
		return nil, os.ErrInvalid
	}
	b, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if len(b) > 1<<20 {
		return nil, os.ErrInvalid
	}
	return b, err
}

func (s *instanceStore) recent() []instanceRecord {
	result := []instanceRecord{}
	rows, err := s.db.Query("SELECT dir,name FROM instances WHERE lastUsed>0 ORDER BY lastUsed DESC,dir")
	if err != nil {
		return result
	}
	defer rows.Close()
	for rows.Next() {
		var record instanceRecord
		if rows.Scan(&record.Dir, &record.Name) != nil {
			break
		}
		if st, err := os.Lstat(filepath.Join(record.Dir, "server-icon.png")); err == nil {
			record.Icon = st.Mode().IsRegular() && st.Size() <= 1<<20
		}
		result = append(result, record)
	}
	return result
}

func (s *instanceStore) paths(dir string) (db, backups string) {
	if err := s.db.QueryRow("SELECT db,backups FROM instances WHERE dirKey=?", instanceKey(dir)).Scan(&db, &backups); err == nil {
		return db, backups
	}
	return s.historyPath(dir), filepath.Join(dir, ".mc-panel", "存档恢复点")
}

func instanceDigest(dir string) string {
	key := sha256.Sum256([]byte(instanceKey(dir)))
	return hex.EncodeToString(key[:])
}

func (s *instanceStore) historyPath(dir string) string {
	return filepath.Join(s.home, "history", instanceDigest(dir), "performance.sqlite3")
}

func (s *instanceStore) remember(dir, name, db, backups string) error {
	if !filepath.IsAbs(dir) || !filepath.IsAbs(db) || !filepath.IsAbs(backups) {
		return errors.New("服务端、历史库和备份需要使用绝对路径")
	}
	if name == "" {
		name = filepath.Base(dir)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	key := instanceKey(dir)
	if _, err = tx.Exec("INSERT OR REPLACE INTO instances VALUES(?,?,?,?,?,?)", key, dir, name, db, backups, time.Now().UnixNano()); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO panels VALUES(?,?)", s.port, key); err != nil {
		return err
	}
	return tx.Commit()
}
