'use strict';

// 玩家页：一张名单加筛选，每个玩家一个详情窗口；「动态」把进服、离开和掉线合成一条时间线。
const dropClock = new Intl.DateTimeFormat('zh-CN', {month:'2-digit', day:'2-digit', hour:'2-digit', minute:'2-digit', hourCycle:'h23'});
const flightDisconnect = 'Flying is not enabled on this server';
const leaveReason = '离开游戏（日志未提供原因）';
const dropLabels = new Map([[flightDisconnect, '悬空过久被踢出'], ['Timed out', '连接超时'],
  ['Disconnected', '主动断开'], ['Server closed', '服务端停服'], [leaveReason, '离开']]);
const rosterFilterKeys = ['online','all','whitelist','ops','banned','banned-ips'];
let lastDisconnects, rosterFilter = 'online', rosterFilterChosen = false, activityFilter = 'all', choiceNamesKey, rosterKey, activityKey;
let playerQuery = null;

function monitorSegmentValue(id) {
  return byId(id).querySelector('button[aria-pressed="true"]')?.value;
}
function markMonitorSegment(id, value) {
  for (const button of byId(id).querySelectorAll('button[value]')) {
    const pressed = String(button.value === value);
    if (button.getAttribute('aria-pressed') !== pressed) button.setAttribute('aria-pressed', pressed);
  }
}
function hasPlayerNetwork() {
  if (profile && profile.edition !== 'java') return false;
  return profile?.capabilities && Object.hasOwn(profile.capabilities, 'playerNetwork')
    ? hasCapability('playerNetwork') : hasCapability('rules');
}
function playersPage() { return byId('workspace').dataset.view === 'players'; }
function javaPlayers() { return hasCapability('operators'); }
// app.js 按这三项决定状态请求要附带的数据。
function wantsPlayerPermissions() { return playersPage() && javaPlayers(); }
function wantsPlayerDisconnects() { return playersPage() && javaPlayers(); }
function wantsPlayerSessions() { return playersPage() && hasCapability('players'); }

function showPlayersView(view, params) {
  if (view !== 'players') {
    for (const id of ['playerDialog','addPlayerDialog','rankDialog']) if (byId(id).open) byId(id).close();
    return null;
  }
  const requested = params.get('tab') === 'activity' || params.get('activity') ? 'activity' : 'roster';
  const tab = requested === 'activity' && profile !== undefined && !javaPlayers() ? 'roster' : requested;
  markMonitorSegment('playerTabs', tab);
  byId('rosterPane').hidden = tab !== 'roster';
  byId('activityPane').hidden = tab !== 'activity';
  // 旧链接 #players?tab=lists&list=ops 直接落到对应筛选。
  const legacy = {whitelist:'whitelist', ops:'ops', 'banned-players':'banned', 'banned-ips':'banned-ips'}[params.get('list')];
  const filter = params.get('filter') || legacy;
  if (rosterFilterKeys.includes(filter)) { rosterFilter = filter; rosterFilterChosen = true; }
  const player = params.get('player');
  if (player && profile !== undefined) openPlayer(player);
  if (profile !== undefined) {
    refreshState();
    paintPlayersView();
  }
  return player;
}

function playerDuration(joined, now) {
  if (!Number.isSafeInteger(joined) || joined <= 0 || joined > now) return '';
  const minutes = Math.floor((now - joined) / 60000);
  if (!minutes) return '不足 1 分钟';
  if (minutes < 60) return minutes + ' 分钟';
  return Math.floor(minutes / 60) + ' 小时' + (minutes % 60 ? ' ' + minutes % 60 + ' 分' : '');
}
function playerIdentity(name) {
  const who = make('span',undefined,'player-identity');
  who.append(initialAvatar(name),make('span',name));
  return who;
}
function banExpiryText(entry) {
  if (!entry?.expires || entry.expires === 'forever') return '永久';
  return '到 ' + String(entry.expires).replace(/:\d\d [+-]\d{4}$/, '').replace(/ [+-]\d{4}$/, '');
}

