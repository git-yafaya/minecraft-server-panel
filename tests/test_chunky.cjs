const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const code = fs.readFileSync(require.resolve('../bridges/chunky_bridge.js'), 'utf8');

function fixture(installed = true) {
  let now = 100000, count = 0, tick, join, live = null, saved = null;
  const disk = {}, calls = [];
  const world = {getName: () => 'minecraft:overworld'};
  const task = {
    equals: value => value === task, getSelection: () => ({shape: () => 'circle', centerX: () => -12,
      centerZ: () => 18, radiusX: () => 123, radiusZ: () => 123}),
    getProgress: () => ({getPercentComplete: () => 24, isComplete: () => false}),
    getCount: () => 24, getChunkIterator: () => ({total: () => 100}), isCancelled: () => false
  };
  const api = {
    startTask(...args) { calls.push(['start', ...args]); live = task; return true; },
    continueTask() { calls.push(['resume']); live = saved; return true; },
    pauseTask() { calls.push(['pause']); saved = live; live = null; return true; },
    cancelTask() { calls.push(['cancel']); live = null; return true; }
  };
  const chunky = {getServer: () => ({getWorld: () => ({orElseThrow: () => world})}), getApi: () => api,
    getGenerationTasks: () => ({get: () => live}), getTaskLoader: () => ({
      loadTask: () => ({orElse: () => saved}), cancelTask: () => { calls.push(['cancel saved']); saved = null; }
    })};
  const server = {getWorldPath: () => ({normalize: () => ({getFileName: () => 'world'})}),
    getPlayerList: () => ({getPlayerCount: () => count})};
  const ctx = {Date: {now: () => now}, Platform:{isLoaded: () => installed},
    Java:{loadClass: name => {
      if (name.endsWith('ChunkyProvider')) { assert.ok(installed); return {get: () => chunky}; }
      return {randomUUID: () => 'session'};
    }}, ServerEvents:{tick: fn => {tick = fn;}}, PlayerEvents:{loggedIn: fn => {join = fn;}},
    JsonIO:{read: name => disk[name] && {get: k => disk[name][k]}, write: (name,data) => {disk[name] = JSON.parse(JSON.stringify(data));}}};
  vm.runInNewContext(code, ctx);
  const f = {
    calls, task, disk, status: () => disk['local/panel-chunky-status.json'],
    step(ms = 1000) { now += ms; for (let i=0; i<20; i++) tick({server}); },
    login() { count++; join({server}); }, leave() { count = 0; },
    request(ticket, action = 'start-chunky', extra = {}) {
      disk['local/panel-chunky-request.json'] = {ticket,action,session:'session',world:'world',
        expires:now+9000,x:-12,z:18,radius:123,...extra}; f.step();
    },
    foreign() { saved = task; }, hold() {disk['local/panel-chunky-backup.json'] = {world:'world', id:'backup', expires:now+9000};}
  };
  f.step();
  return f;
}

test('joins pause immediately, quiet intervals restart, backup drains and cancellation keeps existing chunks', () => {
  const f = fixture();
  f.login(); f.request('plan'); f.step(75000);
  assert.deepEqual(f.calls, []);
  f.leave(); f.step(); f.step(59000); f.login(); f.leave(); f.step(); f.step(59000);
  assert.deepEqual(f.calls, []);
  f.step(); assert.deepEqual(f.calls, [['start','minecraft:overworld','circle',-12,18,123,123,'region']]);
  f.login(); assert.deepEqual(f.calls.at(-1), ['pause']);
  f.step(); assert.equal(f.status().job.phase, 'paused');
  f.step(65000); assert.equal(f.calls.length, 2);
  f.leave(); f.step(); f.step(60000); assert.deepEqual(f.calls.at(-1), ['resume']);
  f.hold(); f.step(); f.step(); assert.equal(f.status().backup, 'backup'); assert.equal(f.status().job.phase, 'paused');
  f.request('cancel','cancel-chunky',{id:'plan'}); assert.equal(f.status().job.phase, 'cancelled');
  assert.deepEqual(f.calls.at(-1), ['cancel saved']);
  f.step(90000); assert.equal(f.calls.length, 5);
});
test('servers without Chunky keep an explicit unavailable state and foreign paused tasks remain untouched', () => {
  const missing = fixture(false);
  missing.request('disabled'); missing.step(80000);
  assert.equal(missing.status().installed, false); assert.deepEqual(missing.calls, []);
  const foreign = fixture(); foreign.foreign(); foreign.request('no-adoption');
  assert.match(foreign.status().error, /已有/); assert.deepEqual(foreign.calls, []);
  const late = fixture(); late.request('waiting'); late.foreign(); late.step(60000);
  assert.equal(late.status().job.phase, 'error'); assert.deepEqual(late.calls, []);
});

