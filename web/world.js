'use strict';

// 单份世界草稿覆盖实时规则与下次启动参数，数据刷新时保留用户正在编辑的字段。
const worldForm = byId('worldForm');
const worldSwitches = ['keepInventory','allowFlight','protectExplosionBlocks','doFireTick','mobGriefing'];
const worldRuleKeys = ['ruleMode','ruleDifficulty', ...worldSwitches];
const worldHeapKeys = ['heapInitial','heapMax'];
const worldDraft = {name:null, base:{}, latest:{}};
let worldHeapUnit = 1024;
const worldField = key => worldForm.elements.namedItem(key);

function worldMessage(id, value) {
  const node = byId(id);
  if (node.textContent !== value) node.textContent = value;
  node.hidden = !value;
}

function worldFieldValue(key) {
  const field = worldField(key);
  if (worldSwitches.includes(key)) return String(field.checked);
  if (worldHeapKeys.includes(key) && field.value !== '') return String(field.valueAsNumber * worldHeapUnit);
  return field.value;
}

function setWorldField(key, value) {
  const field = worldField(key);
  if (worldSwitches.includes(key)) field.checked = value === 'true';
  else if (worldHeapKeys.includes(key) && value !== '') field.value = Number(value) / worldHeapUnit;
  else field.value = value;
}

function changedWorldKeys() {
  return Object.keys(worldDraft.base).filter(key => worldFieldValue(key) !== worldDraft.base[key]);
}

function hasGenericProperties() {
  return typeof profile !== 'undefined' && ['java','bedrock'].includes(profile?.edition) && profile.capabilities?.properties === true;
}
function hasWorldDraft() { return changedWorldKeys().length > 0 || byId('propertyPanel')?.dataset?.dirty === 'true'; }

function beforeDraftUnload(event) { event.preventDefault(); event.returnValue = ''; }

function syncUnloadGuard() {
  if (document.querySelector('[data-dirty="true"]')) window.addEventListener('beforeunload', beforeDraftUnload);
  else window.removeEventListener('beforeunload', beforeDraftUnload);
}

function worldSource(world) {
  const data = {};
  if (hasCapability('rules') && world.rules) {
    data.ruleMode = world.rules.mode;
    data.ruleDifficulty = world.rules.difficulty;
    for (const key of worldSwitches) if (typeof world.rules[key] === 'boolean') data[key] = String(world.rules[key]);
  }
  if (hasCapability('startup')) {
    if (!hasGenericProperties() && world.view && world.simulation) {
      data.viewDistance = String(world.view);
      data.simulationDistance = String(world.simulation);
    }
    if (world.heap) {
      data.heapInitial = String(world.heap.initialMiB);
      data.heapMax = String(world.heap.maxMiB);
    }
  }
  return data;
}

function syncWorldDraft(world, discard = false) {
  const source = worldSource(world), dirty = changedWorldKeys();
  worldDraft.latest = source;
  if (!discard && worldDraft.name !== world.name && dirty.length) return;
  if (discard || worldDraft.name !== world.name) {
    worldDraft.base = {};
    dirty.length = 0;
  }
  worldDraft.name = world.name;
  for (const [key, value] of Object.entries(source)) {
    if (!dirty.includes(key) && worldFieldValue(key) !== value) setWorldField(key, value);
    worldDraft.base[key] = value;
  }
  for (const key of Object.keys(worldDraft.base)) {
    if (!Object.hasOwn(source, key) && !dirty.includes(key)) delete worldDraft.base[key];
  }
}

function gameEditHint(game) {
  if (!connected) return '面板连接中断，正在重试。';
  if (!game.online && !game.processActive) return '开服后可使用。';
  if (!managed(game)) return '请在原控制台停服，再从面板开服。';
  if (!game.online) return '等待服务端完成开服。';
  return '';
}

function validateWorldHeap() {
  const {heap, hostMiB} = panelData.world;
  const initial = Number(worldFieldValue('heapInitial'));
  let message = '';
  for (const key of worldHeapKeys) {
    const field = worldField(key), value = field.valueAsNumber * worldHeapUnit;
    let error = '';
    if (heap && !byId('heapFields').hidden) {
      if (!Number.isInteger(value) || value < 1) error = '内存须能换算为正整数 MiB。';
      else if (value > hostMiB) error = '内存不能超过本机的 ' + hostMiB.toLocaleString('zh-CN') + ' MiB。';
      else if (key === 'heapMax' && initial > value) error = '最大堆内存不能小于初始堆内存。';
    }
    field.setCustomValidity(error);
    field.setAttribute('aria-invalid', String(Boolean(error)));
    if (!message) message = error;
  }
  worldMessage('heapError', message);
  return !message;
}

