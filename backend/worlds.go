package main

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func worldSettings(props map[string]string) (map[string]string, error) {
	name, supplied := props["level-name"]
	if !supplied {
		name = "world"
	}
	// 存档名只能标识当前根目录下的普通子目录；启动外部配置的服务仍可使用进程控制。
	return map[string]string{"name": name, "view": props["view-distance"], "simulation": props["simulation-distance"]}, nil
}
func localWorldName(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name && !strings.ContainsAny(name, `/\`) && !strings.HasPrefix(name, ".") && !strings.ContainsRune(name, 0)
}
func (p *panel) settings() (map[string]string, error) {
	props, err := p.serverProperties()
	if err != nil {
		return nil, err
	}
	return worldSettings(props)
}
func (p *panel) currentWorld(expected string) error {
	s, e := p.settings()
	if e != nil {
		return e
	}
	if s["name"] != expected {
		return invalid("当前存档已变化，请刷新面板")
	}
	return nil
}
func (p *panel) folder(expected string) (string, error) {
	if err := p.currentWorld(expected); err != nil {
		return "", err
	}
	if p.serverEdition() != "java" || !localWorldName(expected) {
		return "", invalid("此服务端没有可安全操作的 Java 存档目录")
	}
	if err := p.pendingWorldRestore(); err != nil {
		return "", err
	}
	folder := filepath.Join(p.game, expected)
	_, err := requireFolder(folder)
	return folder, err
}

func (p *panel) checkedHeap(v any) (*heapConfig, error) {
	m, _ := v.(object)
	i, ok := integer(m["initialMiB"])
	x, yes := integer(m["maxMiB"])
	if !ok || !yes || i < 1 || x < i || x > p.hostMiB {
		return nil, invalid(fmt.Sprintf("内存须为整数 MiB，初始内存和上限均须在 1–%d MiB 范围内", p.hostMiB))
	}
	return &heapConfig{i, x}, nil
}
func distances(body object) (map[string]string, error) {
	view, v := integer(body["view"])
	sim, s := integer(body["simulation"])
	if !v || !s || view < 3 || sim < 3 || view > 32 || sim > 32 {
		return nil, invalid("视距和模拟距离都须为 3–32 的整数")
	}
	return map[string]string{"view-distance": strconv.Itoa(view), "simulation-distance": strconv.Itoa(sim)}, nil
}

var ruleKeys = []string{"mode", "difficulty", "keepInventory", "doFireTick", "mobGriefing", "protectExplosionBlocks", "allowFlight"}

func checkRules(src object) (object, error) {
	mode, difficulty := str(src["mode"]), str(src["difficulty"])
	if !slices.Contains([]string{"survival", "creative", "adventure", "spectator"}, mode) {
		return nil, invalid("请选择有效的默认游戏模式")
	}
	if !slices.Contains([]string{"peaceful", "easy", "normal", "hard"}, difficulty) {
		return nil, invalid("请选择有效的难度")
	}
	out := object{"mode": mode, "difficulty": difficulty}
	for _, k := range ruleKeys[2:] {
		v, present := src[k]
		if !present && k != "keepInventory" {
			continue
		}
		b, ok := v.(bool)
		if !ok {
			return nil, invalid("请选择有效的游戏规则开关")
		}
		out[k] = b
	}
	return out, nil
}

type worldReading struct {
	Rules       object
	At          time.Time
	TPS, MSPT   *float64
	SavedFlight *bool
}

func (p *panel) readWorld(name string, notBefore int64) worldReading {
	f, e := adapterFile(p.game, "local/panel-world-rules.json")
	if e != nil {
		return worldReading{}
	}
	defer f.Close()
	var data object
	stamp, e := stableJSONFile(f, notBefore, &data)
	if e != nil || str(data["world"]) != name {
		return worldReading{}
	}
	rules, e := checkRules(data)
	if e != nil {
		return worldReading{}
	}
	r := worldReading{Rules: rules, At: stamp, TPS: decimal(data["tps"]), MSPT: decimal(data["mspt"])}
	if b, ok := data["savedAllowFlight"].(bool); ok {
		r.SavedFlight = &b
	}
	return r
}
func ruleCommand(k string, v any) string {
	switch k {
	case "mode":
		return "defaultgamemode " + str(v)
	case "difficulty":
		return "difficulty " + str(v)
	case "allowFlight", "protectExplosionBlocks":
		bit := "0b"
		if v == true {
			bit = "1b"
		}
		return "data modify storage mc_panel:settings " + k + " set value " + bit
	default:
		return "gamerule " + k + " " + fmt.Sprint(v)
	}
}
func (p *panel) saveRules(body object) error {
	if !p.claim() {
		return errors.New("已有存档操作正在进行，请稍后保存")
	}
	defer p.release()
	name := str(body["current"])
	if _, e := p.folder(name); e != nil {
		return e
	}
	raw, _ := body["rules"].(object)
	rules, e := checkRules(raw)
	if e != nil {
		return e
	}
	before := p.readWorld(name, 0)
	current := before.Rules
	if current == nil {
		return errors.New("尚未读到当前世界的规则，请稍后保存")
	}
	previous, _ := body["previous"].(object)
	changed := []string{}
	expected := maps.Clone(current)
	for _, k := range ruleKeys {
		v, ok := rules[k]
		if !ok {
			continue
		}
		if _, ok = current[k]; !ok || !jsonEqual(current[k], previous[k]) {
			return invalid("服务端规则已更新，请核对面板上的当前值再保存")
		}
		expected[k] = v
		if current[k] != v {
			changed = append(changed, k)
		}
	}
	// 文件系统可能给相邻两次写入相同的时间戳，命令回执还须匹配变更后的实际规则。
	since := before.At.UnixNano()
	if _, has := rules["allowFlight"]; has && (len(changed) == 0 || (len(changed) == 1 && changed[0] == "allowFlight")) {
		if len(changed) > 0 {
			if e = p.control.Send(ruleCommand("allowFlight", rules["allowFlight"])); e != nil {
				return e
			}
		}
		e = waitFor(30*time.Second, "未确认飞行设置已生效并落盘，请查看服务端日志", func() (bool, error) {
			r := p.readWorld(name, since)
			return maps.Equal(r.Rules, expected) && r.SavedFlight != nil && *r.SavedFlight == rules["allowFlight"], nil
		})
	} else if len(changed) > 0 {
		f, err := followLog(p.logPath())
		if err != nil {
			return err
		}
		defer f.Close()
		for _, key := range changed {
			if e = p.control.Send(ruleCommand(key, rules[key])); e != nil {
				return e
			}
		}
		if e = p.control.Send("save-all flush"); e != nil {
			return e
		}
		saved := false
		e = waitFor(45*time.Second, "未确认全部规则生效并落盘", func() (bool, error) {
			err := f.lines(func(l string) { saved = saved || worldSaved(l) })
			return saved && maps.Equal(p.readWorld(name, since).Rules, expected), err
		})
	}
	if e != nil {
		return e
	}
	defaults := map[string]string{"gamemode": str(rules["mode"]), "difficulty": str(rules["difficulty"])}
	if v, ok := rules["allowFlight"]; ok {
		defaults["allow-flight"] = fmt.Sprint(v)
	}
	return p.properties(defaults)
}

var errPlayersJoined = errors.New("玩家已进服，重新等待空服")

const emptyStopCommand = "execute unless entity @a run stop"

// 大型整合包存盘可能要几分钟。等得太短会让重启停在停服，恢复也会半途而废。
const stopLimit = 10 * time.Minute

// 超过这么久还没停下来，页面才给出强制结束。
const stopPatience = 30 * time.Second

func (p *panel) waitStopped(check func() (bool, error)) error {
	began := time.Now()
	p.stopStalled.Store(false)
	return waitFor(stopLimit, "服务端 10 分钟内没有停下来，请到控制台查看日志，也可以强制结束", func() (bool, error) {
		done, err := check()
		if !done && err == nil && p.closing.Load() {
			return false, errors.New("面板已退出，服务端会自行停服，之后的操作没有执行")
		}
		if waited := time.Since(began); !done && err == nil && waited >= stopPatience {
			p.stopStalled.Store(true)
			p.setProgress(fmt.Sprintf("正在停服，服务端还没停下来，已等 %d 秒", int(waited.Seconds())))
		}
		if done {
			p.stopStalled.Store(false)
		}
		return done, err
	})
}

type forceStopper interface{ Kill() error }

// 停服卡住时的最后手段，不排队等操作槽。正在等停服的重启会接着开服。
func (p *panel) forceStop() error {
	game, ok := p.control.(forceStopper)
	if !ok {
		return invalid("当前服务端不支持强制结束")
	}
	if err := game.Kill(); err != nil {
		return err
	}
	p.stopStalled.Store(false)
	if !p.busy() {
		p.setProgress("服务端已强制结束")
	}
	p.forgetObserved()
	return nil
}

func (p *panel) stopWorld(folder string, onlyEmpty bool) error {
	before, e := requireFolder(folder)
	if e != nil {
		return e
	}
	pid, e := p.runtimePID(folder)
	if e != nil {
		return e
	}
	if pid == "" {
		return errors.New("请在服务端正常运行时操作")
	}
	cmd := "stop"
	if onlyEmpty {
		g := p.control.Status()
		if !g.Online || !g.PlayersKnown || g.Count != 0 {
			return errPlayersJoined
		}
		cmd = emptyStopCommand
	}
	p.setProgress("正在保存存档并停服")
	if e = p.control.Send(cmd); e != nil {
		return e
	}
	e = p.waitStopped(func() (bool, error) {
		live, e := p.control.Session()
		if e != nil {
			return false, e
		}
		if !live {
			pid, e := p.control.Holder(folder)
			return pid == "", e
		}
		if onlyEmpty {
			g := p.control.Status()
			if g.Online && g.Count > 0 {
				return false, errPlayersJoined
			}
		}
		return false, nil
	})
	if e != nil {
		return e
	}
	path, e := p.folder(filepath.Base(folder))
	if e != nil {
		return e
	}
	if !sameDir(path, before) {
		return errors.New("存档目录已变化，操作已停止")
	}
	return nil
}
func (p *panel) launchWorld(folder string) error {
	_, err := p.launchWorldAttempt(folder)
	return err
}

func (p *panel) launchWorldAttempt(folder string) (func() error, error) {
	p.stopStalled.Store(false)
	p.clearCrashRestartWait()
	if err := p.resetCrashStreak(); err != nil {
		return nil, err
	}
	var stop func() error
	p.startFailure.Store(nil)
	if g, ok := p.control.(*localGame); ok {
		id, err := g.launch(p.game)
		if id != "" {
			stop = func() error { return p.stopLaunchedWorld(id) }
		}
		if err != nil {
			return stop, err
		}
	} else {
		if err := p.control.Launch(p.game); err != nil {
			return nil, err
		}
		stop = func() error { return p.stopLaunchedWorld("") }
	}
	return stop, waitFor(420*time.Second, "开服超时，请到控制台查看日志", func() (bool, error) {
		live, e := p.control.Session()
		if e != nil {
			return false, e
		}
		if !live {
			return false, errors.New("服务端进程已退出，请查看开服日志")
		}
		pid, e := p.control.Holder(folder)
		if e != nil {
			return false, e
		}
		if !validPID(pid) || !p.control.Status().Online {
			return false, nil
		}
		if g, ok := p.control.(*localGame); ok && !g.ownsPID(pid) {
			return false, errors.New("无法核对新启动进程的存档锁归属")
		}
		return true, nil
	})
}

// 启动可能在世界锁或状态端口就绪前失败。只向刚刚创建的监管会话发送正常停服指令。
func (p *panel) stopLaunchedWorld(id string) error {
	live, err := p.control.Session()
	if err != nil || !live {
		return err
	}
	if g, ok := p.control.(*localGame); ok {
		state, err := g.managed("")
		if err != nil {
			return err
		}
		if id == "" || state.LaunchID != id {
			return errors.New("无法核对此次启动的游戏进程")
		}
		if _, err = g.supervisorCall(supervisorRequest{Command: g.stopCommand, CommandLaunchID: id}); err != nil {
			return err
		}
	} else {
		if !p.control.Status().Managed {
			return errors.New("无法核对此次启动的游戏进程")
		}
		if err = p.control.Send("stop"); err != nil {
			return err
		}
	}
	return p.waitStopped(func() (bool, error) {
		live, err := p.control.Session()
		return !live, err
	})
}
func (p *panel) power(name, action string) error {
	return p.performPower(name, action, false)
}
func (p *panel) performPower(name, action string, automatic bool) error {
	if err := p.currentWorld(name); err != nil {
		return err
	}
	if action != "stop-server" {
		if err := p.pendingWorldRestore(); err != nil {
			return err
		}
	}
	p.clearCrashRestartWait()
	live, err := p.control.Session()
	if err != nil {
		return err
	}
	if action == "start-server" {
		if live {
			return errors.New("游戏进程仍在运行")
		}
	} else if !live {
		// 页面还没刷新时服务端可能刚崩溃。点停服就是已经停好了，点重启就直接开服，不能只把自动重启取消掉。
		if action == "stop-server" {
			p.setProgress("服务端已停服")
			return nil
		}
	} else {
		cmd := "stop"
		if g, ok := p.control.(*localGame); ok {
			cmd = g.stopCommand
		}
		p.setProgress("正在停服")
		if err = p.control.Send(cmd); err != nil {
			return err
		}
		err = p.waitStopped(func() (bool, error) { live, err := p.control.Session(); return !live, err })
		if err != nil {
			return err
		}
		if action == "stop-server" {
			p.setProgress("服务端已停服")
			return nil
		}
	}
	if !automatic {
		if err = p.resetCrashStreak(); err != nil {
			return err
		}
	}
	p.setProgress("正在开服")
	p.stopStalled.Store(false)
	p.startFailure.Store(nil)
	if err = p.control.Launch(p.game); err != nil {
		reason := err.Error()
		p.startFailure.Store(&reason)
		return err
	}
	// 进程确认后即释放操作槽，长时间加载的整合包仍能从面板正常停服。
	p.setProgress("服务端进程已启动，可在控制台查看加载进度")
	return nil
}
func (p *panel) restartSettings(name string, updates map[string]string, heap *heapConfig, offline bool) error {
	folder, e := p.folder(name)
	if e != nil {
		return e
	}
	previous, e := p.settings()
	if e != nil {
		return e
	}
	var file startupHeap
	if heap != nil {
		file, e = p.readStartupHeap(heap)
		if e != nil {
			return e
		}
	}
	if offline {
		pid, e := p.runtimePID(folder)
		if e != nil {
			return e
		}
		if pid != "" {
			return errors.New("服务端状态已变化，请刷新后重新保存")
		}
	} else if e = p.stopWorld(folder, false); e != nil {
		return e
	}
	wrote := false
	var stopAttempt func() error
	apply := func() error {
		if heap != nil && !bytes.Equal(file.before, file.next) {
			if e := p.writeHeap(file, false); e != nil {
				return e
			}
			wrote = true
		}
		if len(updates) != 0 {
			if e := p.properties(updates); e != nil {
				return e
			}
		}
		p.setProgress("正在载入 " + name)
		stopAttempt, e = p.launchWorldAttempt(folder)
		return e
	}
	if cause := apply(); cause != nil {
		if stopAttempt != nil {
			if err := stopAttempt(); err != nil {
				return errors.Join(cause, err)
			}
		}
		pid, probeErr := p.runtimePID(folder)
		if probeErr != nil || pid != "" {
			return cause
		}
		if wrote {
			if e = p.writeHeap(file, true); e != nil {
				return errors.Join(cause, e)
			}
		}
		if len(updates) != 0 {
			if e = p.properties(map[string]string{"view-distance": previous["view"], "simulation-distance": previous["simulation"]}); e != nil {
				return errors.Join(cause, e)
			}
		}
		if offline {
			return wrap("启动失败，已恢复原配置", cause)
		}
		p.setProgress("正在用原启动设置重新开服")
		if e = p.launchWorld(folder); e != nil {
			return errors.Join(cause, e)
		}
		return wrap("原存档已用原启动设置恢复运行", cause)
	}
	p.setProgress("启动设置已保存，服务端已开服")
	return nil
}

// saveStartupOnly 只写入启动内存和区块距离，不改变服务端的运行状态。
func (p *panel) saveStartupOnly(name string, updates map[string]string, heap *heapConfig) error {
	if !p.claim() {
		return errors.New("已有存档操作正在进行，请稍后保存")
	}
	defer p.release()
	if _, e := p.folder(name); e != nil {
		return e
	}
	if heap != nil {
		file, e := p.readStartupHeap(heap)
		if e != nil {
			return e
		}
		if !bytes.Equal(file.before, file.next) {
			if e = p.writeHeap(file, false); e != nil {
				return e
			}
		}
	}
	if len(updates) != 0 {
		return p.properties(updates)
	}
	return nil
}

// worldSeed 接受空值或一行不超过 64 个字符的种子。
func worldSeed(v any) (string, error) {
	if v == nil {
		return "", nil
	}
	seed, ok := v.(string)
	seed = strings.TrimSpace(seed)
	if !ok || len([]rune(seed)) > 64 || strings.ContainsFunc(seed, func(c rune) bool { return unicode.In(c, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) }) {
		return "", invalid("种子须为一行，最多 64 个字符")
	}
	return seed, nil
}

func (p *panel) newWorld(name string, retire func(string) error) error {
	return p.newWorldWithSeed(name, "", retire)
}

// newWorldWithSeed 在运行中先停服；停服时直接生成新档，失败时只恢复原配置而不开服。
func (p *panel) newWorldWithSeed(name, seed string, retire func(string) error) (result error) {
	folders, e := p.worldFolders(name)
	if e != nil {
		return e
	}
	old, e := p.folder(name)
	if e != nil {
		return e
	}
	pid, e := p.runtimePID(old)
	if e != nil {
		return e
	}
	if e = p.checkWorldOwners(folders, pid); e != nil {
		return e
	}
	offline := pid == ""
	previousSeed := ""
	if seed != "" {
		props, err := p.serverProperties()
		if err != nil {
			return err
		}
		previousSeed = props["level-seed"]
	}
	targetName := time.Now().Format("world_20060102_150405")
	target := filepath.Join(p.game, targetName)
	for _, dim := range worldDimensions {
		if _, e = os.Lstat(target + dim.suffix); !os.IsNotExist(e) {
			return errors.New("新存档名已存在或无法访问：" + targetName + dim.suffix)
		}
	}
	if !offline {
		if e = p.stopWorld(old, false); e != nil {
			return e
		}
	}
	switched, savedNew := false, false
	var stopNew func() error
	defer func() {
		if result == nil || savedNew {
			return
		}
		restartOriginal := func() error {
			expected := name
			if switched {
				expected = targetName
			}
			if err := p.currentWorld(expected); err != nil {
				return err
			}
			if stopNew != nil {
				if err := stopNew(); err != nil {
					return err
				}
			}
			if live, err := p.control.Session(); err != nil || live {
				return errors.Join(err, errors.New("无法确认服务端已退出"))
			}
			if err := p.confirmFolders(name, folders); err != nil {
				return err
			}
			if err := p.checkWorldOwners(folders, ""); err != nil {
				return err
			}
			if switched {
				restore := map[string]string{"level-name": name}
				if seed != "" {
					restore["level-seed"] = previousSeed
				}
				if err := p.properties(restore); err != nil {
					return err
				}
			}
			if offline {
				return nil
			}
			return p.launchWorld(old)
		}
		if err := restartOriginal(); err != nil {
			result = wrap("新档未就绪，请核对原存档和进程", errors.Join(result, err))
		} else if offline {
			result = wrap("新档未就绪，已恢复原存档设置", result)
		} else {
			result = wrap("新档未就绪，已重新载入原存档", result)
		}
	}()
	next := map[string]string{"level-name": targetName}
	if seed != "" {
		next["level-seed"] = seed
	}
	if e = p.properties(next); e != nil {
		return e
	}
	switched = true
	p.setProgress("正在生成 " + targetName)
	if stopNew, e = p.launchWorldAttempt(target); e != nil {
		return e
	}
	p.setProgress("正在设置死亡不掉落并保存新档")
	kept, e := p.prepareNewWorld(target)
	if e != nil {
		return e
	}
	if _, e = p.folder(targetName); e != nil {
		return e
	}
	if pid, e := p.runtimePID(target); e != nil || pid == "" {
		return errors.New("新档运行状态已变化，已保留旧档")
	}
	if e = p.confirmFolders(name, folders); e != nil {
		return e
	}
	if e = p.checkWorldOwners(folders, ""); e != nil {
		return e
	}
	savedNew = true
	if e = p.retireWorldFolders(name, folders, retire); e != nil {
		return wrap("新档已开启，旧档归档未完成", e)
	}
	message := "新档已开启，旧档位置：" + retiredLocation
	if !kept {
		message += "。没能确认死亡不掉落已打开，可以在游戏规则里再开一次"
	}
	p.setProgress(message)
	return nil
}

// 1.21.11 起游戏规则改用下划线命名，旧名会被拒绝。
var keepInventoryNames = []string{"keepInventory", "keep_inventory"}
var keepInventoryOn = regexp.MustCompile(`^Gamerule (?:minecraft:)?(?:keepInventory|keep_inventory) is now set to: true$`)

// 落盘才算新档就绪。规则没设上只提醒，不为它丢掉已经生成好的世界。
func (p *panel) prepareNewWorld(target string) (bool, error) {
	f, e := followLog(p.logPath())
	if e != nil {
		return false, e
	}
	defer f.Close()
	kept := false
	for _, name := range keepInventoryNames {
		for _, cmd := range []string{"gamerule " + name + " true", "save-all flush"} {
			if e = p.control.Send(cmd); e != nil {
				return false, e
			}
		}
		saved := false
		// 游戏按顺序执行，看到存盘回执时规则的回执必然已经出来。
		e = waitFor(90*time.Second, "尚未确认新档已落盘，已保留旧档", func() (bool, error) {
			e := f.lines(func(line string) {
				if saved {
					return
				}
				kept = kept || serverSaidMatch(line, keepInventoryOn)
				saved = worldSaved(line)
			})
			return saved && exists(filepath.Join(target, "level.dat")), e
		})
		if e != nil || kept {
			return kept, e
		}
	}
	return kept, nil
}
