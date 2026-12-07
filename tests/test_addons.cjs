const {test} = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
const context = {URL};
vm.runInNewContext(fs.readFileSync(path.join(__dirname,'../web/addons.js'),'utf8'),context);

test('导航跟随加载器，混合端可切换两种文件', () => {
  for (const [platform, kinds] of Object.entries({
    forge:['mods'],neoforge:['mods'],fabric:['mods'],quilt:['mods'],hybrid:['mods','plugins'],
    paper:['plugins'],purpur:['plugins'],spigot:['plugins'],vanilla:[],bedrock:[],custom:[],java:[]
  })) assert.deepEqual([...context.addonKindsFor(platform)],kinds,platform);
});
test('搜索名称、ID 和文件名，保留尺寸单位及安全外链', () => {
  const item = {name:'机械动力',id:'create',file:'some-file.jar.disabled'};
  for (const term of ['机械',' Create ','.JAR.DISABLED','']) assert.equal(context.addonMatches(item,term),true);
  assert.equal(context.addonMatches(item,'Forge'),false);
  assert.equal(context.addonSize(2048),'2 KiB');
  assert.equal(context.addonSize(1572864),'1.5 MiB');
  for (const value of ['javascript:alert(1)','file:///tmp/test','https://name@sample.test/issues','/relative','']) assert.equal(context.addonLink(value),'');
  assert.equal(context.addonLink('https://example.org/'),'https://example.org/');
});

test('缓存年龄、可更新和已禁用按各自文件状态计算', () => {
  const items = [{file:'one.jar',enabled:true},{file:'two.jar.disabled',enabled:false},{file:'three.jar.disabled',enabled:false}];
  const updates = new Map([['one.jar',{state:'current'}],['two.jar.disabled',{state:'available'}]]);
  const files = filter => items.filter(item => context.addonInFilter(item,filter,updates)).map(item => item.file);
  assert.equal(files('all').length,3);
  assert.deepEqual(files('available'),['two.jar.disabled']);
  assert.deepEqual(files('disabled'),['two.jar.disabled','three.jar.disabled']);
  const now = Date.parse('2026-01-02T03:10:00Z');
  assert.equal(context.addonCheckedLabel('2026-01-02T03:06:07Z',now),'检查于 3 分钟前');
  assert.equal(context.addonCheckedLabel('2026-01-02T03:11:00Z',now),'检查于 0 分钟前');
  assert.equal(context.addonCheckedLabel('',now),'');
});

test('崩溃详情可按 ID、编码后的文件名和已禁用的 JAR 精确打开', () => {
  const items = [{id:'example',file:'old.jar.disabled',enabled:false},{id:'example',file:'样例 #1.jar',enabled:true}];
  assert.equal(context.findAddonTarget(items,context.addonRouteTarget('#addons/EXAMPLE')),items[1]);
  const link = '#addons/' + encodeURIComponent('样例 #1.jar') + '?kind=mods';
  assert.equal(context.findAddonTarget(items,context.addonRouteTarget(link)),items[1]);
  assert.equal(context.findAddonTarget(items,'old.jar'),items[0]);
  assert.equal(context.findAddonTarget(items,'exam'),undefined);
  assert.equal(context.addonRouteTarget('#addons?filter=disabled'),'');
  assert.doesNotThrow(() => context.addonRouteTarget('#addons/%'));
});

test('面板和独立自检页的状态播报区初始均为空', () => {
  for (const name of ['index.html','joincheck.html']) {
    const html = fs.readFileSync(path.join(__dirname,'../web',name),'utf8');
    const regions = [...html.matchAll(/<([a-z][\w-]*)\s[^>]*\b(?:role="(?:status|alert)"|aria-live="(?:polite|assertive)")[^>]*>([\s\S]*?)<\/\1>/gi)];
    assert.ok(regions.length > 0,name);
    for (const region of regions) assert.equal(region[2].trim(),'',name + ' ' + region[0]);
  }
});