// 名单 = 在线 ∪ 白名单 ∪ 管理员 ∪ 封禁 ∪ 指令授权，同名不分大小写合并。
function rosterPeople() {
  const game = panelData?.game || {}, people = new Map();
  const person = name => {
    const key = name.toLowerCase();
    if (!people.has(key)) people.set(key, {name, online:false, whitelist:false, opLevel:null, ban:null, commands:null, seen:0});
    return people.get(key);
  };
  if (hasCapability('players') && game.online) for (const name of game.names || []) {
    Object.assign(person(name), {online:true, link:game.network?.[name], joined:game.joinedAt?.[name]});
  }
  if (listData) {
    for (const row of listData.whitelist.entries) if (row.name) person(row.name).whitelist = true;
    for (const row of listData.ops.entries) if (row.name) person(row.name).opLevel = Number(row.level) || opDefaultLevel();
    for (const row of listData['banned-players'].entries) if (row.name) person(row.name).ban = row;
  } else if (Array.isArray(rankOps)) {
    for (const row of rankOps) if (row.name) person(row.name).opLevel = Number(row.level) || opDefaultLevel();
  }
  if (hasCapability('ranks') && rankState?.members) {
    for (const member of rankState.members) if (member.name) Object.assign(person(member.name), {commands:member.commands || [], uuid:member.uuid});
  }
  for (const [uuid, name] of Object.entries(rankState?.profiles || {})) {
    const known = people.get(String(name).toLowerCase());
    if (known) known.uuid ??= uuid;
  }
  for (const event of [...(lastDisconnects?.events || []), ...(lastDisconnects?.joins || [])]) {
    const known = people.get(String(event.name).toLowerCase());
    if (known) known.seen = Math.max(known.seen, event.at);
  }
  return [...people.values()].sort((a, b) => Number(b.online) - Number(a.online) || b.seen - a.seen || a.name.localeCompare(b.name, 'zh-CN'));
}
function findPerson(name) {
  return rosterPeople().find(person => person.name.toLowerCase() === String(name).toLowerCase()) ||
    {name, online:false, whitelist:false, opLevel:null, ban:null, commands:null, seen:0};
}
function inFilter(person, filter) {
  if (filter === 'online') return person.online;
  if (filter === 'whitelist') return person.whitelist;
  if (filter === 'ops') return person.opLevel !== null;
  if (filter === 'banned') return Boolean(person.ban);
  return true;
}

function playerTags(person) {
  const tags = [];
  if (person.opLevel !== null) tags.push(['管理员 ' + person.opLevel + ' 级', 'accent']);
  if (person.ban) tags.push(['已封禁', 'danger']);
  if (person.commands?.length) tags.push(['指令 ' + person.commands.length + ' 条', '']);
  // 白名单开启时只标出名单外的人，避免每行都挂同一个标签。
  const access = accessModeValue(propertyData?.values);
  if (access && access !== 'everyone' && !person.whitelist && !person.ban) tags.push(['不在白名单', 'warn']);
  return tags;
}
function personMeta(person) {
  if (person.online) {
    const parts = [playerDuration(person.joined, Date.now())];
    if (hasPlayerNetwork() && Number.isInteger(person.link?.ms)) parts.push(metricNumber(person.link.ms, 0) + ' ms');
    return parts.filter(Boolean).join(' · ');
  }
  if (person.ban) return (person.ban.reason ? person.ban.reason + ' · ' : '') + banExpiryText(person.ban);
  return person.seen ? dropClock.format(person.seen) + ' 来过' : '';
}
function makeRosterRow(person) {
  const item = make('li'), button = make('button', undefined, 'roster-row');
  button.type = 'button';
  button.dataset.player = person.name;
  const avatar = make('span', undefined, 'roster-avatar');
  avatar.append(initialAvatar(person.name));
  if (person.online) avatar.append(make('span', undefined, 'online-dot'));
  const tags = make('span', undefined, 'roster-tags');
  for (const [text, tone] of playerTags(person)) tags.append(make('span', text, 'tag' + (tone ? ' ' + tone : '')));
  const chevron = make('span', undefined, 'roster-chevron');
  chevron.setAttribute('aria-hidden', 'true');
  button.append(avatar, make('span', person.name, 'roster-name'), tags, make('span', personMeta(person), 'roster-meta'), chevron);
  button.setAttribute('aria-label', person.name + (person.online ? '，在线' : '') + playerTags(person).map(([text]) => '，' + text).join('') + '，查看详情');
  button.onclick = () => openPlayer(person.name);
  item.append(button);
  return item;
}
function makeIpRow(entry) {
  const item = make('li', undefined, 'roster-ip');
  const remove = make('button', '解封', 'ghost danger-text');
  remove.type = 'button';
  remove.setAttribute('aria-label', '解封 ' + entry.ip);
  remove.disabled = Boolean(listWriteBlock()) || changingList;
  remove.onclick = async () => {
    if (!await confirmAction('解封 ' + entry.ip + '？', '来自这个地址的连接将可以重新进服。', '解封')) return;
    try { await changeGameList('banned-ips', 'remove', entry.ip); } catch (error) { notice(error.message, true); }
  };
  item.append(make('span', entry.ip, 'mono'), make('span', entry.reason || '未填写原因', 'roster-meta'), make('span', banExpiryText(entry), 'roster-meta'), remove);
  return item;
}

