package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type catalogTestTransport map[string][]byte

func (files catalogTestTransport) addFabricJar(rel string, data []byte) {
	files[fabricMaven+rel] = data
	files[fabricMaven+rel+".sha256"] = fmt.Appendf(nil, "%x\n", sha256.Sum256(data))
}

func (files catalogTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	b, ok := files[req.URL.String()]
	if !ok {
		return nil, fmt.Errorf("unexpected upstream request %s", req.URL)
	}
	if req.URL.String() == paperCatalog {
		if req.Method != "POST" {
			return nil, fmt.Errorf("Paper GraphQL method %s", req.Method)
		}
		body, err := io.ReadAll(req.Body)
		if err != nil || !bytes.Contains(body, []byte("channels:[STABLE]")) {
			return nil, fmt.Errorf("invalid Paper stable-build query: %v", err)
		}
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(b)), ContentLength: int64(len(b)), Request: req}, nil
}

func TestOfficialServerCatalogAndDownloads(t *testing.T) {
	files := catalogTestTransport{}
	old := officialClient
	officialClient = &http.Client{Transport: files}
	t.Cleanup(func() { officialClient = old })
	ctx := context.Background()
	manager := instanceManager{ctx: ctx}
	vanillaJar := []byte("official vanilla jar")
	vanillaURL := mojangFiles + "/v1/objects/vanilla/server.jar"
	files[vanillaURL] = vanillaJar
	manifest := []mojangGame{{ID: "26.4-rc-1", Type: "snapshot"}}
	for _, v := range []struct {
		id   string
		java int
	}{{"26.3", 25}, {"1.21.1", 21}, {"1.0", 8}} {
		url := mojangCatalog + "/" + v.id + ".json"
		data := []byte(fmt.Sprintf(`{"id":%q,"javaVersion":{"majorVersion":%d},"downloads":{"server":{"url":%q,"size":%d,"sha1":"%x"}}}`,
			v.id, v.java, vanillaURL, len(vanillaJar), sha1.Sum(vanillaJar)))
		manifest = append(manifest, mojangGame{v.id, "release", url, fmt.Sprintf("%x", sha1.Sum(data))})
		files[url] = data
	}
	files[mojangCatalog+"/mc/game/version_manifest_v2.json"] = []byte(encode(t, object{"versions": manifest}))
	paperURL := paperFiles + "/paper.jar"
	files[paperURL] = addonJar(t, map[string]string{"META-INF/download-context": fmt.Sprintf("%x\t%s\tmojang_26.3.jar", sha256.Sum256(vanillaJar), vanillaURL)})
	files[paperCatalog] = []byte(fmt.Sprintf(`{"data":{"project":{"versions":{"edges":[{"node":{"key":"26.3","builds":{"edges":[{"node":{"number":273,"download":{"url":%q,"size":%d,"checksums":{"sha256":"%x"}}}}]}}},{"node":{"key":"1.21.1","builds":{"edges":[]}}}]}}}}`,
		paperURL, len(files[paperURL]), sha256.Sum256(files[paperURL])))
	files[fabricCatalog+"/game"] = []byte(`[{"version":"26.4-rc-1","stable":false},{"version":"26.3","stable":true}]`)
	files[fabricCatalog+"/loader/26.3"] = []byte(`[{"loader":{"version":"0.21.0"}},{"loader":{"version":"0.20.2","stable":true}},{"loader":{"version":"0.11.0"}}]`)
	const loaderMain = "net.fabricmc.loader.impl.launch.server.FabricServerLauncher"
	const asmRel = "org/ow2/asm/asm/9.10.1/asm-9.10.1.jar"
	const loaderRel = "net/fabricmc/fabric-loader/0.20.2/fabric-loader-0.20.2.jar"
	asm := []byte("approved release library")
	files.addFabricJar(asmRel, asm)
	for _, loader := range []string{"0.20.2", "0.21.0"} {
		files[fabricCatalog+"/loader/26.3/"+loader+"/server/json"] = fmt.Appendf(nil, `{"id":"fabric-loader-%s-26.3","inheritsFrom":"26.3","mainClass":"net.fabricmc.loader.impl.launch.knot.KnotServer","libraries":[{"name":"org.ow2.asm:asm:9.10.1","url":%q,"sha256":"%x","size":%d},{"name":"net.fabricmc:fabric-loader:%s","url":%q}]}`, loader, fabricMaven, sha256.Sum256(asm), len(asm), loader, fabricMaven)
		files.addFabricJar("net/fabricmc/fabric-loader/"+loader+"/fabric-loader-"+loader+".jar", addonJar(t, map[string]string{
			"META-INF/MANIFEST.MF": "Main-Class: " + loaderMain + "\n",
			"fabric.mod.json":      fmt.Sprintf(`{"id":"fabricloader","version":%q}`, loader),
		}))
	}
	files[neoCatalog+"/maven-metadata.xml"] = []byte(`<metadata><versioning><versions>
		<version>21.1.265</version><version>26.3.0.119</version><version>21.1.300-beta</version>
		<version>21.1.99</version><version>26.4.0.0-alpha.1+snapshot-1</version>
	</versions></versioning></metadata>`)
	neoURL := neoCatalog + "/21.1.265/neoforge-21.1.265-installer.jar"
	files[neoURL] = []byte("NeoForge installer")
	files[neoURL+".sha256"] = fmt.Appendf(nil, "%x", sha256.Sum256(files[neoURL]))

	for _, tc := range []struct {
		engine, requested, wantGame, wantLoader, cache string
		java                                           int
	}{
		{"vanilla", "", "26.3", "", "", 25},
		{"paper", "", "26.3", "", "cache/mojang_26.3.jar", 25},
		{"fabric", "", "26.3", "0.20.2", ".fabric/server/26.3-server.jar", 25},
		{"neoforge", "1.21.1", "1.21.1", "21.1.265", "libraries/net/minecraft/server/1.21.1/server-1.21.1.jar", 21},
	} {
		t.Run(tc.engine, func(t *testing.T) {
			r, err := manager.resolveServerRelease(ctx, tc.engine, tc.requested, "")
			must(t, err)
			if r.Game != tc.wantGame || r.Loader != tc.wantLoader || r.JavaMajor != tc.java {
				t.Fatal(r)
			}
			dir := t.TempDir()
			var progress downloadProgress
			cacheRoot := filepath.Join(t.TempDir(), "downloads")
			must(t, r.download(ctx, dir, cacheRoot, func(p downloadProgress) { progress = p }))
			expected := int64(len(files[r.file.URL]))
			if tc.engine == "fabric" {
				expected += int64(len(asm) + len(files[fabricMaven+loaderRel]))
			}
			if tc.cache != "" {
				body, err := os.ReadFile(filepath.Join(dir, tc.cache))
				must(t, err)
				if !bytes.Equal(body, vanillaJar) {
					t.Fatal("missing cached Mojang jar")
				}
				expected += int64(len(vanillaJar))
			}
			if progress.Total != expected || progress.Downloaded != expected {
				t.Fatal(progress, expected)
			}
			if tc.engine != "neoforge" {
				args, err := r.install(ctx, dir, "", nil)
				must(t, err)
				want := []string{"-jar", r.jar, "nogui"}
				if tc.engine == "fabric" {
					want = []string{"-cp", "libraries/" + asmRel + string(os.PathListSeparator) + "libraries/" + loaderRel, loaderMain, "nogui"}
					if read(t, filepath.Join(dir, "fabric-server-launcher.properties")) != "serverJar=.fabric/server/26.3-server.jar\n" {
						t.Fatal("wrong vanilla path")
					}
				}
				if !slices.Equal(args, want) {
					t.Fatal(args)
				}
			}
		})
	}
	for _, tc := range []struct{ engine, game, loader string }{
		{"vanilla", "26.4-rc-1", ""}, {"vanilla", "1.0", ""}, {"paper", "1.21.1", ""},
		{"fabric", "26.3", "0.11.0"}, {"neoforge", "1.21.1", "26.3.0.119"},
	} {
		if _, err := manager.resolveServerRelease(ctx, tc.engine, tc.game, tc.loader); err == nil {
			t.Error("accepted unsupported selection", tc)
		}
	}
	neo, err := listServerCatalog(ctx, "neoforge", "1.21.1")
	must(t, err)
	if !slices.Equal(neo.Loaders, []string{"21.1.265", "21.1.99", "21.1.300-beta"}) {
		t.Fatal(neo.Loaders)
	}
	if _, err := manager.resolveServerRelease(ctx, "fabric", "26.3", "0.21.0"); err != nil {
		t.Fatal("cannot override loader", err)
	}
	files[mojangCatalog+"/26.3.json"] = append(files[mojangCatalog+"/26.3.json"], ' ')
	if _, err := manager.resolveServerRelease(ctx, "vanilla", "26.3", ""); err == nil || !strings.Contains(err.Error(), "SHA-1") {
		t.Fatal("accepted changed version metadata", err)
	}
}

