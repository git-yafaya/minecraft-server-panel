"""本机 Minecraft 控制台，读取当前存档并通过现有 screen 会话发送命令。"""
import json
import os
import re
import socket
import sqlite3
import struct
import subprocess
import tempfile
import threading
import time
import unicodedata

import worlds
import backups
import joincheck
import diagnostics
from maintenance import EmptyRestart
import jvm
import monitor
import ranks
from functools import lru_cache
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from io import BytesIO
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

HERE = Path(__file__).resolve().parent
GAME = HERE.parent / "[1.21.1]新生异土服务端"
HISTORY_DB = HERE / "performance.sqlite3"
PORT = 8765
HOSTS = {f"127.0.0.1:{PORT}", f"localhost:{PORT}"}
COMMAND_LOCK = threading.Lock()
MAINTENANCE = EmptyRestart()
ROUTES = {"chengdu": ("132.232.207.124", 25565), "zaozhuang": ("frp-art.com", 28032)}
ROUTE_LOCKS = {key: threading.Lock() for key in ROUTES}
route_results = {}
ASSETS = {"/": ("index.html", "text/html"), "/app.css": ("app.css", "text/css"),
          "/monitor.js": ("monitor.js", "text/javascript"),
          "/console_tools.js": ("console_tools.js", "text/javascript"),
          "/rank_editor.js": ("rank_editor.js", "text/javascript"), "/app.js": ("app.js", "text/javascript")}


def read_varint(stream):
    value = 0
    for shift in range(0, 35, 7):
        byte = stream.read(1)
        if not byte:
            raise ValueError("服务器关闭了状态连接")
        value |= (byte[0] & 127) << shift
        if byte[0] < 128:
            return value
    raise ValueError("服务器返回的状态包格式异常")


def query_server(host, port, *, ping=False):
    # 两个公网入口和本机地址都使用单字节长度的短主机名。
    address = host.encode("ascii")
    packet = b"\x00\xff\x05" + bytes([len(address)]) + address + struct.pack(">H", port) + b"\x01"
    with socket.create_connection((host, port), timeout=4 if ping else 1.5) as conn, conn.makefile("rb") as stream:
        conn.sendall(bytes([len(packet)]) + packet + b"\x01\x00")
        size = read_varint(stream)
        if not 0 < size <= 2**20:
            raise ValueError("状态包大小异常")
        reply = BytesIO(stream.read(size))
        if read_varint(reply) != 0:
            raise ValueError("无效状态响应")
        data = json.loads(reply.read(read_varint(reply)))
        if ping:
            if not isinstance(data, dict) or "新生异土" not in json.dumps(data.get("description"), ensure_ascii=False):
                raise ValueError("入口未返回新生异土的服名")
            payload = b"\x01" + os.urandom(8)
            start = time.monotonic()
            conn.sendall(b"\x09" + payload)
            if read_varint(stream) != 9 or stream.read(9) != payload:
                raise ValueError("游戏服 Ping 回包异常")
            return round((time.monotonic() - start) * 1000, 1)
        return data


def probe_route(key, force):
    if not isinstance(key, str) or key not in ROUTES:
        raise ValueError("未知游戏入口")
    requested = time.monotonic()
    with ROUTE_LOCKS[key]:
        cached = route_results.get(key)
        if cached and requested - cached[0] < (1 if force else 60):
            return cached[1]
        try:
            result = {"online": True, "ms": query_server(*ROUTES[key], ping=True)}
        except TimeoutError:
            result = {"online": False, "error": "连接或回包超时"}
        except OSError:
            result = {"online": False, "error": "无法连接入口"}
        except ValueError as err:
            result = {"online": False, "error": str(err)}
        result["checked"] = int(time.time() * 1000)
        route_results[key] = time.monotonic(), result
        return result


def game_status():
    try:
        data = query_server("127.0.0.1", 25565)
        players = data["players"]
        return {"online": True, "count": players["online"], "limit": players["max"],
                "names": [p["name"] for p in players.get("sample", [])], "version": data["version"]["name"]}
    except (OSError, ValueError, KeyError):
        return {"online": False, "names": []}


