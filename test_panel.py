from html.parser import HTMLParser
from io import BytesIO
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch
import panel
import jvm
import worlds


class PanelTests(unittest.TestCase):
    def test_dashboard_sections_are_reachable_and_share_one_roster(self):
        sections, routes, ids = [], set(), []
        parser = HTMLParser()

        def inspect(tag, attributes):
            attrs = dict(attributes)
            if 'id' in attrs:
                ids.append(attrs['id'])
            if tag == 'a' and attrs.get('href', '').startswith('#'):
                routes.add(attrs['href'][1:])
            if 'data-views' in attrs:
                views = set(attrs['data-views'].split())
                self.assertEqual('hidden' not in attrs, 'console' in views)
                sections.append(views)

        parser.handle_starttag = inspect
        parser.feed((panel.HERE / 'index.html').read_text())
        self.assertEqual(routes, set.union(*sections))
        self.assertIn({'console', 'access'}, sections)
        self.assertEqual(ids.count('players'), 1)
        self.assertEqual(len(ids), len(set(ids)))

    def test_actions(self):
        for action in ('op', 'deop'):
            self.assertEqual(panel.command_for(dict(action=action, name='Test_2')), action + ' Test_2')
        self.assertEqual(panel.command_for(dict(action='command', command='/list')), 'list')
        for body in [dict(action='op', name='@a'), dict(action='deop', name='a\rstop'),
                     dict(action='command', command='list\nstop'), dict(action='command', command=' / ')]:
            with self.assertRaises(ValueError):
                panel.command_for(body)

    @patch('panel.socket.create_connection')
    @patch('panel.os.urandom', return_value=b'12345678')
    def test_game_ping_checks_identity_and_echo(self, _, connect):
        conn = connect.return_value.__enter__.return_value
        for name, echo, valid in [('新生异土', b'12345678', True), ('其他服务器', b'12345678', False),
                                  ('新生异土', b'87654321', False)]:
            with self.subTest(name=name, echo=echo):
                status = panel.json.dumps({'description': {'text': name}}).encode()
                packet = bytes([len(status) + 2, 0, len(status)]) + status + b'\x09\x01' + echo
                conn.makefile.return_value = BytesIO(packet)
                if valid:
                    self.assertGreaterEqual(panel.query_server('localhost', 25565, ping=True), 0)
                    conn.sendall.assert_called_with(b'\x09\x0112345678')
                else:
                    with self.assertRaises(ValueError):
                        panel.query_server('localhost', 25565, ping=True)

    @patch.dict(panel.route_results, clear=True)
    @patch('panel.query_server', side_effect=[TimeoutError(), 35.5, 40])
    def test_independent_route_results_and_refresh(self, query):
        with self.assertRaises(ValueError):
            panel.probe_route('example.com', True)
        self.assertFalse(panel.probe_route('chengdu', False)['online'])
        self.assertEqual(panel.probe_route('zaozhuang', False)['ms'], 35.5)
        timestamp, result = panel.route_results['chengdu']
        panel.route_results['chengdu'] = timestamp - 10, result
        self.assertFalse(panel.probe_route('chengdu', False)['online'])
        self.assertEqual(panel.probe_route('chengdu', True)['ms'], 40)
        self.assertEqual(query.call_count, 3)

    @patch('panel.subprocess.run')
    def test_relay_ownership(self, run):
        sockets = ('p10\nn127.0.0.1:50100->127.0.0.1:25565\n'
                   'p22\nn127.0.0.1:50101->127.0.0.1:25565\n'
                   'p33\nn127.0.0.1:50102->127.0.0.1:25565')
        paths = (f'10 {Path.home()}/Library/Application Support/frp-mc/frpc\n'
                 '22 /Applications/SakuraLauncher.app/Contents/MacOS/natfrp-service.app/Contents/MacOS/frpc\n'
                 '33 /another/frpc')
        run.side_effect = [panel.subprocess.CompletedProcess([], 0, text) for text in (sockets, paths)]
        self.assertEqual(panel.relay_ports(), {50100: '成都', 50101: '枣庄'})

    def test_player_network_fallback_and_reconnect(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(panel, 'GAME', Path(directory)), \
                patch('panel.game_status', side_effect=lambda: {'online': True, 'count': 1, 'names': ['Alice']}), \
                patch('panel.relay_ports', return_value={50100: '枣庄'}):
            path = Path(directory) / 'local/panel-player-network.json'
            path.parent.mkdir()
            self.assertNotIn('network', panel.panel_game_status())
            path.write_text('[{"name":"Alice","ms":53,"port":50100}]')
            self.assertEqual(panel.panel_game_status()['network']['Alice'], {'ms': 53, 'route': '枣庄'})
            path.write_text('[{"name":"Alice","ms":null,"port":50101}]')
            panel.network_sample.cache_clear()
            self.assertEqual(panel.panel_game_status()['network']['Alice'], {'ms': None, 'route': None})
            panel.os.utime(path, (1, 1))
            self.assertNotIn('network', panel.panel_game_status())
            path.write_text('[')
            self.assertEqual(panel.panel_game_status()['names'], ['Alice'])

    def test_switch_targets_only_current_world(self):
        with tempfile.TemporaryDirectory() as tmp:
            game = Path(tmp)
            properties = game / 'server.properties'
            properties.write_text('level-name=world\nview-distance=12\nsimulation-distance=10\nfoo=bar\n')
            old = game / 'world'
            old.mkdir()
            (old / 'level.dat').touch()
            self.assertEqual(worlds.current_folder(game, 'world'), old)
            with self.assertRaises(ValueError):
                worlds.current_folder(game, 'stale')
            worlds.change_properties(game, {'view-distance': '16', 'simulation-distance': '12'})
            self.assertEqual(worlds.settings(game), {'name': 'world', 'view': '16', 'simulation': '12'})
            self.assertIn('foo=bar', properties.read_text())
            before = properties.read_text()
            with self.assertRaises(ValueError):
                worlds.change_properties(game, {'level-name': 'other', 'missing': '1'})
            self.assertEqual(properties.read_text(), before)
            old.rename(game / 'other')
            old.symlink_to(game / 'other')
            with self.assertRaises(ValueError):
                worlds.current_folder(game, 'world')

    def test_save_live_rules_and_detect_stale_requests(self):
        current = dict(mode='survival', difficulty='hard', keepInventory=True,
                       doFireTick=True, mobGriefing=True, protectExplosionBlocks=False, allowFlight=False)
        desired = dict(mode='adventure', difficulty='normal', keepInventory=False,
                       doFireTick=False, mobGriefing=False, protectExplosionBlocks=True, allowFlight=True)
        with tempfile.TemporaryDirectory() as tmp:
            game = Path(tmp)
            for directory in ('world', 'logs', 'local'):
                (game / directory).mkdir()
            (game / 'world/level.dat').touch()
            log = game / 'logs/latest.log'
            log.touch()
            props = game / 'server.properties'
            props.write_text('level-name=world\nview-distance=16\nsimulation-distance=12\ngamemode=survival\ndifficulty=hard\n')
            sample = game / 'local/panel-world-rules.json'
            sample.write_text(panel.json.dumps(dict(world='world', **current)))
            self.assertIsNone(worlds.live_rules(game, 'another'))
            sent = []
            def send(command):
                sent.append(command)
                if command == 'save-all flush':
                    with log.open('a') as file:
                        file.write('[net.minecraft.server.MinecraftServer/]: Saved the game\n')
            def wait(check, seconds, message):
                self.assertFalse(check())
                import time
                time.sleep(0.002)
                sample.write_text(panel.json.dumps(dict(world='world', **desired)))
                self.assertTrue(check())
            with patch('worlds.wait_for', side_effect=wait):
                with self.assertRaises(ValueError):
                    worlds.save_rules(game, 'world', desired, desired, send)
                worlds.save_rules(game, 'world', desired, current, send)
            self.assertEqual(sent, ['defaultgamemode adventure', 'difficulty normal',
                                    'gamerule keepInventory false', 'gamerule doFireTick false',
                                    'gamerule mobGriefing false',
                                    'data modify storage mc_panel:settings protectExplosionBlocks set value 1b',
                                    'data modify storage mc_panel:settings allowFlight set value 1b',
                                    'save-all flush'])
            self.assertIn('gamemode=adventure', props.read_text())
            self.assertIn('difficulty=normal', props.read_text())
            self.assertIn('allow-flight=true\n', props.read_text())
            for bad in (dict(desired, mode='creative @a'), dict(desired, difficulty='unknown'),
                        dict(desired, keepInventory='false'), dict(desired, protectExplosionBlocks=1),
                        dict(desired, allowFlight='false')):
                with self.assertRaises(ValueError):
                    worlds.checked_rules(bad)
            panel.os.utime(sample, (1, 1))
            self.assertIsNone(worlds.live_rules(game, 'world'))

    def test_flight_only_save_waits_for_live_and_persisted_value_without_chunk_flush(self):
        with tempfile.TemporaryDirectory() as tmp:
            game = Path(tmp)
            (game / 'world').mkdir()
            (game / 'world/level.dat').touch()
            (game / 'local').mkdir()
            props = game / 'server.properties'
            props.write_text('level-name=world\nview-distance=16\nsimulation-distance=12\ngamemode=survival\ndifficulty=hard\nallow-flight=false\n')
            sample = game / 'local/panel-world-rules.json'
            current = dict(mode='survival', difficulty='hard', keepInventory=True, allowFlight=False)
            desired = dict(current, allowFlight=True)
            def write(rules, saved):
                sample.write_text(panel.json.dumps(dict(world='world', savedAllowFlight=saved, **rules)))
            write(current, False)
            sent = []
            def wait(check, seconds, message):
                write(desired, False)
                self.assertFalse(check())
                write(desired, True)
                self.assertTrue(check())
            with patch('worlds.wait_for', side_effect=wait):
                worlds.save_rules(game, 'world', desired, current, sent.append)
            self.assertEqual(sent, ['data modify storage mc_panel:settings allowFlight set value 1b'])
            self.assertIn('allow-flight=true\n', props.read_text())
            worlds.save_rules(game, 'world', desired, desired, sent.append)
            self.assertEqual(len(sent), 1)

    def test_heap_file_edits_only_the_active_flags(self):
        original = '# -Xmx8G\n-Xms4G\n  -Xmx12G # max\n-XX:+UseG1GC\n'
        self.assertEqual(jvm.heap_values(original), {'initialMiB':4096, 'maxMiB':12288})
        replaced = jvm.replace_heap(original, {'initialMiB':512, 'maxMiB':2048})
        self.assertEqual(replaced, '# -Xmx8G\n-Xms512M\n  -Xmx2G # max\n-XX:+UseG1GC\n')
        for invalid in (original + '-Xmx4G\n', '# -Xms4G\n-Xmx12G\n', '-Xms4G -Xmx12G\n'):
            with self.assertRaises(ValueError):
                jvm.heap_values(invalid)
        for initial, maximum in [(True, 256), (2, 1), (1, jvm.HOST_MIB + 1), (0, 256), (1.5, 8)]:
            with self.assertRaises(ValueError):
                jvm.checked_heap({'initialMiB':initial, 'maxMiB':maximum})

    def test_startup_failure_restores_original_jvm_args_and_distances(self):
        with tempfile.TemporaryDirectory() as tmp, patch('worlds.stop_world'), \
                patch('worlds.launch_world', side_effect=[RuntimeError('bad boot'), None]), \
                patch('worlds.session_live', return_value=False), patch('worlds.holder', return_value=''):
            game = Path(tmp)
            (game / 'world').mkdir()
            (game / 'world/level.dat').touch()
            props = 'level-name=world\nview-distance=16\nsimulation-distance=12\n'
            (game / 'server.properties').write_text(props)
            args = game / 'user_jvm_args.txt'
            original = '# saved format\n-Xms1024M\n-Xmx2G\n'
            args.write_text(original)
            with self.assertRaisesRegex(RuntimeError, '恢复运行'):
                worlds.restart(game, 'world', None, lambda: True, worlds.distance_properties(10, 5),
                               {'initialMiB':256, 'maxMiB':1024})
            self.assertEqual(args.read_text(), original)
            self.assertEqual((game / 'server.properties').read_text(), props)

    def test_offline_heap_save_starts_existing_world_without_stop(self):
        with tempfile.TemporaryDirectory() as tmp, patch('worlds.stop_world') as stop, \
                patch('worlds.launch_world') as launch, patch('worlds.session_live', return_value=False), \
                patch('worlds.holder', return_value=''):
            game = Path(tmp)
            (game / 'world').mkdir()
            (game / 'world/level.dat').touch()
            (game / 'server.properties').write_text('level-name=world\nview-distance=16\nsimulation-distance=12\n')
            args = game / 'user_jvm_args.txt'
            original = '-Xms128M\n-Xmx256M\n'
            args.write_text(original)
            updates, heap = worlds.distance_properties(12, 10), {'initialMiB':256, 'maxMiB':512}
            with self.assertRaisesRegex(RuntimeError, '状态已变化'):
                worlds.restart(game, 'world', None, lambda: True, updates, heap, True)
            launch.assert_not_called()
            self.assertEqual(args.read_text(), original)
            offline = lambda: False
            worlds.restart(game, 'world', None, offline, updates, heap, True)
            launch.assert_called_once_with(game, game / 'world', offline)
            stop.assert_not_called()
            self.assertEqual(jvm.heap_values(args.read_text()), heap)

    def test_distance_validation(self):
        self.assertEqual(worlds.distance_properties(3, 32), {'view-distance': '3', 'simulation-distance': '32'})
        for invalid in (None, '16', 16.5, True, 2, 33):
            with self.subTest(value=invalid), self.assertRaises(ValueError):
                worlds.distance_properties(16, invalid)

    def test_distance_restart_reopens_same_world_and_recovers_failed_launch(self):
        with tempfile.TemporaryDirectory() as tmp, patch('worlds.stop_world') as stop, \
                patch('worlds.launch_world') as launch, patch('worlds.session_live', return_value=False), \
                patch('worlds.holder', return_value=''):
            game = Path(tmp)
            folder = game / 'existing'
            folder.mkdir()
            (folder / 'level.dat').write_bytes(b'world data')
            (game / 'server.properties').write_text(
                'level-name=existing\nview-distance=16\nsimulation-distance=12\ndifficulty=hard\n')
            online = lambda: True
            sent = []
            worlds.restart(game, 'existing', sent.append, online, worlds.distance_properties(18, 10))
            launch.assert_called_once_with(game, folder, online)
            stop.assert_called_once_with(game, folder, sent.append, online)
            self.assertEqual(worlds.settings(game), {'name':'existing', 'view':'18', 'simulation':'10'})
            launch.reset_mock()
            launch.side_effect = [RuntimeError('启动失败'), None]
            with self.assertRaisesRegex(RuntimeError, '原启动设置恢复'):
                worlds.restart(game, 'existing', sent.append, online, worlds.distance_properties(22, 15))
            self.assertEqual(worlds.settings(game), {'name':'existing', 'view':'18', 'simulation':'10'})
            self.assertEqual(launch.call_count, 2)
            self.assertTrue(all(call.args[1] == folder for call in launch.call_args_list))
            self.assertEqual((folder / 'level.dat').read_bytes(), b'world data')
            self.assertIn('difficulty=hard', (game / 'server.properties').read_text())
            self.assertEqual(sent, [])

    def test_power_controls_reuse_the_current_world(self):
        with tempfile.TemporaryDirectory() as tmp, patch('worlds.stop_world') as stop, \
                patch('worlds.launch_world') as launch, patch('worlds.session_live', return_value=False), \
                patch('worlds.holder', return_value=''):
            game = Path(tmp)
            config = 'level-name=world\nview-distance=16\nsimulation-distance=12\n'
            (game / 'server.properties').write_text(config)
            folder = game / 'world'
            folder.mkdir()
            (folder / 'level.dat').write_bytes(b'world data')
            sent = []
            offline = lambda: False
            online = lambda: True
            worlds.power(game, 'world', sent.append, offline, 'start-server')
            launch.assert_called_once_with(game, folder, offline)
            with self.assertRaises(RuntimeError):
                worlds.power(game, 'world', sent.append, online, 'start-server')
            with patch('worlds.session_live', return_value=True), self.assertRaises(RuntimeError):
                worlds.power(game, 'world', sent.append, offline, 'start-server')
            stop.assert_not_called()
            worlds.power(game, 'world', sent.append, online, 'stop-server')
            self.assertEqual(launch.call_count, 1)
            stop.assert_called_once_with(game, folder, sent.append, online)
            worlds.power(game, 'world', sent.append, online, 'restart-server')
            self.assertEqual(stop.call_count, 2)
            self.assertEqual(launch.call_count, 2)
            launch.assert_called_with(game, folder, online)
            self.assertEqual((folder / 'level.dat').read_bytes(), b'world data')
            self.assertEqual((game / 'server.properties').read_text(), config)

    def test_stop_timeout_keeps_world_and_settings(self):
        with tempfile.TemporaryDirectory() as tmp, patch('worlds.holder', return_value='42'), \
                patch('worlds.session_live', return_value=True), \
                patch('worlds.wait_for', side_effect=RuntimeError('timeout')):
            game = Path(tmp)
            props = 'level-name=world\nview-distance=16\nsimulation-distance=12\n'
            (game / 'server.properties').write_text(props)
            (game / 'world').mkdir()
            level = game / 'world/level.dat'
            level.write_bytes(b'old')
            sent = []
            with self.assertRaisesRegex(RuntimeError, 'timeout'):
                worlds.reset(game, 'world', sent.append, lambda: True)
            self.assertEqual(sent, ['stop'])
            self.assertEqual(level.read_bytes(), b'old')
            self.assertEqual((game / 'server.properties').read_text(), props)

    def test_log_append_partial_and_rotation(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'latest.log'
            path.write_bytes(b'one\npar')
            first = panel.log_update(path, '')
            self.assertEqual(first['lines'], ['one'])
            with path.open('ab') as f:
                f.write(b'tial\n')
            nxt = panel.log_update(path, first['cursor'])
            self.assertEqual(nxt['lines'], ['partial'])
            self.assertFalse(nxt['reset'])
            path.rename(path.with_suffix('.old'))
            path.write_text('new\n')
            self.assertTrue(panel.log_update(path, nxt['cursor'])['reset'])

    @patch('panel.game_status', return_value={'online': True})
    @patch('panel.subprocess.run')
    def test_operator_delivery(self, run, _):
        sent = []
        def screen(args, **kwargs):
            sent.append(Path(args[7].split()[-1]).read_bytes())
            return panel.subprocess.CompletedProcess(args, 0)
        run.side_effect = screen
        for action in ('op', 'deop'):
            panel.send_command(panel.command_for({'action': action, 'name': 'TestUser'}))
        self.assertEqual(sent, [b'op TestUser\r', b'deop TestUser\r'])


if __name__ == '__main__':
    unittest.main()