func TestNeoForgeInstallerUsesChosenJavaAndChecksItsOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX Java test executable")
	}
	r := serverRelease{Engine: "neoforge", Game: "1.21.1", Loader: "21.1.265", jar: "neoforge-21.1.265-installer.jar"}
	dir, javaHome := t.TempDir(), t.TempDir()
	java := filepath.Join(javaHome, "bin", "java")
	must(t, os.Mkdir(filepath.Dir(java), 0700))
	write := func(script string) { must(t, os.WriteFile(java, []byte("#!/bin/sh\n"+script), 0700)) }
	write("echo dependency-download-failed >&2\nexit 12\n")
	if _, err := r.install(context.Background(), dir, java, nil); err == nil || !strings.Contains(err.Error(), "dependency-download-failed") {
		t.Fatal("missing installer diagnostics", err)
	}
	write("exit 0\n")
	if _, err := r.install(context.Background(), dir, java, nil); err == nil {
		t.Fatal("accepted missing installer output")
	}
	argFile := "libraries/net/neoforged/neoforge/21.1.265/unix_args.txt"
	write(`set -eu
test "$JAVA_HOME/bin/java" = "$0"
test "$2" = "-jar" && test "$3" = "neoforge-21.1.265-installer.jar" && test "$4" = "--installServer"
mkdir -p libraries/net/neoforged/neoforge/21.1.265
echo '# optional JVM flags' > user_jvm_args.txt
echo foo > libraries/net/neoforged/neoforge/21.1.265/unix_args.txt
`)
	args, err := r.install(context.Background(), dir, java, nil)
	must(t, err)
	if !slices.Equal(args, []string{"@user_jvm_args.txt", "@" + argFile, "nogui"}) {
		t.Fatal(args)
	}
}

