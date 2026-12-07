package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func addonJar(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		entry, err := z.Create(name)
		must(t, err)
		_, err = io.WriteString(entry, files[name])
		must(t, err)
	}
	must(t, z.Close())
	return data.Bytes()
}

func fabricJar(t *testing.T, id, version string) []byte {
	t.Helper()
	return addonJar(t, map[string]string{"fabric.mod.json": encode(t, object{"id": id, "version": version})})
}

func TestAddonMetadataFormats(t *testing.T) {
	var icon bytes.Buffer
	must(t, png.Encode(&icon, image.NewRGBA(image.Rect(0, 0, 220, 110))))
	toml := "modLoader='javafml'\nissueTrackerURL='https://sample.test/issues'\n[[mods]]\nmodId='sample'\ndisplayName='样例'\nauthors='A, B'\nversion='${file.jarVersion}'\ndescription=\"\"\"第一行\n第二行\"\"\"\ndisplayURL='https://sample.test'\nlogoFile='img.png'\n[modproperties.sample]\nsources='https://sample.test/source'\n[[dependencies.sample]]\nmodId='lib'\nversionRange='[2,3)'\nside='CLIENT'\n"
	tests := []struct {
		manifest, kind, loader, content, side, dependency string
	}{
		{"fabric.mod.json", "mods", "Fabric", `{"id":"sample","name":"样例","version":"1.2","description":"第一行\n第二行","authors":["A",{"name":"B"}],"environment":"*","depends":{"lib":[">=2","~3"]},"contact":{"homepage":"https://sample.test","sources":"https://sample.test/source","issues":"https://sample.test/issues"},"icon":{"16":"missing.png","128":"img.png"}}`, "both", "lib >=2 或 ~3（必需）"},
		{"quilt.mod.json", "mods", "Quilt", `{"quilt_loader":{"id":"sample","version":"1.2","metadata":{"name":"样例","description":"第一行\n第二行","contributors":{"A":"Owner","B":"Developer"},"contact":{"homepage":"https://sample.test","sources":"https://sample.test/source","issues":"https://sample.test/issues"},"icon":"img.png"},"depends":[{"id":"lib","versions":{"all":[">=2","<3"]},"optional":true}]},"minecraft":{"environment":"dedicated_server"}}`, "server", "lib （>=2 且 <3）（可选）"},
		{"META-INF/mods.toml", "mods", "Forge", toml + "mandatory=false\n", "", "lib [2,3)（可选，CLIENT）"},
		{"META-INF/neoforge.mods.toml", "mods", "NeoForge", "clientSideOnly=true\n" + toml + "type='required'\n", "client", "lib [2,3)（必需，CLIENT）"},
		{"plugin.yml", "plugins", "Bukkit", "name: sample\nversion: '1.2'\ndescription: |-\n  第一行\n  第二行\nauthors: [A, B]\nwebsite: https://sample.test\nsource: https://sample.test/source\nissues: https://sample.test/issues\nicon: img.png\ndepend: [base]\nsoftdepend: [lib]\n", "", "lib（可选）"},
		{"paper-plugin.yml", "plugins", "Paper", "name: sample\nversion: 1.2\ndescription: |-\n  第一行\n  第二行\nauthor: A\nauthors: [B]\nwebsite: https://sample.test\nsource: https://sample.test/source\nissues: https://sample.test/issues\nicon: img.png\ndependencies:\n  server:\n    lib:\n      required: false\n      load: BEFORE\n", "", "lib（可选，server，BEFORE）"},
	}
	for _, tc := range tests {
		t.Run(tc.loader, func(t *testing.T) {
			raw := addonJar(t, map[string]string{tc.manifest: tc.content, "img.png": icon.String(), "META-INF/MANIFEST.MF": "Manifest-Version: 1.0\r\nImplementation-Version: 1.\r\n 2\r\n\r\n"})
			a, err := addonArchive(bytes.NewReader(raw), int64(len(raw)), tc.kind)
			must(t, err)
			if a.ID != "sample" || a.Version != "1.2" || a.Loader != tc.loader || a.Environment != tc.side || a.Description != "第一行\n第二行" || !slices.Contains(a.Authors, "A") || !slices.Contains(a.Authors, "B") || !slices.Contains(a.Dependencies, tc.dependency) || a.Warning != "" || a.Homepage != "https://sample.test" || a.Source != "https://sample.test/source" || a.Issues != "https://sample.test/issues" {
				t.Fatalf("metadata: %+v", a)
			}
			pic, err := png.Decode(bytes.NewReader(a.icon))
			must(t, err)
			if pic.Bounds().Dx() != 128 || pic.Bounds().Dy() != 64 {
				t.Fatal("uncapped icon", pic.Bounds())
			}
		})
	}
	raw := addonJar(t, map[string]string{"fabric.mod.json": `{"id":"x","version":"1","icon":"../outside.svg","contact":{"homepage":"javascript:alert(1)","sources":"file:///outside","issues":"https://name:password@sample.test/issues"}}`})
	a, err := addonArchive(bytes.NewReader(raw), int64(len(raw)), "mods")
	must(t, err)
	if a.Environment != "" || a.Homepage != "" || a.Source != "" || a.Issues != "" || a.icon != nil {
		t.Fatal("untrusted metadata", a)
	}
}

