package main

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var listCommands = map[string][2]string{
	"whitelist": {"whitelist add", "whitelist remove"}, "ops": {"op", "deop"},
	"banned-players": {"ban", "pardon"}, "banned-ips": {"ban-ip", "pardon-ip"},
}

func loadGameList(root *os.Root, file string) ([]object, []byte, error) {
	raw, err := readConfigFile(root, file)
	if os.IsNotExist(err) {
		return []object{}, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var rows []object
	if decode(raw, &rows) != nil || rows == nil || slices.ContainsFunc(rows, func(row object) bool { return row == nil }) {
		return nil, nil, invalid("名单 JSON 格式无效：" + file)
	}
	return rows, raw, nil
}

func writeGameList(root *os.Root, list string, old []byte, rows []object) error {
	next, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
	return replaceConfigFile(root, list+".json", old, next, false)
}

func listView(rows []object, raw []byte) object {
	result := make([]object, 0, len(rows))
	for _, row := range rows {
		entry := object{}
		for _, k := range []string{"name", "uuid", "ip", "level", "reason", "created", "expires", "source"} {
			if v, ok := row[k]; ok {
				entry[k] = v
			}
		}
		result = append(result, entry)
	}
	return object{"entries": result, "revision": configRevision(raw)}
}

func canonicalUUID(value string) string {
	if len(value) == 36 {
		if value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
			return ""
		}
		value = strings.ReplaceAll(value, "-", "")
	}
	if len(value) != 32 {
		return ""
	}
	if _, err := hex.DecodeString(value); err != nil {
		return ""
	}
	return strings.ToLower(value[:8] + "-" + value[8:12] + "-" + value[12:16] + "-" + value[16:20] + "-" + value[20:])
}

// UUIDUtil.createOfflinePlayerUUID 使用 UTF-8 以及 Java 的 nameUUIDFromBytes（UUID v3）。
func offlineUUID(name string) string {
	id := md5.Sum([]byte("OfflinePlayer:" + name))
	id[6] = id[6]&0x0f | 0x30
	id[8] = id[8]&0x3f | 0x80
	return canonicalUUID(hex.EncodeToString(id[:]))
}

func lookupMojang(ctx context.Context, client *http.Client, base, name string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+url.PathEscape(name), nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", panelUserAgent())
	response, err := client.Do(req)
	if err != nil {
		return "", "", errors.New("无法联系 Mojang，请开服后再添加")
	}
	defer response.Body.Close()
	var profile struct{ ID, Name string }
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&profile) != nil ||
		!strings.EqualFold(profile.Name, name) || canonicalUUID(profile.ID) == "" {
		return "", "", invalid("未查到可核实的正版玩家，请开服后再添加")
	}
	return profile.Name, canonicalUUID(profile.ID), nil
}

func storedProfile(ctx context.Context, root *os.Root, props map[string]string, name string) (string, string, error) {
	rows, _, err := loadGameList(root, "usercache.json")
	if err != nil {
		return "", "", err
	}
	for _, row := range rows {
		if cached := str(row["name"]); strings.EqualFold(cached, name) {
			if id := canonicalUUID(str(row["uuid"])); id != "" {
				return cached, id, nil
			}
			return "", "", invalid("缓存中的玩家 UUID 无效，请开服后再添加")
		}
	}
	if strings.EqualFold(props["online-mode"], "false") {
		return name, offlineUUID(name), nil
	}
	const base = "https://api.minecraftservices.com/minecraft/profile/lookup/name/"
	return lookupMojang(ctx, &http.Client{Timeout: 5 * time.Second}, base, name)
}

func memberIndex(rows []object, list, target string) int {
	return slices.IndexFunc(rows, func(entry object) bool {
		if list == "banned-ips" {
			left, e := netip.ParseAddr(str(entry["ip"]))
			right, other := netip.ParseAddr(target)
			return e == nil && other == nil && left.Unmap() == right.Unmap()
		}
		return strings.EqualFold(str(entry["name"]), target)
	})
}

const javaBanTime = "2006-01-02 15:04:05 -0700"

func offlineListEntry(ctx context.Context, root *os.Root, list, target, reason, expiry string, level int) (object, error) {
	row := object{"ip": target}
	if list != "banned-ips" {
		raw, err := readConfigFile(root, "server.properties")
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		props := parsePropertyFile(raw).values
		name, id, err := storedProfile(ctx, root, props, target)
		if err != nil {
			return nil, err
		}
		row = object{"name": name, "uuid": id}
		if list == "ops" {
			if level == 0 {
				level, err = strconv.Atoi(props["op-permission-level"])
				if err != nil || level < 1 || level > 4 {
					level = 4
				}
			}
			row["level"], row["bypassesPlayerLimit"] = level, false
		}
	}
	if strings.HasPrefix(list, "banned-") {
		now := time.Now()
		expires := "forever"
		if expiry != "" {
			end, err := banExpiry(expiry)
			if err != nil {
				return nil, err
			}
			expires = end.Local().Format(javaBanTime)
		}
		if reason == "" {
			reason = "Banned by an operator."
		}
		row["created"], row["source"], row["expires"], row["reason"] = now.Format(javaBanTime), "Server", expires, reason
	}
	return row, nil
}

