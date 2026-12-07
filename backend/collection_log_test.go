package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func capturedLines(t *testing.T, name string) []string {
	t.Helper()
	data := read(t, filepath.Join("testdata", name+".log"))
	return strings.Split(strings.TrimSuffix(strings.ReplaceAll(data, "\r\n", "\n"), "\n"), "\n")
}

func TestCollectionLogsFromPaperAndFabric(t *testing.T) {
	for _, tc := range []struct {
		name, fixture string
		commands      []string
		mspt          float64
	}{
		{"Paper", "paper-1.21.1-133-ticks", []string{"tps", "mspt"}, .5},
		{"Fabric", "fabric-0.20.1-tick-query", []string{"tick query"}, .1},
		{"Fabric 空服", "fabric-0.20.1-idle-tick-query", []string{"tick query"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, g := testPanel(t)
			g.online = true
			if tc.name == "Paper" {
				put(t, filepath.Join(p.game, "config", "paper-global.yml"), "{}")
			}
			rows := capturedLines(t, tc.fixture)
			if tc.name != "Paper" {
				put(t, filepath.Join(p.game, "fabric-server-launcher.properties"), "serverJar=server.jar")
			}
			const ordinary = "ordinary INFO"
			put(t, p.logPath(), ordinary+"\n")
			g.onSend = func(cmd string) error {
				switch cmd {
				case "tps":
					return addLine(p.logPath(), rows[0])
				case "mspt":
					return addLine(p.logPath(), strings.Join(rows[1:], "\n"))
				case "tick query":
					return addLine(p.logPath(), strings.Join(rows, "\n"))
				}
				t.Fatalf("多余的命令 %q", cmd)
				return nil
			}
			before := time.Now().UnixMilli()
			m := p.sampleMetrics("world", g.Status(), worldReading{})
			checkMetric(t, m.tps, 20)
			checkMetric(t, m.mspt, tc.mspt)
			if !slices.Equal(tc.commands, g.sent) {
				t.Fatal(g.sent)
			}
			var first, last int64
			var count int
			must(t, p.db.QueryRow("SELECT min(sentAt),max(sentAt),count(*) FROM collection_lines").Scan(&first, &last, &count))
			if first < before || last > time.Now().UnixMilli() || count != len(rows) {
				t.Fatal(first, last, count)
			}
			for _, cmd := range tc.commands {
				_, _, err := p.action(context.Background(), object{"action": "command", "command": cmd})
				must(t, err)
			}
			visible := append([]string{ordinary}, rows...)
			all := append(append([]string{ordinary}, rows...), rows...)
			idx := make([]int, len(rows))
			for i := range idx {
				idx[i] = i + 1
			}
			for _, mode := range []bool{false, true} {
				q := url.Values{"access": {"0"}}
				want, marks := visible, []int{}
				if mode {
					q.Set("includeCollection", "1")
					want, marks = all, idx
				}
				state, err := p.state(q)
				must(t, err)
				got := state["log"].(object)
				if !slices.Equal(got["lines"].([]string), want) || !slices.Equal(got["collection"].([]int), marks) {
					t.Fatal(got)
				}
			}
			if read(t, p.logPath()) != strings.Join(all, "\n")+"\n" {
				t.Fatal("原始日志已变化")
			}
			// 切回实例或重新打开面板时使用新的面板对象和数据库连接。
			db, err := openHistory(filepath.Join(filepath.Dir(p.game), "history.db"))
			must(t, err)
			defer db.Close()
			reopened := newPanel(p.game, db, p.port, g)
			got, err := reopened.logUpdate("", false)
			must(t, err)
			if !slices.Equal(got["lines"].([]string), visible) {
				t.Fatal(got)
			}
			must(t, os.Rename(p.logPath(), p.logPath()+".old"))
			put(t, p.logPath(), strings.Join(all, "\n")+"\n")
			got, err = reopened.logUpdate(str(got["cursor"]), true)
			must(t, err)
			if got["reset"] != true || len(got["collection"].([]int)) != 0 || !slices.Equal(got["lines"].([]string), all) {
				t.Fatal(got)
			}
		})
	}
}

