package main

import (
	"os"
	"path/filepath"
	"runtime"
	"time"
)

type serverCapabilities struct {
	Properties    bool `json:"properties"`
	Players       bool `json:"players"`
	PlayerNetwork bool `json:"playerNetwork"`
	Worlds        bool `json:"worlds"`
	Startup       bool `json:"startup"`
	Rules         bool `json:"rules"`
	Ranks         bool `json:"ranks"`
	Chunky        bool `json:"chunky"`
	Profile       bool `json:"profile"`
	JoinCheck     bool `json:"joinCheck"`
	RoutesProbe   bool `json:"routesProbe"`
	Restore       bool `json:"restore"`
	TimedBans     bool `json:"timedBans"`
}
type serverCompatibility struct {
	Edition          string             `json:"edition"`
	Entry            string             `json:"entry"`
	WorldReason      string             `json:"worldReason,omitempty"`
	Capabilities     serverCapabilities `json:"capabilities"`
	beforeFirstStart bool
}

func (p *panel) beforeFirstWorld(name string) bool {
	if p.instanceProfile == nil || !p.instanceProfile.Confirmed || !localWorldName(name) || p.pendingWorldRestore() != nil {
		return false
	}
	for _, path := range []string{"level.dat", name, name + "_nether", name + "_the_end"} {
		if _, err := os.Lstat(filepath.Join(p.game, path)); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

func (p *panel) serverEdition() string {
	if g, ok := p.control.(*localGame); ok {
		return g.edition
	}
	return "java"
}
func (p *panel) worldLayout(name string) string {
	if _, err := p.worldFolders(name); err != nil {
		return err.Error()
	}
	return ""
}

// Restart Manager 会登记待查询的文件。界面共享短时结果，实际存档操作单独重读运行锁。
func (g *localGame) observedWorldLock(folder string) string {
	probe := &g.worldProbe
	probe.Lock()
	defer probe.Unlock()
	if probe.path == folder && time.Since(probe.checked) < 15*time.Second {
		return probe.reason
	}
	probe.path, probe.checked, probe.reason = folder, time.Now(), ""
	if st, err := os.Lstat(filepath.Join(folder, "session.lock")); err != nil || !st.Mode().IsRegular() || st.Size() == 8 {
		probe.reason = "无法确认存档占用状态，为保证安全已停用备份与换档"
		return probe.reason
	}
	pid, err := g.Holder(folder)
	if err != nil || pid != "" && !g.ownsPID(pid) {
		probe.reason = "无法确认存档占用状态，为保证安全已停用备份与换档"
	}
	return probe.reason
}
func (p *panel) compatibility() serverCompatibility {
	settings, _ := p.settings()
	var build serverBuild
	if p.serverEdition() == "java" {
		build = p.configuredBuild()
	}
	return p.compatibilityFor(settings, build)
}
func (p *panel) compatibilityFor(settings map[string]string, build serverBuild) serverCompatibility {
	c := serverCompatibility{Edition: p.serverEdition()}
	if g, ok := p.control.(*localGame); ok {
		c.Entry = g.entry
		c.Capabilities.Players = g.endpoint().query
	} else {
		c.Capabilities.Players = true
	}
	a := &c.Capabilities
	if c.Edition == "java" || c.Edition == "bedrock" {
		if info, err := os.Lstat(filepath.Join(p.game, "server.properties")); err == nil {
			a.Properties = info.Mode().IsRegular()
		}
	}
	if c.Edition != "java" {
		c.WorldReason = "当前服务端使用独立存档格式"
		return c
	}
	a.TimedBans = true
	c.WorldReason = p.worldLayout(settings["name"])
	if local, ok := p.control.(*localGame); ok && runtime.GOOS == "windows" && c.WorldReason == "" {
		c.WorldReason = local.observedWorldLock(filepath.Join(p.game, settings["name"]))
	}
	a.Worlds = c.WorldReason == ""
	a.Restore = a.Worlds && runtime.GOOS != "windows"
	if a.Properties && localWorldName(settings["name"]) {
		_, err := requireFolder(filepath.Join(p.game, settings["name"]))
		a.Startup = err == nil
	}
	if !a.Startup && a.Properties && p.beforeFirstWorld(settings["name"]) {
		c.beforeFirstStart, a.Startup = true, true
	}
	a.RoutesProbe = a.Players
	bridge := func(script, snapshot string) bool {
		return exists(filepath.Join(p.game, "kubejs/server_scripts", script)) || exists(filepath.Join(p.game, "local", snapshot))
	}
	playerBridge := exists(filepath.Join(p.game, "kubejs/server_scripts/panel_player_network.js"))
	a.Rules = playerBridge || exists(filepath.Join(p.game, "local/panel-world-rules.json"))
	a.PlayerNetwork = playerBridge || exists(filepath.Join(p.game, "local/panel-player-network.json"))
	a.Ranks = bridge("panel_rank_bridge.js", "panel-ranks.json")
	a.Chunky = bridge("panel_chunky.js", "panel-chunky-status.json")
	a.Profile = build.loader == "Forge" || build.loader == "NeoForge"
	a.JoinCheck = a.Profile
	return c
}

// 快照可以由旧版或自定义名称的桥接写入。只有刚读到有效数据时才报告已连接。
func (p *panel) extensionStates(world string, online, network, rules bool, chunky object) map[string]string {
	status := func(script, snapshot string, ready bool) string {
		switch {
		case p.serverEdition() != "java":
			return "unsupported"
		case ready:
			return "connected"
		}
		scriptPresent := exists(filepath.Join(p.game, "kubejs/server_scripts", script))
		switch {
		case !scriptPresent && (snapshot == "" || !exists(filepath.Join(p.game, "local", snapshot))):
			return "missing"
		case !online:
			return "offline"
		case !scriptPresent:
			return "unknown"
		default:
			return "waiting"
		}
	}
	ranks := p.serverEdition() == "java" && online && p.readRankBridge(world, online).Ready
	states := map[string]string{
		"network": status("panel_player_network.js", "panel-player-network.json", network),
		"rules":   status("panel_player_network.js", "panel-world-rules.json", rules),
		"ranks":   status("panel_rank_bridge.js", "panel-ranks.json", ranks),
		"chunky":  status("panel_chunky.js", "", chunky["ready"] == true),
	}
	if states["chunky"] == "waiting" && chunky["installed"] == false {
		states["chunky"] = "missing"
	} else if states["chunky"] == "waiting" && str(chunky["fault"]) != "" {
		states["chunky"] = "fault"
	}
	return states
}

func (p *panel) checkAction(action string) error {
	// 基础进程操作不依赖世界解析或可选的 Java 数据。
	switch action {
	case "start-server", "stop-server", "restart-server", "force-stop-server", "command", "cancel-empty-restart", "cancel-empty-backup", "cancel-crash-restart", "set-crash-restart":
		return nil
	}
	c := p.compatibility()
	a := c.Capabilities
	allowed := true
	switch action {
	case "backup-world", "new-world", "delete-backup", "set-backup-keep":
		allowed = a.Worlds
	case "restore-world":
		allowed = a.Restore
	case "schedule-empty-restart", "schedule-empty-backup":
		allowed = a.Worlds && a.Players
	case "op", "deop":
		allowed = c.Edition == "java"
	case "profile-server":
		allowed = a.Profile
	case "save-rules":
		allowed = a.Rules
	case "save-rank":
		allowed = a.Ranks
	case "start-chunky", "cancel-chunky":
		allowed = a.Chunky
	case "save-distances":
		allowed = a.Startup && !c.beforeFirstStart
	case "save-startup":
		allowed = a.Startup
	}
	if !allowed {
		if (action == "backup-world" || action == "new-world" || action == "restore-world") && c.WorldReason != "" {
			return invalid(c.WorldReason)
		}
		return invalid("此服务端或当前平台不支持这项操作")
	}
	return nil
}
