package main

import (
	"bufio"
	"io"
	"regexp"
	"strings"
)

type crashMod struct {
	ID      string `json:"id,omitempty"`
	Jar     string `json:"jar,omitempty"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
}

type crashCause struct {
	Kind     string     `json:"kind"`
	Title    string     `json:"title"`
	Advice   string     `json:"advice"`
	Evidence []string   `json:"evidence"`
	Mods     []crashMod `json:"mods"`
}

type crashDetail struct {
	crashReport
	Causes    []crashCause `json:"causes"`
	Suspected []crashMod   `json:"suspectedMods"`
	Exception string       `json:"exception"`
	Stack     []string     `json:"stack"`
	Raw       string       `json:"raw"`
	Truncated bool         `json:"truncated"`
}

var crashRules = []struct {
	kind    string
	title   string
	pattern *regexp.Regexp
}{
	// HotSpot：堆、元空间和本地分配都可能耗尽。https://github.com/openjdk/jdk21u/blob/master/src/hotspot/share/utilities/vmError.cpp
	{"memory", "JVM 内存不足", regexp.MustCompile(`\bjava\.lang\.OutOfMemoryError\b|^# (?:There is insufficient memory for the Java Runtime Environment|Native memory allocation \((?:malloc|mmap|mprotect)\) failed to )`)},
	// https://github.com/openjdk/jdk21u/blob/master/src/hotspot/share/classfile/classFileParser.cpp
	{"java", "Java 字节码版本不兼容", regexp.MustCompile(`\bUnsupportedClassVersionError\b|has been compiled by a more recent version of the Java Runtime \(class file version [0-9.]+\)`)},
	// BindException 还涵盖地址不存在和权限不足，只匹配地址已占用。https://github.com/openjdk/jdk21u/blob/master/src/java.base/unix/native/libnio/ch/Net.c
	{"port", "服务端口已被占用", regexp.MustCompile(`(?i)\b(?:BindException:\s*(?:bind:\s*)?|bind(?:\(\.\.\))?(?: failed)?:\s*)(?:address already in use\b|only one usage of each socket address\b)`)},
	// Forge/NeoForge 必需依赖与 Fabric 的 depends 模板；不匹配 recommends。
	// https://github.com/NeoForged/FancyModLoader/blob/4.0/loader/src/main/java/net/neoforged/fml/loading/ModSorter.java
	// https://github.com/NeoForged/FancyModLoader/blob/4.0/loader/src/main/resources/lang/en_us.json
	// https://github.com/FabricMC/fabric-loader/blob/master/src/main/resources/net/fabricmc/loader/Messages.properties
	{"dependency", "必需模组依赖缺失或版本不匹配", regexp.MustCompile(`Missing or unsupported mandatory dependencies:|\bMod ID: '[^']+', Requested by: '[^']+', Expected range: '[^']+', Actual version: '[^']+'|\bMod '[^']+' \([\w-]+\) .+ requires .+, (?:which is missing|but only the wrong versions? (?:is|are) present|which is disabled for this environment|which can't be loaded due to other constraints)`)},
	// https://github.com/NeoForged/FancyModLoader/blob/4.0/loader/src/main/java/net/neoforged/fml/common/asm/RuntimeDistCleaner.java
	// https://github.com/FabricMC/fabric-loader/blob/master/src/main/java/net/fabricmc/loader/impl/transformer/FabricTransformer.java
	{"client", "专用服务端加载了客户端类", regexp.MustCompile(`Attempted to load class \S+ for invalid dist DEDICATED_SERVER\b|Cannot load class \S+ in environment type SERVER\b|\b(?:NoClassDefFoundError|ClassNotFoundException): net[./]minecraft[./]client[./]\S+`)},
	// Forge 在捕获 NightConfig 的 ParsingException 后包装此消息。https://github.com/MinecraftForge/MinecraftForge/blob/1.20.x/fmlcore/src/main/java/net/minecraftforge/fml/config/ConfigFileTypeHandler.java
	{"config", "配置文件解析失败", regexp.MustCompile(`Failed loading config file .+ of type \S+ for modid [\w-]+|\bcom\.electronwill\.nightconfig\.core\.io\.ParsingException\b|\borg\.yaml\.snakeyaml\.(?:parser\.ParserException|scanner\.ScannerException)\b`)},
}

