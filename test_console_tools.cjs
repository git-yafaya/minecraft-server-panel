const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const browser = {TextEncoder};
vm.runInNewContext(fs.readFileSync(path.join(__dirname, 'console_tools.js'), 'utf8'), browser);
const {parseConsoleLine, filteredConsoleLines, fillPlayerTarget} = browser;
const prefix = '[0512月2026 00:55:19.322] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: ';

test('only server join and leave announcements appear in player activity', () => {
  const join = parseConsoleLine(prefix + '小王 (formerly known as Ping) joined the game');
  assert.equal(join.activity.name, '小王');
  assert.equal(join.activity.action, '加入');
  assert.equal(join.time, '00:55:19.322');
  assert.equal(parseConsoleLine('[12:30:00] [Server thread/INFO]: Steve left the game').activity.action, '离开');
  for (const line of [prefix + '<Alex> Steve left the game', prefix + '[Server] Steve left the game',
    prefix.replace('net.minecraft.server.MinecraftServer/', 'another.mod/') + 'Steve left the game',
    'Steve left the game', prefix + 'Steve lost connection: Disconnected']) {
    assert.equal(parseConsoleLine(line).activity, null);
  }
});

test('filtering combines level and text and preserves original log lines in order', () => {
  const raw = prefix.replace('/INFO]', '/ERROR]') + 'Alex failed';
  const first = parseConsoleLine(raw), next = parseConsoleLine('    at Alex.handler()', first.severity);
  const rows = [parseConsoleLine(prefix + 'Alex joined the game'), first, next];
  const filtered = filteredConsoleLines(rows, 'ERROR', '  aLeX ');
  assert.equal(filtered.map(row => row.raw).join('\n'), raw + '\n    at Alex.handler()');
  assert.equal(filteredConsoleLines(rows, '', '').length, 3);
  assert.equal(filteredConsoleLines(rows, 'WARN', 'Alex').length, 0);
});

test('a player name fills a single literal command argument', () => {
  const template = 'data get entity <玩家> Health';
  assert.equal(fillPlayerTarget(template, 'Alex_1'), 'data get entity Alex_1 Health');
  assert.equal(fillPlayerTarget(template, '小王'), 'data get entity "小王" Health');
  assert.equal(fillPlayerTarget(template, '@a'), 'data get entity "@a" Health');
  assert.equal(fillPlayerTarget(template, 'A"B'), 'data get entity "A\\"B" Health');
});

test('favorites preserve command syntax and read only saved panel keys, newest first', () => {
  assert.equal(browser.favoriteText('  //wand '), '//wand');
  assert.equal(browser.favoriteText('data get entity <玩家> Pos'), 'data get entity <玩家> Pos');
  for (const bad of [' ', ' / ', 'list\nstop', 'say ' + '你'.repeat(682)]) {
    assert.throws(() => browser.favoriteText(bad));
  }
  const entries = [['unrelated', '42'], ['mc-panel.favorite:list', '20'], ['mc-panel.favorite://wand', '30']];
  const store = {length:entries.length, key:i => entries[i][0], getItem:key => entries.find(row => row[0] === key)[1]};
  assert.deepEqual(Array.from(browser.favoriteCommands(store)), ['//wand', 'list']);
});
