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
const managed = game => game.managed !== false;

function dismissNotice() {
  clearTimeout(noticeTimer);
  byId('notice').hidden = true;
  byId('noticeText').textContent = '';
}
byId('dismissNotice').onclick = dismissNotice;
function notice(text, error = false) {
  const box = byId('notice'), message = byId('noticeText');
  clearTimeout(noticeTimer);
  box.classList.toggle('error', error);
  box.setAttribute('role', error ? 'alert' : 'status');
  box.hidden = false;
  message.textContent = text;
  noticeTimer = setTimeout(dismissNotice, error ? 9000 : 4500);
}

function confirmAction(title, message, action, {danger = false, match = ''} = {}) {
  const dialog = byId('confirmDialog'), field = byId('confirmMatch'), accept = byId('confirmAccept');
  if (dialog.open) return Promise.resolve(false);
  byId('confirmTitle').textContent = title;
  byId('confirmMessage').textContent = message;
  const label = byId('confirmMatchLabel');
  label.hidden = !match;
  label.firstElementChild.textContent = match ? '输入当前存档名 ' + match + ' 以确认' : '';
  field.value = '';
  field.disabled = !match;
  accept.className = danger ? 'btn-danger' : 'btn-primary';
  accept.textContent = action;
  accept.disabled = Boolean(match);
  field.oninput = () => { accept.disabled = field.value !== match; };
  return new Promise(resolve => {
    // close 事件会排到下一帧。在本次操作内结算，连续两次确认不会串用回执。
    const finish = confirmed => { dialog.close(); resolve(confirmed); };
    byId('confirmCancel').onclick = () => finish(false);
    dialog.oncancel = event => { event.preventDefault(); finish(false); };
    byId('confirmForm').onsubmit = event => {
      event.preventDefault();
      if (!match || field.value === match) finish(true);
    };
    dialog.showModal();
    byId('confirmCancel').focus();
  });
}

function guardEditor(dialog, close, isDirty, isSaving) {
  const requestClose = async () => {
    if (isSaving()) return;
    if (isDirty() && !await confirmAction('放弃未保存的更改？', '关闭后，本次编辑的内容会丢失。', '放弃修改', {danger:true})) return;
    if (dialog.open && !isSaving()) dialog.close();
  };
  close.onclick = requestClose;
  dialog.oncancel = event => { event.preventDefault(); void requestClose(); };
}

function appendLog(raw) {
  const row = parseConsoleLine(raw, lastSeverity);
  lastSeverity = row.severity;
  return row;
}

