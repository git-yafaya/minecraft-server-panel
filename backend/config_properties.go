package main

import (
	"bytes"
	"fmt"
	"maps"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Java DedicatedServer 的 Settings.loadFromFile 先用 UTF-8，解码失败再用 ISO-8859-1。
type propertyEntry struct {
	key, value, prefix string
	start, end         int
	escaped, quoted    bool
}

type propertyFile struct {
	raw             []byte
	entries         []propertyEntry
	values          map[string]string
	latin1, bedrock bool
	newline         string
}

func propertyText(text string, latin1 bool) string {
	if !latin1 {
		return text
	}
	var out strings.Builder
	for i := range len(text) {
		out.WriteRune(rune(text[i]))
	}
	return out.String()
}

func propertyParts(line string) (key, value, prefix string) {
	start := len(line) - len(strings.TrimLeft(line, " \t\f"))
	i := start
	for i < len(line) && !strings.ContainsRune(" \t\f=:", rune(line[i])) {
		if line[i] == '\\' && i+1 < len(line) {
			i++
		}
		i++
	}
	key = line[start:i]
	endKey := i
	for i < len(line) && strings.ContainsRune(" \t\f", rune(line[i])) {
		i++
	}
	if i < len(line) && (line[i] == ':' || line[i] == '=') {
		i++
	}
	for i < len(line) && strings.ContainsRune(" \t\f", rune(line[i])) {
		i++
	}
	prefix = line[:i]
	if i == endKey {
		prefix += "="
	}
	return key, line[i:], prefix
}

func propertyLine(text string, pos int) (line string, end, next int) {
	end = len(text)
	if i := strings.IndexAny(text[pos:], "\r\n"); i >= 0 {
		end = pos + i
	}
	next = end
	if strings.HasPrefix(text[end:], "\r\n") {
		next += 2
	} else if next < len(text) {
		next++
	}
	return text[pos:end], end, next
}

// 微软的 Bedrock Dedicated Server 约定逐行 key=value，反斜杠保持字面意义。
func bedrockProperties(raw []byte) (propertyFile, error) {
	d := propertyFile{raw: raw, values: map[string]string{}, bedrock: true}
	if !utf8.Valid(raw) {
		return d, invalid("请将基岩版 server.properties 转为 UTF-8 编码后重新载入。")
	}
	text := string(raw)
	for start := 0; start < len(text); {
		line, end, next := propertyLine(text, start)
		key, value, found := strings.Cut(line, "=")
		if start == 0 {
			key = strings.TrimPrefix(key, "\uFEFF")
		}
		key = strings.TrimSpace(key)
		if found && key != "" && !strings.HasPrefix(key, "#") {
			value = strings.TrimLeft(value, " \t")
			prefix := line[:len(line)-len(value)]
			d.entries = append(d.entries, propertyEntry{key: key, value: value, prefix: prefix, start: start, end: end})
			d.values[key] = value
		}
		start = next
	}
	return d, nil
}

func (p *panel) readPropertyFormat(raw []byte) (propertyFile, error) {
	if p.serverEdition() == "bedrock" {
		return bedrockProperties(raw)
	}
	return parsePropertyFile(raw), nil
}

func parsePropertyFile(raw []byte) propertyFile {
	d := propertyFile{raw: raw, values: map[string]string{}, latin1: !utf8.Valid(raw), newline: "\n"}
	text := string(raw)
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		d.newline = text[i : i+1]
		if strings.HasPrefix(text[i:], "\r\n") {
			d.newline = "\r\n"
		}
	}
	for pos := 0; pos < len(text); {
		start, end := pos, pos
		var logical strings.Builder
		for {
			first := pos == start
			var line string
			line, end, pos = propertyLine(text, pos)
			if !first {
				line = strings.TrimLeft(line, " \t\f")
			}
			trimmed := strings.TrimLeft(line, " \t\f")
			if first && (trimmed == "" || trimmed[0] == '#' || trimmed[0] == '!') {
				break
			}
			if (len(line)-len(strings.TrimRight(line, "\\")))%2 == 0 {
				logical.WriteString(line)
				break
			}
			logical.WriteString(line[:len(line)-1])
			if pos == len(text) {
				break
			}
		}
		if logical.Len() == 0 {
			continue
		}
		key, value, prefix := propertyParts(logical.String())
		key = unescapeProperty(propertyText(key, d.latin1))
		decoded := unescapeProperty(propertyText(value, d.latin1))
		d.entries = append(d.entries, propertyEntry{key, decoded, prefix, start, end, strings.Contains(value, "\\u"), quotedPropertySymbols(value)})
		d.values[key] = decoded
	}
	return d
}

