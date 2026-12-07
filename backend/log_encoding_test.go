package main

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLogEncodingMixedLinesAndByteCursor(t *testing.T) {
	p, _ := testPanel(t)
	for _, source := range []string{filepath.Join("logs", "latest.log"), filepath.Join(".mc-panel", "console.log")} {
		path := filepath.Join(p.game, source)
		if filepath.Base(path) == "console.log" {
			must(t, os.Remove(filepath.Join(p.game, "logs", "latest.log")))
		}
		cp := logFileCodePage(path)
		const first = "原样保留 ☃🙂"
		const prefix = "[12:00:00] [Server thread/INFO]: Alex lost connection: "
		const legacy = "\xc4\xe3\xba\xc3"
		put(t, path, first+"\r\n"+prefix+legacy[:1])
		page, err := p.logUpdate("", true)
		must(t, err)
		if !slices.Equal(page["lines"].([]string), []string{first}) {
			t.Fatal(source, page)
		}
		prev, events, err := logEvents(path, logCursor{})
		must(t, err)
		if prev.offset != int64(len(first+"\r\n")) || len(events) != 0 {
			t.Fatal(source, prev, events)
		}
		must(t, addLine(path, legacy[1:]))
		page, err = p.logUpdate(str(page["cursor"]), true)
		must(t, err)
		expected := cp.decodeLegacy([]byte(legacy))
		if !slices.Equal(page["lines"].([]string), []string{prefix + expected}) {
			t.Fatal(source, page)
		}
		next, events, err := logEvents(path, prev)
		must(t, err)
		if next.offset != prev.offset+int64(len(prefix+legacy+"\n")) || len(events) != 1 || events[0].reason != expected {
			t.Fatal(source, next, events)
		}
		if raw := read(t, path); raw != first+"\r\n"+prefix+legacy+"\n" ||
			cp.decode([]byte(raw)) != first+"\r\n"+prefix+expected+"\n" {
			t.Fatal(source, "原始字节或混合编码解码不正确")
		}
	}
}

func TestCrashEncodingAndDownload(t *testing.T) {
	p, _ := testPanel(t)
	const body = "Description: \xc4\xe3\xba\xc3\r\njava.lang.Exception: 中文🙂\n"
	file := filepath.Join(p.game, "crash-reports", "mixed.txt")
	put(t, file, body)
	root, err := configRoot(p.game)
	must(t, err)
	defer root.Close()
	id := "minecraft/mixed.txt"
	row, _, _, err := readCrash(root, id, true)
	must(t, err)
	want := fileCodePage.decode([]byte("\xc4\xe3\xba\xc3")) + " · java.lang.Exception: 中文🙂"
	if row.Summary != want {
		t.Fatal(row.Summary)
	}
	req := httptest.NewRequest("GET", "http://localhost:8765/api/crashes/download?id="+id, nil)
	req.Header.Set("Origin", "http://localhost:8765")
	rec := httptest.NewRecorder()
	p.httpHandler(context.Background()).ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.String() != body || rec.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatal(rec.Code, rec.Header(), rec.Body)
	}
	rec = httptest.NewRecorder()
	req.URL.Path = "/api/crashes/detail"
	p.httpHandler(context.Background()).ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), want) {
		t.Fatal(rec.Code, rec.Body)
	}
	longLine := strings.Repeat("甲", (crashReadLimit+9)/3)
	put(t, file, longLine)
	_, excerpt, cut, err := readCrash(root, id, false)
	must(t, err)
	left, right, found := strings.Cut(excerpt, crashGap)
	if !cut || !found || !utf8.ValidString(excerpt) || len(left) > crashEdge || len(right) > crashEdge ||
		len(left) < crashEdge-utf8.UTFMax || len(right) < crashEdge-utf8.UTFMax {
		t.Fatal(cut, len(left), len(right))
	}
}

func TestPaperPipeCharsetSelection(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, heapArgsName), "# -Dfile.encoding=ignored\r\n-Xms1G -Dfile.encoding=GBK\r\n")
	for _, tc := range []struct {
		args []string
		want string
		ok   bool
	}{
		{[]string{"-jar", "paper.jar", "-Dfile.encoding=ignored"}, "", true},
		{[]string{"@" + heapArgsName, "-jar", "paper.jar"}, "GBK", true},
		{[]string{"@" + heapArgsName, "-Dfile.encoding=UTF-8", "-jar", "paper.jar"}, "UTF-8", true},
		{[]string{"@custom.txt", "-jar", "paper.jar"}, "", false},
		{[]string{"-Dterminal.jline=true", "-jar", "paper.jar"}, "", false},
		{[]string{"-jar-not-present"}, "", false},
	} {
		got, ok := paperFileEncoding(dir, tc.args)
		if tc.want != got || tc.ok != ok {
			t.Fatal(tc.args, got, ok)
		}
	}
	for name, page := range map[string]logCodePage{"UTF-8": 65001, "GBK": 936, "GB18030": 54936, "MS932": 932, "windows-31j": 932, "Cp1252": 1252} {
		if got, ok := javaCharsetCodePage(name); !ok || got != page {
			t.Fatal(name, got, ok)
		}
	}
	if _, ok := javaCharsetCodePage("custom"); ok {
		t.Fatal("未知编码被当作系统代码页")
	}
}

func TestJavaInputEncodingProbeOnlyRunsVersion(t *testing.T) {
	dir := t.TempDir()
	journal := filepath.Join(dir, "args")
	t.Setenv("MC_PANEL_TEST_CHARSET_PROBE", journal)
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	bin, err := os.Executable()
	must(t, err)
	game := exec.Command(bin, "-jar", "must-not-run.jar")
	game.Dir = dir
	cp, err := probeJavaCodePage(bin, game, "GBK")
	must(t, err)
	if cp != 936 || read(t, journal) != "-Dfile.encoding=GBK -XshowSettings:properties -version\n" {
		t.Fatal(cp, read(t, journal))
	}
}

func TestLogUTF8SectionBoundaries(t *testing.T) {
	r := bytes.NewReader([]byte("A中文🙂B"))
	for _, tc := range []struct{ at, before, after int64 }{{0, 0, 0}, {2, 1, 4}, {4, 4, 4}, {9, 7, 11}, {12, 12, 12}} {
		before, after, err := fileRuneBounds(r, tc.at)
		must(t, err)
		if before != tc.before || after != tc.after {
			t.Fatal(tc, before, after)
		}
	}
	if _, _, err := fileRuneBounds(r, 13); err != io.ErrUnexpectedEOF {
		t.Fatal(err)
	}
}
