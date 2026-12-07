package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func catalogJarEntry(jar *zip.ReadCloser, name string) ([]byte, error) {
	for _, f := range jar.File {
		if f.Name == name {
			return addonZipBytes(f, 65536)
		}
	}
	return nil, fs.ErrNotExist
}

// Paperclip 在下载上下文中指定缓存名和原版 SHA-256。文件本身仍取自 Mojang 清单。
func paperVanillaCache(path string) (name, sha256 string, err error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return "", "", err
	}
	defer z.Close()
	data, err := catalogJarEntry(z, "META-INF/download-context")
	if errors.Is(err, fs.ErrNotExist) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	parts := strings.Split(strings.TrimSpace(string(data)), "\t")
	if len(parts) != 3 || !validCatalogHash(parts[0], 32) || !filepath.IsLocal(parts[2]) || strings.ContainsAny(parts[2], "/\\:\x00") || !strings.HasSuffix(parts[2], ".jar") {
		return "", "", errors.New("Paperclip 原版服务端下载信息无效")
	}
	return filepath.Join("cache", parts[2]), parts[0], nil
}

func downloadServerArtifact(ctx context.Context, cacheRoot, dest string, file officialFile, report func(downloadProgress)) error {
	if err := os.MkdirAll(cacheRoot, 0700); err != nil {
		return err
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(file.URL)))
	path := filepath.Join(cacheRoot, key)
	lock, err := lockOfficialArtifact(ctx, path+".lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	return downloadOfficialParts(ctx, dest, path+".parts", file, report)
}

func (r serverRelease) download(ctx context.Context, dir, cacheRoot string, report func(downloadProgress)) error {
	var completed int64
	fetch := func(name string, file officialFile, remaining int64) error {
		var progress func(downloadProgress)
		if report != nil {
			progress = func(p downloadProgress) {
				p.Downloaded += completed
				if p.Total > 0 {
					p.Total += completed + remaining
				}
				report(p)
			}
		}
		return downloadServerArtifact(ctx, cacheRoot, filepath.Join(dir, name), file, progress)
	}
	remaining := r.vanilla.Size
	if r.Engine == "vanilla" {
		remaining = 0
	}
	if err := fetch(r.jar, r.file, remaining); err != nil {
		return fmt.Errorf("下载 %s：%w", r.jar, err)
	}
	var name string
	switch r.Engine {
	case "fabric":
		name = filepath.Join(".fabric", "server", r.Game+"-server.jar")
	case "paper":
		var err error
		name, r.vanilla.SHA256, err = paperVanillaCache(filepath.Join(dir, r.jar))
		if err != nil {
			return wrap("读取 Paperclip 缓存要求", err)
		}
	case "neoforge":
		name = filepath.Join("libraries", "net", "minecraft", "server", r.Game, "server-"+r.Game+".jar")
	}
	if report != nil {
		st, err := os.Stat(filepath.Join(dir, r.jar))
		if err != nil {
			return err
		}
		completed = st.Size()
		if name == "" {
			report(downloadProgress{Downloaded: completed, Total: completed})
		}
	}
	if name != "" {
		if err := fetch(name, r.vanilla, 0); err != nil {
			return fmt.Errorf("下载 Minecraft %s 原版服务端：%w", r.Game, err)
		}
	}
	return nil
}

// 安装器还会输出依赖下载和补丁错误。上层即使未保留日志，仍可显示最后一段原文。
type installerTail []byte

func (t *installerTail) Write(p []byte) (int, error) {
	const limit = 4096
	*t = append(*t, p...)
	if len(*t) > limit {
		*t = (*t)[len(*t)-limit:]
	}
	return len(p), nil
}

func (r serverRelease) install(ctx context.Context, dir, javaPath string, log io.Writer) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	jar := filepath.Join(dir, r.jar)
	if r.Engine == "fabric" {
		// Fabric Meta 动态启动 JAR 没有官方散列，核对其中声明的入口、游戏和加载器版本。
		z, err := zip.OpenReader(jar)
		if err != nil {
			return nil, wrap("打开 Fabric 启动 JAR", err)
		}
		defer z.Close()
		data, err := catalogJarEntry(z, "install.properties")
		if err != nil {
			return nil, wrap("读取 Fabric 启动 JAR", err)
		}
		p := parsePropertyFile(data).values
		if jarMainClass(&z.Reader) != "net.fabricmc.installer.ServerLauncher" || p["game-version"] != r.Game || p["fabric-loader-version"] != r.Loader {
			return nil, errors.New("Fabric 启动 JAR 声明与所选游戏或加载器不符")
		}
	}
	if r.Engine != "neoforge" {
		return []string{"-jar", r.jar, "nogui"}, nil
	}
	if !filepath.IsAbs(javaPath) {
		return nil, errors.New("NeoForge 安装器需要已选择的 Java 绝对路径")
	}
	cmd := exec.CommandContext(ctx, javaPath, "-Djava.awt.headless=true", "-jar", r.jar, "--installServer")
	cmd.Dir = dir
	bin := filepath.Dir(javaPath)
	cmd.Env = append(os.Environ(), "JAVA_HOME="+filepath.Dir(bin), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.WaitDelay = 3 * time.Second
	var tail installerTail
	cmd.Stdout = &tail
	if log != nil {
		cmd.Stdout = io.MultiWriter(log, &tail)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("NeoForge 安装器执行失败：%w\n%s", err, strings.TrimSpace(string(tail)))
	}
	argFile := "unix_args.txt"
	if runtime.GOOS == "windows" {
		argFile = "win_args.txt"
	}
	argFile = "libraries/net/neoforged/neoforge/" + r.Loader + "/" + argFile
	for _, name := range []string{"user_jvm_args.txt", argFile} {
		st, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || !st.Mode().IsRegular() || name == argFile && st.Size() == 0 {
			return nil, fmt.Errorf("NeoForge 安装器未生成 %s\n%s", name, strings.TrimSpace(string(tail)))
		}
	}
	return []string{"@user_jvm_args.txt", "@" + argFile, "nogui"}, nil
}
