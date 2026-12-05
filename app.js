'use strict';
const byId = id => document.getElementById(id);
const entryLabel = name => name.endsWith('入口') ? name : name + '入口';
const lines = byId('lines');
const follow = byId('follow');
const search = byId('search');
const level = byId('level');
const command = byId('command');
const history = [];
let draft = '', historyIndex = 0, cursor = '', entries = [];
let noticeTimer, playerKey, activityKey, operatorKey, lastSeverity = '';
let lastDisconnects, disconnectKey;
const make = (tag, text, className) => {
  const element = document.createElement(tag);
  if (text !== undefined) element.textContent = text;
  if (className) element.className = className;
  return element;
};

function notice(text, error = false) {
  byId('notice').textContent = text;
  byId('notice').classList.toggle('error', error);
  clearTimeout(noticeTimer);
  noticeTimer = setTimeout(() => { byId('notice').textContent = ''; }, error ? 9000 : 4500);
}

function appendLog(raw) {
  const row = parseConsoleLine(raw, lastSeverity);
  lastSeverity = row.severity;
  return row;
}

function drawLog() {
  if (byId('workspace').dataset.view !== 'console') return;
  const shown = filteredConsoleLines(entries, level.value, search.value);
  byId('logCount').textContent = (search.value.trim() || level.value ? shown.length + ' / ' : '') + entries.length + ' 行';
  byId('exportLog').disabled = !shown.length;
  const fragment = document.createDocumentFragment();
  for (const row of shown) {
    const el = make('div', undefined, 'entry');
    el.title = row.raw;
    el.append(make('time', row.time), make('b', row.time ? row.severity : '', row.severity.toLowerCase()),
      make('span', row.message, 'message'));
    fragment.append(el);
  }
  if (!shown.length) fragment.append(make('div', entries.length ? '没有匹配的日志' : '等待服务器写入日志…', 'logempty'));
  const oldScroll = lines.scrollTop;
  lines.replaceChildren(fragment);
  lines.scrollTop = follow.checked ? lines.scrollHeight : oldScroll;
}

byId('exportLog').onclick = () => {
  const shown = filteredConsoleLines(entries, level.value, search.value);
  if (!shown.length) return;
  const blob = new Blob([shown.map(row => row.raw).join('\n') + '\n'], {type:'text/plain;charset=utf-8'});
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = 'mc-' + new Date().toISOString().replace(/:/g, '-') + '.log';
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10000);
};

const dropClock = new Intl.DateTimeFormat('zh-CN', {month:'2-digit', day:'2-digit', hour:'2-digit', minute:'2-digit', second:'2-digit', hourCycle:'h23'});
const flightDisconnect = 'Flying is not enabled on this server';
const dropLabels = new Map([[flightDisconnect, '悬空过久'], ['Timed out', '连接超时'],
  ['Disconnected', '连接已关闭'], ['Server closed', '服务器已关闭']]);

function drawDisconnects() {
  const history = lastDisconnects;
  byId('activityHint').textContent = history ? '近 24 小时共 ' + history.total + ' 次，显示最近 ' + history.events.length + ' 条。点记录查看原因和曲线。'
    : history === null ? '暂时无法读取掉线历史，稍后自动重试' : '正在读取掉线历史…';
  const key = JSON.stringify(history);
  if (key === disconnectKey) return;
  disconnectKey = key;
  const list = byId('disconnectList');
  const existing = new Map(Array.from(list.children, item => [item.dataset.event, item]));
  const items = (history?.events || []).map(({at, name, reason}) => {
    const eventKey = at + '/' + name;
    if (existing.has(eventKey)) return existing.get(eventKey);
    const item = make('li'), details = make('details'), summary = make('summary');
    item.dataset.event = eventKey;
    const time = make('time', dropClock.format(at));
    time.dateTime = new Date(at).toISOString();
    summary.append(time, make('strong', name), make('span', dropLabels.get(reason) || '其他原因'));
    details.append(summary, make('p', reason, 'disconnect-raw'));
    if (reason === flightDisconnect) {
      const link = make('a', '查看模组飞行设置');
      link.href = '#world'; details.append(link);
    }
    const comparison = make('div', undefined, 'drop-comparison');
    details.append(comparison);
    details.ontoggle = () => { if (details.open) loadDisconnectChart(comparison, at, name); };
    item.append(details);
    return item;
  });
  if (history && !items.length) items.push(make('li', '近 24 小时没有掉线记录', 'empty'));
  // 新掉线记录插到前面时，保留已展开曲线的游标和键盘焦点。
  items.forEach((item, index) => {
    if (list.children[index] !== item) list.insertBefore(item, list.children[index] || null);
  });
  while (list.children.length > items.length) list.lastElementChild.remove();
}

