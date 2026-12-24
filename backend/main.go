package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"mc-panel/web"
)

var modLine = regexp.MustCompile(`^\s+(.+?)\s+(\S+)\s+\(([a-z][a-z0-9_]+)\)\s*$`)

func (p *panel) joinCheck() ([]byte, string, error) {
	mods := map[string]object{}
	listing, done := false, false
	e := scanLog(p.logPath(), func(s string) bool {
		if strings.TrimSpace(s) == "Mod List:" {
			listing = true
			mods = map[string]object{}
			return false
		}
		if listing {
			if m := modLine.FindStringSubmatch(s); m != nil {
				mods[m[3]] = object{"name": m[1], "version": m[2]}
				return false
			}
		}
		if strings.HasPrefix(s, "[") {
			listing = false
			_, msg, ok := strings.Cut(s, "] ")
			done = ok && strings.HasPrefix(msg, "[Server thread/INFO] [net.minecraft.server.dedicated.DedicatedServer/]: Done (") && mods["minecraft"] != nil && (mods["neoforge"] != nil || mods["forge"] != nil)
		}
		return done
	})
	if e != nil {
		return nil, "", e
	}
	if !done {
		return nil, "", errors.New("当前日志缺少完整的 Forge 或 NeoForge 启动模组清单，请在正常开服完成后导出")
	}
	settings, e := p.entrySettings()
	if e != nil {
		return nil, "", e
	}
	publicEntries := make([]object, 0, len(settings.Entries))
	for _, entry := range settings.Entries {
		publicEntries = append(publicEntries, object{"name": entry.Name, "address": entry.Address, "provider": entry.Provider, "note": entry.Note})
	}
	props, e := p.serverProperties()
	if e != nil {
		return nil, "", e
	}
	loader := mods["neoforge"]
	if loader == nil {
		loader = mods["forge"]
	}
	// 自检页的版本须与同一份已加载模组清单一致，即使下一次开服的配置已更新。
	build := serverBuild{minecraft: str(mods["minecraft"]["version"]), loader: str(loader["name"]), version: str(loader["version"])}
	name := motdName(props["motd"])
	if name == "" {
		name = p.control.Status().PublicName
	}
	identity := p.displayIdentity(build, name, "")
	b, e := json.Marshal(object{"identity": identity, "mods": mods, "exported": time.Now().Format(time.RFC3339), "entryTitle": settings.Title, "entries": publicEntries})
	if e != nil {
		return nil, "", e
	}
	page, e := web.Assets.ReadFile("joincheck.html")
	if e != nil {
		return nil, "", e
	}
	script, e := web.Assets.ReadFile("joincheck.js")
	if e != nil {
		return nil, "", e
	}
	format, e := web.Assets.ReadFile("format.js")
	if e != nil {
		return nil, "", e
	}
	theme, e := web.Assets.ReadFile("theme.css")
	if e != nil {
		return nil, "", e
	}
	page = bytes.Replace(page, []byte("/* JOINCHECK_THEME */"), theme, 1)
	return bytes.Replace(bytes.Replace(page, []byte("/* JOINCHECK_SCRIPT */"), bytes.Join([][]byte{format, script}, []byte("\n")), 1), []byte("<!-- SERVER_MODS -->"), b, 1), identity.checkFilename(), nil
}
func newPanel(game string, db *sql.DB, port int, c gameControl) *panel {
	return &panel{game: game, db: db, port: port, control: c, gamePort: "25565", backupDir: filepath.Join(filepath.Dir(game), "存档恢复点"), hostMiB: hostMemoryMiB(), operation: make(chan struct{}, 1), routes: map[string]*routeProbe{}}
}
func (p *panel) state(q url.Values) (object, error) {
	props, e := p.serverProperties()
	if e != nil {
		return nil, e
	}
	config, e := worldSettings(props)
	if e != nil {
		return nil, e
	}
	includeAccess := q.Get("access") != "0"
	ops := []object{}
	if includeAccess && p.serverEdition() == "java" {
		ops, e = p.operators()
		if e != nil {
			ops = []object{}
		}
	}
	world := object{"directory": p.game}
	for k, v := range config {
		world[k] = v
	}
	name := config["name"]
	folder := p.monitorFolder(name)
	g, active, e := p.observedStatus(folder, true)
	if e != nil {
		return nil, e
	}
	serverName := motdName(props["motd"])
	if serverName == "" {
		serverName = motdName(props["server-name"])
		if serverName == "" {
			serverName = g.PublicName
		}
	}
	build := p.detectedBuild(g)
	compat := p.compatibilityFor(config, build)
	if g.Online || compat.Edition == "bedrock" {
		compat.Capabilities.Players = g.PlayersKnown
	}
	managed := g.Managed
	if active && !managed && compat.Capabilities.Worlds {
		compat.WorldReason = "当前存档正由未接管的进程占用"
		compat.Capabilities.Worlds, compat.Capabilities.Restore = false, false
	}
	availability := g.availability(active)
	game := object{"managed": managed, "online": g.Online, "state": availability, "names": g.Names, "offlineLogin": strings.EqualFold(props["online-mode"], "false")}
	if active && managed && p.stopStalled.Load() {
		game["stopStalled"] = true
	}
	if g.StartedAt > 0 {
		game["startedAt"] = g.StartedAt * 1000
		game["uptimeSeconds"] = max(int64(0), time.Now().Unix()-g.StartedAt)
	} else if g.Online && g.LastInactiveAtMS > 0 {
		game["lastInactiveAt"] = g.LastInactiveAtMS
	}
	if !active {
		if at := p.stoppedAt(folder); at > 0 {
			game["stoppedAt"] = at
		}
	}
	var reading worldReading
	networkReady := false
	if g.Online {
		if compat.Capabilities.Players {
			game["count"], game["limit"] = g.Count, g.Limit
			game["countSource"] = g.CountSource
		}
		if g.Version != "" {
			game["version"] = g.Version
		}
		if compat.Edition == "java" {
			reading = p.readWorld(name, g.StartedAt*int64(time.Second))
			if at, players, names := p.freshNetwork(); at != 0 && at >= g.StartedAt*1000 {
				networkReady = true
				compat.Capabilities.Players = true
				game["network"], game["count"], game["names"] = players, len(players), names
				game["countSource"] = "KubeJS"
			}
			if compat.Capabilities.Players && slices.Equal(q["sessions"], []string{"1"}) {
				names, _ := game["names"].([]string)
				// 历史库暂时不可读时，在线名单仍由游戏服正常提供。
				game["joinedAt"], _ = p.onlineJoins(names, g.StartedAt, time.Now().UnixMilli())
			}
		}
	}
	var rss *float64
	if active {
		rss = p.resident(folder)
	}
	metrics := p.currentMetrics(name, g, reading)
	performance := object{"tps": metrics.tps, "mspt": metrics.mspt, "rssMiB": rss, "source": metrics.primarySource(), "tpsSource": metrics.tpsSource, "msptSource": metrics.msptSource}
	if rss != nil {
		performance["rssSource"] = "系统进程"
	}
	game["processActive"], game["performance"] = active, performance
	world["heap"] = nil
	if compat.Capabilities.Startup {
		world["beforeFirstStart"] = compat.beforeFirstStart
		if h, err := p.readStartupHeap(nil); err == nil {
			world["heap"] = h.values
		} else {
			world["heapIssue"] = err.Error()
		}
	}
	world["hostMiB"], world["rules"], world["busy"], world["progress"] = p.hostMiB, reading.Rules, p.busy(), p.getProgress()
	logData, e := p.logUpdate(q.Get("cursor"), slices.Equal(q["includeCollection"], []string{"1"}))
	if e != nil {
		return nil, e
	}
	identity := p.displayIdentity(build, serverName, g.Version)
	state := object{"compatibility": compat, "identity": identity, "world": world, "game": game, "log": logData, "maintenance": p.plan.snapshot()}
	alert := p.latestCrashAlert()
	state["crashAlert"] = alert
	restart := p.crashRestartStatus(time.Now())
	state["crashRestart"] = restart
	failure := g.StartFailure
	if !active && !p.busy() {
		if reason := p.startFailure.Load(); reason != nil {
			failure = *reason
		} else if alert != nil && restart["startupReport"] == alert.ID {
			failure = alert.Summary
		}
	}
	if failure != "" {
		game["state"], game["startFailure"] = "startup-failed", failure
	}
	if restart["id"] != nil {
		game["state"] = "restart-pending"
	}
	if q.Get("nextSchedule") == "1" {
		state["nextSchedule"] = p.schedules.nextSummary(time.Now())
	}
	if includeAccess {
		state["ops"] = ops
		state["ranks"] = rankSnapshot{Members: []rankMember{}, Catalog: map[string][]string{}, Profiles: map[string]string{}}
		if compat.Edition == "java" {
			state["ranks"] = p.rankState(name, availability, ops)
		}
	}
	if slices.Equal(q["disconnects"], []string{"1"}) {
		v, _ := p.recentDisconnects(time.Now().UnixMilli())
		state["disconnects"] = v
	}
	includeBackups := slices.Equal(q["backups"], []string{"1"})
	includeExtensions := slices.Equal(q["extensions"], []string{"1"})
	if includeBackups {
		if compat.Capabilities.Worlds {
			v, _ := p.pointsList()
			if keep, err := p.backupKeep(); v != nil && err == nil {
				v["keep"] = keep
			}
			state["backups"] = v
		}
		state["emptyBackup"] = p.backupPlan.snapshot()
	}
	if includeBackups || includeExtensions || slices.Equal(q["chunky"], []string{"1"}) {
		var chunky object
		if compat.Edition == "java" {
			chunky = p.chunkyState(name, g.Online)
		}
		if includeExtensions {
			state["extensions"] = p.extensionStates(name, g.Online, networkReady, reading.Rules != nil, chunky)
		}
		if includeBackups || slices.Equal(q["chunky"], []string{"1"}) {
			state["chunky"] = chunky
		}
	}
	return state, nil
}
func (p *panel) action(ctx context.Context, b object) (int, string, error) {
	name, action := str(b["current"]), str(b["action"])
	if err := p.checkAction(action); err != nil {
		return 0, "", err
	}
	queue := func(message string, fn func() error) (int, string, error) {
		return http.StatusAccepted, message, p.background(name, fn)
	}
	switch action {
	case "cancel-crash-restart":
		return 200, "已取消本次自动重启", p.cancelCrashRestart(str(b["id"]))
	case "set-crash-restart":
		enabled, ok := b["enabled"].(bool)
		if !ok {
			return 0, "", invalid("自动重启开关需要布尔值")
		}
		return 200, "已保存自动重启设置", p.setCrashRestart(enabled)
	case "start-server", "stop-server", "restart-server":
		if g, ok := p.control.(*localGame); ok && action != "stop-server" {
			if _, err := g.preflightJava(ctx); err != nil {
				if action == "start-server" {
					reason := err.Error()
					p.startFailure.Store(&reason)
				}
				return 0, "", err
			}
		}
		return queue("服务端操作已受理", func() error { return p.power(name, action) })
	case "force-stop-server":
		return 200, "服务端已强制结束，没来得及存盘的进度会丢失", p.forceStop()
	case "schedule-empty-restart":
		return 202, "已安排一次空服维护", p.schedule(ctx, name, &p.plan)
	case "schedule-empty-backup":
		return 202, "已安排一次空服备份", p.schedule(ctx, name, &p.backupPlan)
	case "cancel-empty-backup":
		return 200, "空服备份已取消", p.backupPlan.cancel(str(b["id"]))
	case "start-chunky", "cancel-chunky":
		return 200, "服务端已确认预生成计划", p.changeChunky(b)
	case "cancel-empty-restart":
		return 200, "空服维护已取消", p.plan.cancel(str(b["id"]))
	case "profile-server":
		return queue("已开始游戏线程采样", func() error { return p.captureProfile(name) })
	case "save-rank":
		message, e := p.saveRank(b)
		return 200, message, e
	case "save-rules":
		return 200, "游戏规则已生效并保存", p.saveRules(b)
	case "save-startup", "save-distances":
		var updates map[string]string
		var e error
		if action == "save-distances" || b["view"] != nil || b["simulation"] != nil {
			if updates, e = distances(b); e != nil {
				return 0, "", e
			}
		}
		var heap *heapConfig
		offline := false
		msg := "已开始保存并重启当前存档"
		if action == "save-startup" {
			heap, e = p.checkedHeap(b["heap"])
			if e != nil {
				return 0, "", e
			}
			if b["beforeFirstStart"] == true {
				return queue("正在保存启动内存", func() error { return p.saveFirstHeap(name, heap) })
			}
			offline = b["fromOffline"] == true
			msg = "已开始应用启动设置"
		}
		if b["saveOnly"] == true {
			// 只写入文件，不开服也不重启，下次开服时生效。
			return 200, "启动设置已保存，下次开服时生效", p.saveStartupOnly(name, updates, heap)
		}
		return queue(msg, func() error { return p.restartSettings(name, updates, heap, offline) })
	case "new-world":
		seed, e := worldSeed(b["seed"])
		if e != nil {
			return 0, "", e
		}
		return queue("已开始切换存档", func() error { return p.newWorldWithSeed(name, seed, retireWorld) })
	case "backup-world":
		return queue("已开始备份当前存档", func() error { return p.backup(name) })
	case "delete-backup":
		return 200, "备份已删除", p.deleteBackup(str(b["point"]))
	case "set-backup-keep":
		message, e := p.setBackupKeep(b["keep"])
		return 200, message, e
	case "restore-world":
		id := str(b["point"])
		if _, e := p.pointPath(id); e != nil {
			return 0, "", e
		}
		on, ok := b["wasOnline"].(bool)
		if !ok {
			return 0, "", invalid("请刷新后确认开服状态")
		}
		return queue("正在校验所选备份", func() error { return p.restore(name, id, on) })
	default:
		cmd, e := consoleCommand(b)
		if e != nil {
			return 0, "", e
		}
		// 备份大存档时也要能踢人封人。只有会停服或改动自动存盘的指令才需要等。
		if p.lifecycleCommand(cmd) {
			if !p.claim() {
				return 0, "", invalid("正在备份或开停服，这条指令会打断它，请稍后再发")
			}
			defer p.release()
		}
		return 200, "已发送 /" + cmd, p.sendConsoleCommand(cmd)
	}
}