function rosterEmpty(filter, query) {
  const game = panelData?.game || {};
  if (query) return ['没有找到「' + query + '」。', ''];
  if (javaPlayers() && !listData && filter !== 'online') return [listError || '正在读取名单……', listError ? 'retry' : ''];
  if (filter === 'online') {
    if (!game.online) return [!game.processActive ? '服务端没有开服。' : game.state === 'starting' ? '服务端正在开服，完成后显示在线玩家。' : '服务端没有响应。', javaPlayers() && listData ? 'all' : ''];
    if (!hasCapability('players')) return ['当前服务端不提供在线名单。', ''];
    const message = emptyRosterMessage(game);
    return [message === '暂无在线玩家' ? '现在没有人在线。' : message + '。', ''];
  }
  return {all:['还没有玩家记录。', 'add'], whitelist:['白名单还是空的。', 'add'], ops:['还没有管理员。', 'add'],
    banned:['没有被封禁的玩家。', ''], 'banned-ips':['没有封禁的 IP 地址。', '']}[filter];
}

function paintRoster() {
  const game = panelData?.game || {}, java = javaPlayers();
  byId('rosterFilters').hidden = !java;
  if (!java) rosterFilter = 'online';
  else if (!rosterFilterChosen) rosterFilter = game.online ? 'online' : listData ? 'all' : 'online';
  markMonitorSegment('rosterFilters', rosterFilter);
  const people = rosterPeople();
  const counts = {online:people.filter(p => p.online).length, all:people.length, whitelist:people.filter(p => p.whitelist).length,
    ops:people.filter(p => p.opLevel !== null).length, banned:people.filter(p => p.ban).length, 'banned-ips':listData?.['banned-ips'].entries.length ?? 0};
  for (const node of byId('rosterFilters').querySelectorAll('[data-count]')) {
    const value = counts[node.dataset.count];
    putMonitorText(node, value ? String(value) : '');
  }
  const query = byId('rosterSearch').value.trim();
  byId('rosterSearchLabel').hidden = rosterFilter === 'banned-ips' || people.length < 8 && !query;
  const list = byId('rosterList');
  if (rosterFilter === 'banned-ips') {
    rosterKey = '';
    list.replaceChildren(...(listData?.['banned-ips'].entries || []).filter(entry => !query || entry.ip.includes(query)).map(makeIpRow));
  } else {
    const shown = people.filter(person => inFilter(person, rosterFilter) && (!query || person.name.toLowerCase().includes(query.toLowerCase())));
    const rowKey = person => JSON.stringify([person.name, person.online, playerTags(person), personMeta(person)]);
    const key = JSON.stringify([rosterFilter, shown.map(rowKey)]);
    if (key !== rosterKey) {
      rosterKey = key;
      const existing = new Map(Array.from(list.children, item => [item.dataset.key, item]));
      syncMonitorRows(list, shown.map(person => {
        const itemKey = rowKey(person);
        const item = existing.get(itemKey) || makeRosterRow(person);
        item.dataset.key = itemKey;
        return item;
      }));
    }
  }
  const empty = !list.children.length;
  const [text, action] = empty ? rosterEmpty(rosterFilter, query) : ['', ''];
  byId('rosterEmpty').hidden = !empty;
  list.hidden = empty;
  putMonitorText(byId('rosterEmptyText'), text);
  const button = byId('rosterEmptyAction');
  button.hidden = !action;
  button.dataset.action = action;
  putMonitorText(button, {all:'查看全部玩家', add:'添加玩家', retry:'重试'}[action] || '');
}

