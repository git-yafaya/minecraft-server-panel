const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const browser = {TextEncoder};
vm.runInNewContext(fs.readFileSync(path.join(__dirname, '..', 'web', 'console_tools.js'), 'utf8'), browser);
const {parseConsoleLine, filteredConsoleLines, fillPlayerTarget} = browser;
const prefix = '[0512月2026 00:55:19.322] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: ';

test('only server join and leave announcements appear in player activity', () => {
  const join = parseConsoleLine(prefix + '小王 (formerly known as Ping) joined the game');
  assert.equal(join.activity.name, '小王');
  assert.equal(join.activity.action, '加入');
  assert.equal(join.time, '00:55:19.322');
  assert.equal(parseConsoleLine('[12:30:00] [Server thread/INFO]: Steve left the game').activity.action, '离开');
  // Paper 的终端前缀与 latest.log 不同。https://github.com/PaperMC/Paper/blob/73116ac9dd1d55c59db411a55de7e91e025a0c80/paper-server/src/main/resources/log4j2.xml
  assert.equal(parseConsoleLine('[12:30:00 INFO]: Steve joined the game').activity.name, 'Steve');
  assert.equal(parseConsoleLine('[12:30:00 INFO]: <Alex> Steve left the game').activity, null);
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

test('采集开关按行标记过滤显示与导出，手动查询的同文回执继续可见', () => {
  for (const name of ['paper-1.21.1-133-ticks', 'fabric-0.20.1-tick-query']) {
    const raw = fs.readFileSync(path.join(__dirname, '..', 'backend', 'testdata', name + '.log'), 'utf8').trimEnd().split('\n');
    const collected = raw.map(line => ({...parseConsoleLine(line), collection:true}));
    const manual = raw.map(line => parseConsoleLine(line));
    const rows = [...collected, ...manual];
    assert.deepEqual(Array.from(filteredConsoleLines(rows, '', '')), manual);
    assert.deepEqual(Array.from(filteredConsoleLines(rows, '', '', true)), rows);
  }
});

test('Velocity 与 Nukkit 终端日志按可见文字搜索，并保留原始导出行', () => {
  const velocity = '> [23:17:52 INFO]: \x1b[1m\x1b[36mVelocity \x1b[0m\x1b[36m3.4.0-SNAPSHOT (git-30227934-b563)\x1b[0m';
  const nukkit = '> > \r  \r\x1b[36m23:17:57\x1b[m [\x1b[m\x1b[34mINFO \x1b[m\x1b[m] There are 0/20 players online:';
  const [first, second] = [velocity, nukkit].map(line => parseConsoleLine(line));
  assert.equal(first.time, '23:17:52');
  assert.equal(first.message, 'Velocity 3.4.0-SNAPSHOT (git-30227934-b563)');
  assert.equal(second.time, '23:17:57');
  assert.equal(second.message, 'There are 0/20 players online:');
  assert.equal(filteredConsoleLines([first,second], 'INFO', 'Velocity 3.4')[0].raw, velocity);
  assert.equal(filteredConsoleLines([first,second], 'INFO', 'players')[0].raw, nukkit);
  assert.equal(parseConsoleLine('> > ').text, '');
  assert.equal(parseConsoleLine('> 保留正文里的 >').message, '> 保留正文里的 >');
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

test('基岩版日志能筛选级别，导出仍保留原始时间和启动前缀', () => {
  const raw = 'NO LOG FILE! - [2026-12-07 12:34:56:789 WARNING] Could not load pack';
  const row = parseConsoleLine(raw);
  assert.equal(row.time, '12:34:56.789');
  assert.equal(row.message, 'Could not load pack');
  assert.equal(filteredConsoleLines([row], 'WARN', 'pack')[0].raw, raw);
});

test('概览曲线使用最近十五分钟真实采样，缺失和停采不跨线', () => {
  const context = {window:{}, document:{querySelectorAll:() => [], addEventListener() {}},
    byId:() => ({}), hasPanelInstance:() => false};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, '..', 'web', 'dashboard.js'), 'utf8'), context);
  const end = 1800000, start = end - 900000;
  const rows = [[start-1,99], [start,0], [start+15000,1], [start+30000,null],
    [start+45000,2], [end,0], [end+1,99]].map(([at,players]) => ({at,players}));
  const {line, area} = context.dashboardSparkline(rows,'players',end,15);
  assert.equal((line.match(/M/g) || []).length,1);
  assert.equal((line.match(/L/g) || []).length,1);
  assert.match(area,/32Z$/);
  assert.equal(context.dashboardSparkline(rows,'rssMiB',end,15).line,'');
  const points = [0,37500,75001,90001].map(at => ({at:at+start, players:1}));
  const segments = context.dashboardSparkline(points,'players',end,15).line;
  assert.equal((segments.match(/M/g) || []).length,2);
  assert.match(segments,/^M0.00 16.*L240.00 16$/);
  for (const [key, value, expected] of [['tps',18,''],['tps',15,'warn'],['tps',14.99,'danger'],
    ['mspt',50,''],['mspt',50.01,'danger'],['tps',null,'']]) {
    assert.equal(context.dashboardSeverity(key,value),expected);
  }
  assert.equal(context.dashboardUptime(90061),'1 天 1 小时');
  assert.equal(context.dashboardUptime(null),'—');
});
