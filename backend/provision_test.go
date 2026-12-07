package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestCreateServerValidation(t *testing.T) {
	home, parent := t.TempDir(), t.TempDir()
	store, err := openInstanceStore(home, 8766)
	must(t, err)
	defer store.close()
	m := instanceManager{store: store, port: 8766}
	port := suggestGamePort(m.usedGamePorts(), 25565)
	b := object{"parent": parent, "name": "我的服务器", "type": "paper", "version": "1.21.1", "eula": true, "port": json.Number(strconv.Itoa(port)), "memoryGiB": json.Number("1")}
	_, err = m.checkCreate(t.Context(), b, true)
	must(t, err)
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"name", "../world"}, {"name", "  "}, {"name", "a\nb"}, {"type", "proxy"}, {"version", ""}, {"parent", "."}, {"memoryGiB", json.Number("0")}, {"eula", false}, {"port", json.Number("8766")},
	} {
		orig := b[tc.key]
		b[tc.key] = tc.value
		if _, err = m.checkCreate(t.Context(), b, true); err == nil {
			t.Errorf("接受了非法字段 %s=%v", tc.key, tc.value)
		}
		b[tc.key] = orig
	}
	put(t, filepath.Join(parent, "我的服务器", "existing"), "保留")
	if _, err = m.checkCreate(t.Context(), b, true); err == nil {
		t.Fatal("接受非空目标")
	}
	b["name"] = "第二台"
	put(t, filepath.Join(parent, "我的服务器", "server.properties"), "server-port="+strconv.Itoa(port))
	must(t, store.remember(filepath.Join(parent, "我的服务器"), "第一台", store.historyPath(parent), home))
	if _, err = m.checkCreate(t.Context(), b, true); err == nil || !strings.Contains(err.Error(), "可改用") {
		t.Fatal("已登记的离线端口仍被允许", err)
	}
}

func TestCreateServerStaging(t *testing.T) {
	parent := t.TempDir()
	c := createServer{Parent: parent, Name: "我的服务器", Port: 25565, MemoryGiB: 4, EULA: true}
	dest := filepath.Join(parent, c.Name)
	fail := errors.New("失败")
	for _, previous := range []bool{false, true} {
		if previous {
			must(t, os.Mkdir(dest, 0700))
		}
		for _, buildFails := range []bool{true, false} {
			err := c.stage(func(dir string) error {
				put(t, filepath.Join(dir, "half.jar"), "")
				if buildFails {
					return fail
				}
				return nil
			}, func(string) error { return fail })
			if !errors.Is(err, fail) {
				t.Fatal(err)
			}
			names, err := os.ReadDir(parent)
			must(t, err)
			if !previous && len(names) != 0 || previous && (len(names) != 1 || names[0].Name() != c.Name) {
				t.Fatal(names)
			}
			if previous {
				files, err := os.ReadDir(dest)
				must(t, err)
				if len(files) != 0 {
					t.Fatal(files)
				}
			}
		}
	}
	must(t, c.stage(func(dir string) error {
		return c.writeConfig(dir, "/Library/Java/O'Brien Test/Contents/Home/bin/java", []string{"-jar", "paper-1.21.1.jar", "nogui"})
	}, func(string) error { return nil }))
	props, err := (&panel{game: dest}).serverProperties()
	must(t, err)
	if props["motd"] != c.Name || props["server-port"] != "25565" {
		t.Fatal(props)
	}
	b, err := os.ReadFile(filepath.Join(dest, "eula.txt"))
	must(t, err)
	if string(b) != "eula=true\n" {
		t.Fatal(string(b))
	}
	script := filepath.Join(dest, "start.sh")
	st, err := os.Stat(script)
	must(t, err)
	if runtime.GOOS == "windows" {
		return
	}
	if st.Mode()&0111 == 0 {
		t.Fatal("start.sh 不可执行")
	}
	must(t, exec.Command("sh", "-n", script).Run())
	fake := filepath.Join(parent, "Java Home")
	put(t, filepath.Join(fake, "bin", "java"), "#!/bin/sh\nprintf '%s\\n' \"$@\"\n")
	must(t, os.Chmod(filepath.Join(fake, "bin", "java"), 0700))
	cmd := exec.Command(script)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "JAVA_HOME=" + fake}
	output, err := cmd.CombinedOutput()
	must(t, err)
	if string(output) != "-Xms1G\n-Xmx4G\n-jar\npaper-1.21.1.jar\nnogui\n" {
		t.Fatal(string(output))
	}
}

