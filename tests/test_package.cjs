'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const net = require('node:net');
const {execFile, spawn} = require('node:child_process');
const exec = require('node:util').promisify(execFile);
const delay = require('node:timers/promises').setTimeout;

async function freePort(preferred = 0) {
  const server = net.createServer();
  await new Promise((resolve, reject) => server.once('error', reject).listen(preferred, '127.0.0.1', resolve));
  const port = server.address().port;
  await new Promise(resolve => server.close(resolve));
  return port;
}

async function waitFor(check, message) {
  const deadline = Date.now() + 8000;
  while (Date.now() < deadline) {
    if (await check()) return;
    await delay(100);
  }
  assert.fail(message);
}

test('分发包首次接入、同窗口换服、退出后重开，按自定义和系统默认目录保存各服数据', async t => {
  const tmp = await fs.realpath(await fs.mkdtemp(path.join(tmpdir(), 'mc-panel-release-')));
  const dir = path.join(tmp, 'MC-Server-Panel');
  let child, running = false;
  t.after(async () => {
    try { await stop(); }
    finally { await fs.rm(tmp, {recursive:true, force:true}); }
  });

  const mac = process.platform === 'darwin', windows = process.platform === 'win32';
  let archive = process.env.MC_PANEL_TEST_ARCHIVE;
  if (!archive) {
    const script = mac ? 'scripts/package-macos.sh' : 'scripts/package.sh';
    const {stdout} = await exec('bash', [script, tmp.split(path.sep).join('/')], {cwd:path.join(__dirname, '..')});
    archive = path.join(tmp, path.basename(stdout.trim()));
  }
  await exec('go', ['run', './tests/check_package_zip.go', path.resolve(archive)], {cwd:path.join(__dirname, '..')});
  if (mac) await exec('/usr/bin/ditto', ['-x', '-k', archive, tmp]);
  else if (windows) await exec('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command',
    'Expand-Archive -LiteralPath $env:MC_PANEL_TEST_ARCHIVE -DestinationPath . -ErrorAction Stop'],
    {cwd:tmp, env:{...process.env, MC_PANEL_TEST_ARCHIVE:path.resolve(archive)}});
  else {
    await exec('unzip', ['-q', archive, '-d', tmp]);
    await fs.access(path.join(dir, 'start-panel.sh'), fs.constants.X_OK);
  }
  for (const file of ['使用说明.md', '可选桥接/panel_player_network.js', '可选桥接/panel_rank_bridge.js', '可选桥接/panel_chunky.js']) {
    assert.ok((await fs.stat(path.join(dir, file))).isFile(), file);
  }

  const port = await freePort(Number(process.env.MC_PANEL_TEST_PORT) || 0);
  const url = 'http://127.0.0.1:' + port;
  const home = path.join(tmp, '用户'), customHome = path.join(tmp, '设置');
  const inherited = windows ? Object.fromEntries(Object.entries(process.env).map(([key, value]) => [key.toUpperCase(), value])) : process.env;
  const env = {...inherited, HOME:home, USERPROFILE:home, XDG_CONFIG_HOME:path.join(home, 'xdg'),
    APPDATA:path.join(home, 'Roaming'), LOCALAPPDATA:path.join(home, 'Local'),
    MC_PANEL_HOME:customHome, MC_PANEL_PORT:String(port),
    MC_PANEL_NO_OPEN:'1', SCREENDIR:path.join(tmp, 'screens')};
  delete env.MC_PANEL_BINARY;
  await fs.mkdir(home, {mode:0o700});
  await fs.mkdir(env.SCREENDIR, {mode:0o700});
  const get = async route => {
    const response = await fetch(url + route, {signal:AbortSignal.timeout(3000)});
    assert.equal(response.status, 200, route);
    return response.json();
  };
  const post = (route, body, active) => fetch(url + route, {method:'POST', signal:AbortSignal.timeout(5000),
    headers:{Origin:url, 'Content-Type':'application/json', 'X-MC-Instance':encodeURIComponent(active)},
    body:JSON.stringify(body)});
  const request = async (route, body, active) => {
    const response = await post(route, body, active);
    const data = await response.json();
    assert.equal(response.status, 200, data.error);
    return data;
  };

  const launcher = windows ? 'powershell.exe' : path.join(dir, mac ? '启动面板.command' : 'start-panel.sh');
  const launchArgs = windows ? ['-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', path.join(dir, 'start-panel.ps1')] : [];
  async function start() {
    if (mac) await exec(launcher, [], {env});
    else {
      child = spawn(launcher, launchArgs, {env, stdio:'ignore'});
      let launchError;
      child.on('error', error => { launchError = error; });
      try {
        await waitFor(async () => {
          if (launchError) throw launchError;
          assert.equal(child.exitCode, null, '启动器在面板就绪前已退出');
          try { return (await get('/api/binding')).pid > 0; } catch { return false; }
        }, '发行包未启动面板');
      } catch (error) {
        if (child.pid && child.exitCode === null) {
          if (windows) await exec('taskkill', ['/PID', String(child.pid), '/T', '/F']);
          else child.kill();
        }
        throw error;
      }
    }
    running = true;
  }
  async function stop() {
    if (!running) return;
    if (mac) await exec(path.join(dir, '退出面板.command'), [], {env});
    else {
      const binding = await get('/api/binding');
      process.kill(binding.pid);
      await waitFor(() => child.exitCode !== null || child.signalCode, '面板未能退出');
    }
    running = false;
  }
  async function choose(game) {
    const file = mac ? path.join(dir, '绑定服务端.command') : launcher;
    const {stdout} = await exec(file, [...launchArgs, game], {env, timeout:10000});
    const result = new URL(stdout.match(/http:\/\/127\.0\.0\.1:\d+\S*/)[0]);
    assert.equal(result.searchParams.get('setup'), '1');
    assert.equal(result.searchParams.get('dir'), game);
  }
  const first = path.join(tmp, '第一份 # 服务端'), second = path.join(tmp, '第二份 服务端');
  const entry = windows ? 'start.cmd' : 'start.sh';
  for (const game of [first, second]) {
    await fs.mkdir(path.join(game, 'world'), {recursive:true});
    await fs.writeFile(path.join(game, 'ops.json'), '[]');
    await fs.writeFile(path.join(game, entry), windows ? '@exit /b 0\r\n' : 'exit 0\n');
    await fs.writeFile(path.join(game, 'server.properties'),
      'level-name=world\nserver-port=' + await freePort() + '\n');
  }
  async function confirm(game, name, active, panelHome = customHome) {
    const profile = await request('/api/instances/inspect', {dir:game}, active);
    assert.equal(profile.confirmed, false);
    assert.equal(profile.entry, entry);
    const selected = await request('/api/instances/select', {dir:game, entry:profile.entry,
      name, packName:'', packVersion:''}, active);
    assert.equal(selected.active, game);
    const binding = await get('/api/binding');
    assert.equal(binding.game, game);
    assert.equal(path.dirname(path.dirname(binding.database)), path.join(panelHome, 'history'));
    assert.equal(path.basename(binding.database), 'performance.sqlite3');
    assert.ok((await fs.stat(binding.database)).isFile());
    assert.equal(binding.backups, path.join(game, '.mc-panel', '存档恢复点'));
  }

  await start();
  const unbound = await get('/api/binding');
  assert.ok(unbound.pid > 0 && unbound.canQuit);
  assert.equal(unbound.game, '');
  assert.deepEqual((await get('/api/instances')).recent, []);
  if (mac) {
    const {stdout} = await exec(path.join(dir, '绑定服务端.command'), [], {env});
    assert.ok(stdout.includes(url + '/?setup=1'));
  }
  await stop();
  await start();
  const pid = (await get('/api/binding')).pid;
  await choose(first);
  assert.equal((await get('/api/binding')).game, '');
  assert.equal((await post('/api/instances/inspect', {dir:path.join(first, 'missing')}, '')).status, 400);
  const empty = path.join(first, 'world');
  const noEntry = await request('/api/instances/inspect', {dir:empty}, '');
  assert.deepEqual(noEntry.entries, []);
  assert.equal((await post('/api/instances/select', {dir:empty, entry:'', name:'空目录', packName:'', packVersion:''}, '')).status, 400);
  assert.equal((await post('/api/instances/select', {dir:first}, '')).status, 400);
  await confirm(first, '第一台', '');

  const settings = (await get('/api/routes')).settings;
  settings.title = '第一份服务端的入口';
  await request('/api/routes', settings, first);
  await choose(second);
  assert.equal((await get('/api/binding')).game, first);
  await confirm(second, '第二台', first);
  assert.equal((await get('/api/binding')).pid, pid);
  assert.equal((await post('/api/routes', settings, first)).status, 412);
  assert.equal((await get('/api/routes')).settings.title, '联机入口');

  await stop();
  await start();
  assert.equal((await get('/api/binding')).game, second);
  const instances = await get('/api/instances');
  assert.deepEqual(instances.recent, [{dir:second, name:'第二台'}, {dir:first, name:'第一台'}]);
  assert.equal((await request('/api/instances/select', {dir:first}, second)).active, first);
  assert.equal((await get('/api/routes')).settings.title, settings.title);
  async function files(game) {
    const values = {};
    for (const name of (await fs.readdir(game, {recursive:true})).sort()) {
      const file = path.join(game,name);
      const stat = await fs.stat(file);
      if (!stat.isFile()) values[name] = null;
      else if (!stat.size) values[name] = Buffer.alloc(0); // 空的 panel.lock 在 Windows 上仍受字节范围锁保护。
      else values[name] = await fs.readFile(file);
    }
    return values;
  }
  for (const [game,name,next] of [[first,'第一台',second],[second,'第二台','']]) {
    const before = await files(game);
    assert.equal((await request('/api/instances/remove',{name},game)).active,next);
    assert.deepEqual(await files(game),before);
  }
  assert.deepEqual((await get('/api/instances')).recent,[]);
  assert.equal((await request('/api/instances/inspect',{dir:first},'')).confirmed,false);

  await stop();
  delete env.MC_PANEL_HOME;
  const defaultHome = {
    darwin:path.join(home, 'Library', 'Application Support', 'MC Server Panel'),
    linux:path.join(env.XDG_CONFIG_HOME, 'mc-panel'),
    win32:path.join(env.LOCALAPPDATA, 'MC Server Panel')
  }[process.platform];
  await start();
  assert.equal((await get('/api/binding')).game, '');
  await confirm(first, '系统默认目录', '', defaultHome);
});
