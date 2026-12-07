package main

import (
	"archive/tar"
	"compress/gzip"
	"debug/elf"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type javaTarEntry struct {
	name, link, data string
	kind             byte
	mode             int64
}

func javaTar(t *testing.T, entries ...javaTarEntry) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "java.tar.gz")
	f, err := os.Create(file)
	must(t, err)
	gz := gzip.NewWriter(f)
	w := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.kind, Linkname: e.link, Mode: e.mode, Size: int64(len(e.data))}
		must(t, w.WriteHeader(h))
		if e.data != "" {
			_, err = w.Write([]byte(e.data))
			must(t, err)
		}
	}
	must(t, w.Close())
	must(t, gz.Close())
	must(t, f.Close())
	return file
}

func TestJavaArchiveProtectionAndModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("macOS 包的 POSIX 权限和链接")
	}
	dir := t.TempDir()
	file := javaTar(t, javaTarEntry{name: "jre/Contents/Home/bin", kind: tar.TypeDir, mode: 0750}, javaTarEntry{name: "jre/Contents/Home/bin/java", kind: tar.TypeReg, mode: 0751, data: "java"}, javaTarEntry{name: "jre/linked", kind: tar.TypeSymlink, link: "Contents/Home/bin/java"}, javaTarEntry{name: "jre/hard", kind: tar.TypeLink, link: "jre/Contents/Home/bin/java"})
	must(t, extractJava(t.Context(), file, dir))
	info, err := os.Stat(filepath.Join(dir, "jre", "Contents", "Home", "bin", "java"))
	must(t, err)
	if info.Mode().Perm() != 0751 || read(t, filepath.Join(dir, "jre", "linked")) != "java" || read(t, filepath.Join(dir, "jre", "hard")) != "java" {
		t.Fatal(info.Mode())
	}
	for _, entries := range [][]javaTarEntry{
		{{name: "../escape", kind: tar.TypeReg, data: "x"}},
		{{name: "/escape", kind: tar.TypeReg, data: "x"}},
		{{name: `C:\escape`, kind: tar.TypeReg, data: "x"}},
		{{name: "jre/link", kind: tar.TypeSymlink, link: "../../outside"}},
		{{name: "jre/link", kind: tar.TypeLink, link: "../outside"}},
		{{name: "a", kind: tar.TypeDir, mode: 0755}, {name: "a/a", kind: tar.TypeSymlink, link: ".."}, {name: "b", kind: tar.TypeSymlink, link: "a/a/../outside"}},
	} {
		path := javaTar(t, entries...)
		if e := extractJava(t.Context(), path, t.TempDir()); e == nil {
			t.Fatalf("接受越界包 %#v", entries)
		}
	}
}

func fixtureJRE(t *testing.T, home, version, arch, body string) string {
	t.Helper()
	if body == "" {
		// 只参与识别的夹具不执行 Java，Linux 需要与声明架构一致的 ELF 头。
		body = "#!/bin/sh\nexit 55\n"
		if runtime.GOOS == "linux" {
			machine := elf.EM_X86_64
			if arch == "arm64" {
				machine = elf.EM_AARCH64
			}
			body = fixtureELF(t, machine)
		}
	}
	put(t, filepath.Join(home, "release"), fmt.Sprintf("JAVA_VERSION=\"%s\"\nOS_ARCH=\"%s\"\n", version, arch))
	bin := filepath.Join(home, "bin", "java")
	put(t, bin, body)
	must(t, os.Chmod(bin, 0755))
	path, err := filepath.EvalSymlinks(bin)
	must(t, err)
	return path
}

