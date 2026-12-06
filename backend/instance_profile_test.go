package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestInstanceChoosesEntryAndPreservesExplicitlyEmptyPack(t *testing.T) {
	root := filepath.Join(t.TempDir(), "misleading-pack-9.9")
	put(t, filepath.Join(root, "a.jar"), "")
	put(t, filepath.Join(root, "b.jar"), "")
	put(t, filepath.Join(root, "server.properties"), "motd=§a海岛 | Minecraft 1.20.4\n")
	put(t, filepath.Join(root, "manifest.json"), `{"manifestType":"minecraftModpack","name":"群岛","version":"2.1","minecraft":{"version":"1.20.4"}}`)
	p, err := inspectInstance(root)
	must(t, err)
	if p.Confirmed || p.Entry != "" || !slices.Equal(p.Entries, []string{"a.jar", "b.jar"}) || p.Name != "海岛" || p.PackName != "群岛" || p.PackVersion != "2.1" {
		t.Fatal(p)
	}
	p.Name, p.Entry, p.PackName, p.PackVersion = "手填服名", "b.jar", "", ""
	g, err := prepareInstance(p)
	must(t, err)
	if g.entry != "b.jar" || !slices.Contains(g.args, filepath.Join(p.Dir, "b.jar")) || exists(filepath.Join(root, ".mc-panel")) {
		t.Fatal(g.entry, g.args)
	}
	must(t, saveInstanceProfile(p))
	moved := filepath.Join(filepath.Dir(root), "moved")
	must(t, os.Rename(root, moved))
	again, err := inspectInstance(moved)
	must(t, err)
	if !again.Confirmed || again.Entry != "b.jar" || again.Dir == p.Dir || again.Name != "手填服名" || again.PackName != "" || again.PackVersion != "" {
		t.Fatal(again)
	}
	control, err := bindGameConfig(again.Dir, "")
	must(t, err)
	if control.entry != "b.jar" {
		t.Fatal("监管器未使用已确认的入口", control.entry)
	}
	must(t, os.Remove(filepath.Join(moved, "b.jar")))
	again, err = inspectInstance(moved)
	must(t, err)
	if again.Confirmed || again.Entry != "a.jar" || again.Name != p.Name || again.PackName != "" {
		t.Fatal(again)
	}
	if _, err = bindGame(again.Dir); err == nil {
		t.Fatal("已删除的入口未经确认自动切到了另一份 JAR")
	}
}

func TestInstanceKeepsCustomLaunchAndIgnoresPostedChoices(t *testing.T) {
	root := t.TempDir()
	exe, err := os.Executable()
	must(t, err)
	path := filepath.Join(root, ".mc-panel", "launch.json")
	conf := encode(t, launchConfig{Edition: "custom", Command: []string{exe, "--flag", "two words"}, StopCommand: "leave now"})
	put(t, path, conf)
	put(t, filepath.Join(root, "different.jar"), "")
	p, err := inspectInstance(root)
	must(t, err)
	if p.Entry != configuredLaunchEntry || !slices.Contains(p.Entries, "different.jar") {
		t.Fatal(p)
	}
	g, err := prepareInstance(p)
	must(t, err)
	if !slices.Equal(g.args, []string{exe, "--flag", "two words"}) || g.stopCommand != "leave now" {
		t.Fatal(g.entry, g.args)
	}
	p.Entry = "different.jar"
	must(t, saveInstanceProfile(p))
	g, err = bindGame(p.Dir)
	must(t, err)
	if g.entry != "different.jar" || g.edition != "java" || g.stopCommand != "stop" || read(t, path) != conf {
		t.Fatal(g.entry, g.edition, g.stopCommand)
	}
	g, err = bindGameConfig(p.Dir, path)
	must(t, err)
	if g.edition != "custom" || g.stopCommand != "leave now" {
		t.Fatal("显式 CLI 配置未优先")
	}
	p.Entry = configuredLaunchEntry
	must(t, saveInstanceProfile(p))
	g, err = bindGameConfig(p.Dir, "")
	must(t, err)
	if !slices.Equal(g.args, []string{exe, "--flag", "two words"}) {
		t.Fatal(g.args)
	}
	stored := read(t, filepath.Join(root, ".mc-panel", "profile.json"))
	for _, entry := range []string{"", "../external.sh", exe, "not-a-command"} {
		p.Entry = entry
		p.Entries = []string{entry}
		if _, err := prepareInstance(p); err == nil {
			t.Fatal(entry)
		}
		if err := saveInstanceProfile(p); err == nil {
			t.Fatal("保存了伪造的选择", entry)
		}
	}
	if read(t, filepath.Join(root, ".mc-panel", "profile.json")) != stored {
		t.Fatal("失败的选择修改了实例资料")
	}
}

