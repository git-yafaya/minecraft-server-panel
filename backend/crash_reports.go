package main

import (
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const crashReadLimit = 5 << 20
const crashEdge = 1 << 20
const crashGap = "\n\n……原文件超过 5 MiB，中段已省略，仅保留首尾各 1 MiB……\n\n"

type crashReport struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	At      int64  `json:"at"`
	Size    int64  `json:"size"`
	Summary string `json:"summary"`
}

type crashFile struct {
	crashReport
	mark fileMark
}

var panelCrashName = regexp.MustCompile(`^(startup|exit)-[0-9a-f]{32}\.txt$`)

// API 标识只能选择三个固定位置中的报告；任何平台的路径分隔符均不作为文件名接受。
func crashType(dir, name string) string {
	if !localWorldName(name) || filenameUnsafe.MatchString(name) {
		return ""
	}
	switch dir {
	case "crash-reports":
		if strings.HasSuffix(name, ".txt") {
			return "minecraft"
		}
	case ".":
		if strings.HasPrefix(name, "hs_err_pid") && strings.HasSuffix(name, ".log") {
			return "jvm"
		}
	case ".mc-panel":
		if panelCrashName.MatchString(name) {
			kind, _, _ := strings.Cut(name, "-")
			return kind
		}
	}
	return ""
}

func crashLocation(id string) (string, string, error) {
	kind, name, ok := strings.Cut(id, "/")
	var dir string
	switch kind {
	case "minecraft":
		dir = "crash-reports"
	case "jvm":
		dir = "."
	case "startup", "exit":
		dir = ".mc-panel"
	default:
		return "", "", invalid("报告标识无效")
	}
	if !ok || crashType(dir, name) != kind {
		return "", "", invalid("报告文件名无效")
	}
	return dir, name, nil
}

func reportType(kind string) string {
	if kind == "exit" {
		return "minecraft"
	}
	return kind
}

func crashDirectory(root *os.Root, name string) (*os.Root, error) {
	st, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fs.ErrInvalid
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	now, err := dir.Stat(".")
	if err != nil || !os.SameFile(st, now) {
		dir.Close()
		return nil, fs.ErrInvalid
	}
	return dir, nil
}

func crashRegular(dir *os.Root, name string) (*os.File, os.FileInfo, error) {
	st, err := dir.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil, fs.ErrInvalid
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, nil, err
	}
	now, err := f.Stat()
	if err != nil || !os.SameFile(st, now) {
		f.Close()
		return nil, nil, fs.ErrInvalid
	}
	return f, now, nil
}

func crashFiles(root *os.Root, includePanel bool) ([]crashFile, error) {
	dirs := []string{"crash-reports", "."}
	if includePanel {
		dirs = append(dirs, ".mc-panel")
	}
	var rows []crashFile
	for _, name := range dirs {
		dir, err := crashDirectory(root, name)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
			continue
		}
		if err != nil {
			return nil, err
		}
		entries, err := fs.ReadDir(dir.FS(), ".")
		if err != nil {
			dir.Close()
			return nil, err
		}
		for _, entry := range entries {
			kind := crashType(name, entry.Name())
			if kind == "" || !entry.Type().IsRegular() {
				continue
			}
			st, err := dir.Lstat(entry.Name())
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				dir.Close()
				return nil, err
			}
			if st.Mode().IsRegular() {
				row := crashReport{ID: kind + "/" + entry.Name(), Type: reportType(kind), At: st.ModTime().UnixMilli(), Size: st.Size()}
				rows = append(rows, crashFile{row, mark(st)})
			}
		}
		dir.Close()
	}
	slices.SortFunc(rows, func(a, b crashFile) int {
		if a.mark.modified > b.mark.modified {
			return -1
		}
		if a.mark.modified < b.mark.modified {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return rows, nil
}

func readCrash(root *os.Root, id string, headerOnly bool) (crashReport, string, bool, error) {
	row := crashReport{}
	dirName, name, err := crashLocation(id)
	if err != nil {
		return row, "", false, err
	}
	dir, err := crashDirectory(root, dirName)
	if err != nil {
		return row, "", false, err
	}
	defer dir.Close()
	f, st, err := crashRegular(dir, name)
	if err != nil {
		return row, "", false, err
	}
	defer f.Close()
	n := st.Size()
	truncated := n > crashReadLimit
	var reader io.Reader = io.NewSectionReader(f, 0, n)
	if truncated {
		head, _, err := fileRuneBounds(f, crashEdge)
		if err != nil {
			return row, "", false, err
		}
		_, tail, err := fileRuneBounds(f, n-crashEdge)
		if err != nil {
			return row, "", false, err
		}
		reader = io.MultiReader(io.NewSectionReader(f, 0, head), strings.NewReader(crashGap), io.NewSectionReader(f, tail, n-tail))
	}
	row = crashReport{ID: id, Type: reportType(crashType(dirName, name)), At: st.ModTime().UnixMilli(), Size: n}
	raw := ""
	if !headerOnly {
		data, err := io.ReadAll(reader)
		if err != nil {
			return row, "", false, err
		}
		raw = string(data)
		reader = strings.NewReader(raw)
	}
	row.Summary, err = crashSummary(row.Type, reader, name, crashLogCodePage(id))
	return row, raw, truncated, err
}

func crashLogCodePage(id string) logCodePage {
	if strings.HasPrefix(id, "startup/") || strings.HasPrefix(id, "exit/") {
		// 旧面板的退出报告可能在 UTF-8 标题下嵌有原始的控制台输出。
		return consoleCodePage
	}
	return fileCodePage
}

func crashList(root *os.Root) ([]crashReport, error) {
	files, err := crashFiles(root, true)
	rows := []crashReport{}
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		row, _, _, err := readCrash(root, file.ID, true)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
			continue
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
		if len(rows) == 50 {
			break
		}
	}
	return rows, nil
}

func (p *panel) serveCrashes(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.Path
	if path != "/api/crashes" && path != "/api/crashes/detail" && path != "/api/crashes/download" {
		return false
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		panelError(w, 405, "诊断接口仅支持读取")
		return true
	}
	q := r.URL.Query()
	if path == "/api/crashes" && r.URL.RawQuery != "" || path != "/api/crashes" && (len(q) != 1 || len(q["id"]) != 1) {
		panelError(w, 400, "报告查询参数无效")
		return true
	}
	root, err := configRoot(p.game)
	if err == nil {
		defer root.Close()
		if path == "/api/crashes" {
			var rows []crashReport
			rows, err = crashList(root)
			if err == nil {
				panelJSON(w, 200, object{"reports": rows})
				return true
			}
		} else {
			var row crashReport
			var raw string
			var truncated bool
			row, raw, truncated, err = readCrash(root, q.Get("id"), false)
			if err == nil && path == "/api/crashes/download" {
				name := filepath.Base(row.ID)
				kind := "text/plain"
				if truncated {
					name += ".excerpt.txt"
					raw = crashLogCodePage(row.ID).decode([]byte(raw))
				} else if !utf8.ValidString(raw) {
					kind = "application/octet-stream"
				}
				w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
				sendPanelResponse(w, 200, kind, []byte(raw))
				return true
			}
			if err == nil {
				panelJSON(w, 200, parseCrash(row, crashLogCodePage(row.ID).decode([]byte(raw)), truncated))
				return true
			}
		}
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
		panelError(w, 404, "报告不存在或不是服务端中的普通文件")
	} else {
		panelError(w, checkInput(err), err.Error())
	}
	return true
}
