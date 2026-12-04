package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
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
	a := &routeProbe{addr: serveOnce("新生异土", true)}
	if r := a.check(true); r["online"] != true || r["ms"] == nil {
		t.Fatal(r)
	}
	a.addr = "127.0.0.1:1"
	if r := a.check(false); r["online"] != true {
		t.Fatal("cache lost")
	}
	closed := &routeProbe{addr: serveOnce("", false)}
	if r := closed.check(true); r["online"] != false || r["error"] != "连接已关闭，未收到完整的游戏服回包" {
		t.Fatal(r)
	}
	for _, conf := range []struct {
		text string
		echo bool
	}{{"其他游戏服", true}, {"新生异土", false}} {
		_, _, e := queryGame(serveOnce(conf.text, conf.echo), true)
		if e == nil {
			t.Fatal("unexpected successful ping", conf)
		}
	}
	reply, _, e := queryGame(serveOnce("新生异土", true), false)
	must(t, e)
	if reply.Players.Online != 1 {
		t.Fatal(reply)
	}
	if _, e = varint(bytes.NewReader([]byte{255, 255, 255, 255, 255})); e == nil {
		t.Fatal("invalid status framing")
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
	if owner := relayOwners("p11\nn127.0.0.1:4444->127.0.0.1:25565\npnotapid\nn127.0.0.1:123->127.0.0.1:25565\n"); len(owner) != 1 || owner[4444] != "11" {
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