func TestCollectionPendingReadAndConcurrentManual(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	rows := capturedLines(t, "fabric-0.20.1-tick-query")
	prior := consoleInfo + "ordinary"
	must(t, addLine(p.logPath(), prior))
	initial, err := p.logUpdate("", false)
	must(t, err)
	cursor := str(initial["cursor"])
	written, resume := make(chan struct{}), make(chan struct{})
	defer close(resume)
	once := true
	g.onSend = func(cmd string) error {
		if once {
			once = false
			if err := addLine(p.logPath(), rows[0]); err != nil {
				return err
			}
			close(written)
			<-resume
			return addLine(p.logPath(), strings.Join(rows[1:], "\n"))
		}
		return addLine(p.logPath(), strings.Join(rows, "\n"))
	}
	done := make(chan tickMetrics, 1)
	go func() { done <- p.queryMetrics("tick query", 1) }()
	<-written
	for _, all := range []bool{false, true} {
		got, err := p.logUpdate(cursor, all)
		must(t, err)
		if got["cursor"] != cursor || got["reset"] != false || len(got["lines"].([]string)) != 0 {
			t.Fatal(got)
		}
	}
	manual := make(chan error, 1)
	go func() {
		_, _, err := p.action(context.Background(), object{"action": "command", "command": "minecraft:tick query"})
		manual <- err
	}()
	resume <- struct{}{}
	checkMetric(t, (<-done).mspt, .1)
	must(t, <-manual)
	got, err := p.logUpdate(cursor, false)
	must(t, err)
	if !slices.Equal(got["lines"].([]string), rows) {
		t.Fatal(got)
	}
	got, err = p.logUpdate(cursor, true)
	must(t, err)
	if !slices.Equal(got["collection"].([]int), []int{0, 1, 2, 3}) || !slices.Equal(got["lines"].([]string), append(slices.Clone(rows), rows...)) {
		t.Fatal(got)
	}
}

func TestManualAndScheduledMetricsAwaitTheirOwnReceipts(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	row := capturedLines(t, "paper-1.21.1-133-ticks")[0]
	_, _, err := p.action(context.Background(), object{"action": "command", "command": "tps"})
	must(t, err)
	_, err = p.performScheduled(context.Background(), scheduleSpec{Action: "command", Commands: []string{"execute run bukkit:tps"}}, "world", "")
	must(t, err)
	g.onSend = func(string) error { return addLine(p.logPath(), row) }
	for n := range 2 {
		m := p.queryMetrics("tps", 1)
		if m.tps != nil || len(g.sent) != 2 {
			t.Fatalf("第 %d 次误收手动回执 %+v %v", n, m, g.sent)
		}
		must(t, addLine(p.logPath(), row))
	}
	checkMetric(t, p.queryMetrics("tps", 1).tps, 20)
	got, err := p.logUpdate("", true)
	must(t, err)
	if !slices.Equal(got["lines"].([]string), []string{row, row, row}) || !slices.Equal(got["collection"].([]int), []int{2}) {
		t.Fatal(got)
	}
	if metricCommandName("say please run tps") != "" {
		t.Fatal("普通公告被标为指标命令")
	}
}

func TestMissingManualReceiptRecoversAtGameBoundary(t *testing.T) {
	for _, tc := range []struct{ name, cr string }{{"LF", ""}, {"CRLF", "\r"}} {
		t.Run(tc.name, func(t *testing.T) {
			p, g := testPanel(t)
			g.online = true
			row := capturedLines(t, "paper-1.21.1-133-ticks")[0]
			must(t, p.sendConsoleCommand("tps foo"))
			p.collection.pending["tps"].sent = time.Now().Add(-2 * metricReplyWindow)
			g.onSend = func(cmd string) error {
				if id, ok := strings.CutPrefix(cmd, "data get storage mc_panel:metrics_"); ok {
					return addLine(p.logPath(), row+tc.cr+"\n"+consoleInfo+"存储mc_panel:metrics_"+id+"含有以下内容：{}"+tc.cr)
				}
				return addLine(p.logPath(), row+tc.cr)
			}
			for range 2 {
				checkMetric(t, p.queryMetrics("tps", 1).tps, 20)
			}
			if len(g.sent) != 4 {
				t.Fatal(g.sent)
			}
			got, err := p.logUpdate("", false)
			must(t, err)
			if !slices.Equal(got["lines"].([]string), []string{row}) {
				t.Fatal(got)
			}
			got, err = p.logUpdate("", true)
			must(t, err)
			if !slices.Equal(got["collection"].([]int), []int{1, 2, 3}) {
				t.Fatal(got)
			}
		})
	}
}

func TestCollectionRejectsInterruptedOrIncompleteGroups(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	rows := capturedLines(t, "fabric-0.20.1-tick-query")
	interrupted := []string{rows[0], rows[1], rows[2], consoleInfo + "<Alex> Percentiles: P50: 0.1ms P95: 0.5ms P99: 0.9ms, sample: 100", rows[3]}
	for _, input := range [][]string{interrupted, rows[:3], append([]string{consoleInfo + "ordinary"}, rows...)} {
		g.onSend = func(string) error { return addLine(p.logPath(), strings.Join(input, "\n")) }
		checkMetric(t, p.queryMetrics("tick query", 1).mspt, .1)
	}
	got, err := p.logUpdate("", true)
	must(t, err)
	if len(got["collection"].([]int)) != 0 || len(got["lines"].([]string)) != len(interrupted)+3+len(rows)+1 {
		t.Fatal(got)
	}
}

