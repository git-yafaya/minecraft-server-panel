import gzip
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
            self.assertEqual(monitor.log_rows(path, None), (None, [], []))
            path.write_text(self.line.replace('thread/WARN', 'thread/INFO') +
                            self.line.replace("]: Can't", "]: <Alex> Can't") + self.line[:-8])
            cursor, events, _ = monitor.log_rows(path, None)
            self.assertEqual(events, [])
            with path.open('a') as log:
                log.write(self.line[-8:])
            end, events, _ = monitor.log_rows(path, cursor)
            self.assertEqual(events, [(self.at, 2201, 44)])
            self.assertEqual(monitor.log_rows(path, end), (end, [], []))
            path.rename(path.with_suffix('.old'))
            path.write_text(self.line)
            self.assertEqual(monitor.log_rows(path, end)[1], events)

    def test_disconnects_include_complete_server_events_and_deduplicate_rotated_logs(self):
        line = ("[0512月2026 01:52:13.624] [Server thread/INFO] [net.minecraft.server.network.ServerGamePacketListenerImpl/]: "
                "Alex lost connection: Flying is not enabled on this server\n")
        with tempfile.TemporaryDirectory() as tmp:
            log, path = Path(tmp) / 'latest.log', Path(tmp) / 'history.db'
            log.write_text(line.replace('Server thread/INFO', 'Worker thread/INFO') +
                           line.replace('ServerGamePacketListenerImpl', 'MinecraftServer') +
                           line.replace(']: Alex', ']: <Chat> Alex') + line[:-1])
            cursor, _, drops = monitor.log_rows(log, None)
            self.assertEqual(drops, [])
            with log.open('a') as file:
                file.write('\n' + line.replace('Alex lost', '小王 lost').replace('Flying is not enabled on this server', 'Timed out'))
            _, _, drops = monitor.log_rows(log, cursor)
            self.assertEqual(drops, [(self.at, 'Alex', 'Flying is not enabled on this server'), (self.at, '小王', 'Timed out')])
            archived = log.with_name('2026-12-05-1.log.gz')
            with gzip.open(archived, 'wt') as file:
                file.write(line)
            indexed, backfill = monitor.archived_disconnects(log, {}, self.at)
            self.assertEqual(backfill, drops[:1])
            self.assertEqual(monitor.archived_disconnects(log, indexed, self.at), (indexed, []))
            with closing(sqlite3.connect(path)) as db:
                monitor.setup(db)
                older = [(self.at - i * 1000, 'Alex', 'Disconnected') for i in range(1, 40)]
                monitor.record(db, self.at, {}, [], drops + backfill + older + [(self.at - monitor.DAY - 1, 'Old', 'Timed out')])
                history = monitor.recent_disconnects(path, now=self.at)
                self.assertEqual(history['total'], 41)
                self.assertEqual(len(history['events']), 30)
                self.assertEqual(history['events'][0]['reason'], drops[0][2])
                monitor.record(db, self.at + monitor.DAY + 1, {}, [])
                self.assertEqual(db.execute('SELECT count(*) FROM disconnects').fetchone()[0], 0)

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

    def test_incident_finds_exact_log_entry_across_rotation(self):
        with tempfile.TemporaryDirectory() as tmp:
            latest = Path(tmp) / 'latest.log'
            event = (self.at, 2201, 44)
            other = self.line.replace('.624]', '.625]')
            before = [f'before {i}\n' for i in range(40)]
            latest.write_text(other + ''.join(before) + self.line + 'after\nunfin')
            context = monitor.log_context(latest, event)
            self.assertEqual(context['source'], 'latest.log')
            self.assertEqual(context['index'], 30)
            self.assertEqual(context['lines'], [s.rstrip() for s in before[-30:]] + [self.line.strip(), 'after'])
            archive = latest.with_name('2026-12-05-1.log.gz')
            with gzip.open(archive, 'wt') as out:
                out.write(latest.read_text() + 'ished\n' + 'more\n' * 40)
            latest.write_text(other)
            archive.with_name('2026-12-05-2.log.gz').write_bytes(b'incomplete archive')
            archived = monitor.log_context(latest, event)
            self.assertEqual((archived['source'], archived['index'], len(archived['lines'])), (archive.name, 30, 61))
            self.assertEqual(archived['lines'][31:33], ['after', 'unfinished'])
            prior = archive.rename(archive.with_name('2026-12-04-1.log.gz'))
            self.assertEqual(monitor.log_context(latest, event)['source'], prior.name)
            self.assertIsNone(monitor.log_context(latest, (self.at, 2200, 44)))

    def test_incident_uses_only_nearby_samples_and_handles_missing_evidence(self):
        with tempfile.TemporaryDirectory() as tmp:
            path, latest = Path(tmp) / 'history.db', Path(tmp) / 'latest.log'
            radius = monitor.INCIDENT_RADIUS
            event = (self.at, 2201, 44)
            now = self.at + 4 * radius
            with closing(sqlite3.connect(path)) as db:
                monitor.setup(db)
                monitor.record(db, now, {'tps':20}, [event])
                missing = monitor.incident(path, latest, self.at, now=now)
                self.assertEqual(missing['samples'], [])
                self.assertEqual(missing['firstSampleAt'], now)
                self.assertIsNone(missing['log'])
                for offset in (-radius-1, -radius, -15_000, 0, radius, radius+1):
                    monitor.record(db, self.at + offset, {'mspt':14} if offset else {}, [])
            detail = monitor.incident(path, latest, self.at, now=now)
            self.assertEqual((detail['start'], detail['end']), (self.at-radius, self.at+radius))
            self.assertEqual([r['at'] - self.at for r in detail['samples']], [-radius, -15_000, 0, radius])
            self.assertIsNone(detail['samples'][2]['mspt'])
            self.assertEqual(detail['warning'], {'at':self.at, 'behindMs':2201, 'ticks':44})
            live = monitor.incident(path, latest, self.at, now=self.at)
            self.assertEqual(live['samples'][-1]['at'], self.at)
            self.assertIsNone(monitor.incident(path, latest, self.at + 1, now=now))
            self.assertIsNone(monitor.incident(path, latest, self.at, now=self.at + monitor.DAY + 1))