var (
	crashException   = regexp.MustCompile(`^(?:(?:Caused by|Suppressed|Exception message):\s*|Exception in thread "[^"]+"\s+)?((?:[\w$]+\.)+[\w$]*(?:Exception|Error|Throwable))(?:[:\s]|$)`)
	jvmFault         = regexp.MustCompile(`^#\s+(?:SIG[A-Z]+\b|EXCEPTION_[A-Z_]+\b|Internal Error \(|Out of Memory Error|There is insufficient memory for the Java Runtime Environment)`)
	suspectedHeading = regexp.MustCompile(`(?i)^Suspected Mod(?:s|\(s\))?:\s*(.*)$`)
	suspectedModLine = regexp.MustCompile(`^(.+?)\s+\(([a-z][a-z0-9_-]*)\)(?:,\s*Version:\s*(.*))?$`)
	crashModSection  = regexp.MustCompile(`(?i)^-- (?:MOD |Mod loading issue for: )([a-z][a-z0-9_-]*) --$`)
	crashJar         = regexp.MustCompile(`(?i)(?:^|[/\\\s\["'(~])([^/\\\s\[\]"'():]+\.jar)\b`)
	crashModID       = regexp.MustCompile(`(?:\bfor modid |\bMod ID:\s*['"]?|\bRequested by:\s*['"]?)([a-z][a-z0-9_-]*)(?:['")\s,]|$)`)
	fabricModID      = regexp.MustCompile(`\(([a-z][a-z0-9_-]*)\)`)
	fabricDependency = regexp.MustCompile(`\bof ([a-z][a-z0-9_-]*),`)
	forgeRequires    = regexp.MustCompile(`(?:^|Failure message:\s*)Mod ([a-z][a-z0-9_-]*) requires ([a-z][a-z0-9_-]*)\s+(.+)$`)
	logChat          = regexp.MustCompile(`^(?:\[[^\]]+\]\s*)+:?\s*(?:\[Not Secure\] )?<[^>]+> `)
	jvmFrame         = regexp.MustCompile(`^(?:#\s*)?[jJvVCcA]\s+\S`)
)

func shortCrashText(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 240 {
		return string(r[:239]) + "…"
	}
	return string(r)
}

func crashSummary(kind string, reader io.Reader, fallback string, cp logCodePage) (string, error) {
	var description, first string
	input := bufio.NewReader(reader)
	continuation := false
	for {
		fragment, more, err := input.ReadLine()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		skip := continuation
		continuation = more
		if skip {
			continue
		}
		if more {
			fragment = completeUTF8Prefix(fragment)
		}
		line := strings.TrimSpace(stripGameFormatting(cp.decode(fragment)))
		if description == "" {
			if rest, ok := strings.CutPrefix(line, "Description:"); ok {
				description = shortCrashText(rest)
			}
		}
		if kind == "jvm" && jvmFault.MatchString(line) {
			return shortCrashText(strings.TrimPrefix(line, "#")), nil
		}
		message := crashMessage(line)
		if first == "" && crashException.MatchString(message) {
			first = shortCrashText(message)
		}
		if first != "" && description != "" {
			break
		}
	}
	if description != "" {
		if first != "" && first != description {
			return description + " · " + first, nil
		}
		return description, nil
	}
	if first != "" {
		return first, nil
	}
	return fallback, nil
}

func crashMessage(line string) string {
	if strings.HasPrefix(line, "[") {
		if _, message, ok := strings.Cut(line, "]: "); ok {
			return message
		}
	}
	return line
}

func addCrashMod(mods []crashMod, mod crashMod) []crashMod {
	if mod.ID == "" && mod.Jar == "" {
		return mods
	}
	for i, item := range mods {
		if item.ID != "" && item.ID == mod.ID || item.Jar != "" && item.Jar == mod.Jar {
			if item.ID == "" {
				mods[i].ID = mod.ID
			}
			if item.Jar == "" {
				mods[i].Jar = mod.Jar
			}
			if item.Name == "" {
				mods[i].Name = mod.Name
			}
			if item.Version == "" {
				mods[i].Version = mod.Version
			}
			return mods
		}
	}
	return append(mods, mod)
}

func evidenceMods(line string, section crashMod) []crashMod {
	mods := addCrashMod([]crashMod{}, section)
	for _, match := range crashModID.FindAllStringSubmatch(line, -1) {
		mods = addCrashMod(mods, crashMod{ID: match[1]})
	}
	if strings.Contains(line, " requires ") && strings.Contains(line, "Mod '") {
		for _, match := range fabricModID.FindAllStringSubmatch(line, -1) {
			mods = addCrashMod(mods, crashMod{ID: match[1]})
		}
		if m := fabricDependency.FindStringSubmatch(line); m != nil {
			mods = addCrashMod(mods, crashMod{ID: m[1]})
		}
	}
	for _, match := range crashJar.FindAllStringSubmatch(line, -1) {
		if plainAddonFile(match[1], false) {
			mods = addCrashMod(mods, crashMod{Jar: match[1]})
		}
	}
	return mods
}

