"""读取 Minecraft /perf 的游戏线程分段计时，等待同一次采样的日志与报告。"""
import csv
import io
import json
import math
import re
import sqlite3
import zipfile
from contextlib import closing

import monitor
import worlds

ROW = re.compile(r"^\[(\d+)\]\s+(?:\|\s+)*(.+?)\((\d+)/\d+\) - [\d.]+%/([\d.]+)%$")
LOG = re.compile(monitor.TIMESTAMP + r"\[([^\]]+)/INFO\] \[net\.minecraft\.server\.MinecraftServer/\]: (.+)$")


def read_profile(text):
    duration = re.search(r"^Time span: (\d+) ms$", text, re.M)
    ticks = re.search(r"^Tick span: (\d+) ticks$", text, re.M)
    if not duration or not ticks or int(ticks[1]) <= 0 or int(duration[1]) <= 0:
        raise ValueError("游戏性能报告缺少有效的采样时长或 tick 数")
    stack, leaves = [], {}
    tick, idle = None, None
    for line in text.split("--- END PROFILE DUMP ---", 1)[0].splitlines():
        row = ROW.fullmatch(line)
        if not row:
            continue
        depth, name, calls, total = int(row[1]), row[2], int(row[3]), float(row[4])
        if depth > len(stack) or not 0 <= total <= 100:
            raise ValueError("游戏性能报告中的层级或计时无效")
        stack[depth:] = [name]
        if depth == 0:
            if name == "tick":
                tick = total
            elif name == "nextTickWait":
                idle = total
        elif stack[0] == "tick":
            # 只排行互不包含的末级项目，父级和子级耗时不能相加。
            path = tuple(stack[1:])
            leaves.pop(path[:-1], None)
            leaves[path] = (total, calls)
    if tick is None:
        raise ValueError("游戏性能报告缺少 tick 计时")
    hot = sorted(leaves.items(), key=lambda item: -item[1][0])[:6]
    return {"durationMs": int(duration[1]), "ticks": int(ticks[1]), "tickPct": tick, "idlePct": idle,
            "hot": [{"path": path, "share": round(total / tick * 100, 1), "calls": calls}
                    for path, (total, calls) in hot if tick > 0 and total > 0]}


def archive_report(path):
    if path.is_symlink() or not path.is_file():
        raise ValueError("未找到对应的游戏性能报告")
    with zipfile.ZipFile(path) as archive:
        def content(name, limit):
            if archive.getinfo(name).file_size > limit:
                raise ValueError("游戏性能报告超过单次采样的读取上限")
            return archive.read(name).decode("utf-8")
        report = read_profile(content("server/profiling.txt", 16 * 1024 * 1024))
        intervals = csv.DictReader(io.StringIO(content("server/metrics/ticking.csv", 1024 * 1024)))
        values = [float(row["ticktime"]) / 1_000_000 for row in intervals]
        report["longestMs"] = round(max(values), 2) if values and all(math.isfinite(v) and v >= 0 for v in values) else None
        return report


def profile_events(lines, run):
    for line in lines:
        match = LOG.fullmatch(line.rstrip("\r\n"))
        if not match:
            continue
        thread, message = match[8], match[9]
        if thread == "Server thread":
            if message.startswith("Started 10 second performance profiling run"):
                run.clear()
                run["at"] = monitor.event_time(match)
            elif message.startswith("Stopped performance profiling after ") and run.get("at"):
                run["end"] = monitor.event_time(match)
            elif "profiling" in message.lower() and "already" in message.lower():
                raise RuntimeError("游戏服已有性能采样正在运行")
        elif run.get("end") and (name := re.fullmatch(r"Created debug report in ([^/\\\x00]{1,220}\.zip)", message)):
            run["file"] = name[1]
            return True
    return False


def save_report(game, name, database, run):
    data = archive_report(game / "debug/profiling" / run["file"])
    if run["end"] <= run["at"]:
        raise ValueError("采样开始和结束时间异常")
    data.update(at=run["at"], end=run["end"], world=name)
    with closing(sqlite3.connect(database)) as db, db:
        db.execute("INSERT OR REPLACE INTO profiles(at, ended, report) VALUES(?,?,?)",
                   (run["at"], run["end"], json.dumps(data, ensure_ascii=False)))
    return data


def capture(game, name, send, database):
    folder = worlds.current_folder(game, name)
    pid = worlds.holder(folder)
    if not pid.isdecimal():
        raise RuntimeError("请在游戏服正常运行时采样")
    worlds.progress = "正在采集 10 秒游戏线程计时"
    run = {}
    with (game / "logs/latest.log").open(errors="replace") as log:
        log.seek(0, 2)
        send("perf start")
        def finished():
            if profile_events(log.readlines(), run):
                return True
            if worlds.holder(folder) != pid:
                raise RuntimeError("游戏进程已切换，本次采样中止")
            if run.get("end"):
                worlds.progress = "游戏采样已结束，正在等候完整报告"
            return False
        worlds.wait_for(finished, 90, "未收到本次采样的完整报告，请查看控制台")
    save_report(game, name, database, run)
    worlds.progress = "卡顿诊断采样已保存"
