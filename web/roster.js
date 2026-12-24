'use strict';

// 白名单、管理员和封禁名单。运行中由后端发原版指令并核对文件，停服时直接写文件。
const listKinds = ['whitelist','ops','banned-players','banned-ips'];
let listData, listNextRead = 0, loadingLists = false, changingList = false, listError = '';

const opLevelNotes = {1:'可以无视出生点保护', 2:'可以用作弊指令和命令方块', 3:'可以踢出、封禁玩家', 4:'可以使用全部指令，包括停服'};

function listRunning() { const game = panelData?.game; return Boolean(game?.processActive || game?.online); }
// 名单暂时不能修改时返回原因，可以修改时返回空串。
function listWriteBlock() {
  if (!connected || !panelData) return '面板连接中断，正在重试。';
  const {game, world} = panelData;
  // 运行中只是发指令，备份再久也不耽误封人；停服时要改文件才得等。
  if ((world.busy || pendingWorld) && !(game.online && managed(game))) return '正在处理存档操作，完成后才能修改名单。';
  if (game.processActive && !managed(game)) return '服务端不是由面板启动的，名单暂时只能查看。请在原控制台停服，再从面板开服。';
  if (listRunning() && !game.online) return '服务端正在开服，完成后才能修改名单。';
  return '';
}
function opDefaultLevel() {
  const level = Number(propertyData?.values?.['op-permission-level']);
  return level >= 1 && level <= 4 ? level : 4;
}

async function readGameLists(force = false) {
  if (loadingLists || changingList || !connected) return;
  loadingLists = true;
  listNextRead = Date.now() + 30000;
  try {
    const data = await configRequest('lists');
    if (!listKinds.every(kind => Array.isArray(data?.[kind]?.entries))) throw Error('玩家名单数据不完整，请重试。');
    listData = data;
    listError = '';
  } catch (e) {
    listError = e.message;
    if (force) notice(e.message, true);
  } finally {
    loadingLists = false;
    window.paintPlayersView?.();
  }
}
function refreshListsIfStale() {
  if (!panelData || panelData.compatibility?.edition && panelData.compatibility.edition !== 'java') return;
  if (connected && !document.hidden && Date.now() >= listNextRead) void readGameLists();
}

function parseBanExpiry(input) {
  const local = input.trim().replace(' ', 'T');
  if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(local)) return null;
  const date = new Date(local);
  if (!Number.isFinite(date.getTime())) return null;
  // 本地夏令时跳过的分钟和 2 月 30 日都会被 Date 自动进位。
  const wallTime = new Date(date.getTime() - date.getTimezoneOffset() * 60000);
  return wallTime.toISOString().slice(0,16) === local ? date.toISOString() : null;
}

// 封禁时长：常用天数直接选，只有「自定」才手填到期时间。原版指令不带时长，运行中的限时封禁由面板到期解封。
function canTimeBan() { return !listRunning() || hasCapability('timedBans'); }
function paintBanLength(lengthId, expiryId) {
  const length = byId(lengthId), expiry = byId(expiryId), hint = byId(expiryId + 'Hint'), timed = canTimeBan();
  const custom = timed && length.value === 'custom';
  length.disabled = expiry.disabled = !timed;
  expiry.hidden = !custom;
  const text = !timed ? '运行中只能永久封禁，停服后才能选时长' :
    (custom ? '按这台电脑的时间填写。' : '') + (listRunning() && length.value ? '到期由面板解封，那时面板要开着。' : '');
  if (hint.textContent !== text) hint.textContent = text;
  hint.hidden = !text;
}
function readBanLength(lengthId, expiryId) {
  const length = byId(lengthId).value;
  if (!canTimeBan() || !length) return {};
  if (length !== 'custom') return {expires:new Date(Date.now() + Number(length) * 86400000).toISOString()};
  const expires = parseBanExpiry(byId(expiryId).value);
  return expires ? {expires} : {error:'请按「2027-01-31 20:00」这样的格式填写到期时间。'};
}