// 「谁能进服」合并 white-list 和 enforce-whitelist 两个属性。
function accessModeValue(values) {
  if (!values) return '';
  const key = Object.hasOwn(values, 'allow-list') ? 'allow-list' : 'white-list';
  if (values[key] !== 'true') return 'everyone';
  return values['enforce-whitelist'] === 'true' ? 'enforce' : 'whitelist';
}
let accessSaving = false;
function paintAccessControl() {
  const bar = byId('accessBar'), values = propertyData?.values;
  const available = Boolean(hasGenericProperties() && playersPage() && values && (Object.hasOwn(values, 'white-list') || Object.hasOwn(values, 'allow-list')));
  bar.hidden = !available;
  if (!available) return;
  const select = byId('accessMode'), mode = accessModeValue(values), bedrock = Object.hasOwn(values, 'allow-list');
  select.querySelector('option[value="enforce"]').hidden = bedrock || !Object.hasOwn(values, 'enforce-whitelist');
  if (!accessSaving && select.value !== mode) select.value = mode;
  select.disabled = accessSaving || !connected || Boolean(panelData?.world.busy);
  const offline = panelData?.game.offlineLogin;
  const hint = mode === 'everyone' ? (offline ? '离线登录且没有开白名单，任何人都能冒用别人的名字进服。' : '任何有正版账号的人都能进服。') :
    mode === 'enforce' ? '只有白名单里的玩家能进服，移出名单的在线玩家会被立即踢出。' : '只有白名单里的玩家能进服。' + (offline ? '离线登录时，同名的人仍可冒用身份。' : '');
  putMonitorText(byId('accessHint'), hint);
  byId('accessHint').classList.toggle('warn', mode === 'everyone' && Boolean(offline));
}
async function saveAccessMode(mode) {
  const values = propertyData?.values;
  if (!values) return;
  const bedrock = Object.hasOwn(values, 'allow-list'), changes = {};
  changes[bedrock ? 'allow-list' : 'white-list'] = String(mode !== 'everyone');
  if (!bedrock && Object.hasOwn(values, 'enforce-whitelist')) changes['enforce-whitelist'] = String(mode === 'enforce');
  for (const [key, value] of Object.entries(changes)) if (values[key] === value) delete changes[key];
  if (!Object.keys(changes).length) return;
  if (mode !== 'everyone' && listData && !listData.whitelist.entries.length &&
      !await confirmAction('白名单还是空的', '开启后，除了管理员谁都进不来。确定要开启吗？', '仍然开启', {danger:true})) { paintAccessControl(); return; }
  const game = panelData.game, live = !bedrock && game.online && managed(game);
  accessSaving = true;
  paintAccessControl();
  try {
    await saveProperties(changes);
    // 白名单开关可以用指令立即生效，服务端会自己把同样的值写回配置文件。
    if (live && 'white-list' in changes) await postAction({action:'command', command:'whitelist ' + (mode === 'everyone' ? 'off' : 'on')});
    notice(live ? '已保存，立即生效' + ('enforce-whitelist' in changes ? '；踢出名单外玩家要重启后生效' : '') : game.processActive ? '已保存，重启后生效' : '已保存，下次开服生效');
    propertyNextRead = 0;
  } catch (error) {
    notice(error.message, true);
  } finally {
    accessSaving = false;
    paintAccessControl();
  }
}

