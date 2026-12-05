'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const {existsSync} = require('node:fs');
const {tmpdir} = require('node:os');
const path = require('node:path');
const net = require('node:net');
const exec = require('node:util').promisify(require('node:child_process').execFile);

const arch = process.arch === 'x64' ? 'amd64' : process.arch;
const archive = path.join(__dirname, 'dist', 'MC-Server-Panel-macOS-' + arch + '.zip');
async function freePort() {
  const server = net.createServer();
  await new Promise((resolve, reject) => server.once('error', reject).listen(0, '127.0.0.1', resolve));
  const port = server.address().port;
  await new Promise(resolve => server.close(resolve));
  return port;
}

test('macOS 分发包能绑定、退出并换服，保留各服数据', {
  skip: process.platform !== 'darwin' || !existsSync(archive) ? '先在本机打包' : false
}, async t => {
  const tmp = await fs.realpath(await fs.mkdtemp(path.join(tmpdir(), 'mc-panel-release-')));
  const dir = path.join(tmp, 'MC-Server-Panel');
  const port = await freePort();
  const env = {...process.env, MC_PANEL_HOME:path.join(tmp, '设置'), MC_PANEL_PORT:String(port),
    MC_PANEL_NO_OPEN:'1', SCREENDIR:path.join(tmp, 'screens')};
  await fs.mkdir(env.SCREENDIR, {mode:0o700});
  const launch = (name, ...args) => exec(path.join(dir, name + '.command'), args, {env});
  t.after(async () => {
    if (existsSync(path.join(dir, '退出面板.command'))) await launch('退出面板');
    await fs.rm(tmp, {recursive:true, force:true});
  });
  await exec('/usr/bin/ditto', ['-x', '-k', archive, tmp]);
  const url = 'http://127.0.0.1:' + port;
  const first = path.join(tmp, '第一份 服务端'), second = path.join(tmp, '第二份 服务端');
  for (const game of [first, second]) {
    await fs.mkdir(path.join(game, 'world'), {recursive:true});
    await fs.writeFile(path.join(game, 'world', 'level.dat'), require('node:zlib').gzipSync(Buffer.from([10, 0, 0, 0])));
    await fs.writeFile(path.join(game, 'ops.json'), '[]');
    await fs.writeFile(path.join(game, 'start.sh'), 'exit 0\n');
    await fs.writeFile(path.join(game, 'server.properties'),
      'level-name=world\nview-distance=16\nsimulation-distance=12\nserver-port=' + await freePort() + '\n');
  }
  await assert.rejects(launch('绑定服务端', path.join(first, 'world')), /server.properties/);
  await launch('绑定服务端', first);
  await launch('启动面板');
  const get = async route => (await fetch(url + route)).json();
  assert.equal((await get('/api/binding')).game, first);
  await assert.rejects(launch('绑定服务端', second), /当前面板正在管理/);
  const settings = (await get('/api/routes')).settings;
  settings.title = '第一份服务端的入口';
  const saved = await fetch(url + '/api/routes', {method:'POST', headers:{Origin:url, 'Content-Type':'application/json'}, body:JSON.stringify(settings)});
  assert.equal(saved.status, 200);
  for (const [game, title] of [[second, '联机入口'], [first, settings.title]]) {
    await launch('退出面板');
    await launch('绑定服务端', game);
    await launch('启动面板');
    assert.equal((await get('/api/binding')).game, game);
    assert.equal((await get('/api/routes')).settings.title, title);
  }
});
