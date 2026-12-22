const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const web = path.join(__dirname,'..','web');
function editor(edition) {
  const nodes = new Map();
  const make = (tag, text = '', className = '') => ({
    tag, className, dataset:{}, children:[], value:'', type:tag === 'input' ? 'text' : '',
    get textContent() { return text + this.children.map(child => child.textContent ?? '').join(''); },
    set textContent(value) { text = value; this.children = []; },
    append(...children) { this.children.push(...children); },
    replaceChildren(...children) { this.children = children; },
    setAttribute(key,value) { this[key] = value; }, getAttribute(key) { return this[key]; },
    addEventListener(type, fn) { this['on' + type] = fn; }
  });
  const byId = id => {
    if (!nodes.has(id)) nodes.set(id, make('div'));
    return nodes.get(id);
  };
  const ctx = vm.createContext({byId, make, profile:{edition,capabilities:{properties:true}},
    setText:(id,value) => { byId(id).textContent = value; },
    document:{createTextNode:text => text, addEventListener() {}}, Option:function(label,value) { this.label=label; this.value=value; }});
  for (const script of ['world.js','property_names.js','config.js','roster.js']) vm.runInContext(fs.readFileSync(path.join(web,script),'utf8'),ctx);
  return {ctx,byId};
}
const fieldsIn = (byId, id) => byId(id).children.map(label => label.className === 'property-secret' ? label.children[1].children[0] : label.children.find(child => child.dataset?.property));
const keysIn = (byId, id) => fieldsIn(byId, id).map(field => field.dataset.property);

test('基岩世界页按分组渲染已有属性，规则、距离和进服权限不在属性组里重复', () => {
  const {ctx,byId} = editor('bedrock');
  assert.equal(ctx.hasGenericProperties(),true);
  ctx.installPropertyData({edition:'bedrock',revision:'test',writeOnly:[],values:{
    'server-name':'海岛\\n朋友','gamemode':'creative','difficulty':'easy','tick-distance':'6','view-distance':'42','server-portv6':'19133',
    'allow-list':'true','level-name':'Bedrock level','future-key':'x=y'
  }});
  assert.deepEqual(keysIn(byId,'propertyCommon'),['server-name','server-portv6']);
  assert.deepEqual(keysIn(byId,'propertyAdvanced'),['future-key','level-name']);
  for (const key of ['gamemode','difficulty','tick-distance','view-distance','allow-list']) assert.equal(vm.runInContext('propertyControls',ctx).has(key),false,key);
  const values = new Map(fieldsIn(byId,'propertyCommon').concat(fieldsIn(byId,'propertyAdvanced')).map(field => [field.dataset.property,field]));
  assert.equal(values.get('server-name').value,'海岛\\n朋友');
  assert.equal(values.get('level-name').readOnly,true);
  assert.equal(byId('advancedCount').textContent,'2 项');
  assert.deepEqual([...vm.runInContext('bedrockPropertySpec',ctx).get('tick-distance')],['number',4,12]);
  values.get('future-key').value='literal\\value';
  assert.equal(JSON.stringify(ctx.propertyChanges()),'{"future-key":"literal\\\\value"}');
  const html=fs.readFileSync(path.join(web,'index.html'),'utf8');
  assert.match(html,/<a href="#world" data-capability="[^"]*properties/);
  assert.match(html,/<button type="button" value="all"[^>]*data-edition="java"/);
  ctx.profile.edition='custom'; assert.equal(ctx.hasGenericProperties(),false);
  ctx.profile.edition='bedrock'; ctx.profile.capabilities.properties=false; assert.equal(ctx.hasGenericProperties(),false);
});

test('Java 服务端组只放常用键，其余属性按值推断开关和数字，保留原键名', () => {
  const {ctx,byId} = editor('java');
  const values = {motd:'公告','max-players':'20',difficulty:'hard',gamemode:'survival','view-distance':'10','simulation-distance':'8',
    'server-port':'25565',pvp:'true','online-mode':'true','white-list':'false','enforce-whitelist':'false',hardcore:'false','allow-flight':'false',
    'sync-chunk-writes':'true','max-tick-time':'60000','resource-pack':''};
  ctx.installPropertyData({edition:'java',revision:'1',writeOnly:['rcon.password'],values});
  assert.deepEqual(keysIn(byId,'propertyCommon'),['motd','max-players','server-port']);
  assert.deepEqual(keysIn(byId,'propertySwitches'),['pvp','online-mode','hardcore']);
  assert.deepEqual(keysIn(byId,'propertyAdvancedSwitches'),['sync-chunk-writes']);
  assert.deepEqual(keysIn(byId,'propertyAdvanced'),['max-tick-time','rcon.password','resource-pack']);
  const tick = vm.runInContext('propertyControls',ctx).get('max-tick-time');
  assert.equal(tick.type,'number');
  assert.equal(vm.runInContext('propertyControls',ctx).get('sync-chunk-writes').type,'checkbox');
  assert.equal(vm.runInContext('propertyControls',ctx).get('rcon.password').type,'password');
  for (const key of ['white-list','enforce-whitelist','difficulty','gamemode','allow-flight','view-distance','simulation-distance']) assert.equal(vm.runInContext('propertyControls',ctx).has(key),false,key);
  // 常用组只显示中文名；全部属性同时显示原键名。
  const common = byId('propertyCommon').children[0].children[0];
  assert.equal(common.children.some(child => child.tag === 'code'),false);
  const advanced = byId('propertyAdvanced').children[0].children[0];
  assert.equal(advanced.children.at(-1).tag,'code');
  assert.equal(advanced.children.at(-1).textContent,'max-tick-time');
  tick.value = '30000';
  assert.equal(JSON.stringify(ctx.propertyChanges()),'{"max-tick-time":"30000"}');
});