func TestJavaRequirementsInventoryAndSelection(t *testing.T) {
	for mc, major := range map[string]int{"1.16.5": 8, "1.17": 17, "1.20.4": 17, "1.20.5": 21, "1.21.11": 21, "26.1": 25, "26.2.1": 25, "snapshot": 0} {
		if got := requiredJava(mc); got != major {
			t.Fatalf("%s = %d, want %d", mc, got, major)
		}
	}
	if runtime.GOOS == "windows" {
		t.Skip("使用 POSIX 启动脚本；Windows 批处理独立覆盖")
	}
	home := t.TempDir()
	game, err := instanceDirectory(t.TempDir())
	must(t, err)
	javaHome := func(base string) string {
		if runtime.GOOS == "darwin" {
			return filepath.Join(base, "Contents", "Home")
		}
		return base
	}
	native, other := hostTemurin().nativeArch, "x86_64"
	if native == other {
		other = "arm64"
	}
	selectedLauncher := "#!/bin/sh\nexec /bin/sh \"$@\"\n"
	if runtime.GOOS == "linux" {
		// 用本机 sh 作回显参数的 ELF 探针。
		program, err := os.ReadFile("/bin/sh")
		must(t, err)
		selectedLauncher = string(program)
	}
	java17 := fixtureJRE(t, javaHome(filepath.Join(game, "java 17")), "17.0.15", native, "")
	java21 := fixtureJRE(t, javaHome(filepath.Join(home, "runtimes", "java-21", "package")), "21.0.1", native, selectedLauncher)
	foreign := fixtureJRE(t, filepath.Join(game, "jdk-other"), "1.8.0_392", other, "")
	ref := fixtureJRE(t, javaHome(filepath.Join(t.TempDir(), "external jre")), "21.0.2", native, "")
	script := "#!/bin/sh\nexec \"" + ref + "\" -c 'printf \"%s\\n\" \"$@\"' java -jar paper-1.21.1-133.jar nogui\n"
	put(t, filepath.Join(game, "start.sh"), script)
	put(t, filepath.Join(game, "paper-1.21.1-133.jar"), "fixture")
	g, err := bindGame(game)
	must(t, err)
	g.panelHome = home
	status, err := javaStatus(t.Context(), home, g)
	must(t, err)
	if status.Required != 21 || status.Override || status.Current == nil || status.Current.Path != ref {
		t.Fatalf("%+v", status)
	}
	for bin, source := range map[string]string{java21: "面板下载", java17: "服务端自带", foreign: "服务端自带", ref: "本机"} {
		if !slices.ContainsFunc(status.Runtimes, func(r javaRuntime) bool { return r.Path == bin && r.Source == source }) {
			t.Fatalf("缺少 %s %s：%#v", bin, source, status.Runtimes)
		}
	}
	if err := saveJavaSelection(t.Context(), home, game, "/tmp/arbitrary"); err == nil {
		t.Fatal("接受了不在清单中的程序")
	}
	if canManageJava {
		if err := saveJavaSelection(t.Context(), home, game, foreign); err == nil {
			t.Fatal("允许选择不同架构的 Java")
		}
		must(t, saveJavaSelection(t.Context(), home, game, java17))
		if _, err := g.preflightJava(t.Context()); err == nil || !strings.Contains(err.Error(), "需要 Java 21，当前为 Java 17.0.15") {
			t.Fatal(err)
		}
		p := &panel{game: game, control: g}
		if code, _, err := p.action(t.Context(), object{"action": "start-server", "current": "world"}); code == 202 || err == nil || !strings.Contains(err.Error(), "需要 Java 21") {
			t.Fatal("未在入队前给出缺少兼容 Java 的原因", code, err)
		}
	}
	must(t, saveJavaSelection(t.Context(), home, game, java21))
	g, err = bindGame(game)
	must(t, err)
	g.panelHome = home
	status, err = javaStatus(t.Context(), home, g)
	must(t, err)
	if status.Current == nil || status.Current.Path != java21 || status.Selected != java21 {
		t.Fatalf("选择未持久化：%+v", status)
	}
	cmd, err := g.javaServerCommand(status.Current)
	must(t, err)
	cmd.Dir = game
	out, err := cmd.Output()
	must(t, err)
	if string(out) != "-jar\npaper-1.21.1-133.jar\nnogui\n" {
		t.Fatalf("脚本未使用所选 Java 或参数变化：%s", out)
	}
	if read(t, filepath.Join(game, "start.sh")) != script {
		t.Fatal("原脚本内容有变化")
	}
	put(t, filepath.Join(game, ".mc-panel", "launch.json"), encode(t, launchConfig{Edition: "java", Command: []string{java17, "-jar", "paper-1.21.1-133.jar"}}))
	g, err = bindGame(game)
	must(t, err)
	g.panelHome = home
	status, err = javaStatus(t.Context(), home, g)
	must(t, err)
	if !status.Override || status.Current == nil || status.Current.Path != java17 {
		t.Fatalf("launch.json 优先级错误：%+v", status)
	}
	if canManageJava {
		if _, err := g.preflightJava(t.Context()); err == nil || !strings.Contains(err.Error(), "launch.json") {
			t.Fatal(err)
		}
	}
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		t.Setenv("JAVA_HOME", filepath.Dir(filepath.Dir(java21)))
		g.args[0] = "/usr/bin/java"
		status, err = javaStatus(t.Context(), home, g)
		must(t, err)
		if status.Current == nil || status.Current.Path != java21 {
			t.Fatal("未识别 macOS 启动器实际选择的 JAVA_HOME", status)
		}
	}
	must(t, saveJavaSelection(t.Context(), home, game, ""))
	if s, err := selectedJavaPath(home, game); err != nil || s != "" {
		t.Fatal(s, err)
	}
}

