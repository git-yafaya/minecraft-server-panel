package main

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestStartupScriptHeap(t *testing.T) {
	const paper = "#!/bin/bash\r\n# -Xmx8G\r\necho 'java -Xmx8G'\r\nexec \"/服务端/Java 21/bin/java\" \\\r\n\t'-Xmx2g' -Dnote='use -Xms8G' \"-Xms1024M\" -jar 'Paper 主服.jar' -Xmx8G # -Xms9G\r\n"
	const fabric = "exec \"$JAVA_HOME/bin/java\" -cp 'libs/a.jar:libs/b.jar' -Xms1024M -Xmx2g net.fabricmc.loader.impl.launch.server.FabricServerLauncher nogui\n"
	for _, text := range []string{paper, fabric, "java -Xms1024M -Xmx2g -jar server.jar nogui"} {
		h, err := scriptHeap(text, &heapConfig{512, 3072})
		must(t, err)
		want := strings.NewReplacer("-Xms1024M", "-Xms512M", "-Xmx2g", "-Xmx3G").Replace(text)
		if h.values != (heapConfig{1024, 2048}) || h.text != want || h.argsFile {
			t.Fatalf("读取或换写失败：%+v", h)
		}
	}
	for _, text := range []string{
		"echo java -Xms1G -Xmx2G -jar server.jar", "java -Xms1G -jar server.jar -Xmx2G",
		"java -Xms1G -Xmx2G -Xmx3G -jar server.jar", "java -Xms1G -Xmx$MAX -jar server.jar",
		"java -Xms1G -Xmx2G -jar a.jar\njava -Xms1G -Xmx2G -jar b.jar",
		"java @user_jvm_args.txt -Xmx2G @libraries/net/neoforged/neoforge/1/unix_args.txt",
		"cat <<'END'\njava -Xms1G -Xmx2G -jar server.jar\nEND",
		"echo 'example:\njava -Xms1G -Xmx2G -jar sample.jar\n'\n./real-setup",
		"java -Xms1G -Xmx2G -jar a.jar || java -jar fallback.jar",
	} {
		if _, err := scriptHeap(text, &heapConfig{512, 3072}); err == nil {
			t.Fatalf("误改多义启动命令 %q", text)
		}
	}
}

func TestStartupScriptSaveBackupAndRollback(t *testing.T) {
	p, g := testPanel(t)
	const entry = "scripts/start.sh"
	p.instanceProfile = &instanceProfile{Confirmed: true, Entry: entry}
	path := filepath.Join(p.game, entry)
	backup := filepath.Join(filepath.Dir(path), ".mc-panel", "start.sh.bak")
	const original = "exec java -Xms1G -XX:+UseG1GC -Xmx2G -jar paper.jar nogui\n"
	put(t, path, original)
	must(t, os.Chmod(path, 0750))
	unusedArgs := read(t, filepath.Join(p.game, heapArgsName))
	updates := map[string]string{"view-distance": "16", "simulation-distance": "12"}
	must(t, p.restartSettings("world", updates, &heapConfig{768, 1536}, true))
	updated := "exec java -Xms768M -XX:+UseG1GC -Xmx1536M -jar paper.jar nogui\n"
	if !g.online || read(t, backup) != original || read(t, path) != updated || read(t, filepath.Join(p.game, heapArgsName)) != unusedArgs {
		t.Fatal("启动脚本、备份或保存目标不符")
	}
	g.failLaunches = 1
	if err := p.restartSettings("world", updates, &heapConfig{512, 1024}, false); err == nil || !g.online || read(t, path) != updated || read(t, backup) != updated {
		t.Fatal("重启失败后未恢复原脚本和服务", err)
	}
	st, err := os.Stat(path)
	must(t, err)
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0750 {
		t.Fatal("脚本权限发生变化", st.Mode())
	}
	put(t, path, "exec java -Xms1G -Xmx$LIMIT -jar paper.jar")
	state, err := p.state(url.Values{"access": {"0"}})
	must(t, err)
	world := state["world"].(object)
	if world["heap"] != nil || !strings.Contains(str(world["heapIssue"]), entry) {
		t.Fatal(world)
	}
}

