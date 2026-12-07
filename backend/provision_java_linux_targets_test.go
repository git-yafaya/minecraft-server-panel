package main

import (
	"archive/tar"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func fixtureELF(t *testing.T, machine elf.Machine) string {
	t.Helper()
	h := elf.Header64{Type: uint16(elf.ET_DYN), Machine: uint16(machine), Version: 1, Ehsize: 64}
	copy(h.Ident[:], elf.ELFMAG)
	h.Ident[elf.EI_CLASS], h.Ident[elf.EI_DATA], h.Ident[elf.EI_VERSION] = byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), 1
	b, err := binary.Append(nil, binary.LittleEndian, h)
	must(t, err)
	return string(b)
}

func TestLinuxJavaSources(t *testing.T) {
	for _, mode := range []string{"default", "SDKMAN_DIR", "SDKMAN_CANDIDATES_DIR"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("HOME", root)
			t.Setenv("USERPROFILE", root)
			t.Setenv("SDKMAN_DIR", "")
			t.Setenv("SDKMAN_CANDIDATES_DIR", "")
			sdk := filepath.Join(root, ".sdkman", "candidates")
			switch mode {
			case "SDKMAN_DIR":
				t.Setenv(mode, filepath.Join(root, "custom sdk"))
				sdk = filepath.Join(os.Getenv(mode), "candidates")
			case "SDKMAN_CANDIDATES_DIR":
				t.Setenv("SDKMAN_DIR", filepath.Join(root, "unused"))
				sdk = filepath.Join(root, "custom candidates")
				t.Setenv(mode, sdk)
			}
			system := filepath.Join(root, "jvm")
			t.Setenv("JAVA_HOME", filepath.Join(root, "home"))
			first, second := filepath.Join(root, "path1", "bin"), filepath.Join(root, "path2", "bin")
			t.Setenv("PATH", first+string(os.PathListSeparator)+second)
			want := map[string]bool{}
			for _, home := range []string{os.Getenv("JAVA_HOME"), filepath.Dir(first), filepath.Dir(second), filepath.Join(system, "java-17"), filepath.Join(system, "java-8", "jre"), filepath.Join(sdk, "java", "21-tem")} {
				bin := filepath.Join(home, "bin", "java")
				put(t, bin, "fixture")
				want[bin] = true
			}
			linuxJavaCandidates(system, func(bin, source string) {
				if exists(bin) {
					if source != "本机" || !want[bin] {
						t.Errorf("意外候选 %s %s", source, bin)
					}
					delete(want, bin)
				}
			})
			if len(want) > 0 {
				t.Fatal("遗漏来源", want)
			}
		})
	}
}

func TestLinuxTemurinTargets(t *testing.T) {
	for _, tc := range []struct {
		goarch, apiArch, native string
		machine, other          elf.Machine
	}{
		{"amd64", "x64", "x86_64", elf.EM_X86_64, elf.EM_AARCH64},
		{"arm64", "aarch64", "arm64", elf.EM_AARCH64, elf.EM_X86_64},
	} {
		t.Run(tc.goarch, func(t *testing.T) {
			p := temurinFor("linux", tc.goarch)
			if p != (temurinTarget{"linux", tc.apiArch, tc.native, "java", ".tar.gz"}) {
				t.Fatal(p)
			}
			path := filepath.Join(t.TempDir(), "java")
			put(t, path, fixtureELF(t, tc.machine))
			if arch := linuxJavaArch(path); arch != tc.native {
				t.Fatalf("ELF 架构为 %q", arch)
			}
			if runtime.GOOS == "windows" {
				return // 下列安装夹具需要 POSIX 执行位。
			}
			for _, variant := range []string{"正确", "清单架构错误", "ELF架构错误", "非ELF", "摘要错误"} {
				t.Run(variant, func(t *testing.T) {
					content := fixtureELF(t, tc.machine)
					manifestArch := p.arch
					switch variant {
					case "清单架构错误":
						manifestArch = "unexpected"
					case "ELF架构错误":
						content = fixtureELF(t, tc.other)
					case "非ELF":
						content = "#!/bin/sh\nexit 0\n"
					}
					release := "JAVA_VERSION=\"1.8.0_442\"\n"
					if variant == "ELF架构错误" || variant == "非ELF" {
						release += fmt.Sprintf("OS_ARCH=%q\n", p.arch)
					}
					tgz := javaTar(t, javaTarEntry{name: "jdk8-jre/release", kind: tar.TypeReg, mode: 0644, data: release}, javaTarEntry{name: "jdk8-jre/bin/java", kind: tar.TypeReg, mode: 0755, data: content})
					data, err := os.ReadFile(tgz)
					must(t, err)
					file := transferFile(data)
					if variant == "摘要错误" {
						file.SHA256 = strings.Repeat("0", 64)
					}
					file.URL = "https://github.com/adoptium/temurin8-binaries/releases/download/jdk8/OpenJDK8U-jre_" + tc.apiArch + "_linux_hotspot_8.tar.gz"
					var downloads int
					mockOfficialTransfer(t, func(req *http.Request) (*http.Response, error) {
						if req.URL.Host == "api.adoptium.net" {
							q := req.URL.Query()
							if req.URL.Path != "/v3/assets/latest/8/hotspot" || q.Get("os") != "linux" || q.Get("architecture") != tc.apiArch || q.Get("image_type") != "jre" || q.Get("vendor") != "eclipse" {
								t.Errorf("错误清单请求 %s", req.URL)
							}
							metadata := fmt.Sprintf(`[{"binary":{"architecture":%q,"os":"linux","image_type":"jre","package":{"link":%q,"size":%d,"checksum":%q}},"version":{"major":8}}]`, manifestArch, file.URL, file.Size, file.SHA256)
							return transferResponse(req, 200, []byte(metadata)), nil
						}
						if req.URL.String() != file.URL {
							t.Errorf("请求了错误软件包 %s", req.URL)
						}
						downloads++
						return transferResponse(req, 200, data), nil
					})
					home := t.TempDir()
					got, err := p.install(t.Context(), home, 8, nil)
					if variant != "正确" {
						if err == nil || exists(filepath.Join(home, "runtimes", "java-8")) ||
							variant == "清单架构错误" && downloads != 0 || variant == "摘要错误" && !errors.Is(err, errDownloadChecksum) {
							t.Fatal("安装未拒绝错误包", err, downloads)
						}
						return
					}
					must(t, err)
					if got.Arch != tc.native || got.Major != 8 || got.Source != "面板下载" {
						t.Fatal("缺少 OS_ARCH 的 JRE 识别错误", got)
					}
					again, err := p.install(t.Context(), home, 8, nil)
					must(t, err)
					if again != got || downloads != 1 {
						t.Fatal("已下载的 JRE 未复用", again, downloads)
					}
				})
			}
		})
	}
}

