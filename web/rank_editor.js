'use strict';
let rankState, rankOps = [], rankWorld, rankBusy = true, rankDraft, operatorKey;
const grantLabels = {teleport:'传送', give:'给予物品', gamemode:'游戏模式', time:'时间', weather:'天气',
  kick:'踢出玩家', ban:'封禁玩家', pardon:'解除封禁', whitelist:'白名单', difficulty:'难度',
  effect:'状态效果', gamerule:'游戏规则', say:'公告', clear:'清空物品', stop:'停服', op:'授予 OP',
  deop:'撤销 OP', ftbranks:'管理权限组', execute:'执行指令'};

function playerPermissions(uuid) {
  const level = rankOps.find(op => op.uuid === uuid)?.level ?? null;
  const commands = rankState.members.find(m => m.uuid === uuid)?.commands ?? null;
  return [level, commands];
}
function setAccessPending(pending) {
  byId('ops').inert = byId('opForm').inert = pending;
  byId('adminCard').setAttribute('aria-busy', String(pending));
  if (pending) setText('rankStatus', '正在同步管理员权限…');
}

function drawOps(ops, ranks, world) {
  rankOps = ops;
  rankState = ranks;
  rankWorld = world.name;
  rankBusy = world.busy || !connected || !panelData.game.online || !managed(panelData.game);
  const canRank = hasCapability('ranks');
  byId('newRank').type = canRank ? 'submit' : 'button';
  byId('newRank').disabled = rankBusy || !canRank || !ranks.ready;
  byId('grantOp').disabled = rankBusy || byId('grantOp').hasAttribute('aria-busy');
  const status = !connected ? '面板连接中断' : !canRank ? '指令授权需要 FTB Ranks'
    : ranks.ready ? 'FTB Ranks 已连接' : panelData.game.online ? '等待权限桥接同步' : '游戏服离线';
  setText('rankStatus', status);
  byId('rankStatus').title = ranks.message || '';
  byId('rankExtensionLink').hidden = !connected || (canRank && ranks.ready);
  if (byId('rankDialog').open) refreshRankSave();
  const key = JSON.stringify([ops, ranks.members, canRank]);
  for (const button of byId('ops').querySelectorAll('[data-revoke]')) {
    button.disabled = rankBusy || button.dataset.blocked === 'true' || button.hasAttribute('aria-busy');
  }
  if (key === operatorKey) return;
  operatorKey = key;
  const people = new Map([...ops, ...ranks.members].map(p => [p.uuid, p.name]));
  setText('opCount', String(people.size));
  const list = byId('ops'), existing = new Map(Array.from(list.children, row => [row.dataset.account,row]));
  const rows = [];
  for (const [uuid, name] of people) {
    const [level, commands] = playerPermissions(uuid);
    const account = JSON.stringify([uuid,name,level,commands,canRank]);
    if (existing.has(account)) { rows.push(existing.get(account)); continue; }
    const row = make('div', undefined, 'item');
    row.dataset.account = account;
    const label = make('div', undefined, 'rank-player');
    label.append(make('strong', name), make('small', [level !== null && 'OP Lv.' + level,
      commands && commands.length + ' 条指令'].filter(Boolean).join(' · ')));
    const edit = make('button', '指令权限', 'secondary');
    edit.hidden = !canRank;
    edit.setAttribute('aria-label', '编辑 ' + name + ' 的指令权限');
    edit.onclick = () => openRankEditor(uuid);
    const revoke = make('button', '撤销', 'secondary danger-text');
    revoke.dataset.revoke = '';
    revoke.dataset.blocked = String(Boolean(commands) && !canRank);
    revoke.disabled = rankBusy || (Boolean(commands) && !canRank);
    revoke.setAttribute('aria-label', '撤销 ' + name + ' 的管理员权限');
    revoke.onclick = async () => {
      if (commands) { openRankEditor(uuid, true); return; }
      if (await confirmAction('撤销 OP 权限？', name + ' 将失去 OP 权限。', '撤销 OP', {danger:true})) submit({action:'deop', name}, revoke);
    };
    row.append(label, edit, revoke);
    rows.push(row);
  }
  if (!rows.length) rows.push(make('div', '尚未设置管理员', 'empty'));
  syncMonitorRows(list, rows);
}

function openRankEditor(uuid, clear = false) {
  const name = rankState.profiles[uuid], previous = playerPermissions(uuid);
  rankDraft = {uuid, name, previous, world:rankWorld, session:rankState.session,
    catalog:rankState.catalog, selected:new Set(clear ? [] : previous[1]), saving:false};
  byId('rankTitle').textContent = name + ' 的指令权限';
  byId('rankMode').textContent = previous[0] !== null
    ? '当前为 OP Lv.' + previous[0] + '。确认保存后，' + name + ' 会转为普通玩家，并获得勾选的指令。'
    : previous[1] ? '当前按指令授权。取消勾选可以收回相应授权。' : '首次保存后，该玩家即可使用勾选的指令。';
  byId('rankSearch').value = '';
  byId('rankFeedback').textContent = '';
  byId('rankDialog').showModal();
  drawRankChoices();
}

