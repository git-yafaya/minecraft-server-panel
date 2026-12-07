package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const heapArgsName = "user_jvm_args.txt"

type heapConfig struct {
	Initial int `json:"initialMiB"`
	Max     int `json:"maxMiB"`
}

var errHeapFormat = errors.New("需要能明确识别的一组 -Xms 和 -Xmx，单位为 M 或 G")
var heapOption = regexp.MustCompile(`^(-Xm[sx])([0-9]+)([MmGg])$`)

func heapSize(mib int) string {
	if mib%1024 == 0 {
		return strconv.Itoa(mib/1024) + "G"
	}
	return strconv.Itoa(mib) + "M"
}

func (h *heapConfig) field(flag string) *int {
	if flag == "-Xms" {
		return &h.Initial
	}
	return &h.Max
}

// 参数必须整个匹配，不能改到注释、系统属性或启动器收到的游戏参数。
func (h *heapConfig) option(arg string, change *heapConfig) (string, error) {
	m := heapOption.FindStringSubmatch(arg)
	if m == nil {
		return "", errHeapFormat
	}
	n, err := strconv.Atoi(m[2])
	slot := h.field(m[1])
	if err != nil || n < 1 || *slot != 0 {
		return "", errHeapFormat
	}
	if strings.EqualFold(m[3], "G") {
		if n > int(^uint(0)>>1)/1024 {
			return "", errHeapFormat
		}
		n *= 1024
	}
	*slot = n
	if change == nil || n == *change.field(m[1]) {
		return arg, nil
	}
	return m[1] + heapSize(*change.field(m[1])), nil
}

// 旧向导在 @参数文件之前写过堆大小。文件内有值时，Java 采用后出现的值。
func heapFile(text string, change, defaults *heapConfig) (heapConfig, string, error) {
	var h heapConfig
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		before, _, _ := strings.Cut(line, "#")
		flag := strings.TrimSpace(before)
		if !strings.Contains(flag, "-Xms") && !strings.Contains(flag, "-Xmx") {
			continue
		}
		replacement, err := h.option(flag, change)
		if err != nil {
			return h, "", err
		}
		if flag != replacement {
			lines[i] = strings.Replace(line, flag, replacement, 1)
		}
	}
	result := strings.Join(lines, "\n")
	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	for _, prefix := range []string{"-Xms", "-Xmx"} {
		value := h.field(prefix)
		if *value != 0 {
			continue
		}
		if defaults == nil || *defaults.field(prefix) == 0 {
			return h, "", errHeapFormat
		}
		*value = *defaults.field(prefix)
		if change != nil {
			if result != "" && !strings.HasSuffix(result, "\n") {
				result += newline
			}
			result += prefix + heapSize(*change.field(prefix)) + newline
		}
	}
	return h, result, nil
}

var javaStart = regexp.MustCompile(`^[ \t]*(?:exec[ \t]+)?(?:(?:/usr/bin/)?env[ \t]+)?(?:java|[^ \t"'\r\n]*/java|"[^"\r\n]*/java"|'[^'\r\n]*/java'|"?\$(?:JAVA|\{JAVA\})"?)[ \t]+`)
var shellWord = regexp.MustCompile(`(?:[^ \t\r\n"'\\]+|"(?:(?:\\.)|[^"\\])*"|'[^']*'|\\.)+`)
var delegateRun = regexp.MustCompile(`^[ \t]*(?:exec[ \t]+)?(?:(?:/bin/)?(?:ba)?sh[ \t]+)?["']?(?:\./)?run\.sh["']?(?:[ \t]+(?:nogui|"?\$@"?))*[ \t]*(?:#.*)?$`)

func scriptWords(line string) ([][]int, error) {
	words, end := shellWord.FindAllStringIndex(line, -1), 0
	for i, span := range words {
		if strings.TrimSpace(line[end:span[0]]) != "" {
			return nil, errHeapFormat
		}
		if line[span[0]] == '#' {
			return words[:i], nil
		}
		if strings.Contains(line[span[0]:span[1]], "<<") {
			return nil, errHeapFormat
		}
		end = span[1]
	}
	if strings.TrimSpace(line[end:]) != "" {
		return nil, errHeapFormat
	}
	return words, nil
}

type heapScript struct {
	values   heapConfig
	text     string
	argsFile bool
	delegate bool
}