func TestWizardHeapBeforeFirstStart(t *testing.T) {
	const neoArgs = "@libraries/net/neoforged/neoforge/21.1.1/unix_args.txt"
	for _, tc := range []struct {
		engine string
		args   []string
	}{
		{"vanilla", []string{"-jar", "server.jar", "nogui"}},
		{"paper", []string{"-jar", "paper-26.1.jar", "nogui"}},
		{"fabric", []string{"-cp", "libs/a.jar:libs/b.jar", "net.fabricmc.loader.Server", "nogui"}},
		{"neoforge", []string{"@" + heapArgsName, neoArgs, "nogui"}},
	} {
		t.Run(tc.engine, func(t *testing.T) {
			p, g := testPanel(t)
			p.game = t.TempDir()
			g.folder = filepath.Join(p.game, "world")
			p.instanceProfile = &instanceProfile{Confirmed: true, Entry: "start.sh"}
			p.hostMiB = 8192
			const neoText = "# -Xms4G for example\r\n-Dfile.encoding=UTF-8\r\n-Xmx3G # cap\r\n"
			if tc.engine == "neoforge" {
				put(t, filepath.Join(p.game, heapArgsName), neoText)
			}
			c := createServer{Type: tc.engine, MemoryGiB: 2, Port: 25565, Name: "新服", EULA: true}
			must(t, c.writeConfig(p.game, "/Library/Java/Java 25/bin/java", tc.args))
			state, err := p.state(url.Values{"access": {"0"}})
			must(t, err)
			world := state["world"].(object)
			if world["beforeFirstStart"] != true || world["heap"] != (heapConfig{1024, 2048}) || !state["compatibility"].(serverCompatibility).Capabilities.Startup {
				t.Fatal(world)
			}
			selected := "start.sh"
			if tc.engine == "neoforge" {
				selected = heapArgsName
				if script := read(t, filepath.Join(p.game, "start.sh")); strings.Contains(script, "-Xm") || !strings.Contains(script, "@user_jvm_args.txt") {
					t.Fatal(script)
				}
			}
			source := filepath.Join(p.game, selected)
			original := read(t, source)
			body := object{"action": "save-startup", "current": "world", "beforeFirstStart": true, "heap": object{"initialMiB": json.Number("512"), "maxMiB": json.Number("1536")}}
			_, _, err = p.action(context.Background(), body)
			must(t, err)
			must(t, waitFor(5*time.Second, "等待堆设置超时", func() (bool, error) { return !p.busy(), nil }))
			file, err := p.readStartupHeap(nil)
			must(t, err)
			if file.name != selected || file.values != (heapConfig{512, 1536}) || read(t, filepath.Join(p.game, ".mc-panel", selected+".bak")) != original || g.launches != 0 || exists(g.folder) {
				t.Fatal(file.name, file.values, g.launches, p.getProgress())
			}
			must(t, os.Mkdir(g.folder, 0700))
			if p.compatibility().Capabilities.Startup {
				t.Fatal("误把已有陌生目录当成未首启的服务端")
			}
		})
	}
}

func TestLegacyWizardNeoForgeHeap(t *testing.T) {
	p, _ := testPanel(t)
	p.instanceProfile = &instanceProfile{Entry: "启动.command", Confirmed: true}
	put(t, filepath.Join(p.game, "启动.command"), "#!/bin/sh\nexec sh ./run.sh \"$@\"\n")
	const entry = "java -Xms1G -Xmx3G @user_jvm_args.txt @libraries/net/neoforged/neoforge/21.1.1/unix_args.txt \"$@\"\n"
	put(t, filepath.Join(p.game, "run.sh"), entry)
	put(t, filepath.Join(p.game, heapArgsName), "# Template\r\n-Xmx2G # last wins\r\n")
	h, err := p.readStartupHeap(&heapConfig{512, 1536})
	must(t, err)
	if h.values != (heapConfig{1024, 2048}) || h.name != heapArgsName || string(h.next) != "# Template\r\n-Xmx1536M # last wins\r\n-Xms512M\r\n" {
		t.Fatal(h.values, h.name, string(h.next))
	}
	must(t, p.writeHeap(h, false))
	check, err := p.readStartupHeap(nil)
	must(t, err)
	if check.values != (heapConfig{512, 1536}) || read(t, filepath.Join(p.game, "run.sh")) != entry {
		t.Fatal(check.values)
	}
}