// 数据刷新时只更新正在显示的部分。
function paintPlayersView() {
  if (!playersPage() || !panelData) return;
  const java = javaPlayers();
  if (java) refreshListsIfStale();
  refreshPropertiesIfStale();
  byId('addPlayer').hidden = !java;
  const block = java && listData && connected ? listWriteBlock() : '';
  byId('playerNote').hidden = !block;
  putMonitorText(byId('playerNoteText'), block);
  paintAccessControl();
  if (!byId('rosterPane').hidden) paintRoster();
  if (!byId('activityPane').hidden) drawActivity();
  paintPlayerDialog();
  paintAddPlayer();
}

// app.js 每次轮询都会调用；控制台的目标玩家下拉也跟着在线名单变化。
function drawPlayers(game) {
  const names = hasCapability('players') && game.online ? [...(game.names || [])].sort() : [];
  const namesKey = JSON.stringify(names);
  if (choiceNamesKey !== namesKey) {
    const target = byId('targetPlayer'), selected = target.value;
    target.replaceChildren(new Option('目标玩家……', ''), ...names.map(name => new Option(name, name)));
    if (names.includes(selected)) target.value = selected;
    target.disabled = !names.length;
    choiceNamesKey = namesKey;
  }
  paintPlayersView();
}

// 动态：进服、离开、掉线合成一条时间线，掉线可以展开看原因和掉线前的延迟。
function activityEvents() {
  const history = lastDisconnects;
  if (!history) return null;
  const events = (history.joins || []).map(({at, name}) => ({at, name, kind:'join'}));
  for (const {at, name, reason} of history.events || []) events.push({at, name, reason, kind:reason === leaveReason || reason === 'Disconnected' ? 'leave' : 'drop'});
  return events.sort((a, b) => b.at - a.at);
}
function activityKeyOf(event) { return JSON.stringify([event.at, event.name, event.kind, event.reason || '']); }
function makeActivityItem(event) {
  const item = make('li', undefined, 'activity-item');
  item.dataset.event = activityKeyOf(event);
  const time = make('time', dropClock.format(event.at));
  time.dateTime = new Date(event.at).toISOString();
  const label = event.kind === 'join' ? '进服' : event.kind === 'leave' ? '离开' : dropLabels.get(event.reason) || '掉线';
  const tag = make('span', label, 'tag' + (event.kind === 'drop' ? ' warn' : event.kind === 'join' ? ' accent' : ''));
  if (event.kind !== 'drop') {
    const who = make('button', event.name, 'player-link');
    who.type = 'button';
    who.setAttribute('aria-label', '查看 ' + event.name + ' 的详情');
    who.onclick = () => openPlayer(event.name);
    item.append(time, who, tag);
    return item;
  }
  const details = make('details'), summary = make('summary');
  summary.append(time, make('strong', event.name), tag);
  const body = make('div', undefined, 'disclosure-body');
  body.append(make('p', event.reason, 'disconnect-raw'));
  if (event.reason === flightDisconnect) {
    const fix = make('a', '去世界页打开「不踢出悬空的玩家」');
    fix.href = '#world?section=rules';
    body.append(fix);
  }
  const comparison = make('div', undefined, 'drop-comparison');
  body.append(comparison);
  details.ontoggle = () => { if (details.open) loadDisconnectChart(comparison, event.at, event.name); };
  details.append(summary, body);
  item.append(details);
  return item;
}
function drawActivity() {
  if (!playersPage() || byId('activityPane').hidden) return;
  const events = activityEvents(), list = byId('activityList');
  const failed = lastDisconnects === null;
  putMonitorText(byId('activityStatus'), failed ? '动态读取失败。' : !events ? '正在读取动态……' : '');
  byId('activityRetry').hidden = !failed;
  if (!events) {
    if (failed) { list.replaceChildren(); activityKey = ''; }
    return;
  }
  const shown = events.filter(event => activityFilter === 'all' || (activityFilter === 'drops' ? event.kind === 'drop' : event.kind !== 'drop'));
  const key = JSON.stringify([activityFilter, shown]);
  if (key === activityKey) return;
  activityKey = key;
  const existing = new Map(Array.from(list.children, item => [item.dataset.event, item]));
  const items = shown.map(event => existing.get(activityKeyOf(event)) || makeActivityItem(event));
  if (!items.length) items.push(make('li', activityFilter === 'drops' ? '最近 24 小时没有人掉线。' : '最近 24 小时没有玩家进出。', 'empty'));
  syncMonitorRows(list, items);
}

