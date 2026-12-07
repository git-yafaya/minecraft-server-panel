'use strict';

// 属性草稿按文件版本提交，名单的原版命令和离线写入均由后端确认。
async function configRequest(section, body) {
  const response = await panelRequest('/api/config/' + section, body ? {method:'POST',
    headers:{'Content-Type':'application/json'}, body:JSON.stringify(body)} : {});
  const result = await response.json();
  if (!response.ok) throw Error(result.error || '读取配置失败');
  return result;
}

const javaPropertySpec = new Map([
  ['motd',['textarea']], ['max-players',['number',0,2147483647]],
  ['difficulty',['choice',{peaceful:'和平',easy:'简单',normal:'普通',hard:'困难'}]],
  ['gamemode',['choice',{survival:'生存',creative:'创造',adventure:'冒险',spectator:'旁观'}]],
  ['view-distance',['number',3,32]], ['simulation-distance',['number',3,32]],
  ['spawn-protection',['number',0,2147483647]], ['server-port',['number',1,65535]],
  ['level-name',['readonly']], ['level-seed',['readonly']],
  ['pvp',['switch']], ['online-mode',['switch']], ['white-list',['switch']], ['enforce-whitelist',['switch']],
  ['enable-command-block',['switch']], ['allow-flight',['switch']], ['hardcore',['switch']]
]);
const bedrockPropertySpec = new Map([
  ['server-name',['text']], ['max-players',['number',1,2147483647]],
  ['difficulty',javaPropertySpec.get('difficulty')],
  ['gamemode',['choice',{survival:'生存',creative:'创造',adventure:'冒险'}]],
  ['view-distance',['number',5,2147483647]], ['tick-distance',['number',4,12]],
  ['server-port',['number',1,65535]], ['server-portv6',['number',1,65535]],
  ['default-player-permission-level',['choice',{visitor:'访客',member:'成员',operator:'操作员'}]],
  ['level-name',javaPropertySpec.get('level-name')], ['level-seed',javaPropertySpec.get('level-seed')],
  ['online-mode',['switch']], ['allow-list',['switch']], ['allow-cheats',['switch']],
  ['force-gamemode',['switch']], ['enable-lan-visibility',['switch']], ['hardcore',['switch']]
]);
const commonPropertyKeys = new Set(['motd','server-name','max-players','difficulty','gamemode','online-mode','white-list','allow-list','pvp','server-port']);
for (const id of ['propertyFrequent','propertyOther']) {
  const group = byId(id), key = 'mc-panel.' + id;
  try {
    const value = localStorage.getItem(key);
    if (value !== null) group.open = value === '1';
  } catch { /* 保留页面的默认展开状态。 */ }
  group.addEventListener('toggle',() => {
    try { localStorage.setItem(key,group.open ? '1' : '0'); } catch { /* 本页仍能折叠。 */ }
  });
}
const livePropertyRules = {gamemode:'mode',difficulty:'difficulty','allow-flight':'allowFlight'};
const propertyControls = new Map();
let propertyEdition, propertyData, propertyNextRead = 0, loadingProperties = false, savingProperties = false, propertiesSaved = false;

function propertyValue(field) { return field.type === 'checkbox' ? String(field.checked) : field.value; }
function propertyChanges() {
  return Object.fromEntries([...propertyControls].filter(([, field]) => field.dataset.clear === 'true' ||
    propertyValue(field) !== field.dataset.base).map(([key, field]) => [key,propertyValue(field)]));
}

