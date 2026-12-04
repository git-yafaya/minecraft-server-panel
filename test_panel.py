from io import BytesIO
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch
import panel


class PanelTests(unittest.TestCase):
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