// 详情窗口：状态、身份、处置和快捷查询都在这里。
function openPlayer(name) {
  const dialog = byId('playerDialog');
  dialog.dataset.player = name;
  playerQuery = null;
  byId('playerOutput').hidden = true;
  byId('playerReason').value = '';
  byId('playerBanExpiry').value = '';
  byId('playerOpLevel').value = '';
  byId('playerCommand').selectedIndex = 0;
  byId('preparePlayer').disabled = true;
  byId('playerAvatar').replaceChildren(initialAvatar(name));
  setText('playerTitle', name);
  markMonitorSegment('networkWindows', '15');
  if (!dialog.open) dialog.showModal();
  byId('playerTitle').focus({preventScroll:true});
  paintPlayerDialog();
  refreshState();
  updatePlayerHistory();
}
function paintPlayerDialog() {
  const dialog = byId('playerDialog');
  if (!dialog.open || !panelData) return;
  const person = findPerson(dialog.dataset.player), game = panelData.game, name = person.name;
  const java = javaPlayers(), block = java ? listWriteBlock() : '', running = listRunning(), busy = Boolean(block) || changingList || !listData;
  const duration = playerDuration(person.joined, Date.now());
  const latency = hasPlayerNetwork() && Number.isInteger(person.link?.ms) ? '延迟 ' + metricNumber(person.link.ms, 0) + ' ms' : '';
  putMonitorText(byId('playerSummary'), person.online ? ['在线', duration && '已在线 ' + duration, latency].filter(Boolean).join(' · ') :
    person.ban ? '已封禁' : person.seen ? '离线 · ' + dropClock.format(person.seen) + ' 来过' : '离线');
  byId('playerBlocked').hidden = !(block && listData);
  putMonitorText(byId('playerBlocked'), block);
  const status = byId('playerStatusSection'), showStatus = Boolean(person.online && hasPlayerNetwork());
  if (status.hidden === showStatus) { status.hidden = !showStatus; updatePlayerHistory(); }

  const access = accessModeValue(propertyData?.values), whitelist = byId('playerWhitelist');
  if (!whitelist.hasAttribute('aria-busy')) whitelist.checked = person.whitelist;
  whitelist.disabled = busy;
  putMonitorText(byId('playerWhitelistHint'), access === 'everyone' ? '白名单没有开启，加入名单暂时不影响进服' : person.whitelist ? '可以进服' : '开启白名单后，名单外的人进不来');

  const op = byId('playerOp'), level = byId('playerOpLevel'), isOp = person.opLevel !== null;
  putMonitorText(op, isOp ? '撤销管理员' : '设为管理员……');
  op.className = isOp ? 'danger-text' : '';
  op.disabled = busy || op.hasAttribute('aria-busy');
  level.hidden = isOp || running;
  level.disabled = busy;
  putMonitorText(byId('playerOpHint'), isOp ? person.opLevel + ' 级 · ' + opLevelNotes[person.opLevel] :
    running ? '运行中授予服务端默认的 ' + opDefaultLevel() + ' 级，停服后可以选等级' : '管理员可以使用作弊和管理指令');

  const rank = byId('newRank'), rankReady = Boolean(hasCapability('ranks') && rankState?.ready && !rankBusy);
  const uuid = person.uuid || Object.entries(rankState?.profiles || {}).find(([, n]) => String(n).toLowerCase() === name.toLowerCase())?.[0];
  rank.disabled = !rankReady || !uuid;
  rank.dataset.uuid = uuid || '';
  putMonitorText(byId('playerRankHint'), !hasCapability('ranks') ? '' : !rankState?.ready ? rankState?.message || '等待权限桥接同步' :
    !uuid ? '这位玩家进过服后才能授权' : (person.commands?.length ? '已授权 ' + person.commands.length + ' 条指令' : '只开放几条指令，不必给管理员') +
    (isOp ? '；改为按指令授权会撤销管理员' : ''));

  byId('playerBannedRow').hidden = !person.ban;
  if (person.ban) putMonitorText(byId('playerBannedText'), '已封禁 · ' + (person.ban.reason ? '原因：' + person.ban.reason + ' · ' : '') + banExpiryText(person.ban));
  byId('playerPardon').disabled = busy;
  byId('playerDisciplineForm').hidden = Boolean(person.ban);
  const canKick = Boolean(person.online && game.online && managed(game));
  byId('playerKick').hidden = !canKick;
  byId('playerKick').disabled = !connected || Boolean(pendingWorld);
  byId('playerBan').disabled = busy;
  byId('playerBanExpiry').disabled = running;
  putMonitorText(byId('playerBanExpiryHint'), running ? '运行中只能永久封禁，停服后才能设置到期时间' : '本地时间，留空为永久封禁');

  const queries = java && canKick;
  byId('playerQuerySection').hidden = !queries;
  for (const button of byId('playerQueries').querySelectorAll('button')) button.disabled = !queries || button.hasAttribute('aria-busy');
  if (playerQuery) paintPlayerQuery();
}