func scriptHeap(text string, change *heapConfig) (heapScript, error) {
	out := heapScript{text: text}
	// 用等长空格展开续行，仅在原文里替换字面参数，缩进、引号与换行照旧。
	flat := strings.NewReplacer("\\\r\n", "   ", "\\\n", "  ").Replace(text)
	found, start := false, 0
	type edit struct {
		start, end int
		value      string
	}
	var edits []edit
	for line := range strings.SplitSeq(flat, "\n") {
		offset := start
		start += len(line) + 1
		line = strings.TrimSuffix(line, "\r")
		words, err := scriptWords(line)
		if err != nil {
			return out, err
		}
		if len(words) == 0 {
			continue
		}
		line = line[:words[len(words)-1][1]]
		if delegateRun.MatchString(line) {
			if found || out.delegate {
				return out, errHeapFormat
			}
			out.delegate = true
			continue
		}
		cmd := javaStart.FindString(line)
		if cmd == "" {
			continue
		}
		args := line[len(cmd):]
		if strings.TrimSpace(args) == "-version" || strings.TrimSpace(args) == "--version" {
			continue
		}
		if found || out.delegate {
			return out, errHeapFormat
		}
		found = true
		for _, span := range words {
			if strings.ContainsAny(line[span[0]:span[1]], ";&|\x60<>") {
				return out, errHeapFormat
			}
		}
		classpath := false
	argsLoop:
		for _, span := range words {
			if span[0] < len(cmd) {
				continue
			}
			raw := line[span[0]:span[1]]
			arg := raw
			if len(raw) > 1 && (raw[0] == '"' || raw[0] == '\'') && raw[len(raw)-1] == raw[0] {
				arg = raw[1 : len(raw)-1]
			}
			if classpath {
				classpath = false
				continue
			}
			switch {
			case arg == "-cp" || arg == "-classpath" || arg == "--class-path":
				classpath = true
			case arg == "-jar":
				break argsLoop
			case arg == "@"+heapArgsName || arg == "@./"+heapArgsName:
				if out.argsFile {
					return out, errHeapFormat
				}
				out.argsFile = true
			case strings.HasPrefix(arg, "-Xms") || strings.HasPrefix(arg, "-Xmx"):
				if out.argsFile {
					return out, errHeapFormat
				}
				replacement, err := out.values.option(arg, change)
				if err != nil {
					return out, err
				}
				if replacement != arg {
					at := offset + span[0] + strings.Index(raw, arg)
					edits = append(edits, edit{at, at + len(arg), replacement})
				}
			case strings.HasPrefix(arg, "@"):
				if !out.argsFile || !launchArgFile.MatchString(arg) {
					return out, errHeapFormat
				}
				break argsLoop
			case strings.Contains(arg, "$") && !strings.HasPrefix(arg, "-D"):
				return out, errHeapFormat
			case !strings.HasPrefix(arg, "-"):
				break argsLoop
			}
		}
	}
	if out.delegate || out.argsFile {
		return out, nil
	}
	if out.values.Initial == 0 || out.values.Max == 0 {
		return out, errHeapFormat
	}
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		out.text = out.text[:e.start] + e.value + out.text[e.end:]
	}
	return out, nil
}

type startupHeap struct {
	values       heapConfig
	name         string
	before, next []byte
}

func (p *panel) heapDirectory(name string) (*os.Root, error) {
	root, err := configRoot(p.game)
	if err != nil || filepath.Dir(name) == "." {
		return root, err
	}
	defer root.Close()
	return root.OpenRoot(filepath.Dir(name))
}

func (p *panel) readStartupHeap(change *heapConfig) (out startupHeap, err error) {
	name := p.launchScriptName()
	var defaults *heapConfig
	if g, ok := p.control.(*localGame); !ok {
		if p.instanceProfile != nil {
			name = p.instanceProfile.Entry
		} else if !exists(filepath.Join(p.game, name)) {
			name = ""
		}
	} else if name == "" && g.launchOverride {
		args := make([]string, len(g.args))
		for i, arg := range g.args {
			args[i] = launchArgument(arg)
		}
		script, err := scriptHeap(strings.Join(args, " "), nil)
		if err != nil || !script.argsFile {
			name = g.configPath
			if name == "" {
				name = configuredLaunchEntry
			}
			return out, invalid("请在 " + name + " 的启动命令中设置 -Xms 和 -Xmx。")
		}
		defaults = &script.values
	}
	if name == "" {
		name = heapArgsName
	}
	for {
		out.name = name
		root, e := p.heapDirectory(name)
		if e == nil {
			out.before, e = readConfigFile(root, filepath.Base(name))
			root.Close()
		}
		if e != nil {
			return out, fmt.Errorf("请检查 %s：%w", name, e)
		}
		var next string
		if name == heapArgsName {
			out.values, next, err = heapFile(string(out.before), change, defaults)
		} else {
			var script heapScript
			script, err = scriptHeap(string(out.before), change)
			if err == nil && script.delegate {
				if name == "run.sh" {
					err = errHeapFormat
				} else {
					name = "run.sh"
					continue
				}
			}
			if err == nil && script.argsFile {
				name, defaults = heapArgsName, &script.values
				continue
			}
			out.values, next = script.values, script.text
		}
		if err != nil {
			return out, fmt.Errorf("请在 %s 中检查启动内存：%w", name, err)
		}
		out.next = []byte(next)
		return out, nil
	}
}

func (p *panel) writeHeap(h startupHeap, restore bool) error {
	root, err := p.heapDirectory(h.name)
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.Base(h.name)
	if restore {
		return replaceConfigFile(root, name, h.next, h.before, false)
	}
	current, err := readConfigFile(root, name)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, h.before) {
		return errConfigChanged
	}
	if err := previousConfig(root, name, h.before); err != nil {
		return err
	}
	return replaceConfigFile(root, name, h.before, h.next, false)
}

func (p *panel) saveFirstHeap(name string, heap *heapConfig) error {
	if !p.beforeFirstWorld(name) {
		return invalid("存档目录已变化，请刷新后重新保存")
	}
	if err := p.requireStoppedForFiles(); err != nil {
		return err
	}
	file, err := p.readStartupHeap(heap)
	if err != nil {
		return err
	}
	if !bytes.Equal(file.before, file.next) {
		if err := p.writeHeap(file, false); err != nil {
			return err
		}
	}
	p.setProgress("启动内存已保存，首次开服时生效")
	return nil
}
