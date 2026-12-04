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
	"syscall"
	"time"
)

const logStamp = `^\[(\d{2})(\d{1,2})月(\d{4}) (\d{2}):(\d{2}):(\d{2})\.(\d{3})\] `

var warningLine = regexp.MustCompile(logStamp + `\[Server thread/WARN\] \[net\.minecraft\.server\.MinecraftServer/\]: Can't keep up! Is the server overloaded\? Running (\d{1,12})ms or (\d{1,12}) ticks behind$`)
var leaveLine = regexp.MustCompile(logStamp + `\[Server thread/INFO\] \[(?:net\.minecraft\.server\.network\.ServerGamePacketListenerImpl/|minecraft/ServerGamePacketListenerImpl)\]: ([\pL\pN_.-]{1,16}) lost connection: (.+)$`)
var joinLine = regexp.MustCompile(logStamp + `\[Server thread/INFO\] \[(?:net\.minecraft\.server\.players\.PlayerList/|minecraft/PlayerList)\]: ([\pL\pN_.-]{1,16})\[[^\r\n]{1,255}\] logged in with entity id -?\d+ at \([^\r\n]{1,255}\)$`)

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

func parseEvent(line string) (event logEvent, ok bool) {
	var pattern *regexp.Regexp
	switch {
	case strings.Contains(line, "Can't keep up!"):
		pattern = warningLine
	case strings.Contains(line, " lost connection: "):
		pattern = leaveLine
	case strings.Contains(line, " logged in with entity id "):
		pattern = joinLine
	default:
		return
	}
	m := pattern.FindStringSubmatch(line)
	if m == nil {
		return
	}
	if event.at, ok = eventTime(m); !ok {
		return
	}
	if pattern == warningLine {
		event.behind, _ = strconv.ParseInt(m[8], 10, 64)
		event.ticks, _ = strconv.ParseInt(m[9], 10, 64)
	} else {
		event.name = m[8]
		if pattern == leaveLine {
			r := []rune(m[9])
			if len(r) > 2048 {
				event.reason = string(r[:2048]) + "…"
			} else {
				event.reason = m[9]
			}
		}
	}
	return
}

type logCursor struct {
	inode  uint64
	offset int64
}

func cursorFor(st os.FileInfo) logCursor { return logCursor{st.Sys().(*syscall.Stat_t).Ino, st.Size()} }
func logUpdate(path, cursor string) (object, error) {
	f, e := os.Open(path)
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
	f, e := os.Open(path)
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
		if row, ok := parseEvent(line); ok {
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
	f, e := os.Open(path)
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
	names, _ := filepath.Glob(filepath.Join(filepath.Dir(path), date.Format("2006-01-02")+"-*.log.gz"))
	slices.Reverse(names)
	return names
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
					if row, ok := parseEvent(line); ok && row.name != "" {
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
		lines := make([]string, 0, 61)
		index := -1
		e := scanLog(file, func(line string) bool {
			hit := false
			if index < 0 {
				v, ok := parseEvent(line)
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