// 运行中只向游戏发指令，备份或开服期间也能封人；停服时直接改文件，才需要占用操作槽。
func (p *panel) configLists(ctx context.Context, root *os.Root, body object) (object, error) {
	if body == nil {
		all := object{}
		for list := range listCommands {
			rows, raw, err := loadGameList(root, list+".json")
			if err != nil {
				all[list] = object{"error": err.Error()}
			} else {
				view := listView(rows, raw)
				if err = p.showBanExpiry(list, view["entries"].([]object)); err != nil {
					return nil, err
				}
				all[list] = view
			}
		}
		return all, nil
	}
	list, action, target := str(body["list"]), str(body["action"]), str(body["target"])
	commands, ok := listCommands[list]
	if !ok || action != "add" && action != "remove" {
		return nil, invalid("名单操作无效")
	}
	if list == "banned-ips" {
		ip, err := netip.ParseAddr(target)
		if err != nil || ip.Zone() != "" {
			return nil, invalid("请输入有效的 IP 地址")
		}
		target = ip.Unmap().String()
	} else if !playerName.MatchString(target) {
		return nil, invalid("请输入有效的玩家名（最多 16 个字符）")
	}
	reason, expiry := str(body["reason"]), str(body["expires"])
	level, numericLevel := integer(body["level"])
	if _, supplied := body["level"]; supplied && (!numericLevel || level < 1 || level > 4 || list != "ops" || action != "add") {
		return nil, invalid("OP 权限等级需为 1–4")
	}
	if len(reason) > 512 || strings.ContainsFunc(reason, func(c rune) bool { return unicode.In(c, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) }) ||
		(reason != "" || expiry != "") && (!strings.HasPrefix(list, "banned-") || action != "add") {
		return nil, invalid("封禁原因须为一行，最多 512 字节")
	}
	file := list + ".json"
	rows, raw, err := loadGameList(root, file)
	if err != nil {
		return nil, err
	}
	if str(body["revision"]) != configRevision(raw) {
		return nil, errConfigChanged
	}
	index := memberIndex(rows, list, target)
	add := action == "add"
	if add == (index >= 0) {
		return nil, invalid("该条目已变化，请重新载入名单")
	}
	session, err := p.control.Session()
	if err != nil {
		return nil, err
	}
	status := p.control.Status()
	active := session || status.Online
	expected, ok := body["running"].(bool)
	if !ok || expected != active {
		return nil, invalid("开服状态已变化，请核对后重试")
	}
	if active {
		if !status.Online || !status.Managed || !session {
			return nil, invalid("请等待受管服务端就绪，或停服后修改名单")
		}
		if level != 0 {
			return nil, invalid("运行中只能按默认等级添加 OP，要指定等级请先停服")
		}
		var end time.Time
		if expiry != "" {
			if end, err = banExpiry(expiry); err != nil {
				return nil, err
			}
		}
		command := commands[0]
		if !add {
			command = commands[1]
		}
		command += " " + target
		if reason != "" {
			command += " " + reason
		}
		if err = p.control.Send(command); err != nil {
			return nil, err
		}
		err = waitFor(10*time.Second, "指令已发送，尚未确认名单更新，请刷新或查看控制台", func() (bool, error) {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			rows, raw, err = loadGameList(root, file)
			return err == nil && (memberIndex(rows, list, target) >= 0) == add, err
		})
		if err != nil {
			return nil, err
		}
		if err = p.forgetBan(list, target); err == nil && !end.IsZero() {
			err = p.rememberBan(list, target, rows, end)
		}
		if err != nil {
			return nil, err
		}
	} else {
		if !p.claim() {
			return nil, errPanelBusy
		}
		defer p.release()
		if err = p.requireStoppedForFiles(); err != nil {
			return nil, err
		}
		if add {
			entry, err := offlineListEntry(ctx, root, list, target, reason, expiry, level)
			if err != nil {
				return nil, err
			}
			if id := str(entry["uuid"]); id != "" && slices.ContainsFunc(rows, func(row object) bool { return strings.EqualFold(str(row["uuid"]), id) }) {
				return nil, invalid("该 UUID 已在名单中")
			}
			rows = append(rows, entry)
		} else {
			rows = slices.Delete(rows, index, index+1)
		}
		if err = p.requireStoppedForFiles(); err != nil {
			return nil, err
		}
		if err = writeGameList(root, list, raw, rows); err != nil {
			return nil, err
		}
		if err = p.forgetBan(list, target); err != nil {
			return nil, err
		}
		if rows, raw, err = loadGameList(root, file); err != nil {
			return nil, err
		}
	}
	view := listView(rows, raw)
	if err = p.showBanExpiry(list, view["entries"].([]object)); err != nil {
		return nil, err
	}
	if add {
		view["message"] = "已添加 " + target
		if active && expiry != "" {
			view["message"] = "已封禁 " + target + "，到期后由面板解封，届时请保持面板运行"
		}
	} else {
		view["message"] = "已移除 " + target
	}
	return view, nil
}
