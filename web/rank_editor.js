'use strict';
let rankState, rankOps = [], rankWorld, rankBusy = true, rankDraft, operatorKey;
const grantLabels = {teleport:'传送', give:'给予物品', gamemode:'游戏模式', time:'时间', weather:'天气',
  kick:'踢出玩家', ban:'封禁玩家', pardon:'解封', whitelist:'白名单', difficulty:'难度',
  effect:'状态效果', gamerule:'游戏规则', say:'公告', clear:'清空物品', stop:'停服', op:'授予 OP',
  deop:'撤销 OP', ftbranks:'管理权限组', execute:'执行指令'};

function playerPermissions(uuid) {
  const level = rankOps.find(op => op.uuid === uuid)?.level ?? null;
  const commands = rankState.members.find(m => m.uuid === uuid)?.commands ?? null;
  return [level, commands];
}
// 玩家页每次轮询都会附带管理员和指令授权数据，这里只记下来并刷新详情窗口。
function setAccessPending(pending) {
  byId('adminCard').setAttribute('aria-busy', String(pending));
}

function drawOps(ops, ranks, world) {
  rankOps = ops;
  rankState = ranks;
  rankWorld = world.name;
  rankBusy = world.busy || !connected || !panelData?.game.online || !managed(panelData.game);
  if (byId('rankDialog').open) refreshRankSave();
  const key = JSON.stringify([ops, ranks.members, ranks.ready, rankBusy]);
  if (key === operatorKey) return;
  operatorKey = key;
  window.paintPlayersView?.();
}

function openRankEditor(uuid, clear = false) {
  const name = rankState.profiles[uuid], previous = playerPermissions(uuid);
  rankDraft = {uuid, name, previous, world:rankWorld, session:rankState.session,
    catalog:rankState.catalog, selected:new Set(clear ? [] : previous[1]), saving:false};
  byId('rankTitle').textContent = name + ' 的指令权限';
  byId('rankMode').textContent = previous[0] !== null
    ? name + ' 现在是 ' + previous[0] + ' 级管理员。保存后会撤销管理员，只保留勾选的指令。'
    : previous[1] ? '取消勾选可以收回对应的指令。' : '保存后，' + name + ' 就能使用勾选的指令。';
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
  if (!d.saving) setText('rankSave', d.previous[0] !== null ? '撤销管理员并保存' : selected.length ? '保存授权' : '收回全部授权');
  setText('rankCount', '已选 ' + selected.length + ' 条');
  const status = !rankState.ready ? rankState.message : stale ? '当前存档或权限已变化，请关闭后重新打开。'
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
  byId('rankForm').onsubmit = async event => {
    event.preventDefault();
    const d = rankDraft, button = byId('rankSave');
    if (!d || button.disabled) return;
    const commands = [...d.selected].sort(), replaceOp = d.previous[0] !== null;
    const confirmation = replaceOp
      ? d.name + ' 将不再是管理员，只能使用勾选的 ' + commands.length + ' 条指令。'
      : !commands.length && d.name + ' 将不能再使用面板授权的任何指令。';
    if (confirmation && !await confirmAction(replaceOp ? '撤销 ' + d.name + ' 的管理员？' : '收回全部授权？', confirmation, replaceOp ? '撤销管理员并保存' : '收回全部授权', {danger:true})) return;
    if (d !== rankDraft || button.disabled) return;
    d.saving = true;
    byId('rankClose').disabled = true;
    const saving = submit({action:'save-rank', current:d.world, session:d.session, uuid:d.uuid,
      previous:d.previous, replaceOp, commands}, button, byId('rankFeedback'), '正在保存……');
    refreshRankSave();
    const ok = await saving;
    d.saving = false;
    byId('rankClose').disabled = false;
    if (ok) dialog.close();
    else refreshRankSave();
  };
}