func quotedPropertySymbols(value string) bool {
	for _, symbol := range []string{"\\:", "\\=", "\\!", "\\#"} {
		if strings.Contains(value, symbol) {
			return true
		}
	}
	return false
}

func propertyEncoded(value string, latin1, escaped, quoted bool) string {
	var s strings.Builder
	for i, r := range value {
		switch r {
		case '\\':
			s.WriteString("\\\\")
		case '\n':
			s.WriteString("\\n")
		case '\r':
			s.WriteString("\\r")
		case '\t':
			s.WriteString("\\t")
		case '\f':
			s.WriteString("\\f")
		case ':', '=', '!', '#':
			if quoted {
				s.WriteByte('\\')
			}
			s.WriteRune(r)
		case ' ':
			if i == 0 {
				s.WriteByte('\\')
			}
			s.WriteRune(r)
		default:
			if r < 32 || (escaped && r > 126) || (latin1 && r > 255) {
				for _, u := range utf16.Encode([]rune{r}) {
					fmt.Fprintf(&s, "\\u%04X", u)
				}
			} else if latin1 {
				s.WriteByte(byte(r))
			} else {
				s.WriteRune(r)
			}
		}
	}
	return s.String()
}

var propertyDefaults = map[string]string{
	"motd": "A Minecraft Server", "max-players": "20", "difficulty": "easy", "gamemode": "survival",
	"pvp": "true", "online-mode": "true", "white-list": "false", "enforce-whitelist": "false",
	"view-distance": "10", "simulation-distance": "10", "spawn-protection": "16", "server-port": "25565",
	"enable-command-block": "false", "allow-flight": "false", "hardcore": "false", "level-seed": "", "level-name": "world",
}

func secretProperty(key string) bool {
	key = strings.ToLower(key)
	if key == "text-filtering-config" || strings.HasSuffix(key, "apikey") || strings.HasSuffix(key, "privatekey") || strings.HasSuffix(key, "accesskey") {
		return true
	}
	return strings.Contains(key, "password") || strings.Contains(key, "passcode") || strings.Contains(key, "secret") ||
		strings.Contains(key, "token") || strings.Contains(key, "credential") ||
		strings.HasSuffix(key, "-key") || strings.HasSuffix(key, ".key") || strings.HasSuffix(key, "_key") || key == "key"
}

func validProperty(key, value string) bool {
	switch key {
	case "difficulty":
		return slices.Contains([]string{"peaceful", "easy", "normal", "hard"}, value)
	case "gamemode":
		return slices.Contains([]string{"survival", "creative", "adventure", "spectator"}, value)
	case "pvp", "online-mode", "white-list", "enforce-whitelist", "enable-command-block", "allow-flight", "hardcore", "enable-status":
		return value == "true" || value == "false"
	case "level-seed", "level-name":
		return false
	case "max-players", "view-distance", "simulation-distance", "spawn-protection", "server-port", "op-permission-level":
		n, err := strconv.ParseInt(value, 10, 32)
		if err != nil {
			return false
		}
		switch key {
		case "view-distance", "simulation-distance":
			return n >= 3 && n <= 32
		case "server-port":
			return n >= 1 && n <= 65535
		case "op-permission-level":
			return n >= 1 && n <= 4
		default:
			return n >= 0
		}
	case "server-ip":
		ip := net.ParseIP(value)
		return value == "" || value == "localhost" || value == "::" || value == "0.0.0.0" || ip != nil && localGameIP(ip)
	}
	return !strings.ContainsRune(value, 0)
}

