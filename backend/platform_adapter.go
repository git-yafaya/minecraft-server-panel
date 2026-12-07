package main

import (
	"archive/zip"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Go 的 Root 在打开文件时核对每一级符号链接，参数文件不能把读取带到实例外。
func adapterFile(root, name string) (*os.File, error) {
	rel, ok := relativeEntry(name)
	if !ok {
		return nil, os.ErrInvalid
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	rel = filepath.FromSlash(rel)
	info, err := r.Stat(rel)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	return r.Open(rel)
}

func adapterData(root, name string) ([]byte, error) {
	f, err := adapterFile(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 256 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if len(data) > limit {
		return nil, os.ErrInvalid
	}
	return data, err
}

func adapterEntries(root *os.Root, name string) ([]os.DirEntry, error) {
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return fs.ReadDir(dir.FS(), ".")
}

var jarCommand = regexp.MustCompile(`(?:^|\s)-jar\s+(?:"([^"]+)"|'([^']+)'|([^\s"']+))`)
var argFileRef = regexp.MustCompile(`(?:^|\s)["']?@["']?([^\s"']+\.txt)["']?`)
var platformJar = regexp.MustCompile(`(?i)^(minecraft_server|vanilla|purpur|paper|spigot|fabric|quilt|neoforge|forge|arclight|mohist)(?:[-_.]|\.jar$)`)
var jarMCVersion = regexp.MustCompile(`(?:^|[-._])((?:1\.\d+(?:\.\d+)?|[2-9]\d\.\d+(?:\.\d+)?))(?:$|[-+_])`)

var platformNames = map[string]string{
	"paper": "Paper", "purpur": "Purpur", "spigot": "Spigot", "fabric": "Fabric", "quilt": "Quilt",
	"forge": "Forge", "neoforge": "NeoForge", "arclight": "Arclight", "mohist": "Mohist",
}

func jarBuild(name string) serverBuild {
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".jar")
	m := platformJar.FindStringSubmatch(base + ".jar")
	if m == nil || !strings.EqualFold(filepath.Ext(name), ".jar") {
		return serverBuild{}
	}
	b := serverBuild{loader: platformNames[m[1]], vanilla: m[1] == "minecraft_server" || m[1] == "vanilla", hybrid: m[1] == "arclight" || m[1] == "mohist"}
	suffix := strings.TrimLeft(base[len(m[1]):], "-_.")
	if suffix != "" && (suffix[0] < '0' || suffix[0] > '9') {
		launcher := (b.loader == "Fabric" || b.loader == "Quilt") && strings.HasPrefix(suffix, "server")
		hybrid := b.hybrid && (strings.HasPrefix(suffix, "forge-") || strings.HasPrefix(suffix, "neoforge-") || strings.HasPrefix(suffix, "fabric-"))
		if !launcher && !hybrid {
			return serverBuild{}
		}
	}
	// fabric-server-mc.1.21.1-loader.0.16.0-launcher… 明确把游戏与加载器版本分开。
	if m[1] == "neoforge" {
		if matched := fmlArtifactVersion.FindString(suffix); matched != "" {
			b.version = matched
		}
	} else if m[1] != "fabric" && m[1] != "quilt" || strings.Contains(suffix, "mc.") {
		if ver := jarMCVersion.FindStringSubmatch(suffix); ver != nil {
			b.minecraft = ver[1]
		}
	}
	return b
}

var fmlArtifactVersion = regexp.MustCompile(`^\d+\.\d+(?:\.\d+)?(?:-beta)?$`)

func (p *panel) launchBuild() serverBuild {
	text := p.launchScriptText()
	if g, ok := p.control.(*localGame); ok {
		for i, a := range g.args {
			if a == "-jar" && i+1 < len(g.args) {
				name := g.args[i+1]
				if strings.Contains("/"+strings.ReplaceAll(name, `\`, "/")+"/", "/../") {
					return serverBuild{}
				}
				if filepath.IsAbs(name) {
					var err error
					name, err = filepath.Rel(p.game, name)
					if err != nil {
						return serverBuild{}
					}
				}
				if b := p.entryJarBuild(name); b.loader != "" || b.vanilla {
					return b
				}
				break
			}
		}
		text = strings.Join(g.args, " ") + "\n" + text
	}
	for line := range strings.SplitSeq(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		word, _, _ := strings.Cut(strings.ToLower(line), " ")
		switch strings.TrimPrefix(word, "@") {
		case "echo", "rem", "::":
			continue
		}
		m := launchArgFile.FindStringSubmatch(line)
		if m != nil {
			b := libraryBuild(m[2], m[3])
			if data, err := adapterData(p.game, m[1]); err == nil {
				b.readFML(string(data))
			} else if !os.IsNotExist(err) {
				continue
			}
			return b
		}
		var b serverBuild
		for _, ref := range argFileRef.FindAllStringSubmatch(line, -1) {
			if data, err := adapterData(p.game, ref[1]); err == nil {
				b.readFML(string(data))
			}
		}
		b.readFML(line)
		if b.loader != "" {
			return b
		}
		if m := jarCommand.FindStringSubmatch(line); m != nil {
			if b := p.entryJarBuild(m[1] + m[2] + m[3]); b.loader != "" || b.vanilla {
				return b
			}
		}
	}
	return serverBuild{}
}

func (p *panel) entryJarBuild(name string) serverBuild {
	file, err := adapterFile(p.game, name)
	if err != nil {
		return serverBuild{}
	}
	defer file.Close()
	b := jarBuild(name)
	if b.loader != "" || b.vanilla || !strings.EqualFold(filepath.Ext(name), ".jar") {
		return b
	}
	st, err := file.Stat()
	if err != nil || st.Size() > 256<<20 {
		return b
	}
	cache := &p.buildJar
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.matches(st) {
		return cache.build
	}
	if z, err := zip.NewReader(file, st.Size()); err == nil && jarMainClass(z) == "net.minecraft.bundler.Main" {
		b = bundledVanilla(z)
	}
	cache.info, cache.build = st, b
	return b
}

// 只读捆绑器声明。版本、清单记录与嵌套服务端条目必须相符，不展开内层 JAR。
func bundledVanilla(z *zip.Reader) serverBuild {
	read := func(name string) []byte {
		file, err := z.Open(name)
		if err != nil {
			return nil
		}
		defer file.Close()
		const limit = 64 << 10
		b, err := io.ReadAll(io.LimitReader(file, limit+1))
		if err != nil || len(b) > limit {
			return nil
		}
		return b
	}
	var version struct{ ID string }
	if json.Unmarshal(read("version.json"), &version) != nil || version.ID == "" || strings.TrimSpace(string(read("META-INF/main-class"))) != "net.minecraft.server.Main" {
		return serverBuild{}
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(read("META-INF/versions.list"))), "\n") {
		fields := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
		if len(fields) != 3 || len(fields[0]) != 64 || fields[1] != version.ID || !fs.ValidPath(fields[2]) || !strings.HasSuffix(fields[2], ".jar") {
			continue
		}
		if _, err := hex.DecodeString(fields[0]); err != nil {
			continue
		}
		if f, err := z.Open("META-INF/versions/" + fields[2]); err == nil {
			f.Close()
			return serverBuild{minecraft: version.ID, vanilla: true}
		}
	}
	return serverBuild{}
}

func libraryBuild(id, version string) serverBuild {
	switch id {
	case "neoforged/neoforge":
		return serverBuild{loader: "NeoForge", version: version}
	case "minecraftforge/forge":
		mc, loader, ok := strings.Cut(version, "-")
		if !ok {
			mc = ""
		}
		return serverBuild{loader: "Forge", minecraft: mc, version: loader}
	case "fabricmc/fabric-loader":
		return serverBuild{loader: "Fabric", version: version}
	case "quiltmc/quilt-loader":
		return serverBuild{loader: "Quilt", version: version}
	}
	return serverBuild{}
}

func diskBuild(root *os.Root) serverBuild {
	for _, marker := range []struct{ file, loader string }{
		{"purpur.yml", "Purpur"}, {"config/paper-global.yml", "Paper"}, {"paper.yml", "Paper"},
		{"spigot.yml", "Spigot"}, {"quilt-server-launcher.properties", "Quilt"}, {"fabric-server-launcher.properties", "Fabric"},
	} {
		if st, err := root.Stat(marker.file); err == nil && st.Mode().IsRegular() {
			return serverBuild{loader: marker.loader}
		}
	}
	var found serverBuild
	for _, lib := range []string{"neoforged/neoforge", "minecraftforge/forge", "fabricmc/fabric-loader", "quiltmc/quilt-loader"} {
		entries, err := adapterEntries(root, "libraries/net/"+lib)
		if err != nil {
			continue
		}
		var version string
		count := 0
		for _, e := range entries {
			if e.IsDir() && len(e.Name()) > 0 && e.Name()[0] >= '0' && e.Name()[0] <= '9' {
				count++
				version = e.Name()
			}
		}
		if count > 0 {
			if found.loader != "" {
				return serverBuild{}
			}
			if count != 1 {
				version = ""
			}
			found = libraryBuild(lib, version)
		}
	}
	return found
}

func (p *panel) configuredBuild() serverBuild {
	if p.serverEdition() != "java" {
		return serverBuild{}
	}
	entry := p.launchBuild()
	if !entry.hybrid && entry.loader != "" && entry.minecraft != "" && entry.version != "" {
		return entry
	}
	logged := p.logBuild()
	if entry.hybrid && logged.loader != "" {
		logged.hybrid = true
		return logged
	}
	if entry.loader != "" || entry.vanilla {
		if logged.loader == entry.loader || logged.loader == "" {
			if entry.minecraft == "" {
				entry.minecraft = logged.minecraft
			}
			if entry.version == "" {
				entry.version = logged.version
			}
		}
		return entry
	}
	if logged.loader != "" {
		return logged
	}
	if root, err := os.OpenRoot(p.game); err == nil {
		defer root.Close()
		if disk := diskBuild(root); disk.loader != "" {
			if logged.minecraft != "" {
				disk.minecraft = logged.minecraft
			} else if disk.loader == "Fabric" {
				if raw, err := adapterData(p.game, "fabric-server-launcher.properties"); err == nil {
					name := parsePropertyFile(raw).values["serverJar"]
					if bundled := p.entryJarBuild(name); bundled.vanilla {
						disk.minecraft = bundled.minecraft
					}
				}
			}
			return disk
		}
	}
	return logged
}

func (p *panel) serverPlatform(build serverBuild) string {
	if edition := p.serverEdition(); edition != "java" {
		return edition
	}
	if build.hybrid {
		return "hybrid"
	}
	if root, err := os.OpenRoot(p.game); err == nil {
		defer root.Close()
		mods, em := root.Stat("mods")
		plugins, ep := root.Stat("plugins")
		if em == nil && ep == nil && mods.IsDir() && plugins.IsDir() {
			return "hybrid"
		}
	}
	if build.loader != "" {
		return strings.ToLower(build.loader)
	}
	if build.vanilla {
		return "vanilla"
	}
	return "java"
}