function worldEditorFixture() {
  const elements = new Map();
  function byId(name) {
    if (!elements.has(name)) {
      let value = '';
      elements.set(name, {
        get value() { return value; },
        set value(next) { value = String(next); },
        get valueAsNumber() { return value === '' ? NaN : Number(value); },
        checked:false, dataset:{}, addEventListener() {}
      });
    }
    return elements.get(name);
  }
  byId('worldForm').elements = {namedItem:byId};
  const data = {world:{name:'一号世界',view:'8',simulation:'6',heap:{initialMiB:1024,maxMiB:2048},
    rules:{mode:'survival',difficulty:'normal',keepInventory:false}}, game:{online:true,managed:true,processActive:true,startedAt:1}};
  const calls = [];
  const ctx = vm.createContext({byId, panelData:data, profile:null, connected:true, hasCapability:() => true, managed:game => game.managed !== false,
    propertyChanges:() => ({}), propertyControls:new Map(), propertyNextRead:0, propertyData:undefined,
    postAction:async body => { calls.push(body.action); return {message:body.action}; },
    panelRequest:async () => ({ok:true,json:async () => data}), refreshState() {}});
  vm.runInContext(fs.readFileSync(require.resolve('../web/world.js'), 'utf8'), ctx);
  ctx.syncWorldDraft(data.world);
  return {ctx, data, byId, calls};
}

test('世界草稿跨轮询保留正在编辑的字段，跟随未改动的值，切换存档后需要放弃旧草稿', () => {
  const {ctx,data,byId} = worldEditorFixture();
  assert.equal(byId('heapInitial').value, '1');
  byId('viewDistance').value = 16;
  byId('keepInventory').checked = true;
  data.world.simulation = '7';
  ctx.syncWorldDraft(data.world);
  const {rules,startup,restart} = ctx.worldSavePlan();
  assert.equal(startup.view, 16);
  assert.equal(startup.simulation, 7);
  assert.equal(startup.heap, undefined);
  assert.equal(startup.action, 'save-distances');
  assert.equal(startup.saveOnly, true, '「保存」只写入设置，不重启');
  assert.equal(restart, undefined);
  assert.equal(rules.previous.keepInventory, false);
  assert.equal(rules.rules.keepInventory, true);
  assert.equal(Object.hasOwn(rules.rules, 'allowFlight'), false);
  const now = ctx.worldSavePlan(true).startup;
  assert.equal(now.fromOffline, false);
  assert.equal(Object.hasOwn(now, 'saveOnly'), false, '「保存并重启」走带回滚的重启');
  data.world.name = '二号世界';
  data.world.view = '12';
  ctx.syncWorldDraft(data.world);
  assert.equal(byId('viewDistance').value, '16');
  ctx.syncWorldDraft(data.world, true);
  assert.equal(ctx.hasWorldDraft(), false);
  assert.equal(byId('viewDistance').value, '12');
  assert.equal(byId('keepInventory').checked, false);
});

