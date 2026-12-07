package main

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFirstBootJavaServerScript(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("POSIX 启动脚本")
	}
	for _, tc := range []struct{ loader, jar, startup, version string }{
		{"Paper", "paper-1.21.1-133.jar", "[16:16:27] [ServerMain/INFO]: [bootstrap] Loading Paper 1.21.1-133-ver/1.21.1@3cb8529 (2025-03-28T16:14:36Z) for Minecraft 1.21.1", "1.21.1-133-ver/1.21.1@3cb8529"},
		{"Fabric", "fabric-server-launch.jar", "[16:17:46] [main/INFO]: Loading Minecraft 1.21.1 with Fabric Loader 0.20.1", "0.20.1"},
	} {
		t.Run(tc.loader, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "[1.21.1]"+tc.loader+"测试服")
			put(t, filepath.Join(root, tc.jar), "")
			put(t, filepath.Join(root, "start.sh"), "#!/bin/bash\nexec \"/服务端/[1.21.1]整合服/java21/Contents/Home/bin/java\" -Xms1G -Xmx2G -jar "+tc.jar+" nogui\n")
			profile, err := inspectInstance(root)
			must(t, err)
			if profile.Entry != "start.sh" {
				t.Fatal(profile.Entry)
			}
			g, err := prepareInstance(profile)
			must(t, err)
			p := &panel{game: root, control: g}
			if g.edition != "java" || p.configuredBuild().loader != tc.loader || !g.query {
				t.Fatal(g.edition, p.configuredBuild(), g.endpoint())
			}
			must(t, g.loadConfiguredEndpoint())
			if ep := g.endpoint(); !ep.query || ep.address != "127.0.0.1:25565" {
				t.Fatal(ep)
			}
			put(t, filepath.Join(root, "server.properties"), "motd="+tc.loader+" 测试服\nenable-status=false\n")
			put(t, filepath.Join(root, "logs/latest.log"), tc.startup+"\n")
			profile, err = inspectInstance(root)
			must(t, err)
			build := p.configuredBuild()
			if profile.Name != tc.loader+" 测试服" || build.loader != tc.loader || build.version != tc.version || build.minecraft != "1.21.1" {
				t.Fatal(profile.Name, build)
			}
			must(t, g.loadConfiguredEndpoint())
			if g.endpoint().query {
				t.Fatal("显式关闭状态协议后仍启用查询")
			}
		})
	}
}

