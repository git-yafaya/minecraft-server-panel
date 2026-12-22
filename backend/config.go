package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var errPanelBusy = errors.New("已有服务端操作正在执行")
var errFilesRunning = errors.New("请先停服再修改文件")

// 写文件与启服共用操作槽。调用方持有槽后再核对实时会话、世界锁和端口。
func (p *panel) requireStoppedForFiles() error {
	live, err := p.control.Session()
	if err != nil {
		return err
	}
	if live {
		return errFilesRunning
	}
	g, local := p.control.(*localGame)
	if local && g.edition != "java" {
		return g.checkGamePort()
	}
	props, err := p.serverProperties()
	if err != nil {
		return err
	}
	settings, _ := worldSettings(props)
	name := settings["name"]
	if !localWorldName(name) {
		return invalid("无法核对当前存档目录的占用状态")
	}
	folder := filepath.Join(p.game, name)
	for _, path := range []string{folder, filepath.Join(folder, "session.lock")} {
		st, err := os.Lstat(path)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return err
		}
		if path == folder && !st.IsDir() || path != folder && !st.Mode().IsRegular() {
			return invalid("无法核对链接或特殊文件的存档锁")
		}
	}
	pid, err := p.control.Holder(folder)
	if err != nil {
		return err
	}
	if pid != "" {
		return errFilesRunning
	}
	if !local {
		if p.control.Status().Online {
			return errFilesRunning
		}
		return nil
	}
	// 运行端口在下次开服时切换，手动启动的进程可能已占用新端口。
	address, err := configuredGameAddress(props, g.edition)
	if err != nil {
		return err
	}
	if address != g.endpoint().address {
		if err = availableGamePort(g.edition, address); err != nil {
			return err
		}
	}
	return g.checkGamePort()
}

// 从已确认的目录句柄读写，目录发生替换时不会跟随新的符号链接。
func configRoot(dir string) (*os.Root, error) {
	st, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, invalid("配置目录不是普通目录")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	actual, err := root.Stat(".")
	if err != nil || !os.SameFile(st, actual) {
		root.Close()
		return nil, invalid("配置目录已变化，请刷新")
	}
	return root, nil
}

func readConfigFile(root *os.Root, name string) ([]byte, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return nil, invalid("配置文件名无效")
	}
	st, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	const limit = 32 << 20
	if !st.Mode().IsRegular() || st.Size() > limit {
		return nil, invalid("配置文件必须为 32 MiB 以内的普通文件：" + name)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(st, current) {
		return nil, invalid("配置文件已变化，请刷新")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if len(data) > limit {
		return nil, invalid("配置文件过大：" + name)
	}
	return data, err
}

func configRevision(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

var errConfigChanged = errors.New("文件已变化，请重新载入后再保存")

func replaceConfigFile(root *os.Root, name string, old, data []byte, private bool) error {
	mode := os.FileMode(0600)
	st, err := root.Lstat(name)
	if err == nil {
		if !st.Mode().IsRegular() {
			return invalid("配置文件不能是链接或特殊文件：" + name)
		}
		if !private {
			mode = st.Mode().Perm()
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	id, err := uniqueID()
	if err != nil {
		return err
	}
	tmp := ".panel-" + id
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	current, err := readConfigFile(root, name)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if (old == nil) != os.IsNotExist(err) || !bytes.Equal(current, old) {
		return errConfigChanged
	}
	return root.Rename(tmp, name)
}

func previousConfig(root *os.Root, filename string, raw []byte) error {
	const dir = ".mc-panel"
	if err := root.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	st, err := root.Lstat(dir)
	if err != nil || !st.IsDir() {
		return invalid("上一版副本需要普通的 .mc-panel 目录")
	}
	backup, err := root.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer backup.Close()
	actual, err := backup.Stat(".")
	if err != nil || !os.SameFile(st, actual) {
		return invalid("备份目录已变化")
	}
	name := filename + ".bak"
	old, err := readConfigFile(backup, name)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return replaceConfigFile(backup, name, old, raw, true)
}

func (p *panel) serveConfig(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.Path
	if !strings.HasPrefix(path, "/api/config/") {
		return false
	}
	if (path != "/api/config/properties" && path != "/api/config/lists") || r.URL.RawQuery != "" {
		panelError(w, 404, "配置接口不存在")
		return true
	}
	if edition := p.serverEdition(); edition != "java" && (edition != "bedrock" || path != "/api/config/properties") {
		panelError(w, 400, "当前服务端不支持这项配置")
		return true
	}
	var body object
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var ok bool
		body, ok = panelBody(w, r)
		if !ok {
			return true
		}
		if path == "/api/config/properties" {
			if !p.claim() {
				panelError(w, 409, errPanelBusy.Error())
				return true
			}
			defer p.release()
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		panelError(w, 405, "不支持的配置请求")
		return true
	}
	root, err := configRoot(p.game)
	var result any
	if err == nil {
		defer root.Close()
		if path == "/api/config/properties" {
			result, err = p.configProperties(root, body)
		} else {
			result, err = p.configLists(r.Context(), root, body)
		}
	}
	if err != nil {
		status := checkInput(err)
		if errors.Is(err, errConfigChanged) || errors.Is(err, errPanelBusy) {
			status = http.StatusConflict
		}
		panelError(w, status, err.Error())
	} else {
		panelJSON(w, 200, result)
	}
	return true
}
