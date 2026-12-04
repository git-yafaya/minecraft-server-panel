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
            indexed, backfill = monitor.archived_connections(log, {}, self.at)
            self.assertEqual(backfill, drops[:1])
            self.assertEqual(monitor.archived_connections(log, indexed, self.at), (indexed, []))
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

    def test_disconnect_chart_uses_only_this_session_and_preserves_independent_tps(self):
        login = ("[0512月2026 01:52:13.624] [Server thread/INFO] [net.minecraft.server.players.PlayerList/]: "
                 "小王[/127.0.0.1:50100] logged in with entity id 12 at (0.0, 64.0, 1.0)\n")
        self.assertEqual(monitor.connection_event(login.encode()), (self.at, '小王', None))
        self.assertIsNone(monitor.connection_event(login.replace(']: 小王', ']: <Chat> 小王').encode()))
        with tempfile.TemporaryDirectory() as tmp, closing(sqlite3.connect(Path(tmp) / 'history.db')) as db:
            path, end = Path(tmp) / 'history.db', self.at + 60_000
            db.execute("CREATE TABLE samples (at INTEGER PRIMARY KEY, tps REAL, mspt REAL, rssMiB REAL)")
            db.execute("INSERT INTO samples VALUES (?, 12.5, NULL, NULL)", (self.at - 4444,))
            monitor.setup(db)
            def take(offset, ms, route):
                stamp = self.at + offset
                network = {'小王': {'ms':ms, 'route':route}, 'Alex': {'ms':900, 'route':'成都'}}
                monitor.record(db, stamp + 2000, {'networkAt':stamp, 'network':network, 'tps':19, 'tpsAt':stamp+1}, [])
            take(-45_000, 999, '枣庄')
            monitor.record(db, self.at, {}, [], [(self.at - 30_000, '小王', 'Timed out'), (self.at, '小王', None)])
            take(-15_000, 888, '成都')
            take(15_000, None, '成都')
            take(30_000, 43, '成都')
            take(30_000, 44, '枣庄')
            take(45_000, 58, None)
            take(61_000, 777, '枣庄')
            monitor.record(db, end + 2000, {'tpsAt':end - 500, 'tps':18.75}, [])
            monitor.record(db, end + 5000, {}, [], [(end, '小王', 'Timed out'), (end, 'NoData', 'Disconnected')])
            data = monitor.disconnect_detail(path, end, '小王', now=end + 5000)
            self.assertEqual((data['start'], data['end']), (end - 300_000, end))
            self.assertEqual([(r['at']-self.at, r['ms'], r['route']) for r in data['player']],
                             [(15_000, None, '成都'), (30_000, 43, '成都'), (45_000, 58, None)])
            self.assertTrue(any(r['at'] < self.at and r['tps'] == 19 for r in data['server']))
            self.assertIn({'at':self.at - 4444, 'tps':12.5}, data['server'])
            self.assertIn({'at':end - 500, 'tps':18.75}, data['server'])
            self.assertIn({'at':self.at + 30_001, 'tps':19}, data['server'])
            self.assertTrue(all(r['at'] <= end for r in data['server']))
            self.assertEqual(monitor.disconnect_detail(path, end, 'NoData', now=end+5000)['player'], [])
            self.assertIsNone(monitor.disconnect_detail(path, end, 'Alex', now=end+5000))
            self.assertIsNone(monitor.disconnect_detail(path, end, '小王', now=end+monitor.DAY+1))
            monitor.record(db, end + monitor.DAY + 80_000, {}, [])
            for table in ('player_samples', 'player_joins'):
                self.assertEqual(db.execute(f'SELECT count(*) FROM {table}').fetchone()[0], 0)

    def test_live_player_window_follows_reconnects_and_links_only_coincident_warnings(self):
        with tempfile.TemporaryDirectory() as tmp, closing(sqlite3.connect(Path(tmp) / 'history.db')) as db:
            path, end, name = Path(tmp) / 'history.db', self.at, '小王'
            monitor.setup(db)
            def observe(stamp, route, ms):
                monitor.record(db, stamp, {'tps':19, 'networkAt':stamp, 'network':{name:{'ms':ms, 'route':route}}}, [])
            monitor.record(db, end - 3_400_000, {}, [], [(end - 3_400_000, name, None)])
            observe(end - 3_200_000, '枣庄', 95)
            observe(end - 12_000, '枣庄', 83)
            alerts = [(end - 3_600_001, 2200, 44), (end - 1_800_000, 2650, 53), (end - 1000, 3100, 62)]
            monitor.record(db, end, {}, alerts)
            short = monitor.player_history(path, name, 15, now=end)
            long = monitor.player_history(path, name, 60, now=end)
            self.assertEqual((short['end'], short['closedAt'], len(short['player'])), (end, None, 1))
            self.assertEqual([r['ms'] for r in long['player']], [95, 83])
            self.assertEqual([w['at'] for w in short['warnings']], [end - 1000])
            self.assertEqual([w['at'] for w in long['warnings']], [end - 1000, end - 1_800_000])
            monitor.record(db, end + 30_000, {}, [(end + 2000, 4000, 80)], [(end, name, 'Timed out')])
            stopped = monitor.player_history(path, name, 15, now=end + 30_000)
            self.assertEqual((stopped['closedAt'], stopped['end'], stopped['warnings']), (end, end, short['warnings']))
            self.assertEqual(monitor.disconnect_detail(path, end, name, now=end + 30_000)['warnings'], short['warnings'])
            monitor.record(db, end + 31_000, {}, [], [(end + 31_000, name, None)])
            fresh = monitor.player_history(path, name, 60, now=end + 32_000)
            self.assertEqual((fresh['closedAt'], fresh['player']), (None, []))
            observe(end + 35_000, '成都', 45)
            reconnect = monitor.player_history(path, name, 60, now=end + 36_000)
            self.assertEqual(reconnect['player'], [{'at':end+35_000, 'route':'成都', 'ms':45}])
            db.execute('DELETE FROM player_joins WHERE at=?', (end+31_000,))
            db.commit()
            self.assertIsNone(monitor.player_history(path, name, 60, now=end+36_000)['closedAt'])
            self.assertEqual(monitor.player_history(path, '新玩家', 15, now=end)['player'], [])
            with self.assertRaises(ValueError):
                monitor.player_history(path, name, 24, now=end)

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
