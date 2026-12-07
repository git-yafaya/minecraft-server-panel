package main

import (
	"cmp"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const maxAddonSize = 256 << 20

var errAddonExists = errors.New("同名 JAR 已存在，请确认是否覆盖")
var errAddonTooLarge = errors.New("单个 JAR 不能超过 256 MiB")

type cachedAddon struct {
	mark fileMark
	info addonInfo
}
type addonCache struct {
	filesMu     sync.Mutex
	files       map[string]map[string]cachedAddon
	checkMu     sync.Mutex
	updatesMu   sync.Mutex
	updates     map[addonUpdateKey]cachedAddonUpdate
	service     *modrinthService
	systemTrash func(string) error
}

type addonTarget struct {
	kind, platform, gameVersion string
	loaders                     []string
}

func (p *panel) addonTarget(kind string) (addonTarget, error) {
	b := p.configuredBuild()
	platform := p.serverPlatform(b)
	t := addonTarget{kind: kind, platform: platform, gameVersion: b.minecraft}
	switch kind {
	case "mods":
		loader := platform
		if platform == "hybrid" {
			loader = strings.ToLower(b.loader)
		}
		switch loader {
		case "fabric", "quilt", "forge", "neoforge":
			t.loaders = []string{loader}
		default:
			if platform != "hybrid" {
				return t, invalid("此服务端未识别到受支持的模组加载器")
			}
		}
	case "plugins":
		switch platform {
		case "purpur":
			t.loaders = []string{"purpur", "paper", "spigot", "bukkit"}
		case "paper":
			t.loaders = []string{"paper", "spigot", "bukkit"}
		case "spigot", "hybrid":
			t.loaders = []string{"spigot", "bukkit"}
			if platform == "hybrid" && (b.loader == "Paper" || b.loader == "Purpur") {
				t.loaders = append(t.loaders, "paper")
				if b.loader == "Purpur" {
					t.loaders = append(t.loaders, "purpur")
				}
			}
		default:
			return t, invalid("此服务端未识别到受支持的插件平台")
		}
	default:
		return t, invalid("请选择 mods 或 plugins 目录")
	}
	return t, nil
}

func plainAddonFile(name string, allowDisabled bool) bool {
	if !localWorldName(name) || filenameUnsafe.MatchString(name) || strings.TrimSpace(name) != name {
		return false
	}
	base := strings.ToLower(name)
	if allowDisabled {
		base = strings.TrimSuffix(base, ".disabled")
	}
	return strings.HasSuffix(base, ".jar") && len(base) > len(".jar")
}

func addonBase(name string) string {
	if strings.HasSuffix(strings.ToLower(name), ".disabled") {
		return name[:len(name)-len(".disabled")]
	}
	return name
}

func addonDirectory(root *os.Root, dir string, create bool) error {
	st, err := root.Lstat(dir)
	if os.IsNotExist(err) && create {
		if err = root.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		st, err = root.Lstat(dir)
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return invalid("不允许访问符号链接或特殊目录：" + dir)
	}
	return nil
}

func addonRegular(root *os.Root, path string) (os.FileInfo, error) {
	st, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, invalid("JAR 必须是普通文件")
	}
	return st, nil
}

func readAddon(dir *os.Root, kind, name string, st os.FileInfo) (addonInfo, error) {
	f, err := dir.Open(name)
	if err != nil {
		return addonInfo{}, err
	}
	defer f.Close()
	now, err := f.Stat()
	if err != nil || !now.Mode().IsRegular() || !os.SameFile(st, now) {
		return addonInfo{}, invalid("JAR 在读取前已变化")
	}
	a, archiveErr := addonArchive(f, st.Size(), kind)
	if archiveErr != nil {
		a.Warning = archiveErr.Error()
	}
	a.File, a.Size, a.Enabled = name, st.Size(), addonBase(name) == name
	a.Name = cmp.Or(a.Name, a.ID, name)
	if a.Authors == nil {
		a.Authors = []string{}
	}
	if a.Dependencies == nil {
		a.Dependencies = []string{}
	}
	h := sha1.New()
	if _, err = io.Copy(h, f); err != nil {
		return a, err
	}
	now, err = f.Stat()
	if err != nil || mark(st) != mark(now) {
		return a, invalid("JAR 在读取期间已变化")
	}
	a.SHA1 = hex.EncodeToString(h.Sum(nil))
	if len(a.icon) != 0 {
		a.Logo = "/api/addons/logo?" + url.Values{"kind": {kind}, "file": {name}, "sha1": {a.SHA1}}.Encode()
	}
	return a, nil
}