var stampNumber = regexp.MustCompile(`^[0-9]{1,13}$`)

func (p *panel) httpHandler(lifetime context.Context) http.Handler {
	handler := p.instanceHandler(lifetime)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if panelRequest(w, r, p.port) {
			handler.ServeHTTP(w, r)
		}
	})
}

func (p *panel) instanceHandler(lifetime context.Context) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveAsset(w, r) || p.serveAddons(w, r) || p.serveConfig(w, r) || p.serveCrashes(w, r) {
			return
		}
		if p.serveSchedules(lifetime, w, r) {
			return
		}
		h := w.Header()
		send := func(code int, kind string, data []byte) { sendPanelResponse(w, code, kind, data) }
		respond := func(code int, v any) { panelJSON(w, code, v) }
		fail := func(code int, msg string) { panelError(w, code, msg) }
		path := r.URL.Path
		switch r.Method {
		case http.MethodPost:
			if (path != "/api/action" && path != "/api/probe" && path != "/api/routes" && path != "/api/finder") || r.URL.RawQuery != "" {
				fail(404, "接口不存在")
				return
			}
			b, ok := panelBody(w, r)
			if !ok {
				return
			}
			if path == "/api/finder" {
				if err := showInFinder(r.Context(), p.game, b); err != nil {
					fail(checkInput(err), err.Error())
					return
				}
				respond(200, object{"message": "已在访达中显示"})
				return
			}
			if path == "/api/probe" {
				if !p.compatibility().Capabilities.RoutesProbe {
					fail(400, "当前服务端不支持入口延迟检测")
					return
				}
				result, e := p.probeEntry(str(b["route"]), b["force"] == true)
				if e != nil {
					fail(checkInput(e), e.Error())
					return
				}
				respond(200, result)
				return
			}
			if path == "/api/routes" {
				settings, e := p.saveEntries(b)
				if errors.Is(e, errEntryConflict) {
					fail(http.StatusConflict, e.Error())
					return
				}
				if e != nil {
					fail(checkInput(e), e.Error())
					return
				}
				respond(200, settings)
				return
			}
			status, msg, e := p.action(lifetime, b)
			if e != nil {
				fail(checkInput(e), e.Error())
				return
			}
			respond(status, object{"message": msg})
			return
		case http.MethodGet:
		default:
			h.Set("Allow", "GET, POST")
			fail(405, "不支持的请求方法")
			return
		}
		if path == "/api/binding" {
			running, _ := p.schedules.active()
			respond(200, object{"game": p.game, "database": p.database, "backups": p.pointDir(), "gamePort": p.runtimeGamePort(), "pid": os.Getpid(), "canQuit": !running && !p.busy() && !p.plan.pending() && !p.backupPlan.pending()})
			return
		}
		if path == "/api/routes" {
			settings, e := p.entrySettings()
			if e != nil {
				fail(503, "暂时无法读取联机入口设置")
				return
			}
			result := object{"settings": settings, "frpSupported": runtime.GOOS == "darwin"}
			if r.URL.Query().Get("frp") != "0" {
				result["frp"] = p.localRelays(r.URL.Query().Get("refresh") == "1")
			}
			respond(200, result)
			return
		}
		if path == "/api/join-check.html" {
			b, filename, e := p.joinCheck()
			if e != nil {
				fail(503, e.Error())
				return
			}
			h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
			send(200, "text/html", b)
			return
		}
		q := r.URL.Query()
		now := time.Now().UnixMilli()
		var result object
		var e error
		switch path {
		case "/api/state":
			result, e = p.state(q)
		case "/api/performance", "/api/player-history", "/api/disconnect", "/api/performance/warning":
			name := q.Get("name")
			if (path == "/api/player-history" || path == "/api/disconnect") && (len(q["name"]) != 1 || !playerName.MatchString(name)) {
				fail(400, "无效的玩家名")
				return
			}
			if path == "/api/performance" || path == "/api/player-history" {
				mins := 60
				if path == "/api/player-history" {
					mins = 15
				}
				if values, ok := q["minutes"]; ok {
					mins = 0
					if len(values) == 1 {
						mins, _ = strconv.Atoi(values[0])
					}
				}
				if mins != 15 && mins != 60 && (mins != 1440 || path != "/api/performance") {
					fail(400, "无效的采样时间窗口")
					return
				}
				if path == "/api/performance" {
					result, e = p.performance(mins, now)
				} else {
					result, e = p.playerHistory(name, mins, now)
				}
			} else {
				if len(q["at"]) != 1 || !stampNumber.MatchString(q.Get("at")) {
					fail(400, "无效的事件时间")
					return
				}
				at, _ := strconv.ParseInt(q.Get("at"), 10, 64)
				if path == "/api/disconnect" {
					result, e = p.disconnect(name, at, now)
				} else {
					result, e = p.incident(at, now)
				}
			}
		default:
			fail(404, "页面不存在")
			return
		}
		if e != nil {
			log.Printf("%s：%v", path, e)
			fail(503, "暂时无法读取游戏数据")
			return
		}
		if result == nil {
			fail(404, "这条记录已过期或不存在")
			return
		}
		respond(200, result)
	})
}

