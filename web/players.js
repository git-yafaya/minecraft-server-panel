'use strict';

// 玩家名单、进出服和权限分区共用同一个可直达的玩家页。
const dropClock = new Intl.DateTimeFormat('zh-CN', {month:'2-digit', day:'2-digit', hour:'2-digit', minute:'2-digit', second:'2-digit', hourCycle:'h23'});
const flightDisconnect = 'Flying is not enabled on this server';
const dropLabels = new Map([[flightDisconnect, '悬空过久'], ['Timed out', '连接超时'],
  ['Disconnected', '连接已关闭'], ['Server closed', '服务器已关闭']]);
let lastDisconnects, disconnectKey, activityKey, playerViewKey, choiceNamesKey, rosterKey;
let activityItems = new Map();
let playerMenuAnchor;

function monitorSegmentValue(id) {
  return byId(id).querySelector('button[aria-pressed="true"]')?.value;
}
function markMonitorSegment(id, value) {
  for (const button of byId(id).querySelectorAll('button[value]')) {
    const pressed = String(button.value === value);
    if (button.getAttribute('aria-pressed') !== pressed) button.setAttribute('aria-pressed', pressed);
  }
}
function putMonitorText(element, text) {
  if (element.textContent !== text) element.textContent = text;
}
// 只插入或移走有变化的行，已经打开的菜单、详情和键盘焦点继续留在原节点。
function syncMonitorRows(list, items) {
  items.forEach((item, index) => {
    if (list.children[index] !== item) list.insertBefore(item, list.children[index] || null);
  });
  while (list.children.length > items.length) list.lastElementChild.remove();
}
function hasPlayerNetwork() {
  if (profile && profile.edition !== 'java') return false;
  return profile?.capabilities && Object.hasOwn(profile.capabilities, 'playerNetwork')
    ? hasCapability('playerNetwork') : hasCapability('rules');
}
function wantsPlayerPermissions() {
  return byId('workspace').dataset.view === 'players' && !byId('adminCard').hidden && hasCapability('operators');
}
function wantsPlayerDisconnects() {
  return byId('workspace').dataset.view === 'players' && !byId('activityCard').hidden && !byId('disconnectList').hidden && hasCapability('operators');
}
function wantsPlayerSessions() {
  return byId('workspace').dataset.view === 'players' && !byId('onlineCard').hidden && hasCapability('operators') && hasCapability('players');
}

function showPlayersView(view, params) {
  const network = byId('networkHistory');
  if (view !== 'players') {
    playerViewKey = '';
    network.hidden = true;
    closePlayerMenu();
    return null;
  }
  const tabs = [...byId('playerTabs').querySelectorAll('button[value]')];
  const requested = params.get('tab') || (params.get('activity') === 'disconnects' ? 'disconnects' : 'online');
  const enabled = tabs.filter(button => profile === undefined || available(button));
  const tab = (enabled.find(button => button.value === requested) || enabled[0])?.value;
  const player = tab === 'online' && hasPlayerNetwork() && params.get('player');
  const key = [tab, player || '', hasPlayerNetwork()].join('/');
  if (key !== playerViewKey) closePlayerMenu();
  markMonitorSegment('playerTabs', tab);
  byId('onlineCard').hidden = tab !== 'online' || Boolean(player);
  byId('activityCard').hidden = tab !== 'activity' && tab !== 'disconnects';
  byId('adminCard').hidden = tab !== 'permissions';
  byId('listPanel').hidden = tab !== 'lists';
  if (tab === 'lists') showGameLists(params.get('list'));
  byId('playerActivity').hidden = tab !== 'activity';
  byId('disconnectList').hidden = tab !== 'disconnects';
  network.hidden = !player;
  if (player) {
    setText('networkTitle', player + ' 的网络记录');
    markMonitorSegment('networkWindows', params.get('minutes') === '60' ? '60' : '15');
  }
  if (tab === 'activity' || tab === 'disconnects') {
    setText('activity-title', tab === 'activity' ? '进出服记录' : '掉线原因');
    drawActivity();
  }
  if (tab === 'online' && panelData) drawPlayers(panelData.game);
  if (key !== playerViewKey && profile !== undefined) {
    playerViewKey = key;
    if (wantsPlayerPermissions()) setAccessPending(true);
    if (wantsPlayerPermissions() || wantsPlayerDisconnects() || wantsPlayerSessions()) refreshState();
    if (tab !== requested || (params.has('player') && !player)) {
      notice('当前实例未提供此玩家功能');
      window.history.replaceState(null, '', tab && tab !== 'online' ? '#players?tab=' + tab : '#players');
    }
  }
  return player;
}

function playerHistoryHash(name, minutes = '15') {
  const params = new URLSearchParams({player:name});
  if (minutes === '60') params.set('minutes', minutes);
  return '#players?' + params;
}

