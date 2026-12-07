package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const canProvision = runtime.GOOS == "darwin" && runtime.GOARCH == "arm64"
const canManageJava = canProvision || runtime.GOOS == "windows" && runtime.GOARCH == "amd64" ||
	runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64")
const javaPlatforms = "Apple Silicon Mac、Windows x64 和 Linux x64/ARM64"

// 先在同一文件系统写完下载、安装和配置，最后才把完整目录交给实例管理器。
type createServer struct {
	Type, Version, Loader, Name, Parent string
	MemoryGiB, Port                     int
	EULA                                bool
}

func provisionMemory() (int, int) {
	gib := hostMemoryMiB() / 1024
	return max(1, gib/4), max(1, gib/2)
}

func (m *instanceManager) usedGamePorts() map[int]bool {
	used := map[int]bool{m.port: true}
	for _, rec := range m.store.recent() {
		props, err := (&panel{game: rec.Dir}).serverProperties()
		if err != nil {
			continue
		}
		port := 25565
		if value := props["server-port"]; value != "" {
			port, err = strconv.Atoi(value)
			if err != nil {
				continue
			}
		}
		used[port] = true
	}
	return used
}

func freeCreatePort(used map[int]bool, port int) bool {
	if used[port] || port < 1 || port > 65535 {
		return false
	}
	return availableGamePort("java", ":"+strconv.Itoa(port)) == nil
}

func suggestGamePort(used map[int]bool, start int) int {
	for port := start; port <= 65535; port++ {
		if freeCreatePort(used, port) {
			return port
		}
	}
	return 0
}

func checkCreateDestination(dir string) (os.FileInfo, error) {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, invalid("目标路径已被占用，请更换服名或存放位置")
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err = f.Readdirnames(1); err == io.EOF {
		return f.Stat()
	}
	if err != nil {
		return nil, err
	}
	return nil, invalid("服务端目录已存在且非空，请更换服名或存放位置")
}

func defaultCreateParent() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Minecraft 服务端"), nil
}

func createParent(parent string) (string, error) {
	if !filepath.IsAbs(parent) {
		return "", invalid("请填写存放位置的绝对路径")
	}
	parent = filepath.Clean(parent)
	if _, err := os.Lstat(parent); os.IsNotExist(err) {
		if suggested, e := defaultCreateParent(); e == nil && parent == suggested {
			return parent, nil
		}
	}
	return instanceDirectory(parent)
}

func (m *instanceManager) hasJava8(ctx context.Context) (bool, error) {
	rows, err := javaInventory(ctx, m.store.home, "")
	return matchingJava(rows, "", 8) != nil, err
}

const java8Unavailable = "需要 Java 8，当前系统无法自动安装"

func (m *instanceManager) checkCreate(ctx context.Context, b object, consent bool) (createServer, error) {
	var c createServer
	c.Type, c.Version, c.Loader = str(b["type"]), str(b["version"]), str(b["loader"])
	c.Port, _ = integer(b["port"])
	c.MemoryGiB, _ = integer(b["memoryGiB"])
	c.EULA, _ = b["eula"].(bool)
	if consent && !c.EULA {
		return c, invalid("请先阅读并同意 Minecraft EULA")
	}
	switch c.Type {
	case "vanilla", "paper", "fabric", "neoforge":
	default:
		return c, invalid("请选择服务端类型")
	}
	if c.Version == "" || len(c.Version) > 64 || len(c.Loader) > 64 {
		return c, invalid("请选择游戏版本")
	}
	var err error
	c.Name, err = cleanEntryText(str(b["name"]), 80, true)
	if err != nil || len(c.Name) > 255 || strings.HasPrefix(c.Name, ".") || strings.ContainsAny(c.Name, `/\:`) {
		return c, invalid("服名需为可用的文件夹名，不能以点开头或包含路径分隔符")
	}
	if c.Parent, err = createParent(str(b["parent"])); err != nil {
		return c, err
	}
	if requiredJava(c.Version) == 8 {
		available, err := m.hasJava8(ctx)
		if err != nil {
			return c, err
		}
		if !available {
			return c, invalid(java8Unavailable)
		}
	}
	if _, err = checkCreateDestination(filepath.Join(c.Parent, c.Name)); err != nil {
		return c, err
	}
	_, limit := provisionMemory()
	if c.MemoryGiB < 1 || c.MemoryGiB > limit {
		return c, invalid(fmt.Sprintf("内存须在 1–%d GiB 之间", limit))
	}
	if c.Port < 1 || c.Port > 65535 {
		return c, invalid("端口须在 1–65535 之间")
	}
	return c, m.checkPort(c.Port)
}

func (m *instanceManager) checkPort(port int) error {
	used := m.usedGamePorts()
	if freeCreatePort(used, port) {
		return nil
	}
	next := suggestGamePort(used, max(25565, port+1))
	if next == 0 {
		next = suggestGamePort(used, 25565)
	}
	if next == 0 {
		return invalid("没有可用的游戏端口")
	}
	return invalid(fmt.Sprintf("端口 %d 已被占用，可改用 %d", port, next))
}

