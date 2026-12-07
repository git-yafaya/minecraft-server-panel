package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

type rankMember struct {
	UUID     string   `json:"uuid"`
	Name     string   `json:"name"`
	Commands []string `json:"commands"`
}
type rankSnapshot struct {
	Session  string              `json:"session,omitempty"`
	World    string              `json:"world,omitempty"`
	Catalog  map[string][]string `json:"catalog"`
	Members  []rankMember        `json:"members"`
	Ready    bool                `json:"ready"`
	Message  string              `json:"message"`
	Profiles map[string]string   `json:"profiles"`
}

func (p *panel) gameListRows(file string) ([]object, error) {
	root, err := configRoot(p.game)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	rows, _, err := loadGameList(root, file)
	return rows, err
}

func (p *panel) operators() ([]object, error) { return p.gameListRows("ops.json") }

func (p *panel) readRankBridge(world string, online bool) rankSnapshot {
	path := filepath.Join(p.game, "local/panel-ranks.json")
	var s rankSnapshot
	if readJSON(path, &s) != nil || s.World != world {
		s = rankSnapshot{}
	}
	if st, e := os.Stat(path); e == nil {
		s.Ready = online && s.World == world && s.Session != "" && time.Since(st.ModTime()) >= 0 && time.Since(st.ModTime()) < 15*time.Second
	}
	return s
}

func (p *panel) rankState(world, state string, ops []object) rankSnapshot {
	s := p.rankDetails(world, state == "online", ops)
	switch {
	case s.Ready:
		s.Message = "FTB Ranks 已连接"
	case state == "offline":
		s.Message = "开服后可修改指令权限"
	case state == "starting":
		s.Message = "开服完成后可修改指令权限"
	case state == "unresponsive":
		s.Message = "服务端未响应"
	case s.World != "":
		s.Message = "等待服务端同步 FTB Ranks，暂时无法保存"
	case exists(filepath.Join(p.game, "kubejs/server_scripts/panel_rank_bridge.js")):
		s.Message = "权限桥接已安装，重启服务端后生效"
	default:
		s.Message = "尚未连接 FTB Ranks"
	}
	return s
}

func (p *panel) rankDetails(world string, online bool, ops []object) rankSnapshot {
	s := p.readRankBridge(world, online)
	if s.Catalog == nil {
		s.Catalog = map[string][]string{}
	}
	if s.Members == nil {
		s.Members = []rankMember{}
	}
	s.Profiles = map[string]string{}
	cache, _ := p.gameListRows("usercache.json")
	for _, rows := range [][]object{cache, ops} {
		for _, m := range rows {
			if id, name := str(m["uuid"]), str(m["name"]); id != "" && name != "" {
				s.Profiles[id] = name
			}
		}
	}
	for _, m := range s.Members {
		s.Profiles[m.UUID] = m.Name
	}
	return s
}
func (p *panel) saveRank(b object) (string, error) {
	if !p.claim() {
		return "", errors.New("服务端操作正在进行，请稍后再试")
	}
	defer p.release()
	world := str(b["current"])
	if _, e := p.folder(world); e != nil {
		return "", e
	}
	ops, e := p.operators()
	if e != nil {
		return "", e
	}
	live := p.rankDetails(world, p.control.Status().Online, ops)
	if !live.Ready || str(b["session"]) != live.Session {
		return "", errors.New("FTB Ranks 尚未就绪或已重新加载，请重新打开授权窗口")
	}
	owner := str(b["uuid"])
	name, ok := live.Profiles[owner]
	if !ok {
		return "", invalid("未找到该玩家，请输入曾进服的玩家名")
	}
	var previous = [2]any{}
	member := false
	for _, m := range live.Members {
		if m.UUID == owner {
			previous[1] = m.Commands
			member = true
			break
		}
	}
	for _, op := range ops {
		if op["uuid"] == owner {
			previous[0] = op["level"]
			break
		}
	}
	if !jsonEqual(previous, b["previous"]) {
		return "", invalid("该玩家的权限刚刚发生变化，请重新打开")
	}
	requested, ok := b["commands"].([]any)
	if !ok || (!member && len(requested) == 0) {
		return "", invalid("请选择有效的指令，首次授权至少需要一条")
	}
	commands := make([]string, 0, len(requested))
	seen := map[string]bool{}
	for _, v := range requested {
		cmd := str(v)
		if _, ok := live.Catalog[cmd]; !ok || seen[cmd] {
			return "", invalid("请选择有效且不重复的指令")
		}
		seen[cmd] = true
		commands = append(commands, cmd)
	}
	if previous[0] != nil && b["replaceOp"] != true {
		return "", invalid("请确认将该玩家从 OP 切换为按指令授权")
	}
	ticket, e := uniqueID()
	if e != nil {
		return "", e
	}
	slices.Sort(commands)
	prior, e := json.Marshal(previous)
	if e != nil {
		return "", e
	}
	req := object{"ticket": ticket, "uuid": owner, "name": name, "world": world, "session": live.Session, "previous": string(prior), "commands": commands, "expires": time.Now().Add(9 * time.Second).UnixMilli()}
	data, e := json.Marshal(req)
	if e != nil {
		return "", e
	}
	path := filepath.Join(p.game, "local/panel-rank-request.json")
	if e = atomicWrite(path, data); e != nil {
		return "", e
	}
	defer os.Remove(path)
	e = waitFor(12*time.Second, "未收到服务端确认，请刷新查看该玩家的实际权限", func() (bool, error) {
		var result object
		if readJSON(filepath.Join(p.game, "local/panel-rank-result.json"), &result) != nil || str(result["ticket"]) != ticket {
			return false, nil
		}
		if msg := str(result["error"]); msg != "" {
			return false, errors.New("授权未完成：" + msg)
		}
		return true, nil
	})
	if e != nil {
		return "", e
	}
	if previous[0] != nil {
		ops, e = p.operators()
		if e != nil {
			return "", e
		}
		for _, op := range ops {
			if op["uuid"] == owner {
				return "", errors.New("FTB 授权已保存，但原 OP 仍在名单中，请重新打开核对")
			}
		}
	}
	if len(commands) == 0 {
		return name + " 的面板指令授权已移除", nil
	}
	return fmt.Sprintf("%s 的 %d 条指令授权已保存", name, len(commands)), nil
}
