package main

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed favicon.png index.html app.css app.js workspace.js routes.js console_tools.js rank_editor.js monitor.js joincheck.html joincheck.js
var assets embed.FS
var static = map[string]string{"/favicon.png": "favicon.png", "/": "index.html", "/app.css": "app.css", "/app.js": "app.js", "/workspace.js": "workspace.js", "/routes.js": "routes.js", "/console_tools.js": "console_tools.js", "/rank_editor.js": "rank_editor.js", "/monitor.js": "monitor.js"}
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
	build := serverBuild{str(mods["minecraft"]["version"]), str(loader["name"]), str(loader["version"])}
	name := motdName(props["motd"])
	if name == "" {
		name = p.control.Status().PublicName
	}
	identity := build.identity(name)
	b, e := json.Marshal(object{"identity": identity, "mods": mods, "exported": time.Now().Format(time.RFC3339), "entryTitle": settings.Title, "entries": publicEntries})
	if e != nil {
		return nil, "", e
	}
	page, e := assets.ReadFile("joincheck.html")
	if e != nil {
		return nil, "", e
	}
	script, e := assets.ReadFile("joincheck.js")
	if e != nil {
		return nil, "", e
	}
	return bytes.Replace(bytes.Replace(page, []byte("/* JOINCHECK_SCRIPT */"), script, 1), []byte("<!-- SERVER_MODS -->"), b, 1), identity.checkFilename(), nil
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
	var build serverBuild
	if p.serverEdition() == "java" {
		build = p.configuredBuild()
	}
	if build.minecraft == "" && g.Online {
		build.minecraft = g.Version
	}
	compat := p.compatibilityFor(config, build)
	if g.Online || compat.Edition == "bedrock" {
		compat.Capabilities.Players = g.PlayersKnown
	}
	managed := g.Managed
	if active && !managed && compat.Capabilities.Worlds {
		compat.WorldReason = "当前存档正由未接管的进程占用"
		compat.Capabilities.Worlds, compat.Capabilities.Restore = false, false
	}
	game := object{"managed": managed, "online": g.Online, "names": g.Names, "offlineLogin": strings.EqualFold(props["online-mode"], "false")}
	var reading worldReading
	if g.Online {
		if compat.Capabilities.Players {
			game["count"], game["limit"] = g.Count, g.Limit
		}
		if g.Version != "" {
			game["version"] = g.Version
		}
		if compat.Edition == "java" {
			reading = p.readWorld(name, 0)
			if at, players, names := p.freshNetwork(); at != 0 && compat.Capabilities.Players {
				game["network"], game["count"], game["names"] = players, len(players), names
			}
		}
	}
	var rss *float64
	if active {
		rss = p.resident(folder)
	}
	game["processActive"], game["performance"] = active, object{"tps": reading.TPS, "mspt": reading.MSPT, "rssMiB": rss}
	world["heap"] = nil
	if compat.Capabilities.Startup {
		if b, e := os.ReadFile(filepath.Join(p.game, "user_jvm_args.txt")); e == nil {
			if h, _, e := heapFile(string(b), nil); e == nil {
				world["heap"] = h
			}
		}
	}
	world["hostMiB"], world["rules"], world["busy"], world["progress"] = p.hostMiB, reading.Rules, p.busy(), p.getProgress()
	logData, e := logUpdate(p.logPath(), q.Get("cursor"))
	if e != nil {
		return nil, e
	}
	identity := build.identity(serverName)
	if compat.Edition != "java" {
		identity.Name = serverName
		if identity.Name == "" {
			identity.Name = filepath.Base(p.game)
		}
		if compat.Edition == "bedrock" {
			identity.Software = "Minecraft Bedrock"
		} else {
			identity.Software = "自定义服务端"
		}
		if local, ok := p.control.(*localGame); ok && local.software != "" {
			identity.Software = local.software
		}
		if compat.Edition == "bedrock" && g.Version != "" {
			identity.Software += " · " + g.Version
		}
	}
	state := object{"compatibility": compat, "identity": identity, "world": world, "game": game, "log": logData, "maintenance": p.plan.snapshot()}
	if includeAccess {
		state["ops"] = ops
		state["ranks"] = rankSnapshot{Members: []rankMember{}, Catalog: map[string][]string{}, Profiles: map[string]string{}}
		if compat.Edition == "java" {
			state["ranks"] = p.rankState(name, g.Online, ops)
		}
	}
	if slices.Equal(q["disconnects"], []string{"1"}) {
		v, _ := p.recentDisconnects(time.Now().UnixMilli())
		state["disconnects"] = v
	}
	if slices.Equal(q["backups"], []string{"1"}) {
		if compat.Capabilities.Worlds {
			v, _ := p.pointsList()
			state["backups"] = v
		}
		state["emptyBackup"] = p.backupPlan.snapshot()
		state["chunky"] = p.chunkyState(name, g.Online)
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
	case "start-server", "stop-server", "restart-server":
		return queue("服务器操作已受理", func() error { return p.power(name, action) })
	case "schedule-empty-restart":
		return 202, "已安排一次空服维护", p.schedule(ctx, name, &p.plan)
	case "schedule-empty-backup":
		return 202, "已安排一次空服备份", p.schedule(ctx, name, &p.backupPlan)
	case "cancel-empty-backup":
		return 200, "空服备份已取消", p.backupPlan.cancel(str(b["id"]))
	case "start-chunky", "cancel-chunky":
		return 200, "游戏服已确认预生成计划", p.changeChunky(b)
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
		updates, e := distances(b)
		if e != nil {
			return 0, "", e
		}
		var heap *heapConfig
		offline := false
		msg := "已开始保存并重启当前存档"
		if action == "save-startup" {
			heap, e = p.checkedHeap(b["heap"])
			if e != nil {
				return 0, "", e
			}
			offline = b["fromOffline"] == true
			msg = "已开始应用启动设置"
		}
		return queue(msg, func() error { return p.restartSettings(name, updates, heap, offline) })
	case "new-world":
		return queue("已开始切换存档", func() error { return p.newWorld(name, retireWorld) })
	case "backup-world":
		return queue("已开始备份当前存档", func() error { return p.backup(name) })
	case "restore-world":
		id := str(b["point"])
		if _, e := p.pointPath(id); e != nil {
			return 0, "", e
		}
		on, ok := b["wasOnline"].(bool)
		if !ok {
			return 0, "", invalid("请刷新后确认开服状态")
		}
		return queue("正在校验所选恢复点", func() error { return p.restore(name, id, on) })
	default:
		cmd, e := consoleCommand(b)
		if e != nil {
			return 0, "", e
		}
		if !p.claim() {
			return 0, "", errors.New("正在执行存档操作，请稍后发送命令")
		}
		defer p.release()
		return 200, "已发送 /" + cmd, p.control.Send(cmd)
	}
}