func TestInstallTemurinARMAndRejectIntel(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("安装限定 macOS ARM64")
	}
	home := t.TempDir()
	bundle := "jdk-21-jre/Contents/Home/"
	file := javaTar(t, javaTarEntry{name: bundle + "release", kind: tar.TypeReg, mode: 0644, data: "JAVA_VERSION=\"21.5\"\nOS_ARCH=\"aarch64\"\n"}, javaTarEntry{name: bundle + "bin/java", kind: tar.TypeReg, mode: 0755, data: "#!/bin/sh\nprintf 'fixture'\n"})
	archive, err := os.ReadFile(file)
	must(t, err)
	official := transferFile(archive)
	official.URL = "https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21/OpenJDK21U-jre_aarch64_mac_hotspot_21.tar.gz"
	count := 0
	intel := true
	mockOfficialTransfer(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Hostname() == "api.adoptium.net" {
			if req.URL.Query().Get("os") != "mac" || req.URL.Query().Get("architecture") != "aarch64" || req.URL.Query().Get("image_type") != "jre" {
				t.Errorf("错误包查询 %s", req.URL)
			}
			arch := "aarch64"
			if intel {
				arch = "x64"
			}
			data := fmt.Sprintf(`[{"binary":{"architecture":%q,"os":"mac","image_type":"jre","package":{"link":%q,"size":%d,"checksum":%q}},"version":{"major":21}}]`, arch, official.URL, len(archive), official.SHA256)
			return transferResponse(req, 200, []byte(data)), nil
		}
		count++
		return transferResponse(req, 200, archive), nil
	})
	if _, err := installJava(t.Context(), home, 21, nil); err == nil || count != 0 {
		t.Fatal("使用了 Intel 构建", err)
	}
	intel = false
	item, err := installJava(t.Context(), home, 21, nil)
	must(t, err)
	if item.Major != 21 || item.Arch != "arm64" || item.Source != "面板下载" || !exists(item.Path) {
		t.Fatal(item)
	}
	second, err := installJava(t.Context(), home, 21, nil)
	must(t, err)
	if second != item || count != 1 {
		t.Fatal("重复下载", second, count)
	}
	must(t, os.Remove(item.Path))
	if _, err := installJava(t.Context(), home, 21, nil); err == nil || !strings.Contains(err.Error(), "安装不完整") {
		t.Fatal(err)
	}
}