type addonHTTP struct{ *instanceManager }

func addonTestPanel(t *testing.T) (*panel, *fixtureGame, addonHTTP) {
	t.Helper()
	p, g := testPanel(t)
	put(t, filepath.Join(p.game, "logs/latest.log"), "[main/INFO]: Loading Minecraft 1.21.1 with Fabric Loader 0.16.0\n")
	// 隔离测试从不调用系统废纸篓。回退归档位于当前 t.TempDir()。
	p.addons.systemTrash = func(string) error { return errors.New("fixture unavailable") }
	s := &managedPanel{panel: p, handler: p.instanceHandler(t.Context())}
	h := addonHTTP{&instanceManager{port: p.port, active: p.game, sessions: map[string]*managedPanel{p.game: s}}}
	return p, g, h
}

func (h addonHTTP) call(method, path, typ string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://127.0.0.1:8765/api/addons"+path, body)
	if typ != "" {
		req.Header.Set("Content-Type", typ)
	}
	req.Header.Set("Origin", "http://127.0.0.1:8765")
	req.Header.Set("X-MC-Instance", url.PathEscape(h.active))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func (h addonHTTP) post(t *testing.T, action string, body object) *httptest.ResponseRecorder {
	t.Helper()
	return h.call(http.MethodPost, action, "application/json", strings.NewReader(encode(t, body)))
}

func (h addonHTTP) upload(t *testing.T, kind, name string, data []byte, overwrite bool) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mp := multipart.NewWriter(&buf)
	part, err := mp.CreateFormFile("file", name)
	must(t, err)
	_, err = part.Write(data)
	must(t, err)
	must(t, mp.Close())
	return h.call(http.MethodPost, fmt.Sprintf("/upload?kind=%s&overwrite=%t", kind, overwrite), mp.FormDataContentType(), &buf)
}

func addonStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("HTTP %d, expected %d: %s", w.Code, want, w.Body.String())
	}
}

