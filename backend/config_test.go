package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func configFixture(t *testing.T) (*panel, *fixtureGame, *os.Root) {
	t.Helper()
	p, g := testPanel(t)
	root, err := configRoot(p.game)
	must(t, err)
	t.Cleanup(func() { root.Close() })
	return p, g, root
}

func TestConfigPropertiesPreserveLinesAndBackup(t *testing.T) {
	p, _, root := configFixture(t)
	const original = "# 服务端注释\\\r\n  motd :  原服\\: 欢迎\\\r\n   玩家\r\n! 其他\r\n" +
		"custom\\ key\t= raw\\\\path\\n行\r\nlevel-name=world\r\nmax-players=12\r\nmax-players=18\r\nrcon.password=TEST_SENTINEL"
	path := filepath.Join(p.game, "server.properties")
	put(t, path, original)
	view, err := p.configProperties(root, nil)
	must(t, err)
	values := view["values"].(map[string]string)
	if values["motd"] != "原服: 欢迎玩家" || values["custom key"] != "raw\\path\n行" || values["max-players"] != "18" ||
		strings.Contains(encode(t, view), "TEST_SENTINEL") || !reflect.DeepEqual(view["writeOnly"], []string{"rcon.password"}) {
		t.Fatal("属性解析或敏感字段遮蔽失败")
	}
	change := object{"revision": view["revision"], "changes": object{"motd": " 星海🌟:\n新世界\\末尾", "max-players": "22"}}
	saved, err := p.configProperties(root, change)
	must(t, err)
	raw := read(t, path)
	expected := strings.Replace(strings.Replace(original, "原服\\: 欢迎\\\r\n   玩家", "\\ 星海🌟\\:\\n新世界\\\\末尾", 1), "max-players=18", "max-players=22", 1)
	backup := filepath.Join(p.game, ".mc-panel", "server.properties.bak")
	if raw != expected || read(t, backup) != original || saved["values"].(map[string]string)["motd"] != " 星海🌟:\n新世界\\末尾" {
		t.Fatal("属性只应替换修改过的逻辑行并备份原始字节")
	}
	if _, err = p.configProperties(root, change); !errors.Is(err, errConfigChanged) {
		t.Fatal("旧版本应冲突", err)
	}
	for key, value := range map[string]string{"level-name": "bad", "level-seed": "2", "server-port": "65536", "view-distance": "33", "new-key": "x", "online-mode": "oops"} {
		if _, err = p.configProperties(root, object{"revision": saved["revision"], "changes": object{key: value}}); err == nil || read(t, path) != expected {
			t.Fatalf("违规属性 %s 被写入", key)
		}
	}
	_, err = p.configProperties(root, object{"revision": saved["revision"], "changes": object{"rcon.password": "NEW_SENTINEL"}})
	must(t, err)
	view, err = p.configProperties(root, nil)
	must(t, err)
	if strings.Contains(encode(t, view), "NEW_SENTINEL") || read(t, backup) != expected {
		t.Fatal("敏感值回显或上一版副本未更新")
	}
}

func TestConfigPropertiesLegacyEncodings(t *testing.T) {
	cases := []struct{ source, expected string }{
		{"#plain\nmotd=\\u65E7\\u670D\nlevel-name=world\n", "#plain\nmotd=\\u4E2D\\uD83C\\uDF1F\\n\\\\\\u00E9\nlevel-name=world\n"},
		{"#caf\xe9\rmotd: ancien\rlevel-name=world\r", "#caf\xe9\rmotd: \\u4E2D\\uD83C\\uDF1F\\n\\\\\xe9\rlevel-name=world\r"},
	}
	for _, tc := range cases {
		doc := parsePropertyFile([]byte(tc.source))
		raw, err := doc.patch(map[string]string{"motd": "中🌟\n\\é"}, nil)
		must(t, err)
		if string(raw) != tc.expected || parsePropertyFile(raw).values["motd"] != "中🌟\n\\é" {
			t.Fatalf("%q", raw)
		}
	}
	doc := parsePropertyFile([]byte("whitespace \t =  value\nkeyonly\nempty=\ncustom\\:name = hi\n!comment\\\nlast=OK"))
	raw, err := doc.patch(map[string]string{"keyonly": "x", "custom:name": "two"}, nil)
	must(t, err)
	if string(raw) != "whitespace \t =  value\nkeyonly=x\nempty=\ncustom\\:name = two\n!comment\\\nlast=OK" {
		t.Fatal(string(raw))
	}
}

