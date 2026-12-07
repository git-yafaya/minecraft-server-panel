const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const web = path.join(__dirname,'..','web');
function editor(edition, saved = new Map()) {
  const nodes = new Map();
  const make = (tag, text = '', className = '') => ({
    tag, className, dataset:{}, children:[], value:'', type:tag === 'input' ? 'text' : '',
    get textContent() { return text + this.children.map(child => child.textContent ?? '').join(''); },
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
  for (const script of ['world.js','property_names.js','config.js']) vm.runInContext(fs.readFileSync(path.join(web,script),'utf8'),ctx);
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

test('两版服务端属性完整显示中文和原键，未知键单独显示，口令与清空按钮同行', () => {
  for (const edition of ['java','bedrock']) {
    const {ctx,byId} = editor(edition);
    const names = vm.runInContext(edition === 'java' ? 'javaPropertyNames' : 'bedrockPropertyNames',ctx);
    const spec = vm.runInContext(edition === 'java' ? 'javaPropertySpec' : 'bedrockPropertySpec',ctx);
    for (const key of spec.keys()) assert.match(names.get(key),/\p{Script=Han}/u,key);
    const known = edition === 'java' ? 'entity-broadcast-range-percentage' : 'server-authoritative-block-breaking-pick-range-scalar';
    const foreign = edition === 'java' ? 'texturepack-required' : 'enable-rcon';
    const secret = edition === 'java' ? 'rcon.password' : 'script-debugger-passcode';
    const unknown = 'mod-long-property-with  spaces';
    assert.ok(names.has(known));
    const values = Object.fromEntries([...names.keys(),unknown,foreign,'constructor'].map(key => [key,'1']));
    delete values[secret];
    ctx.installPropertyData({edition,revision:'labels',values,writeOnly:[secret]});
    const rows = ['propertyCommon','propertySwitches','propertyAdvanced','propertyAdvancedSwitches','propertyExtras']
      .flatMap(id => byId(id).children);
    assert.equal(rows.length,names.size + 3);
    for (const row of rows) {
      const isSecret = row.className === 'property-secret';
      const label = isSecret ? row.children[0] : row;
      const field = isSecret ? row.children[1].children[0] : row.children.at(-1);
      const heading = label.children[0], key = field.dataset.property, caption = names.get(key);
      assert.equal(heading.children[0].tag,'code');
      assert.equal(heading.children[0].textContent,key);
      assert.equal(heading.textContent,(caption ?? '') + key);
      assert.equal(field['aria-label'],caption || key);
      assert.equal(field['aria-description'],caption ? key : undefined);
      if (key === known) assert.equal(field.type,'text');
      if (key === 'server-port') assert.equal(caption,edition === 'java' ? '服务端端口' : 'IPv4 端口');
      if (key === 'online-mode') assert.equal(caption,edition === 'java' ? '在线验证' : 'Xbox 身份验证');
      if ([unknown,foreign,'constructor'].includes(key)) assert.equal(caption,undefined);
      if (key === secret) {
        assert.equal(isSecret,true);
        assert.equal(label.htmlFor,field.id);
        assert.equal(field.type,'password');
        assert.equal(field.value,'');
        const clear = row.children[1].children[1];
        assert.equal(clear.tag,'button');
        assert.equal(clear.type,'button');
        assert.equal(clear.textContent,'清空');
      }
    }
    assert.deepEqual(Object.keys(ctx.propertyChanges()),[]);
  }
});

test('封禁到期时间保留本地分钟，并拒绝无效日期和时刻', () => {
  const {ctx} = editor('java');
  assert.equal(ctx.parseBanExpiry('2028-02-29 04:00'),new Date(2028,1,29,4).toISOString());
  for (const value of ['2026-02-29 04:00','2028-04-31 09:00','2026-02-28 24:00','04:00','2026-12-30']) {
    assert.equal(ctx.parseBanExpiry(value),null);
  }
});
