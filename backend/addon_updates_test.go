package main

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAddonModrinthBatchAndApply(t *testing.T) {
	p, _, h := addonTestPanel(t)
	originals := map[string][]byte{}
	filenames := []string{"a.jar.disabled", "b.jar", "c.jar", "d.jar", "e.jar", "f.jar"}
	for _, name := range filenames {
		originals[name] = fabricJar(t, strings.Split(name, ".")[0], "1")
		put(t, filepath.Join(p.game, "mods", name), string(originals[name]))
	}
	next := fabricJar(t, "a", "2")
	wrong := fabricJar(t, "b", "2")
	fault := fabricJar(t, "c", "2")
	hash := func(data []byte) string { return fmt.Sprintf("%x", sha1.Sum(data)) }
	hex512 := func(data []byte) string { return fmt.Sprintf("%x", sha512.Sum512(data)) }
	var checks atomic.Int32
	var offline atomic.Bool
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != panelUserAgent() {
			t.Errorf("unexpected user agent %q", r.UserAgent())
		}
		switch r.URL.Path {
		case "/v2/version_files/update":
			checks.Add(1)
			if offline.Load() {
				http.Error(w, "unavailable", 503)
				return
			}
			if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("bad Modrinth request %v", r)
			}
			var query struct {
				Hashes, Loaders []string
				Algorithm       string
				Games           []string `json:"game_versions"`
			}
			if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
				t.Error(err)
			}
			if query.Algorithm != "sha1" || !slices.Equal(query.Loaders, []string{"fabric"}) || !slices.Equal(query.Games, []string{"1.21.1"}) {
				t.Errorf("bad filters %+v", query)
			}
			if len(query.Hashes) != len(filenames) {
				t.Errorf("not a batch: %v", query.Hashes)
			}
			results := map[string]modrinthVersion{}
			file := func(name string, data []byte) modrinthFile {
				f := modrinthFile{Filename: name, URL: srv.URL + "/files/" + name, Size: int64(len(data)), Primary: true}
				f.Hashes.SHA1, f.Hashes.SHA512 = hash(data), hex512(data)
				return f
			}
			for _, name := range filenames {
				sha := hash(originals[name])
				var f modrinthFile
				game := "1.21.1"
				switch name {
				case "a.jar.disabled":
					f = file("a-new.jar", next)
				case "b.jar":
					f = file("b-new.jar", wrong)
					f.Hashes.SHA512 = strings.Repeat("1", 128)
				case "c.jar":
					f = file("c-new.jar", fault)
				case "d.jar":
					f = file("d.jar", originals[name])
				case "e.jar":
					continue
				case "f.jar":
					f = file("f-new.jar", next)
					game = "1.20.1"
				}
				results[sha] = modrinthVersion{Version: "2.0", Loaders: []string{"fabric"}, GameVersions: []string{game}, Files: []modrinthFile{f}}
			}
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(results); err != nil {
				t.Error(err)
			}
		case "/files/a-new.jar":
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write(next)
		case "/files/b-new.jar":
			_, _ = w.Write(wrong)
		case "/files/c-new.jar":
			http.Error(w, "gone", 404)
		default:
			t.Errorf("unexpected URL %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer once.Do(func() { close(release) })
	p.addons.service = &modrinthService{srv.URL + "/v2", srv.URL, srv.Client()}
	type response struct {
		Results        []addonResult
		Updates        []addonResult
		Cached         bool
		CheckedAt      string
		UpdateRevision string
	}
	list := func() response {
		res := h.call(http.MethodGet, "?kind=mods", "", nil)
		addonStatus(t, res, 200)
		var reply response
		must(t, json.Unmarshal(res.Body.Bytes(), &reply))
		return reply
	}
	if initial := list(); len(initial.Updates) != 0 || initial.CheckedAt != "" || checks.Load() != 0 {
		t.Fatal("listing without cached updates", initial)
	}
	check := func() response {
		res := h.post(t, "/check", object{"kind": "mods"})
		addonStatus(t, res, 200)
		var reply response
		must(t, json.Unmarshal(res.Body.Bytes(), &reply))
		return reply
	}
	reply := check()
	if reply.Cached || reply.CheckedAt == "" || len(reply.Results) != len(filenames) {
		t.Fatal(reply)
	}
	for i, want := range []string{"available", "available", "available", "current", "unknown", "unknown"} {
		if reply.Results[i].State != want || reply.Results[i].File != filenames[i] {
			t.Error(reply.Results[i], want)
		}
	}
	if cached := list(); !slices.Equal(cached.Updates, reply.Results) || cached.CheckedAt != reply.CheckedAt || cached.UpdateRevision != reply.UpdateRevision || checks.Load() != 1 {
		t.Fatal("listing must reuse the existing check", cached)
	}
	if !check().Cached || checks.Load() != 1 {
		t.Fatal("unexpected second lookup")
	}
	offline.Store(true)
	p.addons.updatesMu.Lock()
	for key, update := range p.addons.updates {
		update.at = time.Now().Add(-addonUpdateTTL - time.Second)
		p.addons.updates[key] = update
	}
	p.addons.updatesMu.Unlock()
	if expired := list(); len(expired.Updates) != 0 || expired.CheckedAt != "" || expired.UpdateRevision == reply.UpdateRevision || checks.Load() != 1 {
		t.Fatal("stale cache returned or checked remotely", expired)
	}
	conflict := h.post(t, "/update", object{"kind": "mods", "all": true, "revision": reply.UpdateRevision})
	addonStatus(t, conflict, 409)
	if !strings.Contains(conflict.Body.String(), "updates_changed") {
		t.Fatal("old confirmation should require a fresh review", conflict.Body.String())
	}
	failed := check()
	for _, res := range failed.Results {
		if res.State != "error" || !strings.Contains(res.Message, "503") {
			t.Fatal("network failure reported as current", res)
		}
	}
	offline.Store(false)
	if check().Cached || checks.Load() != 3 {
		t.Fatal("failed lookup cached or expired lookup reused")
	}

	updated := make(chan *httptest.ResponseRecorder, 1)
	go func() { updated <- h.post(t, "/update", object{"kind": "mods", "all": true}) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		once.Do(func() { close(release) })
		t.Fatal("download did not start")
	}
	if _, _, err := p.action(t.Context(), object{"action": "start-server", "current": "world"}); err == nil {
		once.Do(func() { close(release) })
		t.Fatal("start accepted during update")
	}
	addonStatus(t, h.upload(t, "mods", "queued.jar", next, false), 409)
	once.Do(func() { close(release) })
	res := <-updated
	addonStatus(t, res, 200)
	must(t, json.Unmarshal(res.Body.Bytes(), &reply))
	for i, want := range []string{"updated", "error", "error", "skipped", "skipped", "skipped"} {
		if reply.Results[i].State != want {
			t.Error(reply.Results[i], want)
		}
	}
	if !strings.Contains(reply.Results[1].Message, "SHA-512") || !strings.Contains(reply.Results[2].Message, "404") {
		t.Error(reply.Results)
	}
	if exists(filepath.Join(p.game, "mods", filenames[0])) || read(t, filepath.Join(p.game, "mods", "a-new.jar.disabled")) != string(next) {
		t.Fatal("missing new disabled jar")
	}
	for _, name := range filenames[1:] {
		if read(t, filepath.Join(p.game, "mods", name)) != string(originals[name]) {
			t.Fatal("failed update modified", name)
		}
	}
	archived, err := filepath.Glob(filepath.Join(p.game, ".mc-panel", "trash", "*", "a.jar.disabled"))
	must(t, err)
	if len(archived) != 1 || read(t, archived[0]) != string(originals[filenames[0]]) {
		t.Fatal("missing previous version", archived)
	}
	staged, err := filepath.Glob(filepath.Join(p.game, "mods", ".mc-panel-*.tmp"))
	must(t, err)
	if len(staged) != 0 {
		t.Fatal("leftover downloads", staged)
	}
	one := h.post(t, "/update", object{"kind": "mods", "file": "b.jar"})
	addonStatus(t, one, 200)
	var oneReply response
	must(t, json.Unmarshal(one.Body.Bytes(), &oneReply))
	if len(oneReply.Results) != 1 || oneReply.Results[0].State != "error" {
		t.Fatal("single update", oneReply)
	}
}