func TestInstanceRemembersExplicitExternalLaunch(t *testing.T) {
	root := t.TempDir()
	exe, err := os.Executable()
	must(t, err)
	configDir := t.TempDir()
	external := filepath.Join(configDir, "one.json")
	other := filepath.Join(configDir, "two.json")
	for _, path := range []string{external, other} {
		put(t, path, encode(t, launchConfig{Edition: "custom", Command: []string{exe, filepath.Base(path), "two words"}, StopCommand: "leave"}))
	}
	p, err := inspectInstanceWithConfig(root, external)
	must(t, err)
	if p.Confirmed || p.Entry != configuredLaunchEntry || !slices.Equal(p.Entries, []string{configuredLaunchEntry}) || p.LaunchConfig != external {
		t.Fatal(p)
	}
	if data := encode(t, p); strings.Contains(data, "launchConfig") || strings.Contains(data, filepath.Base(external)) {
		t.Fatal("浏览器可见外部配置路径", data)
	}
	var posted instanceProfile
	must(t, json.Unmarshal([]byte(encode(t, object{"launchConfig": other})), &posted))
	if posted.LaunchConfig != "" {
		t.Fatal("浏览器可写外部配置路径", posted)
	}
	g, err := prepareInstance(p)
	must(t, err)
	if !slices.Equal(g.args, []string{exe, "one.json", "two words"}) || g.stopCommand != "leave" || exists(filepath.Join(root, ".mc-panel")) {
		t.Fatal(g.args, g.stopCommand)
	}
	must(t, saveInstanceProfile(p))
	otherRoot := t.TempDir()
	put(t, filepath.Join(otherRoot, "other.jar"), "")
	otherProfile, err := inspectInstance(otherRoot)
	must(t, err)
	must(t, saveInstanceProfile(otherProfile))
	for _, override := range []string{"", external} {
		reopened, err := inspectInstanceWithConfig(root, override)
		must(t, err)
		if !reopened.Confirmed || reopened.Entry != configuredLaunchEntry || reopened.LaunchConfig != external {
			t.Fatal(reopened)
		}
	}
	g, err = bindGame(root)
	must(t, err)
	if g.configPath != external || !slices.Contains(g.args, "one.json") {
		t.Fatal(g.args, g.configPath)
	}
	p, err = inspectInstanceWithConfig(root, other)
	must(t, err)
	if p.Confirmed || p.Entry != configuredLaunchEntry || p.LaunchConfig != other {
		t.Fatal(p)
	}
	g, err = bindGameConfig(root, other)
	must(t, err)
	if !slices.Contains(g.args, "two.json") {
		t.Fatal(g.args)
	}
	put(t, filepath.Join(root, "ordinary.jar"), "")
	p.Entry = "ordinary.jar"
	must(t, saveInstanceProfile(p))
	g, err = bindGame(root)
	must(t, err)
	if g.configPath != "" || g.entry != "ordinary.jar" || g.stopCommand != "stop" || strings.Contains(read(t, filepath.Join(root, ".mc-panel", "profile.json")), "launchConfig") {
		t.Fatal(g.entry, g.configPath, g.args)
	}
	p, err = inspectInstanceWithConfig(root, external)
	must(t, err)
	if p.Confirmed || p.Entry != configuredLaunchEntry || !slices.Contains(p.Entries, "ordinary.jar") {
		t.Fatal(p)
	}
	must(t, saveInstanceProfile(p))
	must(t, os.Remove(external))
	p, err = inspectInstance(root)
	must(t, err)
	if p.Confirmed || p.Entry != "ordinary.jar" || p.LaunchConfig != "" {
		t.Fatal(p)
	}
	if _, err := bindGame(root); err == nil {
		t.Fatal("已保存的外部配置消失后启动了其他入口")
	}
}

