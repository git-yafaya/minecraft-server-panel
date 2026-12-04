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