func TestProvisionCancelWaitsForCleanup(t *testing.T) {
	m := instanceManager{ctx: context.Background()}
	j, err := m.beginJob("install", func(ctx context.Context, j *provisionJob) error { <-ctx.Done(); return ctx.Err() })
	must(t, err)
	if _, err = m.beginJob("server", nil); err == nil {
		t.Fatal("同时受理了两个任务")
	}
	j.cancel(errDownloadCanceled)
	<-j.done
	if j.snapshot().Status != "cancelled" {
		t.Fatal(j.snapshot())
	}
}

func TestCreateServerRejectsStaleAndKeepsConcurrentFiles(t *testing.T) {
	dir := t.TempDir()
	c := createServer{Parent: dir, Name: "已有目录"}
	dest := filepath.Join(dir, c.Name)
	must(t, os.Mkdir(dest, 0700))
	err := c.stage(func(temp string) error {
		put(t, filepath.Join(temp, "server.jar"), "download")
		put(t, filepath.Join(dest, "玩家文件"), "keep")
		return nil
	}, func(string) error { t.Fatal("覆盖了已写入的目录"); return nil })
	if err == nil {
		t.Fatal("没有拒绝变化的目录")
	}
	b, err := os.ReadFile(filepath.Join(dest, "玩家文件"))
	must(t, err)
	if string(b) != "keep" {
		t.Fatal(string(b))
	}
}

func TestRecoverOnlyOwnedCreateStage(t *testing.T) {
	m := instanceManager{store: &instanceStore{home: t.TempDir()}, port: 8766}
	dir, err := os.MkdirTemp(t.TempDir(), ".mc-panel-create-")
	must(t, err)
	const token = "DF4BNGZ6JKL7M5FUEO42JD"
	must(t, m.recordStage(dir, token))
	put(t, filepath.Join(dir, createMarker), "different")
	if err := m.recoverStage(); err == nil {
		t.Fatal("清理了归属已变化的暂存目录")
	}
	put(t, filepath.Join(dir, createMarker), token)
	must(t, m.recoverStage())
	if _, err = os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	must(t, m.recoverStage())
}

func TestDefaultCreateParentOnlyCreatedWhenBuilding(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	parent, err := defaultCreateParent()
	must(t, err)
	if parent != filepath.Join(home, "Minecraft 服务端") {
		t.Fatal(parent)
	}
	checked, err := createParent(parent)
	must(t, err)
	if _, err = os.Stat(checked); !os.IsNotExist(err) {
		t.Fatal("验证时提前建立了目录", err)
	}
	if _, err = createParent(filepath.Join(home, "拼错的位置")); err == nil {
		t.Fatal("验证接受不存在的自定义位置")
	}
	c := createServer{Parent: checked, Name: "第一台"}
	must(t, c.stage(func(dir string) error { return os.WriteFile(filepath.Join(dir, "ok"), []byte("ok"), 0600) }, func(string) error { return nil }))
	if _, err = os.Stat(filepath.Join(parent, c.Name, "ok")); err != nil {
		t.Fatal(err)
	}
}

func TestDetectedJava8EnablesLegacyCreation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 未开放新建服务端和 Java 管理，此夹具使用 POSIX 可执行的 bin/java")
	}
	store, err := openInstanceStore(t.TempDir(), 8766)
	must(t, err)
	defer store.close()
	vm := filepath.Join(t.TempDir(), "legacy", "Contents", "Home")
	fixtureJRE(t, vm, "1.8.0_442", "aarch64", "#!/bin/sh\nexit 0\n")
	t.Setenv("JAVA_HOME", vm)
	m := instanceManager{store: store, port: 8766}
	has, err := m.hasJava8(t.Context())
	must(t, err)
	if !has {
		t.Fatal("已安装的 Java 8 未识别")
	}
	b := object{"parent": t.TempDir(), "name": "旧版", "type": "vanilla", "version": "1.16.5", "port": json.Number(strconv.Itoa(suggestGamePort(m.usedGamePorts(), 25565))), "memoryGiB": json.Number("1"), "eula": true}
	_, err = m.checkCreate(t.Context(), b, true)
	must(t, err)
}
