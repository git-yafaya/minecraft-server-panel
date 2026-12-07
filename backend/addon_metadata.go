package main

import (
	"archive/zip"
	"bytes"
	"cmp"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
)

type addonInfo struct {
	File         string   `json:"file"`
	Name         string   `json:"name"`
	ID           string   `json:"id"`
	Version      string   `json:"version"`
	Enabled      bool     `json:"enabled"`
	Loader       string   `json:"loader"`
	Environment  string   `json:"environment"`
	Size         int64    `json:"size"`
	Logo         string   `json:"logo"`
	Description  string   `json:"description"`
	Authors      []string `json:"authors"`
	Dependencies []string `json:"dependencies"`
	Homepage     string   `json:"homepage"`
	Source       string   `json:"source"`
	Issues       string   `json:"issues,omitempty"`
	SHA1         string   `json:"sha1"`
	Warning      string   `json:"warning"`
	iconPath     string
	icon         []byte
}

func addonEnvironment(s string) string {
	switch strings.ToLower(s) {
	case "client":
		return "client"
	case "server", "dedicated_server":
		return "server"
	case "*", "both":
		return "both"
	}
	return ""
}

func addonURL(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil {
		return u.String()
	}
	return ""
}

func addonIconPath(value any) string {
	if name, ok := value.(string); ok {
		return name
	}
	icons, _ := value.(object)
	chosen, width := "", 0
	for key, val := range icons {
		n, err := strconv.Atoi(key)
		if err == nil && n > 0 && str(val) != "" && (width == 0 || width < 128 && n > width || n >= 128 && n < width) {
			chosen, width = str(val), n
		}
	}
	return chosen
}

func addonPeople(value any, key string) []string {
	var names []string
	switch v := value.(type) {
	case string:
		names = append(names, v)
	case []any:
		for _, entry := range v {
			names = append(names, addonPeople(entry, key)...)
		}
	case object:
		if name := str(v[key]); name != "" {
			names = append(names, name)
		}
	}
	return names
}

func addonConstraint(value any, join string) string {
	switch v := value.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, part := range v {
			if text := addonConstraint(part, " 或 "); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, join)
	case object:
		if v["all"] != nil {
			return "（" + addonConstraint(v["all"], " 且 ") + "）"
		}
		return "（" + addonConstraint(v["any"], " 或 ") + "）"
	}
	return ""
}

func addonDependency(id, version string, labels ...string) string {
	if version != "" {
		id += " " + version
	}
	return id + "（" + strings.Join(labels, "，") + "）"
}

func quiltDependency(value any, label string) string {
	switch v := value.(type) {
	case string:
		return addonDependency(v, "", label)
	case []any:
		var parts []string
		for _, part := range v {
			parts = append(parts, quiltDependency(part, label))
		}
		return strings.Join(parts, " 或 ")
	case object:
		if v["optional"] == true {
			label = "可选"
		}
		labels := []string{label}
		if side := str(v["environment"]); side != "" {
			labels = append(labels, side)
		}
		if unless := v["unless"]; unless != nil {
			labels = append(labels, "除非 "+quiltDependency(unless, "已安装"))
		}
		return addonDependency(str(v["id"]), addonConstraint(v["versions"], " 或 "), labels...)
	}
	return ""
}

func (a *addonInfo) readJSONMeta(data []byte, quilt bool) error {
	var doc object
	if err := decode(data, &doc); err != nil {
		return err
	}
	identity, metadata := doc, doc
	if quilt {
		identity, _ = doc["quilt_loader"].(object)
		metadata, _ = identity["metadata"].(object)
		mc, _ := doc["minecraft"].(object)
		a.Environment = addonEnvironment(str(mc["environment"]))
		people, _ := metadata["contributors"].(object)
		a.Authors = slices.Sorted(maps.Keys(people))
		for key, label := range map[string]string{"depends": "必需", "breaks": "不兼容"} {
			deps, _ := identity[key].([]any)
			for _, dep := range deps {
				a.Dependencies = append(a.Dependencies, quiltDependency(dep, label))
			}
		}
	} else {
		a.Authors = addonPeople(doc["authors"], "name")
		a.Environment = addonEnvironment(str(doc["environment"]))
		for key, label := range map[string]string{"depends": "必需", "recommends": "推荐", "suggests": "可选", "breaks": "不兼容", "conflicts": "冲突"} {
			deps, _ := doc[key].(object)
			for id, version := range deps {
				a.Dependencies = append(a.Dependencies, addonDependency(id, addonConstraint(version, " 或 "), label))
			}
		}
	}
	a.Name, a.ID, a.Version = str(metadata["name"]), str(identity["id"]), str(identity["version"])
	a.Description, a.iconPath = str(metadata["description"]), addonIconPath(metadata["icon"])
	contact, _ := metadata["contact"].(object)
	a.Homepage, a.Source = addonURL(str(contact["homepage"])), addonURL(str(contact["sources"]))
	a.Issues = addonURL(str(contact["issues"]))
	return nil
}