func openBrowser(address string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", address)
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", address)
	default:
		cmd = exec.Command("xdg-open", address)
	}
	if err := cmd.Run(); err != nil {
		log.Printf("请在浏览器中打开 %s（自动打开失败：%v）", address, err)
	}
}

func serve() error {
	port := flag.Int("port", 8765, "本机面板端口")
	game := flag.String("game", "", "首次接入时建议的服务端根目录")
	flag.Bool("manage", false, "通过网页选择并切换服务端")
	database := flag.String("db", "", "性能数据库，默认按服务端保存在面板数据目录内")
	backups := flag.String("backups", "", "存档恢复点目录")
	launchConfig := flag.String("launch-config", "", "优先使用的启动 JSON，默认读取 .mc-panel/launch.json")
	setup := flag.Bool("setup", false, "识别启动入口，必要时选择并保存，然后退出")
	check := flag.Bool("check-game", false, "校验服务端目录后退出")
	openPage := flag.Bool("open", false, "就绪后在本机浏览器打开面板")
	flag.Parse()
	if *port < 0 || *port > 65535 || flag.NArg() != 0 {
		return errors.New("用法：mc-panel -game 服务端目录 [-port 8765]")
	}
	if !*setup && !*check {
		return serveInstances(*port, *game, *database, *backups, *launchConfig, *openPage)
	}
	dir, e := filepath.Abs(*game)
	if e == nil {
		dir, e = filepath.EvalSymlinks(dir)
	}
	if e != nil {
		return fmt.Errorf("找不到服务端目录：%w", e)
	}
	var control *localGame
	if *launchConfig != "" {
		path, err := filepath.Abs(*launchConfig)
		if err != nil {
			return err
		}
		control, e = bindGameConfig(dir, path)
	} else if *setup {
		control, e = setupGame(dir, os.Stdin, os.Stdout)
	} else {
		control, e = bindGame(dir)
	}
	if e != nil {
		return e
	}
	fmt.Printf("已识别服务端 %s（%s）\n", dir, control.address)
	return nil
}

func servePanelHTTP(ctx context.Context, stop context.CancelFunc, listener net.Listener, handler http.Handler, openPage bool, suffix string) error {
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	address := "http://" + listener.Addr().String() + suffix
	fmt.Println(address)
	if openPage {
		go openBrowser(address)
	}
	select {
	case <-ctx.Done():
	case e := <-finished:
		stop()
		if !errors.Is(e, http.ErrServerClosed) {
			return e
		}
	}
	return server.Shutdown(context.Background())
}
func main() {
	if len(os.Args) == 5 && os.Args[1] == "-supervise" {
		if err := supervise(os.Args[2], os.Args[3], os.Args[4]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if e := serve(); e != nil {
		log.Fatal(e)
	}
}
