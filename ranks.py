"""在当前存档与本机游戏线程之间交接逐人指令授权。"""
import json
import time
import uuid

import worlds


def read_json(path, default=None):
    try:
        return json.loads(path.read_text())
    except (FileNotFoundError, ValueError):
        return default


def status(game, world, online):
    path = game / "local/panel-ranks.json"
    live = read_json(path) or {}
    if live.get("world") != world:
        live = {}
    ready = bool(online and live and 0 <= time.time() - path.stat().st_mtime < 15)
    if ready:
        message = "FTB Ranks 已连接"
    elif not online:
        message = "游戏服离线，开服后可修改指令权限"
    elif live:
        message = "等待游戏服同步 FTB Ranks，暂时无法保存"
    elif (game / "mods/ftb-ranks-neoforge-2101.1.5.jar").is_file():
        message = "FTB Ranks 已安装，等待游戏服加载并同步（首次需要正常重启）"
    else:
        message = "尚未连接 FTB Ranks"
    return {**live, "ready": ready, "message": message,
            "members": live.get("members", []), "catalog": live.get("catalog", {})}


def profiles(game, ops, members):
    # ops 与身份组比可能过期的昵称缓存优先。
    rows = [*(read_json(game / "usercache.json", []) or []), *ops, *members]
    return {row["uuid"]: row["name"] for row in rows}


def save(game, body, online):
    if not worlds.LOCK.acquire(blocking=False):
        raise RuntimeError("服务器操作正在进行，请稍后再试")
    try:
        world = worlds.current_folder(game, body.get("current")).name
        live = status(game, world, online())
        if not live["ready"] or live["session"] != body.get("session"):
            raise RuntimeError("FTB Ranks 尚未就绪或已重新加载，请重新打开授权窗口")
        ops = json.loads((game / "ops.json").read_text())
        owner = body.get("uuid")
        known = profiles(game, ops, live["members"])
        if not isinstance(owner, str) or owner not in known:
            raise ValueError("找不到这个玩家，请用已进过服的昵称")
        name = known[owner]
        member = next((m for m in live["members"] if m["uuid"] == owner), None)
        level = next((op["level"] for op in ops if op["uuid"] == owner), None)
        previous = [level, member["commands"] if member else None]
        if previous != body.get("previous"):
            raise ValueError("该玩家的权限刚刚发生变化，请重新打开")
        commands = body.get("commands")
        if (not isinstance(commands, list) or any(not isinstance(c, str) or c not in live["catalog"] for c in commands)
                or len(commands) != len(set(commands)) or (not commands and not member)):
            raise ValueError("请选择有效的指令，首次授权至少需要一条")
        if level is not None and body.get("replaceOp") is not True:
            raise ValueError("请确认将该玩家从 OP 切换为按指令授权")
        ticket = str(uuid.uuid4())
        request = {"ticket": ticket, "uuid": owner, "name": name, "world": world, "session": live["session"],
                   "previous": json.dumps(previous, separators=(",", ":")), "commands": sorted(commands),
                   "expires": int((time.time() + 9) * 1000)}
        path = game / "local/panel-rank-request.json"
        worlds.write_text_atomic(path, json.dumps(request))
        try:
            def confirmed():
                result = read_json(game / "local/panel-rank-result.json") or {}
                if result.get("ticket") != ticket:
                    return False
                if result.get("error"):
                    raise RuntimeError("授权未完成：" + result["error"])
                return True
            worlds.wait_for(confirmed, 12, "未收到游戏服确认，请刷新查看该玩家的实际权限")
        finally:
            path.unlink(missing_ok=True)
        if level is not None and any(op["uuid"] == owner for op in json.loads((game / "ops.json").read_text())):
            raise RuntimeError("FTB 授权已保存，但原 OP 仍在名单中，请重新打开核对")
        return f"{name} 的 {len(commands)} 条指令授权已保存" if commands else f"已移除 {name} 的面板指令授权"
    finally:
        worlds.LOCK.release()
