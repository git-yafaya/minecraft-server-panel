package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

const dayMS int64 = 86400000
const intervalSeconds = 15

var historyTables = []string{"samples", "warnings", "disconnects", "player_joins", "player_samples", "profiles"}

func historyConnection(path string, readOnly bool) (*sql.DB, error) {
	absolute, e := filepath.Abs(path)
	if e != nil {
		return nil, e
	}
	path = filepath.ToSlash(absolute)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_busy_timeout=5000"}
	if readOnly {
		u.RawQuery += "&mode=ro"
	}
	return sql.Open("sqlite3", u.String())
}

func openHistory(path string) (*sql.DB, error) {
	db, e := historyConnection(path, false)
	if e != nil {
		return nil, e
	}
	_, e = db.Exec(`CREATE TABLE IF NOT EXISTS samples(at INTEGER PRIMARY KEY,tps REAL,mspt REAL,rssMiB REAL,tpsAt INTEGER, players INTEGER,tpsSource TEXT,msptSource TEXT);
 CREATE TABLE IF NOT EXISTS warnings(at INTEGER PRIMARY KEY,behindMs INTEGER,ticks INTEGER);
 CREATE TABLE IF NOT EXISTS disconnects(at INTEGER,name TEXT,reason TEXT,PRIMARY KEY(at,name));
 CREATE TABLE IF NOT EXISTS player_joins(at INTEGER,name TEXT,PRIMARY KEY(at,name));
 CREATE TABLE IF NOT EXISTS player_samples(at INTEGER,name TEXT,ms INTEGER,route TEXT,PRIMARY KEY(at,name));
 CREATE TABLE IF NOT EXISTS profiles(at INTEGER PRIMARY KEY,ended INTEGER NOT NULL,report TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS crash_restart(id INTEGER PRIMARY KEY CHECK(id=1), data TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS timed_bans(list TEXT NOT NULL, target TEXT NOT NULL COLLATE NOCASE, created TEXT NOT NULL, until INTEGER NOT NULL, PRIMARY KEY(list,target));
 CREATE TABLE IF NOT EXISTS backup_policy(id INTEGER PRIMARY KEY CHECK(id=1), keep INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS scheduled_tasks(id TEXT PRIMARY KEY,data TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS collection_lines(file TEXT,offset INTEGER,sentAt INTEGER,command TEXT,digest BLOB,PRIMARY KEY(file,offset));
 CREATE TABLE IF NOT EXISTS entry_settings(id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL, settings TEXT);
 INSERT OR IGNORE INTO entry_settings(id,revision) VALUES(1,0);`)
	for column, kind := range map[string]string{"tpsAt": "INTEGER", "players": "INTEGER", "tpsSource": "TEXT", "msptSource": "TEXT"} {
		if e != nil {
			break
		}
		var count int
		e = db.QueryRow("SELECT count(*) FROM pragma_table_info('samples') WHERE name=?", column).Scan(&count)
		if e == nil && count == 0 {
			_, e = db.Exec("ALTER TABLE samples ADD COLUMN " + column + " " + kind)
		}
	}
	if e != nil {
		db.Close()
		return nil, e
	}
	return db, nil
}

type measurement struct {
	tps, mspt, rss        *float64
	tpsSource, msptSource string
	players               *int
	tpsAt                 *int64
	linksAt               int64
	links                 map[string]linkSample
}

type observedGame struct {
	mu             sync.Mutex
	folder         string
	at             time.Time
	status         gameStatus
	active, probed bool
	err            error
}

func (p *panel) monitorFolder(name string) string {
	if localWorldName(name) {
		return filepath.Join(p.game, name)
	}
	return p.game
}

// 网页和记录器共享只读探测，发命令、维护和存档操作仍即时核对进程。
func (p *panel) observedStatus(folder string, checkProcess bool) (gameStatus, bool, error) {
	s := &p.observed
	requested := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if folder != s.folder || requested.Sub(s.at) >= 5*time.Second {
		lastInactive := s.status.LastInactiveAtMS
		s.status = p.control.Status()
		s.status.LastInactiveAtMS = lastInactive
		s.folder, s.at = folder, time.Now()
		s.active = s.status.Online || s.status.Managed
		s.probed, s.err = s.active, nil
	}
	if checkProcess && !s.probed {
		s.probed = true
		s.active, s.err = p.control.Session()
		if !s.active && s.err == nil {
			var holder string
			holder, s.err = p.control.Holder(folder)
			s.active = holder != ""
		}
		if !s.active && s.err == nil {
			// 同时确认会话和存档锁空闲，缺少性能读数本身不能证明停服。
			s.status.LastInactiveAtMS = time.Now().UnixMilli()
		}
	}
	return s.status, s.active, s.err
}