function paintWorldDraft() {
  if (!panelData) return;
  const {world, game} = panelData, changed = changedWorldKeys();
  const dirty = changed.length > 0, stale = worldDraft.name !== world.name;
  const needsRules = changed.some(key => worldRuleKeys.includes(key));
  const needsStartup = changed.some(key => !worldRuleKeys.includes(key));
  const validHeap = validateWorldHeap();
  const unavailable = changed.some(key => !Object.hasOwn(worldDraft.latest,key)) ||
    needsRules && byId('rules').hidden || needsStartup && byId('distances').hidden;
  const save = byId('saveWorld');
  worldForm.dataset.dirty = String(dirty);
  byId('worldSaveBar').hidden = !dirty && !save.hasAttribute('aria-busy');
  const hint = stale ? '存档已切换，放弃旧草稿后可继续。' : unavailable || !connected ? '有未保存的修改，等待服务端设置就绪。' :
    needsStartup && !world.beforeFirstStart ? '有未保存的修改，保存后将' + (game.processActive ? '重启。' : '开服。') : '有未保存的修改';
  setText('worldDraftStatus',dirty ? hint : '');
  byId('discardWorld').disabled = Boolean(pendingWorld);
  save.disabled = !dirty || stale || unavailable || !connected || Boolean(pendingWorld || world.busy) ||
    needsStartup && (!validHeap || !hasGenericProperties() && (!byId('viewDistance').validity.valid || !byId('simulationDistance').validity.valid));
  syncUnloadGuard();
}

function worldFieldset(id, hintId, hint, busy) {
  const fields = byId(id);
  fields.hidden = Boolean(hint);
  fields.disabled = Boolean(hint || busy);
  worldMessage(hintId, hint);
}

function drawWorldPage({world, game, chunky}) {
  const liveHint = gameEditHint(game), busy = pendingWorld || world.busy;
  worldForm.hidden = !connected || !hasCapability('rules') && !hasCapability('startup');
  byId('worldChunky').hidden = byId('worldDanger').hidden = !connected;
  syncWorldDraft(world);
  const stale = worldDraft.name !== world.name;
  setText('worldInfo', world.name || '—');
  setPath('boundGameDir', world.directory);
  const ruleHint = liveHint || (!world.rules ? '等待规则桥同步当前存档。' : '');
  worldFieldset('rules','ruleStatus',ruleHint,busy || stale);
  for (const row of worldForm.querySelectorAll('[data-world-rule]')) {
    const available = typeof world.rules?.[row.dataset.worldRule] === 'boolean';
    row.hidden = !available;
    row.querySelector('input').disabled = !available;
  }
  const canStartOffline = !game.processActive && world.heap && connected;
  const startupHint = canStartOffline ? '' : liveHint;
  const heapHint = !connected ? liveHint : !world.heap ? world.heapIssue || '等待读取启动内存。' : startupHint;
  worldFieldset('heapFields','heapStatus',heapHint,busy || stale);
  worldFieldset('distances','distanceStatus',startupHint,busy || stale);
  byId('worldDistanceCard').hidden = hasGenericProperties();
  if (hasGenericProperties()) byId('distances').disabled = true;
  paintPropertyPanel();
  worldMessage('heapHint', world.hostMiB > 0 ? '本机 ' + (world.hostMiB / 1024).toLocaleString('zh-CN', {maximumFractionDigits:2}) + ' GiB' : '');
  const newWorld = byId('newWorld');
  newWorld.hidden = Boolean(liveHint) || !hasCapability('worlds');
  newWorld.disabled = Boolean(liveHint || busy);
  setText('newWorldHint', liveHint || '断开在线玩家并归档当前存档。');
  drawChunky(chunky, world, liveHint);
  paintWorldDraft();
}

function startupRequest(world, game) {
  const body = {action:'save-distances',current:world.name};
  if (!hasGenericProperties() && world.view && world.simulation) {
    body.view = byId('viewDistance').valueAsNumber;
    body.simulation = byId('simulationDistance').valueAsNumber;
  }
  if (world.beforeFirstStart) body.beforeFirstStart = true;
  if (world.heap) Object.assign(body, {action:'save-startup',fromOffline:!game.processActive,heap:{
    initialMiB:Number(worldFieldValue('heapInitial')), maxMiB:Number(worldFieldValue('heapMax'))
  }});
  return body;
}

function worldSavePlan() {
  const {world, game} = panelData, changed = changedWorldKeys();
  let rules, startup;
  if (changed.some(key => worldRuleKeys.includes(key)) && world.rules) {
    const values = {mode:worldFieldValue('ruleMode'),difficulty:worldFieldValue('ruleDifficulty')};
    for (const key of worldSwitches) if (typeof world.rules[key] === 'boolean') values[key] = worldField(key).checked;
    rules = {action:'save-rules',current:world.name,previous:{...world.rules},rules:values};
  }
  if (changed.some(key => !worldRuleKeys.includes(key))) startup = startupRequest(world, game);
  return {rules,startup};
}