func TestFabricDownloadsVerifiedLegacyMappings(t *testing.T) {
	const profileURL = fabricCatalog + "/loader/1.21.1/0.20.1/server/json"
	const mapping = "net/fabricmc/intermediary/1.21.1/intermediary-1.21.1.jar"
	const loader = "net/fabricmc/fabric-loader/0.20.1/fabric-loader-0.20.1.jar"
	const main = "net.fabricmc.loader.impl.launch.server.FabricServerLauncher"
	profile := fmt.Sprintf(`{"id":"fabric-loader-0.20.1-1.21.1","inheritsFrom":"1.21.1","mainClass":"net.fabricmc.loader.impl.launch.knot.KnotServer","libraries":[{"name":"net.fabricmc:intermediary:1.21.1","url":%q},{"name":"net.fabricmc:fabric-loader:0.20.1","url":%q}]}`, fabricMaven, fabricMaven)
	files := catalogTestTransport{profileURL: []byte(profile)}
	old := officialClient
	officialClient = &http.Client{Transport: files}
	t.Cleanup(func() { officialClient = old })
	files.addFabricJar(mapping, addonJar(t, map[string]string{"mappings/mappings.tiny": "v1\tofficial\tintermediary\n"}))
	files.addFabricJar(loader, addonJar(t, map[string]string{"META-INF/MANIFEST.MF": "Main-Class: " + main + "\n"}))
	vanilla := transferFile([]byte("Mojang"))
	files[vanilla.URL] = []byte("Mojang")
	ctx := context.Background()
	p, err := readFabricProfile(ctx, "1.21.1", "0.20.1")
	must(t, err)
	r := serverRelease{Engine: "fabric", Game: "1.21.1", Loader: "0.20.1", vanilla: vanilla, fabric: p}
	dir, cache := t.TempDir(), t.TempDir()
	must(t, r.download(ctx, dir, cache, nil))
	args, err := r.install(ctx, dir, "", nil)
	must(t, err)
	want := []string{"-cp", "libraries/" + mapping + string(os.PathListSeparator) + "libraries/" + loader, main, "nogui"}
	if !slices.Equal(args, want) || read(t, filepath.Join(dir, "libraries", mapping)) != string(files[fabricMaven+mapping]) {
		t.Fatal("missing verified mappings from launch", args)
	}

	files[fabricMaven+mapping] = []byte("changed artifact")
	if err := r.download(ctx, t.TempDir(), cache, nil); !errors.Is(err, errDownloadChecksum) {
		t.Fatal("accepted a mapping that differs from its official checksum", err)
	}
	for _, bad := range []struct{ from, to, want string }{
		{fabricMaven, "https://other.invalid/", "仓库"},
		{"intermediary:1.21.1", "intermediary:1.21", "映射坐标"},
		{"intermediary:1.21.1", "intermediary:../../outside", "库坐标"},
		{`"url":`, `"sha256":"wrong","url":`, "SHA-256"},
	} {
		files[profileURL] = []byte(strings.Replace(profile, bad.from, bad.to, 1))
		if _, err := readFabricProfile(ctx, "1.21.1", "0.20.1"); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Fatal(bad.to, err)
		}
	}
	files[profileURL] = []byte(profile)
	files[fabricMaven+loader+".sha256"] = []byte("unusable")
	if _, err := readFabricProfile(ctx, "1.21.1", "0.20.1"); err == nil || !strings.Contains(err.Error(), "net.fabricmc:fabric-loader:0.20.1") {
		t.Fatal("accepted a loader without a valid official checksum", err)
	}
}

