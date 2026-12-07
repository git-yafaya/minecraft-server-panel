package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	mojangCatalog = "https://piston-meta.mojang.com"
	mojangFiles   = "https://piston-data.mojang.com"
	paperCatalog  = "https://fill.papermc.io/graphql"
	paperFiles    = "https://fill-data.papermc.io"
	fabricCatalog = "https://meta.fabricmc.net/v2/versions"
	neoCatalog    = "https://maven.neoforged.net/releases/net/neoforged/neoforge"
)

type serverCatalog struct {
	Versions []string `json:"versions"`
	Loaders  []string `json:"loaders"`
	selected mojangGame
	paper    paperCatalogBuild
}

type mojangGame struct{ ID, Type, URL, SHA1 string }

type serverRelease struct {
	Engine, Game, Loader string
	JavaMajor            int
	jar                  string
	file, vanilla        officialFile
	localInstances       []instanceRecord
	fabric               fabricProfile
}

func catalogBytes(ctx context.Context, rawURL string, payload []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var resp *http.Response
	var err error
	if payload == nil {
		resp, err = officialRequest(ctx, http.MethodGet, rawURL, nil)
	} else {
		resp, err = officialRequest(ctx, http.MethodPost, rawURL, http.Header{"Content-Type": {"application/json"}}, bytes.NewReader(payload))
	}
	if err != nil {
		return nil, wrap("请求服务端官方目录失败", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("官方目录 %s 返回 HTTP %d", rawURL, resp.StatusCode)
	}
	const limit = 8 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if len(b) > limit {
		return nil, errors.New("官方版本目录过大")
	}
	return b, err
}

func catalogJSON(ctx context.Context, rawURL string, dst any) error {
	b, err := catalogBytes(ctx, rawURL, nil)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("读取官方版本目录 %s：%w", rawURL, err)
	}
	return nil
}

func validCatalogHash(digest string, length int) bool {
	raw, err := hex.DecodeString(digest)
	return err == nil && len(raw) == length
}

type paperCatalogBuild struct {
	Number   int
	Download struct {
		URL       string
		Size      int64
		Checksums struct{ SHA256 string }
	}
}

type paperEdges[T any] struct {
	Edges []struct{ Node T }
}

// Fill 的版本目录含 RC，有些正式游戏版本也只有实验构建。只请求每版的最新稳定构建。
func paperStableBuilds(ctx context.Context) (map[string]paperCatalogBuild, error) {
	const query = `query($cursor:String) {
		project(key:"paper") {
			versions(first:100, after:$cursor, orderBy:{direction:DESC}) {
				pageInfo { endCursor hasNextPage }
				edges { node { key builds(first:1, filterBy:{channels:[STABLE]}, orderBy:{direction:DESC}) {
					edges { node { number download(key:"server:default") { url size checksums { sha256 } } } }
				} } }
			}
		}
	}`
	type version struct {
		Key    string
		Builds paperEdges[paperCatalogBuild]
	}
	out := make(map[string]paperCatalogBuild)
	var cursor *string
	for {
		payload, err := json.Marshal(object{"query": query, "variables": object{"cursor": cursor}})
		if err != nil {
			return nil, err
		}
		b, err := catalogBytes(ctx, paperCatalog, payload)
		if err != nil {
			return nil, err
		}
		var result struct {
			Errors []struct{ Message string }
			Data   struct {
				Project struct {
					Versions struct {
						paperEdges[version]
						PageInfo struct {
							EndCursor   string
							HasNextPage bool
						}
					}
				}
			}
		}
		if err = json.Unmarshal(b, &result); err != nil {
			return nil, wrap("读取 PaperMC 目录", err)
		}
		if len(result.Errors) != 0 {
			return nil, fmt.Errorf("PaperMC 目录：%s", result.Errors[0].Message)
		}
		page := result.Data.Project.Versions
		for _, entry := range page.Edges {
			if builds := entry.Node.Builds.Edges; len(builds) != 0 && builds[0].Node.Download.URL != "" {
				out[entry.Node.Key] = builds[0].Node
			}
		}
		if !page.PageInfo.HasNextPage {
			return out, nil
		}
		if page.PageInfo.EndCursor == "" || cursor != nil && page.PageInfo.EndCursor == *cursor {
			return nil, errors.New("PaperMC 版本目录分页无效")
		}
		cursor = &page.PageInfo.EndCursor
	}
}

type fabricVersion struct {
	Version string
	Stable  bool
}

