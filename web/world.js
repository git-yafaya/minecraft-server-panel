'use strict';

// 世界设置只有一份草稿：规则、属性和启动参数按生效时机分组，数据刷新时保留正在编辑的字段。
const worldForm = byId('worldForm');
const worldSwitches = ['allowFlight','keepInventory','doFireTick','mobGriefing','protectExplosionBlocks'];
const worldHeapKeys = ['heapInitial','heapMax'];
const worldStatic = {
  ruleMode:{rule:'mode', prop:'gamemode', label:'默认游戏模式'},
  ruleDifficulty:{rule:'difficulty', prop:'difficulty', label:'难度'},
  allowFlight:{rule:'allowFlight', prop:'allow-flight', label:'允许持续悬空'},
  keepInventory:{rule:'keepInventory', label:'死亡不掉落'},
  doFireTick:{rule:'doFireTick', label:'火焰自然蔓延'},
  mobGriefing:{rule:'mobGriefing', label:'生物改动地形'},
  protectExplosionBlocks:{rule:'protectExplosionBlocks', label:'爆炸不破坏方块'},
  heapMax:{heap:'maxMiB', label:'最大内存'},
  heapInitial:{heap:'initialMiB', label:'初始内存'},
  viewDistance:{prop:'view-distance', legacy:'view', label:'视距'},
  simulationDistance:{prop:'simulation-distance', legacy:'simulation', label:'模拟距离'}
};
const worldDraft = {name:null, base:{}, source:{}};
let worldHeapUnit = 1024, worldRestartPending = null, worldChoicesEdition, savingWorld = false;
const worldField = key => worldForm.elements.namedItem(key);

function worldMessage(id, value) {
  const node = byId(id);
  if (node.textContent !== value) node.textContent = value;
  node.hidden = !value;
}

function hasGenericProperties() {
  return typeof profile !== 'undefined' && ['java','bedrock'].includes(profile?.edition) && profile.capabilities?.properties === true;
}
function simulationProperty() { return profile?.edition === 'bedrock' ? 'tick-distance' : 'simulation-distance'; }
function staticProperty(key) { return key === 'simulationDistance' ? simulationProperty() : worldStatic[key].prop; }

function beforeDraftUnload(event) { event.preventDefault(); event.returnValue = ''; }
function syncUnloadGuard() {
  if (document.querySelector('[data-dirty="true"]')) window.addEventListener('beforeunload', beforeDraftUnload);
  else window.removeEventListener('beforeunload', beforeDraftUnload);
}

function worldFieldValue(key) {
  const field = worldField(key);
  if (worldSwitches.includes(key)) return String(field.checked);
  if (worldHeapKeys.includes(key) && field.value !== '') return String(Math.round(field.valueAsNumber * worldHeapUnit));
  return field.value;
}
function setWorldField(key, value) {
  const field = worldField(key);
  if (worldSwitches.includes(key)) field.checked = value === 'true';
  else if (worldHeapKeys.includes(key) && value !== '') field.value = Number(value) / worldHeapUnit;
  else {
    if (field.options && value !== '' && !field.options.some(option => option.value === value)) field.append(new Option(value,value));
    field.value = value;
  }
}

// 运行中且规则桥接已同步时，规则走游戏指令立即生效；否则写入属性，下次开服生效。
function liveRules(world, game) {
  return Boolean(connected && game?.online && managed(game) && hasCapability('rules') && world.rules);
}
function worldSource(world, game = panelData?.game) {
  const values = {}, source = {};
  const live = liveRules(world, game), props = hasGenericProperties() ? propertyData?.values : null;
  for (const [key, spec] of Object.entries(worldStatic)) {
    const prop = spec.prop && staticProperty(key);
    let value;
    if (spec.rule && live && world.rules[spec.rule] !== undefined) { source[key] = 'rule'; value = world.rules[spec.rule]; }
    else if (prop && props && Object.hasOwn(props, prop)) { source[key] = 'property'; value = props[prop]; }
    else if (spec.heap && hasCapability('startup') && world.heap) { source[key] = 'heap'; value = world.heap[spec.heap]; }
    else if (spec.legacy && hasCapability('startup') && !hasGenericProperties() && world.view && world.simulation) { source[key] = 'legacy'; value = world[spec.legacy]; }
    else continue;
    values[key] = String(value);
  }
  return {values, source};
}

