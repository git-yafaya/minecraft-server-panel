// 限时封禁：原版 ban 指令不带时长，运行中封禁由面板记下到期时间并按时解封。
package main

import (
	"context"
	"os"
	"slices"
	"time"
)

type timedBan struct {
	list, target, created string
	until                 int64
}

func banExpiry(value string) (time.Time, error) {
	end, err := time.Parse(time.RFC3339, value)
	if err != nil || !end.After(time.Now()) {
		return time.Time{}, invalid("封禁到期时间须晚于现在")
	}
	return end, nil
}

// created 用来认出是不是同一次封禁。中途解封又重新封的，不归这条记录管。
func (p *panel) rememberBan(list, target string, rows []object, end time.Time) error {
	created := ""
	if i := memberIndex(rows, list, target); i >= 0 {
		created = str(rows[i]["created"])
	}
	_, err := p.db.Exec("INSERT OR REPLACE INTO timed_bans(list,target,created,until) VALUES(?,?,?,?)", list, target, created, end.UnixMilli())
	if err != nil {
		return wrap("已封禁，但没能记下到期时间，请到期后手动解封", err)
	}
	return nil
}

func (p *panel) forgetBan(list, target string) error {
	_, err := p.db.Exec("DELETE FROM timed_bans WHERE list=? AND target=?", list, target)
	return err
}

func (p *panel) timedBans(before int64) ([]timedBan, error) {
	rows, err := p.db.Query("SELECT list,target,created,until FROM timed_bans WHERE until<=?", before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var bans []timedBan
	for rows.Next() {
		var ban timedBan
		if err = rows.Scan(&ban.list, &ban.target, &ban.created, &ban.until); err != nil {
			return nil, err
		}
		bans = append(bans, ban)
	}
	return bans, rows.Err()
}

// 名单文件里这些封禁写的是永久，展示时换成面板记下的到期时间。
func (p *panel) showBanExpiry(list string, entries []object) error {
	bans, err := p.timedBans(1 << 62)
	if err != nil {
		return err
	}
	for _, ban := range bans {
		if ban.list != list {
			continue
		}
		if i := memberIndex(entries, list, ban.target); i >= 0 && str(entries[i]["created"]) == ban.created {
			entries[i]["expires"] = time.UnixMilli(ban.until).Format(javaBanTime)
		}
	}
	return nil
}

// 运行中发解封指令，下一轮看到名单里没有了才算完成；停服时直接改名单。
func (p *panel) liftExpiredBans(ctx context.Context, now time.Time) error {
	bans, err := p.timedBans(now.UnixMilli())
	if err != nil || len(bans) == 0 || p.serverEdition() != "java" {
		return err
	}
	root, err := configRoot(p.game)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, ban := range bans {
		if ctx.Err() != nil {
			return nil
		}
		if err = p.liftBan(root, ban); err != nil {
			return err
		}
	}
	return nil
}

func (p *panel) liftBan(root *os.Root, ban timedBan) error {
	rows, raw, err := loadGameList(root, ban.list+".json")
	if err != nil {
		return err
	}
	index := memberIndex(rows, ban.list, ban.target)
	if index < 0 || str(rows[index]["created"]) != ban.created {
		return p.forgetBan(ban.list, ban.target)
	}
	live, err := p.control.Session()
	if err != nil {
		return err
	}
	if live {
		if !p.control.Status().Online {
			return nil
		}
		return p.control.Send(listCommands[ban.list][1] + " " + ban.target)
	}
	if !p.claim() {
		return nil
	}
	defer p.release()
	if err = p.requireStoppedForFiles(); err != nil {
		return err
	}
	if err = writeGameList(root, ban.list, raw, slices.Delete(rows, index, index+1)); err != nil {
		return err
	}
	return p.forgetBan(ban.list, ban.target)
}