// 调用方负责确认；这里只提交并刷新数据，失败时抛出给调用方显示。
async function changeGameList(kind, action, target, extra = {}) {
  const data = listData?.[kind];
  if (changingList || loadingLists) throw Error('名单正在同步，请稍后再试。');
  if (!data?.revision) throw Error('名单尚未读取，请稍后再试。');
  const blocked = listWriteBlock();
  if (blocked) throw Error(blocked);
  const body = {list:kind, action, target, running:listRunning(), revision:data.revision, ...extra};
  changingList = true;
  window.paintPlayersView?.();
  try {
    const result = await configRequest('lists', body);
    listData[kind] = {entries:result.entries, revision:result.revision};
    notice(result.message || '名单已更新');
    refreshState();
    return result;
  } catch (error) {
    listNextRead = 0;
    throw error;
  } finally {
    changingList = false;
    window.paintPlayersView?.();
  }
}

// 添加玩家：一个名字，一个动作。在线和最近见过的玩家可以直接点选。
const addKinds = {
  whitelist:{submit:'加入白名单', danger:false},
  ops:{submit:'设为管理员', danger:true},
  'banned-players':{submit:'封禁', danger:true},
  'banned-ips':{submit:'封禁 IP', danger:true}
};
function addPlayerKind() { return byId('addPlayerAction').querySelector('[aria-pressed="true"]')?.value || 'whitelist'; }
function paintAddPlayer() {
  const dialog = byId('addPlayerDialog');
  if (!dialog.open) return;
  const kind = addPlayerKind(), ip = kind === 'banned-ips', ban = kind.startsWith('banned-'), running = listRunning();
  for (const button of byId('addPlayerAction').querySelectorAll('button')) button.setAttribute('aria-pressed', String(button.value === kind));
  setText('addPlayerNameLabel', ip ? 'IP 地址' : '玩家名');
  const name = byId('addPlayerName');
  name.maxLength = ip ? 45 : 16;
  name.placeholder = ip ? '例如 203.0.113.7' : '区分大小写';
  const box = byId('addPlayerSuggestions');
  if (box.dataset.kind !== kind) {
    box.dataset.kind = kind;
    box.replaceChildren(...addSuggestions(kind).map(name => {
      const chip = make('button', name, 'chip');
      chip.type = 'button';
      chip.onclick = () => { byId('addPlayerName').value = name; byId('addPlayerName').focus(); };
      return chip;
    }));
  }
  box.hidden = ip || !box.children.length;
  byId('addPlayerLevelRow').hidden = kind !== 'ops';
  byId('addPlayerLevel').disabled = running;
  byId('addPlayerReasonRow').hidden = !ban;
  byId('addPlayerExpiryRow').hidden = !ban;
  paintBanLength('addPlayerLength', 'addPlayerExpiry');
  const warning = kind === 'ops' ? (running ? '运行中使用服务端默认等级（' + opDefaultLevel() + ' 级）：' + opLevelNotes[opDefaultLevel()] + '。只把管理员给信得过的人。' :
    '管理员能使用作弊和管理指令。只把管理员给信得过的人。') : ban ? (ip ? '这个 IP 地址的所有连接都会被拒绝。' : '被封禁的玩家会立即被踢出，并且不能再进服。') : '';
  worldMessage('addPlayerWarning', warning);
  const submit = byId('addPlayerSubmit');
  setText('addPlayerSubmit', addKinds[kind].submit);
  submit.className = addKinds[kind].danger ? 'danger' : 'primary';
  const blocked = listWriteBlock() || (!listData ? listError || '正在读取名单……' : '');
  submit.disabled = Boolean(blocked) || changingList;
  if (blocked) setText('addPlayerFeedback', blocked);
  else if (byId('addPlayerFeedback').textContent === submit.dataset.blocked) setText('addPlayerFeedback', '');
  submit.dataset.blocked = blocked;
}
// 只建议还没有这个身份的人：在线的在前，最近来过的在后。
function addSuggestions(kind) {
  const people = typeof rosterPeople === 'function' ? rosterPeople() : [];
  const lacks = person => kind === 'whitelist' ? !person.whitelist : kind === 'ops' ? person.opLevel === null : !person.ban;
  return people.filter(person => (person.online || person.seen) && lacks(person)).slice(0, 8).map(person => person.name);
}
function openAddPlayer(kind = 'whitelist', name = '') {
  const dialog = byId('addPlayerDialog');
  byId('addPlayerForm').reset();
  byId('addPlayerLevel').value = '';
  byId('addPlayerLength').value = '';
  setText('addPlayerFeedback', '');
  for (const button of byId('addPlayerAction').querySelectorAll('button')) button.setAttribute('aria-pressed', String(button.value === kind));
  byId('addPlayerName').value = name;
  byId('addPlayerSuggestions').dataset.kind = '';
  if (!dialog.open) dialog.showModal();
  paintAddPlayer();
  byId('addPlayerName').focus();
}
async function submitAddPlayer() {
  const kind = addPlayerKind(), field = byId('addPlayerName'), target = field.value.trim();
  if (!field.reportValidity() || !target) return;
  const extra = {}, ban = kind.startsWith('banned-'), running = listRunning();
  if (ban) {
    const reason = byId('addPlayerReason').value.trim();
    if (reason) extra.reason = reason;
    const {expires, error} = readBanLength('addPlayerLength', 'addPlayerExpiry');
    if (error) {
      setText('addPlayerFeedback', error);
      byId('addPlayerExpiry').focus();
      return;
    }
    if (expires) extra.expires = expires;
  }
  if (kind === 'ops' && !running && byId('addPlayerLevel').value) extra.level = Number(byId('addPlayerLevel').value);
  const level = extra.level || opDefaultLevel();
  if (kind === 'ops' && !await confirmAction('把 ' + target + ' 设为管理员？', target + ' 将获得 ' + level + ' 级权限，' + opLevelNotes[level] + '。只把管理员给信得过的人。', '设为管理员', {danger:true})) return;
  if (ban && !await confirmAction((kind === 'banned-ips' ? '封禁 IP ' : '封禁 ') + target + '？',
      (kind === 'banned-ips' ? '来自这个地址的连接都会被拒绝' : target + ' 会被立即踢出，并且不能再进服') + (extra.expires ? '，直到 ' + panelTimeLabel(extra.expires) : '') + '。',
      '封禁', {danger:true})) return;
  const submit = byId('addPlayerSubmit');
  submit.disabled = true;
  setText('addPlayerFeedback', '正在核对名单……');
  try {
    await changeGameList(kind, 'add', target, extra);
    byId('addPlayerDialog').close();
  } catch (error) {
    setText('addPlayerFeedback', error.message);
  } finally { paintAddPlayer(); }
}

document.addEventListener('DOMContentLoaded', () => {
  byId('addPlayer').onclick = () => openAddPlayer();
  byId('addPlayerAction').onclick = event => {
    const button = event.target.closest('button[value]');
    if (!button) return;
    for (const item of byId('addPlayerAction').querySelectorAll('button')) item.setAttribute('aria-pressed', String(item === button));
    setText('addPlayerFeedback', '');
    paintAddPlayer();
  };
  byId('addPlayerClose').onclick = byId('addPlayerCancel').onclick = () => byId('addPlayerDialog').close();
  byId('addPlayerForm').onsubmit = event => { event.preventDefault(); void submitAddPlayer(); };
  byId('addPlayerExpiry').oninput = () => setText('addPlayerFeedback', '');
  byId('addPlayerLength').addEventListener('change', () => { setText('addPlayerFeedback', ''); paintAddPlayer(); });
});