function createPropertyField(key, value, secret, caption, spec) {
  const [type, limits, max] = spec || [secret ? 'password' : value.includes('\n') ? 'textarea' : 'text'];
  const label = make('label'), field = make(type === 'choice' ? 'mc-select' : type === 'textarea' ? 'textarea' : 'input');
  const heading = make('span',caption,'property-caption');
  heading.append(make('code',key,caption ? 'property-key' : undefined));
  label.append(heading);
  field.dataset.property = key;
  field.setAttribute('aria-label',caption || key);
  if (caption) field.setAttribute('aria-description',key);
  label.title = key;
  if (type === 'switch') {
    label.className = 'world-switch';
    field.type = 'checkbox';
    field.setAttribute('role','switch');
    field.checked = value.toLowerCase() === 'true';
  } else {
    if (type === 'choice') {
      if (!Object.hasOwn(limits,value)) field.append(new Option(value,value));
      for (const [val, name] of Object.entries(limits)) field.append(new Option(name,val));
    } else if (type === 'number') {
      field.type = type; field.min = String(limits); field.max = String(max); field.step = '1'; field.required = true;
    } else if (type === 'readonly') {
      field.readOnly = true;
      if (value === '') field.placeholder = '未指定';
    } else if (type === 'password') {
      field.type = type; field.autocomplete = 'new-password'; field.placeholder = '输入新值可替换';
    } else if (type === 'textarea') field.rows = 2;
    field.value = value;
  }
  field.dataset.base = propertyValue(field);
  propertyControls.set(key, field);
  if (secret) {
    const group = make('div',undefined,'property-secret'), row = make('div',undefined,'property-secret-input');
    field.id = 'property-secret-' + propertyControls.size;
    label.htmlFor = field.id;
    const clear = make('button','清空','ghost');
    clear.type = 'button'; clear.setAttribute('aria-label','清空 ' + key);
    clear.onclick = event => { event.preventDefault(); field.value = ''; field.dataset.clear = 'true'; paintPropertyPanel(); };
    field.oninput = () => { delete field.dataset.clear; };
    row.append(field,clear);
    group.append(label,row);
    return group;
  }
  label.append(field);
  return label;
}

function installPropertyData(data) {
  if (!data || typeof data.revision !== 'string' || !data.values || !Array.isArray(data.writeOnly)) throw Error('属性数据不完整，请重新载入。');
  propertyData = data;
  propertyControls.clear();
  const common = {fields:[], switches:[]}, advanced = {fields:[], switches:[]}, other = [];
  const bedrock = data.edition === 'bedrock';
  const propertySpec = bedrock ? bedrockPropertySpec : javaPropertySpec;
  const names = bedrock ? bedrockPropertyNames : javaPropertyNames;
  for (const [key, spec] of propertySpec) {
    if (!Object.hasOwn(data.values,key)) continue;
    const group = commonPropertyKeys.has(key) ? common : advanced;
    const fields = spec[0] === 'switch' ? group.switches : group.fields;
    fields.push(createPropertyField(key,data.values[key],false,names.get(key),spec));
  }
  const keys = [...Object.keys(data.values).filter(key => !propertySpec.has(key)), ...data.writeOnly].sort();
  for (const key of keys) other.push(createPropertyField(key,data.values[key] ?? '',data.writeOnly.includes(key),names.get(key)));
  byId('propertyCommon').replaceChildren(...common.fields);
  byId('propertySwitches').replaceChildren(...common.switches);
  byId('propertyAdvanced').replaceChildren(...advanced.fields);
  byId('propertyAdvancedSwitches').replaceChildren(...advanced.switches);
  byId('propertyExtras').replaceChildren(...other);
  byId('propertyFrequent').hidden = !common.fields.length && !common.switches.length;
  byId('propertyOther').hidden = !advanced.fields.length && !advanced.switches.length && !other.length;
}

async function readProperties(force = false) {
  if (loadingProperties || savingProperties || !connected) return;
  if (force && Object.keys(propertyChanges()).length &&
      !await confirmAction('重新载入服务端属性？','将放弃未保存的属性修改。','重新载入')) return;
  loadingProperties = true;
  propertyNextRead = Date.now() + 30000;
  byId('propertyReload').disabled = true;
  try {
    const edition = propertyEdition, data = await configRequest('properties');
    if (edition !== propertyEdition) return;
    if (force || !propertyData || data.revision !== propertyData.revision && !Object.keys(propertyChanges()).length) installPropertyData(data);
    worldMessage('propertyStatus','');
  } catch (e) { worldMessage('propertyStatus',e.message); }
  finally { loadingProperties = false; paintPropertyPanel(); }
}

