"""本机世界切换：新档启动并完成第一次保存后，才回收旧档。"""
import json
import math
import os
import re
import subprocess
import tempfile
import threading
import time
from pathlib import Path

import jvm

LOCK = threading.Lock()
progress = ""


def settings(game):
    text = (game / "server.properties").read_text()
    props = dict(line.split("=", 1) for line in text.splitlines() if "=" in line and not line.startswith("#"))
    return {"name": props["level-name"], "view": props["view-distance"], "simulation": props["simulation-distance"]}


def change_properties(game, updates):
    path = game / "server.properties"
    original = path.read_text()
    text = original
    for key, value in updates.items():
        text, count = re.subn(r"^" + re.escape(key) + r"=.*$", lambda _: key + "=" + value, text, flags=re.M)
        if count == 0 and key == "allow-flight":
            text += ("" if text.endswith("\n") else "\n") + f"{key}={value}\n"
        elif count != 1:
            raise ValueError("配置项缺失或重复：" + key)
    if text != original:
        write_text_atomic(path, text)


def write_text_atomic(path, text):
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False, mode="w") as file:
        tmp = Path(file.name)
        try:
            file.write(text)
            file.flush()
            if path.exists():
                os.chmod(tmp, path.stat().st_mode & 0o777)
            os.replace(tmp, path)
        finally:
            tmp.unlink(missing_ok=True)


def current_folder(game, expected):
    name = settings(game)["name"]
    if name != expected or not re.fullmatch(r"[\w-]+", name):
        raise ValueError("当前存档已变化或目录名不受支持，请刷新面板")
    folder = game / name
    if folder.is_symlink() or not (folder / "level.dat").is_file():
        raise ValueError("无法确认当前世界目录")
    return folder


def holder(folder):
    return subprocess.run(["/usr/sbin/lsof", "-t", str(folder / "session.lock")],
                          capture_output=True, text=True, timeout=4).stdout.strip()


def wait_for(check, seconds, message):
    end = time.monotonic() + seconds
    while not check():
        if time.monotonic() >= end:
            raise RuntimeError(message)
        time.sleep(1)


def session_live():
    sessions = subprocess.run(["/usr/bin/screen", "-ls"], capture_output=True, text=True, timeout=4)
    return bool(re.search(r"\d+\.tno-mc\s", sessions.stdout))


class PlayersJoined(RuntimeError):
    pass


def stop_world(game, folder, send, online, *, player_count=None):
    global progress
    running_stat = folder.stat()
    if not holder(folder).isdecimal() or not session_live() or not online():
        raise RuntimeError("请在当前世界正常运行时操作")
    if player_count is not None and player_count() != 0:
        raise PlayersJoined("游戏服尚未确认空服")
    progress = "正在保存世界并停服"
    # 让游戏线程在实际执行 stop 的同一条指令内核对玩家，避免最后一刻进服的人被踢。
    send("stop" if player_count is None else "execute unless entity @a run stop")
    def exited():
        if not session_live() and not holder(folder):
            return True
        if player_count is not None and (player_count() or 0) > 0:
            raise PlayersJoined("玩家已进服，重新等待空服")
        return False
    wait_for(exited, 120, "游戏服尚未退出，请查看日志")
    if not os.path.samestat(current_folder(game, folder.name).stat(), running_stat):
        raise RuntimeError("存档目录已变化，操作已停止")


def launch_world(game, target, online):
    # 面板本身也运行在 screen 中，显式新建独立游戏会话。
    subprocess.run(["/usr/bin/screen", "-dmS", "tno-mc", str(game / "启动服务器.command")],
                   cwd=game, check=True, timeout=10)
    def ready():
        if not session_live():
            raise RuntimeError("游戏服进程已退出，请查看开服日志")
        return (target / "session.lock").exists() and bool(holder(target)) and online()
    wait_for(ready, 420, "游戏服启动超时，请查看开服日志")


def distance_properties(view, simulation):
    if any(type(value) is not int or not 3 <= value <= 32 for value in (view, simulation)):
        raise ValueError("视距和模拟距离都须为 3–32 的整数")
    return {"view-distance": str(view), "simulation-distance": str(simulation)}


