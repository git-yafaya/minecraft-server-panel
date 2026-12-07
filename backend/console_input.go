package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Vanilla 和无终端的 Forge/NeoForge 按 UTF-8 读 stdin；PaperConsole 的管道分支用 JVM 默认字符集。
// https://github.com/Minecrell/TerminalConsoleAppender/blob/21a800dfbe641da0d9fd0e83761085162e739263/src/main/java/net/minecrell/terminalconsole/SimpleTerminalConsole.java
func (g *localGame) consoleInputEncoder(cmd *exec.Cmd) func(string) (string, error) {
	if runtime.GOOS != "windows" || g.edition != "java" || g.software != "Paper" || !strings.EqualFold(filepath.Base(cmd.Path), "java.exe") {
		return nil
	}
	// 启动器环境选项可强制使用 JLine 或加载代理。只让单纯的字符集选项进入属性探针。
	var inheritedEncoding bool
	for _, key := range []string{"JDK_JAVA_OPTIONS", "JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS"} {
		for _, arg := range strings.Fields(os.Getenv(key)) {
			if !strings.HasPrefix(arg, "-Dfile.encoding=") || strings.ContainsAny(arg, "\"'") {
				return nil
			}
			inheritedEncoding = true
		}
	}
	setting, known := paperFileEncoding(g.root, cmd.Args[1:])
	if !known || !inheritedEncoding && strings.EqualFold(setting, "UTF-8") {
		return nil
	}
	bin := cmd.Path
	if !filepath.IsAbs(bin) {
		bin = filepath.Join(cmd.Dir, bin)
	}
	if setting == "" && !inheritedEncoding {
		if java, ok := javaAt(bin, ""); ok && java.Major >= 18 {
			return nil
		}
	}
	var cp logCodePage
	var measured bool
	return func(line string) (string, error) {
		if len(line) == utf8.RuneCountInString(line) {
			return line, nil
		}
		// 命令写入已由监管器串行化，只在本次进程首次接收非 ASCII 指令时查询。
		if !measured {
			page, err := probeJavaCodePage(bin, cmd, setting)
			if err != nil {
				return "", err
			}
			cp, measured = page, true
		}
		if cp == utf8CodePage {
			return line, nil
		}
		return cp.encodeCommand(line)
	}
}

func paperFileEncoding(root string, args []string) (string, bool) {
	end := slices.Index(args, "-jar")
	if end < 0 {
		return "", false
	}
	var flags []string
	for _, arg := range args[:end] {
		if arg != "@"+heapArgsName {
			flags = append(flags, arg)
			continue
		}
		data, err := adapterData(root, heapArgsName)
		if err != nil {
			return "", false
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			line, _, _ = strings.Cut(line, "#")
			if strings.ContainsAny(line, "\\\"'") {
				return "", false
			}
			flags = append(flags, strings.Fields(line)...)
		}
	}
	var encoding string
	for _, arg := range flags {
		if strings.HasPrefix(arg, "@") || strings.HasPrefix(arg, "-javaagent:") || strings.HasPrefix(arg, "-agent") ||
			strings.HasPrefix(arg, "-Dterminal.jline") && arg != "-Dterminal.jline=false" {
			return "", false
		}
		if v, ok := strings.CutPrefix(arg, "-Dfile.encoding="); ok {
			encoding = v
		}
	}
	return encoding, true
}

func probeJavaCodePage(bin string, game *exec.Cmd, setting string) (logCodePage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	args := []string{"-XshowSettings:properties", "-version"}
	if setting != "" {
		args = append([]string{"-Dfile.encoding=" + setting}, args...)
	}
	probe := exec.CommandContext(ctx, bin, args...)
	probe.Dir, probe.Env = game.Dir, game.Env
	probe.WaitDelay = 200 * time.Millisecond
	data, err := probe.CombinedOutput()
	if err == nil {
		for line := range bytes.SplitSeq(data, []byte{'\n'}) {
			key, value, ok := strings.Cut(string(bytes.TrimSpace(line)), "=")
			if ok && strings.TrimSpace(key) == "file.encoding" {
				name := strings.TrimSpace(value)
				if cp, ok := javaCharsetCodePage(name); ok {
					return cp, nil
				}
				return 0, fmt.Errorf("无法按 Java 控制台编码 %q 发送此指令", name)
			}
		}
	}
	return 0, errors.New("无法读取 Java 控制台的输入编码，请检查此实例的 Java 设置后重试")
}

func javaCharsetCodePage(name string) (logCodePage, bool) {
	// 此处映射实际 JVM 返回的编码名；系统文件与控制台的回退编码由 Windows 自行解析。
	name = strings.ToUpper(name)
	switch name {
	case "UTF-8", "UTF8":
		return utf8CodePage, true
	case "GBK":
		return 936, true
	case "GB18030":
		return 54936, true
	case "WINDOWS-31J":
		return 932, true
	}
	for _, prefix := range []string{"WINDOWS-", "CP", "MS", "IBM"} {
		if value, ok := strings.CutPrefix(name, prefix); ok {
			page, err := strconv.ParseUint(value, 10, 16)
			return logCodePage(page), err == nil && page > 1
		}
	}
	return 0, false
}