function paintPropertyPanel() {
  const shown = hasGenericProperties() && byId('workspace').dataset.view === 'world';
  byId('propertyPanel').hidden = !shown;
  if (!shown || !panelData) return;
  if (propertyEdition !== profile.edition) {
    propertyEdition = profile.edition;
    propertyData = undefined; propertyControls.clear(); propertiesSaved = false; propertyNextRead = 0;
    for (const id of ['propertyCommon','propertySwitches','propertyAdvanced','propertyAdvancedSwitches','propertyExtras']) byId(id).replaceChildren();
    byId('propertyFrequent').hidden = byId('propertyOther').hidden = true;
  }
  const changes = propertyChanges(), dirty = Object.keys(changes).length > 0;
  const {game, world} = panelData;
  if (connected && !dirty && !document.hidden && Date.now() >= propertyNextRead) void readProperties();
  let liveHere = false, conflict = false;
  for (const [key, rule] of Object.entries(livePropertyRules)) {
    const field = propertyControls.get(key);
    if (!field) continue;
    const live = connected && game.online && managed(game) && hasCapability('rules') && Object.hasOwn(world.rules || {},rule);
    field.closest('label').hidden = live && !Object.hasOwn(changes,key);
    field.disabled = Boolean(live);
    liveHere ||= live;
    conflict ||= live && Object.hasOwn(changes,key);
  }
  byId('propertyRulesLink').hidden = !liveHere;
  const busy = !connected || !propertyData || savingProperties || loadingProperties || world.busy || Boolean(pendingWorld);
  byId('propertyFields').disabled = Boolean(busy);
  byId('propertyReload').disabled = !connected || savingProperties || loadingProperties;
  byId('propertyPanel').dataset.dirty = String(dirty);
  byId('propertyBar').hidden = !dirty && !propertiesSaved;
  byId('propertyDiscard').hidden = byId('propertySave').hidden = !dirty;
  byId('propertyDiscard').disabled = savingProperties;
  byId('propertySave').disabled = busy || !dirty || conflict;
  setText('propertyFeedback',conflict ? '请放弃草稿，再到「游戏规则」修改。' :
    dirty ? '有未保存的属性修改' : propertiesSaved ? (game.processActive ? '属性已保存，重启后生效。' : '属性已保存，下次开服生效。') : '');
  syncUnloadGuard();
}

byId('propertyPanel').oninput = byId('propertyPanel').onchange = paintPropertyPanel;
byId('propertyReload').onclick = () => readProperties(true);
byId('propertyDiscard').onclick = () => { installPropertyData(propertyData); paintPropertyPanel(); };
byId('propertyPanel').onsubmit = async event => {
  event.preventDefault();
  if (byId('propertySave').disabled || !event.currentTarget.reportValidity()) return;
  const body = {revision:propertyData.revision,changes:propertyChanges()};
  savingProperties = true;
  paintPropertyPanel();
  try {
    installPropertyData(await configRequest('properties',body));
    propertiesSaved = true;
    worldMessage('propertyStatus','');
    notice('服务端属性已保存，重启后生效。');
    refreshState();
  } catch (e) {
    worldMessage('propertyStatus',e.message);
    notice(e.message,true);
  } finally { savingProperties = false; paintPropertyPanel(); }
};

const listColumns = {
  whitelist:[['name','玩家名'],['uuid','UUID']], ops:[['name','玩家名'],['level','权限等级']],
  'banned-players':[['name','玩家名'],['reason','原因'],['created','封禁时间'],['expires','到期时间']],
  'banned-ips':[['ip','IP 地址'],['reason','原因'],['created','封禁时间'],['expires','到期时间']]
};
let listKind = 'whitelist', listData, listNextRead = 0, loadingLists = false, changingList = false;

