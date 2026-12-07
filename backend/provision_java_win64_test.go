package main

import (
	"archive/zip"
	"bytes"
	"debug/pe"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

var windowsTemurin = temurinFor("windows", "amd64")

// 只含 PE 头，不执行真实 Java。
func fixturePE(machine uint16) string {
	data := make([]byte, 128+4+20)
	copy(data, "MZ")
	binary.LittleEndian.PutUint32(data[0x3c:], 128)
	copy(data[128:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(data[132:], machine)
	return string(data)
}

func fixtureWindowsJRE(t *testing.T, home, release string, machine uint16) string {
	t.Helper()
	put(t, filepath.Join(home, "release"), release)
	bin := filepath.Join(home, "bin", "java.exe")
	put(t, bin, fixturePE(machine))
	resolved, err := filepath.EvalSymlinks(bin)
	must(t, err)
	return resolved
}

func isolateWindowsJava(t *testing.T) {
	t.Helper()
	for _, key := range []string{"ProgramFiles", "ProgramFiles(x86)", "APPDATA", "LOCALAPPDATA", "JAVA_HOME", "PATH"} {
		t.Setenv(key, t.TempDir())
	}
}

func TestWindowsJavaSourcesAndArchitecture(t *testing.T) {
	isolateWindowsJava(t)
	root := t.TempDir()
	dirs := []string{filepath.Join(root, "first"), filepath.Join(root, "second")}
	t.Setenv("PATH", filepath.Join(dirs[0], "bin")+string(os.PathListSeparator)+filepath.Join(dirs[1], "bin"))
	dirs = append(dirs, os.Getenv("JAVA_HOME"))
	for _, vendor := range []string{"Java", "Eclipse Adoptium", "Microsoft", "Zulu", "BellSoft", "Amazon Corretto"} {
		dirs = append(dirs, filepath.Join(os.Getenv("ProgramFiles"), vendor, "jdk-17"))
	}
	const release = "JAVA_VERSION=\"17.0.13\"\r\n"
	want := map[string]string{}
	for _, dir := range dirs {
		want[fixtureWindowsJRE(t, dir, release, pe.IMAGE_FILE_MACHINE_AMD64)] = "本机"
	}
	for _, dir := range []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Minecraft Launcher", "runtime", "java-runtime-gamma", "windows-x64", "java-runtime-gamma"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Packages", "Microsoft.4297127D64EC6_8wekyb3d8bbwe", "LocalCache", "Local", "runtime", "java-runtime-delta", "windows-x64", "java-runtime-delta"),
		filepath.Join(os.Getenv("APPDATA"), ".minecraft", "runtime", "jre-x64"),
	} {
		want[fixtureWindowsJRE(t, dir, release, pe.IMAGE_FILE_MACHINE_AMD64)] = "Minecraft 启动器"
	}
	windowsJavaCandidates(func(bin, source string) {
		r, ok := windowsTemurin.javaAt(bin, source)
		if ok {
			if want[r.Path] != r.Source || r.Arch != "x86_64" || r.Major != 17 {
				t.Errorf("识别结果错误：%+v", r)
			}
			delete(want, r.Path)
		}
	})
	if len(want) != 0 {
		t.Fatal("未覆盖的来源", want)
	}
	old := fixtureWindowsJRE(t, t.TempDir(), "JAVA_VERSION=\"1.8.0_51\"\nOS_ARCH=\"x86\"\n", pe.IMAGE_FILE_MACHINE_I386)
	if r, ok := windowsTemurin.javaAt(old, "本机"); !ok || r.Arch != "x86" || r.Major != 8 {
		t.Fatal(r, ok)
	}
	wrong := fixtureWindowsJRE(t, t.TempDir(), release+"OS_ARCH=\"amd64\"\r\n", pe.IMAGE_FILE_MACHINE_ARM64)
	if _, ok := windowsTemurin.javaAt(wrong, "本机"); ok {
		t.Fatal("release 的架构与 PE 不符")
	}
}

type javaZipEntry struct {
	name, data string
	mode       fs.FileMode
}

func javaZip(t *testing.T, entries ...javaZipEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(e.mode)
		f, err := z.CreateHeader(h)
		must(t, err)
		_, err = f.Write([]byte(e.data))
		must(t, err)
	}
	must(t, z.Close())
	return b.Bytes()
}