func launchArgument(value string) string {
	if value != "" && strings.Trim(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/_.-@:=") == "" {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func (c createServer) writeConfig(dir, java string, args []string) error {
	if !c.EULA {
		return invalid("请先阅读并同意 Minecraft EULA")
	}
	home := filepath.Dir(filepath.Dir(java))
	script := "#!/bin/sh\ncd \"$(dirname \"$0\")\" || exit 1\nJAVA_HOME=${JAVA_HOME:-" + launchArgument(home) + "}\nexec \"$JAVA_HOME/bin/java\""
	if c.Type == "neoforge" {
		root, err := configRoot(dir)
		if err != nil {
			return err
		}
		defer root.Close()
		raw, err := readConfigFile(root, heapArgsName)
		if err != nil {
			return err
		}
		heap := heapConfig{1024, c.MemoryGiB * 1024}
		_, next, err := heapFile(string(raw), &heap, &heap)
		if err != nil {
			return fmt.Errorf("%s：%w", heapArgsName, err)
		}
		if err = replaceConfigFile(root, heapArgsName, raw, []byte(next), false); err != nil {
			return err
		}
	} else {
		script += fmt.Sprintf(" -Xms1G -Xmx%dG", c.MemoryGiB)
	}
	for _, arg := range args {
		script += " " + launchArgument(arg)
	}
	for _, f := range []struct {
		name, data string
		mode       os.FileMode
	}{
		{"start.sh", script + "\n", 0755},
		{"server.properties", fmt.Sprintf("server-port=%d\nmotd=%s\n", c.Port, propertyEncoded(c.Name, false, true, false)), 0644},
		{"eula.txt", "eula=true\n", 0644},
	} {
		if err := os.WriteFile(filepath.Join(dir, f.name), []byte(f.data), f.mode); err != nil {
			return err
		}
	}
	return nil
}

func (c createServer) stage(build func(string) error, publish func(string) error) (result error) {
	if suggested, err := defaultCreateParent(); err == nil && c.Parent == suggested {
		if err = os.Mkdir(c.Parent, 0755); err != nil && !os.IsExist(err) {
			return err
		}
	}
	parent, err := instanceDirectory(c.Parent)
	if err != nil {
		return err
	}
	c.Parent = parent
	dest := filepath.Join(c.Parent, c.Name)
	previous, err := checkCreateDestination(dest)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(c.Parent, ".mc-panel-create-")
	if err != nil {
		return err
	}
	// Windows 的路径 Stat 可能在 SameFile 时才取文件 ID，必须在暂存目录改名前通过句柄取得。
	stage, err := os.Open(dir)
	if err != nil {
		return err
	}
	info, err := stage.Stat()
	err = errors.Join(err, stage.Close())
	if err != nil {
		return err
	}
	defer func() {
		if sameDir(dir, info) {
			result = errors.Join(result, os.RemoveAll(dir))
		}
	}()
	if err = build(dir); err != nil {
		return err
	}
	current, err := checkCreateDestination(dest)
	if err != nil {
		return err
	}
	if (current == nil) != (previous == nil) || current != nil && !os.SameFile(current, previous) {
		return invalid("目标目录已变化，请重新选择位置")
	}
	if previous != nil {
		if err = os.Remove(dest); err != nil {
			return err
		}
		defer func() {
			if result != nil {
				if _, e := os.Lstat(dest); os.IsNotExist(e) {
					result = errors.Join(result, os.Mkdir(dest, previous.Mode().Perm()))
				}
			}
		}()
	}
	if err = os.Rename(dir, dest); err != nil {
		return err
	}
	if err = publish(dest); err != nil {
		if sameDir(dest, info) {
			return errors.Join(err, os.RemoveAll(dest))
		}
		return err
	}
	return nil
}

func (m *instanceManager) create(ctx context.Context, c createServer, j *provisionJob) error {
	recorded := false
	defer func() {
		if recorded {
			if err := os.Remove(m.stageRecordPath()); err != nil && !os.IsNotExist(err) {
				log.Printf("未能清理创建记录：%v", err)
			}
		}
	}()
	build := func(dir string) error {
		if err := m.recordStage(dir, j.snapshot().ID); err != nil {
			return err
		}
		recorded = true
		release, err := m.resolveServerRelease(ctx, c.Type, c.Version, c.Loader)
		if err != nil {
			return err
		}
		if err = release.download(ctx, dir, filepath.Join(m.store.home, "downloads"), j.progress); err != nil {
			return err
		}
		j.step("java")
		major := max(requiredJava(c.Version), release.JavaMajor)
		java, err := chooseJava(ctx, m.store.home, "", major)
		if err != nil {
			java, err = installJava(ctx, m.store.home, major, j.progress)
			if err != nil {
				return err
			}
		}
		j.step("install")
		args, err := release.install(ctx, dir, java.Path, io.Discard)
		if err != nil {
			return err
		}
		j.step("config")
		if err = ctx.Err(); err != nil {
			return err
		}
		return c.writeConfig(dir, java.Path, args)
	}
	return c.stage(build, func(dest string) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := m.checkPort(c.Port); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(dest, createMarker)); err != nil {
			return err
		}
		p, err := m.inspectDir(dest)
		if err != nil {
			return err
		}
		p.Name, p.Entry = c.Name, "start.sh"
		if err = m.activate(p, true); err != nil {
			return err
		}
		j.committed(dest)
		return nil
	})
}