function changedWorldKeys() {
  return Object.keys(worldDraft.base).filter(key => worldFieldValue(key) !== worldDraft.base[key]);
}
function hasWorldDraft() {
  return changedWorldKeys().length > 0 || (typeof propertyChanges === 'function' && Object.keys(propertyChanges()).length > 0);
}

function syncWorldDraft(world, discard = false) {
  const {values, source} = worldSource(world), dirty = discard ? [] : changedWorldKeys();
  if (!discard && worldDraft.name !== null && worldDraft.name !== world.name && dirty.length) return;
  if (discard || worldDraft.name !== world.name) {
    worldDraft.base = {};
    dirty.length = 0;
  }
  worldDraft.name = world.name;
  worldDraft.source = source;
  for (const [key, value] of Object.entries(values)) {
    if (!dirty.includes(key) && worldFieldValue(key) !== value) setWorldField(key, value);
    worldDraft.base[key] = value;
  }
  for (const key of Object.keys(worldDraft.base)) {
    if (!Object.hasOwn(values, key) && !dirty.includes(key)) delete worldDraft.base[key];
  }
}

// 备份、定时任务等页面也用这句话说明为什么暂时不能操作。
function gameEditHint(game) {
  if (!connected) return '面板连接中断，正在重试。';
  if (!game.online && !game.processActive) return '开服后可使用。';
  if (!managed(game)) return '请在原控制台停服，再从面板开服。';
  if (!game.online) return '等待服务端完成开服。';
  return '';
}

function formatMiB(value) {
  const mib = Number(value);
  if (!Number.isFinite(mib)) return '—';
  return mib % 1024 === 0 || mib >= 10240 ? (mib / 1024).toLocaleString('zh-CN',{maximumFractionDigits:2}) + ' GiB' : mib + ' MiB';
}
function describeWorldValue(field, value) {
  if (field?.type === 'checkbox') return value === 'true' ? '开' : '关';
  if (field?.options) return field.options.find(option => option.value === value)?.textContent || value;
  const text = String(value);
  return text === '' ? '空' : Array.from(text).length > 24 ? Array.from(text).slice(0,24).join('') + '…' : text;
}
// 草稿里每一项改了什么、什么时候生效。
function worldChanges() {
  const {game} = panelData, list = [];
  for (const key of changedWorldKeys()) {
    const source = worldDraft.source[key], spec = worldStatic[key];
    const heap = worldHeapKeys.includes(key);
    list.push({key, label:spec.label, source,
      from:heap ? formatMiB(worldDraft.base[key]) : describeWorldValue(worldField(key), worldDraft.base[key]),
      to:heap ? formatMiB(worldFieldValue(key)) : describeWorldValue(worldField(key), worldFieldValue(key)),
      timing:source === 'rule' ? 'now' : game.processActive ? 'restart' : 'next'});
  }
  for (const [key, value] of Object.entries(propertyChanges())) {
    const field = propertyControls.get(key);
    list.push({key, label:field.getAttribute('aria-label') || key, source:'property',
      from:field.type === 'password' ? '原值' : describeWorldValue(field, field.dataset.base),
      to:field.type === 'password' ? (value ? '新值' : '空') : describeWorldValue(field, value),
      timing:game.processActive ? 'restart' : 'next'});
  }
  return list;
}