func TestWindowsJavaZipRejectsUnsafeEntries(t *testing.T) {
	for _, e := range []javaZipEntry{
		{"../escape", "x", 0600}, {"/absolute", "x", 0600}, {`a\..\escape`, "x", 0600},
		{"C:/escape", "x", 0600}, {"file:stream", "x", 0600}, {".. /escape", "x", 0600},
		{"jdk/link", "../outside", fs.ModeSymlink | 0700}, {"jdk/pipe", "", fs.ModeNamedPipe | 0600},
	} {
		root := t.TempDir()
		out := filepath.Join(root, "stage")
		must(t, os.Mkdir(out, 0700))
		file := filepath.Join(root, "java.zip")
		must(t, os.WriteFile(file, javaZip(t, e), 0600))
		if err := extractJava(t.Context(), file, out); err == nil || exists(filepath.Join(root, "escape")) {
			t.Fatal("接受了非法 ZIP 条目", e.name, err)
		}
	}
}

func TestInstallWindowsTemurin(t *testing.T) {
	const release = "JAVA_VERSION=\"17.0.13\"\r\nOS_ARCH=\"amd64\"\r\n"
	for _, tc := range []struct{ name, kind, failure string }{
		{"JRE", "jre", ""}, {"JDK兜底", "jdk", ""}, {"JRE清单为空", "jdk", ""}, {"上游故障", "jre", "network"},
		{"摘要错误", "jre", "checksum"}, {"包内版本错误", "jre", "version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := release
			if tc.failure == "version" {
				meta = strings.ReplaceAll(meta, "17.0.13", "21.0.1")
			}
			archive := javaZip(t, javaZipEntry{"jdk-17/bin/", "", fs.ModeDir | 0700}, javaZipEntry{"jdk-17/release", meta, 0600}, javaZipEntry{"jdk-17/bin/java.exe", fixturePE(pe.IMAGE_FILE_MACHINE_AMD64), 0600})
			file := transferFile(archive)
			if tc.failure == "checksum" {
				file.SHA256 = strings.Repeat("0", 64)
			}
			file.URL = "https://github.com/adoptium/temurin17-binaries/releases/download/jdk-17/OpenJDK17U-" + tc.kind + "_x64_windows_hotspot_17.zip"
			var kinds []string
			var downloads int
			mockOfficialTransfer(t, func(req *http.Request) (*http.Response, error) {
				if req.URL.Hostname() == "api.adoptium.net" {
					q := req.URL.Query()
					kind := q.Get("image_type")
					kinds = append(kinds, kind)
					if q.Get("os") != "windows" || q.Get("architecture") != "x64" || q.Get("vendor") != "eclipse" {
						t.Errorf("Windows 软件包查询错误 %s", req.URL)
					}
					if tc.failure == "network" {
						return transferResponse(req, http.StatusServiceUnavailable, nil), nil
					}
					if kind != tc.kind {
						if tc.name == "JRE清单为空" {
							return transferResponse(req, http.StatusOK, []byte("[]")), nil
						}
						return transferResponse(req, http.StatusNotFound, nil), nil
					}
					json := fmt.Sprintf(`[{"binary":{"architecture":"x64","os":"windows","image_type":%q,"package":{"link":%q,"size":%d,"checksum":%q}},"version":{"major":17}}]`, kind, file.URL, len(archive), file.SHA256)
					return transferResponse(req, 200, []byte(json)), nil
				}
				if req.URL.String() != file.URL {
					t.Errorf("下载目标错误 %s", req.URL)
				}
				downloads++
				return transferResponse(req, 200, archive), nil
			})
			home := t.TempDir()
			got, err := windowsTemurin.install(t.Context(), home, 17, nil)
			wantKinds := []string{"jre"}
			if tc.kind == "jdk" {
				wantKinds = append(wantKinds, "jdk")
			}
			if !slices.Equal(kinds, wantKinds) {
				t.Fatal("软件包类型查询顺序", kinds)
			}
			if tc.failure != "" {
				if err == nil || exists(filepath.Join(home, "runtimes", "java-17")) || tc.failure == "checksum" && !errors.Is(err, errDownloadChecksum) {
					t.Fatal("校验失败的文件未被拒绝", err)
				}
				if tc.failure == "network" && (downloads != 0 || !strings.Contains(err.Error(), "503")) {
					t.Fatal("上游故障应直接返回原始 HTTP 状态", err, downloads)
				}
				return
			}
			must(t, err)
			if got.Major != 17 || got.Arch != "x86_64" || got.Source != "面板下载" || !exists(got.Path) {
				t.Fatal(got)
			}
			again, err := windowsTemurin.install(t.Context(), home, 17, nil)
			must(t, err)
			if again != got || downloads != 1 {
				t.Fatal("同一套 Java 应可复用", again, downloads)
			}
		})
	}
}