function startupSnapshot({world,game}) {
  return JSON.stringify([world.name,world.view,world.simulation,world.heap?.initialMiB,world.heap?.maxMiB,world.beforeFirstStart,game.online,game.processActive,managed(game)]);
}

async function applyWorldPlan({rules, startup}, snapshot) {
  if (!rules) return postAction(startup);
  const saved = await postAction(rules);
  if (panelData.world.name === rules.current) {
    panelData.world.rules = {...panelData.world.rules, ...rules.rules};
    syncWorldDraft(panelData.world);
  }
  if (!startup) return saved;
  try {
    // 规则落盘可能耗时数十秒，重启前须再次核对实例、存档和开服状态。
    const response = await panelRequest('/api/state?access=0');
    if (!response.ok) throw Error('未能核对当前开服状态');
    const now = await response.json();
    if (now.world.busy || startupSnapshot(now) !== snapshot) throw Error('存档、启动设置或开服状态已变化');
    const result = await postAction(startup);
    return {message:saved.message + '。' + result.message};
  } catch (error) {
    refreshState();
    throw Error('游戏规则已保存，启动设置未完成。' + error.message);
  }
}

worldForm.addEventListener('input', paintWorldDraft);
worldForm.addEventListener('change', paintWorldDraft);
byId('discardWorld').onclick = () => { syncWorldDraft(panelData.world, true); drawWorldPage(panelData); };
byId('heapUnit').onchange = () => {
  const values = worldHeapKeys.map(worldFieldValue);
  worldHeapUnit = byId('heapUnit').value === 'MiB' ? 1 : 1024;
  worldHeapKeys.forEach((key, i) => {
    setWorldField(key, values[i]);
    worldField(key).step = worldHeapUnit === 1 ? '1' : 'any';
    worldField(key).min = worldHeapUnit === 1 ? '1' : '0';
  });
  paintWorldDraft();
};
worldForm.onsubmit = async event => {
  event.preventDefault();
  const save = byId('saveWorld');
  if (save.disabled || !worldForm.reportValidity()) return;
  const plan = worldSavePlan(), snapshot = startupSnapshot(panelData);
  if (plan.startup && !plan.startup.beforeFirstStart) {
    const {current, view, simulation, heap} = plan.startup;
    const offline = !panelData.game.processActive, verb = offline ? '保存并开服' : '保存并重启';
    const settings = [];
    if (view != null) settings.push('视距 ' + view + '、模拟距离 ' + simulation);
    if (heap) settings.push('堆内存 ' + heap.initialMiB / 1024 + '–' + heap.maxMiB / 1024 + ' GiB');
    const message = current + ' 将使用' + settings.join('，') + '。' +
      (plan.rules ? '先保存游戏规则，再应用启动设置。' : '') + (offline ? '保存后将开服。' : '在线玩家会断开连接。');
    if (!await confirmAction(verb + '？', message, verb, {danger:!offline})) return;
  }
  if (save.disabled || startupSnapshot(panelData) !== snapshot || JSON.stringify(plan) !== JSON.stringify(worldSavePlan())) {
    notice('当前设置已变化，请核对后重新保存。', true);
    return;
  }
  await submitWorld(plan.rules || plan.startup, save, byId('worldDraftStatus'), () => applyWorldPlan(plan,snapshot));
};

byId('newWorld').onclick = async event => {
  const button = event.currentTarget, current = panelData.world.name;
  if (button.disabled || !current) return;
  const message = '在线玩家会断开。新档首次保存后，当前存档及角色进度将移入系统废纸篓或服务端的 .mc-panel/retired-worlds/。';
  if (await confirmAction('替换当前存档并开启新档？', message, '替换并开启新档', {danger:true,match:current})) {
    await submitWorld({action:'new-world',current}, button);
  }
};

const chunkyPhases = {waiting:'等待空服',running:'正在预生成',pausing:'正在暂停',paused:'已暂停，进度已保留',
  done:'预生成完成',cancelled:'预生成已取消',error:'预生成已停止'};