func TestAddonHTTPFiles(t *testing.T) {
	p, game, h := addonTestPanel(t)
	var buf bytes.Buffer
	must(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	raw := addonJar(t, map[string]string{"fabric.mod.json": `{"id":"sample","version":"1","icon":"logo.png"}`, "logo.png": buf.String()})
	addonStatus(t, h.upload(t, "mods", "demo.jar", raw, false), 200)
	rootDir := filepath.Join(p.game, "mods")
	put(t, filepath.Join(rootDir, "broken.jar"), "broken")
	list := h.call("GET", "?kind=mods", "", nil)
	addonStatus(t, list, 200)
	var payload struct{ Items []addonInfo }
	must(t, json.Unmarshal(list.Body.Bytes(), &payload))
	if len(payload.Items) != 2 || payload.Items[0].Warning == "" || payload.Items[1].Logo == "" || payload.Items[1].SHA1 != fmt.Sprintf("%x", sha1.Sum(raw)) || payload.Items[1].Size != int64(len(raw)) {
		t.Fatal("missing file or detail", payload)
	}
	logo := h.call("GET", strings.TrimPrefix(payload.Items[1].Logo, "/api/addons"), "", nil)
	addonStatus(t, logo, 200)
	if logo.Header().Get("Content-Type") != "image/png" {
		t.Fatal("unsafe icon response", logo.Header())
	}
	if _, err := png.Decode(logo.Body); err != nil {
		t.Fatal(err)
	}
	game.mu.Lock()
	game.online = true
	game.mu.Unlock()
	conf := object{"kind": "mods", "file": "demo.jar", "enabled": false}
	addonStatus(t, h.post(t, "/toggle", conf), 409)
	addonStatus(t, h.post(t, "/delete", conf), 409)
	addonStatus(t, h.upload(t, "mods", "other.jar", raw, false), 409)
	addonStatus(t, h.post(t, "/update", conf), 409)
	game.mu.Lock()
	game.online = false
	game.mu.Unlock()
	if !p.claim() {
		t.Fatal("busy")
	}
	addonStatus(t, h.post(t, "/toggle", conf), 409)
	p.release()
	addonStatus(t, h.post(t, "/toggle", conf), 200)
	disabled := filepath.Join(rootDir, "demo.jar.disabled")
	if read(t, disabled) != string(raw) || exists(filepath.Join(rootDir, "demo.jar")) {
		t.Fatal("toggle changed data")
	}
	next := fabricJar(t, "sample", "2")
	if res := h.upload(t, "mods", "demo.jar", next, false); res.Code != 409 || !strings.Contains(res.Body.String(), "exists") {
		t.Fatal("missing confirmation", res.Body.String())
	}
	addonStatus(t, h.upload(t, "mods", "demo.jar", next, true), 200)
	if read(t, disabled) != string(next) || exists(filepath.Join(rootDir, "demo.jar")) {
		t.Fatal("replacement lost disabled state")
	}
	retired, err := filepath.Glob(filepath.Join(p.game, ".mc-panel", "trash", "*", "demo.jar.disabled"))
	must(t, err)
	if len(retired) != 1 || read(t, retired[0]) != string(raw) {
		t.Fatal("old jar not retained")
	}
	put(t, filepath.Join(rootDir, "demo.jar"), "keep")
	conf["file"], conf["enabled"] = "demo.jar.disabled", true
	addonStatus(t, h.post(t, "/toggle", conf), 409)
	addonStatus(t, h.post(t, "/delete", object{"kind": "mods", "file": "demo.jar"}), 200)
	addonStatus(t, h.post(t, "/toggle", conf), 200)
	if read(t, filepath.Join(rootDir, "demo.jar")) != string(next) || exists(disabled) {
		t.Fatal("re-enable failed")
	}

	root, err := configRoot(p.game)
	must(t, err)
	defer root.Close()
	_, err = p.replaceAddon(root, "mods", "absent.tmp", "demo.jar", "renamed.jar")
	if err == nil || read(t, filepath.Join(rootDir, "demo.jar")) != string(next) || exists(filepath.Join(rootDir, "renamed.jar")) {
		t.Fatal("failed install did not restore original", err)
	}
}

func TestAddonUploadBoundaries(t *testing.T) {
	p, _, h := addonTestPanel(t)
	raw := fabricJar(t, "sample", "1")
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"a.txt", raw}, {"../a.jar", raw}, {"/tmp/a.jar", raw}, {`..\a.jar`, raw},
		{"a.jar", []byte("fake")}, {"fake.jar", []byte("PK\x03\x04fake")}, {"path.jar", addonJar(t, map[string]string{"../a.class": "data"})},
	} {
		addonStatus(t, h.upload(t, "mods", tc.name, tc.data, false), 400)
	}
	for _, kind := range []string{"../mods", "plugins", ""} {
		addonStatus(t, h.upload(t, kind, "x.jar", raw, false), 400)
	}
	req := httptest.NewRequest("POST", "http://127.0.0.1:8765/api/addons/upload?kind=mods", bytes.NewReader(raw))
	req.ContentLength = maxAddonSize + 65537
	req.Header.Set("Origin", "http://127.0.0.1:8765")
	req.Header.Set("X-MC-Instance", url.PathEscape(h.active))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	addonStatus(t, w, 413)
	unparsed := addonJar(t, map[string]string{"fabric.mod.json": "invalid"})
	unknown := addonJar(t, map[string]string{"META-INF/MANIFEST.MF": "Manifest-Version: 1.0\n"})
	for i, data := range [][]byte{unparsed, unknown} {
		res := h.upload(t, "mods", fmt.Sprintf("%d.jar", i), data, false)
		addonStatus(t, res, 200)
		var body struct{ Warning string }
		must(t, json.Unmarshal(res.Body.Bytes(), &body))
		if body.Warning == "" {
			t.Fatal("missing warning")
		}
	}
	for _, tc := range []struct {
		origin, instance string
		code             int
	}{{"http://other.test", p.game, 403}, {"http://127.0.0.1:8765", "stale", 412}} {
		req := httptest.NewRequest("POST", "http://127.0.0.1:8765/api/addons/delete", strings.NewReader(`{"kind":"mods","file":"0.jar"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("X-MC-Instance", url.PathEscape(tc.instance))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		addonStatus(t, w, tc.code)
	}
	addonStatus(t, h.post(t, "/delete", object{"kind": "mods", "file": "../0.jar"}), 400)
	addonStatus(t, h.post(t, "/toggle", object{"kind": "../../", "file": "a.jar", "enabled": false}), 400)
	if !exists(filepath.Join(p.game, "mods", "0.jar")) {
		t.Fatal("protected actions changed files")
	}
}

func TestAddonSymlinkBoundaries(t *testing.T) {
	p, _, h := addonTestPanel(t)
	external := t.TempDir()
	outfile := filepath.Join(external, "outside.jar")
	put(t, outfile, "unchanged")
	dir := filepath.Join(p.game, "mods")
	if err := os.Symlink(external, dir); err != nil {
		t.Skip(err)
	}
	addonStatus(t, h.call("GET", "?kind=mods", "", nil), 400)
	addonStatus(t, h.upload(t, "mods", "outside.jar", fabricJar(t, "m", "1"), true), 400)
	must(t, os.Remove(dir))
	must(t, os.Mkdir(dir, 0700))
	must(t, os.Symlink(outfile, filepath.Join(dir, "outside.jar")))
	addonStatus(t, h.post(t, "/delete", object{"kind": "mods", "file": "outside.jar"}), 400)
	addonStatus(t, h.upload(t, "mods", "outside.jar", fabricJar(t, "m", "1"), true), 400)
	put(t, filepath.Join(dir, "local.jar"), "local")
	must(t, os.MkdirAll(filepath.Join(p.game, ".mc-panel"), 0700))
	must(t, os.Symlink(external, filepath.Join(p.game, ".mc-panel", "trash")))
	addonStatus(t, h.post(t, "/delete", object{"kind": "mods", "file": "local.jar"}), 400)
	if read(t, outfile) != "unchanged" || read(t, filepath.Join(dir, "local.jar")) != "local" {
		t.Fatal("escaped instance directory")
	}
}

type addonZeroReader struct{}

func (addonZeroReader) Read(p []byte) (int, error) { return len(p), nil }

func TestAddonExactStreamLimit(t *testing.T) {
	for _, size := range []int64{maxAddonSize - 1, maxAddonSize, maxAddonSize + 1} {
		n, err := copyAddonContent(io.Discard, io.LimitReader(addonZeroReader{}, size))
		if n != size || (size > maxAddonSize) != errors.Is(err, errAddonTooLarge) {
			t.Fatalf("%d bytes: n=%d, err=%v", size, n, err)
		}
	}
}

func TestAddonSameNameRollbackAndSystemTrash(t *testing.T) {
	p, _, _ := addonTestPanel(t)
	canonical, err := filepath.EvalSymlinks(p.game)
	must(t, err)
	p.game = canonical
	file := filepath.Join(p.game, "mods", "keep.jar")
	put(t, file, "original")
	root, err := configRoot(p.game)
	must(t, err)
	defer root.Close()
	_, err = p.replaceAddon(root, "mods", "mods/missing.tmp", "keep.jar", "keep.jar")
	if err == nil || read(t, file) != "original" {
		t.Fatal("same-name failure removed the installed JAR", err)
	}
	recycled := filepath.Join(t.TempDir(), "keep.jar")
	p.addons.systemTrash = func(path string) error {
		if filepath.Base(path) != "keep.jar" || read(t, path) != "original" {
			t.Fatalf("unexpected archive %s", path)
		}
		return os.Rename(path, recycled)
	}
	put(t, filepath.Join(p.game, "mods", "new.tmp"), "verified replacement")
	location, err := p.replaceAddon(root, "mods", "mods/new.tmp", "keep.jar", "keep.jar")
	must(t, err)
	if location != "系统废纸篓" || read(t, recycled) != "original" || read(t, file) != "verified replacement" {
		t.Fatal("original not recycled on successful atomic replace", location)
	}
}