func TestSelectedJavaChildFixture(t *testing.T) {
	if os.Getenv("MC_PANEL_TEST_JAVA_CHILD") != "1" {
		t.Skip("仅供 Windows 批处理子进程测试")
	}
	exe, err := os.Executable()
	must(t, err)
	fmt.Println("executable=" + exe)
	fmt.Println("home=" + os.Getenv("JAVA_HOME"))
	fmt.Println("first=" + filepath.SplitList(os.Getenv("PATH"))[0])
}

func TestWindowsBatchExecSelectedJava(t *testing.T) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		t.Skip("需要 Windows x64 的 cmd.exe")
	}
	exe, err := os.Executable()
	must(t, err)
	program, err := os.ReadFile(exe)
	must(t, err)
	home := filepath.Join(t.TempDir(), "selected JRE")
	bin := filepath.Join(home, "bin")
	must(t, os.MkdirAll(bin, 0700))
	selected := filepath.Join(bin, "java.exe")
	must(t, os.WriteFile(selected, program, 0700))
	// 父进程的 java 故意失败，能正常运行探针即证明了 cmd.exe 的实际查找顺序。
	parentHome := t.TempDir()
	put(t, filepath.Join(parentHome, "bin", "java.cmd"), "@exit /b 91\r\n")
	parentPath := filepath.Join(parentHome, "bin") + ";" + filepath.Join(os.Getenv("SystemRoot"), "System32")
	t.Setenv("PATH", parentPath)
	t.Setenv("JAVA_HOME", parentHome)
	game := t.TempDir()
	script := filepath.Join(game, "run.bat")
	const body = "@echo off\r\njava -test.run=TestSelectedJavaChildFixture\r\nexit /b %errorlevel%\r\n"
	put(t, script, body)
	g := &localGame{root: game, args: []string{script}, edition: "java"}
	cmd, err := g.javaServerCommand(&javaRuntime{Path: selected})
	must(t, err)
	cmd.Dir = game
	cmd.Env = append(cmd.Env, "MC_PANEL_TEST_JAVA_CHILD=1")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("运行批处理探针：%v\n%s", err, output)
	}
	lines := strings.Split(strings.ReplaceAll(string(output), "\r\n", "\n"), "\n")
	for _, line := range []string{"executable=" + selected, "home=" + home, "first=" + bin} {
		if !slices.ContainsFunc(lines, func(actual string) bool { return strings.EqualFold(actual, line) }) {
			t.Fatalf("子进程缺少 %q：%s", line, output)
		}
	}
	if os.Getenv("PATH") != parentPath || os.Getenv("JAVA_HOME") != parentHome || read(t, script) != body {
		t.Fatal("批处理或父进程环境发生变化")
	}
}

