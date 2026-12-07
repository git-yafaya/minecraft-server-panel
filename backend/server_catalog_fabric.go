package main

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type fabricLibrary struct {
	officialFile
	Name string
	path string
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
		if lib.URL != fabricMaven {
			return p, fmt.Errorf("Fabric 库 %s 的仓库不是 Fabric 官方 Maven", lib.Name)
		}
		parts := strings.Split(lib.Name, ":")
		if len(parts) != 3 || !fabricCoordinatePart.MatchString(parts[0]) || !fabricCoordinatePart.MatchString(parts[1]) ||
			!fabricCoordinatePart.MatchString(parts[2]) || strings.Contains(parts[0], "..") || strings.HasSuffix(parts[0], ".") {
			return p, errors.New("Fabric 官方库坐标无效")
		}
		rel := strings.ReplaceAll(parts[0], ".", "/") + "/" + parts[1] + "/" + parts[2] + "/" + parts[1] + "-" + parts[2] + ".jar"
		lib.path = "libraries/" + rel
		lib.URL = fabricMaven + rel
		if seen[lib.path] || lib.Size < 0 || lib.SHA1 != "" && !validCatalogHash(lib.SHA1, sha1.Size) {
			return p, fmt.Errorf("Fabric 库 %s 重复或校验信息无效", lib.Name)
		}
		seen[lib.path] = true
		switch parts[0] + ":" + parts[1] {
		case "net.fabricmc:fabric-loader":
			if parts[2] != loader {
				return p, errors.New("Fabric 加载器坐标与所选版本不符")
			}
			p.loader = lib.path
		case "net.fabricmc:intermediary":
			if parts[2] != game {
				return p, errors.New("Fabric 映射坐标与游戏版本不符")
			}
		}
		sum, err := catalogBytes(ctx, lib.URL+".sha256", nil)
		if err != nil {
			return p, fmt.Errorf("读取 %s 的 Maven SHA-256：%w", lib.Name, err)
		}
		digest := strings.TrimSpace(string(sum))
		if !validCatalogHash(digest, sha256.Size) || lib.SHA256 != "" && !strings.EqualFold(digest, lib.SHA256) {
			return p, fmt.Errorf("Fabric 库 %s 的 Maven SHA-256 无效或与 Meta 不符", lib.Name)
		}
		lib.SHA256 = digest
	}
	if p.loader == "" {
		return p, errors.New("Fabric 官方配置缺少所选加载器")
	}
	return p, nil
}

func (r serverRelease) downloadFabric(ctx context.Context, dir, cacheRoot string, report func(downloadProgress)) error {
	files := append([]fabricLibrary{{path: ".fabric/server/" + r.Game + "-server.jar", officialFile: r.vanilla}}, r.fabric.Libraries...)
	var completed, remaining int64
	for _, lib := range files {
		remaining += lib.Size
	}
	for _, lib := range files {
		remaining -= lib.Size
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
		path := filepath.Join(dir, filepath.FromSlash(lib.path))
		if err := downloadServerArtifact(ctx, cacheRoot, path, lib.officialFile, progress); err != nil {
			return fmt.Errorf("下载 %s：%w", lib.path, err)
		}
		if report != nil {
			st, err := os.Stat(path)
			if err != nil {
				return err
			}
			completed += st.Size()
		}
	}
	return nil
}

func (r serverRelease) installFabric(dir string) ([]string, error) {
	loader, err := zip.OpenReader(filepath.Join(dir, filepath.FromSlash(r.fabric.loader)))
	if err != nil {
		return nil, wrap("打开 Fabric 加载器", err)
	}
	defer loader.Close()
	main := jarMainClass(&loader.Reader)
	if main != "net.fabricmc.loader.impl.launch.server.FabricServerLauncher" && main != "net.fabricmc.loader.launch.server.FabricServerLauncher" {
		return nil, errors.New("Fabric 加载器缺少服务端入口")
	}
	var classPath []string
	for _, lib := range r.fabric.Libraries {
		classPath = append(classPath, lib.path)
	}
	// 使用官方加载器直接启动，首次开服时也只需已校验的本地文件。
	if err := os.WriteFile(filepath.Join(dir, "fabric-server-launcher.properties"), []byte("serverJar=.fabric/server/"+r.Game+"-server.jar\n"), 0600); err != nil {
		return nil, err
	}
	return []string{"-cp", strings.Join(classPath, string(os.PathListSeparator)), main, "nogui"}, nil
}