func TestInstanceAcceptsNestedEntryOnlyInsideServer(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "jars", "vanilla.jar"), "")
	put(t, filepath.Join(root, "server.properties"), "motd=测试服\n")
	p, err := inspectInstance(root)
	must(t, err)
	if p.Entries == nil || len(p.Entries) != 0 || p.Entry != "" || p.Name != "测试服" {
		t.Fatal(p)
	}
	if err = saveInstanceProfile(p); err == nil || exists(filepath.Join(root, ".mc-panel")) {
		t.Fatal("不可在入口为空时接入")
	}
	p.Entry = `.\jars\vanilla.jar`
	g, err := prepareInstance(p)
	must(t, err)
	if g.entry != "jars/vanilla.jar" || !slices.Contains(g.args, filepath.Join(p.Dir, "jars", "vanilla.jar")) {
		t.Fatal(g.entry, g.args)
	}
	must(t, saveInstanceProfile(p))
	p, err = inspectInstance(root)
	must(t, err)
	if !p.Confirmed || p.Entry != "jars/vanilla.jar" || !slices.Contains(p.Entries, p.Entry) {
		t.Fatal(p)
	}
	g, err = bindGame(root)
	must(t, err)
	panel := newPanel(g.root, nil, 0, g)
	if compat := panel.compatibility(); compat.Entry != p.Entry {
		t.Fatal(compat.Entry)
	}
	outside := t.TempDir()
	put(t, filepath.Join(outside, "game.jar"), "")
	invalidEntries := []string{"jars/../jars/vanilla.jar", outside, `C:\server\launch.jar`, "jars/missing.jar", "jars"}
	if os.Symlink(outside, filepath.Join(root, "outside")) == nil {
		invalidEntries = append(invalidEntries, "outside/game.jar")
		must(t, os.Symlink(filepath.Join(outside, "game.jar"), filepath.Join(root, "escape.jar")))
		invalidEntries = append(invalidEntries, "escape.jar")
		fresh, err := inspectInstance(root)
		must(t, err)
		if slices.Contains(fresh.Entries, "escape.jar") {
			t.Fatal(fresh.Entries)
		}
	}
	for _, entry := range invalidEntries {
		p.Entry = entry
		if _, err := prepareInstance(p); err == nil {
			t.Fatal("接受了无效入口", entry)
		}
	}
}

func TestInstanceDetectsNativeExecutableWithVendorSuffix(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("POSIX 可执行文件")
	}
	root := t.TempDir()
	name := "game.dedicated-linux-aarch64"
	path := filepath.Join(root, name)
	put(t, path, "#!/bin/sh\nexit 0\n")
	must(t, os.Chmod(path, 0700))
	put(t, filepath.Join(root, "notes.txt"), "使用说明")
	p, err := inspectInstance(root)
	must(t, err)
	if p.Entry != name || !slices.Equal(p.Entries, []string{name}) {
		t.Fatal(p)
	}
	g, err := prepareInstance(p)
	must(t, err)
	if g.edition != "custom" || !slices.Equal(g.args, []string{filepath.Join(p.Dir, name)}) {
		t.Fatal(g.edition, g.args)
	}
}

func TestInstanceMetadataSourcesIndependentlyFromServerName(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Not The Pack 2.6")
	put(t, filepath.Join(root, "server.jar"), "")
	put(t, filepath.Join(root, "manifest.json"), `{"name":"unrelated mod","version":"9"}`)
	check := func(name, version string) {
		t.Helper()
		p, err := inspectInstance(root)
		must(t, err)
		if p.Name != "" || p.PackName != name || p.PackVersion != version {
			t.Fatal(p)
		}
	}
	check("", "")
	toml := filepath.Join(root, "config", "ymktn", "ymktn-common.toml")
	put(t, toml, "[different]\r\nname='ignored'\r\n[modpack] # source\r\nname = \"Test # \\u2605\" # comment\r\nversion='3.2.1-beta'\r\n[different-again]\r\nversion='ignore'\r\n")
	check("Test # ★", "3.2.1-beta")
	modrinth := filepath.Join(root, "modrinth.index.json")
	put(t, modrinth, `{"game":"minecraft","formatVersion":1,"versionId":"5.0rc1","name":"Coast","dependencies":{"minecraft":"1.21.1"}}`)
	check("Coast", "5.0rc1")
	put(t, modrinth, `{"game":"minecraft","formatVersion":1,"name":"No fixed release","dependencies":{"minecraft":"1.21.1"}}`)
	check("No fixed release", "")
	put(t, filepath.Join(root, "manifest.json"), `{"manifestType":"minecraftModpack","name":"Curse release","version":"0.9","minecraft":{"version":"1.20.1"}}`)
	check("Curse release", "0.9")
}

