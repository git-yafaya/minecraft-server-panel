package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
)

var propertyEscape = regexp.MustCompile(`(?:\\u[0-9a-fA-F]{4})+|\\.`)
var gameStyle = regexp.MustCompile(`(?i)§[0-9a-fk-orx]`)
var motdVersionSuffix = regexp.MustCompile(`(?i)\s*[|｜]\s*minecraft(?: java)?\s+\d[\w.+-]*\s*$`)

func unescapeProperty(s string) string {
	return propertyEscape.ReplaceAllStringFunc(s, func(escape string) string {
		switch escape {
		case `\n`:
			return "\n"
		case `\r`:
			return "\r"
		case `\t`:
			return "\t"
		case `\f`:
			return "\f"
		}
		if len(escape) >= 6 && escape[1] == 'u' {
			units := make([]uint16, 0, len(escape)/6)
			for i := 0; i < len(escape); i += 6 {
				n, _ := strconv.ParseUint(escape[i+2:i+6], 16, 16)
				units = append(units, uint16(n))
			}
			return string(utf16.Decode(units))
		}
		return escape[1:]
	})
}

func (p *panel) serverProperties() (map[string]string, error) {
	root, err := configRoot(p.game)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	raw, err := readConfigFile(root, "server.properties")
	if os.IsNotExist(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	doc, err := p.readPropertyFormat(raw)
	if err != nil {
		return nil, err
	}
	props := map[string]string{}
	for _, key := range []string{"motd", "server-name", "tick-distance", "level-name", "view-distance", "simulation-distance", "server-port", "server-ip", "enable-status", "online-mode"} {
		if value, ok := doc.values[key]; ok {
			props[key] = value
		}
	}
	return props, nil
}

func motdName(motd string) string {
	motd = strings.ReplaceAll(gameStyle.ReplaceAllString(motd, ""), "\r", "\n")
	for line := range strings.SplitSeq(motd, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			if name := strings.TrimSpace(motdVersionSuffix.ReplaceAllString(line, "")); name != "" {
				return name
			}
			return line
		}
	}
	return ""
}

// 只拼接玩家可见的组件文本，颜色、悬浮提示等字段不参与入口核对。
func statusName(description json.RawMessage) string {
	var component any
	if json.Unmarshal(description, &component) != nil {
		return ""
	}
	var text strings.Builder
	var appendText func(any)
	appendText = func(v any) {
		switch v := v.(type) {
		case string:
			text.WriteString(v)
		case []any:
			for _, part := range v {
				appendText(part)
			}
		case map[string]any:
			appendText(v["text"])
			appendText(v["extra"])
		}
	}
	appendText(component)
	return motdName(text.String())
}

type serverBuild struct {
	minecraft, loader, version string
	vanilla, hybrid            bool
}
type cachedBuild struct {
	mu    sync.Mutex
	info  os.FileInfo
	build serverBuild
}

func (c *cachedBuild) matches(st os.FileInfo) bool {
	return c.info != nil && c.info.Size() == st.Size() && c.info.ModTime().Equal(st.ModTime()) && os.SameFile(c.info, st)
}

type serverIdentity struct {
	Name             string `json:"name"`
	Software         string `json:"software"`
	Platform         string `json:"platform"`
	MinecraftVersion string `json:"minecraftVersion"`
	PackName         string `json:"packName"`
	PackVersion      string `json:"packVersion"`
}

var filenameUnsafe = regexp.MustCompile(`[[:cntrl:]<>:"/\\|?*]`)

func (s serverIdentity) checkFilename() string {
	name := []rune(strings.Trim(filenameUnsafe.ReplaceAllString(s.Name, "_"), " ."))
	if len(name) == 0 {
		return "Minecraft-朋友进服自检.html"
	}
	return string(name[:min(len(name), 48)]) + "-朋友进服自检.html"
}

