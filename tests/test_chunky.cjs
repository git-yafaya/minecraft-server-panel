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
        checked:false, addEventListener() {}
      });
    }
    return elements.get(name);
  }
  byId('worldForm').elements = {namedItem:byId};
  const data = {world:{name:'一号世界',view:'8',simulation:'6',heap:{initialMiB:1024,maxMiB:2048},
    rules:{mode:'survival',difficulty:'normal',keepInventory:false}}, game:{online:true,managed:true,processActive:true}};
  const calls = [];
  const ctx = vm.createContext({byId, panelData:data, hasCapability:() => true, managed:game => game.managed !== false,
    postAction:async body => { calls.push(body.action); return {message:body.action}; },
    panelRequest:async () => ({ok:true,json:async () => data}), refreshState() {}});
  vm.runInContext(fs.readFileSync(require.resolve('../web/world.js'), 'utf8'), ctx);
  ctx.syncWorldDraft(data.world);
  return {ctx, data, byId, calls};
}

test('world drafts keep edited fields across polls, follow untouched values and discard an old world', () => {
  const {ctx,data,byId} = worldEditorFixture();
  assert.equal(byId('heapInitial').value, '1');
  byId('viewDistance').value = 16;
  byId('keepInventory').checked = true;
  data.world.simulation = '7';
  ctx.syncWorldDraft(data.world);
  const {rules,startup} = ctx.worldSavePlan();
  assert.equal(startup.view, 16);
  assert.equal(startup.simulation, 7);
  assert.equal(startup.heap.initialMiB, 1024);
  assert.equal(startup.fromOffline, false);
  assert.equal(rules.previous.keepInventory, false);
  assert.equal(rules.rules.keepInventory, true);
  assert.equal(Object.hasOwn(rules.rules, 'allowFlight'), false);
  data.world.name = '二号世界';
  data.world.view = '12';
  ctx.syncWorldDraft(data.world);
  assert.equal(byId('viewDistance').value, '16');
  ctx.syncWorldDraft(data.world, true);
  assert.equal(ctx.hasWorldDraft(), false);
  assert.equal(byId('viewDistance').value, '12');
  assert.equal(byId('keepInventory').checked, false);
});

test('saving rules and startup confirms rules first and preserves the startup draft on a partial failure', async () => {
  for (const secondStepFails of [false, true]) {
    const {ctx,data,byId,calls} = worldEditorFixture();
    byId('viewDistance').value = 15;
    byId('keepInventory').checked = true;
    const plan = ctx.worldSavePlan(), snapshot = ctx.startupSnapshot(data);
    if (secondStepFails) ctx.panelRequest = async () => ({ok:true,json:async () => ({...data,world:{...data.world,name:'新世界'}})});
    const result = ctx.applyWorldPlan(plan, snapshot);
    if (secondStepFails) {
      await assert.rejects(result, /游戏规则已保存，启动设置未完成/);
      assert.deepEqual(calls, ['save-rules']);
      assert.deepEqual([...ctx.changedWorldKeys()], ['viewDistance']);
    } else {
      assert.match((await result).message, /save-rules.*save-startup/);
      assert.deepEqual(calls, ['save-rules','save-startup']);
    }
  }
});

test('首次开服前只保存内存，已有存档的属性编辑也不会带入过期的区块距离', () => {
  const {ctx, data, byId} = worldEditorFixture();
  ctx.profile = {edition:'java',capabilities:{properties:true}};
  byId('heapMax').value = 3;
  data.world.beforeFirstStart = true;
  data.world.view = data.world.simulation = '';
  data.game.online = data.game.processActive = false;
  const fresh = ctx.worldSavePlan().startup;
  assert.equal(fresh.heap.maxMiB, 3072);
  assert.equal(fresh.beforeFirstStart, true);
  assert.equal(Object.hasOwn(fresh, 'view'), false);
  data.world.beforeFirstStart = false;
  data.world.view = '8';
  data.world.simulation = '6';
  const existing = ctx.worldSavePlan().startup;
  assert.equal(existing.fromOffline, true);
  assert.equal(Object.hasOwn(existing, 'simulation'), false);
});
