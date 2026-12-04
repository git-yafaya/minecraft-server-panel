"""本机世界切换：新档启动并完成第一次保存后，才回收旧档。"""
import os
import re
import subprocess
import tempfile
import threading
import time
from pathlib import Path

LOCK = threading.Lock()
progress = ""


def settings(game):
    text = (game / "server.properties").read_text()
    props = dict(line.split("=", 1) for line in text.splitlines() if "=" in line and not line.startswith("#"))
    return {"name": props["level-name"], "view": props["view-distance"], "simulation": props["simulation-distance"]}


def change_properties(game, updates):
    path = game / "server.properties"
    text = path.read_text()
    for key, value in updates.items():
        text, count = re.subn(r"^" + re.escape(key) + r"=.*$", lambda _: key + "=" + value, text, flags=re.M)
        if count != 1:
            raise ValueError("配置项缺失或重复：" + key)
    with tempfile.NamedTemporaryFile(dir=game, delete=False, mode="w") as file:
        tmp = Path(file.name)
        try:
            file.write(text)
            file.flush()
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


def stop_world(game, folder, send, online):
    global progress
    running_stat = folder.stat()
    if not holder(folder).isdecimal() or not session_live() or not online():
        raise RuntimeError("请在当前世界正常运行时操作")
    progress = "正在保存世界并停服"
    send("stop")
    wait_for(lambda: not session_live() and not holder(folder), 120, "游戏服尚未退出，请查看日志")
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


def restart(game, expected, send, online, updates):
    global progress
    folder = current_folder(game, expected)
    previous = settings(game)
    stop_world(game, folder, send, online)
    try:
        change_properties(game, updates)
        progress = "正在重新载入 " + folder.name
        launch_world(game, folder, online)
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as err:
        if session_live() or holder(folder):
            raise
        change_properties(game, {"view-distance": previous["view"], "simulation-distance": previous["simulation"]})
        progress = "正在用原区块距离重新开服"
        launch_world(game, folder, online)
        raise RuntimeError("原存档已用原区块距离恢复运行：" + str(err)) from err
    progress = "区块距离已保存，当前存档已重新上线"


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


def start(game, expected, send, online, distances=None):
    global progress
    if not LOCK.acquire(blocking=False):
        raise ValueError("已有存档操作正在执行")
    try:
        current_folder(game, expected)
        progress = "准备保存并重启" if distances is not None else "准备切换存档"
        def work():
            global progress
            try:
                if distances is None:
                    reset(game, expected, send, online)
                else:
                    restart(game, expected, send, online, distances)
            except Exception as err:
                progress = "操作未完成：" + str(err)
            finally:
                LOCK.release()
        threading.Thread(target=work, daemon=True).start()
    except Exception:
        LOCK.release()
        raise
