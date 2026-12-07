package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// 启动器按组件和架构分层存放运行时。只查这些已知目录，不遍历整块磁盘。
func windowsJavaCandidates(add func(bin, source string)) {
	const launcher = "Minecraft 启动器"
	launcherRuntimes := func(dir string) {
		components, _ := os.ReadDir(dir)
		for _, c := range components {
			base := filepath.Join(dir, c.Name())
			add(filepath.Join(base, "windows-x64", c.Name(), "bin", "java.exe"), launcher)
			add(filepath.Join(base, "bin", "java.exe"), launcher)
		}
	}
	if home := os.Getenv("JAVA_HOME"); filepath.IsAbs(home) {
		add(filepath.Join(home, "bin", "java.exe"), "本机")
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(dir) {
			add(filepath.Join(dir, "java.exe"), "本机")
		}
	}
	for _, key := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
		base := os.Getenv(key)
		if !filepath.IsAbs(base) {
			continue
		}
		for _, vendor := range []string{"Java", "Eclipse Adoptium", "Microsoft", "Zulu", "BellSoft", "Amazon Corretto"} {
			dir := filepath.Join(base, vendor)
			packages, _ := os.ReadDir(dir)
			for _, p := range packages {
				add(filepath.Join(dir, p.Name(), "bin", "java.exe"), "本机")
			}
		}
		for _, dir := range []string{"Minecraft Launcher", "Minecraft"} {
			launcherRuntimes(filepath.Join(base, dir, "runtime"))
		}
	}
	if dir := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(dir) {
		launcherRuntimes(filepath.Join(dir, "Packages", "Microsoft.4297127D64EC6_8wekyb3d8bbwe", "LocalCache", "Local", "runtime"))
	}
	if dir := os.Getenv("APPDATA"); filepath.IsAbs(dir) {
		launcherRuntimes(filepath.Join(dir, ".minecraft", "runtime"))
	}
}

var batchCommand = regexp.MustCompile(`(?i)^@?[ \t]*(?:call[ \t]+)?("[^"]+"|[^\s"]+)(?:[ \t]|$)`)
var batchHome = regexp.MustCompile(`(?i)^@?set[ \t]+"?JAVA_HOME=([^"]+)"?$`)

// 仅解释明确的命令字。脚本写死的 Java 不受外部 PATH 控制，须如实报告实际入口。
func batchJava(root, script string, override bool) (known bool, bin string, fixed bool) {
	home := ""
	for line := range strings.SplitSeq(script, "\n") {
		line = strings.TrimSpace(line)
		if assignment := batchHome.FindStringSubmatch(line); assignment != nil {
			home = strings.ReplaceAll(assignment[1], `\`, "/")
			continue
		}
		match := batchCommand.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		word := strings.ReplaceAll(strings.Trim(match[1], `"`), `\`, "/")
		lower := strings.ToLower(word)
		if lower == "java" || lower == "java.exe" {
			return true, "", false
		}
		if !strings.HasSuffix(lower, "/java.exe") && !strings.HasSuffix(lower, "/java") {
			continue
		}
		if strings.HasPrefix(lower, "%java_home%/") {
			if home != "" {
				word = home + word[len("%java_home%"):]
			} else if override {
				word = filepath.Join(os.Getenv("JAVA_HOME"), filepath.FromSlash(word[len("%java_home%/"):]))
			} else {
				return true, "", false
			}
		}
		if strings.HasPrefix(strings.ToLower(word), "%~dp0") {
			word = filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(word[len("%~dp0"):], "/")))
		}
		if strings.ContainsAny(word, "%!") {
			return false, "", false
		}
		if !strings.HasSuffix(strings.ToLower(word), ".exe") {
			word += ".exe"
		}
		bin = filepath.FromSlash(word)
		if !filepath.IsAbs(bin) {
			bin = filepath.Join(root, bin)
		}
		return true, bin, true
	}
	return false, "", false
}