func TestAddonUpdateRequiresTrustedCompatibleFile(t *testing.T) {
	target := addonTarget{kind: "mods", gameVersion: "1.21.1", loaders: []string{"fabric"}}
	sha := strings.Repeat("1", 40)
	f := modrinthFile{Filename: "lib.jar", URL: "https://cdn.modrinth.com/data/lib.jar", Primary: true}
	f.Hashes.SHA1 = strings.Repeat("2", 40)
	f.Hashes.SHA512 = strings.Repeat("a", 128)
	v := modrinthVersion{Version: "2", Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"}, Files: []modrinthFile{f}}
	for _, change := range []func(*modrinthFile){
		func(f *modrinthFile) { f.URL = "http://localhost:22/download" },
		func(f *modrinthFile) { f.URL = "https://user@cdn.modrinth.com/path" },
		func(f *modrinthFile) { f.Filename = "../lib.jar" },
		func(f *modrinthFile) { f.Hashes.SHA512 = "bad" },
		func(f *modrinthFile) { f.FileType = "sources-jar" },
	} {
		candidate := f
		change(&candidate)
		v.Files = []modrinthFile{candidate}
		if found := officialModrinth.chooseUpdate(target, sha, v, time.Now()); found.state != "error" {
			t.Fatalf("untrusted file accepted: %#v", found)
		}
	}
	v.Files = []modrinthFile{f}
	v.Loaders = []string{"forge"}
	if found := officialModrinth.chooseUpdate(target, sha, v, time.Now()); found.state != "unknown" {
		t.Fatal("cross-loader update", found)
	}
	p, _, h := addonTestPanel(t)
	put(t, filepath.Join(p.game, "logs/latest.log"), "")
	put(t, filepath.Join(p.game, "mods", "x.jar"), string(fabricJar(t, "x", "1")))
	put(t, filepath.Join(p.game, "plugins", "x.jar"), "broken")
	if got, err := p.addonTarget("mods"); err != nil || len(got.loaders) != 0 {
		t.Fatal("unproven hybrid loader", got, err)
	}
	res := h.post(t, "/check", object{"kind": "mods"})
	addonStatus(t, res, 200)
	if !bytes.Contains(res.Body.Bytes(), []byte("未识别游戏版本或加载器")) {
		t.Fatal(res.Body.String())
	}
}