function drawDisconnects() {
  const history = lastDisconnects;
  setText('activityHint', history ? '近 24 小时 · ' + history.events.length + ' / ' + history.total + ' 条'
    : history === null ? '掉线记录读取失败，稍后重试。' : '正在读取掉线历史…');
  if (!history) return;
  const key = JSON.stringify(history.events);
  if (key === disconnectKey) return;
  disconnectKey = key;
  const list = byId('disconnectList');
  const existing = new Map(Array.from(list.children, item => [item.dataset.event, item]));
  const items = history.events.map(({at, name, reason}) => {
    const eventKey = JSON.stringify([at, name, reason]);
    if (existing.has(eventKey)) return existing.get(eventKey);
    const item = make('li'), details = make('details'), summary = make('summary');
    item.dataset.event = eventKey;
    const time = make('time', dropClock.format(at));
    time.dateTime = new Date(at).toISOString();
    summary.append(time, make('strong', name), make('span', dropLabels.get(reason) || '其他原因'));
    details.append(summary, make('p', reason, 'disconnect-raw'));
    if (reason === flightDisconnect && hasCapability('rules')) {
      const link = make('a', '查看模组飞行设置');
      link.href = '#world?section=rules';
      details.append(link);
    }
    const comparison = make('div', undefined, 'drop-comparison');
    details.append(comparison);
    details.ontoggle = () => { if (details.open) loadDisconnectChart(comparison, at, name); };
    item.append(details);
    return item;
  });
  if (!items.length) items.push(make('li', '近 24 小时没有掉线记录', 'empty'));
  syncMonitorRows(list, items);
}

function drawActivity() {
  if (byId('workspace').dataset.view !== 'players' || byId('activityCard').hidden) return;
  if (!byId('disconnectList').hidden) { drawDisconnects(); return; }
  setText('activityHint', '近 400 行中的 10 条记录');
  const recent = entries.filter(row => row.activity).slice(-10).reverse();
  const key = JSON.stringify([Boolean(entries.length), recent.map(row => row.raw)]);
  if (key === activityKey) return;
  activityKey = key;
  const next = new Map();
  for (const entry of recent) {
    let item = activityItems.get(entry);
    if (!item) {
      const {time, activity} = entry;
      item = make('li');
      const player = make('button', activity.name, 'player-link');
      player.type = 'button';
      player.setAttribute('aria-label', '查看 ' + activity.name + ' 的相关日志');
      player.onclick = () => showPlayerLogs(activity.name);
      item.append(make('time', time.split('.')[0]), player, make('span', activity.action));
    }
    next.set(entry, item);
  }
  activityItems = next;
  const items = [...next.values()];
  if (!items.length) items.push(make('li', entries.length ? '暂无进出服记录' : '等待读取日志…', 'empty'));
  syncMonitorRows(byId('playerActivity'), items);
}

function playerDuration(joined, now) {
  if (!Number.isSafeInteger(joined) || joined <= 0 || joined > now) return '—';
  const minutes = Math.floor((now - joined) / 60000);
  if (!minutes) return '不足 1 分';
  if (minutes < 60) return minutes + ' 分';
  return Math.floor(minutes / 60) + ' 小时' + (minutes % 60 ? ' ' + minutes % 60 + ' 分' : '');
}

function playerIdentity(name) {
  const who = make('span',undefined,'player-identity');
  who.append(initialAvatar(name),make('span',name));
  return who;
}
function makePlayerRow(name) {
  const row = make('tr'), who = make('th');
  who.append(playerIdentity(name));
  row.dataset.player = name;
  who.scope = 'row';
  const route = make('td'), latency = make('td', undefined, 'numeric latency');
  const link = make('a', undefined, 'latency-link');
  link.href = playerHistoryHash(name);
  latency.append(link);
  const menu = make('button', undefined, 'ghost player-more');
  const dots = monitorSvg('svg', {class:'ui-icon', viewBox:'0 0 24 24', 'aria-hidden':'true'});
  for (const cx of [4, 12, 20]) dots.append(monitorSvg('circle', {cx, cy:12, r:1}));
  menu.append(dots);
  menu.type = 'button';
  menu.setAttribute('aria-label', name + ' 的更多操作');
  menu.setAttribute('aria-haspopup', 'menu');
  menu.setAttribute('aria-controls', 'playerRowMenu');
  menu.setAttribute('aria-expanded', 'false');
  menu.onclick = () => openPlayerMenu(menu);
  const actions = make('td');
  actions.append(menu);
  row.append(who, route, latency, make('td', undefined, 'numeric player-duration'), actions);
  return row;
}

