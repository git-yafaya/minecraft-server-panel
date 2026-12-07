package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const logStamp = `^\[(\d{2})(\d{1,2})月(\d{4}) (\d{2}):(\d{2}):(\d{2})\.(\d{3})\] `

var ansiGameStyle = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\))`)

func stripGameFormatting(line string) string {
	if strings.ContainsRune(line, '§') {
		line = gameStyle.ReplaceAllString(line, "")
	}
	if strings.ContainsRune(line, '\x1b') {
		line = ansiGameStyle.ReplaceAllString(line, "")
	}
	return line
}

// Paper 的终端将时间与级别放在同一括号，文件日志和 FML 则保留线程与可选记录器。
var serverLog = regexp.MustCompile(`^\[([0-9A-Za-z月:. -]+)\] \[([^\]]+)/(INFO|WARN)\](?: \[([^\]]*)\])?: (.*)$`)
var terminalLog = regexp.MustCompile(`^\[(\d\d:\d\d:\d\d) (INFO|WARN)\]: (.*)$`)

type consoleLine struct{ stamp, thread, level, logger, message string }

func splitConsoleLine(line string) (consoleLine, bool) {
	if m := serverLog.FindStringSubmatch(line); m != nil {
		return consoleLine{m[1], m[2], m[3], m[4], m[5]}, true
	}
	if m := terminalLog.FindStringSubmatch(line); m != nil {
		return consoleLine{stamp: m[1], level: m[2], message: m[3]}, true
	}
	return consoleLine{}, false
}

var fullChineseStamp = regexp.MustCompile(logStamp)
var warningLine = regexp.MustCompile(`^Can't keep up! Is the server overloaded\? Running (\d{1,12})ms or (\d{1,12}) ticks behind$`)
var leaveLine = regexp.MustCompile(`^([\pL\pN_.-]{1,16}) lost connection: (.+)$`)
var joinLine = regexp.MustCompile(`^([\pL\pN_.-]{1,16})\[[^\r\n]{1,255}\] logged in with entity id -?\d+ at \([^\r\n]{1,255}\)$`)
var joinNotice = regexp.MustCompile(`^([\pL\pN_.-]{1,16})(?: (?:\(formerly known as [\pL\pN_.-]{1,16}\) )?joined the game|(?:（之前被称为[\pL\pN_.-]{1,16}）)?加入了游戏)$`)
var leaveNotice = regexp.MustCompile(`^([\pL\pN_.-]{1,16})(?: left the game|退出了游戏)$`)

const leaveWithoutReason = "离开游戏（日志未提供原因）"

func eventTime(match []string) (int64, bool) {
	var n [7]int
	for i := range n {
		n[i], _ = strconv.Atoi(match[i+1])
	}
	t := time.Date(n[2], time.Month(n[1]), n[0], n[3], n[4], n[5], n[6]*1e6, time.Local)
	return t.UnixMilli(), n[2] > 0 && t.Day() == n[0] && int(t.Month()) == n[1] && t.Hour() == n[3] && t.Minute() == n[4] && t.Second() == n[5]
}

type logEvent struct {
	at, behind, ticks int64
	name, reason      string
}

func (line consoleLine) timestamp(reference time.Time) (int64, bool) {
	if len(line.stamp) == 8 {
		t, err := time.Parse("15:04:05", line.stamp)
		if err != nil {
			return 0, false
		}
		at := time.Date(reference.Year(), reference.Month(), reference.Day(), t.Hour(), t.Minute(), t.Second(), 0, reference.Location())
		if at.After(reference) {
			at = at.AddDate(0, 0, -1)
		}
		return at.UnixMilli(), true
	}
	if m := fullChineseStamp.FindStringSubmatch("[" + line.stamp + "] "); m != nil {
		return eventTime(m)
	}
	t, err := time.ParseInLocation("02Jan2006 15:04:05.000", line.stamp, reference.Location())
	return t.UnixMilli(), err == nil
}

func (line consoleLine) from(class string) bool {
	return line.logger == "" || line.logger == "net.minecraft.server."+class+"/" || line.logger == "minecraft/"+class[strings.LastIndex(class, ".")+1:]
}