function drawGameList() {
  const snapshot = listData?.[listKind], cols = listColumns[listKind], rows = snapshot?.entries;
  markMonitorSegment('listKinds',listKind);
  byId('gameList').hidden = !rows?.length;
  const empty = {whitelist:'白名单暂无玩家',ops:'暂无 OP','banned-players':'暂无玩家封禁记录','banned-ips':'暂无 IP 封禁记录'};
  setText('listStatus',snapshot?.error || (!rows ? '正在读取名单……' : rows.length ? rows.length + ' 条记录' : empty[listKind]));
  if (!rows?.length) return;
  const headers = byId('listHead'), list = byId('listRows');
  if (headers.dataset.kind !== listKind) {
    const head = make('tr');
    for (const [,label] of cols) {
      const cell = make('th',label); cell.scope = 'col'; head.append(cell);
    }
    const actionHead = make('th'); actionHead.scope = 'col'; actionHead.setAttribute('aria-label','名单操作'); head.append(actionHead);
    headers.replaceChildren(head); headers.dataset.kind = listKind;
  }
  const existing = new Map(Array.from(list.children,row => [row.dataset.key,row]));
  const items = rows.map(entry => {
    const target = entry.name || entry.ip, rowKey = listKind + ':' + target;
    let row = existing.get(rowKey);
    if (!row) {
      row = make('tr'); row.dataset.key = rowKey;
      for (const [key,label] of cols) {
        const cell = make('td');
        if (key === 'name') cell.append(playerIdentity(target));
        else if (key !== 'ip') cell.dataset.label = label;
        row.append(cell);
      }
      const cell = make('td'), remove = make('button',listRemoveLabel(listKind),'ghost');
      remove.type = 'button'; remove.setAttribute('aria-label',listRemoveLabel(listKind, target));
      remove.onclick = () => changeGameList('remove',target,remove);
      cell.append(remove); row.append(cell);
    }
    cols.forEach(([key],i) => {
      if (key !== 'name') putMonitorText(row.cells[i],entry[key] === 'forever' ? '永久' : String(entry[key] ?? '—'));
    });
    return row;
  });
  syncMonitorRows(list,items);
}

function listRemoveLabel(kind, target) {
  if (kind === 'ops') return target ? '撤销 ' + target + ' 的 OP' : '撤销 OP';
  if (kind === 'whitelist') return target ? '将 ' + target + ' 移出白名单' : '移出白名单';
  return target ? '解封 ' + target : '解封';
}

async function readGameLists() {
  if (loadingLists || changingList || !connected) return;
  loadingLists = true;
  listNextRead = Date.now() + 30000;
  paintListControls();
  try {
    const data = await configRequest('lists');
    if (!data.whitelist) throw Error('玩家名单数据不完整，请刷新。');
    const changed = JSON.stringify(listData?.[listKind]) !== JSON.stringify(data[listKind]);
    listData = data;
    if (changed) drawGameList();
  } catch (e) { setText('listFeedback',e.message); }
  finally { loadingLists = false; paintListControls(); }
}

function showGameLists(requested) {
  const kind = Object.hasOwn(listColumns,requested) ? requested : 'whitelist';
  if (kind !== listKind) {
    listKind = kind;
    byId('listForm').reset();
    byId('listLevel').value = '';
    setText('listFeedback','');
  }
  drawGameList();
  paintListControls();
}

