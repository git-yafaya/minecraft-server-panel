'use strict';
const byId = id => document.getElementById(id);
const entryLabel = name => name.endsWith('入口') ? name : name + '入口';
const lines = byId('lines');
const follow = byId('follow');
const showCollection = byId('showCollection'), collectionKey = 'mc-panel.showCollection';
try { showCollection.checked = localStorage.getItem(collectionKey) === '1'; } catch { showCollection.checked = false; }
const search = byId('search');
const level = byId('level');
const command = byId('command');
const history = [];
let draft = '', historyIndex = 0, cursor = '', entries = [];
let noticeTimer, lastSeverity = '';
const make = (tag, text, className) => {
  const element = document.createElement(tag);
  if (text !== undefined) element.textContent = text;
  if (className) element.className = className;
  return element;
};
function initialAvatar(name) {
  const letters = Array.from(name || '');
  const avatar = make('span',(letters[0] || '·').toLocaleUpperCase(),'dash-avatar');
  const hash = letters.reduce((n,c) => (Math.imul(n,31) + c.codePointAt(0)) | 0,0);
  avatar.dataset.tone = Math.abs(hash) % 5;
  avatar.setAttribute('aria-hidden','true');
  return avatar;
}
const managed = game => game.managed !== false;

function dismissNotice() {
  clearTimeout(noticeTimer);
  byId('notice').hidden = true;
  byId('notice').inert = true;
}
byId('dismissNotice').onclick = dismissNotice;
function notice(text, error = false) {
  const box = byId('notice'), message = byId('noticeText');
  clearTimeout(noticeTimer);
  box.classList.toggle('error', error);
  message.setAttribute('role', error ? 'alert' : 'status');
  box.inert = false;
  box.hidden = false;
  message.textContent = text;
  noticeTimer = setTimeout(dismissNotice, error ? 9000 : 4500);
}