def relay_ports():
    # frpc 名称相同，按正在使用该本地端口的进程和可执行文件区分。
    sockets = subprocess.run(
        ["/usr/sbin/lsof", "-nP", "-a", "-c", "frpc", "-iTCP:25565", "-sTCP:ESTABLISHED", "-Fpn"],
        capture_output=True, text=True, timeout=1)
    owners = {}
    pid = None
    for line in sockets.stdout.splitlines():
        if line.startswith("p"):
            pid = line[1:]
        match = re.fullmatch(r"n127\.0\.0\.1:(\d+)->127\.0\.0\.1:25565", line)
        if pid and pid.isdecimal() and match:
            owners[int(match[1])] = pid
    if not owners:
        return {}
    processes = subprocess.run(
        ["/bin/ps", "-ww", "-p", ",".join(set(owners.values())), "-o", "pid=,comm="],
        capture_output=True, text=True, timeout=1)
    routes = {}
    for line in processes.stdout.splitlines():
        fields = line.strip().split(None, 1)
        if len(fields) != 2:
            continue
        pid, path = fields
        if Path(path) == Path.home() / "Library/Application Support/frp-mc/frpc":
            routes[pid] = "成都"
        elif path.endswith("/SakuraLauncher.app/Contents/MacOS/natfrp-service.app/Contents/MacOS/frpc"):
            routes[pid] = "枣庄"
    return {port: routes[pid] for port, pid in owners.items() if pid in routes}


@lru_cache(maxsize=1)
def network_sample(path, mtime_ns):
    # 每份采样只查一次活动连接；半写入的文件会在下一次面板轮询时重试。
    with path.open() as file:
        rows = json.load(file)
        if os.fstat(file.fileno()).st_mtime_ns != mtime_ns:
            raise ValueError("玩家采样已更新")
    if not isinstance(rows, list) or not all(isinstance(row, dict) and isinstance(row.get("name"), str) for row in rows):
        raise ValueError("玩家采样格式异常")
    try:
        routes = relay_ports() if rows else {}
    except (OSError, subprocess.TimeoutExpired):
        routes = {}
    players = {}
    for row in rows:
        ms, port = row.get("ms"), row.get("port")
        players[row["name"]] = {"ms": ms if type(ms) is int and 0 < ms <= 2**31 - 1 else None,
                               "route": routes.get(port) if type(port) is int else None}
    return players


def fresh_network():
    path = GAME / "local/panel-player-network.json"
    try:
        stamp = path.stat().st_mtime_ns
        if 0 <= time.time_ns() - stamp < 15_000_000_000:
            return stamp // 1_000_000, network_sample(path, stamp)
    except (ValueError, OSError):
        pass
    return None, {}


@lru_cache(maxsize=1)
def resident_mib(folder, period):
    # 用当前世界的锁文件定位进程，避免把其他 Java 应用算进来。
    try:
        pid = worlds.holder(folder)
        if pid.isdecimal():
            result = subprocess.run(["/bin/ps", "-p", pid, "-o", "rss=,comm="],
                                    capture_output=True, text=True, timeout=2)
            fields = result.stdout.strip().split(None, 1)
            if len(fields) == 2 and fields[0].isdigit() and Path(fields[1]).name == "java":
                return int(fields[0]) / 1024
    except (OSError, subprocess.TimeoutExpired):
        pass
    return None