function drawActivity() {
  if (byId('activityCard').hidden) return;
  const drops = byId('activityDisconnects').checked;
  byId('playerActivity').hidden = drops;
  byId('disconnectList').hidden = !drops;
  if (drops) { drawDisconnects(); return; }
  byId('activityHint').textContent = '取最近 400 行日志中的最新 10 条记录';
  const recent = entries.filter(row => row.activity).slice(-10).reverse();
  const key = JSON.stringify([Boolean(entries.length), ...recent.map(row => row.raw)]);
  if (key === activityKey) return;
  activityKey = key;
  const items = recent.map(({time, activity}) => {
    const item = make('li'), player = make('button', activity.name, 'player-link');
    player.type = 'button';
    player.setAttribute('aria-label', '查看 ' + activity.name + ' 的相关日志');
    player.onclick = () => showPlayerLogs(activity.name);
    item.append(make('time', time.split('.')[0]), player, make('span', activity.action));
    return item;
  });
  if (!items.length) items.push(make('li', entries.length ? '这段日志里没有进出服记录' : '等待读取日志…', 'empty'));
  byId('playerActivity').replaceChildren(...items);
}

for (const radio of document.querySelectorAll('[name=activityView]')) radio.onchange = () => {
  window.history.replaceState(null, '', byId('activityDisconnects').checked ? '#access?activity=disconnects' : '#access');
  drawActivity();
};

function playerHistoryHash(name, minutes = '15') {
  const params = new URLSearchParams({player:name});
  if (minutes === '60') params.set('minutes', minutes);
  return '#access?' + params;
}

function syncPlayerHistoryLinks() {
  const open = !byId('networkHistory').hidden;
  const minutes = open ? document.querySelector('[name=networkWindow]:checked').value : '15';
  const selected = open ? new URLSearchParams(location.hash.split('?')[1]).get('player') : null;
  for (const row of byId('players').querySelectorAll('tr[data-player]')) {
    const link = row.querySelector('.latency-link');
    link.href = playerHistoryHash(row.dataset.player, minutes);
    if (row.dataset.player === selected) link.setAttribute('aria-current', 'page');
    else link.removeAttribute('aria-current');
  }
}

function updateRoster(game, names) {
  const rows = names.map(name => {
    const row = make('tr');
    const player = make('th'), button = make('button', name, 'player-link');
    player.scope = 'row';
    row.dataset.player = name;
    button.type = 'button';
    button.setAttribute('aria-label', '打开 ' + name + ' 的玩家操作');
    button.setAttribute('aria-haspopup', 'dialog');
    button.onclick = () => openPlayerTools(name);
    player.append(button);
    const latency = make('td', '', 'latency');
    const historyLink = make('a', undefined, 'latency-link');
    historyLink.title = '查看玩家延迟、入口和同期 TPS';
    latency.append(historyLink);
    row.append(player, make('td'), latency);
    return row;
  });
  let message;
  if (!names.length) {
    message = !game.online ? '游戏服未响应' : game.count ? '服务器未返回玩家昵称' : '当前没有玩家在线';
  } else if (names.length < game.count) {
    message = '列表仅显示服务器返回的部分玩家';
  }
  if (message) {
    const row = make('tr'), cell = make('td', message, 'empty');
    cell.colSpan = 3;
    row.append(cell);
    rows.push(row);
  }
  byId('players').replaceChildren(...rows);
  syncPlayerHistoryLinks();
  const target = byId('targetPlayer'), selected = target.value;
  target.replaceChildren(new Option('目标玩家…', ''), ...names.map(n => new Option(n, n)));
  if (names.includes(selected)) target.value = selected;
  target.disabled = !names.length;
  byId('names').replaceChildren(...names.map(n => make('option', n)));
}