var catalogNumber = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+){1,3}$`)

func fabricLoaders(ctx context.Context, game string) ([]string, error) {
	var rows []struct{ Loader fabricVersion }
	if err := catalogJSON(ctx, fabricCatalog+"/loader/"+game, &rows); err != nil {
		return nil, err
	}
	var stable, others []string
	for _, row := range rows {
		v := row.Loader
		if !catalogNumber.MatchString(v.Version) {
			continue
		}
		parts := strings.Split(v.Version, ".")
		minor, _ := strconv.Atoi(parts[1])
		patch := 0
		if len(parts) >= 3 {
			patch, _ = strconv.Atoi(parts[2])
		}
		// 官方安装器在 0.12.5 及以前必须把库合并进启动 JAR，之后可使用独立 classpath。
		if parts[0] == "0" && (minor < 12 || minor == 12 && patch <= 5) {
			continue
		}
		if v.Stable {
			stable = append(stable, v.Version)
		} else {
			others = append(others, v.Version)
		}
	}
	if len(stable) == 0 {
		return nil, errors.New("Fabric 未列出可用的稳定加载器")
	}
	return append(stable, others...), nil
}

type neoCatalogLoader struct {
	version string
	build   int
	beta    bool
}

func neoCatalogLoaders(ctx context.Context) (map[string][]neoCatalogLoader, error) {
	b, err := catalogBytes(ctx, neoCatalog+"/maven-metadata.xml", nil)
	if err != nil {
		return nil, err
	}
	var metadata struct {
		Versions []string `xml:"versioning>versions>version"`
	}
	if err = xml.Unmarshal(b, &metadata); err != nil {
		return nil, wrap("读取 NeoForge Maven 目录", err)
	}
	byGame := make(map[string][]neoCatalogLoader)
	for _, v := range metadata.Versions {
		core, beta := strings.CutSuffix(v, "-beta")
		if !catalogNumber.MatchString(core) {
			continue
		}
		parts := strings.Split(core, ".")
		var game, patch string
		switch len(parts) {
		case 3: // 21.1.265 对应 Minecraft 1.21.1。
			game, patch = "1."+parts[0], parts[1]
		case 4: // 26.3.0.119 对应 Minecraft 26.3。
			game, patch = parts[0]+"."+parts[1], parts[2]
		default:
			continue
		}
		if patch != "0" {
			game += "." + patch
		}
		build, err := strconv.Atoi(parts[len(parts)-1])
		if err == nil {
			byGame[game] = append(byGame[game], neoCatalogLoader{v, build, beta})
		}
	}
	for game, loaders := range byGame {
		slices.SortStableFunc(loaders, func(a, b neoCatalogLoader) int {
			if a.beta != b.beta {
				if a.beta {
					return 1
				}
				return -1
			}
			return b.build - a.build
		})
		if loaders[0].beta { // 该游戏没有可默认选择的稳定加载器。
			delete(byGame, game)
		}
	}
	return byGame, nil
}

func listServerCatalog(ctx context.Context, engine, game string) (serverCatalog, error) {
	c := serverCatalog{Versions: []string{}, Loaders: []string{}}
	var compatible map[string]bool
	var papers map[string]paperCatalogBuild
	var neo map[string][]neoCatalogLoader
	var err error
	switch engine {
	case "vanilla":
	case "paper":
		papers, err = paperStableBuilds(ctx)
		compatible = make(map[string]bool, len(papers))
		for version := range papers {
			compatible[version] = true
		}
	case "fabric":
		var games []fabricVersion
		err = catalogJSON(ctx, fabricCatalog+"/game", &games)
		compatible = make(map[string]bool, len(games))
		for _, g := range games {
			compatible[g.Version] = g.Stable
		}
	case "neoforge":
		neo, err = neoCatalogLoaders(ctx)
		compatible = make(map[string]bool, len(neo))
		for version := range neo {
			compatible[version] = true
		}
	default:
		return c, invalid("不支持的 Java 服务端类型")
	}
	if err != nil {
		return c, err
	}
	var manifest struct{ Versions []mojangGame }
	if err = catalogJSON(ctx, mojangCatalog+"/mc/game/version_manifest_v2.json", &manifest); err != nil {
		return c, err
	}
	for _, v := range manifest.Versions {
		if v.Type != "release" || !catalogNumber.MatchString(v.ID) || compatible != nil && !compatible[v.ID] {
			continue
		}
		// Mojang 从 1.2.5 才在正式版清单中提供服务端 JAR。
		if v.ID == "1.0" || v.ID == "1.1" || strings.HasPrefix(v.ID, "1.2.") && v.ID != "1.2.5" {
			continue
		}
		c.Versions = append(c.Versions, v.ID)
		if c.selected.ID == "" && (game == "" || game == v.ID) {
			c.selected = v
		}
	}
	if c.selected.ID == "" {
		return c, invalid("官方目录中没有对应的正式游戏版本与稳定服务端")
	}
	game = c.selected.ID
	switch engine {
	case "paper":
		c.paper = papers[game]
	case "fabric":
		c.Loaders, err = fabricLoaders(ctx, game)
	case "neoforge":
		for _, v := range neo[game] {
			c.Loaders = append(c.Loaders, v.version)
		}
	}
	return c, err
}

func (g mojangGame) serverFile(ctx context.Context) (officialFile, int, error) {
	var meta struct {
		ID          string
		Downloads   struct{ Server officialFile }
		JavaVersion struct{ MajorVersion int }
	}
	if !addonOrigin(g.URL, mojangCatalog) || !validCatalogHash(g.SHA1, sha1.Size) {
		return officialFile{}, 0, errors.New("Mojang 版本清单的来源或 SHA-1 无效")
	}
	b, err := catalogBytes(ctx, g.URL, nil)
	if err != nil {
		return officialFile{}, 0, err
	}
	if digest := fmt.Sprintf("%x", sha1.Sum(b)); !strings.EqualFold(g.SHA1, digest) {
		return officialFile{}, 0, errors.New("Mojang 版本清单 SHA-1 校验失败")
	}
	if err = json.Unmarshal(b, &meta); err != nil {
		return officialFile{}, 0, wrap("读取 Mojang 游戏版本", err)
	}
	f := meta.Downloads.Server
	if meta.ID != g.ID || meta.JavaVersion.MajorVersion < 1 || f.Size <= 0 || !addonOrigin(f.URL, mojangFiles) || !validCatalogHash(f.SHA1, sha1.Size) {
		return officialFile{}, 0, errors.New("Mojang 未提供有效的服务端、Java 要求或校验信息")
	}
	return f, meta.JavaVersion.MajorVersion, nil
}

func resolveServerRelease(ctx context.Context, engine, game, loader string) (serverRelease, error) {
	c, err := listServerCatalog(ctx, engine, game)
	if err != nil {
		return serverRelease{}, err
	}
	if loader == "" && len(c.Loaders) != 0 {
		loader = c.Loaders[0]
	}
	if loader != "" && !slices.Contains(c.Loaders, loader) {
		return serverRelease{}, invalid("该游戏版本没有所选的加载器")
	}
	r := serverRelease{Engine: engine, Game: c.selected.ID, Loader: loader}
	r.vanilla, r.JavaMajor, err = c.selected.serverFile(ctx)
	if err != nil {
		return r, err
	}
	switch engine {
	case "vanilla":
		r.jar, r.file = "minecraft_server."+r.Game+".jar", r.vanilla
	case "paper":
		b := c.paper
		f := b.Download
		if b.Number < 1 || !addonOrigin(f.URL, paperFiles) || !validCatalogHash(f.Checksums.SHA256, 32) || f.Size <= 0 {
			return r, errors.New("PaperMC 稳定构建缺少有效的下载或校验信息")
		}
		r.jar = fmt.Sprintf("paper-%s-%d.jar", r.Game, b.Number)
		r.file = officialFile{URL: f.URL, Size: f.Size, SHA256: f.Checksums.SHA256}
	case "fabric":
		var versions []fabricVersion
		if err = catalogJSON(ctx, fabricCatalog+"/installer", &versions); err != nil {
			return r, err
		}
		for _, v := range versions {
			if v.Stable && catalogNumber.MatchString(v.Version) {
				r.jar = fmt.Sprintf("fabric-server-mc.%s-loader.%s-launcher.%s.jar", r.Game, loader, v.Version)
				r.file.URL = fmt.Sprintf("%s/loader/%s/%s/%s/server/jar", fabricCatalog, r.Game, loader, v.Version)
				break
			}
		}
		if r.file.URL == "" {
			return r, errors.New("Fabric 未列出稳定安装器")
		}
		r.fabric, err = readFabricProfile(ctx, r.Game, r.Loader)
		if err != nil {
			return r, err
		}
	case "neoforge":
		r.jar = "neoforge-" + loader + "-installer.jar"
		r.file.URL = neoCatalog + "/" + loader + "/" + r.jar
		sum, err := catalogBytes(ctx, r.file.URL+".sha256", nil)
		if err != nil {
			return r, err
		}
		r.file.SHA256 = strings.TrimSpace(string(sum))
		if !validCatalogHash(r.file.SHA256, 32) {
			return r, errors.New("NeoForge 安装器官方 SHA-256 无效")
		}
	}
	return r, nil
}