def performance_reading(folder, sample, active):
    return {"rssMiB": resident_mib(folder, int(time.monotonic() // 5)) if active else None,
            "tps": (sample or {}).get("tps"), "mspt": (sample or {}).get("mspt")}


def measure_history():
    try:
        name = worlds.settings(GAME)["name"]
        folder = GAME / name
        online = game_status()["online"]
        sample = worlds.world_sample(GAME, name) if online else None
        metrics = performance_reading(folder, sample, online or (folder / "session.lock").is_file())
        if metrics["tps"] is not None:
            metrics["tpsAt"] = sample["sampledAt"]
    except (OSError, KeyError, ValueError):
        metrics = {}
    metrics["networkAt"], metrics["network"] = fresh_network()
    return metrics


def panel_game_status():
    game = game_status()
    if game["online"]:
        stamp, players = fresh_network()
        if stamp is not None:
            game.update(names=list(players), count=len(players), network=players)
    return game


def log_update(path, cursor):
    try:
        with path.open("rb") as file:
            stat = os.fstat(file.fileno())
            ident = str(stat.st_ino)
            inode, _, pos = cursor.partition(":")
            offset = int(pos) if pos.isdigit() and len(pos) <= 20 else -1
            reset = inode != ident or not 0 <= offset <= stat.st_size
            if reset or stat.st_size - offset > 98304:
                reset = True
                offset = max(0, stat.st_size - 98304)
                file.seek(offset)
                if offset:
                    file.readline(98304)
            else:
                file.seek(offset)
            start = file.tell()
            raw = file.read(98304)
            complete = raw.rfind(b"\n") + 1
            lines = raw[:complete].decode("utf-8", "replace").splitlines()
            return {"cursor": f"{ident}:{start + complete}", "reset": reset, "lines": lines[-400:]}
    except FileNotFoundError:
        return {"cursor": "", "reset": True, "lines": []}


def command_for(body):
    if not isinstance(body, dict):
        raise ValueError("需要 JSON 对象")
    action = body.get("action")
    if action in ("op", "deop"):
        name = body.get("name")
        if not isinstance(name, str) or not re.fullmatch(r"[\w.-]{1,16}", name):
            raise ValueError("请输入有效的玩家昵称（最多 16 个字符）")
        return f"{action} {name}"
    if action != "command" or not isinstance(body.get("command"), str):
        raise ValueError("未知操作")
    command = body["command"]
    if any(unicodedata.category(c) in ("Cc", "Cf", "Zl", "Zp") for c in command):
        raise ValueError("每次只能发送一行命令")
    command = command.strip().removeprefix("/").strip()
    if not command or len(command.encode()) > 2048:
        raise ValueError("命令为空或超过 2048 字节")
    return command


def send_command(command):
    with COMMAND_LOCK:
        if not game_status()["online"]:
            raise RuntimeError("游戏服未响应，命令未发送")
        # 用 screen 寄存器逐字粘贴，保留坐标、引号、中文以及反斜杠。
        with tempfile.NamedTemporaryFile(dir="/tmp") as file:
            file.write((command + "\r").encode())
            file.flush()
            result = subprocess.run(["/usr/bin/screen", "-S", "tno-mc", "-p", "0", "-X", "eval",
                                     "readreg Z " + file.name, "paste Z", "register Z ''"],
                                    capture_output=True, timeout=3)
            if result.returncode:
                raise RuntimeError("游戏控制台会话 tno-mc 不可用")


class Panel(BaseHTTPRequestHandler):
    def response(self, status, value, mime="application/json", *, attachment=None):
        data = value if isinstance(value, bytes) else json.dumps(value, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", mime + "; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-store")
        if attachment:
            self.send_header("Content-Disposition", f'attachment; filename="{attachment}"')
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
        self.end_headers()
        self.wfile.write(data)

    def local_request(self):
        return self.headers.get("Host") in HOSTS

    def do_GET(self):
        if not self.local_request():
            return self.response(403, {"error": "仅允许本机访问"})
        url = urlsplit(self.path)
        if url.path == "/api/join-check.html":
            try:
                page = joincheck.export_page(GAME)
            except (OSError, ValueError) as err:
                return self.response(503, {"error": str(err)})
            return self.response(200, page, "text/html", attachment="minecraft-join-check.html")
        if url.path in ASSETS:
            filename, mime = ASSETS[url.path]
            return self.response(200, (HERE / filename).read_bytes(), mime)
        if url.path in ("/api/disconnect", "/api/player-history"):
            query = parse_qs(url.query, keep_blank_values=True)
            names = query.get("name", [])
            if len(names) != 1 or not re.fullmatch(r"[\w.-]{1,16}", names[0]):
                return self.response(400, {"error": "无效的玩家名"})
            try:
                if url.path == "/api/player-history":
                    minutes = query.get("minutes", ["15"])
                    if minutes not in (["15"], ["60"]):
                        return self.response(400, {"error": "请选择 15 分钟或 1 小时"})
                    result = monitor.player_history(HISTORY_DB, names[0], int(minutes[0]))
                else:
                    stamps = query.get("at", [])
                    if len(stamps) != 1 or not re.fullmatch(r"[0-9]{1,13}", stamps[0]):
                        return self.response(400, {"error": "无效的掉线时间"})
                    result = monitor.disconnect_detail(HISTORY_DB, int(stamps[0]), names[0])
            except (OSError, sqlite3.Error):
                return self.response(503, {"error": "暂时无法读取玩家采样"})
            if result is None:
                return self.response(404, {"error": "这条掉线记录已过期或不存在"})
            return self.response(200, result)
        if url.path == "/api/performance/warning":
            values = parse_qs(url.query, keep_blank_values=True).get("at", [])
            if len(values) != 1 or not re.fullmatch(r"[0-9]{1,13}", values[0]):
                return self.response(400, {"error": "无效的卡顿时间"})
            try:
                result = monitor.incident(HISTORY_DB, GAME / "logs/latest.log", int(values[0]))
            except (OSError, sqlite3.Error):
                return self.response(503, {"error": "暂时无法读取卡顿详情"})
            if result is None:
                return self.response(404, {"error": "这条卡顿记录已过期或不存在"})
            return self.response(200, result)
        if url.path == "/api/performance":
            try:
                values = parse_qs(url.query, keep_blank_values=True).get("minutes", ["60"])
                if len(values) != 1:
                    raise ValueError()
                result = monitor.history(HISTORY_DB, int(values[0]))
            except ValueError:
                return self.response(400, {"error": "请选择 15 分钟、1 小时或 24 小时"})
            except (OSError, sqlite3.Error):
                return self.response(503, {"error": "暂时无法读取性能记录"})
            return self.response(200, result)
        if url.path == "/api/state":
            try:
                operators = json.loads((GAME / "ops.json").read_text())
                query = parse_qs(url.query)
                cursor = query.get("cursor", [""])[0]
                world = worlds.settings(GAME)
                game = panel_game_status()
                game["processActive"] = game["online"] or worlds.session_live() or bool(worlds.holder(GAME / world["name"]))
                sample = worlds.world_sample(GAME, world["name"]) if game["online"] else None
                game["performance"] = performance_reading(GAME / world["name"], sample, game["processActive"])
                try:
                    world["heap"] = jvm.heap_values((GAME / "user_jvm_args.txt").read_text())
                except (ValueError, OSError):
                    world["heap"] = None
                world["hostMiB"] = jvm.HOST_MIB
                permissions = ranks.status(GAME, world["name"], game["online"])
                permissions["profiles"] = ranks.profiles(GAME, operators, permissions["members"])
                state = {"game": game, "ops": operators, "ranks": permissions, "maintenance": MAINTENANCE.snapshot(),
                         "world": {**world, "rules": sample["rules"] if sample else None,
                                   "busy": worlds.LOCK.locked(), "progress": worlds.progress},
                         "log": log_update(GAME / "logs/latest.log", cursor)}
                if query.get("disconnects") == ["1"]:
                    try:
                        state["disconnects"] = monitor.recent_disconnects(HISTORY_DB)
                    except (sqlite3.Error, OSError):
                        state["disconnects"] = None
                if query.get("backups") == ["1"]:
                    try:
                        state["backups"] = backups.listing(GAME)
                    except OSError:
                        state["backups"] = None
                return self.response(200, state)
            except (ValueError, OSError):
                return self.response(503, {"error": "暂时无法读取游戏数据"})
        self.response(404, {"error": "页面不存在"})

    def do_POST(self):
        if not self.local_request() or self.headers.get("Origin") != "http://" + self.headers.get("Host", ""):
            return self.response(403, {"error": "仅允许本机面板发起操作"})
        if self.path not in ("/api/action", "/api/probe"):
            return self.response(404, {"error": "接口不存在"})
        if self.headers.get_content_type() != "application/json":
            return self.response(415, {"error": "需要 JSON 请求"})
        try:
            length = int(self.headers.get("Content-Length", "0"))
            if not 0 < length <= 16384:
                raise ValueError("请求大小无效")
            body = json.loads(self.rfile.read(length))
            if self.path == "/api/probe":
                if not isinstance(body, dict):
                    raise ValueError("需要 JSON 对象")
                return self.response(200, probe_route(body.get("route"), body.get("force") is True))
            if isinstance(body, dict) and body.get("action") in ("start-server", "stop-server", "restart-server"):
                worlds.start(GAME, body.get("current"), worlds.power, send_command,
                             lambda: game_status()["online"], body["action"])
                return self.response(202, {"message": "服务器操作已受理"})
            if isinstance(body, dict) and body.get("action") == "schedule-empty-restart":
                MAINTENANCE.schedule(GAME, body.get("current"), send_command, game_status)
                return self.response(202, {"message": "已安排一次空服维护"})
            if isinstance(body, dict) and body.get("action") == "cancel-empty-restart":
                MAINTENANCE.cancel(body.get("id"))
                return self.response(200, {"message": "空服维护已取消"})
            if isinstance(body, dict) and body.get("action") == "profile-server":
                worlds.start(GAME, body.get("current"), diagnostics.capture, send_command, HISTORY_DB)
                return self.response(202, {"message": "已开始游戏线程采样"})
            if isinstance(body, dict) and body.get("action") == "save-rank":
                message = ranks.save(GAME, body, lambda: game_status()["online"])
                return self.response(200, {"message": message})
            if isinstance(body, dict) and body.get("action") == "save-rules":
                worlds.save_rules(GAME, body.get("current"), body.get("rules"), body.get("previous"), send_command)
                return self.response(200, {"message": "游戏规则已生效并保存"})
            if isinstance(body, dict) and body.get("action") == "save-startup":
                updates = worlds.distance_properties(body.get("view"), body.get("simulation"))
                heap = jvm.checked_heap(body.get("heap"))
                worlds.start(GAME, body.get("current"), worlds.restart, send_command, lambda: game_status()["online"],
                             updates, heap, body.get("fromOffline") is True)
                return self.response(202, {"message": "已开始应用启动设置"})
            if isinstance(body, dict) and body.get("action") == "save-distances":
                updates = worlds.distance_properties(body.get("view"), body.get("simulation"))
                worlds.start(GAME, body.get("current"), worlds.restart, send_command, lambda: game_status()["online"], updates)
                return self.response(202, {"message": "已开始保存并重启当前存档"})
            if isinstance(body, dict) and body.get("action") == "new-world":
                worlds.start(GAME, body.get("current"), worlds.reset, send_command, lambda: game_status()["online"])
                return self.response(202, {"message": "已开始切换存档"})
            if isinstance(body, dict) and body.get("action") in ("backup-world", "restore-world"):
                common = (send_command, lambda: game_status()["online"])
                if body["action"] == "backup-world":
                    worlds.start(GAME, body.get("current"), backups.backup, *common)
                    return self.response(202, {"message": "已开始备份当前存档"})
                ident = body.get("point")
                backups.point_path(GAME, ident)
                if type(body.get("wasOnline")) is not bool:
                    raise ValueError("请刷新后确认开服状态")
                worlds.start(GAME, body.get("current"), backups.restore, *common, ident, body["wasOnline"])
                return self.response(202, {"message": "正在校验所选恢复点"})
            if worlds.LOCK.locked():
                raise RuntimeError("正在执行存档操作，请稍后发送命令")
            command = command_for(body)
            send_command(command)
            self.response(200, {"message": "已发送 /" + command})
        except (ValueError, UnicodeError) as err:
            self.response(400, {"error": str(err)})
        except (RuntimeError, OSError, subprocess.TimeoutExpired) as err:
            self.response(HTTPStatus.SERVICE_UNAVAILABLE, {"error": str(err)})

    def log_message(self, *_):
        pass


if __name__ == "__main__":
    with ThreadingHTTPServer(("127.0.0.1", PORT), Panel) as server:
        threading.Thread(target=monitor.run, args=(HISTORY_DB, GAME / "logs/latest.log", measure_history),
                         name="performance-history", daemon=True).start()
        print(f"http://127.0.0.1:{PORT}", flush=True)
        server.serve_forever()
