package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Vanilla 底层连接日志以及译文广播；Paper 的登录坐标多出世界名，断开仍保留原始原因。
// https://github.com/mahtomedi/minecraft/blob/6ac5fe18be48a7395be84148be051908111d6772/src/main/java/net/minecraft/server/players/PlayerList.java
// https://github.com/mahtomedi/minecraft/blob/6ac5fe18be48a7395be84148be051908111d6772/src/main/java/net/minecraft/server/network/ServerGamePacketListenerImpl.java
// https://github.com/PaperMC/Paper/blob/73116ac9dd1d55c59db411a55de7e91e025a0c80/paper-server/patches/sources/net/minecraft/server/players/PlayerList.java.patch
// https://github.com/PaperMC/Paper/blob/73116ac9dd1d55c59db411a55de7e91e025a0c80/paper-server/patches/sources/net/minecraft/server/network/ServerGamePacketListenerImpl.java.patch
// https://github.com/PaperMC/Paper/blob/73116ac9dd1d55c59db411a55de7e91e025a0c80/paper-server/src/main/resources/log4j2.xml
// https://github.com/MinecraftForge/MinecraftForge/blob/8bdaec882b9bfd76e9dfdf67a22a924f677b1062/fmlloader/src/main/resources/log4j2.xml
// https://github.com/misode/mcmeta/blob/451045f224aefbb4d2f91b1adf04f9a04df40820/assets/minecraft/lang/en_us.json
// https://github.com/misode/mcmeta/blob/451045f224aefbb4d2f91b1adf04f9a04df40820/assets/minecraft/lang/zh_cn.json
func TestJavaConnectionLogFormats(t *testing.T) {
	day := time.Date(2026, 12, 7, 13, 14, 15, 0, time.Local)
	join := "Alex[/127.0.0.1:50101] logged in with entity id 37 at (100.0, 64.0, 1.5)"
	leave := "Alex lost connection: Timed out"
	for _, tc := range []struct {
		raw, name, reason string
		date              int
	}{
		{"[12:40:01] [Server thread/INFO]: " + join, "Alex", "", 7},
		{"[12:40:01] [Server thread/INFO]: " + leave, "Alex", "Timed out", 7},
		{"[07Dec2026 12:40:01.050] [Server thread/INFO] [net.minecraft.server.players.PlayerList/]: " + join, "Alex", "", 7},
		{"[0712月2026 12:40:01.050] [Server thread/INFO] [net.minecraft.server.network.ServerGamePacketListenerImpl/]: 小王 lost connection: 连接超时", "小王", "连接超时", 7},
		{"[12:40:01] [Server thread/INFO] [minecraft/ServerGamePacketListenerImpl]: " + leave, "Alex", "Timed out", 7},
		{"[12:40:01 INFO]: Alex[/127.0.0.1:50101] logged in with entity id 37 at ([world]100.0, 64.0, 1.5)", "Alex", "", 7},
		{"[12:40:01 INFO]: " + leave, "Alex", "Timed out", 7},
		{"[23:40:01] [Server thread/INFO]: Alex joined the game", "Alex", "", 6},
		{"[12:40:01] [Server thread/INFO]: Alex (formerly known as Steve) joined the game", "Alex", "", 7},
		{"[12:40:01] [Server thread/INFO]: §a小王（之前被称为小李）加入了游戏§r", "小王", "", 7},
		{"[12:40:01 INFO]: Alex left the game", "Alex", leaveWithoutReason, 7},
		{"[12:40:01 INFO]: 小王退出了游戏", "小王", leaveWithoutReason, 7},
		{"[12:40:01] [Server thread/INFO]: <Alex> Steve left the game", "", "", 0},
		{"[12:40:01 INFO]: [Example] Alex left the game", "", "", 0},
		{"[12:40:01] [Netty Server IO #1/INFO]: " + leave, "", "", 0},
		{"[12:40:01] [Server thread/WARN]: " + leave, "", "", 0},
		{"[12:40:01] [Server thread/INFO] [example/Logger]: " + join, "", "", 0},
		{"[31Nov2026 12:40:01.050] [Server thread/INFO]: " + join, "", "", 0},
	} {
		row, ok := parseEventAt(tc.raw, day)
		if ok != (tc.name != "") || row.name != tc.name || row.reason != tc.reason || ok && time.UnixMilli(row.at).Day() != tc.date {
			t.Fatalf("%q -> %+v (%v)", tc.raw, row, ok)
		}
	}
}

func TestPlayerEventsWithCapturedServerPrefixes(t *testing.T) {
	// 两台裸服均无真人登录。沿用各自真实命令回执的行前缀，玩家与事件正文为人工夹具。
	day := time.Date(2026, 12, 7, 23, 59, 59, 0, time.Local)
	for _, tc := range []struct{ file, world string }{
		{"testdata/paper-1.21.1-133-ticks.log", "[world]"},
		{"testdata/fabric-0.20.1-tick-query.log", ""},
	} {
		first, _, _ := strings.Cut(read(t, tc.file), "\n")
		prefix, _, ok := strings.Cut(first, "]: ")
		if !ok {
			t.Fatal(tc.file, first)
		}
		for _, event := range []struct{ message, reason string }{
			{"Alex[/127.0.0.1:50101] logged in with entity id 37 at (" + tc.world + "100.0, 64.0, 1.5)", ""},
			{"Alex joined the game", ""},
			{"Alex lost connection: Timed out", "Timed out"},
			{"Alex left the game", leaveWithoutReason},
		} {
			got, ok := parseEventAt(prefix+"]: "+event.message, day)
			if !ok || got.name != "Alex" || got.reason != event.reason || time.UnixMilli(got.at).Day() != day.Day() {
				t.Fatalf("%s %q → %+v", tc.file, event.message, got)
			}
		}
	}
}

func TestArchiveTimeOnlyAndSpecificDisconnectReason(t *testing.T) {
	p, _ := testPanel(t)
	day := time.Date(2026, 12, 7, 16, 0, 0, 0, time.Local)
	path := filepath.Join(filepath.Dir(p.logPath()), "2026-12-06-1.log.gz")
	put(t, path, compressed(t, "[23:59:58 INFO]: Alex lost connection: Timed out\n[23:59:59 INFO]: Alex left the game\n"))
	must(t, os.Chtimes(path, day, day))
	_, rows := archivedEvents(p.logPath(), nil, day)
	if len(rows) != 2 || time.UnixMilli(rows[0].at).Day() != 6 {
		t.Fatal(rows)
	}
	for _, order := range [][]logEvent{rows, {rows[1], rows[0]}} {
		_, err := p.db.Exec("DELETE FROM disconnects")
		must(t, err)
		must(t, p.record(day.UnixMilli(), measurement{}, order))
		v, err := p.recentDisconnects(day.UnixMilli())
		must(t, err)
		items := v["events"].([]object)
		if len(items) != 1 || items[0]["reason"] != "Timed out" {
			t.Fatal(items)
		}
	}
}

func TestArchiveDirectoryWithBrackets(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "[1.21.1]整合包", "logs")
	must(t, os.MkdirAll(dir, 0700))
	now := time.Date(2026, 12, 7, 18, 0, 0, 0, time.Local)
	archive := filepath.Join(dir, "2026-12-07-1.log.gz")
	put(t, archive, compressed(t, "[13:00:00] [Server thread/INFO]: Alex lost connection: bye\n"))
	files, rows := archivedEvents(filepath.Join(dir, "latest.log"), nil, now)
	if len(files) != 1 || len(rows) != 1 || rows[0].reason != "bye" {
		t.Fatal(files, rows)
	}
}