function drawPlayers(game) {
  const names = hasCapability('players') && game.online ? [...(game.names || [])].sort() : [];
  const namesKey = JSON.stringify(names);
  if (choiceNamesKey !== namesKey) {
    const target = byId('targetPlayer'), selected = target.value;
    target.replaceChildren(new Option('目标玩家…', ''), ...names.map(name => new Option(name, name)));
    if (names.includes(selected)) target.value = selected;
    target.disabled = !names.length;
    const onlinePlayer = byId('opOnlinePlayer');
    onlinePlayer.replaceChildren(new Option('选择在线玩家', ''), ...names.map(name => new Option(name, name)));
    onlinePlayer.hidden = !names.length;
    choiceNamesKey = namesKey;
  }
  if (byId('workspace').dataset.view !== 'players' || byId('onlineCard').hidden) return;
  const network = hasPlayerNetwork();
  const list = byId('players');
  const key = JSON.stringify([names, network, game.online, game.count, game.limit]);
  if (key !== rosterKey) {
    rosterKey = key;
    const count = Number.isFinite(game.count) ? String(game.count) : '—';
    setText('playerCount', game.online ? count + (game.limit ? ' / ' + game.limit : '') : '—');
    const existing = new Map([...list.querySelectorAll('[data-player]')].map(row => [row.dataset.player, row]));
    const rows = names.map(name => existing.get(name) || makePlayerRow(name));
    for (const row of rows) row.cells[1].hidden = row.cells[2].hidden = !network;
    for (const th of byId('onlineCard').querySelectorAll('[data-network-column]')) th.hidden = !network;
    let message = '';
    if (!names.length) message = !game.online ? '游戏服未响应' : game.count ? '服务器未返回玩家昵称' : '当前没有玩家在线';
    else if (names.length < game.count) message = '仅显示服务器返回的部分玩家';
    if (message) {
      const row = make('tr'), cell = make('td', message, 'empty');
      cell.colSpan = network ? 5 : 3;
      row.append(cell);
      rows.push(row);
    }
    syncMonitorRows(list, rows);
    if (playerMenuAnchor && !playerMenuAnchor.isConnected) closePlayerMenu();
  }
  const now = Date.now();
  for (const row of list.querySelectorAll('[data-player]')) {
    const name = row.dataset.player, link = game.network?.[name];
    const joined = game.joinedAt?.[name];
    putMonitorText(row.cells[3], playerDuration(joined, now));
    const hint = Number.isSafeInteger(joined) && joined > 0 ? '加入于 ' + dropClock.format(joined) : '未记录本次进服时间';
    if (row.cells[3].title !== hint) row.cells[3].title = hint;
    if (!network) continue;
    putMonitorText(row.cells[1], link?.route || '—');
    const reading = Number.isInteger(link?.ms) ? metricNumber(link.ms, 0) + ' ms' : '—';
    const history = row.cells[2].firstElementChild;
    if (history.textContent !== reading) {
      history.textContent = reading;
      history.setAttribute('aria-label', name + (reading === '—' ? ' 尚无延迟读数' : ' 延迟 ' + reading) + '，查看网络记录');
    }
  }
}

function closePlayerMenu() {
  if (!playerMenuAnchor) return;
  const menu = byId('playerRowMenu');
  if (menu.matches(':popover-open')) menu.hidePopover();
  playerMenuAnchor.setAttribute('aria-expanded', 'false');
  playerMenuAnchor = null;
}
function positionPlayerMenu() {
  if (!playerMenuAnchor) return;
  const menu = byId('playerRowMenu'), rect = playerMenuAnchor.getBoundingClientRect();
  if (rect.bottom < 0 || rect.top > innerHeight || !playerMenuAnchor.isConnected) { closePlayerMenu(); return; }
  menu.style.left = Math.max(8, Math.min(innerWidth - menu.offsetWidth - 8, rect.right - menu.offsetWidth)) + 'px';
  menu.style.top = (rect.bottom + menu.offsetHeight + 8 > innerHeight
    ? Math.max(8, rect.top - menu.offsetHeight - 4) : rect.bottom + 4) + 'px';
}
function openPlayerMenu(button) {
  const same = playerMenuAnchor === button;
  closePlayerMenu();
  if (same) return;
  playerMenuAnchor = button;
  const menu = byId('playerRowMenu');
  button.setAttribute('aria-expanded', 'true');
  menu.showPopover({source:button});
  positionPlayerMenu();
  byId('playerMenuLogs').focus({preventScroll:true});
}

document.addEventListener('DOMContentLoaded', () => {
  byId('playerTabs').onclick = event => {
    const button = event.target.closest('button[value]');
    if (button) location.hash = button.value === 'online' ? '#players' : '#players?tab=' + button.value;
  };
  const menu = byId('playerRowMenu');
  menu.addEventListener('toggle', () => {
    if (!menu.matches(':popover-open')) closePlayerMenu();
  });
  menu.onkeydown = event => {
    if (event.key === 'Escape' || event.key === 'Tab') {
      if (event.key === 'Escape') event.preventDefault();
      const button = playerMenuAnchor;
      closePlayerMenu();
      button?.focus({preventScroll:true});
      return;
    }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    event.preventDefault();
    const items = [...menu.querySelectorAll('button')].filter(button => button.getClientRects().length);
    const index = items.indexOf(document.activeElement);
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1
      : (index + (event.key === 'ArrowUp' ? -1 : 1) + items.length) % items.length;
    items[next]?.focus();
  };
  menu.onclick = event => {
    const action = event.target.closest('button');
    if (!action || !playerMenuAnchor) return;
    const button = playerMenuAnchor, name = button.closest('tr').dataset.player;
    closePlayerMenu();
    button.focus({preventScroll:true});
    if (action.id === 'playerMenuLogs') showPlayerLogs(name);
    else openPlayerTools(name);
  };
  window.addEventListener('resize', positionPlayerMenu);
  document.addEventListener('scroll', positionPlayerMenu, {capture:true, passive:true});
});