type catalogInterruptedRanges struct {
	data     []byte
	complete bool
	sent     atomic.Int64
}

func (s *catalogInterruptedRanges) RoundTrip(req *http.Request) (*http.Response, error) {
	var from, to int
	if _, err := fmt.Sscanf(req.Header.Get("Range"), "bytes=%d-%d", &from, &to); err != nil {
		return nil, err
	}
	data := s.data[from : to+1]
	size := len(data)
	if size != 1 {
		if !s.complete {
			data = data[:size/2]
		}
		s.sent.Add(int64(len(data)))
	}
	header := http.Header{}
	header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, len(s.data)))
	header.Set("ETag", `"fixed"`)
	return &http.Response{StatusCode: 206, Request: req, Header: header, ContentLength: int64(size), Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func TestServerDownloadResumesAcrossStagingDirectories(t *testing.T) {
	upstream := &catalogInterruptedRanges{data: bytes.Repeat([]byte("abcdefgh"), 2048)}
	old := officialClient
	officialClient = &http.Client{Transport: upstream}
	t.Cleanup(func() { officialClient = old })
	f := officialFile{URL: mojangFiles + "/test.jar", Size: int64(len(upstream.data)), SHA1: fmt.Sprintf("%x", sha1.Sum(upstream.data))}
	r := serverRelease{Engine: "vanilla", jar: "minecraft_server.jar", file: f, vanilla: f}
	cache, failed, next := t.TempDir(), t.TempDir(), t.TempDir()
	artifact := filepath.Join(cache, fmt.Sprintf("%x", sha256.Sum256([]byte(f.URL))))
	if err := r.download(context.Background(), failed, cache, nil); err == nil {
		t.Fatal("expected interrupted transfer")
	}
	must(t, os.RemoveAll(failed))
	_, err := os.Stat(filepath.Join(artifact+".parts", "state.json"))
	must(t, err)
	// 已有进程持锁时，取消等待不能删除另一进程的断点。
	lock, err := os.OpenFile(artifact+".lock", os.O_RDWR, 0600)
	must(t, err)
	locked, err := tryFileLock(lock)
	must(t, err)
	if !locked {
		t.Fatal("lock was not released")
	}
	wait, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	err = r.download(wait, next, cache, nil)
	cancel()
	must(t, lock.Close())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("did not serialize shared artifact", err)
	}
	upstream.complete = true
	upstream.sent.Store(0)
	must(t, r.download(context.Background(), next, cache, nil))
	data, err := os.ReadFile(filepath.Join(next, r.jar))
	must(t, err)
	if !bytes.Equal(data, upstream.data) || upstream.sent.Load() >= int64(len(data)) {
		t.Fatal("did not resume verified file", upstream.sent.Load(), len(data))
	}
	if _, err := os.Stat(artifact + ".parts"); !os.IsNotExist(err) {
		t.Fatal("completed parts remain", err)
	}
	upstream.complete = false
	if err := r.download(context.Background(), next, cache, nil); err == nil {
		t.Fatal("expected a second interruption")
	}
	ctx, stop := context.WithCancelCause(context.Background())
	stop(errDownloadCanceled)
	err = r.download(ctx, next, cache, nil)
	if !errors.Is(err, errDownloadCanceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(artifact + ".parts"); !os.IsNotExist(err) {
		t.Fatal("canceled parts remain", err)
	}
}
