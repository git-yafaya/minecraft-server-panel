package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMinecraftStatusAndPublicPing(t *testing.T) {
	serveOnce := func(title string, echo bool) string {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		must(t, e)
		t.Cleanup(func() { l.Close() })
		go func() {
			conn, e := l.Accept()
			if e != nil {
				return
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
			r := bufio.NewReader(conn)
			size, e := varint(r)
			if e != nil {
				return
			}
			if _, e = io.CopyN(io.Discard, r, int64(size)+2); e != nil {
				return
			}
			if title == "" {
				return
			}
			body, _ := json.Marshal(object{"description": object{"text": title}, "players": object{"online": 1, "max": 20}, "version": object{"name": "1.21.1"}})
			frame := append([]byte{0, byte(len(body))}, body...)
			if len(frame) >= 128 {
				t.Error("oversized test fixture")
				return
			}
			if _, e = conn.Write(append([]byte{byte(len(frame))}, frame...)); e != nil {
				return
			}
			b := make([]byte, 10)
			if _, e = io.ReadFull(r, b); e == nil {
				if !echo {
					b[9] ^= 1
				}
				_, _ = conn.Write(b)
			}
		}()
		return l.Addr().String()
	}
	const name = "晨星"
	a := &routeProbe{addr: serveOnce(name, true)}
	if r := a.check(true, name); r["online"] != true || r["ms"] == nil {
		t.Fatal(r)
	}
	a.addr = "127.0.0.1:1"
	if r := a.check(false, name); r["online"] != true {
		t.Fatal("cache lost")
	}
	if r := a.check(false, "改名后"); r["online"] != false {
		t.Fatal("服名变更后沿用了旧测速结果")
	}
	closed := &routeProbe{addr: serveOnce("", false)}
	if r := closed.check(true, name); r["online"] != false || r["error"] != "连接已关闭，未收到完整的服务端回包" {
		t.Fatal(r)
	}
	for _, conf := range []struct {
		text     string
		echo     bool
		mismatch bool
	}{{"其他游戏服", true, true}, {" ", true, false}, {name, false, false}} {
		probe := &routeProbe{addr: serveOnce(conf.text, conf.echo)}
		if result := probe.check(true, name); result["online"] != false || (result["identityMismatch"] == true) != conf.mismatch {
			t.Fatal("unexpected probe result", conf, result)
		}
	}
	reply, _, e := queryGame(serveOnce(name, true), false)
	must(t, e)
	if reply.Players.Online != 1 {
		t.Fatal(reply)
	}
	if _, e = varint(bytes.NewReader([]byte{255, 255, 255, 255, 255})); e == nil {
		t.Fatal("invalid status framing")
	}
	p, _ := testPanel(t)
	props := filepath.Join(p.game, "server.properties")
	put(t, props, read(t, props)+"motd=§a"+name+" | Minecraft 1.21.1\n")
	settings, e := p.entrySettings()
	must(t, e)
	settings.Entries = []gameEntry{{ID: "test", Name: "测试服", Address: serveOnce(name, true)}}
	_, e = p.saveEntries(routeBody(t, settings))
	must(t, e)
	verified, e := p.probeEntry(settings.Entries[0].ID, true)
	must(t, e)
	if verified["online"] != true {
		t.Fatal(verified)
	}
}
func TestRosterFreshnessOrderAndCommands(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	g.players = 3
	path := filepath.Join(p.game, "local/panel-player-network.json")
	put(t, path, `[{"name":"Zed","ms":0},{"name":"Alex","ms":54},{"name":"Zed","ms":20}]`)
	state, e := p.state(nil)
	must(t, e)
	game := state["game"].(object)
	if !slices.Equal(game["names"].([]string), []string{"Zed", "Alex"}) || game["count"] != 2 {
		t.Fatal(game)
	}
	links := game["network"].(map[string]linkSample)
	if *links["Alex"].MS != 54 || *links["Zed"].MS != 20 || links["Zed"].Route != nil {
		t.Fatal(links)
	}
	before := time.Now().Add(-time.Minute)
	must(t, os.Chtimes(path, before, before))
	state, e = p.state(nil)
	must(t, e)
	game = state["game"].(object)
	if game["count"] != 3 || game["network"] != nil {
		t.Fatal(game)
	}
	if owner := relayOwners("p11\nn127.0.0.1:4444->127.0.0.1:35566\nn127.0.0.1:4445->127.0.0.1:25565\npnotapid\nn127.0.0.1:123->127.0.0.1:35566\n", "35566"); len(owner) != 1 || owner[4444] != "11" {
		t.Fatal(owner)
	}
	for _, cmd := range []string{" ", "list\nstop", "op\u202eXX", strings.Repeat("x", 2049)} {
		if _, e := consoleCommand(object{"action": "command", "command": cmd}); e == nil {
			t.Fatal(cmd)
		}
	}
	if s, e := consoleCommand(object{"action": "op", "name": "小王"}); s != "op 小王" || e != nil {
		t.Fatal(s, e)
	}
	if _, e = p.folder("other"); !errors.As(e, new(inputError)) {
		t.Fatal(e)
	}
}

func TestBedrockStatusRequiresEchoAndReadsActualPlayerCount(t *testing.T) {
	const adv = "MCPE;晨星;600;1.20.0;2;12;123;"
	for _, valid := range []bool{false, true} {
		l, e := net.ListenPacket("udp4", "127.0.0.1:0")
		must(t, e)
		go func() {
			var b [1500]byte
			n, a, e := l.ReadFrom(b[:])
			if e != nil || n != 33 {
				return
			}
			pong := make([]byte, 35)
			pong[0] = 28
			copy(pong[1:9], b[1:9])
			copy(pong[17:33], b[9:25])
			pong[34] = byte(len(adv))
			if !valid {
				pong[1] ^= 1
			}
			_, _ = l.WriteTo(append(pong, []byte(adv)...), a)
		}()
		g, ok := raknetStatus(l.LocalAddr().String())
		l.Close()
		if ok != valid || ok && (!g.PlayersKnown || g.Count != 2 || g.PublicName != "晨星") {
			t.Fatal(g, ok)
		}
	}
}

func TestNetherNetStatusUsesSignalingMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/join" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"protocol":2177,"name":"晨星","version":"1.26.50","players":0,"maxPlayers":20}`)
	}))
	defer server.Close()
	g := &localGame{address: strings.TrimPrefix(server.URL, "http://")}
	s, ok := g.bedrockStatus()
	if !ok || !s.PlayersKnown || s.Count != 0 || s.Limit != 20 || s.PublicName != "晨星" || g.tryRakNet {
		t.Fatal(s, ok)
	}
}