func (b serverBuild) identity(name string) serverIdentity {
	if name == "" {
		name = "Minecraft 服务器"
	}
	software := strings.TrimSpace("Minecraft Java " + b.minecraft)
	if b.loader != "" {
		software += " · " + strings.TrimSpace(b.loader+" "+b.version)
	}
	return serverIdentity{Name: name, Software: software}
}

func (p *panel) detectedBuild(status gameStatus) serverBuild {
	build := p.configuredBuild()
	if build.minecraft == "" && status.Online {
		if v := releaseVersion.FindStringSubmatch(status.Version); v != nil {
			build.minecraft = v[1] + "." + v[2]
			if v[3] != "" {
				build.minecraft += "." + v[3]
			}
		}
	}
	return build
}

func (p *panel) displayIdentity(build serverBuild, name, reportedVersion string) serverIdentity {
	profile := p.instanceProfile
	if profile != nil && profile.Name != "" {
		name = profile.Name
	}
	id := build.identity(name)
	id.Platform, id.MinecraftVersion = p.serverPlatform(build), build.minecraft
	switch id.Platform {
	case "hybrid":
		id.Software += " · 混合端"
	case "bedrock", "custom":
		id.Software = "自定义服务端"
		if id.Platform == "bedrock" {
			id.Software = "Minecraft Bedrock"
		}
		if local, ok := p.control.(*localGame); ok && local.software != "" {
			id.Software = local.software
		}
		if id.Platform == "bedrock" && reportedVersion != "" {
			id.Software += " · " + reportedVersion
			id.MinecraftVersion = reportedVersion
		}
	}
	if profile != nil {
		id.PackName, id.PackVersion = profile.PackName, profile.PackVersion
	}
	return id
}

var launchArgFile = regexp.MustCompile(`(?:^|[ \t"'])@["']?(?:\./)?(libraries/net/(neoforged/neoforge|minecraftforge/forge)/([A-Za-z0-9][A-Za-z0-9._+-]*)/(?:unix|win)_args\.txt)(?:[ \t"']|$)`)
var fmlVersion = regexp.MustCompile(`--fml\.(mcVersion|neoForgeVersion|forgeVersion)(?:[\s,=]+)["']?([A-Za-z0-9][A-Za-z0-9._+-]*)`)
var fabricStartup = regexp.MustCompile(`^Loading Minecraft (\S+) with (Fabric|Quilt) Loader (\S+)`)
var paperStartup = regexp.MustCompile(`^Loading (Paper|Purpur) ([A-Za-z0-9][A-Za-z0-9._+@/-]*)(?: [^\n]*?)? for Minecraft ([A-Za-z0-9][A-Za-z0-9._+-]*)`)
var bukkitStartup = regexp.MustCompile(`^This server is running (Spigot|Paper|Purpur) version ([^ ]+).*?\(MC: ([A-Za-z0-9][A-Za-z0-9._+-]*)\)`)
var vanillaStartup = regexp.MustCompile(`^Starting minecraft server version ([A-Za-z0-9][A-Za-z0-9._+-]*)`)

func startupMessage(line string) string {
	for strings.HasPrefix(line, "[") {
		_, rest, ok := strings.Cut(line, "]")
		if !ok {
			return ""
		}
		line = strings.TrimLeft(rest, ": ")
	}
	return line
}

func (b *serverBuild) readFML(text string) {
	for _, m := range fmlVersion.FindAllStringSubmatch(text, -1) {
		switch m[1] {
		case "mcVersion":
			b.minecraft = m[2]
		case "neoForgeVersion":
			b.loader, b.version = "NeoForge", m[2]
		case "forgeVersion":
			if b.loader != "NeoForge" {
				b.loader, b.version = "Forge", m[2]
			}
		}
	}
}