function drawPlayers(game) {
  const names = [...game.names].sort();
  const key = JSON.stringify([game.online, game.count, game.limit, names]);
  if (key !== playerKey) {
    playerKey = key;
    byId('playerCount').textContent = game.online ? game.count + ' / ' + game.limit : '—';
    updateRoster(game, names);
  }
  // 延迟刷新时保留玩家按钮，避免中断键盘操作。
  for (const row of byId('players').querySelectorAll('tr[data-player]')) {
    const name = row.dataset.player, link = game.network?.[name];
    row.cells[1].textContent = link?.route || '未知';
    const reading = Number.isInteger(link?.ms) ? link.ms + ' ms' : '待测';
    const historyLink = row.cells[2].firstElementChild;
    historyLink.textContent = reading;
    historyLink.setAttribute('aria-label', name + ' 延迟' + reading + '，查看网络记录');
  }
}

function drawPerformance(performance) {
  const rss = performance?.rssMiB, tps = performance?.tps, mspt = performance?.mspt;
  for (const [id, value, unit] of [
    ['gameTps', Number.isFinite(tps) && tps.toFixed(1), ''],
    ['tickTime', Number.isFinite(mspt) && mspt.toFixed(1), 'ms'],
    ['gameMemory', Number.isFinite(rss) && (rss / 1024).toFixed(2), 'GiB']
  ]) {
    const output = byId(id);
    output.textContent = value || '—';
    if (value && unit) output.append(' ', make('small', unit));
  }
}

async function poll() {
  try {
    const wantDisconnects = !byId('activityCard').hidden && byId('activityDisconnects').checked;
    const wantBackups = byId('workspace').dataset.view === 'world';
    const response = await fetch('/api/state?cursor=' + encodeURIComponent(cursor) + (wantDisconnects ? '&disconnects=1' : '') + (wantBackups ? '&backups=1' : ''));
    if (!response.ok) throw new Error();
    const {identity, game, ops, ranks, log, world, disconnects, backups, maintenance, emptyBackup, chunky} = await response.json();
    if (wantDisconnects) lastDisconnects = disconnects ?? null;
    const state = game.processActive ? '游戏服等待响应' : '服务器已停服';
    byId('status').textContent = game.online ? '服务器在线' : state;
    for (const button of powerButtons) {
      const unavailable = button.dataset.power === 'start-server' ? game.processActive : !game.online;
      button.disabled = pendingWorld || world.busy || unavailable;
    }
    byId('status').classList.toggle('up', game.online);
    const heading = byId('serverName');
    heading.textContent = heading.title = identity.name;
    byId('version').textContent = identity.software;
    document.title = identity.name + ' · 服务器控制台';
    byId('sync').textContent = '同步于 ' + new Date().toLocaleTimeString('zh-CN', {hour12:false});
    drawRules(world, game.online);
    drawPerformance(game.performance);
    const reset = byId('newWorld');
    reset.disabled = pendingWorld || world.busy || !game.online;
    const offline = !game.processActive;
    byId('distances').disabled = pendingWorld || world.busy || (!game.online && !(offline && world.heap));
    byId('saveDistances').textContent = offline ? '保存并开服' : '保存并重启';
    const form = byId('distanceForm');
    form.dataset.offline = String(offline);
    const loaded = JSON.stringify([world.name, world.view, world.simulation, world.heap]);
    if (loaded !== byId('distanceForm').dataset.loaded) {
      byId('viewDistance').value = world.view;
      byId('simulationDistance').value = world.simulation;
      for (const [id, key] of [['heapInitial', 'initialMiB'], ['heapMax', 'maxMiB']]) {
        const input = byId(id);
        input.disabled = !world.heap;
        input.max = world.hostMiB / 1024;
        input.value = world.heap ? world.heap[key] / 1024 : '';
      }
      byId('heapHint').textContent = world.heap ? '本机内存 ' + world.hostMiB / 1024 + ' GiB'
        : '未能读取开服内存，请检查 user_jvm_args.txt';
      form.dataset.loaded = loaded;
    }
    reset.dataset.current = world.name;
    byId('worldInfo').textContent = world.name + ' · 视距 ' + world.view + ' · 模拟距离 ' + world.simulation;
    byId('worldProgress').textContent = world.progress;
    drawMaintenance(maintenance, game, world);
    byId('profileServer').disabled = !game.online || world.busy || pendingWorld;
    if (previousWorldBusy && !world.busy) window.updateMonitorView?.();
    previousWorldBusy = world.busy;
    if (wantBackups) {
      drawBackups(backups, game, world);
      drawEmptyBackup(emptyBackup, game, world);
      drawChunky(chunky, world);
    }
    drawPlayers(game);
    drawOps(ops, ranks, world);
    if (log.reset || log.lines.length) {
      if (log.reset) { entries = []; lastSeverity = ''; }
      entries = entries.concat(log.lines.map(appendLog)).slice(-400);
      drawLog();
    }
    drawActivity();
    cursor = log.cursor;
  } catch {
    lastDisconnects = null;
    drawActivity();
    byId('status').textContent = '面板连接中断';
    byId('status').classList.remove('up');
    byId('sync').textContent = '等待重连';
    drawPerformance(null);
    for (const button of powerButtons) button.disabled = true;
    byId('newWorld').disabled = true;
    byId('backupWorld').disabled = byId('restoreWorld').disabled = true;
    for (const id of ['scheduleBackup','cancelBackup','chunkyFields','cancelChunky']) byId(id).disabled = true;
    for (const id of ['backupPlanStatus','chunkyStatus']) byId(id).textContent = '面板连接中断';
    byId('planMaintenance').disabled = byId('cancelMaintenance').disabled = byId('profileServer').disabled = true;
    byId('maintenanceStatus').textContent = '面板连接中断';
    byId('distances').disabled = true;
    byId('rules').disabled = true;
    byId('ruleStatus').textContent = '面板连接中断';
    if (rankState) drawOps(rankOps, {...rankState, ready:false, message:'面板连接中断'}, {name:rankWorld, busy:true});
  } finally {
    setTimeout(poll, 1500);
  }
}