def checked_rules(value):
    if not isinstance(value, dict) or value.get("mode") not in ("survival", "creative", "adventure", "spectator"):
        raise ValueError("请选择有效的默认游戏模式")
    if value.get("difficulty") not in ("peaceful", "easy", "normal", "hard"):
        raise ValueError("请选择有效的难度")
    if type(value.get("keepInventory")) is not bool:
        raise ValueError("请选择死亡不掉落的开关状态")
    rules = {key: value[key] for key in ("mode", "difficulty", "keepInventory")}
    for key in ("protectExplosionBlocks", "doFireTick", "mobGriefing", "allowFlight"):
        if key in value:
            if type(value[key]) is not bool:
                raise ValueError("保护选项必须是开关值")
            rules[key] = value[key]
    return rules


def world_sample(game, name, *, newer_than=0):
    try:
        with (game / "local/panel-world-rules.json").open() as file:
            modified = os.fstat(file.fileno()).st_mtime_ns
            if modified <= newer_than or not 0 <= time.time_ns() - modified < 15_000_000_000:
                return None
            sample = json.load(file)
            if os.fstat(file.fileno()).st_mtime_ns != modified:
                return None
        if isinstance(sample, dict) and sample.get("world") == name:
            result = {"rules": checked_rules(sample), "sampledAt": modified // 1_000_000}
            if type(sample.get("savedAllowFlight")) is bool:
                result["savedAllowFlight"] = sample["savedAllowFlight"]
            for metric in ("tps", "mspt"):
                number = sample.get(metric)
                if type(number) in (float, int) and math.isfinite(number) and number >= 0:
                    result[metric] = number
            return result
    except (ValueError, OSError):
        pass
    return None


def live_rules(game, name, *, newer_than=0):
    sample = world_sample(game, name, newer_than=newer_than)
    return sample["rules"] if sample else None


def save_rules(game, name, requested, previous, send):
    rules = checked_rules(requested)
    if not LOCK.acquire(blocking=False):
        raise RuntimeError("已有存档操作正在进行，请稍后保存")
    try:
        current_folder(game, name)
        current = live_rules(game, name)
        if current is None:
            raise RuntimeError("尚未读到当前世界的规则，请稍后保存")
        if not isinstance(previous, dict) or any(key not in current or current[key] != previous.get(key) for key in rules):
            raise ValueError("服务端规则已更新，请核对面板上的当前值再保存")
        commands = {"mode": "defaultgamemode " + rules["mode"], "difficulty": "difficulty " + rules["difficulty"],
                    "keepInventory": "gamerule keepInventory " + str(rules["keepInventory"]).lower()}
        for key in ("doFireTick", "mobGriefing"):
            if key in rules:
                commands[key] = f"gamerule {key} " + str(rules[key]).lower()
        for key in ("protectExplosionBlocks", "allowFlight"):
            if key in rules:
                value = "1b" if rules[key] else "0b"
                commands[key] = f"data modify storage mc_panel:settings {key} set value {value}"
        expected = {**current, **rules}
        changed = {key: cmd for key, cmd in commands.items() if rules[key] != current[key]}
        if "allowFlight" in rules and changed.keys() <= {"allowFlight"}:
            since = time.time_ns() if changed else 0
            if changed:
                send(changed["allowFlight"])
            def flight_saved():
                sample = world_sample(game, name, newer_than=since)
                return sample and sample["rules"] == expected and sample.get("savedAllowFlight") is rules["allowFlight"]
            wait_for(flight_saved, 30, "未确认飞行设置已生效并落盘，请查看面板当前值和服务端日志")
        elif changed:
            with (game / "logs/latest.log").open(errors="replace") as log:
                log.seek(0, 2)
                for command in changed.values():
                    send(command)
                send("save-all flush")
                sent_at = time.time_ns()
                saved = False
                def confirmed():
                    nonlocal saved
                    saved = saved or any("[net.minecraft.server.MinecraftServer/]: Saved the game" in line
                                         for line in log.readlines())
                    return saved and live_rules(game, name, newer_than=sent_at) == expected
                wait_for(confirmed, 45, "未确认全部规则生效并落盘，请核对面板当前值和控制台日志")
        defaults = {"gamemode": rules["mode"], "difficulty": rules["difficulty"]}
        if "allowFlight" in rules:
            defaults["allow-flight"] = str(rules["allowFlight"]).lower()
        change_properties(game, defaults)
    finally:
        LOCK.release()


def restart(game, expected, send, online, updates, heap=None, from_offline=False):
    global progress
    folder = current_folder(game, expected)
    previous = settings(game)
    args_path = game / "user_jvm_args.txt"
    old_args = new_args = None
    if heap is not None:
        old_args = args_path.read_text()
        new_args = jvm.replace_heap(old_args, heap)
    if from_offline:
        if session_live() or holder(folder) or online():
            raise RuntimeError("服务器状态已变化，请刷新后重新保存")
    else:
        stop_world(game, folder, send, online)
    wrote_args = False
    try:
        if new_args != old_args:
            if args_path.read_text() != old_args:
                raise RuntimeError("开服参数已被修改，请刷新后重试")
            write_text_atomic(args_path, new_args)
            wrote_args = True
        change_properties(game, updates)
        progress = "正在载入 " + folder.name
        launch_world(game, folder, online)
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as err:
        if session_live() or holder(folder):
            raise
        if wrote_args:
            write_text_atomic(args_path, old_args)
        change_properties(game, {"view-distance": previous["view"], "simulation-distance": previous["simulation"]})
        if from_offline:
            raise RuntimeError("启动失败，已恢复原配置：" + str(err)) from err
        progress = "正在用原启动设置重新开服"
        launch_world(game, folder, online)
        raise RuntimeError("原存档已用原启动设置恢复运行：" + str(err)) from err
    progress = "启动设置已保存，当前存档已上线"


def reset(game, expected, send, online):
    global progress
    old = current_folder(game, expected)
    old_stat = old.stat()
    target = game / time.strftime("world_%Y%m%d_%H%M%S")
    if target.exists() or target.is_symlink():
        raise ValueError("新存档名已存在，请稍后再试")
    stop_world(game, old, send, online)
    change_properties(game, {"level-name": target.name})
    progress = "正在生成 " + target.name
    launch_world(game, target, online)
    progress = "正在设置死亡不掉落并保存新档"
    log = game / "logs/latest.log"
    with log.open(errors="replace") as stream:
        stream.seek(0, 2)
        send("gamerule keepInventory true")
        send("save-all flush")
        confirmations = set()
        def saved():
            for line in stream.readlines():
                if " [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: " not in line:
                    continue
                if "keepInventory" in line and "true" in line:
                    confirmations.add("rule")
                if "Saved the game" in line:
                    confirmations.add("save")
            return len(confirmations) == 2 and (target / "level.dat").is_file()
        wait_for(saved, 90, "尚未确认新档规则和落盘，已保留旧档，请查看日志")
    if old.is_symlink() or not os.path.samestat(old.stat(), old_stat) or holder(old):
        raise RuntimeError("旧档目录或占用状态已变化，已保留旧档")
    subprocess.run(["/usr/bin/trash", str(old)], check=True, timeout=30)
    progress = "新档已开启，旧档已移到废纸篓"


def power(game, expected, send, online, action):
    global progress
    folder = current_folder(game, expected)
    if action == "start-server":
        if session_live() or holder(folder) or online():
            raise RuntimeError("游戏服进程仍在运行，请等待其完成启动或停服")
    elif action in ("stop-server", "restart-server"):
        stop_world(game, folder, send, online)
        if action == "stop-server":
            progress = "游戏服已停止，可从面板再次开服"
            return
    else:
        raise ValueError("未知的服务器操作")
    progress = "正在启动 " + folder.name
    launch_world(game, folder, online)
    progress = "当前存档已上线"


def start(game, expected, operation, *args):
    global progress
    if not LOCK.acquire(blocking=False):
        raise ValueError("已有服务器操作正在执行")
    try:
        current_folder(game, expected)
        progress = "正在准备操作"
        def work():
            global progress
            try:
                operation(game, expected, *args)
            except Exception as err:
                progress = "操作未完成：" + str(err)
            finally:
                LOCK.release()
        threading.Thread(target=work, daemon=True).start()
    except Exception:
        LOCK.release()
        raise