let pausedEntries = null, logQuery = '', searchTimer, programmedTop = null;
let drawnSearch, drawnLevel;
const drawnLogRows = new Map();
function logFollow(enabled) {
  follow.checked = enabled;
  byId('pauseLog').checked = !enabled;
  byId('logBottom').hidden = enabled;
  if (enabled) { pausedEntries = null; drawLog(); }
  else if (!pausedEntries) pausedEntries = entries;
}
function trackLogScroll() {
  if (!lines.clientHeight || (programmedTop !== null && Math.abs(lines.scrollTop - programmedTop) < 1)) return;
  programmedTop = null;
  const atBottom = lines.scrollHeight - lines.clientHeight - lines.scrollTop <= 24;
  if (follow.checked !== atBottom) logFollow(atBottom);
}
lines.addEventListener('scroll', trackLogScroll, {passive:true});
byId('logBottom').onclick = () => { logFollow(true); lines.focus({preventScroll:true}); };
for (const radio of document.querySelectorAll('[name=scrollMode]')) radio.onchange = () => logFollow(follow.checked);
function highlight(element, pattern) {
  const text = element.textContent;
  let offset = 0;
  for (const match of text.matchAll(pattern)) {
    if (!offset) element.replaceChildren();
    element.append(text.slice(offset, match.index), make('mark', match[0]));
    offset = match.index + match[0].length;
  }
  if (offset) element.append(text.slice(offset));
  return offset > 0;
}
function drawLog() {
  if (byId('workspace').dataset.view !== 'console') return;
  const source = pausedEntries || entries, matched = filteredConsoleLines(source, level.value, logQuery);
  const shown = matched.filter(row => row.text || !row.raw);
  const filtered = Boolean(logQuery || level.value);
  byId('logCount').textContent = (filtered ? shown.length + ' / ' : '') + (source.length === 400 ? '最近 ' : '') + (filtered ? source.length : shown.length) + ' 行';
  byId('resetLog').hidden = !(search.value || level.value);
  byId('exportLog').disabled = !matched.length;
  const oldScroll = lines.scrollTop;
  if (drawnSearch !== logQuery || drawnLevel !== level.value) {
    lines.replaceChildren();
    drawnLogRows.clear();
    drawnSearch = logQuery;
    drawnLevel = level.value;
  }
  // 同一筛选下日志只会从开头淘汰、从末尾追加，仍可见的行继续复用节点。
  const retained = new Set(shown);
  for (const [row, node] of drawnLogRows) {
    if (!retained.has(row)) { node.remove(); drawnLogRows.delete(row); }
  }
  const fragment = document.createDocumentFragment();
  const pattern = logQuery && new RegExp(escapeSearch(logQuery), 'giu');
  for (const row of shown) {
    if (drawnLogRows.has(row)) continue;
    const el = make('div', undefined, 'entry');
    el.title = row.text;
    const time = make('time', row.time), severity = make('b', row.time ? row.severity : '', row.severity.toLowerCase());
    const message = make('span', row.message, 'message');
    if (pattern) {
      const hits = [time, severity, message].map(part => highlight(part, pattern));
      if (!hits.includes(true)) { message.textContent = row.text; highlight(message, pattern); }
    }
    el.append(time, severity, message);
    drawnLogRows.set(row, el);
    fragment.append(el);
  }
  if (!shown.length) lines.replaceChildren(make('div', source.length ? '没有匹配的日志' : '等待服务器写入日志…', 'logempty'));
  else { lines.querySelector('.logempty')?.remove(); lines.append(fragment); }
  lines.scrollTop = follow.checked ? lines.scrollHeight : oldScroll;
  programmedTop = lines.scrollTop;
}

byId('exportLog').onclick = () => {
  const shown = filteredConsoleLines(pausedEntries || entries, level.value, logQuery);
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
  if (byId('activityCard').hidden || !hasCapability('operators')) return;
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
    if (!link) continue;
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
    row.append(player);
    if (hasCapability('rules')) {
      const latency = make('td', '', 'latency'), historyLink = make('a', undefined, 'latency-link');
      historyLink.title = '查看玩家延迟、入口和同期 TPS';
      latency.append(historyLink);
      row.append(make('td'), latency);
    }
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
    cell.colSpan = hasCapability('rules') ? 3 : 1;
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
  const names = [...(game.names || [])].sort();
  const key = JSON.stringify([hasCapability('rules'), game.online, game.count, game.limit, names]);
  if (key !== playerKey) {
    playerKey = key;
    byId('playerCount').textContent = game.online ? game.count + ' / ' + game.limit : '—';
    updateRoster(game, names);
  }
  // 延迟刷新时保留玩家按钮，避免中断键盘操作。
  if (!hasCapability('rules')) return;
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
    if (output.textContent === (value ? value + (unit ? ' ' + unit : '') : '—')) continue;
    output.textContent = value || '—';
    if (value && unit) output.append(' ', make('small', unit));
  }
}