// Forge 的可疑模组段落有独立边界，后面的 Mod List 只是安装清单。
// https://github.com/MinecraftForge/MinecraftForge/blob/1.20.x/src/main/java/net/minecraftforge/logging/CrashReportAnalyser.java
func parseCrash(row crashReport, raw string, truncated bool) crashDetail {
	result := crashDetail{crashReport: row, Raw: raw, Truncated: truncated, Causes: []crashCause{}, Suspected: []crashMod{}, Stack: []string{}}
	hits := make(map[string]crashCause)
	addHit := func(kind, line string, mods []crashMod) {
		if cause, ok := hits[kind]; ok {
			previous := cause.Evidence[0]
			fullConfig := kind == "config" && strings.Contains(line, "Failed loading config file ") && !strings.Contains(previous, "Failed loading config file ")
			fullDependency := kind == "dependency" && strings.HasSuffix(previous, "Missing or unsupported mandatory dependencies:") && len(mods) > 0
			if !fullConfig && !fullDependency && (len(cause.Mods) > 0 || len(mods) == 0) {
				return
			}
		}
		hits[kind] = crashCause{Kind: kind, Evidence: []string{line}, Mods: mods}
	}
	lines := strings.Split(raw, "\n")
	var section crashMod
	var port, java string
	var clientFrame crashMod
	filesByID := make(map[string]string)
	suspected, frames, requiredDependencies := false, false, false
	for i, original := range lines {
		original = strings.TrimSuffix(original, "\r")
		line := strings.TrimSpace(stripGameFormatting(original))
		if line == "" {
			frames = false
			continue
		}
		if strings.HasPrefix(line, "--") {
			section, suspected, frames = crashMod{}, false, false
			if m := crashModSection.FindStringSubmatch(line); m != nil {
				section.ID = m[1]
			}
		}
		if path, ok := strings.CutPrefix(line, "Mod File:"); ok {
			path = strings.TrimSpace(strings.ReplaceAll(path, "\\", "/"))
			if name := path[strings.LastIndex(path, "/")+1:]; plainAddonFile(name, false) {
				section.Jar = name
				if section.ID != "" {
					filesByID[section.ID] = name
				}
			}
		}
		if h := suspectedHeading.FindStringSubmatch(line); h != nil {
			suspected = !strings.EqualFold(h[1], "NONE")
			line = h[1]
		} else if suspected && (line == "Stacktrace:" || strings.HasSuffix(line, ":") || original == line) {
			suspected = false
		}
		if suspected {
			if m := suspectedModLine.FindStringSubmatch(line); m != nil {
				result.Suspected = addCrashMod(result.Suspected, crashMod{Name: m[1], ID: m[2], Version: m[3]})
			} else if plainAddonFile(line, false) {
				result.Suspected = addCrashMod(result.Suspected, crashMod{Jar: line})
			}
		}
		if logChat.MatchString(line) {
			continue
		}
		message := crashMessage(line)
		if value := reportedCrashPort(message); value != "" && (port == "" || hits["port"].Kind == "") {
			port = value
		}
		if version := crashJavaVersion.FindStringSubmatch(message); version != nil {
			java = version[1]
		}
		if result.Exception == "" {
			if m := crashException.FindStringSubmatchIndex(message); m != nil {
				result.Exception = message[m[2]:]
			} else if row.Type == "jvm" && jvmFault.MatchString(line) {
				result.Exception = strings.TrimSpace(strings.TrimPrefix(line, "#"))
			}
		}
		if strings.HasPrefix(line, "at ") {
			result.Stack = append(result.Stack, original)
		}
		if row.Type == "jvm" {
			if strings.HasPrefix(line, "Native frames:") || strings.HasPrefix(line, "Java frames:") || line == "# Problematic frame:" {
				frames = true
			}
			if frames && jvmFrame.MatchString(line) {
				result.Stack = append(result.Stack, original)
			} else if line == "#" {
				frames = false
			}
		}
		requiredDependencies = strings.HasSuffix(line, "Missing or unsupported mandatory dependencies:") || requiredDependencies && strings.HasPrefix(line, "Mod ID:")
		for _, rule := range crashRules {
			if rule.kind == "dependency" && strings.HasPrefix(line, "Mod ID:") && !requiredDependencies {
				continue
			}
			if rule.pattern.MatchString(line) {
				addHit(rule.kind, original, evidenceMods(line, section))
				if rule.kind == "client" && clientFrame.ID == "" {
					clientFrame = firstModFrame(lines[i+1:])
				}
			}
		}
		if m := forgeRequires.FindStringSubmatch(line); m != nil && i+1 < len(lines) {
			next := strings.TrimSuffix(lines[i+1], "\r")
			if strings.HasPrefix(strings.TrimSpace(stripGameFormatting(next)), "Currently, "+m[2]+" is ") {
				mods := addCrashMod(addCrashMod(addCrashMod(nil, section), crashMod{ID: m[1]}), crashMod{ID: m[2]})
				addHit("dependency", original, mods)
			}
		}
	}
	for i, mod := range result.Suspected {
		if mod.Jar == "" {
			result.Suspected[i].Jar = filesByID[mod.ID]
		}
	}
	for _, rule := range crashRules {
		if cause, ok := hits[rule.kind]; ok {
			if rule.kind == "client" && len(cause.Mods) == 0 {
				cause.Mods = result.Suspected
				if len(cause.Mods) == 0 {
					cause.Mods = addCrashMod(cause.Mods, clientFrame)
				}
			}
			cause.Title = rule.title
			cause.Advice = crashAdvice(cause, port, java)
			result.Causes = append(result.Causes, cause)
			if len(result.Causes) == 3 {
				break
			}
		}
	}
	return result
}
