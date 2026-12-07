package main

import (
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type tickMetrics struct {
	tps, mspt             *float64
	tpsSource, msptSource string
	tpsAt                 time.Time
}

func (m *tickMetrics) fill(other tickMetrics) {
	if m.tps == nil && other.tps != nil {
		m.tps, m.tpsAt, m.tpsSource = other.tps, other.tpsAt, other.tpsSource
	}
	if m.mspt == nil && other.mspt != nil {
		m.mspt, m.msptSource = other.mspt, other.msptSource
	}
}

func (m tickMetrics) primarySource() string {
	if m.tpsSource == "tick query（估算）" {
		return "tick query"
	}
	if m.tpsSource != "" {
		return m.tpsSource
	}
	return m.msptSource
}

func bridgeMetrics(world worldReading) tickMetrics {
	m := tickMetrics{}
	if world.TPS != nil {
		m.tps, m.tpsSource, m.tpsAt = world.TPS, "KubeJS", world.At
	}
	if world.MSPT != nil {
		m.mspt, m.msptSource = world.MSPT, "KubeJS"
	}
	return m
}

type cachedCommandMetrics struct {
	sync.RWMutex
	world string
	start int64
	at    time.Time
	data  tickMetrics
}

// 网页仅取最近一次后台采样。开启多个页面不会往游戏控制台重复发送命令。
func (p *panel) currentMetrics(name string, status gameStatus, reading worldReading) tickMetrics {
	if !status.Online || p.serverEdition() != "java" {
		return tickMetrics{}
	}
	m := bridgeMetrics(reading)
	c := &p.commandMetrics
	c.RLock()
	defer c.RUnlock()
	if status.Managed && c.world == name && c.start == status.StartedAt && time.Since(c.at) < 2*intervalSeconds*time.Second {
		m.fill(c.data)
	}
	return m
}

var releaseVersion = regexp.MustCompile(`^(?:(?:Paper|Purpur|Spigot|Fabric|Quilt|Forge|NeoForge|Minecraft(?: Java)?) )?(\d{1,3})\.(\d{1,3})(?:\.(\d{1,3}))?$`)

func hasTickQuery(version string) bool {
	m := releaseVersion.FindStringSubmatch(version)
	if m == nil {
		return false
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	patch, _ := strconv.Atoi(m[3])
	return major >= 26 || major == 1 && (minor > 20 || minor == 20 && patch >= 3)
}

var sparkJar = regexp.MustCompile(`(?i)^spark(?:-[a-z0-9_.+-]+)?\.jar$`)

func (p *panel) hasSpark() bool {
	root, err := os.OpenRoot(p.game)
	if err != nil {
		return false
	}
	defer root.Close()
	for _, name := range []string{"mods", "plugins"} {
		entries, err := adapterEntries(root, name)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if sparkJar.MatchString(entry.Name()) {
				if st, err := root.Stat(name + "/" + entry.Name()); err == nil && st.Mode().IsRegular() {
					return true
				}
			}
		}
	}
	return false
}

func (p *panel) sampleMetrics(name string, status gameStatus, reading worldReading) tickMetrics {
	m := bridgeMetrics(reading)
	var fallback tickMetrics
	if status.Online && status.Managed && !p.busy() && (m.tps == nil || m.mspt == nil) {
		b := p.configuredBuild()
		if b.minecraft == "" {
			b.minecraft = status.Version
		}
		for _, cmd := range metricCommands(b, m.tps == nil && p.hasSpark()) {
			if m.tps != nil && m.mspt != nil || p.busy() {
				break
			}
			if cmd == "tps" && m.tps != nil || cmd == "mspt" && m.mspt != nil {
				continue
			}
			got := p.queryMetrics(cmd, status.StartedAt)
			m.fill(got)
			fallback.fill(got)
		}
	}
	c := &p.commandMetrics
	c.Lock()
	c.world, c.start, c.at, c.data = name, status.StartedAt, time.Now(), fallback
	c.Unlock()
	return m
}

func metricCommands(b serverBuild, spark bool) []string {
	var commands []string
	if spark {
		commands = append(commands, "spark tps")
	}
	switch b.loader {
	case "NeoForge":
		commands = append(commands, "neoforge tps")
	case "Forge":
		commands = append(commands, "forge tps")
	case "Paper", "Purpur":
		commands = append(commands, "tps", "mspt")
	}
	if hasTickQuery(b.minecraft) {
		commands = append(commands, "tick query")
	}
	return commands
}

const metricNumber = `\d{1,10}(?:[.,]\d{1,6})?`
const metricField = `(` + metricNumber + `)`

var neoOverall = regexp.MustCompile(`^Overall: ` + metricField + ` TPS \(` + metricField + ` ms/tick\)$`)
var neoOverallCN = regexp.MustCompile(`^总体：` + metricField + `TPS \(` + metricField + `毫秒/刻\)$`)
var forgeOverall = regexp.MustCompile(`^Overall: Mean tick time: ` + metricField + ` ms\. Mean TPS: ` + metricField + `$`)
var sparkTPS = regexp.MustCompile(`^\*?` + metricField + `(?:, \*?` + metricNumber + `){4}$`)
var paperTPS = regexp.MustCompile(`^TPS from last 1m, 5m, 15m: ` + metricField + `\*?(?:, ` + metricNumber + `\*?){2}$`)
var purpurTPS = regexp.MustCompile(`^TPS from last 5s, 1m, 5m, 15m: ` + metricField + `\*?(?:, ` + metricNumber + `\*?){3}$`)

const metricTriple = metricNumber + `/` + metricNumber + `/` + metricNumber

var paperMSPT = regexp.MustCompile(`^◴ ` + metricField + `/` + metricNumber + `/` + metricNumber + `(?:, ` + metricTriple + `){2}$`)
var targetRate = regexp.MustCompile(`^Target tick rate: ` + metricField + ` per second(?:\.| \(ignored, reference only\)\.)$`)
var targetRateCN = regexp.MustCompile(`^目标速率：` + metricField + `刻每秒(?:。|（已忽略，仅供参考）。)$`)
var averageTime = regexp.MustCompile(`^Average time per tick: ` + metricField + `ms(?: \(Target: ` + metricNumber + `ms\))?$`)
var averageTimeCN = regexp.MustCompile(`^每刻平均时间：` + metricField + `毫秒(?:（目标：` + metricNumber + `毫秒）)?$`)

func metricValue(value string) *float64 {
	n, err := strconv.ParseFloat(strings.ReplaceAll(value, ",", "."), 64)
	if err != nil || n < 0 || math.IsInf(n, 0) || math.IsNaN(n) {
		return nil
	}
	return &n
}

var neoDimension = regexp.MustCompile(`^[\pL\pN_.:/ -]{1,160}(?:: ` + metricNumber + ` TPS \(` + metricNumber + ` ms/tick\)|：` + metricNumber + `TPS \(` + metricNumber + `毫秒/刻\))$`)

const dimensionID = `[a-z0-9_.-]+:[a-z0-9_./-]+`

var forgeDimension = regexp.MustCompile(`^Dim ` + dimensionID + `(?: \(` + dimensionID + `\))?: Mean tick time: ` + metricNumber + ` ms\. Mean TPS: ` + metricNumber + `$`)
var tickPercentiles = regexp.MustCompile(`^(?:Percentiles: P50: ` + metricNumber + `ms P95: ` + metricNumber + `ms P99: ` + metricNumber + `ms(?:, sample: |\. Sample: )[0-9]+|百分位数：50%：` + metricNumber + `毫秒 95%：` + metricNumber + `毫秒 99%：` + metricNumber + `毫秒，共采样：[0-9]+)$`)

const sparkQuartet = metricTriple + `/` + metricNumber

var sparkDurations = regexp.MustCompile(`^` + sparkQuartet + `;  ` + sparkQuartet + `$`)
var sparkCPU = regexp.MustCompile(`^` + metricNumber + `%, ` + metricNumber + `%, ` + metricNumber + `%  \((system|process)\)$`)

type metricReply struct {
	command         string
	step            int
	running, normal bool
	target          *float64
}

func (r *metricReply) estimatedTPS(mspt float64, printed string) *float64 {
	if !r.running || r.target == nil || *r.target <= 0 {
		return nil
	}
	if mspt > 0 {
		estimate := math.Min(*r.target, 1000/mspt)
		return &estimate
	}
	// 正常运行且目标周期不小于毫秒显示步长时，舍入到零的耗时仍能支持目标 TPS。
	_, fraction, _ := strings.Cut(strings.ReplaceAll(printed, ",", "."), ".")
	if r.normal && *r.target <= 1000*math.Pow10(len(fraction)) {
		return r.target
	}
	return nil
}

// matched 只承认该命令按顺序输出的原生模板，last 是这一份回执的最后一行。
func (r *metricReply) observe(raw string) (m tickMetrics, matched, last bool) {
	clean := stripGameFormatting(raw)
	line, framed := splitConsoleLine(clean)
	if !framed && (r.command != "tick query" || r.target == nil) {
		return
	}
	msg := strings.TrimSpace(clean)
	if framed {
		if line.level != "INFO" || !line.from("MinecraftServer") || r.command != "spark tps" && line.thread != "" && line.thread != "Server thread" {
			r.target = nil
			return
		}
		msg = strings.TrimSpace(line.message)
	}
	switch r.command {
	case "neoforge tps":
		f := neoOverall.FindStringSubmatch(msg)
		if f == nil {
			f = neoOverallCN.FindStringSubmatch(msg)
		}
		if f != nil {
			m.tps, m.mspt = metricValue(f[1]), metricValue(f[2])
			matched, last = true, true
		} else {
			matched = neoDimension.MatchString(msg)
		}
	case "forge tps":
		if f := forgeOverall.FindStringSubmatch(msg); f != nil {
			m.mspt, m.tps = metricValue(f[1]), metricValue(f[2])
			matched, last = true, true
		} else {
			matched = forgeDimension.MatchString(msg)
		}
	case "spark tps":
		body, ok := strings.CutPrefix(msg, "[⚡]")
		if !ok {
			return
		}
		body = strings.TrimSpace(body)
		switch {
		case body == "TPS from last 5s, 10s, 1m, 5m, 15m:":
			matched, r.step = r.step == 0, 1
		case r.step == 1:
			if f := sparkTPS.FindStringSubmatch(body); f != nil {
				m.tps, matched, r.step = metricValue(f[1]), true, 2
			}
		case (r.step == 2 || r.step == 5) && body == "":
			matched, r.step = true, r.step+1
		case (r.step == 2 || r.step == 3) && body == "Tick durations (min/med/95%ile/max ms) from last 10s, 1m:":
			matched, r.step = true, 4
		case r.step == 4 && sparkDurations.MatchString(body):
			matched, r.step = true, 5
		case (r.step == 3 || r.step == 6) && body == "CPU usage from last 10s, 1m, 15m:":
			matched, r.step = true, 7
		case r.step == 7 || r.step == 8:
			if f := sparkCPU.FindStringSubmatch(body); f != nil && (r.step == 7 && f[1] == "system" || r.step == 8 && f[1] == "process") {
				matched, last, r.step = true, r.step == 8, r.step+1
			}
		}
	case "tps":
		f := paperTPS.FindStringSubmatch(msg)
		if f == nil {
			f = purpurTPS.FindStringSubmatch(msg)
		}
		if f != nil {
			m.tps, matched, last = metricValue(f[1]), true, true
		}
	case "mspt":
		if msg == "Server tick times (avg/min/max) from last 5s, 10s, 1m:" {
			matched, r.step = r.step == 0, 1
		} else if r.step == 1 {
			if f := paperMSPT.FindStringSubmatch(msg); f != nil {
				m.mspt, matched, last = metricValue(f[1]), true, true
			}
			r.step = 0
		}
	case "tick query":
		// 26.3 为主线程的命令回执加了 System chat 前缀，续行仍然没有日志头。
		if framed && line.thread == "Server thread" {
			msg = strings.TrimPrefix(msg, "System chat: ")
		}
		before := r.step
		r.step = 0
		if r.target != nil {
			f := averageTime.FindStringSubmatch(msg)
			if f == nil {
				f = averageTimeCN.FindStringSubmatch(msg)
			}
			if f != nil {
				m.mspt, matched, r.step = metricValue(f[1]), before == 2, 3
				if m.mspt != nil {
					m.tps = r.estimatedTPS(*m.mspt, f[1])
				}
			}
			r.target = nil
		}
		if framed && r.step == 0 {
			f := targetRate.FindStringSubmatch(msg)
			if f == nil {
				f = targetRateCN.FindStringSubmatch(msg)
			}
			if f != nil {
				r.target, matched, r.step = metricValue(f[1]), before == 1, 2
			} else if before == 3 && tickPercentiles.MatchString(msg) {
				matched, last = true, true
			} else {
				r.running, r.normal = false, false
				switch msg {
				case "The game is running normally", "游戏正在以正常速度运行", "游戏现在以正常速度运行":
					r.running, r.normal, r.step = true, true, 1
				case "The game is running, but can't keep up with the target tick rate", "游戏正在运行，但无法达到目标速率", "游戏正在运行，但无法维持目标速率":
					r.running, r.step = true, 1
				case "The game is frozen", "游戏冻结中", "The game is sprinting", "游戏加速运行中":
					r.step = 1
				}
				matched = before == 0 && r.step == 1
			}
		}
	}
	label := r.command
	switch label {
	case "spark tps":
		label = "spark"
	case "tps", "mspt":
		label = "tps / mspt"
	}
	if m.tps != nil {
		m.tpsAt, m.tpsSource = time.Now(), label
		if r.command == "tick query" {
			m.tpsSource = "tick query（估算）"
		}
	}
	if m.mspt != nil {
		m.msptSource = label
	}
	return
}
