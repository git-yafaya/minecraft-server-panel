const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const web = path.join(__dirname,'..','web');
function editor(edition, saved = new Map()) {
  const nodes = new Map();
  const make = tag => ({
    tag, dataset:{}, children:[], value:'', type:'',
    append(...children) { this.children.push(...children); },
    replaceChildren(...children) { this.children = children; },
    setAttribute(key,value) { this[key] = value; },
    addEventListener(type, fn) { this['on' + type] = fn; }
  });
  const byId = id => {
    if (!nodes.has(id)) nodes.set(id, make('div'));
    return nodes.get(id);
  };
  const ctx = vm.createContext({byId, make, profile:{edition,capabilities:{properties:true}},
    localStorage:{getItem:key => saved.get(key) ?? null, setItem:(key,value) => saved.set(key,value)},
    document:{createTextNode:text => text}, Option:function(label,value) { this.label=label; this.value=value; }});
  for (const script of ['world.js','config.js']) vm.runInContext(fs.readFileSync(path.join(web,script),'utf8'),ctx);
  return {ctx,byId};
}
test('基岩世界页只渲染已存在的属性，采用基岩端的模式、距离和端口限制', () => {
  const {ctx,byId} = editor('bedrock');
  assert.equal(ctx.hasGenericProperties(),true);
  ctx.installPropertyData({edition:'bedrock',revision:'test',writeOnly:[],values:{
    'server-name':'海岛\\n朋友','gamemode':'creative','tick-distance':'6','view-distance':'42','server-portv6':'19133',
    'level-name':'Bedrock level','future-key':'x=y'
  }});
  const groupFields = id => byId(id).children.map(label => label.children.at(-1));
  assert.deepEqual(groupFields('propertyCommon').map(field => field.dataset.property),['server-name','gamemode']);
  const fields = [...groupFields('propertyCommon'),...groupFields('propertyAdvanced')];
  const values=new Map(fields.map(field=>[field.dataset.property,field]));
  assert.deepEqual([...values.keys()],['server-name','gamemode','view-distance','tick-distance','server-portv6','level-name']);
  assert.equal(values.get('server-name').value,'海岛\\n朋友');
  assert.equal(values.get('tick-distance').min,'4');
  assert.equal(values.get('tick-distance').max,'12');
  assert.equal(values.get('view-distance').min,'5');
  assert.equal(values.get('level-name').readOnly,true);
  assert.deepEqual(values.get('gamemode').children.map(opt=>opt.value),['survival','creative','adventure']);
  const extra=byId('propertyExtras').children[0].children.at(-1);
  extra.value='literal\\value';
  assert.equal(JSON.stringify(ctx.propertyChanges()),'{"future-key":"literal\\\\value"}');
  const html=fs.readFileSync(path.join(web,'index.html'),'utf8');
  assert.match(html,/<a href="#world" data-capability="[^"]*properties/);
  assert.match(html,/<button type="button" value="lists"[^>]*data-edition="java"/);
  ctx.profile.edition='custom'; assert.equal(ctx.hasGenericProperties(),false);
  ctx.profile.edition='bedrock'; ctx.profile.capabilities.properties=false; assert.equal(ctx.hasGenericProperties(),false);
});

test('常用设置、更多设置保持字段顺序，折叠与刷新保留各组选择', () => {
  const saved = new Map(), {ctx,byId} = editor('java',saved);
  const keys = ['motd','max-players','difficulty','gamemode','view-distance','server-port','pvp','online-mode','white-list','hardcore'];
  ctx.installPropertyData({edition:'java',revision:'1',writeOnly:[],values:Object.fromEntries(keys.map(key => [key,'1']))});
  const inGroup = id => byId(id).children.map(label => label.children.at(-1).dataset.property);
  assert.deepEqual(inGroup('propertyCommon'),['motd','max-players','difficulty','gamemode','server-port']);
  assert.deepEqual(inGroup('propertySwitches'),['pvp','online-mode','white-list']);
  assert.deepEqual(inGroup('propertyAdvanced'),['view-distance']);
  assert.deepEqual(inGroup('propertyAdvancedSwitches'),['hardcore']);
  const extra = byId('propertyAdvanced').children[0].children.at(-1);
  extra.value = '8';
  byId('propertyOther').open = true; byId('propertyOther').ontoggle();
  byId('propertyFrequent').open = false; byId('propertyFrequent').ontoggle();
  assert.equal(JSON.stringify(ctx.propertyChanges()),'{"view-distance":"8"}');
  const reload = editor('java',saved);
  assert.equal(reload.byId('propertyOther').open,true);
  assert.equal(reload.byId('propertyFrequent').open,false);
  const html = fs.readFileSync(path.join(web,'index.html'),'utf8');
  assert.match(html,/<details[^>]*id="propertyFrequent"[^>]*\bopen\b[^>]*><summary>常用设置/);
  assert.match(html,/<details[^>]*id="propertyOther" hidden><summary>更多设置/);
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

test('封禁到期时间保留本地分钟，并拒绝无效日期和时刻', () => {
  const {ctx} = editor('java');
  assert.equal(ctx.parseBanExpiry('2028-02-29 04:00'),new Date(2028,1,29,4).toISOString());
  for (const value of ['2026-02-29 04:00','2028-04-31 09:00','2026-02-28 24:00','04:00','2026-12-30']) {
    assert.equal(ctx.parseBanExpiry(value),null);
  }
});