function drawChunky(state, world, liveHint) {
  const form = byId('chunkyForm'), job = state?.job;
  const active = job && ['waiting','running','pausing','paused'].includes(job.phase);
  const ready = !liveHint && state?.ready === true && hasCapability('chunky');
  const busy = pendingWorld || world.busy;
  form.dataset.session = ready ? state.session : '';
  form.dataset.job = job?.id || '';
  form.dataset.world = world.name;
  form.hidden = !ready || Boolean(active);
  byId('chunkyFields').disabled = !ready || Boolean(active || busy);
  byId('chunkyJob').hidden = !ready || !active;
  byId('cancelChunky').disabled = !ready || !active || Boolean(busy);
  if (ready && active && form.dataset.displayed !== job.id) {
    byId('chunkyX').value = job.x;
    byId('chunkyZ').value = job.z;
    byId('chunkyRadius').value = job.radius;
    form.dataset.displayed = job.id;
  } else if (!active) delete form.dataset.displayed;
  const progress = byId('chunkyProgress');
  progress.hidden = !active || !Number.isFinite(state?.percent);
  if (!progress.hidden) progress.value = state.percent;
  let message = liveHint || state?.message || '正在读取 Chunky 状态……';
  if (ready && job) {
    message = (chunkyPhases[job.phase] || '正在读取任务') + ' · 中心 (' + job.x + ', ' + job.z + ') · 半径 ' + job.radius + ' 方块';
    if (!progress.hidden) message += ' · ' + metricNumber(state.percent) + '%';
    if (['waiting','paused'].includes(job.phase) && state.remaining > 0) message += ' · ' + state.remaining + ' 秒后开始';
    if (active && state.backup) message += ' · 等待备份完成';
    if (job.detail) message += ' · ' + job.detail;
  }
  worldMessage('chunkyStatus', ready && !job ? '' : message);
}
async function sendChunky(action, button) {
  const form = byId('chunkyForm');
  if (!connected || pendingWorld || !form.dataset.session || button.matches(':disabled')) return;
  const body = {action,current:form.dataset.world,session:form.dataset.session};
  if (action === 'start-chunky') {
    Object.assign(body, {x:byId('chunkyX').valueAsNumber,z:byId('chunkyZ').valueAsNumber,radius:byId('chunkyRadius').valueAsNumber});
    if (Math.max(Math.abs(body.x), Math.abs(body.z)) + body.radius > 29999984) {
      notice('中心和半径超出主世界边界。', true);
      return;
    }
  } else {
    body.id = form.dataset.job;
    if (!await confirmAction('取消预生成？', '已经生成的区块会保留。', '取消预生成')) return;
  }
  await submitWorld(body, button, byId('chunkyStatus'));
}
byId('chunkyForm').onsubmit = event => { event.preventDefault(); void sendChunky('start-chunky', byId('startChunky')); };
byId('cancelChunky').onclick = event => sendChunky('cancel-chunky', event.currentTarget);

const extensionLabels = {connected:'已连接',missing:'未安装',waiting:'待同步',offline:'待开服',unsupported:'不适用',unknown:'待检测',fault:'未就绪'};
function drawExtensions(data) {
  const modPlatform = (!profile || profile.edition === 'java') && addonKindsFor(data.identity?.platform).includes('mods');
  const states = data.extensions;
  const caps = profile?.capabilities || {};
  const live = {network:Boolean(data.game.network),rules:Boolean(data.world.rules),ranks:data.ranks?.ready,chunky:data.chunky?.ready};
  let applicable = false;
  for (const row of byId('extensionList').querySelectorAll('[data-extension]')) {
    const key = row.dataset.extension, flag = key === 'network' ? (caps.playerNetwork ?? caps.rules) : caps[key];
    row.hidden = !modPlatform || states?.[key] === 'unsupported';
    if (row.hidden) continue;
    applicable = true;
    const fallback = live[key] ? 'connected' : flag === false ? 'missing' : flag === true && !data.game.online ? 'offline' : 'unknown';
    const state = connected ? states?.[key] || fallback : 'unknown';
    const badge = row.querySelector('.extension-state');
    badge.dataset.state = state;
    const label = extensionLabels[state] || extensionLabels.unknown;
    if (badge.textContent !== label) badge.textContent = label;
  }
  byId('extensionsSection').hidden = !applicable;
  if (!applicable) return;
  const hint = !connected ? '等待面板重连。' : !states ? '尚未收到完整扩展状态。' :
    Object.values(states).includes('offline') ? '开服后检测连接。' :
    Object.values(states).includes('waiting') ? '等待游戏侧桥接同步。' : '';
  worldMessage('extensionStatus',hint);
}

function paintWorldViews() {
  const view = byId('workspace').dataset.view;
  if (!panelData) {
    if (byId('connectionIssue')?.hidden !== false) return;
    if (view === 'backups') worldMessage('backupPlanStatus','面板连接中断，正在重试。');
    if (view === 'settings') worldMessage('extensionStatus','面板连接中断，正在重试。');
    return;
  }
  if (view === 'world') drawWorldPage(panelData);
  if (view === 'backups') drawBackupsPage(panelData);
  if (view === 'schedules') drawMaintenancePlan(panelData);
  if (view === 'settings') drawExtensions(panelData);
}
