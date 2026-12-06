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
