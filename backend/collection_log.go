package main

import (
	"bytes"
	"crypto/sha256"
	"io"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const metricReplyWindow = 1200 * time.Millisecond
const metricReadLimit int64 = 256 << 10

type collectionLog struct {
	send    sync.Mutex
	pending map[string]*pendingMetric
	process int64
	file    string
	view    sync.RWMutex
	active  *logCursor
}

type pendingMetric struct {
	cursor       logCursor
	reply        metricReply
	count        int
	sent         time.Time
	fence        string
	needBoundary bool
}

// 手动或计划命令可能刚写入 stdin，游戏还未处理。按发出顺序核销完整回执。
func metricCommandName(raw string) string {
	fields := executedCommand(raw)
	if len(fields) == 0 {
		return ""
	}
	switch fields[0] {
	case "tps", "mspt":
		return fields[0]
	case "tick":
		if len(fields) == 2 && fields[1] == "query" {
			return "tick query"
		}
	case "spark", "forge", "neoforge":
		if len(fields) == 2 && fields[1] == "tps" {
			return fields[0] + " tps"
		}
	}
	return ""
}

func (p *panel) lifecycleCommand(raw string) bool {
	if g, ok := p.control.(*localGame); ok && raw == g.stopCommand {
		return true
	}
	fields := executedCommand(raw)
	return len(fields) > 0 && slices.Contains([]string{"stop", "restart", "end", "shutdown", "save-off", "save-on"}, fields[0])
}

// 去掉命名空间和「execute … run」前缀，得到真正执行的指令。
func executedCommand(raw string) []string {
	fields := strings.Fields(raw)
	for len(fields) > 0 {
		if _, name, ok := strings.Cut(fields[0], ":"); ok {
			fields[0] = name
		}
		if fields[0] != "execute" {
			break
		}
		i := slices.Index(fields[1:], "run")
		if i < 0 {
			return nil
		}
		fields = fields[i+2:]
	}
	return fields
}

func (c *collectionLog) setProcess(started int64) {
	if started != 0 {
		if c.process != 0 && c.process != started {
			clear(c.pending)
		}
		c.process = started
	}
}

func (p *panel) sendConsoleCommand(raw string) error {
	cmd := metricCommandName(raw)
	if cmd == "" {
		return p.control.Send(raw)
	}
	c := &p.collection
	c.send.Lock()
	defer c.send.Unlock()
	c.setProcess(p.control.Status().StartedAt)
	var start logCursor
	if f, err := openInstanceLog(p.logPath()); err == nil {
		if start, _, err = statLogFile(f); err == nil {
			c.drain(cmd, f, start)
		}
		f.Close()
	}
	sent := time.Now()
	if err := p.control.Send(raw); err != nil {
		return err
	}
	pending := c.expect(cmd, start)
	pending.sent, pending.fence, pending.needBoundary = sent, "", true
	return nil
}

func (c *collectionLog) expect(cmd string, start logCursor) *pendingMetric {
	if c.pending == nil {
		c.pending = make(map[string]*pendingMetric)
	}
	if c.pending[cmd] == nil {
		c.pending[cmd] = &pendingMetric{cursor: start, reply: metricReply{command: cmd}}
	}
	pending := c.pending[cmd]
	pending.count++
	return pending
}

func readMetricLines(f *os.File, start, end int64, visit func(int64, []byte) bool) (int64, error) {
	data, err := io.ReadAll(io.NewSectionReader(f, start, min(end-start, metricReadLimit)))
	if err != nil {
		return start, err
	}
	for {
		line, rest, ok := bytes.Cut(data, []byte{'\n'})
		if !ok {
			return start, nil
		}
		pos := start
		start += int64(len(line)) + 1
		if visit(pos, line) {
			return start, nil
		}
		data = rest
	}
}

func (c *collectionLog) drain(cmd string, f *os.File, end logCursor) {
	pending := c.pending[cmd]
	if pending == nil {
		return
	}
	if pending.cursor.inode != end.inode || pending.cursor.offset > end.offset {
		delete(c.pending, cmd)
		return
	}
	cp := logFileCodePage(f.Name())
	pos, err := readMetricLines(f, pending.cursor.offset, end.offset, func(_ int64, line []byte) bool {
		text := cp.decode(line)
		if pending.fence != "" && metricFenceReply(text, pending.fence) {
			pending.count = 0
		} else if _, _, last := pending.reply.observe(text); last {
			pending.count--
			pending.reply = metricReply{command: cmd}
		}
		return pending.count == 0
	})
	if err == nil {
		pending.cursor.offset = pos
	}
	if pending.count == 0 {
		delete(c.pending, cmd)
	}
}

type collectionLine struct {
	offset int64
	digest [sha256.Size]byte
}

func (p *panel) markCollection(start logCursor, sent time.Time, cmd string, lines []collectionLine) error {
	if p.db == nil {
		return nil
	}
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	file := strconv.FormatUint(start.inode, 10)
	// 保留当前日志的全部归属，默认视图可以跨过连续的采集输出回看普通行。
	if file != p.collection.file {
		if _, err = tx.Exec("DELETE FROM collection_lines WHERE file<>?", file); err != nil {
			return err
		}
	}
	for _, line := range lines {
		if _, err = tx.Exec("INSERT OR REPLACE INTO collection_lines VALUES(?,?,?,?,?)", file, line.offset, sent.UnixMilli(), cmd, line.digest[:]); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	p.collection.file = file
	return nil
}

func metricFenceReply(raw, marker string) bool {
	return serverSaid(raw, "Storage "+marker+" has the following contents: {}") ||
		serverSaid(raw, "存储"+marker+"含有以下内容：{}")
}

func (p *panel) queryMetrics(command string, started int64) tickMetrics {
	c := &p.collection
	c.send.Lock()
	defer c.send.Unlock()
	c.setProcess(started)
	f, err := openInstanceLog(p.logPath())
	if err != nil {
		return tickMetrics{}
	}
	defer f.Close()
	start, _, err := statLogFile(f)
	if err != nil {
		return tickMetrics{}
	}
	c.drain(command, f, start)
	owned := c.pending[command] == nil
	if pending := c.pending[command]; pending != nil && pending.needBoundary {
		if time.Since(pending.sent) < metricReplyWindow {
			return tickMetrics{}
		}
		// 旧手动指令可能无输出。只在此时用唯一、只读的游戏线程回执确定执行边界。
		// spark 插件可异步回显，原生命令的先后顺序无法替它确认归属。
		if command != "spark tps" && pending.fence == "" {
			id, err := uniqueID()
			if err == nil {
				pending.fence = "mc_panel:metrics_" + id
				_, owned, _ = p.readCommandReply(f, start, "data get storage "+pending.fence, pending.fence, true)
				if owned {
					delete(c.pending, command)
				}
				start, _, err = statLogFile(f)
				if err != nil {
					return tickMetrics{}
				}
			}
		}
	}
	got, complete, accepted := p.readCommandReply(f, start, command, "", owned)
	if accepted && (!complete || c.pending[command] != nil) {
		// 超时的自动命令也可能晚于下一次手动发送才输出，保留它在队列里的位置。
		pending := c.expect(command, start)
		pending.needBoundary = pending.needBoundary || complete
	}
	return got
}

func (p *panel) readCommandReply(f *os.File, start logCursor, command, fence string, owned bool) (tickMetrics, bool, bool) {
	c := &p.collection
	c.view.Lock()
	c.active = &start
	c.view.Unlock()
	defer func() {
		c.view.Lock()
		c.active = nil
		c.view.Unlock()
	}()
	sent := time.Now()
	if err := p.control.Send(command); err != nil {
		return tickMetrics{}, false, false
	}
	parser := metricReply{command: command}
	var result tickMetrics
	var lines []collectionLine
	cp := logFileCodePage(f.Name())
	pos := start.offset
	for time.Since(sent) < metricReplyWindow {
		st, err := f.Stat()
		if err != nil || st.Size() < pos || st.Size()-start.offset > metricReadLimit {
			return tickMetrics{}, false, true
		}
		var complete bool
		pos, err = readMetricLines(f, pos, st.Size(), func(at int64, line []byte) bool {
			text := cp.decode(line)
			if fence != "" {
				complete = metricFenceReply(text, fence)
				if !complete {
					return false
				}
			} else {
				got, matched, last := parser.observe(text)
				result.fill(got)
				owned, complete = owned && matched, last
			}
			if owned {
				lines = append(lines, collectionLine{at, sha256.Sum256(line)})
			}
			return complete
		})
		if err != nil {
			return tickMetrics{}, false, true
		}
		if complete {
			if owned {
				if err := p.markCollection(start, sent, command, lines); err != nil {
					log.Printf("保存 %s 采集回执位置：%v", command, err)
				}
			}
			return result, true, true
		}
		time.Sleep(60 * time.Millisecond)
	}
	return result, false, true
}