let pollTimer, polling = false, pollAgain = false;
function refreshState() {
  if (polling) pollAgain = true;
  else void poll();
}
async function poll() {
  clearTimeout(pollTimer);
  if (!hasPanelInstance() || document.hidden || polling) return;
  polling = true;
  const revision = actionRevision;
  try {
    const wantDisconnects = hasCapability('operators') && !byId('activityCard').hidden && byId('activityDisconnects').checked;
    const workspace = byId('workspace').dataset;
    const wantBackups = workspace.view === 'world' && ['backups','chunks'].includes(workspace.section);
    const wantAccess = workspace.view === 'access' && !byId('adminCard').hidden && hasCapability('operators');
    const response = await panelRequest('/api/state?cursor=' + encodeURIComponent(cursor) + (wantAccess ? '&access=1' : '&access=0') +
      (wantDisconnects ? '&disconnects=1' : '') + (wantBackups ? '&backups=1' : ''));
    if (!response.ok) throw new Error((await response.json()).error || '无法读取服务端状态');
    const data = await response.json();
    if (revision !== actionRevision || !hasPanelInstance()) return;
    if (pendingWorld === 'sync') {
      pendingWorld = '';
      syncButton.button.textContent = syncButton.label;
      syncButton.button.removeAttribute('aria-busy');
      syncButton = null;
    }
    panelData = data;
    connected = true;
    const {identity, game, ops, ranks, log, world, disconnects} = data;
    applyProfile(data.compatibility);
    byId('connectionIssue').hidden = true;
    if (wantDisconnects) lastDisconnects = disconnects ?? null;
    const state = game.processActive ? '等待游戏服响应' : '已停服';
    const live = hasCapability('players') ? '游戏服在线' : '进程运行中';
    setText('status', game.online ? live : state);
    byId('status').classList.toggle('up', game.online);
    const heading = byId('serverName');
    heading.textContent = heading.title = identity.name;
    byId('version').textContent = identity.software;
    document.title = identity.name + ' · ' + byId('viewTitle').textContent;
    byId('sync').textContent = '同步于 ' + new Date().toLocaleTimeString('zh-CN', {hour12:false});
    drawPerformance(game.performance);
    drawOverview(data);
    paintWorldControls();
    if (previousWorldBusy && !world.busy) window.updateMonitorView?.();
    previousWorldBusy = world.busy;
    if (hasCapability('players') && !document.querySelector('.people').hidden) drawPlayers(game);
    if (wantAccess && !byId('adminCard').hidden && hasCapability('operators') && Array.isArray(ops) && ranks) {
      setAccessPending(false);
      drawOps(ops, ranks, world);
    }
    if (log.reset || log.lines.length) {
      trackLogScroll();
      if (log.reset) { entries = []; lastSeverity = ''; }
      entries = entries.concat(log.lines.map(appendLog)).slice(-400);
      if (follow.checked) drawLog();
    }
    drawActivity();
    cursor = log.cursor;
  } catch (error) {
    if (revision !== actionRevision || !hasPanelInstance()) return;
    connected = false;
    lastDisconnects = null;
    drawActivity();
    setText('status', '面板未同步');
    const issue = byId('connectionIssue');
    issue.hidden = false;
    setText('connectionIssue', '暂时无法读取服务端状态，将自动重试。' + (error instanceof TypeError || error instanceof SyntaxError ? '' : error.message));
    setText('controlHint', '等面板重新连上后，即可操作当前服务端。');
    byId('controlHint').hidden = false;
    setText('overviewPlayers', '—');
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
    byId('saveRules').disabled = byId('saveDistances').disabled = true;
    paintCommandControls();
    byId('ruleStatus').textContent = '面板连接中断';
    byId('newRank').disabled = byId('grantOp').disabled = true;
    if (rankState) drawOps(rankOps, {...rankState, ready:false, message:'面板连接中断'}, {name:rankWorld, busy:true});
  } finally {
    polling = false;
    if (!document.hidden && hasPanelInstance()) pollTimer = setTimeout(poll, pollAgain ? 0 : 1500);
    pollAgain = false;
  }
}
document.addEventListener('visibilitychange', () => {
  if (document.hidden) clearTimeout(pollTimer);
  else void poll();
});

