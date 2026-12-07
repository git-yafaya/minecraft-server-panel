package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

type temurinTarget struct{ os, arch, nativeArch, executable, extension string }

func hostTemurin() temurinTarget {
	return temurinFor(runtime.GOOS, runtime.GOARCH)
}

func temurinFor(goos, goarch string) temurinTarget {
	p := temurinTarget{os: goos, executable: "java", extension: ".tar.gz"}
	switch goos {
	case "darwin":
		p.os = "mac"
	case "windows":
		p.executable, p.extension = "java.exe", ".zip"
	}
	switch goarch {
	case "amd64":
		p.arch, p.nativeArch = "x64", "x86_64"
	case "arm64":
		p.arch, p.nativeArch = "aarch64", "arm64"
	}
	return p
}

// 仅在本次新建的暂存目录中展开。先写普通文件，最后处理链接及只读目录权限。
func extractJava(ctx context.Context, archive, dest string) error {
	if filepath.Ext(archive) == ".zip" {
		return extractJavaZip(ctx, archive, dest)
	}
	source, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer source.Close()
	gz, err := gzip.NewReader(source)
	if err != nil {
		return err
	}
	defer gz.Close()
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(gz)
	type tarLink struct {
		name, target string
		hard         bool
	}
	var links []tarLink
	type dirMode struct {
		name string
		mode fs.FileMode
	}
	var dirs []dirMode
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		if (name == "." || name == "") && h.Typeflag == tar.TypeDir {
			continue
		}
		if !fs.ValidPath(name) || strings.ContainsAny(name, `\:`) {
			return errors.New("Java 压缩包含越界路径")
		}
		local := filepath.FromSlash(name)
		if err := root.MkdirAll(filepath.Dir(local), 0700); err != nil {
			return err
		}
		mode := h.FileInfo().Mode().Perm()
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(local, 0700); err != nil {
				return err
			}
			dirs = append(dirs, dirMode{local, mode})
		case tar.TypeReg, tar.TypeRegA:
			f, err := root.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, tr)
			if err == nil {
				err = f.Chmod(mode)
			}
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		case tar.TypeSymlink, tar.TypeLink:
			target := h.Linkname
			if target == "" || path.IsAbs(target) || strings.ContainsAny(target, `\:`) {
				return errors.New("Java 压缩包含越界链接")
			}
			resolved := path.Clean(target)
			if h.Typeflag == tar.TypeSymlink {
				resolved = path.Join(path.Dir(name), target)
			}
			if !fs.ValidPath(resolved) {
				return errors.New("Java 压缩包含越界链接")
			}
			links = append(links, tarLink{local, filepath.FromSlash(target), h.Typeflag == tar.TypeLink})
		default:
			return fmt.Errorf("Java 压缩包条目类型不受支持：%s", name)
		}
	}
	// os.Root 同样核对多级链接的真实目标，拒绝靠组合相对链接越过根目录。
	for _, l := range links {
		if l.hard {
			if err := root.Link(l.target, l.name); err != nil {
				return err
			}
		} else if err := root.Symlink(l.target, l.name); err != nil {
			return err
		}
	}
	for _, l := range links {
		if _, err := root.Stat(l.name); err != nil {
			return fmt.Errorf("Java 压缩包链接无效 %s：%w", l.name, err)
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := root.Chmod(dirs[i].name, dirs[i].mode); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func extractJavaZip(ctx context.Context, archive, dest string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	left, err := availableBytes(dest)
	if err != nil {
		return err
	}
	for _, entry := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := strings.TrimSuffix(entry.Name, "/")
		local, err := filepath.Localize(name)
		if err != nil || name == "." || strings.ContainsAny(name, "\\\x00:") {
			return errors.New("Java 压缩包含越界路径")
		}
		for part := range strings.SplitSeq(name, "/") {
			if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
				return errors.New("Java 压缩包含无效的 Windows 文件名")
			}
		}
		mode := entry.Mode()
		switch {
		case mode.Type() == fs.ModeDir:
			err = root.MkdirAll(local, 0700)
		case mode.IsRegular():
			if entry.UncompressedSize64 > left {
				return errors.New("解压 Java 的可用磁盘空间不足")
			}
			left -= entry.UncompressedSize64
			err = extractJavaZipFile(root, local, entry)
		default:
			return fmt.Errorf("Java ZIP 中应为普通文件或目录：%s", name)
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func extractJavaZipFile(root *os.Root, name string, entry *zip.File) error {
	if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	src, err := entry.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, src)
	return errors.Join(err, f.Close())
}

func (platform temurinTarget) javaPackage(ctx context.Context, major int, kind string) (officialFile, error) {
	var file officialFile
	if major != 8 && major != 17 && major != 21 && major != 25 {
		return file, invalid("可下载的 Java 主版本为 8、17、21、25")
	}
	api := fmt.Sprintf("https://api.adoptium.net/v3/assets/latest/%d/hotspot?architecture=%s&image_type=%s&os=%s&vendor=eclipse", major, platform.arch, kind, platform.os)
	resp, err := officialRequest(ctx, http.MethodGet, api, nil)
	if err != nil {
		return file, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return file, nil
	}
	if resp.StatusCode != http.StatusOK {
		return file, fmt.Errorf("Adoptium 返回 HTTP %d", resp.StatusCode)
	}
	var assets []struct {
		Binary struct {
			Architecture string
			OS           string
			ImageType    string `json:"image_type"`
			Package      struct {
				Checksum, Link string
				Size           int64
			}
		}
		Version struct{ Major int }
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&assets); err != nil {
		return file, err
	}
	for _, asset := range assets {
		b := asset.Binary
		p := b.Package
		repo := fmt.Sprintf("https://github.com/adoptium/temurin%d-binaries/releases/download/", major)
		name := path.Base(p.Link)
		if b.Architecture == platform.arch && b.OS == platform.os && b.ImageType == kind && asset.Version.Major == major &&
			strings.HasPrefix(p.Link, repo) && strings.Contains(name, "-"+kind+"_"+platform.arch+"_"+platform.os+"_") && strings.HasSuffix(name, platform.extension) &&
			p.Size > 0 && len(p.Checksum) == 64 {
			return officialFile{URL: p.Link, SHA256: p.Checksum, Size: p.Size}, nil
		}
	}
	return file, nil
}

func installJava(ctx context.Context, home string, major int, report func(downloadProgress)) (javaRuntime, error) {
	if !canManageJava {
		return javaRuntime{}, invalid("自动下载 Java 目前支持 " + javaPlatforms)
	}
	return hostTemurin().install(ctx, home, major, report)
}

func (platform temurinTarget) install(ctx context.Context, home string, major int, report func(downloadProgress)) (javaRuntime, error) {
	var zero javaRuntime
	dir := filepath.Join(home, "runtimes")
	name := fmt.Sprintf("java-%d", major)
	target := filepath.Join(dir, name)
	cache := filepath.Join(dir, ".downloads")
	if err := os.MkdirAll(cache, 0700); err != nil {
		return zero, err
	}
	lock, err := lockOfficialArtifact(ctx, filepath.Join(cache, name+".lock"))
	if err != nil {
		return zero, err
	}
	defer lock.Close()
	archive := filepath.Join(cache, name+platform.extension)
	stage := filepath.Join(cache, name+".extract")
	defer func() {
		if errors.Is(context.Cause(ctx), errDownloadCanceled) {
			os.RemoveAll(archive + ".parts")
			os.Remove(archive)
			os.RemoveAll(stage)
		}
	}()
	if item, ok := platform.installedJava(target); ok && item.Major == major && item.Arch == platform.nativeArch {
		return item, nil
	}
	if _, err := os.Lstat(target); err == nil {
		return zero, fmt.Errorf("面板内的 Java %d 安装不完整，请将 %s 移至其他位置后重新下载", major, target)
	} else if !os.IsNotExist(err) {
		return zero, err
	}
	file, err := platform.javaPackage(ctx, major, "jre")
	if err != nil {
		return zero, err
	}
	if file.URL == "" && platform.os == "windows" {
		file, err = platform.javaPackage(ctx, major, "jdk")
		if err != nil {
			return zero, err
		}
	}
	if file.URL == "" {
		label := "Linux " + platform.arch
		switch platform.os {
		case "mac":
			label = "macOS ARM64"
		case "windows":
			label = "Windows x64"
		}
		return zero, invalid(fmt.Sprintf("Adoptium 暂未发布 %s 的 Java %d，可选择本机已安装的兼容运行环境", label, major))
	}
	if err := downloadOfficial(ctx, archive, file, report); err != nil {
		return zero, err
	}
	defer os.Remove(archive)
	if err := os.RemoveAll(stage); err != nil {
		return zero, err
	}
	if err := os.Mkdir(stage, 0700); err != nil {
		return zero, err
	}
	defer os.RemoveAll(stage)
	if err := extractJava(ctx, archive, stage); err != nil {
		return zero, err
	}
	item, ok := platform.installedJava(stage)
	if !ok || item.Major != major || item.Arch != platform.nativeArch {
		return zero, errors.New("解压后的 Java 版本或架构不匹配")
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if err := os.Rename(stage, target); err != nil {
		return zero, fmt.Errorf("保存 Java 运行环境：%w", err)
	}
	item, ok = platform.installedJava(target)
	if !ok {
		return zero, errors.New("无法读取已安装的 Java 运行环境")
	}
	return item, nil
}

func (platform temurinTarget) installedJava(dir string) (javaRuntime, bool) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			if platform.os == "mac" {
				if item, ok := platform.javaAt(filepath.Join(dir, e.Name(), "Contents", "Home", "bin", "java"), "面板下载"); ok {
					return item, true
				}
			}
			if item, ok := platform.javaAt(filepath.Join(dir, e.Name(), "bin", platform.executable), "面板下载"); ok {
				return item, true
			}
		}
	}
	if platform.os == "mac" {
		return platform.javaAt(filepath.Join(dir, "Contents", "Home", "bin", "java"), "面板下载")
	}
	return platform.javaAt(filepath.Join(dir, "bin", platform.executable), "面板下载")
}
