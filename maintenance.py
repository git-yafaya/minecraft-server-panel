"""排队一次空服重启。等待期间继续玩，执行时与其他世界操作共用互斥锁。"""
import math
import threading
import time
import uuid

import monitor
import worlds

EMPTY_SECONDS = 60
POLL = 2
ACTIVE = {"waiting", "countdown", "restarting"}


class EmptyRestart:
    def __init__(self):
        self.lock = threading.Lock()
        self.state = {"phase": "idle", "message": "当前没有维护计划"}
        self.cancelled = None

    def snapshot(self):
        with self.lock:
            return self.state.copy()

    def schedule(self, game, name, send, status):
        folder = worlds.current_folder(game, name)
        log = (game / "logs/latest.log").stat()
        pid = worlds.holder(folder)
        if not pid.isdecimal() or not status()["online"] or worlds.LOCK.locked():
            raise RuntimeError("请等当前游戏服正常运行，且存档操作完成后再安排维护")
        with self.lock:
            if self.state["phase"] in ACTIVE:
                raise ValueError("已有空服维护计划")
            ticket = uuid.uuid4().hex
            cancel = threading.Event()
            self.cancelled = cancel
            self.state = {"id": ticket, "world": name, "phase": "waiting", "message": "正在核对游戏服人数"}
            threading.Thread(target=self._watch, args=(game, folder, pid, send, status, ticket, cancel, (log.st_ino, log.st_size)),
                             name="empty-restart", daemon=True).start()

    def cancel(self, ticket):
        with self.lock:
            if self.state.get("id") != ticket or self.state["phase"] not in ("waiting", "countdown"):
                raise ValueError("这次维护已结束或进入重启阶段，请刷新")
            self.cancelled.set()
            self.state.update(phase="cancelled", message="本次空服维护已取消")

    def _watch(self, game, folder, pid, send, status, ticket, cancel, cursor):
        def update(phase, message):
            with self.lock:
                if cancel.is_set() or self.state.get("id") != ticket:
                    return False
                self.state.update(phase=phase, message=message)
                return True

        def count():
            data = status()
            return data.get("count") if data["online"] else None

        deadline = None
        try:
            while not cancel.is_set():
                if worlds.settings(game)["name"] != folder.name or worlds.holder(folder) != pid:
                    update("cancelled", "存档或游戏进程已切换，原维护计划已取消")
                    return
                # 两次人数查询之间也可能有人很快进出，服务端的登录记录同样重置倒计时。
                cursor, _, connections = monitor.log_rows(game / "logs/latest.log", cursor)
                if any(reason is None for _, _, reason in connections):
                    deadline = None
                players = count()
                if players != 0:
                    deadline = None
                    update("waiting", "等待游戏服响应" if players is None else f"当前 {players} 人在线，等待大家离开")
                else:
                    now = time.monotonic()
                    if deadline is None:
                        deadline = now + EMPTY_SECONDS
                    remaining = math.ceil(deadline - now)
                    if remaining > 0:
                        update("countdown", f"当前空服，{remaining} 秒后保存并重启")
                    elif worlds.LOCK.acquire(blocking=False):
                        try:
                            if not update("restarting", "正在核对空服并重新载入当前存档"):
                                return
                            worlds.current_folder(game, folder.name)
                            if worlds.holder(folder) != pid:
                                raise RuntimeError("当前游戏进程已变化")
                            online = lambda: status()["online"]
                            worlds.stop_world(game, folder, send, online, player_count=count)
                            worlds.progress = "空服维护正在载入 " + folder.name
                            worlds.launch_world(game, folder, online)
                            worlds.progress = "空服维护完成，原存档已上线"
                            update("done", worlds.progress)
                            return
                        except worlds.PlayersJoined:
                            deadline = None
                            worlds.progress = "游戏服保持在线，重新等待空服"
                            update("waiting", worlds.progress)
                        finally:
                            worlds.LOCK.release()
                    else:
                        update("waiting", "已空服，等待当前服务器操作完成")
                cancel.wait(POLL)
        except Exception as err:
            update("error", "空服维护未完成：" + str(err))