func (p *panel) addonList(root *os.Root, kind string) ([]addonInfo, error) {
	p.addons.filesMu.Lock()
	defer p.addons.filesMu.Unlock()
	if err := addonDirectory(root, kind, false); os.IsNotExist(err) {
		delete(p.addons.files, kind)
		return []addonInfo{}, nil
	} else if err != nil {
		return nil, err
	}
	dir, err := root.OpenRoot(kind)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	listing, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer listing.Close()
	files, err := listing.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	cache := make(map[string]cachedAddon)
	items := []addonInfo{}
	for _, entry := range files {
		name := entry.Name()
		if !plainAddonFile(name, true) || !entry.Type().IsRegular() {
			continue
		}
		st, err := addonRegular(dir, name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		item, ok := p.addons.files[kind][name]
		if !ok || item.mark != mark(st) {
			a, err := readAddon(dir, kind, name, st)
			if err != nil {
				a = addonInfo{File: name, Name: name, Size: st.Size(), Enabled: addonBase(name) == name, Warning: err.Error(), Authors: []string{}, Dependencies: []string{}}
			} else {
				item = cachedAddon{mark(st), a}
				cache[name] = item
			}
			items = append(items, a)
			continue
		}
		cache[name] = item
		items = append(items, item.info)
	}
	if p.addons.files == nil {
		p.addons.files = map[string]map[string]cachedAddon{}
	}
	p.addons.files[kind] = cache
	slices.SortFunc(items, func(a, b addonInfo) int { return strings.Compare(a.File, b.File) })
	return items, nil
}

func copyAddonContent(dst io.Writer, src io.Reader) (int64, error) {
	n, err := io.Copy(dst, io.LimitReader(src, maxAddonSize+1))
	if n > maxAddonSize {
		return n, errAddonTooLarge
	}
	return n, err
}

func addonTemp(root *os.Root, kind string, src io.Reader, expectedSHA512 string) (name, warning string, err error) {
	id, err := uniqueID()
	if err != nil {
		return "", "", err
	}
	path := filepath.Join(kind, ".mc-panel-"+id+".tmp")
	f, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return "", "", err
	}
	defer func() {
		err = errors.Join(err, f.Close())
		if err != nil {
			root.Remove(path)
		}
	}()
	var dst io.Writer = f
	digest := sha512.New()
	if expectedSHA512 != "" {
		dst = io.MultiWriter(f, digest)
	}
	n, err := copyAddonContent(dst, src)
	if err != nil {
		return "", "", err
	}
	if expectedSHA512 != "" && !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), expectedSHA512) {
		return "", "", invalid("下载文件的 SHA-512 与 Modrinth 不符，已保留原 JAR")
	}
	a, err := addonArchive(f, n, kind)
	if err != nil {
		return "", "", err
	}
	return path, a.Warning, f.Sync()
}

func (p *panel) recycleAddon(root *os.Root, archived string) string {
	trash := p.addons.systemTrash
	if trash == nil {
		trash = systemAddonTrash
	}
	path := filepath.Join(p.game, archived)
	// 外部废纸篓工具只接收刚刚归档、路径可核对的普通文件。
	canonical, err := filepath.EvalSymlinks(path)
	if err == nil && filepath.Clean(canonical) == filepath.Clean(path) {
		if _, err = addonRegular(root, archived); err == nil && trash(path) == nil {
			root.Remove(filepath.Dir(archived))
			return "系统废纸篓"
		}
	}
	return filepath.ToSlash(archived)
}

func systemAddonTrash(path string) error {
	switch runtime.GOOS {
	case "darwin":
		return retireWorld(path)
	case "linux":
		_, err := run("", 10*time.Second, "gio", "trash", "--", path)
		return err
	case "windows":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; Add-Type -AssemblyName Microsoft.VisualBasic; [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteFile($env:MC_PANEL_TRASH_FILE, 'OnlyErrorDialogs', 'SendToRecycleBin', 'ThrowException')")
		cmd.Env = append(os.Environ(), "MC_PANEL_TRASH_FILE="+path)
		return cmd.Run()
	}
	return errors.New("系统废纸篓不可用")
}

// 优先保留同一份原始字节。不支持硬链接的卷使用独占创建的普通副本。
func copyArchivedAddon(root *os.Root, src, dest string) error {
	if err := root.Link(src, dest); err == nil {
		return nil
	}
	in, err := root.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return invalid("原 JAR 已变化")
	}
	out, err := root.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, st.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	err = errors.Join(copyErr, out.Sync(), out.Close())
	if err != nil {
		root.Remove(dest)
	}
	return err
}