// 启动器声明的文件名和启动日志可分别对应实际安装项目：
// https://github.com/FabricMC/fabric-loader/blob/cb9523bc29ef775c50b6aef5e43bc56927cd8e67/src/main/java/net/fabricmc/loader/impl/launch/knot/Knot.java
// https://github.com/QuiltMC/quilt-loader/blob/3492f6601e0c0bc86d53eb5cd988160db3b39703/src/main/java/org/quiltmc/loader/impl/launch/knot/Knot.java
// https://github.com/PaperMC/Paper/blob/73116ac9dd1d55c59db411a55de7e91e025a0c80/paper-server/src/main/java/io/papermc/paper/PaperBootstrap.java
func TestAdapterPlatformEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, script, jar, log string
		files                  map[string]string
		dirs                   []string
		platform, mc, loader   string
	}{
		{name: "no evidence", platform: "java"},
		{name: "official jar name", jar: "minecraft_server.1.21.1.jar", platform: "vanilla", mc: "1.21.1"},
		{name: "selected vanilla", jar: "vanilla.jar", log: "[12:00:00] [Server thread/INFO]: Starting minecraft server version 1.20.3", platform: "vanilla", mc: "1.20.3"},
		{name: "generic Java jar", jar: "server.jar", platform: "java"},
		{name: "project prefix alone cannot identify a launcher", jar: "fabric-api-0.116.0.jar", platform: "java"},
		{name: "vanilla startup", log: "[12:00:00] [Server thread/INFO]: Starting minecraft server version 1.21.4", platform: "vanilla", mc: "1.21.4"},
		{name: "Paper jar", jar: "paper-1.21.1-125.jar", platform: "paper", mc: "1.21.1", loader: "Paper"},
		{name: "Purpur jar", jar: "purpur-1.21.4-2416.jar", platform: "purpur", mc: "1.21.4", loader: "Purpur"},
		{name: "Spigot jar", jar: "spigot-1.20.2.jar", platform: "spigot", mc: "1.20.2", loader: "Spigot"},
		{name: "Forge jar", jar: "forge-1.20.1-47.3.0.jar", platform: "forge", mc: "1.20.1", loader: "Forge"},
		{name: "NeoForge jar", jar: "neoforge-21.1.200.jar", platform: "neoforge", loader: "NeoForge"},
		{name: "Fabric jar", jar: "fabric-server-mc.1.21.1-loader.0.16.0-launcher.1.0.1.jar", platform: "fabric", mc: "1.21.1", loader: "Fabric"},
		{name: "Quilt jar", jar: "quilt-server-launch.jar", platform: "quilt", loader: "Quilt"},
		{name: "Arclight name", jar: "arclight-fabric-1.21.1.jar", platform: "hybrid", mc: "1.21.1", loader: "Arclight"},
		{name: "Mohist name", jar: "mohist-1.20.1-902.jar", platform: "hybrid", mc: "1.20.1", loader: "Mohist"},
		{name: "hybrid underlying loader", jar: "arclight-fabric-1.21.1.jar", log: "[main/INFO]: Loading Minecraft 1.21.1 with Fabric Loader 0.16.0", platform: "hybrid", mc: "1.21.1", loader: "Fabric"},
		{name: "hybrid directories", dirs: []string{"mods", "plugins"}, platform: "hybrid"},
		{name: "one extension directory is ambiguous", dirs: []string{"mods"}, platform: "java"},
		{name: "Paper script", script: "# java -jar wrong.jar\necho java -jar wrong.jar\nexec java -Xmx3G -jar \"paper-1.20.4-444.jar\" nogui", files: map[string]string{"paper-1.20.4-444.jar": ""}, platform: "paper", mc: "1.20.4", loader: "Paper"},
		{name: "custom argument file", script: "java @user_jvm_args.txt @launch_args.txt", files: map[string]string{"launch_args.txt": "--fml.mcVersion\n1.21.1\n--fml.neoForgeVersion\n21.1.222"}, platform: "neoforge", mc: "1.21.1", loader: "NeoForge"},
		{name: "windows argument reference", script: "java @libraries\\net\\minecraftforge\\forge\\1.20.1-47.3.0\\win_args.txt", platform: "forge", mc: "1.20.1", loader: "Forge"},
		{name: "argument flags", script: "java --fml.forgeVersion=47.3.0 --fml.mcVersion=1.20.1", platform: "forge", mc: "1.20.1", loader: "Forge"},
		{name: "Fabric log", log: "[main/INFO]: Loading Minecraft 1.21.1 with Fabric Loader 0.16.0", platform: "fabric", mc: "1.21.1", loader: "Fabric"},
		{name: "Quilt log", log: "[main/INFO]: Loading Minecraft 1.20.1 with Quilt Loader 0.24.0", platform: "quilt", mc: "1.20.1", loader: "Quilt"},
		{name: "Purpur bootstrap", log: "[12:00:00 INFO]: [bootstrap] Loading Purpur 1.21.4-2416 for Minecraft 1.21.4", platform: "purpur", mc: "1.21.4", loader: "Purpur"},
		{name: "Spigot reports after generic startup", log: "Starting minecraft server version 1.20.1\n[12:00:00 INFO]: This server is running Spigot version git-Spigot-ce076d7 (MC: 1.20.1) (Implementing API version 1.20.1-R0.1-SNAPSHOT)", platform: "spigot", mc: "1.20.1", loader: "Spigot"},
		{name: "ModLauncher flags", log: "[main/INFO] [cpw.mods.modlauncher.Launcher/MODLAUNCHER]: ModLauncher running: args [--fml.mcVersion, 1.20.1, --fml.forgeVersion, 47.3.0]", platform: "forge", mc: "1.20.1", loader: "Forge"},
		{name: "mod list", log: " Mod List:\n Minecraft 1.21.1 (minecraft)\n NeoForge 21.1.200 (neoforge)", platform: "neoforge", mc: "1.21.1", loader: "NeoForge"},
		{name: "Purpur overrides inherited configs", files: map[string]string{"purpur.yml": "", "config/paper-global.yml": "", "spigot.yml": ""}, platform: "purpur", loader: "Purpur"},
		{name: "Paper global", files: map[string]string{"config/paper-global.yml": "", "spigot.yml": ""}, platform: "paper", loader: "Paper"},
		{name: "older Paper", files: map[string]string{"paper.yml": ""}, platform: "paper", loader: "Paper"},
		{name: "Spigot config", files: map[string]string{"spigot.yml": ""}, platform: "spigot", loader: "Spigot"},
		{name: "Fabric launcher config", files: map[string]string{"fabric-server-launcher.properties": ""}, platform: "fabric", loader: "Fabric"},
		{name: "Quilt launcher config", files: map[string]string{"quilt-server-launcher.properties": ""}, platform: "quilt", loader: "Quilt"},
		{name: "Forge libraries", dirs: []string{"libraries/net/minecraftforge/forge/1.20.1-47.3.0"}, platform: "forge", loader: "Forge", mc: "1.20.1"},
		{name: "NeoForge libraries", dirs: []string{"libraries/net/neoforged/neoforge/21.1.200"}, platform: "neoforge", loader: "NeoForge"},
		{name: "Fabric libraries", dirs: []string{"libraries/net/fabricmc/fabric-loader/0.16.0"}, platform: "fabric", loader: "Fabric"},
		{name: "Quilt libraries", dirs: []string{"libraries/net/quiltmc/quilt-loader/0.24.0"}, platform: "quilt", loader: "Quilt"},
		{name: "stale side-by-side libraries", dirs: []string{"libraries/net/minecraftforge/forge/1.20.1-47.3.0", "libraries/net/neoforged/neoforge/21.1.200"}, platform: "java"},
		{name: "ambiguous loader version", dirs: []string{"libraries/net/minecraftforge/forge/1.20.1-47.3.0", "libraries/net/minecraftforge/forge/1.19.2-43.0"}, platform: "forge", loader: "Forge"},
		{name: "named entry beats old log", jar: "purpur-1.20.4.jar", log: "[main/INFO]: Loading Minecraft 1.21.1 with Fabric Loader 0.16.0", platform: "purpur", mc: "1.20.4", loader: "Purpur"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &panel{game: t.TempDir()}
			if tc.script != "" {
				put(t, filepath.Join(p.game, "run.sh"), tc.script+"\n")
			}
			if tc.jar != "" {
				put(t, filepath.Join(p.game, tc.jar), "")
				p.control = &localGame{root: p.game, edition: "java", args: []string{"java", "-jar", filepath.Join(p.game, tc.jar)}}
			}
			if tc.log != "" {
				put(t, filepath.Join(p.game, "logs/latest.log"), tc.log+"\n")
			}
			for name, value := range tc.files {
				put(t, filepath.Join(p.game, name), value)
			}
			for _, dir := range tc.dirs {
				must(t, os.MkdirAll(filepath.Join(p.game, dir), 0700))
			}
			b := p.configuredBuild()
			if got := p.serverPlatform(b); got != tc.platform || b.minecraft != tc.mc || b.loader != tc.loader {
				t.Fatalf("平台 %q，构建 %+v；需要 %q %q %q", got, b, tc.platform, tc.mc, tc.loader)
			}
		})
	}
	for _, e := range []string{"bedrock", "custom"} {
		p := &panel{game: t.TempDir(), control: &localGame{edition: e}}
		put(t, filepath.Join(p.game, "config/paper-global.yml"), "")
		if got := p.serverPlatform(p.configuredBuild()); got != e {
			t.Fatal(got)
		}
	}
}