func parseEvent(line string) (logEvent, bool) { return parseEventAt(line, time.Now()) }

func parseEventAt(raw string, reference time.Time) (ev logEvent, ok bool) {
	if !strings.Contains(raw, "logged in with entity id") && !strings.Contains(raw, "lost connection:") &&
		!strings.Contains(raw, "Can't keep up!") && !strings.Contains(raw, "the game") &&
		!strings.Contains(raw, "加入了游戏") && !strings.Contains(raw, "退出了游戏") {
		return ev, false
	}
	line, ok := splitConsoleLine(stripGameFormatting(raw))
	if !ok || line.thread != "" && line.thread != "Server thread" {
		return ev, false
	}
	if ev.at, ok = line.timestamp(reference); !ok {
		return ev, false
	}
	if line.level == "WARN" && line.from("MinecraftServer") {
		if m := warningLine.FindStringSubmatch(line.message); m != nil {
			ev.behind, _ = strconv.ParseInt(m[1], 10, 64)
			ev.ticks, _ = strconv.ParseInt(m[2], 10, 64)
			return ev, true
		}
	}
	if line.level != "INFO" {
		return ev, false
	}
	if m := leaveLine.FindStringSubmatch(line.message); m != nil && line.from("network.ServerGamePacketListenerImpl") {
		ev.name, ev.reason = m[1], m[2]
		if r := []rune(ev.reason); len(r) > 2048 {
			ev.reason = string(r[:2048]) + "…"
		}
		return ev, true
	}
	if m := joinLine.FindStringSubmatch(line.message); m != nil && line.from("players.PlayerList") {
		ev.name = m[1]
		return ev, true
	}
	if line.from("MinecraftServer") {
		if m := joinNotice.FindStringSubmatch(line.message); m != nil {
			ev.name = m[1]
			return ev, true
		}
		if m := leaveNotice.FindStringSubmatch(line.message); m != nil {
			ev.name, ev.reason = m[1], leaveWithoutReason
			return ev, true
		}
	}
	return ev, false
}

type logCursor struct {
	inode  uint64
	offset int64
}

func cursorFor(st os.FileInfo) logCursor { return logCursor{mark(st).inode, st.Size()} }
func openInstanceLog(path string) (*os.File, error) {
	dir := filepath.Dir(path)
	return adapterFile(filepath.Dir(dir), filepath.Join(filepath.Base(dir), filepath.Base(path)))
}
func logUpdate(path, cursor string) (object, error) {
	f, e := openInstanceLog(path)
	if errors.Is(e, os.ErrNotExist) {
		return object{"cursor": "", "reset": true, "lines": []string{}}, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return nil, e
	}
	pos := cursorFor(st)
	ident := strconv.FormatUint(pos.inode, 10)
	ino, num, _ := strings.Cut(cursor, ":")
	offset, err := strconv.ParseInt(num, 10, 64)
	const limit int64 = 98304
	reset := err != nil || ino != ident || offset < 0 || offset > st.Size() || st.Size()-offset > limit
	if reset {
		offset = max(int64(0), st.Size()-limit)
	}
	b, e := io.ReadAll(io.NewSectionReader(f, offset, limit))
	if e != nil {
		return nil, e
	}
	if reset && offset > 0 {
		i := bytes.IndexByte(b, '\n') + 1
		if i == 0 {
			i = len(b)
		}
		offset += int64(i)
		b = b[i:]
	}
	end := bytes.LastIndexByte(b, '\n') + 1
	lines := []string{}
	if end > 0 {
		lines = strings.Split(strings.ToValidUTF8(string(b[:end-1]), "�"), "\n")
		lines = lines[max(0, len(lines)-400):]
		for i := range lines {
			lines[i] = strings.TrimSuffix(lines[i], "\r")
		}
	}
	return object{"cursor": fmt.Sprintf("%s:%d", ident, offset+int64(end)), "reset": reset, "lines": lines}, nil
}
func logEvents(path string, prev logCursor) (logCursor, []logEvent, error) {
	f, e := openInstanceLog(path)
	if os.IsNotExist(e) {
		return prev, nil, nil
	}
	if e != nil {
		return prev, nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return prev, nil, e
	}
	pos := cursorFor(st)
	offset := int64(0)
	if prev.inode == pos.inode && prev.offset <= pos.offset {
		offset = prev.offset
	}
	if _, e = f.Seek(offset, io.SeekStart); e != nil {
		return prev, nil, e
	}
	var found []logEvent
	e = completeLines(f, func(line string) {
		if row, ok := parseEventAt(line, st.ModTime()); ok {
			found = append(found, row)
		}
	})
	if e != nil {
		return prev, nil, e
	}
	pos.offset, e = f.Seek(0, io.SeekCurrent)
	return pos, found, e
}