func (d propertyFile) patch(updates map[string]string, allowNew map[string]string) ([]byte, error) {
	changes := maps.Clone(updates)
	for key, value := range changes {
		old, present := d.values[key]
		_, newAllowed := allowNew[key]
		if !present && !newAllowed {
			return nil, invalid("配置项缺失：" + key)
		}
		if present && old == value {
			delete(changes, key)
		}
	}
	// Properties.load 取同名键最后一次赋值，保留较早的行及其旁注。
	last := map[string]int{}
	for i, e := range d.entries {
		if _, exists := last[e.key]; d.bedrock && exists {
			if _, changing := changes[e.key]; changing {
				return nil, invalid("基岩版配置项重复：" + e.key)
			}
		}
		last[e.key] = i
	}
	var out bytes.Buffer
	pos := 0
	legacyEscapes := bytes.Contains(d.raw, []byte("\\u")) && !strings.ContainsFunc(string(d.raw), func(r rune) bool { return r > 127 })
	for i, e := range d.entries {
		value, ok := changes[e.key]
		if !ok || last[e.key] != i {
			continue
		}
		out.Write(d.raw[pos:e.start])
		out.WriteString(e.prefix)
		if !d.bedrock {
			value = propertyEncoded(value, d.latin1, legacyEscapes || e.escaped, e.quoted)
		}
		out.WriteString(value)
		pos = e.end
		delete(changes, e.key)
	}
	out.Write(d.raw[pos:])
	for _, key := range slices.Sorted(maps.Keys(changes)) {
		if out.Len() > 0 && !bytes.HasSuffix(out.Bytes(), []byte("\n")) && !bytes.HasSuffix(out.Bytes(), []byte("\r")) {
			out.WriteString(d.newline)
		}
		out.WriteString(key + "=" + propertyEncoded(changes[key], d.latin1, legacyEscapes, true) + d.newline)
	}
	return out.Bytes(), nil
}

func savePropertyFile(root *os.Root, doc propertyFile, updates, allowNew map[string]string) error {
	next, err := doc.patch(updates, allowNew)
	if err != nil || bytes.Equal(next, doc.raw) {
		return err
	}
	if err = previousConfig(root, "server.properties", doc.raw); err != nil {
		return err
	}
	return replaceConfigFile(root, "server.properties", doc.raw, next, false)
}

func (p *panel) properties(updates map[string]string) error {
	root, err := configRoot(p.game)
	if err != nil {
		return err
	}
	defer root.Close()
	raw, err := readConfigFile(root, "server.properties")
	if err != nil {
		return err
	}
	return savePropertyFile(root, parsePropertyFile(raw), updates, map[string]string{"allow-flight": "false", "level-seed": ""})
}

func validBedrockProperty(key, value string) bool {
	if strings.ContainsAny(value, "\r\n\x00") {
		return false
	}
	switch key {
	case "server-name":
		return !strings.ContainsRune(value, ';')
	case "level-name", "level-seed":
		return false
	case "gamemode":
		return slices.Contains([]string{"survival", "creative", "adventure"}, value)
	case "difficulty":
		return validProperty(key, value)
	case "online-mode", "force-gamemode", "allow-list", "allow-cheats", "enable-lan-visibility", "hardcore":
		return value == "true" || value == "false"
	case "default-player-permission-level":
		return slices.Contains([]string{"visitor", "member", "operator"}, value)
	case "server-port", "server-portv6", "max-players", "view-distance", "tick-distance":
		n, err := strconv.ParseInt(value, 10, 32)
		if err != nil {
			return false
		}
		switch key {
		case "server-port", "server-portv6":
			return n >= 1 && n <= 65535
		case "view-distance":
			return n >= 5
		case "tick-distance":
			return n >= 4 && n <= 12
		default:
			return n > 0
		}
	}
	return true
}

func (p *panel) configProperties(root *os.Root, body object) (object, error) {
	raw, err := readConfigFile(root, "server.properties")
	if err != nil {
		return nil, err
	}
	d, err := p.readPropertyFormat(raw)
	if err != nil {
		return nil, err
	}
	defaults := propertyDefaults
	validate := validProperty
	if d.bedrock {
		defaults = nil
		validate = validBedrockProperty
	}
	if body != nil {
		if str(body["revision"]) != configRevision(raw) {
			return nil, errConfigChanged
		}
		fields, _ := body["changes"].(object)
		if len(fields) == 0 {
			return nil, invalid("没有要保存的属性")
		}
		updates := map[string]string{}
		for key, input := range fields {
			value, ok := input.(string)
			if !ok || !validate(key, value) {
				return nil, invalid("无法保存「" + key + "」，请检查取值并撤回对只读属性的修改。")
			}
			updates[key] = value
		}
		if err = savePropertyFile(root, d, updates, defaults); err != nil {
			return nil, err
		}
		return p.configProperties(root, nil)
	}
	values := map[string]string{}
	maps.Copy(values, defaults)
	maps.Copy(values, d.values)
	hidden := []string{}
	for key := range values {
		if secretProperty(key) {
			delete(values, key)
			hidden = append(hidden, key)
		}
	}
	slices.Sort(hidden)
	return object{"edition": p.serverEdition(), "values": values, "writeOnly": hidden, "revision": configRevision(raw)}, nil
}