func TestConfigPathAndHTTPGuards(t *testing.T) {
	p, _, root := configFixture(t)
	if _, err := readConfigFile(root, "../outside"); err == nil {
		t.Fatal("路径穿越")
	}
	for _, c := range []struct {
		host, origin string
		code         int
	}{
		{"external.invalid:8765", "http://external.invalid:8765", 403},
		{"127.0.0.1:8765", "https://external.invalid", 403},
		{"127.0.0.1:8765", "http://127.0.0.1:8765", 409},
	} {
		req := httptest.NewRequest("POST", "http://"+c.host+"/api/config/properties", strings.NewReader("{}"))
		req.Header.Set("Origin", c.origin)
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		p.httpHandler(context.Background()).ServeHTTP(res, req)
		if res.Code != c.code {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	outside := filepath.Join(t.TempDir(), "external")
	put(t, outside, "must stay private")
	path := filepath.Join(p.game, "whitelist.json")
	if err := os.Symlink(outside, path); err != nil {
		t.Skip("本机不允许建立符号链接")
	}
	if _, _, err := loadGameList(root, "whitelist.json"); err == nil {
		t.Fatal("链接被读取")
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(p.game, ".mc-panel")); err != nil {
		t.Fatal(err)
	}
	if err := p.properties(map[string]string{"difficulty": "normal"}); err == nil || read(t, outside) != "must stay private" {
		t.Fatal("副本目录可逃逸", err)
	}
	p.control = &localGame{edition: "bedrock"}
	req := httptest.NewRequest("GET", "http://127.0.0.1:8765/api/config/lists", nil)
	res := httptest.NewRecorder()
	p.httpHandler(context.Background()).ServeHTTP(res, req)
	if res.Code != 400 {
		t.Fatal("Bedrock 接受 Java 名单请求", res.Code)
	}
}

// net.minecraft.core.UUIDUtil.createOfflinePlayerUUID + java.util.UUID.nameUUIDFromBytes。
func TestConfigOfflineUUIDAndMojang(t *testing.T) {
	for name, known := range map[string]string{"Steve": "5627dd98-e6be-3c21-b8a8-e92344183641", "Alex": "36532b5e-c442-3dbb-a24c-c7e55d0f979a", "Notch": "b50ad385-829d-3141-a216-7e7d7539ba7f"} {
		if got := offlineUUID(name); got != known {
			t.Fatal(name, got)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != panelUserAgent() {
			t.Error("对外 UA", r.UserAgent())
		}
		if r.URL.Path != "/profile/steve" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("{\"name\":\"Steve\",\"id\":\"8667ba71b85a4004af54457a9734eed7\"}"))
	}))
	defer server.Close()
	name, id, err := lookupMojang(t.Context(), server.Client(), server.URL+"/profile/", "steve")
	must(t, err)
	if name != "Steve" || id != "8667ba71-b85a-4004-af54-457a9734eed7" {
		t.Fatal(name, id)
	}
	if _, _, err := lookupMojang(t.Context(), server.Client(), server.URL+"/profile/", "Absent"); err == nil || !strings.Contains(err.Error(), "开服后再添加") {
		t.Fatal(err)
	}
}

