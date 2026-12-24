'use strict';
const byId = id => document.getElementById(id);
const entryLabel = name => name.endsWith('入口') ? name : name + '入口';
const lines = byId('lines');
// 日志停在底部时自动跟随；向上翻看即暂停，并在「回到最新」按钮上累计新日志条数。
let following = true, newLogCount = 0;
const showCollection = byId('showCollection'), collectionKey = 'mc-panel.showCollection';
try { showCollection.checked = localStorage.getItem(collectionKey) === '1'; } catch { showCollection.checked = false; }
const search = byId('search');
const level = byId('level');
const command = byId('command');
let history = [];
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
  accept.className = danger ? 'danger' : 'primary';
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
function paintLogBottom() {
  const button = byId('logBottom');
  button.hidden = following;
  button.toggleAttribute('data-new', newLogCount > 0);
  setText('logBottomText', newLogCount > 0 ? '有 ' + newLogCount + ' 条新日志' : '回到最新');
}
function logFollow(enabled) {
  following = enabled;
  if (enabled) { pausedEntries = null; newLogCount = 0; drawLog(); }
  else if (!pausedEntries) pausedEntries = entries;
  paintLogBottom();
}
function trackLogScroll() {
  if (!lines.clientHeight || (programmedTop !== null && Math.abs(lines.scrollTop - programmedTop) < 1)) return;
  programmedTop = null;
  const atBottom = lines.scrollHeight - lines.clientHeight - lines.scrollTop <= 24;
  if (following !== atBottom) logFollow(atBottom);
}
lines.addEventListener('scroll', trackLogScroll, {passive:true});
byId('logBottom').onclick = () => { logFollow(true); lines.focus({preventScroll:true}); };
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
  lines.scrollTop = following ? lines.scrollHeight : oldScroll;
  programmedTop = lines.scrollTop;
}

