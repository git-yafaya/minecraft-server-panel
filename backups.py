"""本机世界恢复点，完整校验后发布，停服后原子交换世界目录。"""
import ctypes
import gzip
import json
import os
import re
import shutil
import stat
import subprocess
import tempfile
import time
import uuid
import zipfile
from functools import lru_cache
from pathlib import Path

import worlds

POINT_ID = re.compile(r"[0-9]{8}-[0-9]{6}-[0-9a-f]{8}")


def storage(game):
    return game.parent / "存档恢复点"


def point_path(game, ident):
    if not isinstance(ident, str) or not POINT_ID.fullmatch(ident):
        raise ValueError("请选择有效的恢复点")
    path = storage(game) / (ident + ".zip")
    if path.is_symlink() or not path.is_file():
        raise ValueError("恢复点已移走或不存在，请重新选择")
    return path


def metadata(archive):
    info = json.loads(archive.comment)
    if (not isinstance(info, dict) or info.get("format") != 1
            or not isinstance(info.get("world"), str) or not re.fullmatch(r"[\w-]+", info["world"])
            or type(info.get("at")) is not int or info.get("reason") not in ("manual", "before-restore")
            or "level.dat" not in archive.namelist()):
        raise ValueError("恢复点信息不完整")
    return {k: info[k] for k in ("world", "at", "reason")}


@lru_cache(maxsize=128)
def point_info(path, stamp, size):
    with zipfile.ZipFile(path) as archive:
        return {**metadata(archive), "id": path.stem, "bytes": size}


def listing(game):
    points, damaged = [], 0
    for path in storage(game).glob("*.zip"):
        if path.is_symlink() or not POINT_ID.fullmatch(path.stem):
            continue
        try:
            st = path.stat()
            points.append(point_info(path, st.st_ctime_ns, st.st_size))
        except (OSError, ValueError, KeyError, zipfile.BadZipFile):
            damaged += 1
    return {"points": sorted(points, key=lambda item: item["at"], reverse=True), "damaged": damaged}


def world_files(folder):
    files = {}
    def visit(directory):
        for path in directory.iterdir():
            relative = path.relative_to(folder).as_posix()
            if relative == "session.lock":
                continue
            if "\\" in relative:
                raise ValueError("存档文件名中含有不支持的反斜杠")
            st = path.lstat()
            if stat.S_ISDIR(st.st_mode):
                visit(path)
            elif not stat.S_ISREG(st.st_mode):
                raise ValueError("存档含有链接或特殊文件，无法制作独立恢复点：" + relative)
            files[relative] = (st.st_ino, st.st_size, st.st_mtime_ns, st.st_ctime_ns)
    visit(folder)
    return files


def check_level(stream):
    with gzip.GzipFile(fileobj=stream) as data:
        if data.read(3) != b"\x0a\x00\x00":
            raise ValueError("level.dat 不是有效的世界数据")
        while data.read(65536):
            pass


def capture(folder, temp):
    # APFS 写时复制后再压缩。复制期间有模组写盘就重试，自动保存一直开启。
    for attempt in range(3):
        target = temp / ("world-" + str(attempt))
        try:
            before = world_files(folder)
            subprocess.run(["/bin/cp", "-cRp", str(folder), str(target)], capture_output=True, check=True, timeout=120)
            if before == world_files(folder):
                (target / "session.lock").unlink(missing_ok=True)
                return target, before.keys()
        except FileNotFoundError:
            pass
        except subprocess.CalledProcessError as err:
            if attempt == 2:
                raise RuntimeError("复制世界失败，请检查磁盘空间和存档目录") from err
        if attempt < 2:
            time.sleep(.3)
    raise RuntimeError("世界文件在复制期间持续变化，本次未生成恢复点，请稍后再试")


def write_point(game, folder, reason):
    base = storage(game)
    base.mkdir(mode=0o700, exist_ok=True)
    original = folder.stat()
    with tempfile.TemporaryDirectory(dir=base, prefix=".制作中-") as directory:
        temp = Path(directory)
        copy, paths = capture(folder, temp)
        if not os.path.samestat(original, worlds.current_folder(game, folder.name).stat()):
            raise RuntimeError("备份期间当前存档已变化，请重新备份")
        at = time.time_ns() // 1_000_000
        ident = time.strftime("%Y%m%d-%H%M%S") + "-" + uuid.uuid4().hex[:8]
        packed = temp / "world.zip"
        with zipfile.ZipFile(packed, "x", zipfile.ZIP_DEFLATED, compresslevel=1) as archive:
            for name in sorted(paths):
                archive.write(copy / name, name)
            archive.comment = json.dumps({"format": 1, "world": folder.name, "at": at, "reason": reason}).encode()
        with zipfile.ZipFile(packed) as archive:
            metadata(archive)
            if archive.testzip() is not None:
                raise ValueError("备份文件校验失败")
            with archive.open("level.dat") as level:
                check_level(level)
        final = base / (ident + ".zip")
        os.chmod(packed, 0o600)
        os.link(packed, final)
        return ident


