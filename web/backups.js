'use strict';

// 备份页：立即备份、等空服时备份（一次性定时任务）、自动备份摘要、备份记录。
const backupTags = {manual:'手动',scheduled:'定时',empty:'空服时','before-restore':'恢复前自动备份'};
const backupFullTime = new Intl.DateTimeFormat('zh-CN', {year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',hour12:false});
const backupClock = new Intl.DateTimeFormat('zh-CN', {hour:'2-digit',minute:'2-digit',hourCycle:'h23'});
const backupRows = new Map(), backupParts = new Map();
let backupListKey, backupWorldName, backupSnapshot, backupBookRead = 0, backupBookLoading = false;

function backupStamp(at) {
  const date = new Date(at);
  return Number.isFinite(at) && Number.isFinite(date.getTime()) ? backupFullTime.format(date) : '时间未知';
}
// 今天、昨天、几月几日加时刻，与崩溃记录的写法一致。
function backupWhen(at, now = new Date()) {
  const date = new Date(at);
  if (!Number.isFinite(at) || !Number.isFinite(date.getTime())) return '时间未知';
  const yesterday = new Date(now); yesterday.setDate(now.getDate() - 1);
  const day = date.toDateString() === now.toDateString() ? '今天' : date.toDateString() === yesterday.toDateString() ? '昨天' :
    (date.getFullYear() === now.getFullYear() ? '' : date.getFullYear() + ' 年 ') + (date.getMonth() + 1) + ' 月 ' + date.getDate() + ' 日';
  return day + ' ' + backupClock.format(date);
}
function backupSize(bytes) {
  if (!Number.isFinite(bytes) || bytes < 0) return '—';
  const units = ['B','KiB','MiB','GiB','TiB'];
  let i = 0;
  while (bytes >= 1024 && i < units.length - 1) { bytes /= 1024; i++; }
  return bytes.toLocaleString('zh-CN',{maximumFractionDigits:1}) + ' ' + units[i];
}
// 只在与当前存档不同、或没有包含全部三个维度时才写出存档和维度。
function backupScope(point, current) {
  const parts = [];
  if (point.world && point.world !== current) parts.push('来自存档 ' + point.world);
  if (point.dimensions?.length && point.dimensions.length < 3) parts.push('只含' + point.dimensions.join('、'));
  return parts.join(' · ');
}
// 自动备份摘要：取最近一次要执行的周期备份任务。
function backupAutoSummary(tasks, nowIso) {
  const auto = (tasks || []).filter(t => t.action === 'backup' && t.enabled && t.nextAt && t.rule?.type !== 'once')
    .sort((a, b) => Date.parse(a.nextAt) - Date.parse(b.nextAt));
  if (!auto.length) return null;
  const first = auto[0];
  return {text:scheduleDescription(first.rule) + ' 自动备份' + (auto.length > 1 ? '，另有 ' + (auto.length - 1) + ' 个备份任务' : '') +
    ' · 下次 ' + scheduleWhen(first.nextAt,nowIso)};
}
// 面板自己做的备份才受保留份数管，换过的旧存档不算。
function automaticBackups(points, world) {
  return (points || []).filter(point => point.world === world && ['scheduled','empty'].includes(point.reason));
}
function pendingEmptyBackups(tasks) {
  return (tasks || []).filter(t => t.action === 'backup' && t.emptyOnly && t.rule?.type === 'once' && (t.enabled || t.running));
}

function showWorldAction(id, visible, busy) {
  const button = byId(id);
  button.hidden = !visible && !button.hasAttribute('aria-busy');
  button.disabled = !visible || Boolean(busy) || button.hasAttribute('aria-busy');
}

function backupRow(point) {
  const row = make('li',undefined,'backup-row'), main = make('div',undefined,'backup-main'), line = make('div',undefined,'backup-line');
  const when = make('time'), tag = make('span','','ops-tag'), scope = make('small','','backup-scope');
  const size = make('span','','backup-size'), actions = make('div',undefined,'backup-actions');
  const restore = make('button','恢复'), remove = make('button','删除','ghost');
  for (const [button, op] of [[restore,'restore'],[remove,'delete']]) Object.assign(button.dataset,{point:point.id,op}), button.type = 'button';
  actions.append(restore,remove);
  line.append(when,tag); main.append(line,scope); row.append(main,size,actions);
  backupParts.set(row,{when,tag,scope,size,restore,remove});
  return row;
}

function drawRecoveryPoints(points, current) {
  const key = JSON.stringify([points,current,new Date().toDateString()]);
  if (key === backupListKey) return;
  backupListKey = key;
  const list = byId('backupList');
  for (const [id, row] of backupRows) {
    if (!points.some(point => point.id === id)) { row.remove(); backupRows.delete(id); backupParts.delete(row); }
  }
  const rows = points.map(point => {
    let row = backupRows.get(point.id);
    if (!row) { row = backupRow(point); backupRows.set(point.id,row); }
    const {when,tag,scope,size,restore,remove} = backupParts.get(row);
    putMonitorText(when,backupWhen(point.at));
    when.title = backupStamp(point.at);
    if (Number.isFinite(point.at)) when.dateTime = new Date(point.at).toISOString();
    putMonitorText(tag,backupTags[point.reason] || ''); tag.hidden = !backupTags[point.reason];
    putMonitorText(scope,backupScope(point,current)); scope.hidden = !scope.textContent;
    putMonitorText(size,backupSize(point.bytes));
    restore.setAttribute('aria-label','恢复到 ' + backupWhen(point.at) + ' 的备份');
    remove.setAttribute('aria-label','删除 ' + backupWhen(point.at) + ' 的备份');
    return row;
  });
  syncMonitorRows(list,rows);
}

function paintBackupBook() {
  const book = window.scheduleBook?.latest(), supported = hasCapability('worlds');
  const pending = supported ? pendingEmptyBackups(book?.tasks) : [];
  const box = byId('backupPending');
  box.hidden = !pending.length;
  if (pending.length) {
    const running = pending.some(t => t.running), count = panelData?.game?.online ? panelData.game.count : 0;
    opsNote('backupPendingText',running ? (count ? '正在等玩家下线后备份，当前 ' + count + ' 人在线' : '没人在线了，空服满 60 秒后开始备份') : '已安排：玩家都下线满 60 秒后备份一次');
    byId('cancelBackup').dataset.tasks = pending.map(t => t.id).join(',');
  }
  const auto = supported && book ? backupAutoSummary(book.tasks,book.now) : null;
  byId('backupAuto').hidden = !supported || !book;
  setText('backupAutoText',auto ? auto.text : '还没有设置自动备份');
  const link = byId('backupAutoLink');
  putMonitorText(link,auto ? '管理' : '设置自动备份');
  link.href = auto ? '#schedules' : '#schedules?new=backup';
  paintBackupKeep(Boolean(auto));
  return pending.length > 0;
}

// 还没有自动备份时不出现。确认和保存期间不重画，免得把刚选的值改回去。
let savingBackupKeep = false;
function paintBackupKeep(scheduled) {
  const keep = backupSnapshot?.keep, select = byId('backupKeep'), row = byId('backupKeepRow');
  row.hidden = !Number.isInteger(keep) || !scheduled && !keep && !automaticBackups(backupSnapshot.points,backupWorldName).length;
  if (row.hidden || savingBackupKeep) return;
  const value = String(keep);
  if (!Array.from(select.options).some(option => option.value === value)) select.add(new Option('最近 ' + value + ' 份',value));
  if (select.value !== value) select.value = value;
  select.disabled = !connected;
}

async function refreshBackupBook(force = false) {
  if (!window.scheduleBook || backupBookLoading || (!force && Date.now() - backupBookRead < 10000)) return;
  backupBookLoading = true;
  try { await window.scheduleBook.read(); backupBookRead = Date.now(); }
  catch { /* 摘要保留上次结果，下次重绘时再读。 */ }
  finally {
    backupBookLoading = false;
    if (byId('workspace').dataset.view === 'backups' && panelData) drawBackupsPage(panelData);
  }
}

function drawBackupsPage(data) {
  const {world, game} = data;
  const supported = hasCapability('worlds'), busy = pendingWorld || world.busy;
  const liveHint = gameEditHint(game), canBackup = connected && supported && (!game.processActive || !liveHint);
  setText('backupCurrent', world.name ? '当前存档 ' + world.name : '');
  const note = !connected ? liveHint : !supported ? profile?.worldReason || '这个服务端不支持存档备份。' : game.processActive ? liveHint : '';
  opsNote('backupPlanStatus', note || '');
  showWorldAction('backupWorld',supported,busy || !canBackup);
  byId('backupWorld').title = game.online ? '会先让游戏保存玩家和区块，可能短暂卡顿' : '';

  if (backupWorldName !== world.name) { backupWorldName = world.name; backupSnapshot = undefined; }
  if (Object.hasOwn(data,'backups')) backupSnapshot = data.backups;
  void refreshBackupBook();
  const pending = paintBackupBook();
  const canWait = connected && supported && hasCapability('players') && game.online && managed(game);
  showWorldAction('scheduleBackup',canWait && !pending,busy || !window.scheduleBook?.latest());
  const points = supported ? backupSnapshot?.points || [] : [];
  drawRecoveryPoints(points,world.name);
  const list = byId('backupList'), restore = hasCapability('restore');
  list.hidden = !points.length;
  for (const row of list.children) backupParts.get(row).restore.hidden = !restore;
  for (const button of list.querySelectorAll('button')) button.disabled = !canBackup || Boolean(busy);
  const total = points.reduce((sum, point) => sum + (Number.isFinite(point.bytes) ? point.bytes : 0), 0);
  opsNote('backupCount', points.length ? '共 ' + points.length + ' 份 · ' + backupSize(total) : '');
  let hint = !connected ? '面板连接中断，正在重试。' : !supported ? '' :
    backupSnapshot === undefined ? '正在读取备份记录……' : !backupSnapshot ? '暂时读不到备份记录。' :
    points.length ? '' : '还没有备份。点右上角「立即备份」做第一份。';
  if (supported && backupSnapshot?.damaged) hint += (hint ? ' ' : '') + '另有 ' + backupSnapshot.damaged + ' 份备份文件损坏，无法读取。';
  opsNote('recoveryStatus',hint);
  opsNote('restoreHint', supported && points.length && !restore ? '这个服务端不能在面板里恢复。需要时先停服，再手动解压备份包。' : '');
}

// 旧的空服维护卡已并入定时任务；保留空函数，世界页的统一重绘入口仍会调用它。
function drawMaintenancePlan() {}

if (typeof document !== 'undefined') (() => {
  byId('backupList').onclick = async event => {
    const button = event.target.closest('button[data-point]');
    if (!button || button.disabled || pendingWorld) return;
    const point = backupSnapshot?.points.find(item => item.id === button.dataset.point);
    if (!point) return;
    if (button.dataset.op === 'restore') await restorePoint(point);
    else await deletePoint(point);
  };
  async function restorePoint(point) {
    const current = panelData.world.name, wasOnline = panelData.game.online;
    const dims = point.dimensions?.length ? point.dimensions.join('、') : '主世界、下界和末地';
    const items = [
      ...(wasOnline ? ['先停服，在线玩家会断开'] : []),
      '把现在的进度另存为一份「恢复前自动备份」，可以随时恢复回来',
      '用这份备份替换' + dims,
      wasOnline ? '完成后自动开服' : '完成后保持停服'
    ];
    const from = point.world && point.world !== current ? '这份备份来自存档 ' + point.world + '，会覆盖当前存档 ' + current + '。' : '会覆盖当前存档 ' + current + '。';
    if (!await confirmAction('恢复到 ' + backupWhen(point.at) + ' 的备份？',from + '恢复时会：','恢复',{danger:true,items})) return;
    const latest = backupSnapshot?.points.find(item => item.id === point.id);
    if (wasOnline !== panelData.game.online || JSON.stringify(latest) !== JSON.stringify(point) || !hasCapability('restore')) {
      notice('备份或开服状态刚刚变了，请重新确认。',true);
      return;
    }
    await submitWorld({action:'restore-world',current,point:point.id,wasOnline},byId('backupWorld'),byId('recoveryStatus'));
  }
  async function deletePoint(point) {
    const message = backupWhen(point.at) + ' 的备份（' + backupSize(point.bytes) + '）会从磁盘上删除，删除后无法找回。';
    if (!await confirmAction('删除这份备份？',message,'删除备份',{danger:true})) return;
    try {
      await postAction({action:'delete-backup',current:panelData.world.name,point:point.id});
      notice('备份已删除');
    } catch (error) { notice(error.message,true); }
    refreshState();
  }
  byId('backupKeep').addEventListener('change',async () => {
    const select = byId('backupKeep'), keep = Number(select.value), extra = automaticBackups(backupSnapshot?.points,backupWorldName).length - keep;
    savingBackupKeep = true;
    try {
      // 换算成这次选择真正会删掉几份，再让人决定。
      if (keep && extra > 0 && !await confirmAction('只保留最近 ' + keep + ' 份自动备份？',
        '下次自动备份完成后，会从磁盘上删除最早的 ' + (extra + 1) + ' 份自动备份，删除后无法找回。手动备份和恢复前自动备份不受影响。','只保留 ' + keep + ' 份',{danger:true})) return;
      const current = panelData.world.name, result = await postAction({action:'set-backup-keep',current,keep});
      // 下一次刷新前重画也要显示新值。
      if (panelData.world.name === current && panelData.backups) panelData.backups.keep = keep;
      actionRevision++;
      notice(result.message);
    } catch (error) { notice(error.message,true); }
    finally {
      savingBackupKeep = false;
      if (panelData) drawBackupsPage(panelData);
    }
  });
  byId('backupWorld').onclick = async event => {
    const button = event.currentTarget, current = panelData?.world.name;
    if (button.disabled || !current) return;
    await submitWorld({action:'backup-world',current},button,byId('recoveryStatus'));
  };
  // 等空服时备份 = 一次性定时任务：现在开始等，玩家都下线满 60 秒后备份，最多等 1 天。
  byId('scheduleBackup').onclick = async event => {
    const button = event.currentTarget;
    if (button.disabled || !window.scheduleBook) return;
    button.disabled = true; button.setAttribute('aria-busy','true');
    try {
      await window.scheduleBook.read();
      const at = panelMinuteAfter(window.scheduleBook.now());
      await window.scheduleBook.create({name:'等空服时备份',enabled:true,action:'backup',rule:{type:'once',at},emptyOnly:true,emptyWait:'24h'});
      backupBookRead = Date.now();
      notice('已安排：玩家都下线满 60 秒后备份一次');
    } catch (error) { notice(error.message,true); }
    finally { button.removeAttribute('aria-busy'); if (panelData) drawBackupsPage(panelData); }
  };
  byId('cancelBackup').onclick = async event => {
    const button = event.currentTarget, ids = (button.dataset.tasks || '').split(',').filter(Boolean);
    if (button.disabled || !ids.length) return;
    button.disabled = true;
    try {
      for (const id of ids) await window.scheduleBook.remove(id);
      backupBookRead = Date.now();
      notice('已取消等空服时备份');
    } catch (error) { notice(error.message,true); }
    finally { button.disabled = false; if (panelData) drawBackupsPage(panelData); }
  };
})();

if (typeof module !== 'undefined') module.exports = {backupWhen,backupSize,backupScope,backupAutoSummary,automaticBackups,pendingEmptyBackups};