test('停服时内存只保存不开服，规则没有在线来源时不提交；只改属性也能保存并重启', () => {
  const {ctx,data,byId} = worldEditorFixture();
  data.game.online = data.game.processActive = false;
  ctx.syncWorldDraft(data.world);
  byId('heapMax').value = 3;
  const offline = ctx.worldSavePlan(true);
  assert.equal(offline.startup.action, 'save-startup');
  assert.equal(offline.startup.saveOnly, true, '停服时没有重启这一步');
  assert.equal(offline.startup.heap.maxMiB, 3072);
  assert.equal(offline.restart, undefined);
  assert.equal(offline.rules, undefined);
  data.game.online = data.game.processActive = true;
  ctx.syncWorldDraft(data.world, true);
  ctx.propertyChanges = () => ({motd:'新公告'});
  const plan = ctx.worldSavePlan(true);
  assert.deepEqual({...plan.properties}, {motd:'新公告'});
  assert.equal(plan.restart.action, 'restart-server');
});

test('保存并重启时先保存规则；重启前核对状态，失败时保留未完成的草稿', async () => {
  for (const secondStepFails of [false, true]) {
    const {ctx,data,byId,calls} = worldEditorFixture();
    byId('viewDistance').value = 15;
    byId('keepInventory').checked = true;
    const plan = ctx.worldSavePlan(true), snapshot = ctx.startupSnapshot(data);
    if (secondStepFails) ctx.panelRequest = async () => ({ok:true,json:async () => ({...data,world:{...data.world,name:'新世界'}})});
    const result = ctx.applyWorldPlan(plan, snapshot);
    if (secondStepFails) {
      await assert.rejects(result, /游戏规则已保存，存档或开服状态已变化/);
      assert.deepEqual(calls, ['save-rules']);
      assert.deepEqual([...ctx.changedWorldKeys()], ['viewDistance']);
    } else {
      assert.match((await result).message, /游戏规则已保存.*save-distances/);
      assert.deepEqual(calls, ['save-rules','save-distances']);
    }
  }
});

test('首次开服前只保存内存，已有存档使用属性时不带入过期的区块距离', () => {
  const {ctx, data, byId} = worldEditorFixture();
  ctx.profile = {edition:'java',capabilities:{properties:true}};
  data.world.beforeFirstStart = true;
  data.world.view = data.world.simulation = '';
  data.game.online = data.game.processActive = false;
  ctx.syncWorldDraft(data.world, true);
  byId('heapMax').value = 3;
  const fresh = ctx.worldSavePlan().startup;
  assert.equal(fresh.heap.maxMiB, 3072);
  assert.equal(fresh.beforeFirstStart, true);
  assert.equal(Object.hasOwn(fresh, 'view'), false);
  data.world.beforeFirstStart = false;
  data.world.view = '8';
  data.world.simulation = '6';
  const existing = ctx.worldSavePlan().startup;
  assert.equal(existing.saveOnly, true);
  assert.equal(Object.hasOwn(existing, 'simulation'), false);
});

test('同一个难度设置不随开停服搬家：运行中走游戏规则，停服时写入属性', () => {
  const {ctx, data, byId} = worldEditorFixture();
  ctx.profile = {edition:'java',capabilities:{properties:true}};
  ctx.propertyData = {revision:'r1',writeOnly:[],values:{difficulty:'hard',gamemode:'survival','allow-flight':'false','view-distance':'10','simulation-distance':'8'}};
  ctx.syncWorldDraft(data.world, true);
  assert.equal(byId('ruleDifficulty').value, 'normal', '运行中显示游戏里的当前值');
  byId('ruleDifficulty').value = 'peaceful';
  assert.equal(ctx.worldSavePlan().rules.rules.difficulty, 'peaceful');
  assert.equal(ctx.worldSavePlan().properties, undefined);
  data.game.online = data.game.processActive = false;
  ctx.syncWorldDraft(data.world);
  assert.equal(byId('ruleDifficulty').value, 'peaceful', '停服后草稿留在原处');
  const plan = ctx.worldSavePlan();
  assert.equal(plan.rules, undefined);
  assert.deepEqual({...plan.properties}, {difficulty:'peaceful'});
  byId('viewDistance').value = 12;
  assert.equal(ctx.worldSavePlan().properties['view-distance'], '12');
  assert.equal(ctx.worldSavePlan().startup, undefined, '视距由属性保存，不再走启动设置');
});