func TestCollectionBackfillsVisibleLinesAcrossQuietLog(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	row := capturedLines(t, "paper-1.21.1-133-ticks")[0]
	older := make([]string, 405)
	for i := range older {
		older[i] = fmt.Sprintf("visible-%03d", i)
	}
	hiddenCount := int(displayLogLimit)/len(row) + 32
	prefix := strings.Join(older, "\n") + "\n"
	automatic := strings.Repeat(row+"\n", hiddenCount)
	put(t, p.logPath(), prefix+automatic)
	end, err := logCursorAt(p.logPath())
	must(t, err)
	lines := make([]collectionLine, hiddenCount)
	for i := range lines {
		lines[i] = collectionLine{int64(len(prefix) + i*(len(row)+1)), sha256.Sum256([]byte(row))}
	}
	must(t, p.markCollection(end, time.Now(), "tps", lines))
	g.onSend = func(string) error { return addLine(p.logPath(), row) }
	checkMetric(t, p.queryMetrics("tps", 1).tps, 20)
	must(t, addLine(p.logPath(), "new ordinary"))
	want := append(slices.Clone(older[len(older)-399:]), "new ordinary")
	for _, cursor := range []string{"", fmt.Sprintf("%d:0", end.inode)} {
		page, err := p.logUpdate(cursor, false)
		must(t, err)
		if page["reset"] != true || !slices.Equal(page["lines"].([]string), want) {
			t.Fatalf("普通行没有补齐，行数 %d", len(page["lines"].([]string)))
		}
		next, err := p.logUpdate(str(page["cursor"]), false)
		must(t, err)
		if next["reset"] != false || len(next["lines"].([]string)) != 0 {
			t.Fatal(next)
		}
	}
	raw, err := p.logUpdate("", true)
	must(t, err)
	if len(raw["lines"].([]string)) != 400 || len(raw["collection"].([]int)) != 399 || raw["lines"].([]string)[399] != "new ordinary" {
		t.Fatal("原始视图超过行数限制或缺少行归属")
	}
	// 原地改写同一偏移的另一条内容，旧摘要不能藏掉新行。
	revised := strings.Replace(row, "20.0", "10.0", 1)
	f, err := os.OpenFile(p.logPath(), os.O_WRONLY, 0)
	must(t, err)
	_, err = f.WriteAt([]byte(revised), int64(len(prefix)))
	must(t, err)
	must(t, f.Close())
	page, err := p.logUpdate("", false)
	must(t, err)
	want = append(slices.Clone(older[len(older)-398:]), revised, "new ordinary")
	if !slices.Equal(page["lines"].([]string), want) {
		t.Fatal("改写后的行没有显示")
	}
}

func TestPendingReceiptClearsOnLogOrProcessChange(t *testing.T) {
	for _, rotation := range []bool{false, true} {
		p, g := testPanel(t)
		g.online = true
		row := capturedLines(t, "paper-1.21.1-133-ticks")[0]
		p.collection.setProcess(1)
		must(t, p.sendConsoleCommand("tps"))
		started := int64(2)
		if rotation {
			started = 1
			must(t, os.Rename(p.logPath(), p.logPath()+".old"))
			put(t, p.logPath(), "")
		}
		g.onSend = func(string) error { return addLine(p.logPath(), row) }
		checkMetric(t, p.queryMetrics("tps", started).tps, 20)
		got, err := p.logUpdate("", true)
		must(t, err)
		if len(g.sent) != 2 || !slices.Equal(got["collection"].([]int), []int{0}) {
			t.Fatal(g.sent, got)
		}
	}
}

func TestLateAutomaticReplyBeforeManualIsStillUnowned(t *testing.T) {
	p, g := testPanel(t)
	g.online = true
	row := capturedLines(t, "paper-1.21.1-133-ticks")[0]
	checkMetric(t, p.queryMetrics("tps", 1).tps, -1)
	must(t, p.sendConsoleCommand("tps"))
	must(t, addLine(p.logPath(), row))
	// 第一份回执属于已经超时的自动查询，手动命令仍在队列里。
	checkMetric(t, p.queryMetrics("tps", 1).tps, -1)
	if len(g.sent) != 2 {
		t.Fatal(g.sent)
	}
	must(t, addLine(p.logPath(), row))
	g.onSend = func(string) error { return addLine(p.logPath(), row) }
	checkMetric(t, p.queryMetrics("tps", 1).tps, 20)
	page, err := p.logUpdate("", true)
	must(t, err)
	if !slices.Equal(page["lines"].([]string), []string{row, row, row}) || !slices.Equal(page["collection"].([]int), []int{2}) {
		t.Fatal(page)
	}
}
