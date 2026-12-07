package main

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var profileRow = regexp.MustCompile(`^\[(\d+)\]\s+(?:\|\s+)*(.+?)\((\d+)/\d+\) - [\d.]+%/([\d.]+)%$`)
var profileDuration = regexp.MustCompile(`(?m)^Time span: (\d+) ms$`)
var profileTicks = regexp.MustCompile(`(?m)^Tick span: (\d+) ticks$`)
var profileLine = regexp.MustCompile(logStamp + `\[([^\]]+)/INFO\] \[net\.minecraft\.server\.MinecraftServer/\]: (.+)$`)
var reportName = regexp.MustCompile(`^Created debug report in ([^/\\\x00]{1,220}\.zip)$`)

func parseProfile(text string) (object, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	value := func(r *regexp.Regexp) int64 {
		m := r.FindStringSubmatch(text)
		if m == nil {
			return 0
		}
		n, _ := strconv.ParseInt(m[1], 10, 64)
		return n
	}
	dur, ticks := value(profileDuration), value(profileTicks)
	if dur <= 0 || ticks <= 0 {
		return nil, errors.New("游戏性能报告缺少有效的采样时长或 tick 数")
	}
	type item struct {
		path  []string
		calls int64
		total float64
		order int
	}
	leaves := map[string]item{}
	var stack []string
	var tick, idle *float64
	dump, _, _ := strings.Cut(text, "--- END PROFILE DUMP ---")
	for index, line := range strings.Split(dump, "\n") {
		m := profileRow.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		depth, e := strconv.Atoi(m[1])
		calls, e2 := strconv.ParseInt(m[3], 10, 64)
		total, e3 := strconv.ParseFloat(m[4], 64)
		if e != nil || e2 != nil || e3 != nil || depth > len(stack) || total > 100 {
			return nil, errors.New("游戏性能报告中的层级或计时无效")
		}
		stack = append(stack[:depth], m[2])
		if depth == 0 {
			switch m[2] {
			case "tick":
				tick = &total
			case "nextTickWait":
				idle = &total
			}
		} else if stack[0] == "tick" {
			path := slices.Clone(stack[1:])
			delete(leaves, strings.Join(path[:len(path)-1], "\x00"))
			leaves[strings.Join(path, "\x00")] = item{path, calls, total, index}
		}
	}
	if tick == nil {
		return nil, errors.New("游戏性能报告缺少 tick 计时")
	}
	rank := make([]item, 0, len(leaves))
	for _, v := range leaves {
		rank = append(rank, v)
	}
	slices.SortFunc(rank, func(a, b item) int {
		if a.total > b.total {
			return -1
		}
		if a.total < b.total {
			return 1
		}
		return a.order - b.order
	})
	hot := []object{}
	for _, v := range rank[:min(len(rank), 6)] {
		if *tick > 0 && v.total > 0 {
			hot = append(hot, object{"path": v.path, "calls": v.calls, "share": math.RoundToEven(v.total / *tick * 1000) / 10})
		}
	}
	return object{"durationMs": dur, "ticks": ticks, "tickPct": tick, "idlePct": idle, "hot": hot}, nil
}
func archivedReport(path string) (object, error) {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() {
		return nil, errors.New("未找到对应的游戏性能报告")
	}
	z, e := zip.OpenReader(path)
	if e != nil {
		return nil, e
	}
	defer z.Close()
	load := func(name string, limit int64) ([]byte, error) {
		r, e := z.Open(name)
		if e != nil {
			return nil, e
		}
		defer r.Close()
		b, e := io.ReadAll(io.LimitReader(r, limit+1))
		if int64(len(b)) > limit {
			return nil, errors.New("游戏性能报告超过单次采样的读取上限")
		}
		return b, e
	}
	b, e := load("server/profiling.txt", 16<<20)
	if e != nil {
		return nil, e
	}
	report, e := parseProfile(string(b))
	if e != nil {
		return nil, e
	}
	b, e = load("server/metrics/ticking.csv", 1<<20)
	if e != nil {
		return nil, e
	}
	r := csv.NewReader(bytes.NewReader(b))
	report["longestMs"] = nil
	header, e := r.Read()
	if e == io.EOF {
		return report, nil
	}
	if e != nil {
		return nil, e
	}
	i := slices.Index(header, "ticktime")
	if i < 0 {
		return nil, errors.New("采样报告缺少 ticktime 列，请核对服务端生成的报告。")
	}
	peak := -1.0
	usable := true
	for {
		row, e := r.Read()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		n, e := strconv.ParseFloat(row[i], 64)
		if e != nil {
			return nil, e
		}
		if n < 0 || math.IsInf(n, 0) || math.IsNaN(n) {
			usable = false
		}
		peak = max(peak, n/1e6)
	}
	if usable && peak >= 0 {
		report["longestMs"] = math.RoundToEven(peak*100) / 100
	}
	return report, nil
}

type profileRun struct {
	at, end int64
	file    string
}

func (run *profileRun) observe(line string) error {
	m := profileLine.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	at, ok := eventTime(m)
	if !ok {
		return nil
	}
	msg := m[9]
	if m[8] == "Server thread" {
		switch {
		case strings.HasPrefix(msg, "Started 10 second performance profiling run"):
			*run = profileRun{at: at}
		case strings.HasPrefix(msg, "Stopped performance profiling after ") && run.at > 0:
			run.end = at
		case strings.Contains(strings.ToLower(msg), "profiling") && strings.Contains(strings.ToLower(msg), "already"):
			return errors.New("服务端已有性能采样正在运行")
		}
	} else if run.end != 0 {
		if match := reportName.FindStringSubmatch(msg); match != nil {
			run.file = match[1]
		}
	}
	return nil
}
func (p *panel) captureProfile(name string) error {
	folder, e := p.folder(name)
	if e != nil {
		return e
	}
	pid, e := p.control.Holder(folder)
	if e != nil {
		return e
	}
	if !validPID(pid) {
		return errors.New("请在服务端正常运行时采样")
	}
	p.setProgress("正在采样游戏线程，耗时 10 秒")
	f, e := logTail(p.logPath())
	if e != nil {
		return e
	}
	defer f.Close()
	if e = p.control.Send("perf start"); e != nil {
		return e
	}
	var current profileRun
	e = waitFor(90*time.Second, "未收到本次采样的完整报告，请查看控制台", func() (bool, error) {
		var observed error
		e := completeLines(f, func(line string) {
			if current.file == "" && observed == nil {
				observed = current.observe(line)
			}
		})
		if e != nil || observed != nil {
			return false, errors.Join(e, observed)
		}
		holder, e := p.control.Holder(folder)
		if e != nil {
			return false, e
		}
		if holder != pid {
			return false, errors.New("游戏进程已切换，本次采样中止")
		}
		if current.end != 0 {
			p.setProgress("游戏采样已结束，正在等候完整报告")
		}
		return current.file != "", nil
	})
	if e != nil {
		return e
	}
	if current.end <= current.at {
		return errors.New("采样开始和结束时间异常")
	}
	report, e := archivedReport(filepath.Join(p.game, "debug/profiling", current.file))
	if e != nil {
		return e
	}
	report["at"], report["end"], report["world"] = current.at, current.end, name
	b, e := json.Marshal(report)
	if e != nil {
		return e
	}
	if _, e = p.db.Exec("INSERT OR REPLACE INTO profiles(at,ended,report) VALUES(?,?,?)", current.at, current.end, string(b)); e != nil {
		return e
	}
	p.setProgress("卡顿诊断采样已保存")
	return nil
}