func (a *addonInfo) readTOMLMeta(data []byte, manifest *zip.File) error {
	var doc struct {
		ClientSideOnly  bool
		IssueTrackerURL string
		Mods            []struct {
			ModID, DisplayName, Version, Description, Authors, LogoFile, DisplayURL, SourceURL string
		}
		Dependencies map[string][]struct {
			ModID, VersionRange, Type, Side string
			Mandatory                       *bool
		}
		ModProperties map[string]struct{ Sources, SourceURL string }
	}
	if err := toml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if len(doc.Mods) == 0 {
		return invalid("缺少 mods 表")
	}
	mod := doc.Mods[0]
	a.ID, a.Name, a.Version, a.Description = mod.ModID, mod.DisplayName, mod.Version, mod.Description
	a.Homepage, a.iconPath = addonURL(mod.DisplayURL), mod.LogoFile
	a.Issues = addonURL(doc.IssueTrackerURL)
	props := doc.ModProperties[mod.ModID]
	a.Source = addonURL(cmp.Or(mod.SourceURL, props.Sources, props.SourceURL))
	if mod.Authors != "" {
		for person := range strings.SplitSeq(mod.Authors, ",") {
			if person = strings.TrimSpace(person); person != "" {
				a.Authors = append(a.Authors, person)
			}
		}
	}
	// 依赖项的 side 只约束这条依赖，不能推断整个模组的适用端。
	if doc.ClientSideOnly {
		a.Environment = "client"
	}
	for _, dep := range doc.Dependencies[mod.ModID] {
		label := "必需"
		switch dep.Type {
		case "optional":
			label = "可选"
		case "incompatible":
			label = "不兼容"
		case "discouraged":
			label = "不建议"
		case "":
			if dep.Mandatory != nil && !*dep.Mandatory {
				label = "可选"
			}
		}
		labels := []string{label}
		if dep.Side != "" {
			labels = append(labels, dep.Side)
		}
		a.Dependencies = append(a.Dependencies, addonDependency(dep.ModID, dep.VersionRange, labels...))
	}
	if a.Version == "${file.jarVersion}" {
		a.Version = ""
		if raw, err := addonZipBytes(manifest, 1<<20); err == nil {
			text := strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n ", "")
			main, _, _ := strings.Cut(text, "\n\n")
			for line := range strings.SplitSeq(main, "\n") {
				k, v, _ := strings.Cut(line, ":")
				if strings.EqualFold(k, "Implementation-Version") {
					a.Version = strings.TrimSpace(v)
					break
				}
			}
		}
	}
	return nil
}

