package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

func (p *panel) chunkyState(world string, online bool) object {
	state := object{"ready": false}
	switch {
	case !online:
		state["message"] = "等待游戏服上线后检测 Chunky"
	case !exists(filepath.Join(p.game, "kubejs/server_scripts/panel_chunky.js")):
		state["message"] = "此服未接入预生成。需要服务端 Chunky 和面板的 KubeJS 桥接脚本"
	default:
		var live object
		_, err := stableJSON(filepath.Join(p.game, "local/panel-chunky-status.json"), 0, &live)
		switch {
		case err != nil || live["world"] != world || str(live["session"]) == "" || (live["installed"] != true && live["installed"] != false):
			state["message"] = "等待游戏服同步 Chunky 状态"
		case live["installed"] == false:
			state["installed"] = false
			state["message"] = "服务端未安装 Chunky，无法预生成区块"
		case str(live["fault"]) != "":
			state["fault"] = live["fault"]
			state["message"] = "Chunky 未就绪：" + str(live["fault"])
		default:
			live["ready"], live["message"] = true, "Chunky 已连接"
			return live
		}
	}
	return state
}

func (p *panel) changeChunky(b object) error {
	world := str(b["current"])
	if !p.claim() {
		return errors.New("服务器操作正在进行，请稍后再试")
	}
	defer p.release()
	if _, e := p.folder(world); e != nil {
		return e
	}
	state := p.chunkyState(world, p.control.Status().Online)
	if state["ready"] != true {
		return errors.New(str(state["message"]))
	}
	if str(b["session"]) != state["session"] {
		return invalid("游戏服已重新加载，请刷新预生成状态")
	}
	req := object{"world": world, "session": state["session"], "action": b["action"]}
	switch b["action"] {
	case "start-chunky":
		x, okX := integer(b["x"])
		z, okZ := integer(b["z"])
		radius, okR := integer(b["radius"])
		const limit = 29999984
		if !okX || !okZ || !okR || radius < 1 || radius > limit ||
			x < radius-limit || x > limit-radius || z < radius-limit || z > limit-radius {
			return invalid("中心和半径须为整数，圆形区域须在主世界边界内")
		}
		req["x"], req["z"], req["radius"] = x, z, radius
	case "cancel-chunky":
		job, _ := state["job"].(map[string]any)
		if id := str(b["id"]); id == "" || id != job["id"] {
			return invalid("预生成计划已变化，请刷新")
		}
		req["id"] = b["id"]
	default:
		return invalid("未知预生成操作")
	}
	ticket, e := uniqueID()
	if e != nil {
		return e
	}
	req["ticket"], req["expires"] = ticket, time.Now().Add(9*time.Second).UnixMilli()
	data, e := json.Marshal(req)
	if e != nil {
		return e
	}
	path := filepath.Join(p.game, "local/panel-chunky-request.json")
	if e = atomicWrite(path, data); e != nil {
		return e
	}
	defer os.Remove(path)
	return waitFor(12*time.Second, "游戏服尚未确认，请查看预生成状态", func() (bool, error) {
		var result object
		if readJSON(filepath.Join(p.game, "local/panel-chunky-status.json"), &result) != nil ||
			result["session"] != state["session"] || result["ticket"] != ticket {
			return false, nil
		}
		if msg := str(result["error"]); msg != "" {
			return false, errors.New(msg)
		}
		return true, nil
	})
}

func chunkyActive(state object) bool {
	job, _ := state["job"].(map[string]any)
	switch job["phase"] {
	case "waiting", "running", "pausing", "paused":
		return true
	}
	return false
}

// 备份和预生成可能同时等到空服。用有期限的占用标记等区块写完，面板意外退出后也能自动续跑。
func (p *panel) holdChunky(world string) (func(), error) {
	state := p.chunkyState(world, true)
	if !chunkyActive(state) {
		return func() {}, nil
	}
	id, e := uniqueID()
	if e != nil {
		return nil, e
	}
	path := filepath.Join(p.game, "local/panel-chunky-backup.json")
	refresh := func() error {
		data, err := json.Marshal(object{"id": id, "world": world, "expires": time.Now().Add(time.Minute).UnixMilli()})
		if err != nil {
			return err
		}
		return atomicWrite(path, data)
	}
	if e = refresh(); e != nil {
		return nil, e
	}
	stop := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if err := refresh(); err != nil {
					p.setProgress("无法续期预生成暂停标记：" + err.Error())
					return
				}
			}
		}
	}()
	release := func() {
		close(stop)
		<-finished
		os.Remove(path)
	}
	p.setProgress("等待 Chunky 保存并暂停预生成")
	e = waitFor(90*time.Second, "Chunky 未确认暂停，本次备份已取消", func() (bool, error) {
		now := p.chunkyState(world, true)
		return now["ready"] == true && (now["backup"] == id || !chunkyActive(now)), nil
	})
	if e != nil {
		release()
		return nil, e
	}
	return release, nil
}