var stampNumber = regexp.MustCompile(`^[0-9]{1,13}$`)

func (p *panel) httpHandler(lifetime context.Context) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Server", "mc-panel-go")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
		send := func(code int, mime string, b []byte) {
			if strings.HasPrefix(mime, "text/") || mime == "application/json" {
				mime += "; charset=utf-8"
			}
			h.Set("Content-Type", mime)
			h.Set("Content-Length", strconv.Itoa(len(b)))
			w.WriteHeader(code)
			_, _ = w.Write(b)
		}
		respond := func(code int, v any) {
			b, e := json.Marshal(v)
			if e != nil {
				send(503, "application/json", []byte(`{"error":"无法编码响应"}`))
				return
			}
			send(code, "application/json", b)
		}
		fail := func(code int, s string) { respond(code, object{"error": s}) }
		port := strconv.Itoa(p.port)
		if r.Host != "127.0.0.1:"+port && r.Host != "localhost:"+port {
			fail(403, "仅允许本机访问")
			return
		}
		path := r.URL.Path
		switch r.Method {
		case http.MethodPost:
			if r.Header.Get("Origin") != "http://"+r.Host {
				fail(403, "仅允许本机面板发起操作")
				return
			}
			if (path != "/api/action" && path != "/api/probe" && path != "/api/routes") || r.URL.RawQuery != "" {
				fail(404, "接口不存在")
				return
			}
			kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if kind != "application/json" {
				fail(415, "需要 JSON 请求")
				return
			}
			if r.ContentLength <= 0 || r.ContentLength > 16384 {
				fail(400, "请求大小无效")
				return
			}
			raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
			var b object
			if e != nil || decode(raw, &b) != nil || b == nil {
				fail(400, "需要 JSON 对象")
				return
			}
			if path == "/api/probe" {
				if !p.compatibility().Capabilities.RoutesProbe {
					fail(400, "此实例未提供 Java 状态协议")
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
		if asset, ok := static[path]; ok {
			b, e := assets.ReadFile(asset)
			if e != nil {
				fail(503, e.Error())
				return
			}
			kind := "text/javascript"
			switch filepath.Ext(asset) {
			case ".png":
				kind = "image/png"
			case ".html":
				kind = "text/html"
			case ".css":
				kind = "text/css"
			}
			send(200, kind, b)
			return
		}
		if path == "/api/binding" {
			respond(200, object{"game": p.game, "database": p.database, "backups": p.pointDir(), "gamePort": p.gamePort, "pid": os.Getpid(), "canQuit": !p.busy() && !p.plan.pending() && !p.backupPlan.pending()})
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
	game := flag.String("game", ".", "服务端根目录")
	database := flag.String("db", "", "性能数据库，默认保存在服务端的 .mc-panel 内")
	backups := flag.String("backups", "", "存档恢复点目录")
	launchConfig := flag.String("launch-config", "", "优先使用的启动 JSON，默认读取 .mc-panel/launch.json")
	setup := flag.Bool("setup", false, "识别启动入口，必要时选择并保存，然后退出")
	check := flag.Bool("check-game", false, "校验服务端目录后退出")
	openPage := flag.Bool("open", false, "就绪后在本机浏览器打开面板")
	flag.Parse()
	if *port < 0 || *port > 65535 || flag.NArg() != 0 {
		return errors.New("用法：mc-panel -game 服务端目录 [-port 8765]")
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
	if *check || *setup {
		fmt.Printf("已识别服务端 %s（%s）\n", dir, control.address)
		return nil
	}
	if *database == "" {
		*database = filepath.Join(dir, ".mc-panel", "performance.sqlite3")
	}
	dbPath, e := filepath.Abs(*database)
	if e != nil {
		return e
	}
	listener, e := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if e != nil {
		return e
	}
	defer listener.Close()
	panelLock, e := lockPanelDirectory(dir)
	if e != nil {
		return e
	}
	defer panelLock.Close()
	if e := os.MkdirAll(filepath.Dir(dbPath), 0700); e != nil {
		return wrap("无法创建面板数据目录", e)
	}
	db, e := openHistory(dbPath)
	if e != nil {
		return e
	}
	defer db.Close()
	p := newPanel(dir, db, listener.Addr().(*net.TCPAddr).Port, control)
	p.database = dbPath
	p.backupDir = filepath.Join(dir, ".mc-panel", "存档恢复点")
	_, p.gamePort, _ = net.SplitHostPort(control.address)
	if *backups != "" {
		p.backupDir, e = filepath.Abs(*backups)
		if e != nil {
			return e
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	server := &http.Server{Handler: p.httpHandler(ctx), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	collector := make(chan struct{})
	go func() { defer close(collector); p.collect(ctx) }()
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	address := "http://" + listener.Addr().String()
	fmt.Println(address)
	if *openPage {
		go openBrowser(address)
	}
	select {
	case <-ctx.Done():
	case e = <-finished:
		stop()
		if !errors.Is(e, http.ErrServerClosed) {
			return e
		}
	}
	if err := server.Shutdown(context.Background()); err != nil {
		return err
	}
	<-collector
	// 已受理的存档任务要先收尾，退出面板不能中断目录交换或写入。
	p.operation <- struct{}{}
	return nil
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
