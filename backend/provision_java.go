package main

import (
	"context"
	"debug/macho"
	"debug/pe"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

type javaRuntime struct {
	Path    string `json:"path"`
	Version string `json:"version"`
	Arch    string `json:"arch"`
	Source  string `json:"source"`
	Major   int    `json:"major"`
}
type javaStatusInfo struct {
	Runtimes    []javaRuntime `json:"runtimes"`
	Selected    string        `json:"selected"`
	Current     *javaRuntime  `json:"current"`
	Required    int           `json:"required"`
	Override    bool          `json:"override"`
	FixedScript bool          `json:"fixedScript,omitempty"`
	NativeArch  string        `json:"nativeArch"`
}

var minecraftReleaseNumbers = regexp.MustCompile(`^([0-9]+)\.([0-9]+)(?:\.([0-9]+))?(?:$|[-+ ])`)

func requiredJava(mc string) int {
	v := minecraftReleaseNumbers.FindStringSubmatch(mc)
	if v == nil {
		return 0
	}
	generation, _ := strconv.Atoi(v[1])
	minor, _ := strconv.Atoi(v[2])
	patch, _ := strconv.Atoi(v[3])
	switch {
	case generation >= 26:
		return 25
	case generation != 1:
		return 0
	case minor > 20 || minor == 20 && patch >= 5:
		return 21
	case minor >= 17:
		return 17
	default:
		return 8
	}
}

func javaAt(bin, source string) (javaRuntime, bool) {
	return hostTemurin().javaAt(bin, source)
}

func (platform temurinTarget) javaAt(bin, source string) (javaRuntime, bool) {
	return platform.inspectJava(javaRuntime{Path: bin, Source: source})
}

func (platform temurinTarget) inspectJava(result javaRuntime) (javaRuntime, bool) {
	resolved, err := filepath.EvalSymlinks(result.Path)
	exe := platform.os == "windows"
	name := filepath.Base(resolved)
	if err != nil || name != platform.executable && !(exe && strings.EqualFold(name, platform.executable)) {
		return result, false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || !exe && info.Mode().Perm()&0111 == 0 {
		return result, false
	}
	home := filepath.Dir(filepath.Dir(resolved))
	data, err := regularData(filepath.Join(home, "release"), 65536)
	if err != nil && filepath.Base(home) == "jre" {
		data, err = regularData(filepath.Join(filepath.Dir(home), "release"), 65536)
	}
	if err != nil && result.Version == "" {
		return javaRuntime{}, false
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		value = strings.Trim(value, "'\"")
		switch key {
		case "JAVA_VERSION":
			result.Version = value
		case "OS_ARCH":
			result.Arch = value
		}
	}
	version := strings.TrimPrefix(result.Version, "1.")
	i := strings.IndexFunc(version, func(r rune) bool { return r < '0' || r > '9' })
	if i >= 0 {
		version = version[:i]
	}
	result.Major, _ = strconv.Atoi(version)
	if result.Major < 1 {
		return javaRuntime{}, false
	}
	switch strings.ToLower(result.Arch) {
	case "aarch64", "arm64":
		result.Arch = "arm64"
	case "x86_64", "x64", "amd64":
		result.Arch = "x86_64"
	case "x86", "i386", "i586", "i686":
		result.Arch = "x86"
	}
	if exe {
		// 启动器的 Java 17/21/25 release 可能只给版本，PE 头记录实际可执行架构。
		p, err := pe.Open(resolved)
		if err != nil {
			return javaRuntime{}, false
		}
		p.Close()
		arch := ""
		switch p.Machine {
		case pe.IMAGE_FILE_MACHINE_AMD64:
			arch = "x86_64"
		case pe.IMAGE_FILE_MACHINE_ARM64:
			arch = "arm64"
		case pe.IMAGE_FILE_MACHINE_I386:
			arch = "x86"
		}
		if arch == "" || result.Arch != "" && result.Arch != arch {
			return javaRuntime{}, false
		}
		result.Arch = arch
	} else if platform.os == "linux" {
		arch := linuxJavaArch(resolved)
		if arch == "" || result.Arch != "" && result.Arch != arch {
			return javaRuntime{}, false
		}
		result.Arch = arch
	} else if platform.os == "mac" && result.Arch == "" {
		if m, err := macho.Open(resolved); err == nil {
			switch m.Cpu {
			case macho.CpuArm64:
				result.Arch = "arm64"
			case macho.CpuAmd64:
				result.Arch = "x86_64"
			}
			m.Close()
		}
	}
	result.Path = resolved
	return result, true
}

// 只解析明确的 Java 命令与路径，不执行或展开服务端提供的 shell 内容。
var shellJavaToken = regexp.MustCompile(`(?m)^[ \t]*(?:exec[ \t]+)?(?:/usr/bin/env[ \t]+)?("[^"\n]*"|'[^'\n]*'|[^ \t\r\n"']+)(?:[ \t]|$)`)
var shellJavaHome = regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?JAVA_HOME=(?:"([^"\n]*)"|'([^'\n]*)'|([^\r\n]+))`)
var macJavaRegistration = regexp.MustCompile(`^([^ \t]+)[ \t]+\(([^)]+)\).*"[ \t]+(/.+)$`)

func literalJavaHome(text string) string {
	m := shellJavaHome.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	v := strings.TrimSpace(m[1] + m[2] + m[3])
	if s, ok := strings.CutPrefix(v, "${JAVA_HOME:-"); ok && strings.HasSuffix(s, "}") {
		v = strings.TrimSuffix(s, "}")
	}
	return strings.Trim(v, "'\"")
}

func scriptJava(root, text string) (token, path string) {
	for _, m := range shellJavaToken.FindAllStringSubmatch(text, -1) {
		word := strings.Trim(m[1], "\"'")
		if word == "java" {
			return m[1], ""
		}
		if !(strings.HasSuffix(word, "/java") || word == "${JAVA_HOME:+$JAVA_HOME/bin/}java") {
			continue
		}
		if word == "${JAVA_HOME:+$JAVA_HOME/bin/}java" {
			return m[1], ""
		}
		for _, prefix := range []string{"${JAVA_HOME}/", "$JAVA_HOME/"} {
			if suffix, ok := strings.CutPrefix(word, prefix); ok {
				home := literalJavaHome(text)
				if home == "" {
					return m[1], ""
				}
				word = filepath.Join(home, suffix)
			}
		}
		for _, prefix := range []string{"$PWD/", "${PWD}/", "$SCRIPT_DIR/", "${SCRIPT_DIR}/", "$DIR/", "${DIR}/"} {
			if suffix, ok := strings.CutPrefix(word, prefix); ok {
				word = filepath.Join(root, suffix)
			}
		}
		if strings.ContainsAny(word, "$`") {
			return m[1], ""
		}
		if !filepath.IsAbs(word) {
			word = filepath.Join(root, word)
		}
		return m[1], word
	}
	return "", ""
}

// 脚本也可能引用另一个服务端或本机其他目录中的运行环境。
func scriptJavaSource(game, bin string) string {
	if rel, err := filepath.Rel(game, bin); err == nil && filepath.IsLocal(rel) {
		return "服务端自带"
	}
	return "本机"
}

func javaInventory(ctx context.Context, home, game string) ([]javaRuntime, error) {
	all := []javaRuntime{}
	seen := map[string]bool{}
	addRuntime := func(r javaRuntime, ok bool) {
		key := r.Path
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if ok && !seen[key] {
			seen[key] = true
			all = append(all, r)
		}
	}
	add := func(bin, source string) { addRuntime(javaAt(bin, source)) }
	platform := hostTemurin()
	roots := func(base, source string) {
		add(filepath.Join(base, "bin", platform.executable), source)
		if platform.os == "mac" {
			add(filepath.Join(base, "Contents", "Home", "bin", "java"), source)
		}
		add(filepath.Join(base, "jre", "bin", platform.executable), source)
	}
	shared := filepath.Join(home, "runtimes")
	entries, _ := os.ReadDir(shared)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		base := filepath.Join(shared, e.Name())
		addRuntime(platform.installedJava(base))
		roots(base, "面板下载")
	}
	if runtime.GOOS == "darwin" {
		ctxList, cancel := context.WithTimeout(ctx, 3*time.Second)
		raw, _ := exec.CommandContext(ctxList, "/usr/libexec/java_home", "-V").CombinedOutput()
		cancel()
		for line := range strings.SplitSeq(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if entry := macJavaRegistration.FindStringSubmatch(line); entry != nil {
				// 一些旧 JRE 不带 release；此处的版本与架构来自 macOS 已登记的运行环境。
				addRuntime(platform.inspectJava(javaRuntime{Path: filepath.Join(entry[3], "bin", "java"), Version: entry[1], Arch: entry[2], Source: "本机"}))
			} else if filepath.IsAbs(line) {
				roots(line, "本机")
			}
		}
		dir := "/Library/Java/JavaVirtualMachines"
		vms, _ := os.ReadDir(dir)
		for _, vm := range vms {
			roots(filepath.Join(dir, vm.Name()), "本机")
		}
	}
	switch runtime.GOOS {
	case "windows":
		windowsJavaCandidates(add)
	case "linux":
		linuxJavaCandidates("/usr/lib/jvm", add)
	default:
		if h := os.Getenv("JAVA_HOME"); h != "" {
			roots(h, "本机")
		}
		if bin, err := exec.LookPath("java"); err == nil {
			add(bin, "本机")
		}
	}
	if game != "" {
		roots(game, "服务端自带")
		items, _ := os.ReadDir(game)
		for _, e := range items {
			base := filepath.Join(game, e.Name())
			if !e.IsDir() && e.Type()&os.ModeSymlink == 0 {
				continue
			}
			roots(base, "服务端自带")
			if strings.Contains(strings.ToLower(e.Name()), "runtime") || strings.EqualFold(e.Name(), "java") {
				inners, _ := os.ReadDir(base)
				for _, child := range inners {
					roots(filepath.Join(base, child.Name()), "服务端自带")
				}
			}
		}
		if runtime.GOOS != "windows" {
			for _, script := range []string{"start.sh", "run.sh", "启动服务器.command"} {
				if data, err := adapterData(game, script); err == nil {
					if _, bin := scriptJava(game, string(data)); bin != "" {
						add(bin, scriptJavaSource(game, bin))
					}
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return all, nil
}

func selectedJavaPath(home, game string) (string, error) {
	if game == "" {
		return "", nil
	}
	var bin string
	err := readJSON(filepath.Join(home, "java-selection", instanceDigest(game)+".json"), &bin)
	if os.IsNotExist(err) {
		return "", nil
	}
	return bin, err
}

func saveJavaSelection(ctx context.Context, home, game, bin string) error {
	if game == "" {
		return invalid("请先选择服务端")
	}
	dir := filepath.Join(home, "java-selection")
	file := filepath.Join(dir, instanceDigest(game)+".json")
	if bin == "" {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	g, err := bindGame(game)
	if err != nil {
		return err
	}
	status, err := javaStatus(ctx, home, g)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(status.Runtimes, func(r javaRuntime) bool { return r.Path == bin && nativeJava(r) }) {
		return invalid("请选择列表中适用于本机的 Java 运行环境")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.Marshal(bin)
	if err != nil {
		return err
	}
	return atomicWrite(file, append(data, '\n'))
}

func nativeJava(r javaRuntime) bool {
	return r.Arch != "" && r.Arch == hostTemurin().nativeArch
}

func matchingJava(rows []javaRuntime, selected string, major int) *javaRuntime {
	for _, r := range rows {
		if !nativeJava(r) {
			continue
		}
		if selected != "" && r.Path == selected {
			return &r
		}
		if selected == "" && (major == 0 || r.Major == major) {
			return &r
		}
	}
	return nil
}

func chooseJava(ctx context.Context, home, game string, major int) (javaRuntime, error) {
	rows, err := javaInventory(ctx, home, game)
	if err != nil {
		return javaRuntime{}, err
	}
	selected, err := selectedJavaPath(home, game)
	if err != nil {
		return javaRuntime{}, err
	}
	if r := matchingJava(rows, selected, major); r != nil && r.Major >= major {
		return *r, nil
	}
	return javaRuntime{}, invalid(fmt.Sprintf("需要 Java %d，请选择兼容的运行环境或下载", major))
}

func javaCommandName(name string) bool {
	return name == "java" || runtime.GOOS == "windows" && (strings.EqualFold(name, "java") || strings.EqualFold(name, "java.exe"))
}

func (g *localGame) javaEntry() (known bool, bin string, fixed bool) {
	if len(g.args) == 0 {
		return false, "", false
	}
	idx := 0
	if filepath.Base(g.args[0]) == "env" {
		idx++
	}
	if idx < len(g.args) && javaCommandName(filepath.Base(g.args[idx])) {
		if !javaCommandName(g.args[idx]) {
			return true, g.args[idx], false
		}
		return true, "", false
	}
	p := &panel{game: g.root, control: g}
	script := p.launchScriptText()
	if runtime.GOOS == "windows" {
		return batchJava(g.root, script, g.launchOverride)
	}
	token, bin := scriptJava(g.root, script)
	return token != "", bin, false
}

func configuredJavaPath(ctx context.Context, bin string) string {
	if bin == "" {
		bin, _ = exec.LookPath("java")
	}
	if runtime.GOOS != "darwin" || bin != "/usr/bin/java" {
		return bin
	}
	// macOS 的系统启动器优先遵从 JAVA_HOME，然后才查系统登记的默认 JRE。
	home := os.Getenv("JAVA_HOME")
	if home == "" {
		lookup, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		out, err := exec.CommandContext(lookup, "/usr/libexec/java_home").Output()
		if err != nil {
			return ""
		}
		home = strings.TrimSpace(string(out))
	}
	return filepath.Join(home, "bin", "java")
}

func javaStatus(ctx context.Context, home string, g *localGame) (javaStatusInfo, error) {
	result := javaStatusInfo{NativeArch: hostTemurin().nativeArch}
	var game, ref string
	var known bool
	if g != nil {
		game = g.root
		result.Override = g.launchOverride
		if g.edition == "java" {
			result.Required = requiredJava((&panel{game: game, control: g}).configuredBuild().minecraft)
			known, ref, result.FixedScript = g.javaEntry()
		}
	}
	var err error
	result.Runtimes, err = javaInventory(ctx, home, game)
	if err != nil {
		return result, err
	}
	result.Selected, err = selectedJavaPath(home, game)
	if err != nil {
		return result, err
	}
	if !known && !(g != nil && g.managedBatch() && (result.Selected != "" || result.Required > 0)) {
		return result, nil
	}
	if result.Override {
		ref = configuredJavaPath(ctx, ref)
	}
	if ref != "" {
		if !filepath.IsAbs(ref) {
			ref = filepath.Join(game, ref)
		}
		path, _ := filepath.EvalSymlinks(ref)
		r, ok := javaAt(ref, scriptJavaSource(game, ref))
		if i := slices.IndexFunc(result.Runtimes, func(item javaRuntime) bool { return item.Path == path }); i >= 0 {
			r, ok = result.Runtimes[i], true
		} else if ok {
			result.Runtimes = append(result.Runtimes, r)
		}
		if ok && (result.Override || result.FixedScript || result.Selected == "" && nativeJava(r) && (result.Required == 0 || r.Major >= result.Required)) {
			result.Current = &r
		}
	}
	if result.Override || result.FixedScript {
		return result, nil
	}
	if result.Current == nil {
		result.Current = matchingJava(result.Runtimes, result.Selected, result.Required)
	}
	return result, nil
}

func (g *localGame) managedBatch() bool {
	if runtime.GOOS != "windows" || g.launchOverride || len(g.args) == 0 {
		return false
	}
	ext := strings.ToLower(filepath.Ext(g.args[0]))
	return ext == ".bat" || ext == ".cmd"
}

func (g *localGame) preflightJava(ctx context.Context) (*javaRuntime, error) {
	if !canManageJava || g.edition != "java" {
		return nil, nil
	}
	known, _, _ := g.javaEntry()
	if !known && !g.managedBatch() {
		return nil, nil
	}
	home, err := panelDataHome(g.panelHome)
	if err != nil {
		return nil, err
	}
	status, err := javaStatus(ctx, home, g)
	if err != nil {
		return nil, err
	}
	if !known && status.Required == 0 && status.Selected == "" {
		return nil, nil
	}
	return status.forStart()
}

func (status javaStatusInfo) forStart() (*javaRuntime, error) {
	if status.Current == nil || status.Current.Arch != status.NativeArch || status.Current.Major < status.Required {
		hint := "当前没有可用的 Java"
		if status.Current != nil {
			hint = fmt.Sprintf("当前为 Java %s (%s)", status.Current.Version, status.Current.Arch)
			if status.Current.Arch != status.NativeArch {
				hint += "，需要 " + status.NativeArch + " 架构"
			}
		} else if status.Selected != "" && !status.Override && !status.FixedScript {
			hint = "已选 Java 不可用"
		} else if !status.Override && !status.FixedScript && len(status.Runtimes) > 0 {
			r := status.Runtimes[0]
			hint = fmt.Sprintf("已识别 Java %s (%s)，没有匹配的运行环境", r.Version, r.Arch)
		}
		hint += "。请前往「设置 → 服务端资料 → Java」"
		switch {
		case status.Override:
			hint += "查看或下载兼容版本，并检查 launch.json 指定的 Java"
		case status.FixedScript:
			hint += "查看或下载兼容版本，并检查启动脚本固定的 Java 路径"
		default:
			hint += "选择或下载兼容版本"
		}
		if status.Required > 0 {
			return nil, invalid(fmt.Sprintf("需要 Java %d，%s", status.Required, hint))
		}
		return nil, invalid("需要 Java 运行环境，" + hint)
	}
	if status.Override || status.FixedScript {
		return nil, nil
	}
	return status.Current, nil
}

func (g *localGame) javaServerCommand(selected *javaRuntime) (*exec.Cmd, error) {
	if selected == nil {
		return serverCommand(g.args)
	}
	args := slices.Clone(g.args)
	i := 0
	if filepath.Base(args[0]) == "env" && len(args) > 1 {
		i++
	}
	if javaCommandName(filepath.Base(args[i])) {
		args[i] = selected.Path
	} else if _, ref, fixed := g.javaEntry(); ref != "" && !fixed && runtime.GOOS != "windows" {
		path, _ := filepath.EvalSymlinks(ref)
		if path != selected.Path {
			// 仅在原脚本固定了另一套 Java 时替换命令字，保留前置命令、参数和脚本的 $0。
			for j, arg := range args {
				if ext := filepath.Ext(arg); ext != ".sh" && ext != ".command" {
					continue
				}
				rel, err := filepath.Rel(g.root, arg)
				if err != nil || !filepath.IsLocal(rel) {
					return nil, errors.New("无法选择服务端启动脚本的 Java")
				}
				data, err := adapterData(g.root, rel)
				if err != nil {
					return nil, err
				}
				script := string(data)
				token, _ := scriptJava(g.root, script)
				if strings.Contains(token, "JAVA_HOME") && strings.Contains(script, "${JAVA_HOME:-") {
					break
				}
				if token == "" {
					return nil, invalid("启动脚本在另一个脚本中固定了 Java，请将该命令改用 $JAVA_HOME/bin/java")
				}
				script = shellJavaToken.ReplaceAllStringFunc(script, func(line string) string {
					match := shellJavaToken.FindStringSubmatchIndex(line)
					if match != nil && line[match[2]:match[3]] == token {
						return line[:match[2]] + "\"$MC_PANEL_JAVA\"" + line[match[3]:]
					}
					return line
				})
				prefix := slices.Clone(args[:j])
				if j == 0 {
					prefix, err = scriptInterpreter(arg)
					if err != nil {
						return nil, err
					}
				}
				args = append(append(prefix, "-c", script), args[j:]...)
				break
			}
		}
	}
	cmd, err := serverCommand(args)
	if err != nil {
		return nil, err
	}
	bin := filepath.Dir(selected.Path)
	cmd.Env = append(os.Environ(), "JAVA_HOME="+filepath.Dir(bin), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "MC_PANEL_JAVA="+selected.Path)
	return cmd, nil
}
