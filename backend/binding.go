package main

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type launchConfig struct {
	Edition     string   `json:"edition"`
	Command     []string `json:"command"`
	StopCommand string   `json:"stopCommand"`
}

func bindGame(root string) (*localGame, error) { return bindGameConfig(root, "") }

func bindGameConfig(root, override string) (*localGame, error) {
	selected := ""
	if override == "" {
		saved, err := savedInstance(root)
		if err != nil {
			return nil, err
		}
		if saved != nil {
			root, err = instanceDirectory(root)
			if err != nil {
				return nil, err
			}
			var ok bool
			if selected, ok = relativeEntry(saved.Entry); !ok {
				return nil, invalid("已保存的启动入口需要是服务端目录内的相对路径")
			}
			override = saved.LaunchConfig
		}
	}
	return bindSelected(root, override, selected)
}

func readLaunchConfig(root, override string) (launchConfig, error) {
	path := override
	if path == "" {
		path = filepath.Join(root, ".mc-panel", "launch.json")
	}
	var c launchConfig
	f, err := os.Open(path)
	if os.IsNotExist(err) && override == "" {
		return c, nil
	}
	if err != nil {
		return c, fmt.Errorf("读取启动配置：%w", err)
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > 65536 {
		return c, fmt.Errorf("启动配置需要是 64 KiB 以内的普通文件：%s", path)
	}
	decoder := json.NewDecoder(io.LimitReader(f, 65537))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&c); err != nil {
		return c, fmt.Errorf("启动配置 %s：%w", path, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return c, errors.New("启动配置只允许一个 JSON 对象")
	}
	return c, nil
}

func bindSelected(root, override, selected string) (*localGame, error) {
	props, err := (&panel{game: root}).serverProperties()
	if err != nil {
		return nil, err
	}
	ordinary := selected != "" && selected != configuredLaunchEntry
	if ordinary {
		override = ""
	}
	c, err := readLaunchConfig(root, override)
	if err != nil {
		return nil, err
	}
	if ordinary {
		if !validInstanceEntry(root, selected) {
			return nil, invalid("启动入口需要是服务端目录内已有的本机脚本、服务端 JAR 或可执行程序")
		}
		// 自定义参数只属于原有命令；选择其他文件按该文件的启动方式执行。
		if c.Command != nil {
			c = launchConfig{}
		}
	} else if selected == configuredLaunchEntry && c.Command == nil && override == "" {
		return nil, invalid("所选的自定义启动配置已变化，请重新确认入口")
	}

	if c.Edition != "" && c.Edition != "java" && c.Edition != "bedrock" && c.Edition != "custom" {
		return nil, errors.New("启动配置 edition 需为 java、bedrock 或 custom")
	}
	var args []string
	var entry string
	if ordinary {
		entry = selected
		args, err = entryArgs(root, filepath.Join(root, filepath.FromSlash(selected)), nil, true)
	} else if c.Command == nil {
		args, entry, err = discoverLaunch(root, c.Edition)
	} else if len(c.Command) == 0 || c.Command[0] == "" {
		return nil, errors.New("启动配置 command 需为含程序及参数的非空字符串数组")
	} else {
		for _, arg := range c.Command {
			if strings.ContainsRune(arg, 0) {
				return nil, errors.New("启动参数含无效字符")
			}
		}
		entry = c.Command[0]
		args = append([]string(nil), c.Command...)
		path := entry
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		if st, statErr := os.Stat(path); statErr == nil && st.Mode().IsRegular() {
			args, err = entryArgs(root, path, c.Command[1:], false)
		} else if filepath.IsAbs(entry) || strings.ContainsAny(entry, `/\`) {
			return nil, fmt.Errorf("找不到启动程序：%s", entry)
		}
	}
	if err != nil {
		return nil, err
	}
	jar := ""
	for i, arg := range args {
		if arg == "-jar" && i+1 < len(args) {
			jar = args[i+1]
			if !filepath.IsAbs(jar) {
				jar = filepath.Join(root, jar)
			}
			break
		}
	}
	engine := jarEngine(jar)
	if engine == "" && jar == "" {
		if exists(filepath.Join(root, "velocity.toml")) {
			engine = "Velocity"
		} else if exists(filepath.Join(root, "nukkit.yml")) {
			engine = "Nukkit"
		}
	}
	proxy := engine == "Velocity" || engine == "BungeeCord"
	g := &localGame{software: engine, root: root, configPath: override, args: args, launchOverride: c.Command != nil}
	javaFiles := (c.Edition == "" || c.Edition == "java") && g.hasJavaServerFiles()
	if c.Edition == "" {
		switch {
		case proxy:
			c.Edition = "custom"
		case engine == "Nukkit" || isBedrockBinary(entry) || props["server-name"] != "" && props["tick-distance"] != "":
			c.Edition = "bedrock"
		case (c.Command == nil && !ordinary) || jar != "" || javaFiles:
			c.Edition = "java"
		default:
			c.Edition = "custom"
		}
	}
	if c.StopCommand == "" {
		switch engine {
		case "Velocity":
			c.StopCommand = "shutdown"
		case "BungeeCord":
			c.StopCommand = "end"
		default:
			c.StopCommand = "stop"
		}
	}
	c.StopCommand, err = consoleCommand(object{"action": "command", "command": c.StopCommand})
	if err != nil {
		return nil, fmt.Errorf("stopCommand：%w", err)
	}
	if jar != "" && c.Command == nil && c.Edition != "java" && len(args) > 0 && args[len(args)-1] == "nogui" {
		g.args = args[:len(args)-1]
	}
	if jar != "" {
		entry = filepath.Base(jar)
	}
	label := filepath.Base(entry)
	if ordinary {
		label = selected
	}
	g.edition, g.entry, g.stopCommand = c.Edition, label, c.StopCommand
	g.query = c.Edition == "java" && javaFiles && !strings.EqualFold(props["enable-status"], "false")
	if c.Edition == "custom" {
		if engine == "Velocity" {
			addr, err := velocityAddress(root)
			if err != nil {
				return nil, err
			}
			g.address, g.query = addr, addr != ""
		}
		return g, nil
	}
	g.address, err = configuredGameAddress(props, c.Edition)
	if err != nil {
		return nil, err
	}
	return g, nil
}

func (g *localGame) hasJavaServerFiles() bool {
	if exists(filepath.Join(g.root, "server.properties")) {
		return true
	}
	// 首次启动前没有属性文件，按用户选中的脚本或 JAR 判断能否使用 Java 默认状态协议。
	b := (&panel{game: g.root, control: g}).launchBuild()
	return b.loader != "" || b.vanilla
}

func configuredGameAddress(props map[string]string, edition string) (string, error) {
	port := 25565
	if edition == "bedrock" {
		port = 19132
	}
	if value, ok := props["server-port"]; ok {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 65535 {
			return "", errors.New("server.properties 中的 server-port 须为 1–65535")
		}
		port = n
	}
	host := props["server-ip"]
	switch host {
	case "", "0.0.0.0", "localhost":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	default:
		ip := net.ParseIP(host)
		if ip == nil || !localGameIP(ip) {
			return "", errors.New("server-ip 需要留空或指定本机 IP")
		}
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}

func localGameIP(ip net.IP) bool {
	if ip.IsLoopback() {
		return true
	}
	addrs, err := net.InterfaceAddrs()
	if err == nil {
		for _, addr := range addrs {
			if local, ok := addr.(*net.IPNet); ok && ip.Equal(local.IP) {
				return true
			}
		}
	}
	return false
}

func isBedrockBinary(name string) bool {
	return strings.EqualFold(strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".exe"), "bedrock_server")
}

func discoverLaunch(root, edition string) ([]string, string, error) {
	names := []string{"run.sh", "start.sh", "startserver.sh", "start-server.sh", "server.jar", "bedrock_server"}
	if runtime.GOOS == "darwin" {
		names = append([]string{"启动服务器.command"}, names...)
	}
	if runtime.GOOS == "windows" {
		names = []string{"run.bat", "run.cmd", "start.bat", "start.cmd", "startserver.bat", "start-server.bat", "server.jar", "bedrock_server.exe"}
	}
	if edition == "bedrock" {
		if runtime.GOOS == "windows" {
			names = []string{"bedrock_server.exe"}
		} else {
			names = []string{"bedrock_server"}
		}
	}
	for _, name := range names {
		if edition == "java" && isBedrockBinary(name) {
			continue
		}
		path := filepath.Join(root, name)
		st, err := os.Stat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		if !st.Mode().IsRegular() {
			return nil, "", fmt.Errorf("%s 需要是普通文件", name)
		}
		args, err := entryArgs(root, path, nil, true)
		return args, name, err
	}
	if edition != "bedrock" {
		files, err := os.ReadDir(root)
		if err != nil {
			return nil, "", err
		}
		var jars []string
		for _, f := range files {
			name := strings.ToLower(f.Name())
			if !f.IsDir() && strings.HasSuffix(name, ".jar") && !strings.Contains(name, "installer") && !strings.HasSuffix(name, "-sources.jar") && !strings.HasSuffix(name, "-javadoc.jar") {
				jars = append(jars, f.Name())
			}
		}
		if len(jars) == 1 {
			args, err := entryArgs(root, filepath.Join(root, jars[0]), nil, true)
			return args, jars[0], err
		}
		if len(jars) > 1 {
			return nil, "", errors.New("有多个候选 JAR，请在 .mc-panel/launch.json 的 command 指定要运行的文件")
		}
	}
	return nil, "", errors.New("未找到启动入口。请选择服务端根目录，或在 .mc-panel/launch.json 的 command 指定前台程序和参数")
}

func entryArgs(root, path string, supplied []string, auto bool) ([]string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("启动入口需要是普通文件")
	}
	ext := strings.ToLower(filepath.Ext(path))
	args := []string{path}
	switch ext {
	case ".jar":
		args = []string{"java"}
		if runtime.GOOS != "windows" {
			args = []string{"/usr/bin/env", "java"}
		}
		if st, err := os.Stat(filepath.Join(root, "user_jvm_args.txt")); err == nil && st.Mode().IsRegular() {
			args = append(args, "@user_jvm_args.txt")
		}
		args = append(args, "-jar", path)
		if auto {
			args = append(args, "nogui")
		}
	case ".bat", ".cmd":
		if runtime.GOOS != "windows" {
			return nil, errors.New("此批处理需要 Windows，请指定本平台可运行的启动入口")
		}
		if auto && strings.EqualFold(filepath.Base(path), "run.bat") {
			args = append(args, "nogui")
		}
	case ".sh", ".command":
		if runtime.GOOS == "windows" {
			return nil, errors.New("请在 command 中明确指定可用的 shell 及脚本")
		}
		if st.Mode()&0111 == 0 {
			interpreter, err := scriptInterpreter(path)
			if err != nil {
				return nil, err
			}
			args = append(interpreter, path)
		}
		if auto && filepath.Base(path) == "run.sh" {
			args = append(args, "nogui")
		}
	default:
		if runtime.GOOS != "windows" && st.Mode()&0111 == 0 {
			return nil, fmt.Errorf("启动程序没有执行权限：%s", path)
		}
	}
	return append(args, supplied...), nil
}

// 缺少执行位时按 shebang 启动；没有声明的旧脚本沿用 Bash，精简主机回退到 sh。
func scriptInterpreter(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	line, err := bufio.NewReader(io.LimitReader(f, 512)).ReadString('\n')
	if err != nil && err != io.EOF {
		return nil, err
	}
	if declaration, ok := strings.CutPrefix(line, "#!"); ok {
		declaration = strings.TrimSpace(declaration)
		parts := strings.Fields(declaration)
		if len(parts) > 0 && filepath.IsAbs(parts[0]) {
			// 内核将解释器以后的内容作为一个可选参数传递，例如 env 的 -S 参数。
			if arg := strings.TrimSpace(declaration[len(parts[0]):]); arg != "" {
				return []string{parts[0], arg}, nil
			}
			return parts[:1], nil
		}
	}
	if exists("/bin/bash") {
		return []string{"/bin/bash"}, nil
	}
	return []string{"/bin/sh"}, nil
}

func jarEngine(path string) string {
	if path == "" {
		return ""
	}
	match := func(name string) string {
		name = strings.ToLower(name)
		switch {
		case strings.HasPrefix(name, "com.velocitypowered.") || strings.HasPrefix(name, "velocity-") || name == "velocity.jar":
			return "Velocity"
		case strings.HasPrefix(name, "net.md_5.bungee.") || strings.HasPrefix(name, "io.github.waterfallmc.") || strings.HasPrefix(name, "bungeecord") || strings.HasPrefix(name, "waterfall"):
			return "BungeeCord"
		case strings.HasPrefix(name, "cn.nukkit.") || strings.HasPrefix(name, "org.powernukkit") || strings.HasPrefix(name, "nukkit") || strings.HasPrefix(name, "powernukkit"):
			return "Nukkit"
		}
		return ""
	}
	if engine := match(filepath.Base(path)); engine != "" {
		return engine
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		return ""
	}
	defer z.Close()
	main := jarMainClass(&z.Reader)
	switch main {
	case "io.papermc.paperclip.Main", "io.papermc.paperclip.Paperclip", "com.destroystokyo.paperclip.Paperclip":
		return "Paper"
	}
	return match(main)
}

func jarMainClass(z *zip.Reader) string {
	f, err := z.Open("META-INF/MANIFEST.MF")
	if err != nil {
		return ""
	}
	defer f.Close()
	scan := bufio.NewScanner(io.LimitReader(f, 65536))
	for scan.Scan() {
		key, value, ok := strings.Cut(scan.Text(), ":")
		if ok && strings.EqualFold(key, "Main-Class") {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
func velocityAddress(root string) (string, error) {
	f, err := os.Open(filepath.Join(root, "velocity.toml"))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	scan := bufio.NewScanner(io.LimitReader(f, 1<<20))
	for scan.Scan() {
		k, v, _ := strings.Cut(scan.Text(), "=")
		if strings.TrimSpace(k) != "bind" {
			continue
		}
		value, _, _ := strings.Cut(v, "#")
		host, port, err := net.SplitHostPort(strings.Trim(strings.TrimSpace(value), "'\""))
		if err != nil {
			return "", errors.New("velocity.toml 的 bind 地址无效")
		}
		n, err := strconv.ParseUint(port, 10, 16)
		if n == 0 || err != nil {
			return "", errors.New("velocity.toml 的 bind 端口无效")
		}
		switch host {
		case "", "0.0.0.0", "localhost":
			host = "127.0.0.1"
		case "::":
			host = "::1"
		default:
			if !localGameIP(net.ParseIP(host)) {
				return "", errors.New("velocity.toml 的 bind 需为本机地址")
			}
		}
		return net.JoinHostPort(host, port), nil
	}
	return "", scan.Err()
}
