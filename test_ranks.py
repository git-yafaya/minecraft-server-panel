import json
import os
import tempfile
import time
import unittest
import uuid
from pathlib import Path
from unittest.mock import patch

import ranks


class RankTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.game = Path(folder.name)
        (self.game / 'local').mkdir()
        (self.game / 'world').mkdir()
        (self.game / 'world/level.dat').touch()
        (self.game / 'server.properties').write_text('level-name=world\nview-distance=16\nsimulation-distance=12')
        self.owner, self.control = str(uuid.uuid4()), str(uuid.uuid4())
        self.ops = [dict(uuid=self.owner, name='First', level=4), dict(uuid=self.control, name='Control', level=4)]
        (self.game / 'ops.json').write_text(json.dumps(self.ops))
        self.snapshot = self.game / 'local/panel-ranks.json'
        self.snapshot.write_text(json.dumps(dict(world='world', session='boot', catalog={'teleport':['tp']}, members=[])))
        self.body = dict(current='world', session='boot', uuid=self.owner, previous=[4,None], commands=['teleport'], replaceOp=True)
        self.request = self.game / 'local/panel-rank-request.json'

    def test_requires_current_server_and_world(self):
        self.assertFalse(ranks.status(self.game, 'other', True)['ready'])
        self.assertFalse(ranks.status(self.game, 'world', False)['ready'])
        old = time.time() - 60
        os.utime(self.snapshot, (old, old))
        self.assertFalse(ranks.status(self.game, 'world', True)['ready'])

    def test_invalid_edits_cannot_queue_or_change_any_operator(self):
        for change in [dict(previous=[None,None]), dict(replaceOp=False), dict(session='old'),
                       dict(commands=['tp']), dict(commands=[]), dict(uuid=self.control, previous=[3,None]),
                       dict(uuid=str(uuid.uuid4())), dict(current='other')]:
            with self.subTest(change=change), self.assertRaises((ValueError, RuntimeError)):
                ranks.save(self.game, {**self.body, **change}, lambda: True)
            self.assertFalse(self.request.exists())
            self.assertEqual(json.loads((self.game / 'ops.json').read_text()), self.ops)

    def test_acknowledgement_requires_the_same_ticket_and_persisted_op_removal(self):
        def reply(check, *args):
            request = json.loads(self.request.read_text())
            self.assertEqual((request['uuid'], request['previous'], request['commands']),
                             (self.owner, '[4,null]', ['teleport']))
            result = self.game / 'local/panel-rank-result.json'
            result.write_text(json.dumps(dict(ticket='older', error='')))
            self.assertFalse(check())
            result.write_text(json.dumps(dict(ticket=request['ticket'], error='')))
            self.assertTrue(check())
        with patch('ranks.worlds.wait_for', reply), self.assertRaisesRegex(RuntimeError, '原 OP'):
            ranks.save(self.game, self.body, lambda: True)
        self.assertFalse(self.request.exists())