func TestConfigListsOfflineAndOnline(t *testing.T) {
	p, g, root := configFixture(t)
	props := filepath.Join(p.game, "server.properties")
	put(t, props, read(t, props)+"online-mode=false\nop-permission-level=3\n")
	const known = "8667ba71-b85a-4004-af54-457a9734eed7"
	put(t, filepath.Join(p.game, "usercache.json"), "[{\"name\":\"Steve\",\"uuid\":\""+known+"\"}]")
	edit := func(list, action, target string, extra object) (object, error) {
		t.Helper()
		_, raw, err := loadGameList(root, list+".json")
		must(t, err)
		body := object{"list": list, "action": action, "target": target, "running": g.online, "revision": configRevision(raw)}
		for k, v := range extra {
			body[k] = v
		}
		return p.configLists(t.Context(), root, body)
	}
	_, err := edit("whitelist", "add", "steve", nil)
	must(t, err)
	rows, raw, err := loadGameList(root, "whitelist.json")
	must(t, err)
	if len(rows) != 1 || str(rows[0]["name"]) != "Steve" || rows[0]["uuid"] != known {
		t.Fatal("没有优先使用缓存", rows)
	}
	if _, err = edit("whitelist", "remove", "Steve", object{"revision": "stale"}); !errors.Is(err, errConfigChanged) {
		t.Fatal(err)
	}
	_, err = edit("ops", "add", "Alex", nil)
	must(t, err)
	rows, _, err = loadGameList(root, "ops.json")
	must(t, err)
	if rows[0]["level"] != json.Number("3") || rows[0]["bypassesPlayerLimit"] != false || rows[0]["uuid"] != offlineUUID("Alex") {
		t.Fatal(rows)
	}
	expiry := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	_, err = edit("banned-ips", "add", "2001:0db8::1", object{"reason": "测试", "expires": expiry.Format(time.RFC3339)})
	must(t, err)
	rows, _, err = loadGameList(root, "banned-ips.json")
	must(t, err)
	end, err := time.Parse(javaBanTime, str(rows[0]["expires"]))
	must(t, err)
	if !end.Equal(expiry) || rows[0]["reason"] != "测试" || rows[0]["ip"] != "2001:db8::1" {
		t.Fatal(rows)
	}
	_, err = edit("banned-players", "add", "Notch", nil)
	must(t, err)
	rows, _, err = loadGameList(root, "banned-players.json")
	must(t, err)
	if rows[0]["expires"] != "forever" || rows[0]["uuid"] != offlineUUID("Notch") {
		t.Fatal(rows)
	}
	_, err = edit("banned-players", "remove", "Notch", nil)
	must(t, err)
	if _, err = edit("banned-ips", "add", "localhost", nil); err == nil {
		t.Fatal("接受了非 IP")
	}
	if _, err = edit("ops", "add", "@a", nil); err == nil {
		t.Fatal("接受了选择器")
	}
	// 运行中只交给游戏写名单。回执延迟到请求取消时，原文件必须保持不变。
	g.online = true
	ctx, cancel := context.WithCancel(t.Context())
	g.onSend = func(command string) error {
		if command != "whitelist remove Steve" {
			t.Fatal(command)
		}
		cancel()
		return nil
	}
	if _, err = p.configLists(ctx, root, object{"list": "whitelist", "action": "remove", "target": "Steve", "running": true, "revision": configRevision(raw)}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(p.game, "whitelist.json")); !bytes.Equal([]byte(got), raw) {
		t.Fatal("在线直接改写了文件")
	}
	g.onSend = func(cmd string) error {
		want := "whitelist remove Steve"
		if cmd != want {
			t.Fatal(cmd)
		}
		return os.WriteFile(filepath.Join(p.game, "whitelist.json"), []byte("[]"), 0600)
	}
	result, err := edit("whitelist", "remove", "Steve", nil)
	must(t, err)
	if len(result["entries"].([]object)) != 0 || len(g.sent) != 2 {
		t.Fatal(result, g.sent)
	}
}

func TestConfigEndpointFollowsNextLaunch(t *testing.T) {
	p, _, _ := configFixture(t)
	g := &localGame{root: p.game, edition: "java", address: "127.0.0.1:25565", query: true}
	p.control = g
	path := filepath.Join(p.game, "server.properties")
	put(t, path, "server-port=25581\nserver-ip=127.0.0.1\nenable-status=false\n")
	if p.runtimeGamePort() != "25565" {
		t.Fatal("热改了正在运行的端口")
	}
	must(t, g.loadConfiguredEndpoint())
	if p.runtimeGamePort() != "25581" || g.endpoint().query {
		t.Fatal(g.endpoint())
	}
}

// BDS 官方格式和取值：https://learn.microsoft.com/minecraft/creator/documents/bedrockserver/server-properties
func TestConfigBedrockExistingProperties(t *testing.T) {
	p, _, root := configFixture(t)
	g := &localGame{root: p.game, edition: "bedrock", address: "127.0.0.1:19132"}
	p.control = g
	const before = "\uFEFF# Bedrock\r\n server-name = 小岛\\n原文\r\n# other=not a key\r\nmax-players=10\r\ntick-distance=4\r\nview-distance=32\r\ngamemode=survival\r\nserver-port=19132\r\nlevel-name=Bedrock level\r\nunknown=\\u661F\\\r\nfuture=value=two"
	path := filepath.Join(p.game, "server.properties")
	put(t, path, before)
	if !p.compatibility().Capabilities.Properties {
		t.Fatal("基岩版文件未开放属性路由")
	}
	route := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "http://127.0.0.1:8765"+target, nil)
		rec := httptest.NewRecorder()
		p.httpHandler(t.Context()).ServeHTTP(rec, req)
		return rec
	}
	if rec := route("/api/config/properties"); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if rec := route("/api/config/lists"); rec.Code != 400 {
		t.Fatal("仍可访问 Java 名单")
	}
	view, err := p.configProperties(root, nil)
	must(t, err)
	values := view["values"].(map[string]string)
	if view["edition"] != "bedrock" || len(values) != 9 || values["server-name"] != "小岛\\n原文" || values["unknown"] != "\\u661F\\" || values["future"] != "value=two" {
		t.Fatal("INI 被当作 Java 属性或注入默认值", values)
	}
	for k, v := range map[string]string{"server-name": "bad;name", "view-distance": "4", "tick-distance": "13", "max-players": "0", "gamemode": "spectator", "unknown": "line\nbreak", "server-port": "70000", "level-name": "other", "motd": "java"} {
		if _, err := p.configProperties(root, object{"revision": view["revision"], "changes": object{k: v}}); err == nil {
			t.Fatal("错误接受基岩版配置", k)
		}
	}
	saved, err := p.configProperties(root, object{"revision": view["revision"], "changes": object{"server-name": "朋友\\服☀", "tick-distance": "11", "view-distance": "42", "server-port": "19203"}})
	must(t, err)
	want := strings.NewReplacer("小岛\\n原文", "朋友\\服☀", "tick-distance=4", "tick-distance=11", "view-distance=32", "view-distance=42", "server-port=19132", "server-port=19203").Replace(before)
	if read(t, path) != want || read(t, filepath.Join(p.game, ".mc-panel", "server.properties.bak")) != before || saved["values"].(map[string]string)["server-name"] != "朋友\\服☀" {
		t.Fatal("基岩版原文或备份不符")
	}
	must(t, g.loadConfiguredEndpoint())
	if g.endpoint().address != "127.0.0.1:19203" {
		t.Fatal("重启探测使用了旧端口", g.endpoint())
	}
	g.edition = "custom"
	if p.compatibility().Capabilities.Properties || route("/api/config/properties").Code != 400 {
		t.Fatal("自定义程序获得了 Minecraft 默认键")
	}
}