async function submit(body, button, feedback) {
  if (button.disabled) return false;
  button.disabled = true;
  try {
    const response = await fetch('/api/action', {
      method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body)
    });
    const result = await response.json();
    if (!response.ok) throw new Error(result.error || '命令未发送');
    notice(result.message);
    return true;
  } catch (error) {
    if (feedback) feedback.textContent = error.message;
    notice(error.message, true);
    return false;
  }
  finally { button.disabled = false; }
}

const ruleSwitches = ['keepInventory', 'allowFlight', 'protectExplosionBlocks', 'doFireTick', 'mobGriefing'];
let lastRules, rulesWorld, savingRules = false;
function drawRules(world, online) {
  const rules = world.rules;
  byId('rules').disabled = !online || !rules || world.busy || savingRules;
  if (!rules || !online) {
    byId('ruleStatus').textContent = online ? '等待读取当前规则…' : '游戏服离线';
    return;
  }
  const mode = byId('ruleMode'), difficulty = byId('ruleDifficulty');
  const reset = !lastRules || rulesWorld !== world.name;
  if (reset || mode.value === lastRules.mode) mode.value = rules.mode;
  if (reset || difficulty.value === lastRules.difficulty) difficulty.value = rules.difficulty;
  for (const key of ruleSwitches) {
    const choices = byId('ruleForm').elements.namedItem(key);
    const available = typeof rules[key] === 'boolean';
    for (const radio of choices) radio.disabled = !available;
    if (available && (reset || choices.value === String(lastRules[key]) || !choices.value)) {
      choices.value = String(rules[key]);
    }
  }
  const label = (select, value) => Array.from(select.options).find(option => option.value === value).text;
  byId('ruleStatus').textContent = '当前：' + label(mode, rules.mode) + ' · ' + label(difficulty, rules.difficulty)
    + ' · 死亡不掉落' + (rules.keepInventory ? '开' : '关');
  lastRules = rules;
  rulesWorld = world.name;
}
byId('ruleForm').onsubmit = async event => {
  event.preventDefault();
  if (savingRules || !lastRules) return;
  savingRules = true;
  byId('rules').disabled = true;
  try {
    const rules = {mode:byId('ruleMode').value, difficulty:byId('ruleDifficulty').value};
    for (const key of ruleSwitches) {
      if (typeof lastRules[key] === 'boolean') rules[key] = byId('ruleForm').elements.namedItem(key).value === 'true';
    }
    await submit({action:'save-rules', current:rulesWorld, previous:lastRules, rules}, byId('saveRules'));
  } finally {
    savingRules = false;
  }
};