// 查询结果来自日志：只取发送之后几秒内出现的几行。
function paintPlayerQuery() {
  const output = byId('playerOutput'), mark = playerQuery;
  const start = mark.after ? entries.lastIndexOf(mark.after) + 1 : 0;
  const rows = start > 0 || !mark.after ? entries.slice(start) : [];
  const lines = rows.filter(row => !row.panel && !row.collection).slice(0, 4).map(row => row.message);
  const waiting = Date.now() - mark.at < 6000;
  output.hidden = false;
  putMonitorText(output, lines.length ? lines.join('\n') : waiting ? '等待服务端回复……' : '没有收到回复，可以到控制台查看。');
}
async function sendPlayerQuery(button) {
  const name = byId('playerDialog').dataset.player;
  const text = button.dataset.playerQuery.replaceAll('{name}', name);
  if (!connected || !panelData?.game.online || button.disabled) return;
  const mark = {at:Date.now(), after:entries.at(-1)};
  if (await submit({action:'command', command:text}, button, null, '查询中……')) {
    playerQuery = mark;
    paintPlayerQuery();
    refreshState();
    setTimeout(() => { if (playerQuery === mark) paintPlayerQuery(); }, 6500);
  }
}

async function playerListAction(kind, action, button, extra = {}) {
  button.setAttribute('aria-busy', 'true');
  try { await changeGameList(kind, action, byId('playerDialog').dataset.player, extra); }
  catch (error) { notice(error.message, true); }
  finally { button.removeAttribute('aria-busy'); paintPlayerDialog(); }
}