func TestAdapterPathBoundaries(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	put(t, filepath.Join(outside, "bad.txt"), "--fml.neoForgeVersion=99 --fml.mcVersion=1.99")
	must(t, os.Symlink(outside, filepath.Join(root, "other")))
	for _, path := range []string{"other/bad.txt", "../bad.txt", "a/../other/bad.txt", outside + "/bad.txt"} {
		if data, err := adapterData(root, path); err == nil || len(data) != 0 {
			t.Fatal(path, string(data), err)
		}
	}
	p := &panel{game: root}
	put(t, filepath.Join(root, "run.sh"), "java @other/bad.txt -jar ../paper-1.21.1.jar\n")
	must(t, os.Symlink(outside, filepath.Join(root, "mods")))
	must(t, os.Mkdir(filepath.Join(root, "plugins"), 0700))
	put(t, filepath.Join(outside, "spark.jar"), "")
	if got := p.serverPlatform(p.configuredBuild()); got != "java" || p.hasSpark() {
		t.Fatal(got)
	}
}

// 读取 Mojang 发布的 Minecraft 1.21.1 官方包，测试只保留捆绑器与版本相关字段。
// https://piston-meta.mojang.com/v1/packages/c2edce3f2e7ea75b0bb0cdf778c6876aa00f2b14/1.21.1.json
// https://piston-data.mojang.com/v1/objects/59353fb40c36d304f2035d51e7d6e6baa98dc05c/server.jar
func TestAdapterBundledVanillaWithoutLog(t *testing.T) {
	const hash = "c301de10f575027d13eac18c7f34409d60648cf56a35d566aa1f530ff617840a"
	const nested = "META-INF/versions/1.21.1/server-1.21.1.jar"
	fields := map[string]string{
		"META-INF/MANIFEST.MF":   "Manifest-Version: 1.0\r\nMain-Class: net.minecraft.bundler.Main\r\nBundler-Format: 1.0\r\n",
		"META-INF/main-class":    "net.minecraft.server.Main",
		"version.json":           `{"id":"1.21.1"}`,
		"META-INF/versions.list": hash + "\t1.21.1\t1.21.1/server-1.21.1.jar",
		nested:                   "inner JAR bytes are never unpacked",
	}
	for _, tc := range []struct {
		name, change, value string
		missing, valid      bool
	}{
		{name: "official declarations", valid: true},
		{name: "unrelated main", change: "META-INF/MANIFEST.MF", value: "Main-Class: io.example.Main"},
		{name: "metadata version mismatch", change: "version.json", value: `{"id":"1.21.4"}`},
		{name: "specialized server", change: "META-INF/main-class", value: "example.CustomServer"},
		{name: "missing inner JAR", change: nested, missing: true},
		{name: "missing version list", change: "META-INF/versions.list", missing: true},
		{name: "out of bounds", change: "META-INF/versions.list", value: hash + "\t1.21.1\t../server-1.21.1.jar"},
		{name: "oversized declaration", change: "version.json", value: strings.Repeat(" ", 65<<10) + `{"id":"1.21.1"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, "server.jar")
			entries := maps.Clone(fields)
			if tc.missing {
				delete(entries, tc.change)
			} else if tc.change != "" {
				entries[tc.change] = tc.value
			}
			zipFixture(t, file, "", entries)
			p := &panel{game: root, control: &localGame{root: root, edition: "java", args: []string{"java", "-jar", file}}}
			b := p.configuredBuild()
			if tc.valid {
				if p.serverPlatform(b) != "vanilla" || b.minecraft != "1.21.1" {
					t.Fatalf("官方捆绑 %+v", b)
				}
				if p.configuredBuild() != b {
					t.Fatal("缓存改变了结果")
				}
			} else if p.serverPlatform(b) != "java" || b.minecraft != "" {
				t.Fatal("信息不足", b)
			}
		})
	}
}

func TestPlatformStartupIgnoresPlayerChat(t *testing.T) {
	p := &panel{game: t.TempDir()}
	put(t, filepath.Join(p.game, "logs/latest.log"), "[12:00:01] [Server thread/INFO]: <Alex> Loading Minecraft 1.22.1 with Fabric Loader 7.0\n")
	if b := p.configuredBuild(); b.loader != "" || b.minecraft != "" {
		t.Fatal(b)
	}
}

func TestOfflineFabricJavaVersionFromServerJar(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "fabric-server-launcher.properties"), "serverJar=.fabric/server/minecraft_server.26.3.jar\n")
	put(t, filepath.Join(root, ".fabric", "server", "minecraft_server.26.3.jar"), "")
	build := (&panel{game: root}).configuredBuild()
	if build.loader != "Fabric" || requiredJava(build.minecraft) != 25 {
		t.Fatal(build)
	}
}
