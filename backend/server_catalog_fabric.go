package main

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type fabricLibrary struct {
	Name, SHA1, SHA256 string
	Size               int64
	rel                string
}

type fabricProfile struct {
	ID, InheritsFrom, MainClass string
	Libraries                   []fabricLibrary
	loader                      string
}

var fabricCoordinatePart = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]*$`)

func readFabricProfile(ctx context.Context, game, loader string) (fabricProfile, error) {
	var p fabricProfile
	if err := catalogJSON(ctx, fabricCatalog+"/loader/"+game+"/"+loader+"/server/json", &p); err != nil {
		return p, err
	}
	if p.InheritsFrom != game || p.ID != "fabric-loader-"+loader+"-"+game ||
		(p.MainClass != "net.fabricmc.loader.impl.launch.knot.KnotServer" && p.MainClass != "net.fabricmc.loader.launch.knot.KnotServer") {
		return p, errors.New("Fabric 官方启动配置与所选版本不符")
	}
	seen := map[string]bool{}
	for i := range p.Libraries {
		lib := &p.Libraries[i]
		parts := strings.Split(lib.Name, ":")
		if len(parts) != 3 || !fabricCoordinatePart.MatchString(parts[0]) || !fabricCoordinatePart.MatchString(parts[1]) ||
			!fabricCoordinatePart.MatchString(parts[2]) || strings.Contains(parts[0], "..") || strings.HasSuffix(parts[0], ".") {
			return p, errors.New("Fabric 官方库坐标无效")
		}
		lib.rel = strings.ReplaceAll(parts[0], ".", "/") + "/" + parts[1] + "/" + parts[2] + "/" + parts[1] + "-" + parts[2] + ".jar"
		if seen[lib.rel] || lib.Size < 0 || lib.SHA1 != "" && !validCatalogHash(lib.SHA1, sha1.Size) || lib.SHA256 != "" && !validCatalogHash(lib.SHA256, sha256.Size) {
			return p, errors.New("Fabric 官方库重复或校验信息无效")
		}
		seen[lib.rel] = true
		if lib.Name == "net.fabricmc:fabric-loader:"+loader {
			p.loader = lib.rel
		}
	}
	if p.loader == "" {
		return p, errors.New("Fabric 官方配置缺少所选加载器")
	}
	return p, nil
}

// 既有已接入服的 0.20.1 样本经 keytool 验签，并核对已签清单中的全部 809 个数据文件。
// 该指纹来自本机受信样本；Fabric Meta 没有公布加载器摘要。
const localFabric0201 = "d0c5a082e07410aaff9de7ab196aa6b4236002870f9ba3ad5c1260fcce5110ad"

func (lib fabricLibrary) publishedByNeoMaven() bool {
	if lib.SHA1 == "" && lib.SHA256 == "" {
		return false
	}
	group, name, _ := strings.Cut(lib.Name, ":")
	artifact, _, _ := strings.Cut(name, ":")
	return group == "org.ow2.asm" && (artifact == "asm" || strings.HasPrefix(artifact, "asm-")) ||
		group == "net.fabricmc" && artifact == "sponge-mixin"
}

func (lib fabricLibrary) copyFrom(rootPath, dst string, registered bool) error {
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return err
	}
	defer root.Close()
	if registered {
		st, _ := root.Stat(".fabric/server")
		props, _ := root.Stat("fabric-server-launcher.properties")
		if (st == nil || !st.IsDir()) && (props == nil || !props.Mode().IsRegular()) {
			return os.ErrNotExist
		}
	}
	name := filepath.Join("libraries", filepath.FromSlash(lib.rel))
	st, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > 64<<20 || lib.Size != 0 && st.Size() != lib.Size {
		return errors.New("库文件类型或大小不符")
	}
	in, err := root.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return errors.New("读取时库文件已变化")
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	h1, h256 := sha1.New(), sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h1, h256), io.LimitReader(in, st.Size()+1))
	err = errors.Join(err, out.Close())
	if err == nil && (n != st.Size() || lib.SHA1 != "" && !strings.EqualFold(lib.SHA1, fmt.Sprintf("%x", h1.Sum(nil))) ||
		lib.SHA256 != "" && !strings.EqualFold(lib.SHA256, fmt.Sprintf("%x", h256.Sum(nil)))) {
		err = errors.New("库文件内容与受信摘要不符")
	}
	if err != nil {
		return errors.Join(err, os.Remove(dst))
	}
	return nil
}

func (r serverRelease) localFabricLibrary(lib fabricLibrary, home, dst string) error {
	if lib.Name == "net.fabricmc:fabric-loader:0.20.1" && lib.SHA256 == "" {
		lib.SHA256 = localFabric0201
	}
	shared := filepath.Join(home, "libraries", filepath.FromSlash(lib.rel))
	var reasons []error
	checked := lib.SHA256 != "" || lib.SHA1 != ""
	if checked {
		if err := lib.copyFrom(home, dst, false); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			reasons = append(reasons, fmt.Errorf("%s：%w", shared, err))
		}
	}
	for _, record := range r.localInstances {
		if err := lib.copyFrom(record.Dir, dst, true); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			reasons = append(reasons, fmt.Errorf("%s：%w", record.Dir, err))
		}
	}
	if checked {
		return errors.Join(invalid(fmt.Sprintf("缺少可校验的 Fabric 库 %s，请将对应文件放入 %s，或接入含该库的 Fabric 服务端", lib.Name, shared)), errors.Join(reasons...))
	}
	return errors.Join(invalid(fmt.Sprintf("Fabric 未提供 %s 的官方摘要，请先接入包含 libraries/%s 的可信 Fabric 服务端", lib.Name, lib.rel)), errors.Join(reasons...))
}

type fabricDownload struct {
	name string
	file officialFile
}

func (r serverRelease) downloadFabric(ctx context.Context, dir, cacheRoot string, report func(downloadProgress)) error {
	home := filepath.Dir(cacheRoot)
	files := []fabricDownload{{filepath.Join(".fabric", r.jar), r.file}, {filepath.Join(".fabric", "server", r.Game+"-server.jar"), r.vanilla}}
	remaining := r.file.Size + r.vanilla.Size
	for _, lib := range r.fabric.Libraries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := filepath.Join("libraries", filepath.FromSlash(lib.rel))
		if lib.publishedByNeoMaven() {
			f := officialFile{URL: "https://maven.neoforged.net/releases/" + lib.rel, SHA256: lib.SHA256, SHA1: lib.SHA1, Size: lib.Size}
			files = append(files, fabricDownload{name, f})
			remaining += f.Size
			continue
		}
		dst := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		if err := r.localFabricLibrary(lib, home, dst); err != nil {
			return err
		}
	}
	var completed int64
	for _, artifact := range files {
		remaining -= artifact.file.Size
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
		path := filepath.Join(dir, artifact.name)
		if err := downloadServerArtifact(ctx, cacheRoot, path, artifact.file, progress); err != nil {
			return fmt.Errorf("下载 %s：%w", artifact.name, err)
		}
		st, err := os.Stat(path)
		if err != nil {
			return err
		}
		completed += st.Size()
	}
	return nil
}

func (r serverRelease) installFabric(dir string) ([]string, error) {
	bootstrap, err := zip.OpenReader(filepath.Join(dir, ".fabric", r.jar))
	if err != nil {
		return nil, wrap("打开 Fabric Meta 启动 JAR", err)
	}
	defer bootstrap.Close()
	b, err := catalogJarEntry(bootstrap, "install.properties")
	if err != nil {
		return nil, err
	}
	props := parsePropertyFile(b).values
	if jarMainClass(&bootstrap.Reader) != "net.fabricmc.installer.ServerLauncher" || props["game-version"] != r.Game || props["fabric-loader-version"] != r.Loader {
		return nil, errors.New("Fabric Meta 启动 JAR 的版本或入口不符")
	}
	loader, err := zip.OpenReader(filepath.Join(dir, "libraries", filepath.FromSlash(r.fabric.loader)))
	if err != nil {
		return nil, wrap("打开本地 Fabric 加载器", err)
	}
	defer loader.Close()
	b, err = catalogJarEntry(loader, "fabric.mod.json")
	if err != nil {
		return nil, err
	}
	var identity struct{ ID, Version string }
	main := jarMainClass(&loader.Reader)
	if json.Unmarshal(b, &identity) != nil || identity.ID != "fabricloader" || identity.Version != r.Loader ||
		(main != "net.fabricmc.loader.impl.launch.server.FabricServerLauncher" && main != "net.fabricmc.loader.launch.server.FabricServerLauncher") {
		return nil, errors.New("本地 Fabric 加载器版本或入口与官方配置不符")
	}
	classPath := []string{}
	for _, lib := range r.fabric.Libraries {
		name := "libraries/" + lib.rel
		if strings.HasPrefix(lib.Name, "net.fabricmc:intermediary:") {
			if err := verifyFabricMappings(filepath.Join(dir, filepath.FromSlash(name)), r.Game, lib.Name); err != nil {
				return nil, err
			}
		}
		classPath = append(classPath, name)
	}
	// 直接进入加载器的官方服务端主类。即便库丢失，游戏也不会回退到联网安装器。
	if err := os.WriteFile(filepath.Join(dir, "fabric-server-launcher.properties"), []byte("serverJar=.fabric/server/"+r.Game+"-server.jar\n"), 0600); err != nil {
		return nil, err
	}
	return []string{"-cp", strings.Join(classPath, string(os.PathListSeparator)), main, "nogui"}, nil
}

func verifyFabricMappings(path, game, coordinate string) error {
	if coordinate != "net.fabricmc:intermediary:"+game {
		return errors.New("Fabric 映射坐标与游戏版本不符")
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer z.Close()
	found := false
	for _, e := range z.File {
		if e.FileInfo().IsDir() || e.Name == "META-INF/MANIFEST.MF" {
			continue
		}
		if e.Name != "mappings/mappings.tiny" || found || e.UncompressedSize64 == 0 {
			return errors.New("本地 Fabric intermediary 文件与纯映射库不符")
		}
		f, err := e.Open()
		if err != nil {
			return err
		}
		line, err := bufio.NewReader(io.LimitReader(f, 256)).ReadString('\n')
		f.Close()
		header := strings.TrimSpace(line)
		if err != nil || (header != "v1\tofficial\tintermediary" && header != "tiny\t2\t0\tofficial\tintermediary") {
			return errors.New("本地 Fabric intermediary 映射表头无效")
		}
		found = true
	}
	if !found {
		return errors.New("本地 Fabric intermediary 缺少 mappings/mappings.tiny")
	}
	return nil
}
