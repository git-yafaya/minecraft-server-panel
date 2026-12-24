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

test('收藏和最近发送按服务端目录分开保存，旧版单实例沿用原来的全局键', () => {
  const java = browser.favoritePrefixFor('/srv/生存服'), bedrock = browser.favoritePrefixFor('/srv/基岩服');
  assert.equal(browser.favoritePrefixFor(''), 'mc-panel.favorite:');
  assert.notEqual(java, bedrock);
  assert.ok(!java.startsWith('mc-panel.favorite:'), '分服的键不能被旧版全局读取误认');
  const entries = [['mc-panel.favorite:list', '10'], [java + 'say 你好', '20'], [bedrock + 'kick Steve', '30']];
  const store = {length:entries.length, key:i => entries[i][0], getItem:key => entries.find(row => row[0] === key)[1]};
  assert.deepEqual(Array.from(browser.favoriteCommands(store, java)), ['say 你好']);
  assert.deepEqual(Array.from(browser.favoriteCommands(store, bedrock)), ['kick Steve']);
  assert.deepEqual(Array.from(browser.favoriteCommands(store)), ['list']);
  assert.notEqual(browser.historyKeyFor('/srv/生存服'), browser.historyKeyFor('/srv/基岩服'));
});

test('基岩版日志能筛选级别，导出仍保留原始时间和启动前缀', () => {
  const raw = 'NO LOG FILE! - [2026-12-07 12:34:56:789 WARNING] Could not load pack';
  const row = parseConsoleLine(raw);
  assert.equal(row.time, '12:34:56.789');
  assert.equal(row.message, 'Could not load pack');
  assert.equal(filteredConsoleLines([row], 'WARN', 'pack')[0].raw, raw);
});

test('概览四图按本次开服和十五分钟窗口定位，仅超时断线，每个孤点可见', () => {
  const context = {window:{}, document:{querySelectorAll:() => [], addEventListener() {}},
    byId:() => ({}), hasPanelInstance:() => false};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, '..', 'web', 'dashboard.js'), 'utf8'), context);
  const end = 1800000, boot = end - 120000;
  for (const key of ['players','tps','mspt','rssMiB']) {
    const rows = [[-1,100],[0,10],[15000,null],[30000,20],[67500,20],[105001,10],[120001,100]]
      .map(([delta,value]) => ({at:boot + delta,[key]:value}));
    const {line, area, dots} = context.dashboardSparkline(rows,key,end,15,boot);
    assert.match(line,/^M0\.00 [\d.]+L60\.00 [\d.]+L135\.00 [\d.]+$/);
    assert.match(area,/L135\.00 32L0\.00 32Z$/);
    assert.match(dots,/^M210\.00 [\d.]+h0$/); // 37.501 秒单独成点，前一段的 37.5 秒仍连线。
    if (key !== 'tps') assert.equal(line,'M0.00 27.67L60.00 4.33L135.00 4.33');
    const old = context.dashboardSparkline([{at:end-900001,[key]:7},{at:end-450000,[key]:0}],key,end,15,boot-1800000);
    assert.equal(old.line,''); assert.equal(old.area,''); assert.match(old.dots,/^M120\.00 [\d.]+h0$/);
    const empty = context.dashboardSparkline([{at:boot-1,[key]:0},{at:boot,[key]:null}],key,end,15,boot);
    assert.deepEqual({...empty},{line:'',area:'',dots:''});
  }
  const tpsLine = values => context.dashboardSparkline(values.map((tps,i) => ({at:boot+i*15000,tps})),'tps',end,15,boot).line;
  assert.equal(tpsLine([20,19.9999,20.0001]),'M0.00 3.33L30.00 3.33L60.00 3.33');
  assert.match(tpsLine([20,40]),/L30\.00 2\.00$/);
  assert.equal(context.dashboardSparkline([{at:end,players:0}],'players',end,15,end).dots,'M120 16h0');
  const history = {now:end,samples:[{at:boot-1,players:3},{at:boot+100,players:null},{at:boot+15000,players:0}]};
  assert.equal(context.dashboardRunStart({startedAt:boot,lastInactiveAt:boot-20},history),boot);
  assert.equal(context.dashboardRunStart({lastInactiveAt:boot},history),boot+15000);
  assert.equal(context.dashboardRunStart({},history),undefined);
  assert.equal(context.dashboardRunStart({lastInactiveAt:end-900001},history),undefined);
  for (const [key, value, expected] of [['tps',18,''],['tps',15,'warn'],['tps',14.99,'danger'],
    ['mspt',50,''],['mspt',50.01,'danger'],['tps',null,'']]) {
    assert.equal(context.dashboardSeverity(key,value),expected);
  }
  assert.equal(context.dashboardUptime(90061),'1 天 1 小时');
  assert.equal(context.dashboardUptime(null),'—');
});
