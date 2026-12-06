const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

test('flight compatibility inherits startup settings and applies explicit world overrides', () => {
  let diskValue, override, allowed = true, metadataSaves = 0, reads = 0;
  const disk = {
    getCompound() { return this; },
    contains:() => diskValue !== undefined, getBoolean:() => diskValue
  };
  const context = {
    Java:{loadClass:() => ({fromNamespaceAndPath:() => 'mc_panel:settings', create:() => ({}),
      readCompressed(file) {
        assert.equal(file, 'world/data/command_storage_mc_panel.dat');
        reads++;
        return disk;
      }})},
    LevelEvents:{afterExplosion() {}}, ServerEvents:{tick() {}}
  };
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, '..', 'bridges', 'player_network.js'), 'utf8'), context);
  const changes = [];
  const settings = {
    contains:(key, type) => key === 'allowFlight' && type === 1 && override !== undefined,
    getBoolean:() => override
  };
  const server = {
    getCommandStorage:() => ({get:() => settings}),
    isFlightAllowed:() => allowed,
    getWorldPath:() => ({normalize:() => 'world'}),
    overworld:() => ({getDataStorage:() => ({save() { metadataSaves++; }})}),
    setFlightAllowed(value) { allowed = value; changes.push(value); }
  };
  context.panelApplyFlight(server);
  assert.equal(reads, 0);
  override = false;
  context.panelApplyFlight(server);
  context.panelApplyFlight(server);
  assert.equal(metadataSaves, 1);
  diskValue = false;
  context.panelApplyFlight(server);
  assert.equal(vm.runInNewContext('panelSavedFlight', context), false);
  const confirmedReads = reads;
  context.panelApplyFlight(server);
  assert.equal(reads, confirmedReads);
  override = true;
  context.panelApplyFlight(server);
  assert.equal(metadataSaves, 2);
  assert.deepEqual(changes, [false, true]);
});