document.addEventListener('DOMContentLoaded', () => {
  byId('playerTabs').onclick = event => {
    const button = event.target.closest('button[value]');
    if (!button || button.getAttribute('aria-pressed') === 'true') return;
    const activity = button.value === 'activity';
    window.history.replaceState(null, '', activity ? '#players?tab=activity' : '#players');
    showPlayersView('players', new URLSearchParams(activity ? 'tab=activity' : ''));
  };
  byId('rosterFilters').onclick = event => {
    const button = event.target.closest('button[value]');
    if (!button) return;
    rosterFilter = button.value;
    rosterFilterChosen = true;
    rosterKey = '';
    paintRoster();
  };
  byId('rosterSearch').oninput = () => { rosterKey = ''; paintRoster(); };
  byId('rosterEmptyAction').onclick = event => {
    const action = event.currentTarget.dataset.action;
    if (action === 'all') { rosterFilter = 'all'; rosterFilterChosen = true; rosterKey = ''; paintRoster(); }
    if (action === 'add') openAddPlayer({whitelist:'whitelist', ops:'ops'}[rosterFilter] || 'whitelist');
    if (action === 'retry') void readGameLists(true);
  };
  byId('accessMode').onchange = event => saveAccessMode(event.currentTarget.value);
  byId('activityFilters').onclick = event => {
    const button = event.target.closest('button[value]');
    if (!button) return;
    activityFilter = button.value;
    markMonitorSegment('activityFilters', activityFilter);
    drawActivity();
  };
  byId('activityRetry').onclick = () => { lastDisconnects = undefined; drawActivity(); refreshState(); };

  const dialog = byId('playerDialog');
  dialog.addEventListener('close', () => {
    playerQuery = null;
    updatePlayerHistory();
    const params = new URLSearchParams(location.hash.split('?')[1]);
    if (playersPage() && params.get('player') === dialog.dataset.player) window.history.replaceState(null, '', '#players');
  });
  byId('playerWhitelist').onchange = async event => {
    const box = event.currentTarget, name = dialog.dataset.player, add = box.checked, access = accessModeValue(propertyData?.values);
    box.checked = !add;
    if (!add && !await confirmAction('将 ' + name + ' 移出白名单？', access === 'everyone' ? '白名单现在没有开启，移出后暂时不影响进服。' :
      name + ' 将不能再进服' + (access === 'enforce' ? '，在线的话会被立即踢出。' : '。'), '移出白名单', {danger:true})) return;
    box.checked = add;
    await playerListAction('whitelist', add ? 'add' : 'remove', box);
  };
  byId('playerOp').onclick = async event => {
    const button = event.currentTarget, name = dialog.dataset.player, person = findPerson(name);
    if (person.opLevel !== null) {
      if (await confirmAction('撤销 ' + name + ' 的管理员？', name + ' 将不能再使用管理员指令。', '撤销管理员', {danger:true})) await playerListAction('ops', 'remove', button);
      return;
    }
    const chosen = !listRunning() && byId('playerOpLevel').value ? Number(byId('playerOpLevel').value) : 0, level = chosen || opDefaultLevel();
    if (!await confirmAction('把 ' + name + ' 设为管理员？', name + ' 将获得 ' + level + ' 级权限，' + opLevelNotes[level] + '。只把管理员给信得过的人。', '设为管理员', {danger:true})) return;
    await playerListAction('ops', 'add', button, chosen ? {level:chosen} : {});
  };
  byId('newRank').onclick = event => { if (event.currentTarget.dataset.uuid) openRankEditor(event.currentTarget.dataset.uuid); };
  byId('playerKick').onclick = async event => {
    const button = event.currentTarget, name = dialog.dataset.player, reason = byId('playerReason').value.trim();
    if (!await confirmAction('踢出 ' + name + '？', name + ' 会立即断开连接，之后仍可以重新进服。', '踢出', {danger:true})) return;
    await submit({action:'command', command:'kick ' + name + (reason ? ' ' + reason : '')}, button);
    refreshState();
  };
  byId('playerBan').onclick = async event => {
    const button = event.currentTarget, name = dialog.dataset.player, extra = {}, reason = byId('playerReason').value.trim();
    if (reason) extra.reason = reason;
    const expiry = byId('playerBanExpiry').value.trim();
    if (expiry && !listRunning()) {
      extra.expires = parseBanExpiry(expiry);
      if (!extra.expires) { notice('请按 YYYY-MM-DD HH:MM 填写到期时间，例如 2027-01-31 20:00。', true); byId('playerBanExpiry').focus(); return; }
    }
    if (!await confirmAction('封禁 ' + name + '？', name + ' 会被立即踢出，并且不能再进服' + (extra.expires ? '，直到 ' + expiry : '') + '。', '封禁', {danger:true})) return;
    await playerListAction('banned-players', 'add', button, extra);
  };
  byId('playerPardon').onclick = async event => {
    const name = dialog.dataset.player;
    if (await confirmAction('解除 ' + name + ' 的封禁？', name + ' 将可以重新进服。', '解除封禁')) await playerListAction('banned-players', 'remove', event.currentTarget);
  };
  byId('playerCommand').addEventListener('change', event => { byId('preparePlayer').disabled = !event.currentTarget.value; });
  byId('playerQueries').onclick = event => {
    const button = event.target.closest('button[data-player-query]');
    if (button) void sendPlayerQuery(button);
  };
});