function paintListControls() {
  if (byId('listPanel').hidden || byId('workspace').dataset.view !== 'players' || !panelData) return;
  const {game,world} = panelData;
  if (connected && !document.hidden && Date.now() >= listNextRead) void readGameLists();
  const banned = listKind.startsWith('banned-'), ip = listKind === 'banned-ips', active = Boolean(game.processActive || game.online);
  const blocked = !connected || loadingLists || changingList || world.busy || Boolean(pendingWorld) || active && (!game.online || !managed(game)) || !listData?.[listKind]?.entries;
  byId('listFields').disabled = Boolean(blocked);
  byId('listReload').disabled = loadingLists || changingList || !connected;
  for (const button of byId('listRows').querySelectorAll('button')) button.disabled = Boolean(blocked);
  setText('listTargetLabel',ip ? 'IP 地址' : '玩家名');
  byId('listTarget').maxLength = ip ? 45 : 16;
  const names = game.names || [], options = byId('listOnline');
  byId('listOnlineRow').hidden = ip || !game.online || !names.length;
  if (options.dataset.names !== JSON.stringify(names)) {
    options.dataset.names = JSON.stringify(names); options.replaceChildren(new Option('选择在线玩家',''), ...names.map(name => new Option(name,name)));
  }
  byId('listReasonRow').hidden = !banned;
  byId('listExpiryRow').hidden = !banned || active;
  byId('listExpiry').disabled = !banned || active;
  byId('listLevelRow').hidden = listKind !== 'ops' || active;
  setText('listAdd',listKind === 'ops' ? '授予 OP' : banned ? '封禁' : '添加到白名单');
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

async function changeGameList(action,target,button) {
  const data = listData?.[listKind];
  if (changingList || loadingLists || !data?.revision || button.matches(':disabled')) return;
  const kind = listKind, game = panelData.game, running = Boolean(game.processActive || game.online);
  const body = {list:kind,action,target,running,revision:data.revision};
  if (action === 'add' && kind.startsWith('banned-')) {
    body.reason = byId('listReason').value.trim();
    const field = byId('listExpiry');
    if (!running && field.value.trim()) {
      body.expires = parseBanExpiry(field.value);
      if (!body.expires) {
        setText('listFeedback','请输入有效的本地到期时间，格式为 YYYY-MM-DD HH:MM。');
        field.setAttribute('aria-invalid','true');
        field.focus();
        return;
      }
    }
  }
  if (action === 'add' && kind === 'ops' && !running && byId('listLevel').value) body.level = Number(byId('listLevel').value);
  const verb = action === 'remove' ? listRemoveLabel(kind) : kind === 'ops' ? '授予 OP' : '封禁';
  const title = (action === 'remove' ? listRemoveLabel(kind, target) : verb) + '？';
  if ((kind !== 'whitelist' || action === 'remove') && !await confirmAction(title,target + ' · ' +
      byId('listKinds').querySelector('[aria-pressed="true"]').textContent,verb,{danger:kind === 'ops' || action === 'add'})) return;
  if (listKind !== kind || changingList || !connected || data.revision !== listData[kind]?.revision) return;
  changingList = true;
  setText('listFeedback','正在核对名单……');
  paintListControls();
  try {
    const result = await configRequest('lists',body);
    listData[kind] = result;
    if (listKind === kind) {
      if (action === 'add') { byId('listForm').reset(); byId('listLevel').value = ''; }
      drawGameList(); setText('listFeedback',result.message);
    }
    notice(result.message);
    refreshState();
  } catch (e) {
    setText('listFeedback',e.message);
    notice(e.message,true);
    listNextRead = 0;
  } finally { changingList = false; paintListControls(); }
}

byId('listKinds').onclick = event => {
  const button = event.target.closest('button[value]');
  if (button) location.hash = '#players?tab=lists&list=' + encodeURIComponent(button.value);
};
byId('listOnline').onchange = event => {
  const field = byId('listTarget');
  if (event.currentTarget.value) { field.value = event.currentTarget.value; event.currentTarget.value = ''; field.focus(); }
};
byId('listReload').onclick = () => { setText('listFeedback',''); void readGameLists(); };
byId('listExpiry').oninput = event => {
  if (!event.target.hasAttribute('aria-invalid')) return;
  event.target.removeAttribute('aria-invalid');
  setText('listFeedback','');
};
byId('listForm').onsubmit = event => {
  event.preventDefault();
  if (event.currentTarget.reportValidity()) void changeGameList('add',byId('listTarget').value.trim(),byId('listAdd'));
};
