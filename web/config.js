'use strict';

// 服务端属性按文件版本读写。世界页和玩家页共用同一份数据，后端负责核对版本和格式。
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

// 世界页按生效时机分组，一个属性只出现在一处。
const ruleProperties = {gamemode:'ruleMode', difficulty:'ruleDifficulty', 'allow-flight':'allowFlight'};
const distanceProperties = {java:['view-distance','simulation-distance'], bedrock:['view-distance','tick-distance']};
const serverPropertyKeys = {
  java:['motd','max-players','server-port','spawn-protection','pvp','online-mode','enable-command-block','hardcore'],
  bedrock:['server-name','max-players','server-port','server-portv6','default-player-permission-level','online-mode','allow-cheats','force-gamemode','enable-lan-visibility','hardcore']
};
// 「谁能进服」放在玩家页，世界页不再重复显示。
const accessPropertyKeys = new Set(['white-list','enforce-whitelist','allow-list']);
const serverPropertyNotes = {
  'online-mode':'关闭后，任何人都能用别人的名字进服',
  hardcore:'死亡后只能旁观，难度固定为困难',
  'enable-command-block':'允许命令方块执行指令',
  pvp:'玩家之间能否互相伤害',
  'spawn-protection':'出生点周围多少格内只有管理员能改动方块'
};

const propertyControls = new Map();
let propertyEdition, propertyData, propertyNextRead = 0, loadingProperties = false, savingProperties = false, propertyError = '';

function propertySpecFor(edition) { return edition === 'bedrock' ? bedrockPropertySpec : javaPropertySpec; }
function propertyNamesFor(edition) { return edition === 'bedrock' ? bedrockPropertyNames : javaPropertyNames; }
function propertyValue(field) { return field.type === 'checkbox' ? String(field.checked) : field.value; }
function propertyChanges() {
  return Object.fromEntries([...propertyControls].filter(([, field]) => field.dataset.clear === 'true' ||
    propertyValue(field) !== field.dataset.base).map(([key, field]) => [key,propertyValue(field)]));
}

// 未登记的键按值推断类型：true/false 用开关，整数用数字框。
function inferPropertySpec(value) {
  if (/^(?:true|false)$/i.test(value)) return ['switch'];
  if (/^-?\d{1,9}$/.test(value)) return ['number',-2147483648,2147483647];
  return undefined;
}

function createPropertyField(key, value, secret, caption, spec, {showKey = false, note = ''} = {}) {
  const [type, limits, max] = spec || [secret ? 'password' : value.includes('\n') ? 'textarea' : 'text'];
  const label = make('label'), field = make(type === 'choice' ? 'mc-select' : type === 'textarea' ? 'textarea' : 'input');
  const heading = make('span',caption || (showKey ? undefined : key),'property-caption');
  if (showKey) heading.append(make('code',key,caption ? 'property-key' : undefined));
  label.append(heading);
  field.dataset.property = key;
  field.setAttribute('aria-label',caption || key);
  if (caption && showKey) field.setAttribute('aria-description',key);
  if (type === 'switch') {
    label.className = 'world-switch';
    if (note) heading.append(make('small',note));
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
    clear.onclick = event => { event.preventDefault(); field.value = ''; field.dataset.clear = 'true'; paintWorldDraft(); };
    field.oninput = () => { delete field.dataset.clear; };
    row.append(field,clear);
    group.append(label,row);
    return group;
  }
  label.append(field);
  if (note && type !== 'switch') label.append(make('small',note,'property-note'));
  return label;
}

// 「服务端」组只放常用键，其余进「全部属性」；规则、距离和进服权限由各自的位置负责。
function installPropertyData(data) {
  if (!data || typeof data.revision !== 'string' || !data.values || !Array.isArray(data.writeOnly)) throw Error('属性数据不完整，请重新载入。');
  propertyData = data;
  propertyControls.clear();
  const edition = data.edition === 'bedrock' ? 'bedrock' : 'java';
  const spec = propertySpecFor(edition), names = propertyNamesFor(edition);
  const common = [], commonSwitches = [], advanced = [], advancedSwitches = [];
  const elsewhere = new Set([...Object.keys(ruleProperties), ...distanceProperties[edition], ...accessPropertyKeys]);
  for (const key of serverPropertyKeys[edition]) {
    if (!Object.hasOwn(data.values,key)) continue;
    const field = createPropertyField(key,data.values[key],false,names.get(key),spec.get(key),{note:serverPropertyNotes[key]});
    (spec.get(key)?.[0] === 'switch' ? commonSwitches : common).push(field);
  }
  const shown = new Set(serverPropertyKeys[edition]);
  const keys = [...new Set([...Object.keys(data.values), ...data.writeOnly])]
    .filter(key => !shown.has(key) && !elsewhere.has(key)).sort();
  for (const key of keys) {
    const secret = data.writeOnly.includes(key), value = data.values[key] ?? '';
    const fieldSpec = secret ? undefined : spec.get(key) || inferPropertySpec(value);
    const field = createPropertyField(key,value,secret,names.get(key),fieldSpec,{showKey:true});
    (fieldSpec?.[0] === 'switch' ? advancedSwitches : advanced).push(field);
  }
  byId('propertyCommon').replaceChildren(...common);
  byId('propertySwitches').replaceChildren(...commonSwitches);
  byId('propertyAdvanced').replaceChildren(...advanced);
  byId('propertyAdvancedSwitches').replaceChildren(...advancedSwitches);
  setText('advancedCount', keys.length ? keys.length + ' 项' : '');
  byId('worldAdvanced').hidden = !keys.length;
}

function resetProperties() {
  propertyData = undefined; propertyControls.clear(); propertyNextRead = 0; propertyError = '';
  for (const id of ['propertyCommon','propertySwitches','propertyAdvanced','propertyAdvancedSwitches']) byId(id).replaceChildren();
}
function syncPropertyEdition() {
  if (propertyEdition === profile?.edition) return;
  propertyEdition = profile?.edition;
  resetProperties();
}

// 有未保存的修改时不覆盖输入，只在没有草稿时跟随文件的新版本。
async function readProperties(force = false) {
  if (loadingProperties || savingProperties || !connected || !hasGenericProperties()) return;
  syncPropertyEdition();
  loadingProperties = true;
  propertyNextRead = Date.now() + 30000;
  try {
    const edition = propertyEdition, data = await configRequest('properties');
    if (edition !== propertyEdition) return;
    const dirty = Object.keys(propertyChanges()).length > 0 || hasWorldDraft();
    if (force || !propertyData || data.revision !== propertyData.revision && !dirty) installPropertyData(data);
    propertyError = '';
  } catch (e) { propertyError = e.message; }
  finally {
    loadingProperties = false;
    paintWorldViews();
    window.paintAccessControl?.();
  }
}
function refreshPropertiesIfStale() {
  if (!hasGenericProperties()) return;
  syncPropertyEdition();
  if (connected && !document.hidden && Date.now() >= propertyNextRead) void readProperties();
}

async function saveProperties(changes) {
  if (!propertyData) throw Error('属性尚未读取，请稍后再试。');
  savingProperties = true;
  try {
    const data = await configRequest('properties',{revision:propertyData.revision,changes});
    installPropertyData(data);
    propertyNextRead = Date.now() + 30000;
    return data;
  } catch (error) {
    propertyNextRead = 0;
    throw error;
  } finally { savingProperties = false; }
}
