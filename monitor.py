"""本机游戏服的性能采样和服务器落后警告。"""
import gzip
import logging
import os
import re
import sqlite3
import time
import zlib
from collections import deque
from contextlib import closing
from datetime import datetime, timedelta
from itertools import islice

INTERVAL = 15
DAY = 86_400_000
WINDOWS = (15, 60, 1440)
INCIDENT_RADIUS = 120_000
CONTEXT_LINES = 30
WARNING = re.compile(
    r"^\[(\d{2})(\d{1,2})月(\d{4}) (\d{2}):(\d{2}):(\d{2})\.(\d{3})\] "
    r"\[Server thread/WARN\] \[net\.minecraft\.server\.MinecraftServer/\]: "
    r"Can't keep up! Is the server overloaded\? Running (\d{1,12})ms or (\d{1,12}) ticks behind$"
)


def warning_event(raw):
    if b"Can't keep up!" not in raw:
        return None
    match = WARNING.fullmatch(raw.decode("utf-8", "replace").rstrip("\r\n"))
    if not match:
        return None
    day, month, year, hour, minute, second, milli, delay, ticks = map(int, match.groups())
    try:
        at = int(datetime(year, month, day, hour, minute, second).timestamp()) * 1000 + milli
    except (ValueError, OverflowError):
        return None
    return at, delay, ticks


def warning_rows(path, cursor):
    events = []
    try:
        log = path.open("rb")
    except FileNotFoundError:
        return cursor, events
    with log:
        stat = os.fstat(log.fileno())
        offset = cursor[1] if cursor and cursor[0] == stat.st_ino and cursor[1] <= stat.st_size else 0
        log.seek(offset)
        for raw in log:
            if not raw.endswith(b"\n"):
                break
            offset += len(raw)
            event = warning_event(raw)
            if event:
                events.append(event)
    return (stat.st_ino, offset), events


def setup(db):
    db.executescript("""
        CREATE TABLE IF NOT EXISTS samples (at INTEGER PRIMARY KEY, tps REAL, mspt REAL, rssMiB REAL);
        CREATE TABLE IF NOT EXISTS warnings (at INTEGER PRIMARY KEY, behindMs INTEGER, ticks INTEGER);
    """)


def record(db, at, metrics, warnings):
    cutoff = at - DAY
    with db:
        db.execute("INSERT OR REPLACE INTO samples VALUES (?, ?, ?, ?)",
                   (at, metrics.get("tps"), metrics.get("mspt"), metrics.get("rssMiB")))
        db.executemany("INSERT OR IGNORE INTO warnings VALUES (?, ?, ?)",
                       (row for row in warnings if cutoff <= row[0] <= at))
        for table in ("samples", "warnings"):
            db.execute(f"DELETE FROM {table} WHERE at < ?", (cutoff,))


def run(path, log, measure):
    cursor = None
    while True:
        try:
            with closing(sqlite3.connect(path)) as db:
                setup(db)
                while True:
                    started = time.monotonic()
                    metrics = measure()
                    next_cursor, warnings = warning_rows(log, cursor)
                    record(db, time.time_ns() // 1_000_000, metrics, warnings)
                    # 只有落盘后才推进日志位置，面板重启时按时间戳去重。
                    cursor = next_cursor
                    time.sleep(max(0, INTERVAL - (time.monotonic() - started)))
        except (OSError, ValueError, sqlite3.Error) as error:
            logging.warning("性能记录暂时不可用：%s", error)
            time.sleep(INTERVAL)


def samples_between(db, start, end):
    return [dict(row) for row in db.execute("SELECT * FROM samples WHERE at BETWEEN ? AND ? ORDER BY at", (start, end))]


def history(path, minutes, *, now=None):
    if minutes not in WINDOWS:
        raise ValueError("请选择 15 分钟、1 小时或 24 小时")
    now = time.time_ns() // 1_000_000 if now is None else now
    span = (now - minutes * 60_000, now)
    with closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True)) as db, db:
        db.row_factory = sqlite3.Row
        db.execute("BEGIN")
        warnings = db.execute("SELECT * FROM warnings WHERE at BETWEEN ? AND ? ORDER BY at DESC LIMIT 20", span)
        total = db.execute("SELECT count(*) FROM warnings WHERE at BETWEEN ? AND ?", span).fetchone()[0]
        return {"samples": samples_between(db, *span), "warnings": [dict(row) for row in warnings],
                "warningCount": total, "interval": INTERVAL, "now": now}


def log_context(latest, event):
    day = datetime.fromtimestamp(event[0] / 1000).date()
    # 跨午夜轮换时，归档文件名和告警日期可能相差一天。
    candidates = [latest]
    for offset in (0, 1, -1):
        candidates.extend(sorted(latest.parent.glob(f"{day + timedelta(days=offset)}-*.log.gz"), reverse=True))
    for path in candidates:
        before = deque(maxlen=CONTEXT_LINES)
        try:
            with (gzip.open(path, "rb") if path.suffix == ".gz" else path.open("rb")) as stream:
                for raw in stream:
                    if not raw.endswith(b"\n"):
                        break
                    if warning_event(raw) == event:
                        after = [s[:4097] for s in islice(stream, CONTEXT_LINES) if s.endswith(b"\n")]
                        lines = [*before, raw, *after]
                        return {"source": path.name, "index": len(before), "lines": [
                            s[:4096].decode("utf-8", "replace").rstrip("\r\n") + ("…" if len(s) > 4096 else "")
                            for s in lines]}
                    before.append(raw[:4097])
        except (OSError, EOFError, zlib.error):
            continue
    return None


def incident(path, latest, at, *, now=None):
    now = time.time_ns() // 1_000_000 if now is None else now
    start, end = at - INCIDENT_RADIUS, at + INCIDENT_RADIUS
    with closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True)) as db, db:
        db.row_factory = sqlite3.Row
        db.execute("BEGIN")
        event = db.execute("SELECT at, behindMs, ticks FROM warnings WHERE at = ? AND at BETWEEN ? AND ?",
                           (at, now - DAY, now)).fetchone()
        if event is None:
            return None
        samples = samples_between(db, max(start, now - DAY), min(end, now))
        first = db.execute("SELECT min(at) FROM samples WHERE at BETWEEN ? AND ?", (now - DAY, now)).fetchone()[0]
    return {"warning": dict(event), "start": start, "end": end, "samples": samples, "firstSampleAt": first,
            "interval": INTERVAL, "now": now, "log": log_context(latest, tuple(event))}
