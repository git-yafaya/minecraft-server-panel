package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 选择这个入口会使用 launch.json 中完整的程序、参数及停服命令。
const configuredLaunchEntry = ".mc-panel/launch.json"

type instanceProfile struct {
	Dir          string   `json:"dir"`
	Entry        string   `json:"entry"`
	Entries      []string `json:"entries"`
	Name         string   `json:"name"`
	PackName     string   `json:"packName"`
	PackVersion  string   `json:"packVersion"`
	Confirmed    bool     `json:"confirmed"`
	LaunchConfig string   `json:"-"`
	registration string
	portable     bool
}

type storedInstanceProfile struct {
	Registration string `json:"registration,omitempty"`
	Entry        string `json:"entry"`
	Name         string `json:"name"`
	PackName     string `json:"packName"`
	PackVersion  string `json:"packVersion"`
	LaunchConfig string `json:"launchConfig,omitempty"`
}

func instanceDirectory(dir string) (string, error) {
	if dir == "" {
		return "", invalid("请选择服务端根目录")
	}
	root, err := filepath.Abs(dir)
	if err == nil {
		root, err = filepath.EvalSymlinks(root)
	}
	if err != nil {
		return "", invalid("无法打开所选服务端目录：" + err.Error())
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return "", invalid("请选择可访问的服务端目录")
	}
	return root, nil
}