func archiveAddon(root *os.Root, src string, keepOriginal bool) (string, error) {
	id, err := uniqueID()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(".mc-panel", "trash", id)
	for _, part := range []string{".mc-panel", filepath.Dir(dir)} {
		if err := addonDirectory(root, part, true); err != nil {
			return "", err
		}
	}
	if err := root.Mkdir(dir, 0700); err != nil {
		return "", err
	}
	dest := filepath.Join(dir, filepath.Base(src))
	if keepOriginal {
		err = copyArchivedAddon(root, src, dest)
	} else {
		err = root.Rename(src, dest)
	}
	if err != nil {
		root.Remove(dir)
		return "", err
	}
	return dest, nil
}

// 独占目标名，避免在确认后覆盖从面板外新放入的同名文件。
func renameAddonExclusive(root *os.Root, src, dest string) error {
	slot, err := root.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		return errAddonExists
	}
	if err != nil {
		return err
	}
	if err = slot.Close(); err == nil {
		err = root.Rename(src, dest)
	}
	if err != nil {
		return errors.Join(err, root.Remove(dest))
	}
	return nil
}

func (p *panel) replaceAddon(root *os.Root, kind, temp, old, next string) (string, error) {
	oldPath, nextPath := filepath.Join(kind, old), filepath.Join(kind, next)
	if next != "" {
		for _, other := range []string{addonBase(next), addonBase(next) + ".disabled"} {
			if other == old {
				continue
			}
			if _, err := addonRegular(root, filepath.Join(kind, other)); err == nil {
				return "", errAddonExists
			} else if !os.IsNotExist(err) {
				return "", err
			}
		}
	}
	archived := ""
	sameName := old != "" && old == next
	if old != "" {
		if _, err := addonRegular(root, oldPath); err != nil {
			return "", err
		}
		var err error
		archived, err = archiveAddon(root, oldPath, sameName)
		if err != nil {
			return "", err
		}
	}
	if temp != "" {
		var err error
		if sameName {
			// 原名自始至终指向完整的 JAR，替换失败仍是原版本。
			err = root.Rename(temp, nextPath)
		} else {
			err = renameAddonExclusive(root, temp, nextPath)
		}
		if err != nil {
			if archived != "" {
				var restore error
				if sameName {
					restore = root.Remove(archived)
				} else {
					restore = renameAddonExclusive(root, archived, oldPath)
				}
				if restore != nil {
					return "", errors.Join(err, fmt.Errorf("旧 JAR 保留在 %s：%w", archived, restore))
				}
				root.Remove(filepath.Dir(archived))
			}
			return "", err
		}
	}
	if archived == "" {
		return "", nil
	}
	return p.recycleAddon(root, archived), nil
}

func toggleAddon(root *os.Root, kind, name string, enable bool) error {
	src := filepath.Join(kind, name)
	if _, err := addonRegular(root, src); err != nil {
		return err
	}
	next := addonBase(name)
	if !enable {
		next += ".disabled"
	}
	if next == name {
		return nil
	}
	return renameAddonExclusive(root, src, filepath.Join(kind, next))
}

func (p *panel) uploadAddon(w http.ResponseWriter, r *http.Request, root *os.Root, kind string) (object, error) {
	const maxRequest = maxAddonSize + 65536
	if r.ContentLength > maxRequest {
		return nil, errAddonTooLarge
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(3 * time.Minute))
	r.Body = http.MaxBytesReader(w, r.Body, maxRequest)
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, invalid("需要 multipart/form-data 文件上传")
	}
	part, err := reader.NextPart()
	if err != nil {
		return nil, invalid("缺少上传文件")
	}
	// multipart.Part.FileName 会截掉路径，必须先检查原始 filename 参数。
	_, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	name := params["filename"]
	if err != nil || part.FormName() != "file" || !plainAddonFile(name, false) {
		return nil, invalid("文件名必须是单个 .jar 名称，不能含路径")
	}
	if err = addonDirectory(root, kind, true); err != nil {
		return nil, err
	}
	old := ""
	for _, other := range []string{name, name + ".disabled"} {
		if _, err := addonRegular(root, filepath.Join(kind, other)); err == nil {
			if r.URL.Query().Get("overwrite") != "true" {
				return nil, errAddonExists
			}
			if old != "" {
				return nil, invalid("同名的启用和停用文件同时存在，请先核对并移除其中一个")
			}
			old = other
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	tmp, warning, err := addonTemp(root, kind, part, "")
	if err != nil {
		return nil, err
	}
	defer root.Remove(tmp)
	if _, err = reader.NextPart(); err != io.EOF {
		return nil, invalid("每次上传只允许一个 JAR")
	}
	if err = p.requireStoppedForFiles(); err != nil {
		return nil, err
	}
	next := cmp.Or(old, name)
	location, err := p.replaceAddon(root, kind, tmp, old, next)
	return object{"message": "已上传 " + next, "file": next, "warning": warning, "retired": location}, err
}

func addonError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, errAddonExists):
		panelJSON(w, 409, object{"code": "exists", "error": err.Error()})
	case errors.Is(err, errAddonUpdatesChanged):
		panelJSON(w, 409, object{"code": "updates_changed", "error": err.Error()})
	case errors.Is(err, errAddonTooLarge), errors.As(err, &tooLarge):
		panelError(w, 413, errAddonTooLarge.Error())
	case errors.Is(err, errFilesRunning):
		panelError(w, 409, err.Error())
	case os.IsNotExist(err):
		panelError(w, 404, "未找到对应的文件或目录")
	default:
		panelError(w, checkInput(err), err.Error())
	}
}