func (p *panel) measure() measurement {
	var m measurement
	if config, e := p.settings(); e == nil {
		name := config["name"]
		folder := p.monitorFolder(name)
		status, _, _ := p.observedStatus(folder, false)
		if status.Online && status.PlayersKnown {
			m.players = &status.Count
		}
		if p.serverEdition() != "java" {
			m.rss = p.resident(folder)
			return m
		}
		if status.Online {
			if stamp, links, _ := p.freshNetwork(); stamp != 0 && stamp >= status.StartedAt*1000 {
				m.linksAt, m.links = stamp, links
				n := len(links)
				m.players = &n
			}
			s := p.sampleMetrics(name, status, p.readWorld(name, status.StartedAt*int64(time.Second)))
			m.tps, m.mspt, m.tpsSource, m.msptSource = s.tps, s.mspt, s.tpsSource, s.msptSource
			if s.tps != nil {
				at := s.tpsAt.UnixMilli()
				m.tpsAt = &at
			}
		}
		if status.Online || status.Managed || exists(filepath.Join(folder, "session.lock")) {
			m.rss = p.resident(folder)
		}
	}
	return m
}
func (p *panel) record(at int64, m measurement, events []logEvent) error {
	tx, e := p.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	cut := at - dayMS
	empty := m.tps == nil && m.mspt == nil && m.rss == nil && m.players == nil
	// 连续缺测只落盘起点与事件，末次采样仍供网页判断记录器是否正常。
	if !empty || p.idleSampleAt.Load() == 0 || len(events) > 0 {
		_, e = tx.Exec("INSERT OR REPLACE INTO samples(at,tps,mspt,rssMiB,tpsAt,players,tpsSource,msptSource) VALUES(?,?,?,?,?,?,NULLIF(?,''),NULLIF(?,''))", at, m.tps, m.mspt, m.rss, m.tpsAt, m.players, m.tpsSource, m.msptSource)
		if e != nil {
			return e
		}
	}
	for _, row := range events {
		if row.at < cut || row.at > at {
			continue
		}
		switch {
		case row.name == "":
			_, e = tx.Exec("INSERT OR IGNORE INTO warnings VALUES(?,?,?)", row.at, row.behind, row.ticks)
		case row.reason == "":
			_, e = tx.Exec("INSERT OR IGNORE INTO player_joins VALUES(?,?)", row.at, row.name)
		case row.reason == leaveWithoutReason:
			// 离服广播通常紧跟在带原因的连接日志后，有时恰好跨秒。
			_, e = tx.Exec("INSERT OR IGNORE INTO disconnects SELECT ?,?,? WHERE NOT EXISTS(SELECT 1 FROM disconnects WHERE name=? AND at BETWEEN ? AND ?)", row.at, row.name, row.reason, row.name, row.at-2000, row.at+2000)
		default:
			_, e = tx.Exec("DELETE FROM disconnects WHERE name=? AND reason=? AND at BETWEEN ? AND ?", row.name, leaveWithoutReason, row.at-2000, row.at+2000)
			if e == nil {
				_, e = tx.Exec("INSERT OR IGNORE INTO disconnects VALUES(?,?,?)", row.at, row.name, row.reason)
			}
		}
		if e != nil {
			return e
		}
	}
	if m.linksAt >= cut && m.linksAt <= at {
		for name, link := range m.links {
			if _, e = tx.Exec("INSERT OR IGNORE INTO player_samples VALUES(?,?,?,?)", m.linksAt, name, link.MS, link.Route); e != nil {
				return e
			}
		}
	}
	for _, table := range historyTables {
		if _, e = tx.Exec("DELETE FROM "+table+" WHERE at < ?", cut); e != nil {
			return e
		}
	}
	if e = tx.Commit(); e == nil {
		if empty {
			p.idleSampleAt.Store(at)
		} else {
			p.idleSampleAt.Store(0)
		}
	}
	return e
}
func (p *panel) collect(ctx context.Context) {
	ticker := time.NewTicker(intervalSeconds * time.Second)
	defer ticker.Stop()
	var cursor logCursor
	index := map[string]logSignature{}
	for {
		if e := p.recoverAutosave(); e != nil {
			log.Printf("恢复自动存盘：%v", e)
		}
		m := p.measure()
		now := time.Now()
		if e := p.liftExpiredBans(ctx, now); e != nil {
			log.Printf("解除到期封禁：%v", e)
		}
		next, files := cursor, index
		var rows, archived []logEvent
		var e error
		if p.serverEdition() == "java" {
			next, rows, e = logEvents(p.logPath(), cursor)
			if e == nil {
				files, archived = archivedEvents(p.logPath(), index, now)
			}
		}
		if e == nil {
			e = p.record(now.UnixMilli(), m, append(rows, archived...))
			if e == nil {
				cursor, index = next, files
			}
		}
		if e != nil {
			log.Printf("性能记录暂时不可用：%v", e)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// 多条曲线用同一份数据库快照，避免采样刚好落盘时数据互相错位。
type historyView struct {
	tx  *sql.Tx
	err error
}

func (v *historyView) rows(query string, args ...any) []object {
	result := []object{}
	if v.err != nil {
		return result
	}
	rs, e := v.tx.Query(query, args...)
	if e != nil {
		v.err = e
		return result
	}
	defer rs.Close()
	cols, e := rs.Columns()
	if e != nil {
		v.err = e
		return result
	}
	values := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range cols {
		ptrs[i] = &values[i]
	}
	for rs.Next() {
		if e = rs.Scan(ptrs...); e != nil {
			v.err = e
			return result
		}
		row := object{}
		for i, k := range cols {
			row[k] = values[i]
		}
		result = append(result, row)
	}
	v.err = rs.Err()
	return result
}
func (v *historyView) number(query string, args ...any) *int64 {
	if v.err != nil {
		return nil
	}
	var n sql.NullInt64
	e := v.tx.QueryRow(query, args...).Scan(&n)
	if e != nil {
		v.err = e
		return nil
	}
	if !n.Valid {
		return nil
	}
	return &n.Int64
}
func (v *historyView) profiles(start, end int64) []object {
	res := []object{}
	for _, row := range v.rows("SELECT report FROM profiles WHERE ended>=? AND at<=? ORDER BY at DESC LIMIT 12", start, end) {
		var entry object
		e := json.Unmarshal([]byte(str(row["report"])), &entry)
		if e != nil {
			v.err = e
			break
		}
		res = append(res, entry)
	}
	return res
}
func (v *historyView) samples(start, end int64) []object {
	return v.rows("SELECT at,tps,mspt,rssMiB,players,tpsSource,msptSource FROM samples WHERE at BETWEEN ? AND ? ORDER BY at", start, end)
}
func (p *panel) snapshot(read func(*historyView) object) (object, error) {
	tx, e := p.db.Begin()
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	v := historyView{tx: tx}
	data := read(&v)
	if v.err != nil {
		return nil, v.err
	}
	return data, tx.Commit()
}
func (p *panel) performance(minutes int, now int64) (object, error) {
	return p.snapshot(func(v *historyView) object {
		start := now - int64(minutes)*60000
		samples := v.samples(start, now)
		if at := p.idleSampleAt.Load(); at > 0 && at >= start && at <= now && (len(samples) == 0 || samples[len(samples)-1]["at"].(int64) < at) {
			samples = append(samples, object{"at": at, "tps": nil, "mspt": nil, "rssMiB": nil})
		}
		return object{"samples": samples, "warnings": v.rows("SELECT * FROM warnings WHERE at BETWEEN ? AND ? ORDER BY at DESC LIMIT 20", start, now), "warningCount": v.number("SELECT count(*) FROM warnings WHERE at BETWEEN ? AND ?", start, now), "interval": intervalSeconds, "now": now, "profiles": v.profiles(start, now)}
	})
}
func (p *panel) recentDisconnects(now int64) (object, error) {
	return p.snapshot(func(v *historyView) object {
		// 进服记录与离开记录一起返回，玩家页把它们合成一条动态时间线。
		return object{"total": v.number("SELECT count(*) FROM disconnects WHERE at BETWEEN ? AND ?", now-dayMS, now), "events": v.rows("SELECT at,name,reason FROM disconnects WHERE at BETWEEN ? AND ? ORDER BY at DESC,name LIMIT 30", now-dayMS, now),
			"joins": v.rows("SELECT at,name FROM player_joins WHERE at BETWEEN ? AND ? ORDER BY at DESC,name LIMIT 30", now-dayMS, now)}
	})
}
func (p *panel) onlineJoins(names []string, startedAt, now int64) (object, error) {
	if startedAt == 0 || len(names) == 0 {
		return object{}, nil
	}
	return p.snapshot(func(v *historyView) object {
		joined := object{}
		// 只认本次游戏进程内的登录，离开后缺少重连记录时保留未知。
		for _, row := range v.rows(`SELECT name, max(joined) AS at FROM (
 SELECT name, at AS joined, 0 AS leftAt FROM player_joins WHERE at BETWEEN ?1 AND ?2
 UNION ALL SELECT name, 0, at FROM disconnects WHERE at BETWEEN ?1 AND ?2
) GROUP BY name HAVING max(joined) > max(leftAt)`, max(startedAt*1000, now-dayMS), now) {
			if name := str(row["name"]); slices.Contains(names, name) {
				joined[name] = row["at"]
			}
		}
		return joined
	})
}
func (v *historyView) connection(name string, end, duration, now int64, closed bool) object {
	start := end - duration
	cut := max(start, now-dayMS)
	session := cut
	if joined := v.number("SELECT max(at) FROM player_joins WHERE name=? AND at BETWEEN ? AND ?", name, cut, end); joined != nil {
		session = max(session, *joined)
	}
	last := end
	var closedAt *int64
	if closed {
		last--
		closedAt = &end
	}
	if left := v.number("SELECT max(at) FROM disconnects WHERE name=? AND at BETWEEN ? AND ?", name, cut, last); left != nil {
		session = max(session, *left+1)
	}
	return object{"start": start, "end": end, "interval": intervalSeconds, "closedAt": closedAt, "player": v.rows("SELECT at,ms,route FROM player_samples WHERE name=? AND at BETWEEN ? AND ? ORDER BY at", name, session, end),
		"server":   v.rows("SELECT DISTINCT coalesce(tpsAt,samples.at) AS at,tps FROM samples WHERE samples.at>=? AND coalesce(tpsAt,samples.at) BETWEEN ? AND ? ORDER BY 1", cut, cut, end),
		"warnings": v.rows("SELECT at,behindMs,ticks FROM warnings WHERE at BETWEEN ? AND ? ORDER BY at DESC", cut, end)}
}
func (p *panel) disconnect(name string, at, now int64) (object, error) {
	return p.snapshot(func(v *historyView) object {
		n := v.number("SELECT count(*) FROM disconnects WHERE at=? AND name=? AND at BETWEEN ? AND ?", at, name, now-dayMS, now)
		if n == nil || *n == 0 {
			return nil
		}
		return v.connection(name, at, 300000, now, true)
	})
}
func (p *panel) playerHistory(name string, minutes int, now int64) (object, error) {
	return p.snapshot(func(v *historyView) object {
		end := now
		closed := false
		if left := v.number("SELECT max(at) FROM disconnects WHERE name=? AND at BETWEEN ? AND ?", name, now-dayMS, now); left != nil {
			resumed := v.number("SELECT EXISTS(SELECT 1 FROM player_joins WHERE name=? AND at>? AND at<=?) OR EXISTS(SELECT 1 FROM player_samples WHERE name=? AND at>? AND at<=?)", name, *left, now, name, *left, now)
			if resumed != nil && *resumed == 0 {
				end = *left
				closed = true
			}
		}
		return v.connection(name, end, int64(minutes)*60000, now, closed)
	})
}
func (p *panel) incident(at, now int64) (object, error) {
	var event logEvent
	start, end := at-120000, at+120000
	data, e := p.snapshot(func(v *historyView) object {
		rows := v.rows("SELECT at,behindMs,ticks FROM warnings WHERE at=? AND at BETWEEN ? AND ?", at, now-dayMS, now)
		if len(rows) == 0 {
			return nil
		}
		warning := rows[0]
		behind, bok := warning["behindMs"].(int64)
		ticks, tok := warning["ticks"].(int64)
		if !bok || !tok {
			v.err = errors.New("卡顿记录格式无效")
			return nil
		}
		event = logEvent{at: at, behind: behind, ticks: ticks}
		return object{"warning": warning, "start": start, "end": end, "samples": v.samples(max(start, now-dayMS), min(end, now)), "firstSampleAt": v.number("SELECT min(at) FROM samples WHERE at BETWEEN ? AND ?", now-dayMS, now), "interval": intervalSeconds, "now": now, "profiles": v.profiles(max(now-dayMS, at-behind), at)}
	})
	if e != nil {
		return nil, fmt.Errorf("无法读取卡顿详情：%w", e)
	}
	if data != nil {
		data["log"] = logContext(p.logPath(), event)
	}
	return data, nil
}