let pendingWorld = false;
let previousWorldBusy = false;
function drawMaintenance(plan, game, world) {
  const start = byId('planMaintenance'), cancel = byId('cancelMaintenance');
  const queued = plan && ['waiting','countdown','restarting'].includes(plan.phase);
  start.hidden = Boolean(queued);
  start.disabled = !plan || !game.online || world.busy || pendingWorld;
  cancel.hidden = !queued;
  cancel.disabled = !queued || plan.phase === 'restarting' || pendingWorld;
  cancel.dataset.ticket = plan?.id || '';
  byId('maintenanceStatus').textContent = plan?.message || '等待读取维护状态…';
}
for (const [id, action] of [['planMaintenance','schedule-empty-restart'], ['cancelMaintenance','cancel-empty-restart'], ['profileServer','profile-server'], ['scheduleBackup','schedule-empty-backup'], ['cancelBackup','cancel-empty-backup']]) {
  byId(id).onclick = async event => {
    const button = event.currentTarget;
    if (button.disabled || pendingWorld) return;
    if (action === 'schedule-empty-restart' && !confirm('安排一次空服重启？游戏服会在空服满 60 秒后保存并重新载入当前存档。')) return;
    pendingWorld = true;
    try {
      await submit({action, current:byId('newWorld').dataset.current, id:button.dataset.ticket}, button);
    } finally { pendingWorld = false; button.disabled = true; }
  };
}
function drawEmptyBackup(plan, game, world) {
  const start = byId('scheduleBackup'), cancel = byId('cancelBackup');
  const queued = plan && ['waiting','countdown','backing-up'].includes(plan.phase);
  start.hidden = Boolean(queued);
  start.disabled = !plan || !game.online || world.busy || pendingWorld;
  cancel.hidden = !queued;
  cancel.disabled = !queued || plan.phase === 'backing-up' || pendingWorld;
  cancel.dataset.ticket = plan?.id || '';
  byId('backupPlanStatus').textContent = plan && plan.phase !== 'idle' ? plan.message :
    game.online ? '空服备份会等最后一位玩家离开满 60 秒，生成一次恢复点。' :
    game.processActive ? '等待游戏服启动或停止完成。' : '游戏服已停服，可点「立即备份」。';
}
const chunkyPhases = {waiting:'等待空服', running:'正在预生成', pausing:'正在暂停，等待已提交的区块完成',
  paused:'已暂停，保留进度', done:'预生成完成', cancelled:'预生成已取消', error:'预生成已停止'};
let chunkyRequestPending = false;
function drawChunky(state, world) {
  const form = byId('chunkyForm'), job = state?.job, progress = byId('chunkyProgress');
  const active = job && ['waiting','running','pausing','paused'].includes(job.phase);
  form.dataset.session = state?.session || '';
  form.dataset.job = job?.id || '';
  form.dataset.world = world.name;
  if (active && form.dataset.displayed !== job.id) {
    byId('chunkyX').value = job.x; byId('chunkyZ').value = job.z; byId('chunkyRadius').value = job.radius;
    form.dataset.displayed = job.id;
  } else if (!active) delete form.dataset.displayed;
  byId('chunkyFields').disabled = !state?.ready || world.busy || pendingWorld || chunkyRequestPending || Boolean(active);
  byId('startChunky').hidden = Boolean(active);
  const cancel = byId('cancelChunky');
  cancel.hidden = !active;
  cancel.disabled = !state?.ready || !active || world.busy || pendingWorld || chunkyRequestPending;
  progress.hidden = !active || !Number.isFinite(state?.percent);
  if (!progress.hidden) progress.value = state.percent;
  let text = state?.message || '正在检测 Chunky…';
  if (state?.ready && job) {
    text = (chunkyPhases[job.phase] || '读取任务中') + ' · 中心 (' + job.x + ', ' + job.z + ') · 半径 ' + job.radius + ' 方块';
    if (!progress.hidden) text += ' · ' + state.percent.toFixed(1) + '%';
    if (['waiting','paused'].includes(job.phase) && state.remaining > 0) text += ' · ' + state.remaining + ' 秒后开始';
    if (state.backup && active) text += ' · 等待备份完成';
    if (job.detail) text += ' · ' + job.detail;
  }
  byId('chunkyStatus').textContent = text;
}
async function sendChunky(action, button) {
  const form = byId('chunkyForm');
  if (chunkyRequestPending || !form.dataset.session) return;
  const body = {action, current:form.dataset.world, session:form.dataset.session};
  if (action === 'start-chunky') {
    Object.assign(body, {x:byId('chunkyX').valueAsNumber, z:byId('chunkyZ').valueAsNumber, radius:byId('chunkyRadius').valueAsNumber});
  } else {
    if (!confirm('取消这次预生成？已经生成的区块会保留。')) return;
    body.id = form.dataset.job;
  }
  chunkyRequestPending = true;
  try { await submit(body, button, byId('chunkyStatus')); }
  finally { chunkyRequestPending = false; button.disabled = false; }
}
byId('chunkyForm').onsubmit = event => { event.preventDefault(); return sendChunky('start-chunky', byId('startChunky')); };
byId('cancelChunky').onclick = event => sendChunky('cancel-chunky', event.currentTarget);