function validateWorldHeap() {
  const {heap, hostMiB} = panelData.world;
  const initial = Number(worldFieldValue('heapInitial'));
  let message = '';
  for (const key of worldHeapKeys) {
    const field = worldField(key), value = field.valueAsNumber * worldHeapUnit;
    let error = '';
    if (heap && worldDraft.source[key] === 'heap') {
      if (!Number.isInteger(Math.round(value * 1000) / 1000) || value < 1) error = '内存须能换算为正整数 MiB。';
      else if (hostMiB > 0 && value > hostMiB) error = '内存不能超过本机的 ' + formatMiB(hostMiB) + '。';
      else if (key === 'heapMax' && initial > value) error = '最大内存不能小于初始内存。';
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
  const {world, game} = panelData, changes = worldChanges();
  const dirty = changes.length > 0, stale = worldDraft.name !== world.name;
  const restartCount = changes.filter(change => change.timing === 'restart').length;
  const validHeap = validateWorldHeap();
  const unavailable = changes.some(change => change.source !== 'property' && !worldDraft.source[change.key]);
  const save = byId('saveWorld'), restart = byId('saveRestartWorld');
  worldForm.dataset.dirty = String(dirty);
  byId('worldSaveBar').hidden = !dirty && !savingWorld;
  const status = stale ? '存档已切换，请先放弃之前的修改。' : unavailable || !connected ? changes.length + ' 项修改，等待服务端设置就绪' :
    game.processActive ? (restartCount ? changes.length + ' 项修改，其中 ' + restartCount + ' 项重启后生效' : changes.length + ' 项修改，保存后立即生效') :
    changes.length + ' 项修改，下次开服生效';
  if (!savingWorld) setText('worldDraftStatus', dirty ? status : '');
  const blocked = !dirty || stale || unavailable || !connected || savingWorld || Boolean(pendingWorld || world.busy) || !validHeap;
  save.disabled = blocked;
  restart.hidden = !(game.processActive && restartCount > 0);
  restart.disabled = blocked || !game.online || !managed(game);
  restart.title = game.processActive && !managed(game) ? '服务端不是由面板启动的，请在原控制台重启' : '';
  byId('discardWorld').disabled = savingWorld || Boolean(pendingWorld);
  syncUnloadGuard();
}

function fillRuleChoices() {
  const edition = profile?.edition === 'bedrock' ? 'bedrock' : 'java';
  if (worldChoicesEdition === edition) return;
  worldChoicesEdition = edition;
  const spec = propertySpecFor(edition);
  for (const [id, key] of [['ruleMode','gamemode'],['ruleDifficulty','difficulty']]) {
    const field = byId(id), value = field.value;
    field.replaceChildren(...Object.entries(spec.get(key)[1]).map(([val, name]) => new Option(name, val)));
    if (value) setWorldField(id, value);
  }
  const bedrock = edition === 'bedrock';
  Object.assign(byId('viewDistance'), {min:bedrock ? '5' : '3', max:bedrock ? '96' : '32'});
  Object.assign(byId('simulationDistance'), {min:bedrock ? '4' : '3', max:bedrock ? '12' : '32'});
}

function ruleStatus(world, game) {
  if (!hasCapability('rules') || liveRules(world, game)) return '';
  if (!connected) return '面板连接中断，正在重试。';
  if (!game.processActive) return '死亡不掉落等规则要开服后才能修改。';
  if (!managed(game)) return '服务端不是由面板启动的，死亡不掉落等规则暂时不能修改。';
  if (!game.online) return '等服务端开服完成后，就能修改死亡不掉落等规则。';
  return '正在等待游戏规则桥接同步……';
}

function drawWorldPage({world, game, chunky}) {
  refreshPropertiesIfStale();
  fillRuleChoices();
  syncWorldDraft(world);
  const stale = worldDraft.name !== world.name;
  const busy = !connected || stale || savingWorld || Boolean(pendingWorld || world.busy);
  const source = worldDraft.source, later = game.processActive ? '重启后生效' : '下次开服生效';
  setText('worldInfo', world.name || '—');

  const live = liveRules(world, game);
  byId('ruleModeRow').hidden = !source.ruleMode;
  byId('ruleDifficultyRow').hidden = !source.ruleDifficulty;
  let anyRule = Boolean(source.ruleMode || source.ruleDifficulty);
  for (const row of worldForm.querySelectorAll('[data-world-rule]')) {
    row.hidden = !source[row.dataset.worldRule];
    anyRule ||= !row.hidden;
  }
  const rulesNote = ruleStatus(world, game) || (!anyRule && hasGenericProperties() && !propertyData ? propertyError || '正在读取……' : '');
  worldMessage('ruleStatus', rulesNote);
  setText('rulesTiming', !anyRule ? '' : live ? '立即生效' : later);
  byId('worldRules').hidden = !anyRule && !rulesNote;
  byId('rules').disabled = busy;

  const props = hasGenericProperties();
  byId('propertyPanel').hidden = !props;
  worldMessage('propertyStatus', propertyError || (props && !propertyData ? '正在读取服务端属性……' : ''));
  setText('serverTiming', later);
  byId('propertyFields').disabled = busy || !propertyData;
  for (const field of byId('worldAdvanced').querySelectorAll('input,textarea,mc-select,button')) field.disabled = busy || !propertyData;
  if (!props) byId('worldAdvanced').hidden = true;

  const heap = Boolean(source.heapMax), distances = Boolean(source.viewDistance);
  byId('heapRow').hidden = !heap;
  worldMessage('heapHint', heap && world.hostMiB > 0 ? '本机共有 ' + formatMiB(world.hostMiB) + ' 内存。一般给服务端分配一半左右，初始内存可以和最大内存相同。' : '');
  byId('distanceRow').hidden = byId('distanceHint').hidden = !distances;
  byId('simulationDistanceRow').hidden = !source.simulationDistance;
  const heapNote = hasCapability('startup') && !world.heap ? world.heapIssue || '正在读取启动内存……' : '';
  worldMessage('heapStatus', heapNote);
  setText('perfTiming', heap || distances ? later : '');
  byId('worldHeap').hidden = !heap && !distances && !heapNote;
  byId('heapFields').disabled = busy;

  if (worldRestartPending && (!game.processActive || game.startedAt !== worldRestartPending.startedAt)) worldRestartPending = null;
  const note = worldRestartPending ? worldRestartPending.count + ' 项设置已保存，重启服务端后生效。' : '';
  byId('worldNote').hidden = !note;
  setText('worldNoteText', note);
  byId('worldNoteAction').hidden = !note || !managed(game) || !game.online;

  const newWorld = byId('newWorld'), unmanaged = game.processActive && !managed(game);
  newWorld.disabled = busy || !hasCapability('worlds') || unmanaged || game.processActive && !game.online;
  setText('newWorldHint', !connected ? '面板连接中断，正在重试。' : unmanaged ? '服务端不是由面板启动的，请在原控制台停服后再操作。' :
    game.processActive && !game.online ? '等服务端开服完成后再操作。' : '换一个全新的世界，当前存档会移到废纸篓。');
  drawChunky(chunky, world, gameEditHint(game));
  paintWorldDraft();
}

// 「保存」只写入设置；「保存并重启」在需要重启的设置写入后立即重启。
function worldSavePlan(restart = false) {
  const {world, game} = panelData, changed = changedWorldKeys(), source = worldDraft.source;
  const plan = {}, properties = {...propertyChanges()};
  for (const key of changed) if (source[key] === 'property') properties[staticProperty(key)] = worldFieldValue(key);
  if (Object.keys(properties).length) plan.properties = properties;
  if (changed.some(key => source[key] === 'rule') && world.rules) {
    const values = {mode:world.rules.mode, difficulty:world.rules.difficulty};
    for (const [key, spec] of Object.entries(worldStatic)) {
      if (!spec.rule || source[key] !== 'rule') continue;
      values[spec.rule] = worldSwitches.includes(key) ? worldField(key).checked : worldFieldValue(key);
    }
    plan.rules = {action:'save-rules', current:world.name, previous:{...world.rules}, rules:values};
  }
  const heap = changed.some(key => source[key] === 'heap'), legacy = changed.some(key => source[key] === 'legacy');
  const restartNow = restart && game.processActive;
  if (heap || legacy) {
    const body = {action:heap ? 'save-startup' : 'save-distances', current:world.name};
    if (source.viewDistance === 'legacy' && source.simulationDistance === 'legacy') {
      body.view = Number(worldFieldValue('viewDistance'));
      body.simulation = Number(worldFieldValue('simulationDistance'));
    }
    if (heap) body.heap = {initialMiB:Number(worldFieldValue('heapInitial')), maxMiB:Number(worldFieldValue('heapMax'))};
    if (heap && world.beforeFirstStart) {
      body.beforeFirstStart = true;
      delete body.view; delete body.simulation;
    } else if (restartNow) body.fromOffline = false;
    else body.saveOnly = true;
    plan.startup = body;
  }
  if (restartNow && (!plan.startup || plan.startup.saveOnly || plan.startup.beforeFirstStart)) plan.restart = {action:'restart-server', current:world.name};
  return plan;
}

function startupSnapshot({world,game}) {
  return JSON.stringify([world.name,world.view,world.simulation,world.heap?.initialMiB,world.heap?.maxMiB,world.beforeFirstStart,game.online,game.processActive,managed(game)]);
}

async function applyWorldPlan(plan, snapshot) {
  const done = [];
  const finish = () => { if (panelData) syncWorldDraft(panelData.world); };
  try {
    if (plan.properties) {
      await saveProperties(plan.properties);
      done.push('服务端属性');
      finish();
    }
    if (plan.rules) {
      await postAction(plan.rules);
      if (panelData.world.name === plan.rules.current) panelData.world.rules = {...panelData.world.rules, ...plan.rules.rules};
      done.push('游戏规则');
      finish();
      propertyNextRead = 0;
    }
    if (plan.startup && (plan.startup.saveOnly || plan.startup.beforeFirstStart)) {
      await postAction(plan.startup);
      done.push('启动设置');
    }
    const restart = plan.startup && !plan.startup.saveOnly && !plan.startup.beforeFirstStart ? plan.startup : plan.restart;
    if (restart) {
      if (done.length) {
        // 前面的步骤可能耗时数十秒，重启前须再次核对存档和开服状态。
        const response = await panelRequest('/api/state?access=0');
        if (!response.ok) throw Error('未能核对当前开服状态');
        const now = await response.json();
        if (now.world.busy || startupSnapshot(now) !== snapshot) throw Error('存档或开服状态已变化，没有重启');
      }
      const result = await postAction(restart);
      return {message:(done.length ? done.join('、') + '已保存。' : '') + result.message};
    }
    return {message:'设置已保存' + (plan.startup?.beforeFirstStart ? '，首次开服时生效' : '')};
  } catch (error) {
    refreshState();
    throw Error((done.length ? done.join('、') + '已保存，' : '') + error.message);
  } finally { finish(); }
}

async function saveWorld(restart) {
  const button = byId(restart ? 'saveRestartWorld' : 'saveWorld');
  if (button.disabled || !worldForm.reportValidity()) return;
  const changes = worldChanges(), {game} = panelData;
  const restartCount = changes.filter(change => change.timing === 'restart').length;
  if (restart && !await confirmAction('保存并重启服务端？', '在线玩家会断开连接，重启通常需要一两分钟。', '保存并重启',
      {danger:true, items:changes.map(change => change.label + '：' + change.from + ' → ' + change.to)})) return;
  const plan = worldSavePlan(restart), snapshot = startupSnapshot(panelData);
  if (button.disabled) return;
  savingWorld = true;
  setText('worldDraftStatus', '正在保存……');
  paintWorldDraft();
  const startedAt = game.startedAt;
  let ok = false;
  try {
    ok = await submitWorld({current:panelData.world.name}, button, byId('worldDraftStatus'), () => applyWorldPlan(plan, snapshot));
  } finally {
    savingWorld = false;
    if (ok && !restart && game.processActive && restartCount) worldRestartPending = {startedAt, count:restartCount};
    if (panelData) drawWorldPage(panelData);
  }
}

worldForm.addEventListener('input', paintWorldDraft);
worldForm.addEventListener('change', paintWorldDraft);
worldForm.onsubmit = event => { event.preventDefault(); void saveWorld(false); };
byId('saveRestartWorld').onclick = () => saveWorld(true);
byId('discardWorld').onclick = () => {
  if (propertyData) installPropertyData(propertyData);
  syncWorldDraft(panelData.world, true);
  drawWorldPage(panelData);
};
byId('worldNoteAction').onclick = () => byId('powerActions').querySelector('[data-power="restart-server"]')?.click();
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

// 开启新档：说清楚后果，可指定种子，输入存档名才能确认。
const newWorldDialog = byId('newWorldDialog');
byId('newWorld').onclick = () => {
  const {world, game} = panelData, button = byId('newWorld');
  if (button.disabled || !world.name) return;
  byId('newWorldConsequences').replaceChildren(...[
    '当前存档「' + world.name + '」会移到系统废纸篓，或服务端目录的 .mc-panel/retired-worlds/，所有玩家的背包和进度也一起移走。',
    game.processActive ? '在线玩家会断开连接，服务端会用新世界重新开服。' : '面板会开服生成新世界，生成后服务端保持运行。',
    '新世界默认开启死亡不掉落，之后可以在游戏规则里关闭。'
  ].map(text => make('li', text)));
  byId('newWorldSeed').value = '';
  byId('newWorldMatch').value = '';
  setText('newWorldMatchLabel', '输入存档名 ' + world.name + ' 以确认');
  byId('newWorldMatch').dataset.match = world.name;
  byId('newWorldAccept').disabled = true;
  newWorldDialog.showModal();
  byId('newWorldSeed').focus();
};
globalThis.addEventListener?.('hashchange', () => { if (newWorldDialog.open) newWorldDialog.close(); });
byId('newWorldMatch').oninput = event => { byId('newWorldAccept').disabled = event.target.value !== event.target.dataset.match; };
byId('newWorldCancel').onclick = () => newWorldDialog.close();
byId('newWorldForm').onsubmit = async event => {
  event.preventDefault();
  const current = byId('newWorldMatch').dataset.match, seed = byId('newWorldSeed').value.trim();
  if (byId('newWorldMatch').value !== current || current !== panelData?.world.name) return;
  newWorldDialog.close();
  await submitWorld(seed ? {action:'new-world', current, seed} : {action:'new-world', current}, byId('newWorld'));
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
  const radius = byId('chunkyRadius').valueAsNumber;
  setText('chunkyEstimate', radius > 0 ? '约 ' + Math.ceil(Math.PI * radius * radius / 256).toLocaleString('zh-CN') + ' 个区块' : '');
  const progress = byId('chunkyProgress');
  progress.hidden = !active || !Number.isFinite(state?.percent);
  if (!progress.hidden) progress.value = state.percent;
  let message = liveHint ? (liveHint === '开服后可使用。' ? '开服后才能预生成。' : liveHint) : state?.message || '正在读取预生成状态……';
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
byId('chunkyRadius').addEventListener('input', () => { if (panelData) drawChunky(panelData.chunky, panelData.world, gameEditHint(panelData.game)); });
byId('cancelChunky').onclick = event => sendChunky('cancel-chunky', event.currentTarget);

const backupKinds = {manual:'手动备份',empty:'空服备份','before-restore':'恢复前备份'};
const backupTime = new Intl.DateTimeFormat('zh-CN', {year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',hour12:false});
const backupRows = new Map();
let backupListKey, backupWorldName, backupSnapshot;

function backupStamp(at) {
  const date = new Date(at);
  return Number.isFinite(at) && Number.isFinite(date.getTime()) ? backupTime.format(date) : '时间未知';
}

function backupSize(bytes) {
  if (!Number.isFinite(bytes) || bytes < 0) return '—';
  const units = ['B','KiB','MiB','GiB','TiB'];
  let i = 0;
  while (bytes >= 1024 && i < units.length - 1) { bytes /= 1024; i++; }
  return bytes.toLocaleString('zh-CN',{maximumFractionDigits:1}) + ' ' + units[i];
}

function showWorldAction(id, visible, busy) {
  const button = byId(id);
  button.hidden = !visible && !button.hasAttribute('aria-busy');
  button.disabled = !visible || Boolean(busy) || button.hasAttribute('aria-busy');
}

function drawRecoveryPoints(points) {
  const key = JSON.stringify(points);
  if (key === backupListKey) return;
  backupListKey = key;
  const list = byId('backupList'), keys = new Set(points.map(point => point.id));
  const focused = list.contains(document.activeElement) ? document.activeElement : null;
  for (const [id, row] of backupRows) {
    if (!keys.has(id)) { row.remove(); backupRows.delete(id); }
  }
  let next = list.firstElementChild;
  for (const point of points) {
    let row = backupRows.get(point.id);
    if (!row) {
      row = make('tr');
      row.append(make('td',undefined,'backup-time'),make('td'),make('td'),make('td'),make('td',undefined,'restore-cell'));
      const button = make('button','恢复','ghost');
      button.type = 'button';
      button.dataset.point = point.id;
      row.cells[4].append(button);
      backupRows.set(point.id,row);
    }
    const stamp = backupStamp(point.at);
    const world = [point.world,point.dimensions?.join('、')].filter(Boolean).join(' · ');
    [stamp,world,backupSize(point.bytes),backupKinds[point.reason] || '备份'].forEach((value, index) => {
      if (row.cells[index].textContent !== value) row.cells[index].textContent = value;
    });
    row.cells[4].firstElementChild.setAttribute('aria-label','恢复 ' + point.world + ' 的备份（' + stamp + '）');
    if (row === next) next = next.nextElementSibling;
    else list.insertBefore(row,next);
  }
  if (focused?.isConnected && focused !== document.activeElement) focused.focus({preventScroll:true});
}

function drawBackupsPage(data) {
  const {world, game, emptyBackup} = data;
  const supported = hasCapability('worlds'), busy = pendingWorld || world.busy;
  const liveHint = gameEditHint(game), canBackup = connected && supported && (!game.processActive || !liveHint);
  const phase = emptyBackup?.phase, queued = ['waiting','countdown','backing-up'].includes(phase);
  const canSchedule = connected && supported && hasCapability('players') && !liveHint;
  const planText = !connected ? liveHint : !supported ? profile?.worldReason || '此服务端未提供存档备份。' :
    phase && phase !== 'idle' ? emptyBackup.message : game.online && managed(game) ? '在线备份可能引起短暂卡顿' :
    game.processActive ? liveHint : '';
  setText('backupCurrent', world.name || '');
  worldMessage('backupPlanStatus', planText || '');
  showWorldAction('backupWorld',canBackup,busy);
  showWorldAction('scheduleBackup',canSchedule && Boolean(emptyBackup) && !queued,busy);
  showWorldAction('cancelBackup',connected && queued && phase !== 'backing-up',pendingWorld);
  byId('cancelBackup').dataset.ticket = emptyBackup?.id || '';

  if (backupWorldName !== world.name) { backupWorldName = world.name; backupSnapshot = undefined; }
  if (Object.hasOwn(data,'backups')) backupSnapshot = data.backups;
  const points = supported ? backupSnapshot?.points || [] : [];
  drawRecoveryPoints(points);
  const table = byId('backupTable'), restore = hasCapability('restore');
  table.hidden = !points.length;
  table.dataset.canRestore = String(restore);
  for (const button of table.querySelectorAll('button')) button.disabled = !restore || !canBackup || Boolean(busy);
  worldMessage('backupCount', points.length ? points.length + ' 份' : '');
  let hint = !connected ? '面板连接中断，正在重试。' : !supported ? '此服务端未提供备份记录。' :
    backupSnapshot === undefined ? '正在读取备份记录……' : !backupSnapshot ? '暂时无法读取备份记录。' :
    points.length ? '' : '暂无可用备份';
  if (supported && backupSnapshot?.damaged) hint += (hint && !hint.endsWith('。') ? '。' : '') + '有 ' + backupSnapshot.damaged + ' 份备份无法读取。';
  worldMessage('recoveryStatus',hint);
  worldMessage('restoreHint', supported && !restore ? '手动恢复前，请先停服，再解压备份包。' : '');
}

function drawMaintenancePlan({maintenance, world, game}) {
  const supported = hasCapability('worlds') && hasCapability('players');
  const waiting = ['waiting','countdown'].includes(maintenance?.phase), restarting = maintenance?.phase === 'restarting';
  const liveHint = gameEditHint(game);
  // 等待行出现后由它接管取消操作；任务表未载入时也能取消当前计划。
  const listed = waiting && byId('scheduleRows').dataset.maintenance === maintenance.id;
  byId('maintenanceCard').hidden = listed || (!supported && !waiting && !restarting);
  const hint = !connected ? liveHint : maintenance?.phase !== 'idle' ? maintenance?.message :
    liveHint || '连续空服 60 秒后重启一次，有人进服则重新计时。';
  worldMessage('maintenanceStatus',hint || '正在读取维护计划……');
  showWorldAction('planMaintenance',supported && !liveHint && Boolean(maintenance) && !waiting && !restarting,pendingWorld || world.busy);
  showWorldAction('cancelMaintenance',connected && waiting,pendingWorld);
  byId('cancelMaintenance').dataset.ticket = maintenance?.id || '';
}

const planActions = [
  ['scheduleBackup','schedule-empty-backup','安排空服备份？','最后一位玩家离开满 60 秒后，自动创建一次备份。','安排空服备份'],
  ['cancelBackup','cancel-empty-backup','取消空服备份？','本次等待中的备份计划将结束。','取消计划'],
  ['planMaintenance','schedule-empty-restart','安排空服重启？','连续空服 60 秒后，服务端会保存并重新载入当前存档。','安排空服重启'],
  ['cancelMaintenance','cancel-empty-restart','取消空服维护？','本次等待中的重启计划将结束。','取消计划']
];
for (const [id, action, title, message, accept] of planActions) {
  byId(id).onclick = async event => {
    const button = event.currentTarget, body = {action,current:panelData?.world.name,id:button.dataset.ticket};
    if (button.disabled || button.hidden || !body.current || !await confirmAction(title,message,accept)) return;
    if (body.id !== button.dataset.ticket || button.hidden) { notice('计划已变化，请重新确认。',true); return; }
    if (await submitWorld(body,button) && byId('workspace').dataset.view === 'schedules') window.updateScheduleView?.();
  };
}
byId('backupWorld').onclick = async event => {
  const button = event.currentTarget, current = panelData?.world.name;
  if (button.disabled || !current) return;
  const online = panelData.game.online;
  const message = '为 ' + current + ' 创建备份。' + (online ? '将先保存玩家和区块，游戏可能短暂卡顿。' : '备份期间保持停服。');
  if (!await confirmAction('立即备份当前存档？',message,'立即备份')) return;
  if (online !== panelData.game.online) { notice('开服状态已变化，请重新确认。',true); return; }
  await submitWorld({action:'backup-world',current},button,byId('recoveryStatus'));
};
byId('backupList').onclick = async event => {
  const button = event.target.closest('button[data-point]');
  if (!button || button.disabled || pendingWorld) return;
  const point = backupSnapshot?.points.find(item => item.id === button.dataset.point);
  if (!point) return;
  const current = panelData.world.name, wasOnline = panelData.game.online;
  const message = current + ' 将恢复到 ' + point.world + ' 的备份（' + backupStamp(point.at) + '）。' +
    (wasOnline ? '在线玩家会断开，恢复后自动开服。' : '恢复后保持停服。') + '当前进度会另存为恢复前备份。';
  if (!await confirmAction('恢复所选存档？',message,'确认恢复',{danger:true})) return;
  const latest = backupSnapshot?.points.find(item => item.id === point.id);
  if (wasOnline !== panelData.game.online || JSON.stringify(latest) !== JSON.stringify(point) || !hasCapability('restore')) {
    notice('备份或开服状态已变化，请重新确认。',true);
    return;
  }
  await submitWorld({action:'restore-world',current,point:point.id,wasOnline},button,byId('recoveryStatus'));
};

function paintWorldViews() {
  const view = byId('workspace').dataset.view;
  if (!panelData) {
    if (byId('connectionIssue')?.hidden !== false) return;
    if (view === 'backups') worldMessage('backupPlanStatus','面板连接中断，正在重试。');
    if (view === 'addons') worldMessage('extensionStatus','面板连接中断，正在重试。');
    return;
  }
  if (view === 'world') drawWorldPage(panelData);
  if (view === 'backups') drawBackupsPage(panelData);
  if (view === 'schedules') drawMaintenancePlan(panelData);
  if (view === 'addons') window.drawExtensions?.(panelData);
}