func TestConfirmedIdentityInStateAndExport(t *testing.T) {
	p, _ := testPanel(t)
	put(t, filepath.Join(p.game, "server.properties"), "motd=Public MOTD\n")
	put(t, p.logPath(), " Mod List:\n  Minecraft 1.20.1 (minecraft)\n  Forge 47.3.0 (forge)\n[now] [Server thread/INFO] [net.minecraft.server.dedicated.DedicatedServer/]: Done (1.0s)!\n")
	p.instanceProfile = &instanceProfile{Name: "本地服", PackName: "素材 <包>", PackVersion: "v2.6", Confirmed: true}
	state, err := p.state(nil)
	must(t, err)
	display := state["identity"].(serverIdentity)
	if display.Name != "本地服" || display.PackName != "素材 <包>" || display.PackVersion != "v2.6" {
		t.Fatal(display)
	}
	content, filename, err := p.joinCheck()
	must(t, err)
	pattern := regexp.MustCompile(`<script id="baseline" type="application/json">([^<]+)</script>`)
	m := pattern.FindSubmatch(content)
	if len(m) != 2 {
		t.Fatal("找不到导出资料")
	}
	var payload struct{ Identity serverIdentity }
	must(t, json.Unmarshal(m[1], &payload))
	if payload.Identity != display || !strings.HasPrefix(filename, "本地服") {
		t.Fatal(payload.Identity, filename)
	}
}

func TestConfirmedScriptSurvivesSupervisorRebind(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("POSIX 标准输入脚本夹具")
	}
	for _, mode := range []string{"nested", "external"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("MC_PANEL_HOME", t.TempDir())
			root := t.TempDir()
			entry, override, stop := "bin/my launch.sh", "", "stop"
			scriptDir := root
			if mode == "external" {
				scriptDir = t.TempDir()
				override = filepath.Join(scriptDir, "config.json")
				stop = "leave"
				put(t, override, encode(t, launchConfig{Edition: "custom", Command: []string{"/bin/sh", filepath.Join(scriptDir, entry)}, StopCommand: stop}))
			} else {
				put(t, filepath.Join(root, "run.sh"), "exit 12\n")
			}
			put(t, filepath.Join(scriptDir, entry), "echo chosen-script\nwhile IFS= read -r cmd; do [ \"$cmd\" != "+stop+" ] || exit 0; done\n")
			profile, err := inspectInstanceWithConfig(root, override)
			must(t, err)
			if mode == "nested" {
				profile.Entry = entry
			}
			must(t, saveInstanceProfile(profile))
			profile, err = inspectInstance(root)
			must(t, err)
			g, err := prepareInstance(profile)
			must(t, err)
			p := newPanel(g.root, nil, 0, g)
			must(t, p.power("world", "start-server"))
			t.Cleanup(func() { _ = g.Send(stop) })
			must(t, waitFor(3*time.Second, "实际监管器未运行所选脚本", func() (bool, error) {
				b, err := os.ReadFile(p.logPath())
				return strings.Contains(string(b), "chosen-script"), err
			}))
			must(t, p.power("world", "stop-server"))
		})
	}
}

func TestSelectedJarSkipsUnrelatedForgeLaunchScript(t *testing.T) {
	p, _ := testPanel(t)
	put(t, filepath.Join(p.game, "run.sh"), "java @libraries/net/neoforged/neoforge/999/unix_args.txt\n")
	put(t, filepath.Join(p.game, "vanilla.jar"), "")
	put(t, p.logPath(), "[server] Starting minecraft server version 1.20.4\n")
	profile, err := inspectInstance(p.game)
	must(t, err)
	profile.Entry = "vanilla.jar"
	p.control, err = prepareInstance(profile)
	must(t, err)
	build := p.configuredBuild()
	if build.minecraft != "1.20.4" || build.loader != "" {
		t.Fatal(build)
	}
}

func TestScriptWithoutExecuteBitUsesDeclaredInterpreter(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("POSIX 脚本入口")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "run.sh")
	put(t, path, "#!/usr/bin/env -S sh -e\nexit 0\n")
	args, err := entryArgs(dir, path, nil, true)
	must(t, err)
	if !slices.Equal(args, []string{"/usr/bin/env", "-S sh -e", path, "nogui"}) {
		t.Fatal(args)
	}
}