let lastBackupList, backupOnline = false;
function drawBackups(data, game, world) {
  const select = byId('recoveryPoint'), label = byId('recoveryStatus');
  const points = data?.points || [];
  const stamp = point => new Date(point.at).toLocaleString('zh-CN', {hour12:false});
  if (JSON.stringify(points) !== lastBackupList) {
    const selected = select.value;
    lastBackupList = JSON.stringify(points);
    select.replaceChildren();
    for (const point of points) {
      const size = (point.bytes / 1048576).toLocaleString('zh-CN', {maximumFractionDigits:1});
      const kind = point.reason === 'before-restore' ? '恢复前' : point.reason === 'empty' ? '空服备份' : '手动';
      select.add(new Option(stamp(point) + ' · ' + point.world + ' · ' + size + ' MiB · ' + kind, point.id));
    }
    if (!points.length) select.add(new Option('暂无恢复点', ''));
    if (points.some(point => point.id === selected)) select.value = selected;
  }
  label.textContent = !data ? '暂时无法读取恢复点列表。' : points.length ?
    '共 ' + points.length + ' 个恢复点，最近一次备份于 ' + stamp(points[0]) + '。' : '还没有恢复点，可以从当前存档创建第一份。';
  if (data?.damaged) label.textContent += ' 另有 ' + data.damaged + ' 份备份索引损坏。';
  const busy = pendingWorld || world.busy || (game.processActive && !game.online);
  backupOnline = game.online;
  byId('backupWorld').disabled = busy;
  select.disabled = byId('restoreWorld').disabled = busy || !points.length;
}
for (const id of ['backupWorld', 'restoreWorld']) byId(id).onclick = async event => {
  const button = event.currentTarget, current = byId('newWorld').dataset.current;
  if (button.disabled || pendingWorld || !current) return;
  const body = {action:'backup-world', current};
  if (id === 'restoreWorld') {
    const select = byId('recoveryPoint');
    if (!select.value || !confirm('将 ' + current + ' 恢复到 ' + select.selectedOptions[0].text + '？\n' +
      (backupOnline ? '将保存并停服，在线玩家会断开。恢复完成后自动开服。' : '恢复完成后保持停服。') + '\n当前进度会另存为恢复点。')) return;
    Object.assign(body, {action:'restore-world', point:select.value, wasOnline:backupOnline});
  }
  pendingWorld = true;
  try { await submit(body, button, byId('recoveryStatus')); }
  finally { pendingWorld = false; button.disabled = true; }
};
byId('exportJoinCheck').onclick = async event => {
  const button = event.currentTarget;
  button.disabled = true;
  try {
    const response = await fetch('/api/join-check.html');
    if (!response.ok) throw Error((await response.json()).error);
    const url = URL.createObjectURL(await response.blob());
    const link = make('a'); link.href = url;
    const filename = response.headers.get('Content-Disposition')?.match(/filename\*=utf-8''([^;]+)/i);
    link.download = filename ? decodeURIComponent(filename[1]) : 'minecraft-join-check.html';
    document.body.append(link); link.click(); link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10000);
    notice('自检页已导出，可以把 HTML 文件发给朋友');
  } catch (error) { notice(error.message || '导出失败，请再试一次', true); }
  finally { button.disabled = false; }
};
const powerButtons = byId('powerActions').querySelectorAll('button');
byId('powerActions').onclick = async event => {
  const button = event.target.closest('button[data-power]');
  if (!button || button.disabled || pendingWorld) return;
  const action = button.dataset.power;
  if (action !== 'start-server' && !confirm('保存当前世界并' + button.textContent + '？在线玩家会断开连接。')) return;
  pendingWorld = true;
  try {
    await submit({action, current:byId('newWorld').dataset.current}, button);
  } finally {
    pendingWorld = false;
    for (const control of powerButtons) control.disabled = true;
  }
};
byId('newWorld').onclick = async event => {
  const button = event.currentTarget, current = button.dataset.current;
  if (!confirm('要替换存档 ' + current + ' 吗？在线玩家将断开连接。新档保存后，旧世界和角色进度将移到 Mac 废纸篓。')) return;
  pendingWorld = true;
  try {
    await submit({action:'new-world', current}, button);
  } finally {
    pendingWorld = false;
    button.disabled = true;
  }
};