func (p *panel) launchScriptName() string {
	name := "run.sh"
	if control, ok := p.control.(*localGame); ok {
		name = ""
		for _, arg := range control.args {
			path := arg
			if !filepath.IsAbs(path) {
				path = filepath.Join(control.root, path)
			}
			switch strings.ToLower(filepath.Ext(path)) {
			case ".sh", ".command", ".cmd", ".bat":
				rel, err := filepath.Rel(control.root, path)
				if err == nil && filepath.IsLocal(rel) && validInstanceEntry(control.root, filepath.ToSlash(rel)) {
					name = rel
				}
			}
			if name != "" || arg == "-jar" {
				break
			}
		}
	}
	return name
}

func (p *panel) launchScriptText() string {
	name := p.launchScriptName()
	if name == "" {
		return ""
	}
	data, err := adapterData(p.game, name)
	if err != nil {
		return ""
	}
	script := strings.ReplaceAll(string(data), `\`, "/")
	// 包装脚本常设置环境后 exec sh ./run.sh；只跟随本目录里明确调用的标准脚本。
	if name != "run.sh" && name != "run.bat" && name != "run.cmd" {
		for line := range strings.SplitSeq(script, "\n") {
			command, _, _ := strings.Cut(line, "#")
			fields := strings.Fields(command)
			for i, f := range fields {
				run := strings.TrimPrefix(strings.Trim(f, "\"'"), "./")
				if run != "run.sh" && run != "run.bat" && run != "run.cmd" {
					continue
				}
				if i > 0 {
					prev := filepath.Base(strings.Trim(fields[i-1], "\"'"))
					if prev != "exec" && prev != "sh" && prev != "bash" && !strings.EqualFold(prev, "call") {
						continue
					}
				}
				if b, err := adapterData(p.game, run); err == nil {
					return script + "\n" + strings.ReplaceAll(string(b), `\`, "/")
				}
			}
		}
	}
	return script
}
func (p *panel) logBuild() serverBuild {
	var b serverBuild
	cache := &p.buildLog
	cache.mu.Lock()
	defer cache.mu.Unlock()
	log, err := openInstanceLog(p.logPath())
	if err != nil {
		return b
	}
	defer log.Close()
	st, err := log.Stat()
	if err != nil {
		return b
	}
	if cache.matches(st) {
		return cache.build
	}
	// 日志变化时只读启动段，找到确定版本就结束。
	const limit = 256 << 10
	scanner := bufio.NewScanner(io.LimitReader(log, limit))
	scanner.Buffer(nil, limit+1)
	cp := logFileCodePage(log.Name())
	listing := false
	for scanner.Scan() {
		line := stripGameFormatting(cp.decode(scanner.Bytes()))
		if strings.TrimSpace(line) == "Mod List:" {
			listing = true
			continue
		}
		if listing {
			if m := modLine.FindStringSubmatch(line); m != nil {
				switch m[3] {
				case "minecraft":
					b.minecraft = m[2]
				case "forge", "neoforge":
					b.loader, b.version = m[1], m[2]
				}
				continue
			}
			if strings.HasPrefix(line, "[") {
				listing = false
			}
		}
		line = startupMessage(line)
		if strings.HasPrefix(line, "Done (") {
			break
		}
		if strings.HasPrefix(line, "ModLauncher running: args") {
			b.readFML(line)
		}
		if m := paperStartup.FindStringSubmatch(line); m != nil {
			b = serverBuild{minecraft: m[3], loader: m[1], version: m[2]}
			break
		}
		if m := bukkitStartup.FindStringSubmatch(line); m != nil {
			b = serverBuild{minecraft: m[3], loader: m[1], version: m[2]}
			break
		}
		if m := fabricStartup.FindStringSubmatch(line); m != nil {
			b = serverBuild{minecraft: m[1], loader: m[2], version: m[3]}
			break
		}
		if m := vanillaStartup.FindStringSubmatch(line); m != nil {
			b.minecraft = m[1]
			b.vanilla = true
		}
	}
	if scanner.Err() == nil {
		cache.info, cache.build = st, b
	}
	return b
}