func TestLinuxJavaManagerAndStart(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("在 Linux amd64/arm64 原生检查实例能力、开服预检和实际子进程环境")
	}
	home := t.TempDir()
	store, err := openInstanceStore(home, 8765)
	must(t, err)
	defer store.close()
	m := instanceManager{port: 8765, store: store}
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/api/"+path, nil))
		return rec
	}
	registry := get("instances")
	var caps map[string]any
	must(t, json.Unmarshal(registry.Body.Bytes(), &caps))
	if registry.Code != 200 || caps["canManageJava"] != true || caps["canProvision"] != false {
		t.Fatal(registry.Code, caps)
	}
	for _, endpoint := range []string{"defaults", "versions", "loaders", "validate", "create"} {
		if rec := get("provision/" + endpoint); rec.Code != 400 || !strings.Contains(rec.Body.String(), "新建服务端目前支持") {
			t.Fatal(endpoint, rec.Code, rec.Body)
		}
	}
	if rec := get("provision/java"); rec.Code != 409 {
		t.Fatal("无实例时应提示先选服", rec.Code, rec.Body)
	}
	// 复制本机 sh 作为可运行的 ELF 探针，实际启动它来检查子进程环境。
	shell, err := os.ReadFile("/bin/sh")
	must(t, err)
	old := fixtureJRE(t, t.TempDir(), "17.0.1", "", string(shell))
	bin := fixtureJRE(t, filepath.Join(t.TempDir(), "Java 21"), "21.0.5", "", string(shell))
	oldHome, selectedHome := filepath.Dir(filepath.Dir(old)), filepath.Dir(filepath.Dir(bin))
	parentPath := filepath.Dir(old) + string(os.PathListSeparator) + filepath.Dir(bin)
	t.Setenv("JAVA_HOME", oldHome)
	t.Setenv("PATH", parentPath)
	game := t.TempDir()
	const jar = "paper-1.21.1-133.jar"
	put(t, filepath.Join(game, jar), "fixture")
	g, err := bindGame(game)
	must(t, err)
	g.panelHome = home
	current, err := g.preflightJava(t.Context())
	must(t, err)
	if current == nil || current.Path != bin {
		t.Fatal("普通 JAR 未使用 PATH 中的兼容 Java", current)
	}
	cmd, err := g.javaServerCommand(current)
	must(t, err)
	if !slices.Equal(cmd.Args, []string{"/usr/bin/env", bin, "-jar", filepath.Join(game, jar), "nogui"}) {
		t.Fatal("普通 JAR 命令错误", cmd.Args)
	}
	m.active = game
	m.sessions = map[string]*managedPanel{game: {panel: &panel{game: game, control: g}}}
	rec := get("provision/java")
	var status javaStatusInfo
	must(t, json.Unmarshal(rec.Body.Bytes(), &status))
	if rec.Code != 200 || status.NativeArch != current.Arch || status.Required != 21 || status.Current == nil || status.Current.Path != bin {
		t.Fatal("绑定实例的 Java 状态接口异常", rec.Code, status)
	}
	must(t, saveJavaSelection(t.Context(), home, game, bin))
	const script = "#!/bin/sh\nexec java -c 'test /proc/$$/exe -ef \"$MC_PANEL_JAVA\" && printf \"%s\\n\" \"$JAVA_HOME\" \"${PATH%%:*}\"'\n"
	path := filepath.Join(game, "start.sh")
	put(t, path, script)
	g, err = bindGame(game)
	must(t, err)
	g.panelHome = home
	current, err = g.preflightJava(t.Context())
	must(t, err)
	if current == nil || current.Path != bin {
		t.Fatal("脚本未读到已选运行环境", current)
	}
	cmd, err = g.javaServerCommand(current)
	must(t, err)
	cmd.Dir = game
	output, err := cmd.CombinedOutput()
	must(t, err)
	if string(output) != selectedHome+"\n"+filepath.Dir(bin)+"\n" || os.Getenv("JAVA_HOME") != oldHome || os.Getenv("PATH") != parentPath || read(t, path) != script {
		t.Fatal("选中的 Java 没有仅在子进程内生效", string(output))
	}
}
