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
  for (const value of ['javascript:alert(1)','file:///tmp/test','/relative','']) assert.equal(context.addonLink(value),'');
  assert.equal(context.addonLink('https://example.org/'),'https://example.org/');
});
