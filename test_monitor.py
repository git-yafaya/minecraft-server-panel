import sqlite3
import tempfile
import unittest
from contextlib import closing
from datetime import datetime
from pathlib import Path

import monitor


class MonitorTests(unittest.TestCase):
    line = ("[0512月2026 01:52:13.624] [Server thread/WARN] [net.minecraft.server.MinecraftServer/]: "
            "Can't keep up! Is the server overloaded? Running 2201ms or 44 ticks behind\n")
    at = int(datetime(2026, 12, 5, 1, 52, 13).timestamp()) * 1000 + 624

    def test_log_cursor_rotation_partial_writes_and_false_positives(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'latest.log'
            self.assertEqual(monitor.warning_rows(path, None), (None, []))
            path.write_text(self.line.replace('thread/WARN', 'thread/INFO') +
                            self.line.replace("]: Can't", "]: <Alex> Can't") + self.line[:-8])
            cursor, events = monitor.warning_rows(path, None)
            self.assertEqual(events, [])
            with path.open('a') as log:
                log.write(self.line[-8:])
            end, events = monitor.warning_rows(path, cursor)
            self.assertEqual(events, [(self.at, 2201, 44)])
            self.assertEqual(monitor.warning_rows(path, end), (end, []))
            path.rename(path.with_suffix('.old'))
            path.write_text(self.line)
            self.assertEqual(monitor.warning_rows(path, end)[1], events)

    def test_retention_missing_samples_windows_and_deduplication(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'history.db'
            now = self.at
            with closing(sqlite3.connect(path)) as db:
                monitor.setup(db)
                monitor.record(db, now - monitor.DAY - 1, {'tps':10}, [(now - monitor.DAY - 1, 2000, 40)])
                monitor.record(db, now - 3_600_001, {'tps':18}, [])
                monitor.record(db, now - 15000, {'tps':20, 'rssMiB':3200}, [(now - 15000, 2201, 44)])
                monitor.record(db, now, {}, [(now - 15000, 2201, 44)])
                self.assertEqual(db.execute('SELECT count(*) FROM samples').fetchone()[0], 3)
            hour = monitor.history(path, 60, now=now)
            self.assertEqual([r['tps'] for r in hour['samples']], [20, None])
            self.assertEqual(hour['warningCount'], 1)
            self.assertEqual(hour['warnings'][0]['behindMs'], 2201)
            self.assertEqual(len(monitor.history(path, 1440, now=now)['samples']), 3)
            with self.assertRaises(ValueError):
                monitor.history(path, 120, now=now)

    def test_warning_count_includes_older_rows_beyond_display_limit(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'history.db'
            with closing(sqlite3.connect(path)) as db:
                monitor.setup(db)
                monitor.record(db, self.at, {}, [(self.at - n * 15000, 2500, 50) for n in range(25)])
            data = monitor.history(path, 15, now=self.at)
            self.assertEqual(data['warningCount'], 25)
            self.assertEqual(len(data['warnings']), 20)
            self.assertEqual(data['warnings'][0]['at'], self.at)