type logSignature struct {
	inode          uint64
	size, modified int64
}

func scanLog(path string, visit func(string) bool) error {
	f, e := openInstanceLog(path)
	if e != nil {
		return e
	}
	defer f.Close()
	var src io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		z, e := gzip.NewReader(f)
		if e != nil {
			return e
		}
		defer z.Close()
		src = z
	}
	reader := bufio.NewReader(src)
	for {
		line, e := reader.ReadString('\n')
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
		if visit(strings.TrimRight(line, "\r\n")) {
			return nil
		}
	}
}
func archivePaths(path string, date time.Time) []string {
	dir := filepath.Dir(path)
	root, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		return nil
	}
	defer root.Close()
	entries, err := adapterEntries(root, filepath.Base(dir))
	if err != nil {
		return nil
	}
	var names []string
	prefix := date.Format("2006-01-02") + "-"
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), prefix) && strings.HasSuffix(entry.Name(), ".log.gz") {
			names = append(names, filepath.Join(dir, entry.Name()))
		}
	}
	slices.Reverse(names)
	return names
}
func dayEnd(day time.Time) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, -1, day.Location())
}

func archivedEvents(path string, indexed map[string]logSignature, now time.Time) (map[string]logSignature, []logEvent) {
	current := map[string]logSignature{}
	var found []logEvent
	for _, day := range []time.Time{now, now.AddDate(0, 0, -1)} {
		for _, file := range archivePaths(path, day) {
			st, e := os.Stat(file)
			if e != nil {
				continue
			}
			sig := logSignature{cursorFor(st).inode, st.Size(), st.ModTime().UnixNano()}
			if indexed[file] != sig {
				var batch []logEvent
				e = scanLog(file, func(line string) bool {
					if row, ok := parseEventAt(line, dayEnd(day)); ok && row.name != "" {
						batch = append(batch, row)
					}
					return false
				})
				if e != nil {
					continue
				}
				found = append(found, batch...)
			}
			current[file] = sig
		}
	}
	return current, found
}
func logContext(path string, event logEvent) object {
	day := time.UnixMilli(event.at)
	paths := []string{path}
	for _, off := range []int{0, 1, -1} {
		paths = append(paths, archivePaths(path, day.AddDate(0, 0, off))...)
	}
	for _, file := range paths {
		st, err := os.Stat(file)
		if err != nil {
			continue
		}
		reference := st.ModTime()
		if file != path {
			if date, err := time.ParseInLocation("2006-01-02", filepath.Base(file)[:10], day.Location()); err == nil {
				reference = dayEnd(date)
			}
		}
		lines := make([]string, 0, 61)
		index := -1
		e := scanLog(file, func(line string) bool {
			hit := false
			if index < 0 {
				v, ok := parseEventAt(line, reference)
				hit = ok && v == event
			}
			if len(line) > 4096 {
				line = strings.ToValidUTF8(line[:4096], "�") + "…"
			}
			if hit {
				index = len(lines)
			} else if index < 0 && len(lines) >= 30 {
				copy(lines, lines[1:])
				lines = lines[:29]
			}
			lines = append(lines, line)
			return index >= 0 && len(lines) == index+31
		})
		if e == nil && index >= 0 {
			return object{"source": filepath.Base(file), "index": index, "lines": lines}
		}
	}
	return nil
}