// 导出文件名带服务端名称和本地时间，多台服务端的日志放在一起也分得清。
function exportLogName(name, at) {
  const pad = n => String(n).padStart(2, '0');
  const safe = String(name || 'minecraft').replace(/[\\/:*?"<>|\p{Cc}]+/gu, '-').trim() || 'minecraft';
  return safe + '-' + at.getFullYear() + '-' + pad(at.getMonth() + 1) + '-' + pad(at.getDate()) + '-' + pad(at.getHours()) + pad(at.getMinutes()) + '.log';
}
byId('exportLog').onclick = () => {
  const shown = filteredConsoleLines(pausedEntries || entries, level.value, logQuery, showCollection.checked);
  if (!shown.length) return;
  const blob = new Blob([shown.map(row => row.raw).join('\n') + '\n'], {type:'text/plain;charset=utf-8'});
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = exportLogName(panelData?.identity?.name, new Date());
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10000);
  closeConsoleMenu();
};
const consoleMenu = byId('consoleMenu'), consoleMore = byId('consoleMore');
function closeConsoleMenu() {
  if (consoleMenu.matches?.(':popover-open')) consoleMenu.hidePopover();
}
consoleMore.onclick = () => {
  if (consoleMenu.matches(':popover-open')) { consoleMenu.hidePopover(); return; }
  consoleMenu.showPopover();
  positionPanelMenu(consoleMenu, consoleMore);
};
consoleMenu.addEventListener?.('toggle', event => consoleMore.setAttribute('aria-expanded', String(event.newState === 'open')));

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
      const added = log.lines.map((raw, i) => appendLog(raw, collection.has(i), panelRows.has(i)));
      entries = entries.concat(added).slice(-400);
      if (changedLogMode && pausedEntries && view === 'console') pausedEntries = entries;
      if (following || changedLogMode) drawLog();
      else if (!log.reset) {
        newLogCount += filteredConsoleLines(added, level.value, logQuery, showCollection.checked).length;
        paintLogBottom();
      }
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
  command.placeholder = online ? '输入指令，回车发送' : hint;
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
  setText('removeHint', waiting ? '请先取消自动重启，再从面板移除。' : running ? '请先停服，再从面板移除。' : '只从列表移除，不删除服务端文件和存档。');
  paintCommandControls();
  paintWorldViews();
  const diagnose = byId('profileServer');
  const canSample = connected && panelData && hasCapability('profile') && panelData.game.online &&
    managed(panelData.game) && !panelData.world.busy && !pendingWorld;
  if (diagnose.disabled !== !canSample) {
    diagnose.disabled = !canSample;
    if (trendData && !trendData.profiles?.length) drawEmptyProfileHint(diagnose.hidden);
  }
  // 停服迟迟停不下来才出现，平时不占位置也不会误点。
  const stalled = Boolean(connected && panelData?.game.stopStalled);
  forceStop.hidden = !stalled && !forceStop.hasAttribute('aria-busy');
  if (!connected || !panelData) {
    for (const button of powerButtons) button.disabled = true;
    paintControlHint(null);
    return;
  }
  const {game, world} = panelData;
  // 开停服按钮的样式在所有页面一致：开服始终是主按钮，停服是危险描边，重启是默认按钮。
  const external = game.processActive && !managed(game);
  for (const button of powerButtons) {
    const start = button.dataset.power === 'start-server';
    button.hidden = waiting || stalled && world.busy || (start ? game.processActive : !game.processActive);
    const ready = start ? !game.processActive : managed(game) && (button.dataset.power === 'stop-server' || game.online);
    button.disabled = Boolean(pendingWorld || world.busy || !ready);
    button.title = !start && external ? '服务端由其他控制台运行，请在原控制台停服' : '';
  }
  paintControlHint(game);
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
    else if (game.startFailure) status.dataset.state = 'startup-failed';
    else delete status.dataset.state;
    setText('status', game.startFailure ? '启动失败' : label);
  }
  status.classList.toggle('up', !waiting && label === '运行中');
  status.classList.toggle('busy', waiting || stopping || starting);
  const steady = !world.busy && ((game.online && ['服务端已启动','服务端进程已启动，可在控制台查看加载进度'].includes(world.progress)) ||
    (!game.processActive && world.progress === '服务端已停服'));
  setText('worldProgress', game.startFailure || steady ? '' : world.progress || '');
}
// 「按钮为什么不能点」和启动失败原因放在全局横幅里，任何页面都能看到。
function paintControlHint(game) {
  const failure = game?.startFailure || '';
  const external = Boolean(game?.processActive && !managed(game));
  const text = failure ? '启动失败：' + failure :
    external ? '服务端由其他控制台运行。请在原控制台正常停服，再从面板开服以接管。' :
    game?.state === 'unresponsive' ? '服务端进程在运行，但暂时没有响应。可以在控制台查看日志。' : '';
  const box = byId('controlHint');
  setText('controlHintText', text);
  box.hidden = !text;
  box.dataset.tone = failure ? 'danger' : 'warn';
  byId('controlHintLink').hidden = !failure;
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
const powerButtons = byId('powerActions').querySelectorAll('button[data-power]'), forceStop = byId('forceStop');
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
forceStop.onclick = async () => {
  const current = panelData.world.name, custom = profile?.edition === 'custom';
  if (!await confirmAction(custom ? '强制结束程序？' : '强制结束服务端？', '服务端可能还在存盘，再等几分钟往往就好了。强制结束后：', '强制结束', {danger:true, items:[
    ...(custom ? [] : ['上次存盘之后的进度会丢失', '正在写入的区块有可能损坏，最坏要用备份恢复']),
    panelData.world.busy ? '刚才点的如果是重启或恢复，会接着做完' : '服务端会保持停服'
  ]})) return;
  if (!panelData.game.stopStalled) { notice('服务端已经停下来了，不用强制结束'); return; }
  await submit({action:'force-stop-server',current}, forceStop, null, '正在结束……');
  actionRevision++;
  refreshState();
};
async function sendConsoleCommand(text, button) {
  if (!connected || !panelData?.game.online || !managed(panelData.game) || button.disabled) return false;
  const sent = await submit({action:'command',command:text}, button);
  if (sent) {
    if (history.at(-1) !== text) history.push(text);
    if (history.length > 50) history.shift();
    historyIndex = history.length;
    saveHistory();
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
  paintFavoriteButton();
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

// 收藏、最近发送和指令面板的开关都按当前服务端记在浏览器里。
function consoleScope() {
  return typeof pageInstance === 'string' ? pageInstance : '';
}
function currentFavoritePrefix() {
  return favoritePrefixFor(consoleScope());
}
function migrateFavorites() {
  const prefix = currentFavoritePrefix(), marker = 'mc-panel.favorite-migrated@' + encodeURIComponent(consoleScope());
  if (prefix === favoritePrefix) return;
  try {
    if (localStorage.getItem(marker)) return;
    if (!favoriteCommands(localStorage, prefix).length) {
      for (const text of favoriteCommands(localStorage)) localStorage.setItem(prefix + text, localStorage.getItem(favoritePrefix + text));
    }
    localStorage.setItem(marker, '1');
  } catch { /* 无法写入时继续显示当前服务端已有的收藏。 */ }
}
function saveHistory() {
  try { localStorage.setItem(historyKeyFor(consoleScope()), JSON.stringify(history.slice(-50))); } catch { /* 当前页仍保留历史。 */ }
  drawHistory();
}
function drawHistory() {
  const list = byId('historyList');
  const recent = [...new Set(history.slice().reverse())].slice(0, 10);
  list.replaceChildren(...recent.map(text => {
    const row = make('li'), fill = make('button', text, 'favorite-fill');
    fill.type = 'button';
    fill.title = text;
    fill.setAttribute('aria-label', '填入最近发送的指令 ' + text);
    fill.onclick = () => prepareCommand(text);
    row.append(fill);
    return row;
  }));
  if (!recent.length) list.append(make('li', '发送过的指令会出现在这里。', 'empty'));
}
window.loadConsoleMemory = () => {
  migrateFavorites();
  try {
    const saved = JSON.parse(localStorage.getItem(historyKeyFor(consoleScope())) || '[]');
    history = Array.isArray(saved) ? saved.filter(text => typeof text === 'string').slice(-50) : [];
  } catch { history = []; }
  historyIndex = history.length;
  drawHistory();
  drawFavorites();
};
function paintFavoriteButton() {
  const button = byId('saveFavorite');
  let saved = false;
  try { saved = command.value.trim() !== '' && localStorage.getItem(currentFavoritePrefix() + command.value.trim()) !== null; } catch { saved = false; }
  button.setAttribute('aria-pressed', String(saved));
  const label = saved ? '取消收藏当前指令' : '收藏当前指令';
  button.setAttribute('aria-label', label);
  button.title = label;
}
function drawFavorites() {
  const list = byId('favoriteList');
  let saved;
  try {
    saved = favoriteCommands(window.localStorage, currentFavoritePrefix());
  } catch {
    byId('favoriteCount').textContent = '—';
    list.replaceChildren(make('li', '无法读取收藏，请检查浏览器的网站存储权限。', 'empty'));
    return;
  }
  byId('favoriteCount').textContent = saved.length;
  list.replaceChildren(...saved.map(text => {
    const row = make('li'), fill = make('button', text, 'favorite-fill'), remove = make('button', '移除', 'favorite-remove');
    fill.type = remove.type = 'button';
    fill.title = text;
    fill.setAttribute('aria-label', '填入收藏指令 ' + text);
    remove.setAttribute('aria-label', '移除收藏指令 ' + text);
    fill.onclick = () => prepareCommand(text);
    remove.onclick = () => {
      try { localStorage.removeItem(currentFavoritePrefix() + text); }
      catch { notice('无法移除收藏，请检查浏览器的网站存储权限。', true); return; }
      drawFavorites();
      byId('command').focus();
      notice('已移除收藏');
    };
    row.append(fill, remove);
    return row;
  }));
  if (!saved.length) list.append(make('li', '在输入框里写好指令，点星标即可收藏。', 'empty'));
  paintFavoriteButton();
}

byId('saveFavorite').onclick = () => {
  let text;
  try { text = favoriteText(command.value); }
  catch (error) { notice(error.message, true); command.focus(); return; }
  const key = currentFavoritePrefix() + text;
  let removed = false;
  try {
    if (localStorage.getItem(key) !== null) { localStorage.removeItem(key); removed = true; }
    else localStorage.setItem(key, String(Date.now()));
  } catch { notice('浏览器未能保存收藏，请检查本地存储空间和权限', true); return; }
  drawFavorites();
  notice(removed ? '已取消收藏' : '已收藏指令');
};
window.addEventListener('storage', event => {
  if (event.key === null || event.key.startsWith('mc-panel.favorite')) drawFavorites();
});
drawFavorites();
drawHistory();

const toolsToggle = byId('consoleToolsToggle'), consoleTools = byId('consoleTools'), toolsKey = 'mc-panel.consoleTools';
function showConsoleTools(open, remember = true) {
  consoleTools.hidden = !open;
  toolsToggle.setAttribute('aria-expanded', String(open));
  if (remember) { try { localStorage.setItem(toolsKey, open ? '1' : '0'); } catch { /* 当前页保留开关。 */ } }
}
toolsToggle.onclick = () => showConsoleTools(consoleTools.hidden);
try { showConsoleTools(localStorage.getItem(toolsKey) === '1', false); } catch { showConsoleTools(false, false); }
const levelButtons = byId('levelButtons');
window.syncConsoleLevel = () => {
  for (const button of levelButtons.querySelectorAll('button')) {
    const pressed = String(button.value === level.value);
    if (button.getAttribute('aria-pressed') !== pressed) button.setAttribute('aria-pressed', pressed);
  }
};
levelButtons.onclick = event => {
  const button = event.target.closest('button');
  if (!button || button.value === level.value) return;
  level.value = button.value;
  applyLogFilter();
};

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
command.oninput = () => { showPlayerPicker(); paintFavoriteButton(); };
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
  paintFavoriteButton();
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