function drawRankChoices() {
  const query = byId('rankSearch').value.trim().toLowerCase().replace(/^\//, '');
  const options = [], draft = rankDraft;
  // 仍显示存档中已下线的指令，方便手动收回。
  const commands = [...new Set([...Object.keys(draft.catalog), ...(draft.previous[1] || [])])].sort();
  for (const cmd of commands) {
    const aliases = draft.catalog[cmd] || [], label = Object.hasOwn(grantLabels, cmd) ? grantLabels[cmd] : '';
    if (![cmd, label, ...aliases].some(word => word.toLowerCase().includes(query))) continue;
    const row = make('label', undefined, 'rank-choice');
    const input = make('input');
    input.type = 'checkbox';
    input.checked = draft.selected.has(cmd);
    const text = make('span', '/' + cmd);
    const detail = [label, ...aliases.map(a => '/' + a), ...(cmd in draft.catalog ? [] : ['已下线'])].filter(Boolean);
    if (detail.length) text.append(make('small', detail.join(' · ')));
    input.onchange = () => {
      if (input.checked) draft.selected.add(cmd);
      else draft.selected.delete(cmd);
      byId('rankFeedback').textContent = '';
      refreshRankSave();
    };
    row.append(input, text);
    options.push(row);
  }
  if (!options.length && commands.length) options.push(make('p', '没有匹配的指令', 'empty'));
  byId('rankSearch').disabled = !commands.length;
  byId('rankChoices').replaceChildren(...options);
  refreshRankSave();
}

function refreshRankSave() {
  const d = rankDraft;
  if (!d) return;
  const stale = d.world !== rankWorld || d.session !== rankState.session ||
    JSON.stringify(d.previous) !== JSON.stringify(playerPermissions(d.uuid));
  const available = hasCapability('ranks') && rankState.ready && !rankBusy && !d.saving && !stale;
  const selected = [...d.selected].sort();
  const dirty = JSON.stringify(selected) !== JSON.stringify([...(d.previous[1] || [])].sort());
  byId('rankForm').dataset.dirty = String(dirty);
  syncUnloadGuard();
  const changed = dirty ||
    (d.previous[0] !== null && d.previous[1] !== null);
  const missing = selected.some(c => !Object.hasOwn(d.catalog, c));
  for (const box of byId('rankChoices').querySelectorAll('input')) box.disabled = !available;
  byId('rankSave').disabled = !available || !changed || missing;
  if (!d.saving) setText('rankSave', selected.length ? '保存授权' : '移除指令授权');
  setText('rankCount', '已选 ' + selected.length + ' 条');
  const status = !rankState.ready ? rankState.message : stale ? '当前世界或权限已变化，请关闭后重新打开。'
    : missing ? '请取消勾选已下线的指令后再保存。' : '';
  if (status) setText('rankFeedback', status);
}

function setupRankEditor() {
  const dialog = byId('rankDialog');
  dialog.onclose = () => {
    if (dialog.open) return;
    rankDraft = null;
    delete byId('rankForm').dataset.dirty;
    syncUnloadGuard();
  };
  guardEditor(dialog, byId('rankClose'), () => byId('rankForm').dataset.dirty === 'true', () => rankDraft?.saving);
  byId('rankSearch').oninput = drawRankChoices;
  byId('opOnlinePlayer').onchange = event => {
    const picker = event.currentTarget;
    if (!picker.value) return;
    const field = byId('opName');
    field.value = picker.value;
    picker.value = '';
    field.focus();
  };
  byId('opForm').onsubmit = event => {
    event.preventDefault();
    if (!hasCapability('ranks')) { byId('grantOp').click(); return; }
    if (byId('newRank').disabled) return;
    const name = byId('opName').value.trim();
    const matches = Object.entries(rankState?.profiles || {}).filter(([, n]) => n.toLowerCase() === name.toLowerCase());
    const player = matches.find(([, n]) => n === name) || (matches.length === 1 && matches[0]);
    if (player) openRankEditor(player[0]);
    else { notice(matches.length ? '同名记录有多条，请核对昵称大小写' : '请输入已进过服的玩家昵称', true); byId('opName').focus(); }
  };
  byId('rankForm').onsubmit = async event => {
    event.preventDefault();
    const d = rankDraft, button = byId('rankSave');
    if (!d || button.disabled) return;
    const commands = [...d.selected].sort(), replaceOp = d.previous[0] !== null;
    const confirmation = replaceOp
      ? '撤销 ' + d.name + ' 的 OP，并将其指令授权改为 ' + commands.length + ' 条？'
      : !commands.length && '移除 ' + d.name + ' 的全部面板指令授权？';
    if (confirmation && !await confirmAction('更改指令权限？', confirmation, replaceOp ? '转换 OP 权限' : '移除授权', {danger:true})) return;
    if (d !== rankDraft || button.disabled) return;
    d.saving = true;
    byId('rankClose').disabled = true;
    const saving = submit({action:'save-rank', current:d.world, session:d.session, uuid:d.uuid,
      previous:d.previous, replaceOp, commands}, button, byId('rankFeedback'), '正在保存…');
    refreshRankSave();
    const ok = await saving;
    d.saving = false;
    byId('rankClose').disabled = false;
    if (ok) dialog.close();
    else refreshRankSave();
  };
}
