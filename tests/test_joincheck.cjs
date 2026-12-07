const { test } = require('node:test');
const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { mkdtempSync, mkdirSync, writeFileSync, rmSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join } = require('node:path');
const { jarManifest, readClientLog, compareClient } = require('../web/joincheck.js');

const server = {minecraft:{name:'Minecraft', version:'1.21.1'}, neoforge:{name:'NeoForge', version:'21.1.265'},
  common:{name:'Common', version:'2'}, host_addon:{name:'Host add-on', version:'1'}};

test('separates confirmed network rejection, versions and one-sided mods', () => {
  const log = readClientLog(' Mod List:\n\tName Version (Mod Id)\n\n\tMinecraft 1.21.1 (minecraft)\n' +
    '\tNeoForge 21.1.248 (neoforge)\n\tRPG Style More Bosses 1.2 (rpg_style_more_bosses)\n\tCommon 1 (common)\n' +
    '[boot] ready\n[error] Channel [rpg_style_more_bosses:player_variables_sync] failed to connect: This channel is missing on the server side, but required on the client!\n');
  const result = compareClient(server, log, new Map());
  assert.equal(log.complete, true);
  assert.deepEqual(result.coreMismatch, ['NeoForge']);
  assert.match(result.channels[0], /rpg_style_more_bosses:player_variables_sync.*服务端缺少/);
  assert.deepEqual(result.differences, ['common · 客户端 1 · 服务端 2']);
  assert.deepEqual(result.clientOnly, ['RPG Style More Bosses（rpg_style_more_bosses）']);
  assert.deepEqual(result.serverOnly, ['Host add-on（host_addon）']);
});

test('partial logs and unrecognized versions never certify a matching client', () => {
  const log = readClientLog('[boot] ModLauncher running: args [--fml.neoForgeVersion, 21.1.248, --fml.mcVersion, 1.21.1]\n' +
    '[err] Channel [host_addon:sync] failed to connect: neoforge.network.negotiation.failure.missing.server.client');
  let result = compareClient(server, log, new Map());
  assert.equal(log.complete, false);
  assert.deepEqual(result.coreMismatch, ['NeoForge']);
  assert.deepEqual(result.serverOnly, []);
  assert.match(result.channels[0], /客户端缺少/);
  result = compareClient(server, log, new Map([['common',{name:'Common', version:null}]]));
  assert.deepEqual(result.unknown, ['common']);
  assert.deepEqual(result.differences, []);
  assert.deepEqual(result.serverOnly, ['Host add-on（host_addon）']);
});

test('reads the loader from the exported baseline and detects a different client loader', () => {
  const forge = {minecraft:{name:'Minecraft', version:'1.20.1'}, forge:{name:'Forge', version:'47.3.0'}};
  const log = readClientLog(' Mod List:\n  Minecraft 1.20.1 (minecraft)\n  Forge 47.3.0 (forge)\n[boot] ready');
  assert.equal(log.complete, true);
  assert.deepEqual(compareClient(forge, log, new Map()).coreMismatch, []);
  const mismatch = compareClient(server, log, new Map());
  assert.deepEqual(mismatch.coreMismatch, ['Minecraft', '加载器']);
  assert.ok(mismatch.versions.includes('加载器 · 客户端 Forge · 服务端 NeoForge'));
});

test('reads renamed compressed top-level JAR with multiple mod IDs and manifest version', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'mc-joincheck-'));
  t.after(() => rmSync(dir, {recursive:true, force:true}));
  mkdirSync(join(dir, 'META-INF'));
  const mods = ['[[mods]]', 'modId = "common"', 'version = "$' + '{file.jarVersion}"',
    '[[mods]]', 'modId = "second"', 'version = "1"'].join('\n');
  writeFileSync(join(dir, 'META-INF/neoforge.mods.toml'), mods);
  writeFileSync(join(dir, 'META-INF/MANIFEST.MF'), 'Manifest-Version: 1.0\r\nImplementation-Version: 2.1\r\n');
  const bytes = execFileSync('/usr/bin/zip', ['-q', '-', 'META-INF/neoforge.mods.toml', 'META-INF/MANIFEST.MF'], {cwd:dir});
  assert.deepEqual(await jarManifest(new File([bytes], '随便重命名.jar')),
    [{id:'common', name:'common', version:'2.1'}, {id:'second', name:'second', version:'1'}]);
  await assert.rejects(jarManifest(new Blob(['broken'])));
});
