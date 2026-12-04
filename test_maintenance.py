import sqlite3
import tempfile
import threading
import unittest
import zipfile
from pathlib import Path
from contextlib import closing
from unittest.mock import Mock, patch

import diagnostics
import maintenance
import monitor
import worlds


PROFILE = """Time span: 10000 ms
Tick span: 200 ticks
--- BEGIN PROFILE DUMP ---
[00] nextTickWait(200/1) - 80.00%/80.00%
[00] tick(200/1) - 20.00%/20.00%
[01] |   levels(200/1) - 75.00%/15.00%
[02] |   |   entities(200/1) - 66.67%/10.00%
[02] |   |   chunks(200/1) - 33.33%/5.00%
[01] |   connections(200/1) - 25.00%/5.00%
--- END PROFILE DUMP ---
"""


class MaintenanceTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.game = Path(temp.name)
        self.folder = self.game / "world"
        self.folder.mkdir()
        (self.game / "logs").mkdir()
        self.log = self.game / "logs/latest.log"
        self.log.touch()
        (self.folder / "level.dat").write_bytes(b"fixture")
        (self.game / "server.properties").write_text("level-name=world\nview-distance=16\nsimulation-distance=12\n")

    def test_idle_clock_restarts_after_join_and_only_launches_once(self):
        plan = maintenance.EmptyRestart()
        token, ticket = threading.Event(), "ticket"
        plan.state = {"id":ticket, "phase":"waiting"}
        clock = [0]
        waits = []
        def wait(_):
            waits.append(plan.snapshot()["message"])
            clock[0] += 20
            if clock[0] == 100:
                with self.log.open("a") as log:
                    log.write("[0512月2026 05:00:00.000] [Server thread/INFO] [net.minecraft.server.players.PlayerList/]: "
                              "ShortVisit[/127.0.0.1:42000] logged in with entity id 10 at (0, 64, 0)\n")
        def status():
            return {"online":True, "count": 1 if clock[0] == 40 else 0}
        with patch.object(token, "wait", side_effect=wait), patch("worlds.holder", return_value="10"), \
                patch("maintenance.time.monotonic", side_effect=lambda: clock[0]), patch("worlds.stop_world") as stop, \
                patch("worlds.launch_world") as launch:
            plan._watch(self.game, self.folder, "10", Mock(), status, ticket, token, (self.log.stat().st_ino,0))
        self.assertEqual(clock[0], 160)
        self.assertTrue(any("1 人在线" in text for text in waits))
        self.assertEqual(plan.snapshot()["phase"], "done")
        self.assertEqual(stop.call_args.kwargs["player_count"](), 0)
        launch.assert_called_once()
        self.assertFalse(worlds.LOCK.locked())

    def test_cancel_rejects_stale_tab_and_stale_worker_cannot_execute(self):
        plan = maintenance.EmptyRestart()
        sender = Mock(side_effect=AssertionError("no commands"))
        status = lambda: {"online":True, "count":2}
        with patch("worlds.holder", return_value="10"), patch("threading.Thread.start"):
            plan.schedule(self.game, "world", sender, status)
            ticket, token = plan.state["id"], plan.cancelled
            with self.assertRaises(ValueError):
                plan.cancel("stale")
            with self.assertRaises(ValueError):
                plan.schedule(self.game, "world", sender, status)
            plan.cancel(ticket)
            plan.schedule(self.game, "world", sender, status)
            plan._watch(self.game, self.folder, "10", sender, status, ticket, token, None)
            self.assertNotEqual(plan.state["id"], ticket)
            with patch("worlds.holder", return_value="11"):
                plan._watch(self.game, self.folder, "10", sender, status, plan.state["id"], plan.cancelled, None)
            self.assertEqual(plan.snapshot()["phase"], "cancelled")
        sender.assert_not_called()

    def test_game_command_vetoes_last_second_join(self):
        sent = []
        with patch("worlds.holder", return_value="10"), patch("worlds.session_live", return_value=True), \
                patch("worlds.wait_for", side_effect=lambda check, *_: check()):
            with self.assertRaises(worlds.PlayersJoined):
                worlds.stop_world(self.game, self.folder, sent.append, lambda:True, player_count=Mock(side_effect=[0,1]))
        self.assertEqual(sent, ["execute unless entity @a run stop"])

    def test_profile_leaf_shares_and_exact_overlap(self):
        root = self.game / "debug/profiling"
        root.mkdir(parents=True)
        with zipfile.ZipFile(root / "capture.zip", "w") as archive:
            archive.writestr("server/profiling.txt", PROFILE)
            archive.writestr("server/metrics/ticking.csv", "@tick,ticktime\n1,5.0E7\n2,1.12E8\n")
        events = ["[0512月2026 05:00:00.000] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: Started 10 second performance profiling run",
                  "[0512月2026 05:00:10.000] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: Stopped performance profiling after 10.00 second(s)",
                  "[0512月2026 05:00:15.000] [IO-Worker-1/INFO] [net.minecraft.server.MinecraftServer/]: Created debug report in capture.zip"]
        run = {}
        self.assertFalse(diagnostics.profile_events([events[0].replace("Started", "<Player> Started"),events[-1]],run))
        self.assertFalse(diagnostics.profile_events(events[:2], run))
        self.assertFalse(diagnostics.profile_events([events[-1].replace("capture.zip","../capture.zip")],run))
        self.assertTrue(diagnostics.profile_events(events[2:], run))
        database = self.game / "perf.sqlite3"
        with closing(sqlite3.connect(database)) as db, db:
            monitor.setup(db)
        summary = diagnostics.save_report(self.game, "world", database, run)
        self.assertEqual(summary["hot"][0], {"path":("levels","entities"), "share":50.0,"calls":200})
        self.assertEqual(len(summary["hot"]), 3)
        self.assertEqual((summary["longestMs"], summary["idlePct"]), (112.0, 80))
        now = run["end"] + 3000
        with closing(sqlite3.connect(database)) as db, db:
            monitor.record(db, now+1, {}, [(now,4000,80), (now+1,1,1)])
        self.assertEqual(len(monitor.history(database,15,now=now)["profiles"]),1)
        self.assertEqual(len(monitor.incident(database,self.game/"latest.log",now,now=now)["profiles"]),1)
        self.assertEqual(monitor.incident(database,self.game/"latest.log",now+1,now=now+1)["profiles"],[])
        with self.assertRaises(ValueError):
            diagnostics.read_profile("unrelated")