def running(folder, online):
    pid = worlds.holder(folder)
    session = worlds.session_live()
    ready = online()
    if ready and session and pid.isdecimal():
        return pid
    if pid or session or ready:
        raise RuntimeError("游戏服正在启动或停止，请等状态稳定后再操作")
    return ""


def backup(game, expected, send, online):
    folder = worlds.current_folder(game, expected)
    original = folder.stat()
    pid = running(folder, online)
    if pid:
        worlds.progress = "正在等待游戏保存玩家和区块"
        with (game / "logs/latest.log").open(errors="replace") as log:
            log.seek(0, 2)
            send("save-all flush")
            saved = re.compile(r"^\[[^\]]+\] \[Server thread/INFO\] \[net\.minecraft\.server\.MinecraftServer/\]: Saved the game\s*$")
            worlds.wait_for(lambda: any(saved.match(line) for line in log.readlines()), 100, "未确认世界已落盘，本次备份已取消")
    worlds.progress = "正在复制并校验世界恢复点"
    if running(folder, online) != pid or not os.path.samestat(original, worlds.current_folder(game, expected).stat()):
        raise RuntimeError("游戏进程或当前存档已变化，请重新备份")
    write_point(game, folder, "manual")
    worlds.progress = "当前存档已备份并通过校验"


def unpack(path, target):
    with zipfile.ZipFile(path) as archive:
        metadata(archive)
        if sum(item.file_size for item in archive.infolist()) > shutil.disk_usage(target).free:
            raise ValueError("磁盘剩余空间不足，无法展开所选恢复点")
        for item in archive.infolist():
            name = item.filename.removesuffix("/")
            if ("\\" in name or any(part in ("", ".", "..") for part in name.split("/"))
                    or name.split("/")[0] == "session.lock" or stat.S_ISLNK(item.external_attr >> 16)):
                raise ValueError("恢复点含有无效的存档路径")
            dest = target / name
            if item.is_dir():
                dest.mkdir(parents=True, exist_ok=True)
                continue
            dest.parent.mkdir(parents=True, exist_ok=True)
            with archive.open(item) as src, dest.open("xb") as out:
                shutil.copyfileobj(src, out)
    with (target / "level.dat").open("rb") as level:
        check_level(level)


def swap_worlds(first, second):
    # macOS renamex_np(RENAME_SWAP) 同时交换两个目录，进程中断时原路径也始终完整。
    swap = ctypes.CDLL(None, use_errno=True).renamex_np
    if swap(os.fsencode(first), os.fsencode(second), 2) != 0:
        code = ctypes.get_errno()
        raise OSError(code, os.strerror(code))


def restore(game, expected, send, online, ident, was_online):
    source = point_path(game, ident)
    folder = worlds.current_folder(game, expected)
    original = folder.stat()
    pid = running(folder, online)
    if bool(pid) != was_online:
        raise RuntimeError("开服状态已变化，请核对后重新恢复")
    with tempfile.TemporaryDirectory(dir=game, prefix=".面板恢复-") as directory:
        staged = Path(directory) / "world"
        staged.mkdir()
        worlds.progress = "正在解包并校验所选恢复点"
        unpack(source, staged)
        if running(folder, online) != pid or not os.path.samestat(original, worlds.current_folder(game, expected).stat()):
            raise RuntimeError("当前世界或进程已变化，恢复已取消")
        if pid:
            worlds.stop_world(game, folder, send, online)
        swapped = False
        try:
            worlds.progress = "正在为恢复前的进度制作安全副本"
            write_point(game, folder, "before-restore")
            if running(folder, online) or not os.path.samestat(original, worlds.current_folder(game, expected).stat()):
                raise RuntimeError("世界被其他进程使用或已变化，恢复已取消")
            swap_worlds(folder, staged)
            swapped = True
            if pid:
                worlds.progress = "正在载入恢复后的世界"
                worlds.launch_world(game, folder, online)
        except Exception as err:
            if worlds.session_live() or worlds.holder(folder):
                raise RuntimeError("游戏进程仍在运行，请核对启动日志。恢复点列表保留了已完成的备份。") from err
            if swapped:
                swap_worlds(folder, staged)
            if pid:
                worlds.launch_world(game, folder, online)
            raise RuntimeError("恢复未完成，原存档已保留：" + str(err)) from err
    worlds.progress = "恢复完成，已保留恢复前的进度。" + ("游戏服已上线" if pid else "游戏服已停服，可按需开启")