function confirmAction(title, message, action, {danger = false, match = '', matchLabel = '当前存档名', items = []} = {}) {
  const dialog = byId('confirmDialog'), field = byId('confirmMatch'), accept = byId('confirmAccept');
  if (dialog.open) return Promise.resolve(false);
  // 原生 close 事件尚未派发时，先结算上一次已关闭的确认。
  dialog.onclose?.();
  byId('confirmTitle').textContent = title;
  byId('confirmMessage').textContent = message;
  const list = byId('confirmItems');
  list.replaceChildren(...items.map(text => make('li',text)));
  list.hidden = !items.length;
  const label = byId('confirmMatchLabel');
  label.hidden = !match;
  label.firstElementChild.textContent = match ? '输入' + matchLabel + ' ' + match + ' 以确认' : '';
  field.value = '';
  field.disabled = !match;
  accept.className = danger ? 'btn-danger' : 'primary';
  accept.textContent = action;
  accept.disabled = Boolean(match);
  field.oninput = () => { accept.disabled = field.value !== match; };
  return new Promise(resolve => {
    const finish = confirmed => {
      dialog.onclose = null;
      if (dialog.open) dialog.close();
      resolve(confirmed);
    };
    dialog.onclose = () => { if (!dialog.open) finish(false); };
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

function appendLog(raw, collection, panel) {
  const row = parseConsoleLine(raw, lastSeverity);
  row.collection = collection;
  row.panel = panel;
  if (panel) row.message = row.message.replace(/^面板：/, '');
  if (!panel) lastSeverity = row.severity;
  return row;
}

let pausedEntries = null, logQuery = '', searchTimer, programmedTop = null;
let drawnSearch, drawnLevel, drawnCollection;
const drawnLogRows = new Map();
function logFollow(enabled) {
  follow.checked = enabled;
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
  const source = pausedEntries || entries, matched = filteredConsoleLines(source, level.value, logQuery, showCollection.checked);
  const shown = matched.filter(row => row.text || !row.raw);
  const filtered = Boolean(logQuery || level.value);
  setText('logCount', (filtered ? shown.length + ' / ' : '') + (source.length === 400 ? '最近 ' : '') + (filtered ? source.length : shown.length) + ' 行');
  byId('resetLog').hidden = !(search.value || level.value);
  byId('exportLog').disabled = !matched.length;
  const oldScroll = lines.scrollTop;
  if (drawnSearch !== logQuery || drawnLevel !== level.value || drawnCollection !== showCollection.checked) {
    lines.replaceChildren();
    drawnLogRows.clear();
    drawnSearch = logQuery;
    drawnLevel = level.value;
    drawnCollection = showCollection.checked;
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
    const el = createConsoleEntry(row, pattern);
    drawnLogRows.set(row, el);
    fragment.append(el);
  }
  if (!shown.length) {
    const message = source.length ? '没有匹配的日志' : '暂无日志';
    if (lines.firstElementChild?.textContent !== message) lines.replaceChildren(make('div', message, 'logempty'));
  } else {
    lines.querySelector('.logempty')?.remove();
    if (fragment.childNodes.length) lines.append(fragment);
  }
  lines.scrollTop = follow.checked ? lines.scrollHeight : oldScroll;
  programmedTop = lines.scrollTop;
}

byId('exportLog').onclick = () => {
  const shown = filteredConsoleLines(pausedEntries || entries, level.value, logQuery, showCollection.checked);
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

let pollTimer, polling = false, pollAgain = false;
let cursorIncludesCollection = false;
showCollection.onchange = () => {
  try { localStorage.setItem(collectionKey, showCollection.checked ? '1' : '0'); } catch { /* 当前窗口仍保留选择。 */ }
  drawLog();
  refreshState();
};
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
    const view = byId('workspace').dataset.view;
    const wantDisconnects = wantsPlayerDisconnects(), wantAccess = wantsPlayerPermissions();
    const includeCollection = view === 'console' && showCollection.checked;
    const changedLogMode = includeCollection !== cursorIncludesCollection;
    const params = new URLSearchParams({cursor:changedLogMode ? '' : cursor, access:wantAccess ? '1' : '0'});
    if (includeCollection) params.set('includeCollection','1');
    if (view === 'overview') params.set('nextSchedule','1');
    if (wantDisconnects) params.set('disconnects','1');
    if (wantsPlayerSessions()) params.set('sessions','1');
    if (view === 'backups') params.set('backups','1');
    if (view === 'world' && hasCapability('chunky')) params.set('chunky','1');
    if (view === 'settings') params.set('extensions','1');
    const response = await panelRequest('/api/state?' + params);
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
    restartDeadline = performance.now() + (data.crashRestart?.remainingMs || 0);
    connected = true;
    const {identity, game, ops, ranks, log, world, disconnects} = data;
    applyProfile(data.compatibility);
    byId('connectionIssue').hidden = true;
    if (wantDisconnects) lastDisconnects = disconnects ?? null;
    drawInstanceDetails(data);
    window.checkJavaStart?.(data);
    drawCrashBanner(data.crashAlert, data.crashRestart);
    paintWorldControls();
    if (previousWorldBusy && !world.busy) window.updateMonitorView?.();
    previousWorldBusy = world.busy;
    drawPlayers(game);
    if (wantAccess && !byId('adminCard').hidden && hasCapability('operators') && Array.isArray(ops) && ranks) {
      setAccessPending(false);
      drawOps(ops, ranks, world);
    }
    if (log.reset || log.lines.length) {
      trackLogScroll();
      if (log.reset) { entries = []; lastSeverity = ''; }
      const collection = new Set(log.collection), panelRows = new Set(log.panel);
      entries = entries.concat(log.lines.map((raw, i) => appendLog(raw, collection.has(i), panelRows.has(i)))).slice(-400);
      if (changedLogMode && pausedEntries && view === 'console') pausedEntries = entries;
      if (follow.checked || changedLogMode) drawLog();
    }
    drawActivity();
    drawDashboard(data, entries);
    window.paintAddonControls?.();
    window.paintListControls?.();
    cursor = log.cursor;
    cursorIncludesCollection = includeCollection;
  } catch (error) {
    if (revision !== actionRevision || !hasPanelInstance()) return;
    connected = false;
    lastDisconnects = null;
    drawActivity();
    setText('status', '面板未同步');
    byId('status').title = '';
    const issue = byId('connectionIssue');
    issue.hidden = false;
    setText('connectionIssue', '暂时无法读取服务端状态，将自动重试。' + (error instanceof TypeError || error instanceof SyntaxError ? '' : error.message));
    byId('status').classList.remove('up','busy');
    delete byId('status').dataset.state;
    drawDashboard(null, entries);
    window.paintAddonControls?.();
    window.paintListControls?.();
    paintWorldControls();
    byId('newRank').disabled = true;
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

async function postAction(body) {
  const response = await panelRequest('/api/action', {
    method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body)
  });
  const result = await response.json();
  if (!response.ok) throw Error(result.error || '操作失败');
  return result;
}
async function submit(body, button, feedback, label = '处理中……', perform = postAction) {
  if (button.matches(':disabled') || button.hasAttribute('aria-busy')) return false;
  const original = button.textContent;
  button.disabled = true;
  button.setAttribute('aria-busy', 'true');
  button.textContent = label;
  try {
    const result = await perform(body);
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
  const hint = !connected ? '等待面板重新连接' : game?.processActive && !managed(game) ?
    '请从原控制台停服后接管' :
    game?.processActive ? '等待服务端响应' : '开服后可发送指令';
  byId('commandHint').hidden = online;
  if (!online) setText('commandHint', hint);
  for (const button of [byId('sendCommand'), ...byId('shortcuts').querySelectorAll('[data-query]')]) {
    button.disabled = !online || button.hasAttribute('aria-busy');
  }
}
let restartDeadline = 0, restartTimer;
const cancelRestart = byId('cancelCrashRestart'), autoRestart = byId('autoRestart');
function drawRestartCountdown() {
  clearTimeout(restartTimer);
  if (!connected || !hasPanelInstance() || !panelData?.crashRestart?.id) return;
  const remaining = Math.max(0, restartDeadline - performance.now());
  const seconds = Math.ceil(remaining / 1000);
  setText('status', '即将重启 · ' + seconds + ' 秒');
  if (seconds > 0) restartTimer = setTimeout(drawRestartCountdown, remaining - (seconds - 1) * 1000 + 1);
}
cancelRestart.onclick = async () => {
  const id = panelData?.crashRestart?.id;
  if (!connected || !id) return;
  if (await submit({action:'cancel-crash-restart',id}, cancelRestart)) {
    if (panelData?.crashRestart?.id === id) delete panelData.crashRestart.id;
    actionRevision++;
  }
  paintWorldControls();
  refreshState();
};
autoRestart.onchange = async () => {
  if (!connected || autoRestart.disabled) return;
  const enabled = autoRestart.checked;
  autoRestart.disabled = true;
  autoRestart.setAttribute('aria-busy','true');
  try {
    const result = await postAction({action:'set-crash-restart',enabled});
    if (!hasPanelInstance()) return;
    actionRevision++;
    panelData.crashRestart.enabled = enabled;
    if (!enabled) delete panelData.crashRestart.id;
    notice(result.message);
  } catch (error) { notice(error.message,true); }
  finally {
    autoRestart.removeAttribute('aria-busy');
    paintWorldControls();
    refreshState();
  }
};
function paintWorldControls() {
  const restart = panelData?.crashRestart, waiting = Boolean(connected && restart?.id);
  clearTimeout(restartTimer);
  cancelRestart.hidden = !waiting;
  cancelRestart.disabled = !waiting || cancelRestart.hasAttribute('aria-busy');
  if (!autoRestart.hasAttribute('aria-busy')) {
    autoRestart.checked = restart?.enabled !== false;
    autoRestart.disabled = !connected || !restart;
  }
  const remove = byId('removeInstance');
  const running = Boolean(panelData?.game.processActive || panelData?.game.online);
  remove.disabled = !connected || !panelData || running || waiting || Boolean(panelData.world.busy || pendingWorld || remove.hasAttribute('aria-busy'));
  remove.title = waiting ? '请先取消自动重启' : running ? '请先停服' : '';
  paintCommandControls();
  paintWorldViews();
  const diagnose = byId('profileServer');
  const canSample = connected && panelData && hasCapability('profile') && panelData.game.online &&
    managed(panelData.game) && !panelData.world.busy && !pendingWorld;
  if (diagnose.disabled !== !canSample) {
    diagnose.disabled = !canSample;
    if (trendData && !trendData.profiles?.length) drawEmptyProfileHint(diagnose.hidden);
  }
  if (!connected || !panelData) {
    for (const button of powerButtons) button.disabled = true;
    window.updateCreatedStart?.();
    return;
  }
  const {game, world} = panelData;
  for (const button of powerButtons) {
    const start = button.dataset.power === 'start-server';
    button.hidden = waiting || (start ? game.processActive : !game.processActive);
    const ready = start ? !game.processActive : managed(game) && (button.dataset.power === 'stop-server' || game.online);
    button.disabled = Boolean(pendingWorld || world.busy || !ready);
    button.classList.toggle('primary', start && !['backups','schedules'].includes(byId('workspace').dataset.view) && !(byId('workspace').dataset.view === 'world' && hasWorldDraft()));
  }
  window.updateCreatedStart?.();
  const stopping = world.busy && /停服/.test(world.progress);
  const starting = !stopping && (game.state === 'starting' || world.busy && /开服|启动|载入/.test(world.progress));
  const label = stopping ? '停服中' : starting ? '开服中' : game.online ? '运行中' : game.processActive ? '服务端未响应' : '已停服';
  const status = byId('status');
  status.title = game.startFailure || '';
  if (waiting) {
    status.dataset.state = 'restart-pending';
    drawRestartCountdown();
  } else {
    if (starting) status.dataset.state = 'starting';
    else delete status.dataset.state;
    setText('status', game.startFailure ? '启动失败' : label);
  }
  status.classList.toggle('up', !waiting && label === '运行中');
  status.classList.toggle('busy', waiting || stopping || starting);
  const steady = !world.busy && ((game.online && ['服务端已启动','服务端进程已启动，可在控制台查看加载进度'].includes(world.progress)) ||
    (!game.processActive && world.progress === '服务端已停服'));
  const overview = byId('workspace').dataset.view === 'overview';
  setText('worldProgress', game.startFailure ? (overview ? '' : game.startFailure) : steady ? '' : world.progress || '');
}
async function submitWorld(body, button, feedback, perform = postAction) {
  if (pendingWorld || !connected || button.matches(':disabled') || body.current !== panelData?.world.name) return false;
  const posting = submit(body, button, feedback, '处理中……', perform);
  pendingWorld = 'sending';
  paintWorldControls();
  const ok = await posting;
  pendingWorld = ok ? 'sync' : '';
  if (ok) {
    actionRevision++;
    syncButton = {button, label:button.textContent};
    button.textContent = '等待同步……';
    button.setAttribute('aria-busy', 'true');
  }
  paintWorldControls();
  if (!connected) button.disabled = true;
  if (ok) refreshState();
  return ok;
}

byId('profileServer').onclick = event => submitWorld({action:'profile-server', current:panelData?.world.name}, event.currentTarget);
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
    notice('已导出进服自检页');
  } catch (error) { notice(error.message || '导出失败，请再试一次', true); }
  finally { button.disabled = false; }
};
const powerButtons = byId('powerActions').querySelectorAll('button');
byId('powerActions').onclick = async event => {
  const button = event.target.closest('button[data-power]');
  if (!button || button.disabled || pendingWorld) return;
  const action = button.dataset.power;
  const current = panelData.world.name;
  if (action !== 'start-server') {
    const stop = action === 'stop-server', custom = profile?.edition === 'custom';
    const verb = custom ? (stop ? '停止程序' : '重启程序') : (stop ? '保存并停服' : '保存并重启');
    const title = custom ? '确定' + verb + '？' : (stop ? '确定停服？' : '确定重启服务端？');
    const message = custom ? (stop ? '将向当前程序发送停止指令。' : '程序退出后将重新启动。') :
      '将保存 ' + current + '，在线玩家会断开连接。';
    if (!await confirmAction(title, message, verb, {danger:true})) return;
  }
  const body = {action,current};
  if (action === 'start-server' && window.startWithJava && registry?.canManageJava && profile?.edition === 'java') await window.startWithJava(body, button);
  else await submitWorld(body, button);
};
async function sendConsoleCommand(text, button) {
  if (!connected || !panelData?.game.online || !managed(panelData.game) || button.disabled) return false;
  const sent = await submit({action:'command',command:text}, button);
  if (sent) {
    if (history.at(-1) !== text) history.push(text);
    if (history.length > 50) history.shift();
    historyIndex = history.length;
  }
  paintCommandControls();
  return sent;
}
byId('shortcuts').addEventListener('click', event => {
  const button = event.target.closest('button[data-query]');
  if (button) return sendConsoleCommand(button.dataset.query, button);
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
    notice('请输入玩家名，或从「目标玩家」选择');
  } else if (hint) notice(hint);
}

function drawFavorites() {
  const list = byId('favoriteList');
  let saved;
  try {
    saved = favoriteCommands(window.localStorage);
  } catch {
    byId('favoriteCount').textContent = '—';
    list.replaceChildren(make('li', '无法读取收藏，请检查浏览器的网站存储权限。', 'empty'));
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
      catch { notice('无法移除收藏，请检查浏览器的网站存储权限。', true); return; }
      drawFavorites();
      byId('saveFavorite').focus();
      notice('已移除收藏');
    };
    row.append(fill, remove);
    return row;
  }));
  if (!saved.length) list.append(make('li', '输入指令后可点「收藏当前输入」。', 'empty'));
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
  const sent = command.value;
  if (sent.includes('<玩家>')) { notice('请先填写目标玩家名', true); command.focus(); return; }
  if (await sendConsoleCommand(sent, byId('sendCommand'))) {
    if (command.value === sent) command.value = '';
    showPlayerPicker();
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
function applyLogFilter() {
  clearTimeout(searchTimer);
  window.syncConsoleLevel?.();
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