byId('distanceForm').onsubmit = async event => {
  event.preventDefault();
  const current = byId('newWorld').dataset.current;
  const view = byId('viewDistance').valueAsNumber;
  const simulation = byId('simulationDistance').valueAsNumber;
  const fromOffline = event.currentTarget.dataset.offline === 'true';
  const request = {action:'save-distances', current, view, simulation};
  let sizes = '';
  if (!byId('heapMax').disabled) {
    const initial = byId('heapInitial').valueAsNumber, max = byId('heapMax').valueAsNumber;
    if (initial > max || !Number.isInteger(initial * 1024) || !Number.isInteger(max * 1024)) {
      notice('初始堆内存不能大于上限，两者都须能换算成整数 MiB', true);
      return;
    }
    Object.assign(request, {action:'save-startup', heap:{initialMiB:initial * 1024, maxMiB:max * 1024}, fromOffline});
    sizes = '，堆内存 ' + initial + '–' + max + ' GiB';
  }
  const prompt = '保存视距 ' + view + '、模拟距离 ' + simulation + sizes + '。';
  if (!confirm(prompt + (fromOffline ? '现在启动 ' + current + '？' : '重启 ' + current + '？在线玩家会暂时断开。'))) return;
  pendingWorld = true;
  byId('newWorld').disabled = true;
  try {
    await submit(request, byId('saveDistances'));
  } finally {
    pendingWorld = false;
    byId('distances').disabled = true;
  }
};

byId('shortcuts').addEventListener('click', event => {
  const button = event.target.closest('button[data-query]');
  if (button) submit({action: 'command', command: button.dataset.query}, button);
});
byId('preset').addEventListener('change', event => {
  const select = event.currentTarget;
  const option = select.selectedOptions[0];
  if (!option.value) return;
  select.selectedIndex = 0;
  prepareCommand(option.value, option.dataset.hint);
});

function prepareCommand(value, hint) {
  command.value = value;
  byId('targetPlayer').value = '';
  showPlayerPicker();
  historyIndex = history.length;
  command.focus();
  command.setSelectionRange(command.value.length, command.value.length);
  const marker = command.value.indexOf('<玩家>');
  if (marker >= 0) {
    command.setSelectionRange(marker, marker + 4);
    notice('输入昵称，或从「目标玩家」选择');
  } else if (hint) notice(hint);
}

function drawFavorites() {
  const list = byId('favoriteList');
  let saved;
  try {
    saved = favoriteCommands(window.localStorage);
  } catch {
    byId('favoriteCount').textContent = '—';
    list.replaceChildren(make('li', '此浏览器无法读取本地收藏', 'empty'));
    return;
  }
  byId('favoriteCount').textContent = saved.length;
  list.replaceChildren(...saved.map(text => {
    const row = make('li'), fill = make('button', text, 'favorite-fill'), remove = make('button', '移除');
    fill.type = remove.type = 'button';
    fill.setAttribute('aria-label', '填入收藏指令 ' + text);
    remove.setAttribute('aria-label', '移除收藏指令 ' + text);
    fill.onclick = () => prepareCommand(text);
    remove.onclick = () => {
      try { localStorage.removeItem(favoritePrefix + text); }
      catch { notice('浏览器未能移除收藏', true); return; }
      drawFavorites();
      byId('saveFavorite').focus();
      notice('已移除收藏');
    };
    row.append(fill, remove);
    return row;
  }));
  if (!saved.length) list.append(make('li', '还没有收藏指令', 'empty'));
}

byId('saveFavorite').onclick = () => {
  let text;
  try { text = favoriteText(command.value); }
  catch (error) { notice(error.message, true); command.focus(); return; }
  try {
    const key = favoritePrefix + text;
    if (localStorage.getItem(key) !== null) { notice('这条指令已经收藏'); return; }
    localStorage.setItem(key, String(Date.now()));
  } catch { notice('浏览器未能保存收藏，请检查本地存储空间和权限', true); return; }
  drawFavorites();
  notice('已收藏指令');
};
window.addEventListener('storage', event => {
  if (event.key === null || event.key.startsWith(favoritePrefix)) drawFavorites();
});
drawFavorites();

function inConsole(action) {
  if (byId('workspace').dataset.view === 'console') { action(); return; }
  window.addEventListener('hashchange', action, {once:true});
  location.hash = 'console';
}

function showPlayerLogs(name) {
  inConsole(() => {
    search.value = name;
    level.value = '';
    drawLog();
    search.focus();
  });
}

