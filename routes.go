package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type gameEntry struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Address  string `json:"address"`
	Note     string `json:"note"`
	Relay    string `json:"relay"`
}
type entrySettings struct {
	Revision int64       `json:"revision"`
	Title    string      `json:"title"`
	Note     string      `json:"note"`
	Entries  []gameEntry `json:"entries"`
}

func defaultEntries() entrySettings {
	return entrySettings{Title: "联机入口", Note: "Mac mini 经公网入口往返 · 每分钟更新", Entries: []gameEntry{
		{ID: "chengdu", Name: "成都", Provider: "腾讯云", Address: "132.232.207.124:25565", Relay: "tencent"},
		{ID: "zaozhuang", Name: "枣庄", Provider: "樱花", Address: "frp-art.com:28032", Relay: "sakura"},
	}}
}
func (p *panel) entrySettings() (entrySettings, error) {
	var revision int64
	var data sql.NullString
	err := p.db.QueryRow("SELECT revision,settings FROM entry_settings WHERE id=1").Scan(&revision, &data)
	if err != nil {
		return entrySettings{}, err
	}
	if !data.Valid {
		return defaultEntries(), nil
	}
	var settings entrySettings
	if err = json.Unmarshal([]byte(data.String), &settings); err != nil {
		return settings, err
	}
	settings.Revision = revision
	return settings, nil
}

var hostLabel = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
var entryID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

func gameAddress(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	problem := invalid("游戏地址请填写域名或 IP，可附端口，例如 mc.example.com:25565")
	if raw == "" || len(raw) > 260 {
		return "", problem
	}
	host, port := raw, "25565"
	if h, p, err := net.SplitHostPort(raw); err == nil {
		host, port = h, p
		if strings.HasPrefix(raw, "[") {
			if ip, e := netip.ParseAddr(h); e != nil || !ip.Is6() {
				return "", problem
			}
		}
	} else if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		host = raw[1 : len(raw)-1]
		if ip, e := netip.ParseAddr(host); e != nil || !ip.Is6() {
			return "", problem
		}
	}
	if ip, e := netip.ParseAddr(host); e == nil {
		if ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
			return "", problem
		}
		host = ip.String()
	} else {
		if len(host) > 253 || strings.Trim(host, "0123456789.") == "" {
			return "", problem
		}
		for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
			if !hostLabel.MatchString(label) {
				return "", problem
			}
		}
	}
	if len(port) == 0 || strings.Trim(port, "0123456789") != "" {
		return "", problem
	}
	n, e := strconv.ParseUint(port, 10, 16)
	if e != nil || n == 0 {
		return "", invalid("游戏端口须在 1–65535 之间")
	}
	return net.JoinHostPort(strings.ToLower(host), strconv.FormatUint(n, 10)), nil
}
func cleanEntryText(s string, limit int, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if (required && s == "") || utf8.RuneCountInString(s) > limit || strings.ContainsFunc(s, func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) }) {
		return "", invalid(fmt.Sprintf("请输入单行文字，最多 %d 个字", limit))
	}
	return s, nil
}
func (s *entrySettings) validate() error {
	var err error
	if s.Title, err = cleanEntryText(s.Title, 48, true); err != nil {
		return invalid("入口区域标题：" + err.Error())
	}
	if s.Note, err = cleanEntryText(s.Note, 240, false); err != nil {
		return invalid("区域说明：" + err.Error())
	}
	if s.Entries == nil {
		return invalid("缺少入口列表")
	}
	ids := map[string]bool{}
	bindings := map[string]bool{}
	for i := range s.Entries {
		entry := &s.Entries[i]
		if !entryID.MatchString(entry.ID) || ids[entry.ID] {
			return invalid("入口标识无效或重复，请重新打开编辑器")
		}
		ids[entry.ID] = true
		if entry.Name, err = cleanEntryText(entry.Name, 40, true); err != nil {
			return invalid(fmt.Sprintf("第 %d 个入口名称：%s", i+1, err))
		}
		if entry.Provider, err = cleanEntryText(entry.Provider, 48, false); err != nil {
			return invalid(entry.Name + "的线路标签：" + err.Error())
		}
		if entry.Note, err = cleanEntryText(entry.Note, 240, false); err != nil {
			return invalid(entry.Name + "的进服说明：" + err.Error())
		}
		if entry.Address, err = gameAddress(entry.Address); err != nil {
			return invalid(entry.Name + "：" + err.Error())
		}
		if entry.Relay != "" {
			if entry.Relay != "tencent" && entry.Relay != "sakura" {
				return invalid("未知的本机 frp 客户端")
			}
			if bindings[entry.Relay] {
				return invalid("同一本机客户端只能用于识别一个玩家入口，其他入口可选「不关联」")
			}
			bindings[entry.Relay] = true
		}
	}
	return nil
}
func (s entrySettings) relayNames() map[string]string {
	names := map[string]string{}
	for _, entry := range s.Entries {
		if entry.Relay != "" {
			names[entry.Relay] = entry.Name
		}
	}
	return names
}

var errEntryConflict = errors.New("入口设置已在其他页面修改。可载入最新设置后再编辑")

func (p *panel) saveEntries(b object) (entrySettings, error) {
	var s entrySettings
	raw, e := json.Marshal(b)
	if e != nil {
		return s, e
	}
	if _, ok := integer(b["revision"]); !ok {
		return s, invalid("缺少设置版本，请重新打开编辑器")
	}
	if json.Unmarshal(raw, &s) != nil || s.Revision < 0 {
		return s, invalid("入口设置格式无效")
	}
	if e = s.validate(); e != nil {
		return s, e
	}
	previous := s.Revision
	s.Revision++
	raw, e = json.Marshal(s)
	if e != nil {
		return s, e
	}
	p.routesMu.Lock()
	defer p.routesMu.Unlock()
	changed, e := p.db.Exec("UPDATE entry_settings SET revision=?,settings=? WHERE id=1 AND revision=?", s.Revision, string(raw), previous)
	if e != nil {
		return s, e
	}
	count, e := changed.RowsAffected()
	if e != nil {
		return s, e
	}
	if count == 0 {
		return s, errEntryConflict
	}
	valid := map[string]string{}
	for _, entry := range s.Entries {
		valid[entry.ID] = entry.Address
	}
	for id, probe := range p.routes {
		if valid[id] != probe.addr {
			delete(p.routes, id)
		}
	}
	return s, nil
}
func (p *panel) probeEntry(id string, force bool) (object, error) {
	// 加锁取出不可变的目标地址，网络往返期间允许其他入口测速和保存设置。
	lookup := func() (*routeProbe, error) {
		p.routesMu.Lock()
		defer p.routesMu.Unlock()
		settings, e := p.entrySettings()
		if e != nil {
			return nil, e
		}
		for _, entry := range settings.Entries {
			if entry.ID == id {
				probe := p.routes[id]
				if probe == nil || probe.addr != entry.Address {
					probe = &routeProbe{addr: entry.Address}
					p.routes[id] = probe
				}
				return probe, nil
			}
		}
		return nil, invalid("未知游戏入口")
	}
	probe, e := lookup()
	if e != nil {
		return nil, e
	}
	name := p.control.Status().PublicName
	if name == "" {
		props, err := p.serverProperties()
		if err != nil {
			return nil, err
		}
		name = motdName(props["motd"])
	}
	value := maps.Clone(probe.check(force, name))
	value["address"] = probe.addr
	return value, nil
}
