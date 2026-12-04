import gzip
import json
import tempfile
import unittest
import zipfile
from pathlib import Path
from unittest.mock import Mock, patch

import backups
import joincheck
import worlds


class RecoveryTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.game = Path(temp.name) / "game"
        self.folder = self.game / "world"
        self.folder.mkdir(parents=True)
        (self.game / "logs").mkdir()
        (self.game / "logs/latest.log").touch()
        (self.game / "server.properties").write_text("level-name=world\nview-distance=16\nsimulation-distance=12\n")
        (self.folder / "level.dat").write_bytes(gzip.compress(b"\x0a\x00\x00\x0a\x00\x04Data\x00\x00"))
        (self.folder / "session.lock").write_bytes(b"lock")
        self.player = self.folder / "playerdata/test.dat"
        self.player.parent.mkdir()
        self.player.write_bytes(b"before")
        self.region = self.folder / "dimensions/example/moon/region/r.0.0.mca"
        self.region.parent.mkdir(parents=True)
        self.region.write_bytes(b"chunks")
        self.send = Mock(side_effect=AssertionError("unexpected game command"))
        self.offline = lambda: False

    def manual_point(self):
        with patch("worlds.session_live", return_value=False), patch("worlds.holder", return_value=""):
            backups.backup(self.game, "world", self.send, self.offline)
        return backups.listing(self.game)["points"][0]["id"]

    def test_offline_roundtrip_and_safety_point_preserve_latest_progress(self):
        ident = self.manual_point()
        self.player.write_bytes(b"current")
        self.region.unlink()
        (self.folder / "ftbteams").mkdir()
        (self.folder / "ftbteams/party.snbt").write_text("progress")
        with patch("worlds.session_live", return_value=False), patch("worlds.holder", return_value=""), patch("worlds.launch_world") as launch:
            backups.restore(self.game, "world", self.send, self.offline, ident, False)
        launch.assert_not_called()
        self.assertEqual(self.player.read_bytes(), b"before")
        self.assertEqual(self.region.read_bytes(), b"chunks")
        self.assertFalse((self.folder / "ftbteams").exists())
        points = backups.listing(self.game)["points"]
        self.assertEqual(len(points), 2)
        safety = next(p for p in points if p["reason"] == "before-restore")
        with zipfile.ZipFile(backups.point_path(self.game, safety["id"])) as archive:
            self.assertNotIn("session.lock", archive.namelist())
            self.assertEqual(archive.read("playerdata/test.dat"), b"current")
            self.assertEqual(archive.read("ftbteams/party.snbt"), b"progress")
        self.assertEqual(worlds.settings(self.game)["name"], "world")

    def test_online_backup_waits_for_new_flush_without_toggling_saves(self):
        message = "[now] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: Saved the game\n"
        path = self.game / "logs/latest.log"
        path.write_text(message)
        def send(cmd):
            self.assertEqual(cmd, "save-all flush")
            with path.open("a") as log:
                log.write(message)
        def wait(check, *_):
            self.assertTrue(check())
        with patch("backups.running", return_value="123"), patch("worlds.wait_for", side_effect=wait):
            backups.backup(self.game, "world", send, lambda: True)
        self.assertEqual(len(backups.listing(self.game)["points"]), 1)
        def no_new_confirmation(check, *_):
            self.assertFalse(check())
            raise RuntimeError("timeout")
        with patch("backups.running", return_value="123"), patch("worlds.wait_for", side_effect=no_new_confirmation):
            with self.assertRaisesRegex(RuntimeError, "timeout"):
                backups.backup(self.game, "world", lambda cmd: None, lambda: True)
        self.assertEqual(len(backups.listing(self.game)["points"]), 1)

    def test_failed_online_launch_switches_back_and_reopens_original(self):
        ident = self.manual_point()
        self.player.write_bytes(b"original when stopping")
        observed = []
        def start(*_):
            observed.append(self.player.read_bytes())
            if len(observed) == 1:
                raise RuntimeError("startup failed")
        with patch("backups.running", side_effect=["10", "10", ""]), patch("worlds.stop_world") as stop, \
                patch("worlds.launch_world", side_effect=start), patch("worlds.session_live", return_value=False), patch("worlds.holder", return_value=""):
            with self.assertRaisesRegex(RuntimeError, "原存档已保留"):
                backups.restore(self.game, "world", self.send, lambda: True, ident, True)
        stop.assert_called_once()
        self.assertEqual(observed, [b"before", b"original when stopping"])
        self.assertEqual(self.player.read_bytes(), observed[-1])
        self.assertEqual(len(backups.listing(self.game)["points"]), 2)

    def test_bad_archive_stale_confirmation_and_bad_id_never_stop_game(self):
        ident = self.manual_point()
        path = backups.point_path(self.game, ident)
        with patch("backups.running", return_value="10"), patch("worlds.stop_world") as stop:
            with self.assertRaisesRegex(RuntimeError, "状态已变化"):
                backups.restore(self.game, "world", self.send, lambda: True, ident, False)
            with zipfile.ZipFile(path, "a") as archive:
                archive.writestr("../outside.txt", "wrong")
            with self.assertRaisesRegex(ValueError, "无效的存档路径"):
                backups.restore(self.game, "world", self.send, lambda: True, ident, True)
            stop.assert_not_called()
            self.assertFalse((self.game / "outside.txt").exists())
        with self.assertRaises(ValueError):
            backups.point_path(self.game, "../world")
        path.write_bytes(b"broken")
        self.assertEqual(backups.listing(self.game), {"points": [], "damaged": 1})

    def test_mutating_copy_or_failed_safety_copy_cannot_replace_current_world(self):
        ident = self.manual_point()
        self.player.write_bytes(b"after")
        cp = backups.subprocess.run
        def changed(cmd, **kwargs):
            result = cp(cmd, **kwargs)
            self.player.write_bytes(self.player.read_bytes() + b"!")
            return result
        with patch("backups.subprocess.run", side_effect=changed), patch("backups.time.sleep"):
            with self.assertRaisesRegex(RuntimeError, "持续变化"):
                backups.write_point(self.game, self.folder, "manual")
        self.assertEqual(len(backups.listing(self.game)["points"]), 1)
        with patch("backups.running", return_value=""), patch("backups.write_point", side_effect=OSError("full")), \
                patch("worlds.session_live", return_value=False), patch("worlds.holder", return_value=""):
            with self.assertRaisesRegex(RuntimeError, "原存档已保留"):
                backups.restore(self.game, "world", self.send, self.offline, ident, False)
        self.assertEqual(self.player.read_bytes(), b"after!!!")
        self.assertEqual(len(backups.listing(self.game)["points"]), 1)

    def test_export_contains_only_successful_startup_manifest(self):
        log = self.game / "logs/latest.log"
        log.write_text("[start] --accessToken PRIVATE-ARG\n  Mod List:\n\t\tName Version (Mod Id)\n\n"
                       "\t\tMinecraft 1.21.1 (minecraft)\n\t\tNeoForge 21.1.265 (neoforge)\n"
                       "\t\tA </script> mod 2.0 (example)\n[game] later\n")
        with self.assertRaises(ValueError):
            joincheck.export_page(self.game)
        with log.open("a") as out:
            out.write("[now] [Server thread/INFO] [net.minecraft.server.dedicated.DedicatedServer/]: Done (2.1s)!\n"
                      "[game] Player PRIVATE-PLAYER joined the game\n")
        page = joincheck.export_page(self.game).decode()
        self.assertNotIn("PRIVATE-", page)
        self.assertNotIn("A </script>", page)
        self.assertNotIn("JOINCHECK_SCRIPT", page)
        self.assertIn("connect-src 'none'", page)
        payload = page.split('<script id="baseline" type="application/json">')[1].split("</script>")[0]
        self.assertEqual(json.loads(payload)["mods"]["example"], {"name": "A </script> mod", "version": "2.0"})
