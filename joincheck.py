"""只导出成功启动的 NeoForge 模组清单，日志和玩家信息留在本机。"""
import json
import re
from datetime import datetime
from pathlib import Path

HERE = Path(__file__).resolve().parent
MOD = re.compile(r"\s+(.+?)\s+(\S+)\s+\(([a-z][a-z0-9_]+)\)\s*")


def baseline(game):
    mods, in_list = {}, False
    with (game / "logs/latest.log").open(errors="replace") as log:
        for line in log:
            if line.strip() == "Mod List:":
                mods, in_list = {}, True
            elif in_list and (match := MOD.fullmatch(line)):
                name, version, mod_id = match.groups()
                mods[mod_id] = {"name": name, "version": version}
            elif line.startswith("["):
                in_list = False
                if (" [Server thread/INFO] [net.minecraft.server.dedicated.DedicatedServer/]: Done (" in line
                        and {"minecraft", "neoforge"} <= mods.keys()):
                    return {"mods": mods, "exported": datetime.now().astimezone().isoformat(timespec="seconds")}
    raise ValueError("当前日志还没有一次完整的 NeoForge 开服记录，请在正常开服完成后导出")


def export_page(game):
    data = json.dumps(baseline(game), ensure_ascii=False).replace("<", "\\u003c")
    template = (HERE / "joincheck.html").read_text()
    script = (HERE / "joincheck.js").read_text()
    return template.replace("/* JOINCHECK_SCRIPT */", script).replace("<!-- SERVER_MODS -->", data).encode()