async function submit(body, button, feedback, label = '处理中…') {
  if (button.matches(':disabled') || button.hasAttribute('aria-busy')) return false;
  const original = button.textContent;
  button.disabled = true;
  button.setAttribute('aria-busy', 'true');
  button.textContent = label;
  try {
    const response = await panelRequest('/api/action', {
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
  finally {
    button.removeAttribute('aria-busy');
    button.textContent = original;
    button.disabled = false;
  }
}

let panelData, connected = false, pendingWorld = '', syncButton, actionRevision = 0, previousWorldBusy = false;
function paintCommandControls() {
  const game = panelData?.game;
  const online = Boolean(connected && game?.online && managed(game));
  const hint = !connected ? '面板暂未同步，连接恢复后可发送命令。' : game?.processActive && !managed(game) ?
    '游戏服由其他控制台运行。请在原控制台正常停服，再从概览开服以发送命令。' :
    game?.processActive ? '正在等待游戏服响应。' : '游戏服已停服，前往概览开服后可发送命令。';
  byId('commandHint').hidden = online;
  if (!online) setText('commandHint', hint);
  for (const button of [byId('sendCommand'), ...byId('shortcuts').querySelectorAll('[data-query]')]) {
    button.disabled = !online || button.hasAttribute('aria-busy');
  }
}
function paintWorldControls() {
  if (!panelData) return;
  paintCommandControls();
  if (!connected) return;
  const {game, world, maintenance, backups, emptyBackup, chunky} = panelData;
  for (const button of powerButtons) {
    const start = button.dataset.power === 'start-server';
    button.hidden = start ? game.processActive : !game.processActive;
    const ready = start ? !game.processActive : managed(game) && (button.dataset.power === 'stop-server' ? game.processActive : game.online);
    button.disabled = Boolean(pendingWorld || world.busy || !ready);
  }
  const reset = byId('newWorld');
  reset.disabled = Boolean(!hasCapability('worlds') || pendingWorld || world.busy || !game.online || !managed(game));
  reset.dataset.current = world.name ?? '';
  byId('worldInfo').textContent = world.name + ' · 视距 ' + world.view + ' · 模拟距离 ' + world.simulation;
  byId('boundGameDir').textContent = world.directory ? '服务端目录 · ' + world.directory : '';
  byId('offlineLoginHint').hidden = !game.offlineLogin;
  const steady = !world.busy && ((game.online && ['服务端已启动','服务端进程已启动，可在控制台查看加载进度'].includes(world.progress)) ||
    (!game.processActive && world.progress === '游戏服已停止，可从面板再次开服'));
  setText('worldProgress', steady ? '' : world.progress || '');
  byId('profileServer').disabled = Boolean(!hasCapability('profile') || !game.online || !managed(game) || world.busy || pendingWorld);
  if (byId('workspace').dataset.view !== 'world') return;
  if (hasCapability('rules') || hasCapability('startup')) drawWorldForms(world, game);
  if (hasCapability('worlds')) drawMaintenance(maintenance, game, world);
  if (Object.hasOwn(panelData, 'backups') && hasCapability('worlds')) drawBackups(backups, game, world);
  if (Object.hasOwn(panelData, 'emptyBackup') && hasCapability('worlds')) drawEmptyBackup(emptyBackup, game, world);
  if (Object.hasOwn(panelData, 'chunky') && hasCapability('chunky')) drawChunky(chunky, world);
}
async function submitWorld(body, button, feedback) {
  if (pendingWorld || !connected || button.matches(':disabled') || body.current !== panelData?.world.name) return false;
  const posting = submit(body, button, feedback);
  pendingWorld = 'sending';
  paintWorldControls();
  const ok = await posting;
  pendingWorld = ok ? 'sync' : '';
  if (ok) {
    actionRevision++;
    syncButton = {button, label:button.textContent};
    button.textContent = '等待同步…';
    button.setAttribute('aria-busy', 'true');
  }
  paintWorldControls();
  if (!connected) button.disabled = true;
  return ok;
}

const ruleSwitches = ['keepInventory', 'allowFlight', 'protectExplosionBlocks', 'doFireTick', 'mobGriefing'];
const ruleEdit = {form:byId('ruleForm'), save:byId('saveRules'), discard:byId('discardRules'), hint:byId('ruleDraftStatus')};
const startupEdit = {form:byId('distanceForm'), save:byId('saveDistances'), discard:byId('discardStartup'), hint:byId('startupDraftStatus')};
let heapScale = 1024;
const heapField = key => key === 'heapInitial' || key === 'heapMax';
function draftValue(edit, key) {
  const field = edit.form.elements.namedItem(key);
  return heapField(key) && field.value !== '' ? String(field.valueAsNumber * heapScale) : field.value;
}
function putDraftValue(edit, key, value) {
  edit.form.elements.namedItem(key).value = heapField(key) && value !== '' ? Number(value) / heapScale : value;
}
function dirtyDraft(edit) {
  return Object.entries(edit.base || {}).some(([key,value]) => draftValue(edit,key) !== value);
}
function syncDraft(edit, world, values, force = false) {
  edit.current = world;
  edit.latest = values;
  if (!values || (!force && edit.world !== world && dirtyDraft(edit))) return;
  const reset = force || edit.world !== world || !edit.base;
  for (const [key,value] of Object.entries(values)) {
    if (reset || !Object.hasOwn(edit.base, key) || draftValue(edit,key) === edit.base[key]) putDraftValue(edit,key,value);
  }
  edit.base = {...(reset ? {} : edit.base), ...values};
  edit.world = world;
}
function beforeDraftUnload(event) { event.preventDefault(); event.returnValue = ''; }
function syncUnloadGuard() {
  if (document.querySelector('[data-dirty="true"]')) window.addEventListener('beforeunload', beforeDraftUnload);
  else window.removeEventListener('beforeunload', beforeDraftUnload);
}
function validateHeap() {
  const initial = byId('heapInitial'), max = byId('heapMax');
  const enabled = Boolean(panelData?.world.heap);
  let message = '';
  for (const input of [initial,max]) {
    let error = '';
    if (enabled) {
      const n = input.valueAsNumber * heapScale;
      if (!Number.isFinite(n) || n < 1) error = '请输入大于零的内存，最小为 1 MiB。';
      else if (!Number.isInteger(n)) error = '内存须能换算为整数 MiB。可填 4.25 GiB，或切到 MiB 输入整数。';
      else if (n > panelData.world.hostMiB) error = '内存不能超过本机的 ' + panelData.world.hostMiB / 1024 + ' GiB。';
      else if (input === max && initial.valueAsNumber > max.valueAsNumber) error = '初始堆内存不能大于最大堆内存。';
    }
    input.setCustomValidity(error);
    input.setAttribute('aria-invalid', String(Boolean(error)));
    if (!message) message = error;
  }
  byId('heapError').textContent = message;
  byId('heapError').hidden = !message;
  return !message;
}
function paintDrafts() {
  if (!panelData) return;
  const validHeap = validateHeap();
  for (const edit of [ruleEdit,startupEdit]) {
    const dirty = dirtyDraft(edit), stale = edit.world !== edit.current;
    const missing = Object.keys(edit.base || {}).some(key => edit.latest && !Object.hasOwn(edit.latest,key) && draftValue(edit,key) !== edit.base[key]);
    edit.form.dataset.dirty = String(dirty);
    edit.hint.hidden = !dirty;
    edit.hint.textContent = stale ? '存档已切换。放弃旧存档草稿后可编辑当前存档。' :
      missing ? '有未保存的更改，等待读取对应的服务器设置。' : '有未保存的更改';
    edit.discard.hidden = !dirty;
    edit.discard.disabled = Boolean(pendingWorld);
    edit.save.disabled = !dirty || !connected || !edit.available || stale || missing ||
      (edit === startupEdit && (!validHeap || !byId('viewDistance').validity.valid || !byId('simulationDistance').validity.valid));
  }
  byId('worldDraftBadge').hidden = !dirtyDraft(ruleEdit) && !dirtyDraft(startupEdit);
  syncUnloadGuard();
}
function drawWorldForms(world, game) {
  const rules = world.rules;
  const values = rules && {ruleMode:rules.mode, ruleDifficulty:rules.difficulty};
  for (const key of ruleSwitches) {
    const available = typeof rules?.[key] === 'boolean';
    for (const radio of ruleEdit.form.elements.namedItem(key)) radio.disabled = !available;
    if (available) values[key] = String(rules[key]);
  }
  syncDraft(ruleEdit,world.name,values);
  ruleEdit.available = Boolean(hasCapability('rules') && managed(game) && game.online && rules && !world.busy && !pendingWorld);
  byId('rules').disabled = !ruleEdit.available;
  const optionLabel = (id,v) => Array.from(byId(id).options).find(o=>o.value===v)?.text || v;
  byId('ruleStatus').textContent = !game.online ? '游戏服离线' : !rules ? '等待读取当前规则…' :
    '当前：' + optionLabel('ruleMode',rules.mode) + ' · ' + optionLabel('ruleDifficulty',rules.difficulty) + ' · 死亡不掉落' + (rules.keepInventory ? '开' : '关');
  const startup = {viewDistance:String(world.view), simulationDistance:String(world.simulation)};
  if (world.heap) Object.assign(startup,{heapInitial:String(world.heap.initialMiB),heapMax:String(world.heap.maxMiB)});
  syncDraft(startupEdit,world.name,startup);
  for (const key of ['heapInitial','heapMax']) byId(key).disabled = !world.heap;
  byId('heapUnit').disabled = !world.heap;
  byId('heapHint').textContent = world.heap ? '本机内存 ' + world.hostMiB / 1024 + ' GiB' : '未能读取开服内存';
  const offline = !game.processActive;
  startupEdit.available = Boolean(hasCapability('startup') && !world.busy && !pendingWorld && ((managed(game) && game.online) || (offline && world.heap)));
  byId('distances').disabled = !startupEdit.available;
  if (!startupEdit.save.hasAttribute('aria-busy')) startupEdit.save.textContent = offline ? '保存并开服' : '保存并重启';
  paintDrafts();
}
for (const edit of [ruleEdit,startupEdit]) {
  edit.form.addEventListener('input', paintDrafts);
  edit.form.addEventListener('change', paintDrafts);
  edit.discard.onclick = () => {
    if (edit.latest) syncDraft(edit, edit.current, edit.latest, true);
    else if (edit.base) {
      for (const [key,value] of Object.entries(edit.base)) putDraftValue(edit,key,value);
    }
    paintDrafts();
  };
}
byId('heapUnit').onchange = () => {
  const fields = ['heapInitial','heapMax'], values = fields.map(key => draftValue(startupEdit,key));
  heapScale = byId('heapUnit').value === 'GiB' ? 1024 : 1;
  fields.forEach((key,i) => {
    putDraftValue(startupEdit,key,values[i]);
    byId(key).step = heapScale === 1 ? '1' : 'any';
    byId(key).min = heapScale === 1 ? '1' : '0';
  });
  paintDrafts();
};
ruleEdit.form.onsubmit = async event => {
  event.preventDefault();
  if (ruleEdit.save.disabled) return;
  const previous = panelData.world.rules;
  const rules = {mode:byId('ruleMode').value, difficulty:byId('ruleDifficulty').value};
  for (const key of ruleSwitches) {
    if (typeof previous[key] === 'boolean') rules[key] = draftValue(ruleEdit,key) === 'true';
  }
  await submitWorld({action:'save-rules',current:ruleEdit.world,previous,rules},ruleEdit.save);
};

function drawMaintenance(plan, game, world) {
  const start = byId('planMaintenance'), cancel = byId('cancelMaintenance');
  const queued = plan && ['waiting','countdown','restarting'].includes(plan.phase);
  start.hidden = Boolean(queued);
  start.disabled = !hasCapability('players') || !plan || !game.online || !managed(game) || world.busy || pendingWorld;
  cancel.hidden = !queued;
  cancel.disabled = !queued || plan.phase === 'restarting' || pendingWorld;
  cancel.dataset.ticket = plan?.id || '';
  byId('maintenanceStatus').textContent = plan?.message || '等待读取维护状态…';
}
for (const [id, action] of [['planMaintenance','schedule-empty-restart'], ['cancelMaintenance','cancel-empty-restart'], ['profileServer','profile-server'], ['scheduleBackup','schedule-empty-backup'], ['cancelBackup','cancel-empty-backup']]) {
  byId(id).onclick = async event => {
    const button = event.currentTarget;
    if (button.disabled || pendingWorld) return;
    const body = {action, current:byId('newWorld').dataset.current, id:button.dataset.ticket};
    if (action === 'schedule-empty-restart' && !await confirmAction('安排一次空服重启？', '连续空服 60 秒后，服务器会保存并重新载入当前存档。', '安排空服重启')) return;
    await submitWorld(body, button);
  };
}
function drawEmptyBackup(plan, game, world) {
  const start = byId('scheduleBackup'), cancel = byId('cancelBackup');
  const queued = plan && ['waiting','countdown','backing-up'].includes(plan.phase);
  start.hidden = Boolean(queued);
  start.disabled = !hasCapability('players') || !plan || !game.online || !managed(game) || world.busy || pendingWorld;
  cancel.hidden = !queued;
  cancel.disabled = !queued || plan.phase === 'backing-up' || pendingWorld;
  cancel.dataset.ticket = plan?.id || '';
  byId('backupPlanStatus').textContent = plan && plan.phase !== 'idle' ? plan.message :
    game.online ? '空服备份会等最后一位玩家离开满 60 秒，生成一次恢复点。' :
    game.processActive ? '等待游戏服启动或停止完成。' : '游戏服已停服，可点「立即备份」。';
}
const chunkyPhases = {waiting:'等待空服', running:'正在预生成', pausing:'正在暂停，等待已提交的区块完成',
  paused:'已暂停，保留进度', done:'预生成完成', cancelled:'预生成已取消', error:'预生成已停止'};
function drawChunky(state, world) {
  const form = byId('chunkyForm'), job = state?.job, progress = byId('chunkyProgress');
  const canChange = state?.ready && managed(panelData.game) && !world.busy && !pendingWorld;
  const active = job && ['waiting','running','pausing','paused'].includes(job.phase);
  form.dataset.session = state?.session || '';
  form.dataset.job = job?.id || '';
  form.dataset.world = world.name;
  if (active && form.dataset.displayed !== job.id) {
    byId('chunkyX').value = job.x; byId('chunkyZ').value = job.z; byId('chunkyRadius').value = job.radius;
    form.dataset.displayed = job.id;
  } else if (!active) delete form.dataset.displayed;
  byId('chunkyFields').disabled = !canChange || Boolean(active);
  byId('startChunky').hidden = Boolean(active);
  const cancel = byId('cancelChunky');
  cancel.hidden = !active;
  cancel.disabled = !canChange || !active;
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
  if (pendingWorld || !form.dataset.session) return;
  const body = {action, current:form.dataset.world, session:form.dataset.session};
  if (action === 'start-chunky') {
    Object.assign(body, {x:byId('chunkyX').valueAsNumber, z:byId('chunkyZ').valueAsNumber, radius:byId('chunkyRadius').valueAsNumber});
  } else {
    body.id = form.dataset.job;
    if (!await confirmAction('取消预生成？', '已经生成的区块会保留。', '取消预生成')) return;
  }
  await submitWorld(body, button, byId('chunkyStatus'));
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
  const busy = pendingWorld || world.busy || (game.processActive && (!game.online || !managed(game)));
  backupOnline = game.online;
  byId('backupWorld').disabled = busy;
  select.disabled = byId('restoreWorld').disabled = !hasCapability('restore') || busy || !points.length;
}
for (const id of ['backupWorld', 'restoreWorld']) byId(id).onclick = async event => {
  const button = event.currentTarget, current = byId('newWorld').dataset.current;
  if (button.disabled || pendingWorld || !current) return;
  const body = {action:'backup-world', current};
  if (id === 'restoreWorld') {
    const select = byId('recoveryPoint');
    if (!select.value) return;
    Object.assign(body, {action:'restore-world', point:select.value, wasOnline:backupOnline});
    const message = current + ' 将恢复到 ' + select.selectedOptions[0].text + '。\n' +
      (backupOnline ? '在线玩家会断开，恢复完成后自动开服。' : '恢复完成后保持停服。') + '当前进度会另存为恢复点。';
    if (!await confirmAction('恢复所选存档？', message, '确认恢复', {danger:true})) return;
  }
  await submitWorld(body, button, byId('recoveryStatus'));
};
byId('exportJoinCheck').onclick = async event => {
  const button = event.currentTarget;
  button.disabled = true;
  try {
    const response = await panelRequest('/api/join-check.html');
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
  const current = byId('newWorld').dataset.current, verb = button.textContent;
  if (action !== 'start-server' && !await confirmAction(verb + '当前服务器？', '将保存 ' + current + '，在线玩家会断开连接。', '确认' + verb, {danger:true})) return;
  await submitWorld({action,current}, button);
};
byId('newWorld').onclick = async event => {
  const button = event.currentTarget, current = button.dataset.current;
  if (!await confirmAction('替换当前存档并开启新档？', '在线玩家会断开。新档保存后，旧世界及角色进度将移入 macOS 废纸篓，或 Linux 和 Windows 服务端的 .mc-panel/retired-worlds/。', '替换并开启新档', {danger:true,match:current})) return;
  await submitWorld({action:'new-world',current}, button);
};

startupEdit.form.onsubmit = async event => {
  event.preventDefault();
  if (startupEdit.save.disabled || !validateHeap()) return;
  const current = startupEdit.world, fromOffline = !panelData.game.processActive;
  const previous = JSON.stringify(startupEdit.latest);
  const view = byId('viewDistance').valueAsNumber, simulation = byId('simulationDistance').valueAsNumber;
  const request = {action:'save-distances',current,view,simulation};
  let sizes = '';
  if (panelData.world.heap) {
    const initialMiB = Number(draftValue(startupEdit,'heapInitial')), maxMiB = Number(draftValue(startupEdit,'heapMax'));
    Object.assign(request,{action:'save-startup',heap:{initialMiB,maxMiB},fromOffline});
    sizes = '，堆内存 ' + initialMiB / 1024 + '–' + maxMiB / 1024 + ' GiB';
  }
  const verb = fromOffline ? '保存并开服' : '保存并重启';
  const message = current + ' · 视距 ' + view + '、模拟距离 ' + simulation + sizes + '。' +
    (fromOffline ? '保存后将启动服务器。' : '在线玩家会短暂断开。');
  if (!await confirmAction(verb + '？', message, verb, {danger:!fromOffline})) return;
  if (current !== panelData.world.name || previous !== JSON.stringify(startupEdit.latest) || fromOffline !== !panelData.game.processActive) {
    notice('存档、启动设置或开服状态已变化，请核对后重新确认。', true);
    return;
  }
  await submitWorld(request, startupEdit.save);
};

byId('shortcuts').addEventListener('click', event => {
  const button = event.target.closest('button[data-query]');
  if (button && connected && panelData.game.online) submit({action:'command', command:button.dataset.query}, button).finally(paintCommandControls);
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
    applyLogFilter();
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
  if (!connected || !panelData?.game.online || byId('sendCommand').disabled) return;
  const sent = command.value;
  if (sent.includes('<玩家>')) { notice('请先填写目标玩家昵称', true); command.focus(); return; }
  if (await submit({action:'command', command:sent}, byId('sendCommand'))) {
    if (history.at(-1) !== sent) history.push(sent);
    if (history.length > 50) history.shift();
    historyIndex = history.length; draft = '';
    if (command.value === sent) command.value = '';
    command.focus();
  }
  paintCommandControls();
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
byId('grantOp').onclick = async event => {
  const button = event.currentTarget, field = byId('opName'), name = field.value.trim();
  if (!name || !field.reportValidity()) { field.focus(); return; }
  if (await confirmAction('授予完整 OP 权限？', name + ' 将能使用完整的管理员指令。', '授予 OP', {danger:true}) &&
      await submit({action:'op',name},button) && field.value.trim() === name) field.value = '';
};
function applyLogFilter() {
  clearTimeout(searchTimer);
  logQuery = search.value.trim();
  drawLog();
}
search.oninput = () => {
  clearTimeout(searchTimer);
  byId('resetLog').hidden = !(search.value || level.value);
  searchTimer = setTimeout(applyLogFilter, 150);
};
level.onchange = applyLogFilter;
byId('resetLog').onclick = () => { search.value = level.value = ''; applyLogFilter(); search.focus(); };