func TestForgeBatchJavaAndChildEnvironment(t *testing.T) {
	root := t.TempDir()
	const script = "@echo off\r\nREM Forge 启动脚本\r\njava @user_jvm_args.txt @libraries/net/minecraftforge/forge/1.20.1-47.2.0/win_args.txt %*\r\npause\r\n"
	for _, tc := range []struct {
		script, want string
		known, fixed bool
	}{
		{script, "", true, false},
		{`@CALL JaVa.ExE -jar server.jar`, "", true, false},
		{`"%JAVA_HOME%\bin\java.exe" -jar server.jar`, "", true, false},
		{"set \"JAVA_HOME=%~dp0local jre\"\r\n" + `"%JAVA_HOME%\bin\java.exe" -jar server.jar`, filepath.Join(root, "local jre", "bin", "java.exe"), true, true},
		{`"%~dp0local jre\bin\java.exe" -jar server.jar`, filepath.Join(root, "local jre", "bin", "java.exe"), true, true},
		{`echo java -jar server.jar`, "", false, false},
	} {
		known, bin, fixed := batchJava(root, tc.script, false)
		if known != tc.known || bin != tc.want || fixed != tc.fixed {
			t.Fatal(tc.script, known, bin, fixed)
		}
	}
	home := filepath.Join(root, "panel jre")
	selected := javaRuntime{Path: filepath.Join(home, "bin", "java.exe"), Arch: "x86_64", Major: 17}
	path := filepath.Join(root, "run.bat")
	put(t, path, script)
	g := &localGame{root: root, args: []string{path, "nogui"}, edition: "java"}
	oldPath := os.Getenv("PATH")
	cmd, err := g.javaServerCommand(&selected)
	must(t, err)
	if !slices.Contains(cmd.Environ(), "PATH="+filepath.Dir(selected.Path)+string(os.PathListSeparator)+oldPath) || !slices.Contains(cmd.Environ(), "JAVA_HOME="+home) || os.Getenv("PATH") != oldPath || read(t, path) != script {
		t.Fatal("所选 Java 只应更改批处理子进程的环境")
	}
	for _, current := range []*javaRuntime{nil, {Version: "1.8.0", Major: 8, Arch: "x86_64"}, {Version: "17", Major: 17, Arch: "arm64"}} {
		s := javaStatusInfo{Current: current, NativeArch: "x86_64", Required: requiredJava("1.20.1")}
		if _, err := s.forStart(); err == nil || !strings.Contains(err.Error(), "需要 Java 17") || !strings.Contains(err.Error(), "设置 → 服务端资料 → Java") {
			t.Fatal("缺少用户可操作的错误说明", err)
		}
	}
}

func TestWindowsJavaManagerAndForgePreflight(t *testing.T) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		t.Skip("Windows 原生实例绑定与请求门控")
	}
	if canProvision || !canManageJava {
		t.Fatal("Windows Java 管理与新建向导的能力应分开")
	}
	m := &instanceManager{port: 8765}
	for _, endpoint := range []string{"defaults", "versions", "loaders", "validate", "create", "java"} {
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/api/provision/"+endpoint, nil))
		if endpoint == "java" {
			if rec.Code != 409 {
				t.Fatal("Java 接口应要求选服", rec.Code, rec.Body)
			}
		} else if rec.Code != 400 || !strings.Contains(rec.Body.String(), "新建服务端目前支持") {
			t.Fatal("Windows 新建接口未关闭", endpoint, rec.Code)
		}
	}
	isolateWindowsJava(t)
	game := t.TempDir()
	put(t, filepath.Join(game, "run.bat"), "@echo off\r\njava @user_jvm_args.txt @libraries/net/minecraftforge/forge/1.20.1-47.2.0/win_args.txt %*\r\npause\r\n")
	g, err := bindGame(game)
	must(t, err)
	g.panelHome = t.TempDir()
	if _, err := g.preflightJava(t.Context()); err == nil || !strings.Contains(err.Error(), "需要 Java 17") {
		t.Fatal("Forge 缺少 Java 时需要在启动前拦截", err)
	}
	bin := fixtureWindowsJRE(t, os.Getenv("JAVA_HOME"), "JAVA_VERSION=\"17.0.13\"\r\n", pe.IMAGE_FILE_MACHINE_AMD64)
	current, err := g.preflightJava(t.Context())
	must(t, err)
	if current == nil || current.Path != bin {
		t.Fatal("未选择 Windows Java 17", current)
	}
	old := fixtureWindowsJRE(t, t.TempDir(), "JAVA_VERSION=\"1.8.0_51\"\r\n", pe.IMAGE_FILE_MACHINE_AMD64)
	put(t, filepath.Join(game, "paper-1.20.1-1.jar"), "fixture")
	put(t, filepath.Join(game, ".mc-panel", "launch.json"), encode(t, launchConfig{Edition: "java", Command: []string{old, "-jar", "paper-1.20.1-1.jar"}}))
	g, err = bindGame(game)
	must(t, err)
	g.panelHome = t.TempDir()
	if _, err = g.preflightJava(t.Context()); err == nil || !strings.Contains(err.Error(), "当前为 Java 1.8.0_51") || !strings.Contains(err.Error(), "launch.json") {
		t.Fatal("launch.json 应检查其实际指定的 Java", err)
	}
}
