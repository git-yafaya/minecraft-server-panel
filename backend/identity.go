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

var publicProperty = regexp.MustCompile(`^(motd|server-name|tick-distance|level-name|view-distance|simulation-distance|server-port|server-ip|enable-status|online-mode)(?:[ \t\f]*[=:][ \t\f]*|[ \t\f]+|$)(.*)$`)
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
	b, err := os.ReadFile(filepath.Join(p.game, "server.properties"))
	if os.IsNotExist(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	props := map[string]string{}
	var pending string
	var continued bool
	for raw := range strings.SplitSeq(string(b)+"\n", "\n") {
		line := strings.TrimLeft(strings.TrimSuffix(raw, "\r"), " \t\f")
		if !continued && (strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!")) {
			continue
		}
		line = pending + line
		continued = (len(line)-len(strings.TrimRight(line, `\`)))%2 != 0
		if continued {
			pending = line[:len(line)-1]
			continue
		}
		pending = ""
		if m := publicProperty.FindStringSubmatch(line); m != nil {
			props[m[1]] = unescapeProperty(m[2])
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

type serverBuild struct{ minecraft, loader, version string }
type cachedBuildLog struct {
	mu    sync.Mutex
	info  os.FileInfo
	build serverBuild
}

type serverIdentity struct {
	Name        string `json:"name"`
	Software    string `json:"software"`
	PackName    string `json:"packName"`
	PackVersion string `json:"packVersion"`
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

func (p *panel) displayIdentity(build serverBuild, name string) serverIdentity {
	profile := p.instanceProfile
	if profile != nil && profile.Name != "" {
		name = profile.Name
	}
	id := build.identity(name)
	if profile != nil {
		id.PackName, id.PackVersion = profile.PackName, profile.PackVersion
	}
	return id
}

var launchArgFile = regexp.MustCompile(`(?:^|[ \t"'])@["']?(?:\./)?(libraries/net/(neoforged/neoforge|minecraftforge/forge)/([A-Za-z0-9][A-Za-z0-9._+-]*)/(?:unix|win)_args\.txt)(?:[ \t"']|$)`)
var fmlVersion = regexp.MustCompile(`--fml\.(mcVersion|neoForgeVersion|forgeVersion)(?:[\s,=]+)["']?([A-Za-z0-9][A-Za-z0-9._+-]*)`)
var fabricStartup = regexp.MustCompile(`Loading Minecraft (\S+) with (Fabric|Quilt) Loader (\S+)`)
var paperStartup = regexp.MustCompile(`Loading Paper ([A-Za-z0-9][A-Za-z0-9._+@-]*)[^\n]*? for Minecraft ([A-Za-z0-9][A-Za-z0-9._+-]*)`)
var vanillaStartup = regexp.MustCompile(`Starting minecraft server version ([A-Za-z0-9][A-Za-z0-9._+-]*)`)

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

func (p *panel) launchScriptText() string {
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
	if name == "" {
		return ""
	}
	data, err := regularData(filepath.Join(p.game, name), 256<<10)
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
				if b, err := regularData(filepath.Join(p.game, run), 256<<10); err == nil {
					return script + "\n" + strings.ReplaceAll(string(b), `\`, "/")
				}
			}
		}
	}
	return script
}
func (p *panel) configuredBuild() serverBuild {
	var b serverBuild
	for line := range strings.SplitSeq(p.launchScriptText(), "\n") {
		command, _, _ := strings.Cut(line, "#")
		m := launchArgFile.FindStringSubmatch(strings.TrimSpace(command))
		if m == nil {
			continue
		}
		// 只读当前启动命令引用的参数文件，避免把并存的旧安装当作当前版本。
		if m[2] == "neoforged/neoforge" {
			b.loader, b.version = "NeoForge", m[3]
		} else {
			b.loader = "Forge"
			b.minecraft, b.version, _ = strings.Cut(m[3], "-")
			if b.version == "" {
				b.minecraft = ""
			}
		}
		if args, err := os.ReadFile(filepath.Join(p.game, m[1])); err == nil {
			b.readFML(string(args))
		}
		return b
	}
	cache := &p.buildLog
	cache.mu.Lock()
	defer cache.mu.Unlock()
	log, err := os.Open(p.logPath())
	if err != nil {
		return b
	}
	defer log.Close()
	st, err := log.Stat()
	if err != nil {
		return b
	}
	if old := cache.info; old != nil && old.Size() == st.Size() && old.ModTime().Equal(st.ModTime()) && os.SameFile(old, st) {
		return cache.build
	}
	// 日志变化时只读启动段，找到确定版本就结束。
	const limit = 256 << 10
	scanner := bufio.NewScanner(io.LimitReader(log, limit))
	scanner.Buffer(nil, limit+1)
	listing := false
	for scanner.Scan() {
		line := scanner.Text()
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
		if strings.Contains(line, "ModLauncher running: args") {
			b.readFML(line)
		}
		if m := paperStartup.FindStringSubmatch(line); m != nil {
			b = serverBuild{minecraft: m[2], loader: "Paper", version: m[1]}
			break
		}
		if m := fabricStartup.FindStringSubmatch(line); m != nil {
			b = serverBuild{minecraft: m[1], loader: m[2], version: m[3]}
			break
		}
		if m := vanillaStartup.FindStringSubmatch(line); m != nil {
			b.minecraft = m[1]
			break
		}
	}
	if scanner.Err() == nil {
		cache.info, cache.build = st, b
	}
	return b
}