func (a *addonInfo) readYAMLMeta(data []byte) error {
	var doc struct {
		Name, Version, Description, Website, Author, Source, Issues, Icon string
		Authors, Depend, SoftDepend                                       []string
		Dependencies                                                      map[string]map[string]struct {
			Required *bool
			Load     string
		}
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	a.ID, a.Name, a.Version, a.Description = doc.Name, doc.Name, doc.Version, doc.Description
	a.Homepage, a.Source, a.iconPath = addonURL(doc.Website), addonURL(doc.Source), doc.Icon
	a.Issues = addonURL(doc.Issues)
	a.Authors = doc.Authors
	if doc.Author != "" {
		a.Authors = append(a.Authors, doc.Author)
	}
	for _, dep := range doc.Depend {
		a.Dependencies = append(a.Dependencies, addonDependency(dep, "", "必需"))
	}
	for _, dep := range doc.SoftDepend {
		a.Dependencies = append(a.Dependencies, addonDependency(dep, "", "可选"))
	}
	for _, stage := range []string{"bootstrap", "server"} {
		for id, dep := range doc.Dependencies[stage] {
			label := "必需"
			if dep.Required != nil && !*dep.Required {
				label = "可选"
			}
			labels := []string{label, stage}
			if dep.Load != "" {
				labels = append(labels, dep.Load)
			}
			a.Dependencies = append(a.Dependencies, addonDependency(id, "", labels...))
		}
	}
	return nil
}

func addonZipBytes(entry *zip.File, maxBytes int64) ([]byte, error) {
	if entry == nil || !entry.Mode().IsRegular() || entry.UncompressedSize64 > uint64(maxBytes) {
		return nil, invalid("JAR 条目缺失或过大")
	}
	f, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if int64(len(b)) > maxBytes {
		return nil, invalid("JAR 条目过大")
	}
	return b, err
}

func addonIcon(entry *zip.File) []byte {
	data, err := addonZipBytes(entry, 1<<20)
	if err != nil {
		return nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	// 缓存小尺寸的重新编码图片，JAR 内的原始字节不会直接由面板提供给浏览器。
	scale := max(128, cfg.Width, cfg.Height)
	w, h := max(1, cfg.Width*128/scale), max(1, cfg.Height*128/scale)
	thumb := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			thumb.Set(x, y, img.At(img.Bounds().Min.X+x*cfg.Width/w, img.Bounds().Min.Y+y*cfg.Height/h))
		}
	}
	var out bytes.Buffer
	if png.Encode(&out, thumb) != nil {
		return nil
	}
	return out.Bytes()
}

var addonMetadataFiles = []struct{ path, loader, kind string }{
	{"META-INF/neoforge.mods.toml", "NeoForge", "mods"}, {"META-INF/mods.toml", "Forge", "mods"},
	{"quilt.mod.json", "Quilt", "mods"}, {"fabric.mod.json", "Fabric", "mods"},
	{"paper-plugin.yml", "Paper", "plugins"}, {"plugin.yml", "Bukkit", "plugins"},
}

func addonArchive(f io.ReaderAt, size int64, kind string) (addonInfo, error) {
	var a addonInfo
	var magic [4]byte
	if _, err := f.ReadAt(magic[:], 0); err != nil || string(magic[:]) != "PK\x03\x04" {
		return a, invalid("文件缺少 JAR 的 ZIP 文件头")
	}
	archive, err := zip.NewReader(f, size)
	if err != nil {
		return a, invalid("JAR 的 ZIP 目录无效")
	}
	entries := make(map[string]*zip.File)
	for _, entry := range archive.File {
		name := strings.TrimSuffix(entry.Name, "/")
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00:") {
			return a, invalid("JAR 含有不安全的条目路径")
		}
		entries[entry.Name] = entry
	}
	for _, meta := range addonMetadataFiles {
		if meta.kind != kind || entries[meta.path] == nil {
			continue
		}
		a.Loader = meta.loader
		data, err := addonZipBytes(entries[meta.path], 1<<20)
		if err == nil {
			switch meta.loader {
			case "NeoForge", "Forge":
				err = a.readTOMLMeta(data, entries["META-INF/MANIFEST.MF"])
			case "Quilt", "Fabric":
				err = a.readJSONMeta(data, meta.loader == "Quilt")
			default:
				err = a.readYAMLMeta(data)
			}
		}
		if err != nil {
			a.Warning = fmt.Sprintf("无法解析 %s 的元数据", meta.path)
		} else if a.ID == "" || a.Version == "" {
			a.Warning = "元数据缺少标识或版本"
		}
		if a.iconPath != "." && fs.ValidPath(a.iconPath) && !strings.ContainsAny(a.iconPath, "\\\x00:") {
			a.icon = addonIcon(entries[a.iconPath])
		}
		slices.Sort(a.Dependencies)
		a.Dependencies = slices.Compact(a.Dependencies)
		return a, nil
	}
	a.Warning = "未识别此 JAR 的模组或插件元数据"
	return a, nil
}