func TestModerationWorksWhileBackupIsRunning(t *testing.T) {
	p, g, root := configFixture(t)
	if !p.claim() {
		t.Fatal("无法占用操作槽")
	}
	defer p.release()
	ban := object{"list": "banned-players", "action": "add", "target": "Alex", "running": false, "revision": configRevision(nil)}
	if _, err := p.configLists(t.Context(), root, ban); !errors.Is(err, errPanelBusy) {
		t.Fatal("停服改文件仍须排队", err)
	}
	g.online = true
	g.onSend = func(command string) error {
		if command == "ban Alex" {
			return os.WriteFile(filepath.Join(p.game, "banned-players.json"), []byte(`[{"name":"Alex"}]`), 0600)
		}
		return nil
	}
	ban["running"] = true
	_, err := p.configLists(t.Context(), root, ban)
	must(t, err)
	for command, allowed := range map[string]bool{"kick Alex": true, "say hi": true, "stop": false, "minecraft:save-on": false, "execute as @p run stop": false} {
		_, _, err := p.action(t.Context(), object{"action": "command", "command": command})
		if (err == nil) != allowed {
			t.Error(command, err)
		}
	}
	if len(g.sent) != 3 {
		t.Fatal(g.sent)
	}
}

func TestTimedBanWhileRunningIsLiftedByPanel(t *testing.T) {
	p, g, root := configFixture(t)
	file := filepath.Join(p.game, "banned-players.json")
	const banned = `[{"name":"Alex","created":"2026-12-22 10:00:00 +0900","expires":"forever"}]`
	g.online = true
	g.onSend = func(command string) error {
		switch command {
		case "ban Alex 捣乱":
			return os.WriteFile(file, []byte(banned), 0600)
		case "pardon Alex":
			return os.WriteFile(file, []byte("[]"), 0600)
		}
		return nil
	}
	end := time.Now().Add(72 * time.Hour).Truncate(time.Second)
	ban := func() {
		t.Helper()
		raw, err := os.ReadFile(file)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		view, err := p.configLists(t.Context(), root, object{"list": "banned-players", "action": "add", "target": "Alex", "reason": "捣乱", "expires": end.Format(time.RFC3339), "running": true, "revision": configRevision(raw)})
		must(t, err)
		shown, err := time.Parse(javaBanTime, str(view["entries"].([]object)[0]["expires"]))
		if err != nil || !shown.Equal(end) {
			t.Fatal(view, err)
		}
	}
	ban()
	ctx := context.Background()
	must(t, p.liftExpiredBans(ctx, end.Add(-time.Second)))
	if len(g.sent) != 1 {
		t.Fatal("提前解封", g.sent)
	}
	must(t, p.liftExpiredBans(ctx, end))
	must(t, p.liftExpiredBans(ctx, end.Add(15*time.Second)))
	if len(g.sent) != 2 || g.sent[1] != "pardon Alex" {
		t.Fatal(g.sent)
	}
	// 到期时服务端停着，直接改名单。
	ban()
	g.online = false
	must(t, p.liftExpiredBans(ctx, end))
	if text := strings.TrimSpace(read(t, file)); text != "[]" {
		t.Fatal(text)
	}
	// 中途解封又被永久封禁的，不能按旧记录放出来。
	g.online = true
	ban()
	put(t, file, strings.Replace(banned, "10:00:00", "11:00:00", 1))
	sent := len(g.sent)
	must(t, p.liftExpiredBans(ctx, end))
	if len(g.sent) != sent || !strings.Contains(read(t, file), "11:00:00") {
		t.Fatal(g.sent)
	}
}