test('Java 属性草稿只提交改动值，开关与显式清空按文件值序列化', () => {
  const {ctx} = editor('java');
  const changes = vm.runInContext(`
    propertyControls.set('motd',{value:'新的公告',dataset:{base:'旧公告'}});
    propertyControls.set('pvp',{type:'checkbox',checked:false,dataset:{base:'true'}});
    propertyControls.set('max-players',{value:'20',dataset:{base:'20'}});
    propertyControls.set('rcon.password',{value:'',dataset:{base:'',clear:'true'}});
    JSON.stringify(propertyChanges())
  `, ctx);
  assert.deepEqual(JSON.parse(changes), {motd:'新的公告',pvp:'false','rcon.password':''});
});

test('两版服务端属性都有中文名，未知键和口令仍可编辑，口令与清空按钮同行', () => {
  for (const edition of ['java','bedrock']) {
    const {ctx,byId} = editor(edition);
    const names = vm.runInContext(edition === 'java' ? 'javaPropertyNames' : 'bedrockPropertyNames',ctx);
    const spec = vm.runInContext(edition === 'java' ? 'javaPropertySpec' : 'bedrockPropertySpec',ctx);
    for (const key of spec.keys()) assert.match(names.get(key),/\p{Script=Han}/u,key);
    const secret = edition === 'java' ? 'rcon.password' : 'script-debugger-passcode';
    const unknown = 'mod-long-property-with  spaces';
    const values = Object.fromEntries([...names.keys(),unknown,'constructor'].map(key => [key,'1']));
    delete values[secret];
    ctx.installPropertyData({edition,revision:'labels',values,writeOnly:[secret]});
    const shown = ['propertyCommon','propertySwitches','propertyAdvanced','propertyAdvancedSwitches'].flatMap(id => keysIn(byId,id));
    const elsewhere = new Set(['gamemode','difficulty','allow-flight','view-distance','simulation-distance','tick-distance','white-list','enforce-whitelist','allow-list']);
    assert.deepEqual(new Set(shown),new Set([...Object.keys(values),secret].filter(key => !elsewhere.has(key))));
    for (const row of byId('propertyAdvanced').children) {
      const isSecret = row.className === 'property-secret';
      const label = isSecret ? row.children[0] : row, field = isSecret ? row.children[1].children[0] : row.children.at(-1);
      const key = field.dataset.property, caption = names.get(key);
      assert.equal(label.children[0].children.at(-1).textContent,key);
      assert.equal(field['aria-label'],caption || key);
      if (key === secret) {
        assert.equal(field.type,'password');
        assert.equal(label.htmlFor,field.id);
        assert.equal(row.children[1].children[1].textContent,'清空');
      }
    }
    assert.deepEqual(Object.keys(ctx.propertyChanges()),[]);
  }
});

test('封禁时长可选天数，自定时才读取到期时间，运行中要面板支持才能限时', () => {
  const fields = {len:{value:''},exp:{value:'2028-02-29 04:00'}};
  let timed = false;
  const ctx = {byId:id => fields[id],document:{addEventListener() {}},Date,hasCapability:key => key === 'timedBans' && timed};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname,'../web/roster.js'),'utf8'),ctx);
  let running = false; ctx.listRunning = () => running;
  const read = value => { fields.len.value = value; return JSON.parse(JSON.stringify(ctx.readBanLength('len','exp'))); };
  assert.deepEqual(read(''),{});
  const week = Date.parse(read('7').expires) - Date.now();
  assert.ok(Math.abs(week - 7 * 86400000) < 5000);
  assert.deepEqual(read('custom'),{expires:new Date(2028,1,29,4).toISOString()});
  fields.exp.value = '明天'; assert.match(read('custom').error,/2027-01-31 20:00/);
  running = true; assert.deepEqual(read('7'),{});
  timed = true; assert.ok(read('7').expires);
  Object.assign(fields,{expHint:{textContent:''}});
  fields.len.value = '7'; ctx.paintBanLength('len','exp');
  assert.equal(fields.len.disabled,false); assert.match(fields.expHint.textContent,/到期由面板解封/);
  fields.len.value = ''; ctx.paintBanLength('len','exp');
  assert.equal(fields.expHint.hidden,true);
});

test('运行中备份也能改名单，停服时要等存档操作完成', () => {
  const ctx = {document:{addEventListener() {}},connected:true,pendingWorld:'',managed:game => game.managed};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname,'../web/roster.js'),'utf8'),ctx);
  ctx.panelData = {world:{busy:true},game:{online:true,processActive:true,managed:true}};
  assert.equal(ctx.listWriteBlock(),'');
  ctx.panelData.game = {online:false,processActive:false};
  assert.match(ctx.listWriteBlock(),/存档操作/);
});

test('封禁到期时间保留本地分钟，并拒绝无效日期和时刻', () => {
  const {ctx} = editor('java');
  assert.equal(ctx.parseBanExpiry('2028-02-29 04:00'),new Date(2028,1,29,4).toISOString());
  for (const value of ['2026-02-29 04:00','2028-04-31 09:00','2026-02-28 24:00','04:00','2026-12-30']) {
    assert.equal(ctx.parseBanExpiry(value),null);
  }
});