func (p *panel) serveAddons(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/api/addons" && !strings.HasPrefix(r.URL.Path, "/api/addons/") {
		return false
	}
	action := strings.TrimPrefix(r.URL.Path, "/api/addons")
	method := http.MethodPost
	switch action {
	case "", "/logo":
		method = http.MethodGet
	case "/toggle", "/delete", "/upload", "/check", "/update":
	default:
		panelError(w, 404, "模组或插件接口不存在")
		return true
	}
	if r.Method != method {
		panelError(w, 405, "请求方法无效")
		return true
	}
	q := r.URL.Query()
	kind, name := q.Get("kind"), q.Get("file")
	var body object
	if method == http.MethodPost && action != "/upload" {
		var ok bool
		if body, ok = panelBody(w, r); !ok {
			return true
		}
		kind, name = str(body["kind"]), str(body["file"])
	}
	if action == "/update" && body["all"] == true && name != "" {
		panelError(w, 400, "请只选择单个文件或全部更新")
		return true
	}
	target, err := p.addonTarget(kind)
	if err != nil {
		addonError(w, err)
		return true
	}
	if action == "/toggle" || action == "/delete" || action == "/logo" || action == "/update" && body["all"] != true {
		if !plainAddonFile(name, true) {
			panelError(w, 400, "无效的 JAR 文件名")
			return true
		}
	}
	root, err := configRoot(p.game)
	if err != nil {
		addonError(w, err)
		return true
	}
	defer root.Close()
	if action == "/logo" {
		p.addons.filesMu.Lock()
		cached, ok := p.addons.files[kind][name]
		p.addons.filesMu.Unlock()
		if !ok || len(cached.info.icon) == 0 || q.Get("sha1") != cached.info.SHA1 {
			panelError(w, 404, "图标不存在")
			return true
		}
		w.Header().Set("Cache-Control", "private, max-age=21600")
		sendPanelResponse(w, 200, "image/png", cached.info.icon)
		return true
	}
	write := action != "" && action != "/check"
	if write {
		if !p.claim() {
			panelError(w, 409, "已有服务器操作正在执行")
			return true
		}
		defer p.release()
		if err := p.requireStoppedForFiles(); err != nil {
			addonError(w, err)
			return true
		}
	}
	var result any
	switch action {
	case "":
		var items []addonInfo
		items, err = p.addonList(root, kind)
		if err == nil {
			var settings map[string]string
			settings, err = p.settings()
			if err == nil {
				var running bool
				_, running, err = p.observedStatus(p.monitorFolder(settings["name"]), true)
				snapshot := p.addons.snapshot(target, items)
				result = object{"items": items, "running": running, "busy": p.busy(), "gameVersion": target.gameVersion, "loader": target.platform, "updates": snapshot.results, "checkedAt": snapshot.checkedAt, "updateRevision": snapshot.revision}
			}
		}
	case "/upload":
		result, err = p.uploadAddon(w, r, root, kind)
	case "/check", "/update":
		if action == "/check" {
			result, err = p.checkAddonUpdates(r.Context(), root, target)
		} else {
			result, err = p.applyAddonUpdates(r.Context(), root, target, name, body["all"] == true, str(body["revision"]))
		}
	default:
		if err = addonDirectory(root, kind, false); err == nil {
			if action == "/delete" {
				var location string
				location, err = p.replaceAddon(root, kind, "", name, "")
				result = object{"message": "旧 JAR 已移至 " + location, "retired": location}
			} else if enabled, ok := body["enabled"].(bool); ok {
				err = toggleAddon(root, kind, name, enabled)
				result = object{"message": "已修改 JAR 的启用状态"}
			} else {
				err = invalid("缺少启用状态")
			}
		}
	}
	if err != nil {
		addonError(w, err)
	} else {
		panelJSON(w, 200, result)
	}
	return true
}