func relativeEntry(name string) (string, bool) {
	name = strings.ReplaceAll(name, `\`, "/")
	if name == "" || strings.Contains("/"+name+"/", "/../") || strings.HasPrefix(name, "/") || len(name) >= 2 && name[1] == ':' || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", false
	}
	name = path.Clean(name)
	return name, name != "." && filepath.IsLocal(filepath.FromSlash(name))
}

// 绝对参数可能经过根目录的另一别名。只匹配根目录本身，保留其下的原始路径交给入口和 os.Root 校验。
func relativeInstanceArg(root, arg string) (string, bool) {
	if !filepath.IsAbs(arg) {
		name, ok := relativeEntry(arg)
		return filepath.FromSlash(name), ok
	}
	if strings.Contains("/"+strings.ReplaceAll(arg, `\`, "/")+"/", "/../") {
		return "", false
	}
	if rel, err := filepath.Rel(root, arg); err == nil && filepath.IsLocal(rel) {
		return rel, true
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", false
	}
	for dir := filepath.Dir(arg); ; dir = filepath.Dir(dir) {
		if st, err := os.Stat(dir); err == nil && os.SameFile(st, info) {
			rel, err := filepath.Rel(dir, arg)
			return rel, err == nil && filepath.IsLocal(rel)
		}
		if dir == filepath.Dir(dir) {
			return "", false
		}
	}
}

func validInstanceEntry(root, name string) bool {
	name, ok := relativeEntry(name)
	if !ok || strings.HasPrefix(name, ".mc-panel/") {
		return false
	}
	base := path.Base(name)
	ext := strings.ToLower(path.Ext(name))
	switch strings.ToLower(base) {
	case "mc-panel", "mc-panel.exe", "启动面板.command", "绑定服务端.command", "退出面板.command", "start-panel.sh", "start-panel.cmd":
		return false
	}
	root, err := instanceDirectory(root)
	if err != nil {
		return false
	}
	target, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		return false
	}
	within, err := filepath.Rel(root, target)
	if err != nil || !filepath.IsLocal(within) {
		return false
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if ext == ".jar" {
		lower := strings.ToLower(base)
		return !strings.Contains(lower, "installer") && !strings.HasSuffix(lower, "-sources.jar") && !strings.HasSuffix(lower, "-javadoc.jar")
	}
	if runtime.GOOS == "windows" {
		return ext == ".exe" || ext == ".cmd" || ext == ".bat"
	}
	switch ext {
	case ".sh", ".command":
		return true
	case ".bat", ".cmd", ".exe":
		return false
	}
	return info.Mode()&0111 != 0
}

func instanceEntries(dir string, hasConfig bool) ([]string, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	entries := []string{}
	if hasConfig {
		entries = append(entries, configuredLaunchEntry)
	}
	for _, f := range files {
		if !f.IsDir() && !strings.HasPrefix(f.Name(), ".") && !strings.Contains(f.Name(), `\`) && validInstanceEntry(dir, f.Name()) {
			entries = append(entries, f.Name())
		}
	}
	return entries, nil
}

func savedInstance(root string) (*storedInstanceProfile, error) {
	path := filepath.Join(root, ".mc-panel", "profile.json")
	b, err := regularData(path, 65536)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取服务端资料：%w", err)
	}
	var p storedInstanceProfile
	if err = decode(b, &p); err != nil {
		return nil, fmt.Errorf("读取服务端资料：%w", err)
	}
	if p.Entry == "" {
		return nil, errors.New("服务端资料未保存启动入口")
	}
	if p.LaunchConfig != "" && (p.Entry != configuredLaunchEntry || !filepath.IsAbs(p.LaunchConfig)) {
		return nil, errors.New("使用外部配置时，启动入口须为 .mc-panel/launch.json，配置文件路径须为绝对路径。")
	}
	return &p, nil
}

func inspectInstance(dir string) (instanceProfile, error) {
	return inspectInstanceWithConfig(dir, "")
}

func inspectInstanceWithConfig(dir, override string) (instanceProfile, error) {
	return inspectProfile(dir, override, true)
}

func inspectProfile(dir, override string, registered bool) (instanceProfile, error) {
	root, err := instanceDirectory(dir)
	if err != nil {
		return instanceProfile{}, err
	}
	saved, err := savedInstance(root)
	if err != nil {
		return instanceProfile{}, err
	}
	// 同一路径移除后重新识别。迁入的旧资料仍能沿用已确认的入口和服名。
	if !registered && saved != nil && saved.Registration == instanceDigest(root) {
		saved = nil
	}
	explicit := override != ""
	if explicit {
		if !filepath.IsAbs(override) {
			return instanceProfile{}, invalid("外部启动配置需要使用绝对路径")
		}
		override = filepath.Clean(override)
	} else if saved != nil {
		override = saved.LaunchConfig
	}
	c, err := readLaunchConfig(root, override)
	if !explicit && override != "" && errors.Is(err, os.ErrNotExist) {
		// 外部配置被移走时允许改选本服其他入口，禁止直接视为上次的完整配置。
		override = ""
		c, err = readLaunchConfig(root, "")
	}
	if err != nil {
		return instanceProfile{}, err
	}
	entries, err := instanceEntries(root, c.Command != nil || override != "")
	if err != nil {
		return instanceProfile{}, err
	}
	p := instanceProfile{Dir: root, Entries: entries, LaunchConfig: override}
	if saved != nil {
		p.registration, p.portable = saved.Registration, !registered
		p.Name, p.PackName, p.PackVersion = saved.Name, saved.PackName, saved.PackVersion
		selected, ok := relativeEntry(saved.Entry)
		if ok && !slices.Contains(entries, selected) && validInstanceEntry(root, selected) {
			p.Entries = append(p.Entries, selected)
		}
		if slices.Contains(p.Entries, selected) && saved.LaunchConfig == override {
			p.Entry, p.Confirmed = selected, true
			return p, nil
		}
		// 入口被移走后保留用户填的资料，重新选择文件后再确认。
	} else {
		props, err := (&panel{game: root}).serverProperties()
		if err != nil {
			return p, err
		}
		p.Name = motdName(props["motd"])
		if p.Name == "" {
			p.Name = motdName(props["server-name"])
		}
		p.PackName, p.PackVersion = detectModpack(root)
	}
	switch {
	case c.Command != nil || override != "":
		p.Entry = configuredLaunchEntry
	case len(entries) == 1:
		p.Entry = entries[0]
	default:
		if _, entry, err := discoverLaunch(root, c.Edition); err == nil && slices.Contains(entries, entry) {
			p.Entry = entry
		}
	}
	return p, nil
}

func prepareInstance(profile instanceProfile) (*localGame, error) {
	root, err := instanceDirectory(profile.Dir)
	if err != nil {
		return nil, err
	}
	if profile.Entry == "" {
		return nil, invalid("请确认用于开服的启动入口")
	}
	entry, ok := relativeEntry(profile.Entry)
	if !ok {
		return nil, invalid("启动入口需要是服务端目录内的相对路径")
	}
	for _, text := range []string{profile.Name, profile.PackName, profile.PackVersion} {
		if !utf8.ValidString(text) || utf8.RuneCountInString(text) > 256 || strings.IndexFunc(text, unicode.IsControl) >= 0 {
			return nil, invalid("名称和版本须为 256 个字符以内的单行文字")
		}
	}
	if profile.LaunchConfig != "" && !filepath.IsAbs(profile.LaunchConfig) {
		return nil, invalid("外部启动配置需要使用绝对路径")
	}
	return bindSelected(root, profile.LaunchConfig, entry)
}

func saveInstanceProfile(profile instanceProfile) error {
	control, err := prepareInstance(profile)
	if err != nil {
		return err
	}
	dir := filepath.Join(control.root, ".mc-panel")
	if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return invalid("服务端资料目录必须是服务端内的普通目录")
	}
	// 目录可整体迁移；候选入口每次重新枚举，仅持久化用户确认的值。
	entry, _ := relativeEntry(profile.Entry)
	saved := storedInstanceProfile{Registration: instanceDigest(control.root), Entry: entry, Name: profile.Name, PackName: profile.PackName, PackVersion: profile.PackVersion}
	if entry == configuredLaunchEntry {
		saved.LaunchConfig = control.configPath
	}
	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(dir, "profile.json"), append(data, '\n'))
}

func regularData(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%s 不是支持大小的普通文件", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s 超出大小限制", filepath.Base(path))
	}
	return data, err
}

func detectModpack(root string) (string, string) {
	var curse struct{ ManifestType, Name, Version string }
	if b, err := regularData(filepath.Join(root, "manifest.json"), 16<<20); err == nil && json.Unmarshal(b, &curse) == nil && curse.ManifestType == "minecraftModpack" && strings.TrimSpace(curse.Name) != "" {
		return strings.TrimSpace(curse.Name), strings.TrimSpace(curse.Version)
	}
	var modrinth struct {
		Game, Name, VersionID string
		FormatVersion         int
	}
	if b, err := regularData(filepath.Join(root, "modrinth.index.json"), 16<<20); err == nil && json.Unmarshal(b, &modrinth) == nil && modrinth.Game == "minecraft" && modrinth.FormatVersion == 1 && strings.TrimSpace(modrinth.Name) != "" {
		return strings.TrimSpace(modrinth.Name), strings.TrimSpace(modrinth.VersionID)
	}
	for _, name := range []string{"modpack.toml", "config/modpack.toml", "config/ymktn/ymktn-common.toml"} {
		b, err := regularData(filepath.Join(root, name), 1<<20)
		if err != nil {
			continue
		}
		if pack, version := tomlModpack(b); pack != "" {
			return pack, version
		}
	}
	return "", ""
}

var modpackSection = regexp.MustCompile(`^\[\s*modpack\s*\]\s*(?:#.*)?$`)
var modpackField = regexp.MustCompile(`^(name|version)\s*=\s*("(?:[^"\\]|\\.)*"|'[^']*')\s*(?:#.*)?$`)

func tomlModpack(data []byte) (string, string) {
	var name, version string
	inPack := false
	scanner := bufio.NewScanner(strings.NewReader(strings.TrimPrefix(string(data), "\uFEFF")))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") {
			inPack = modpackSection.MatchString(line)
			continue
		}
		if !inPack {
			continue
		}
		m := modpackField.FindStringSubmatch(line)
		if len(m) == 0 {
			continue
		}
		value := m[2][1 : len(m[2])-1]
		if m[2][0] == '"' {
			decoded, err := strconv.Unquote(m[2])
			if err != nil {
				continue
			}
			value = decoded
		}
		if m[1] == "name" {
			name = strings.TrimSpace(value)
		} else {
			version = strings.TrimSpace(value)
		}
	}
	return name, version
}