const playerDialog = byId('playerDialog');
const playerCommand = byId('playerCommand');
for (const option of byId('preset').options) {
  if (option.value.includes('<玩家>')) playerCommand.add(new Option(option.text, option.value));
}
function openPlayerTools(name) {
  playerDialog.dataset.player = name;
  byId('playerTitle').textContent = name;
  playerCommand.selectedIndex = 0;
  byId('preparePlayer').textContent = command.value.trim() ? '替换控制台草稿' : '填入控制台';
  playerDialog.showModal();
}
byId('playerClose').onclick = () => playerDialog.close();
byId('playerLogs').onclick = () => {
  playerDialog.close();
  showPlayerLogs(playerDialog.dataset.player);
};
byId('preparePlayer').onclick = () => {
  const value = fillPlayerTarget(playerCommand.value, playerDialog.dataset.player);
  playerDialog.close();
  inConsole(() => prepareCommand(value));
};

function showPlayerPicker() {
  byId('targetPlayer').hidden = !command.value.includes('<玩家>');
}
command.oninput = showPlayerPicker;
byId('targetPlayer').onchange = event => {
  if (event.target.value && command.value.includes('<玩家>')) {
    command.value = fillPlayerTarget(command.value, event.target.value);
    showPlayerPicker();
    command.focus();
  }
};

byId('commandForm').onsubmit = async event => {
  event.preventDefault();
  const sent = command.value;
  if (sent.includes('<玩家>')) { notice('请先填写目标玩家昵称', true); command.focus(); return; }
  if (await submit({action:'command', command:sent}, event.target.querySelector('button'))) {
    if (history.at(-1) !== sent) history.push(sent);
    if (history.length > 50) history.shift();
    historyIndex = history.length; draft = '';
    if (command.value === sent) command.value = '';
    command.focus();
  }
};
command.onkeydown = event => {
  if (event.isComposing || !['ArrowUp','ArrowDown'].includes(event.key) || !history.length) return;
  event.preventDefault();
  if (historyIndex === history.length) draft = command.value;
  historyIndex = Math.max(0, Math.min(history.length, historyIndex + (event.key === 'ArrowUp' ? -1 : 1)));
  command.value = history[historyIndex] ?? draft;
  showPlayerPicker();
};
setupRankEditor();
byId('opForm').onsubmit = async event => {
  event.preventDefault();
  const field = byId('opName'), name = field.value.trim();
  if (name && confirm('授予 ' + name + ' 完整 OP 权限？') &&
      await submit({action:'op', name}, event.target.querySelector('button[type=submit]'))) {
    if (field.value.trim() === name) field.value = '';
  }
};
search.oninput = level.onchange = drawLog;
follow.onchange = () => { if (follow.checked) lines.scrollTop = lines.scrollHeight; };
const viewLinks = [...document.querySelectorAll('.view-nav a')];
function showView() {
  const section = location.hash.split('?')[0];
  const current = viewLinks.find(link => link.hash === section) || viewLinks[0];
  const view = current.hash.slice(1);
  byId('workspace').dataset.view = view;
  for (const link of viewLinks) {
    if (link === current) link.setAttribute('aria-current', 'page');
    else link.removeAttribute('aria-current');
  }
  for (const section of document.querySelectorAll('[data-views]')) {
    section.hidden = !section.dataset.views.split(' ').includes(view);
  }
  const params = new URLSearchParams(location.hash.split('?')[1]);
  const player = view === 'access' && params.get('player');
  byId('workspace').classList.toggle('network-view', Boolean(player));
  byId('networkHistory').hidden = !player;
  if (player) {
    byId('activityCard').hidden = byId('adminCard').hidden = true;
    byId('networkTitle').textContent = player + ' 的网络记录';
    document.querySelector('[name=networkWindow][value="' + (params.get('minutes') === '60' ? '60' : '15') + '"]').checked = true;
  }
  syncPlayerHistoryLinks();
  if (view === 'console') drawLog();
  if (view === 'access' && !player) {
    const activity = params.get('activity');
    byId(activity === 'disconnects' ? 'activityDisconnects' : 'activitySessions').checked = true;
    drawActivity();
  }
  window.updateMonitorView?.();
  window.updatePlayerHistory?.();
}
window.addEventListener('hashchange', () => {
  if (playerDialog.open) playerDialog.close();
  showView();
  window.scrollTo(0, 0);
});
showView();
poll();
