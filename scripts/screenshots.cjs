'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const {execFile} = require('node:child_process');
const {promisify} = require('node:util');
const fixture = require('./screenshot-fixture.cjs');

const exec = promisify(execFile);
const root = path.resolve(__dirname, '..');
const web = path.join(root, 'web');
const output = path.join(root, 'docs', 'images');
const scenes = ['overview', 'console', 'new-server', 'backups'];
const chrome = process.env.CHROME_BIN || [
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/chromium', '/usr/bin/google-chrome',
  path.join(process.env.ProgramFiles || '', 'Google/Chrome/Application/chrome.exe')
].find(file => fs.existsSync(file));

// 注入到真实页面，在对应内容出现后通知本地截图进程。
function preparePage(scene) {
  localStorage.setItem('mc-panel-theme', 'light');
  const report = message => navigator.sendBeacon('/capture?' + new URLSearchParams({scene, message}));
  window.addEventListener('error', event => report(event.message || '页面资源加载失败'), true);
  window.addEventListener('unhandledrejection', event => report(String(event.reason)));
  const get = id => document.getElementById(id);
  function ready() {
    if (scene === 'new-server') {
      if (!get('createDialog').open && get('createSetup').getClientRects().length) get('createSetup').click();
      return get('createDialog').open && !get('createType').hidden && get('createPaper').checked &&
        get('createSteps').querySelector('button').getAttribute('aria-current') === 'step' && !get('createNext').disabled;
    }
    if (get('workspace').dataset.view !== scene || get('status').textContent !== '运行中' || !get('connectionIssue').hidden) return false;
    if (scene === 'backups') return get('backupList').querySelectorAll('button:not(:disabled)').length === 3;
    if (scene === 'console') return get('lines').lastElementChild?.textContent.includes('东边可以过河了。');
    return document.querySelectorAll('.trend-line[d*="L"]').length === 4 &&
      get('dashboardPlayerList').children.length === 4 && get('dashboardLogList').querySelector('.entry') &&
      get('entryList').textContent.includes('play.example.com') && get('entryList').querySelector('[data-state="up"]');
  }
  window.addEventListener('load', async () => {
    await document.fonts.ready;
    const timer = setInterval(() => {
      if (!ready()) return;
      clearInterval(timer);
      document.documentElement.dataset.capture = 'ready';
      report('ready');
    }, 100);
  });
}

async function main() {
  if (!chrome) throw Error('未找到 Chrome，请通过 CHROME_BIN 指定可执行文件。');
  const index = await fs.promises.readFile(path.join(web, 'index.html'), 'utf8');
  const mime = {'.js':'text/javascript', '.css':'text/css', '.png':'image/png'};
  const build = path.join(root, '.build');
  await fs.promises.mkdir(build, {recursive:true});
  const temp = await fs.promises.mkdtemp(path.join(build, 'screenshots-'));
  let scene, ready, failure;
  const server = http.createServer(async (req, res) => {
    try {
      const url = new URL(req.url, 'http://localhost');
      if (url.pathname === '/') {
        res.setHeader('Content-Type', 'text/html; charset=utf-8');
        const script = '<script>(' + preparePage.toString() + ')(' + JSON.stringify(scene) + ')</script>';
        return res.end(index.replace('<head>', () => '<head>' + script));
      }
      if (url.pathname === '/capture' && req.method === 'POST' && url.searchParams.get('scene') === scene) {
        const message = url.searchParams.get('message');
        if (message === 'ready') ready = true;
        else failure = message;
        res.writeHead(204).end();
        return;
      }
      const data = fixture(url, scene);
      if (data !== undefined) {
        res.setHeader('Content-Type', 'application/json');
        return res.end(JSON.stringify(data));
      }
      if (/^\/[\w-]+\.(js|css|png)$/.test(url.pathname)) {
        const body = await fs.promises.readFile(path.join(web, url.pathname.slice(1)));
        res.setHeader('Content-Type', mime[path.extname(url.pathname)]);
        return res.end(body);
      }
      if (url.pathname.startsWith('/api/')) failure = '未提供截图接口 ' + url.pathname;
      res.writeHead(404).end();
    } catch (error) {
      failure = error.message;
      res.writeHead(500).end();
    }
  });
  try {
    await new Promise((resolve, reject) => server.once('error', reject).listen(0, '127.0.0.1', resolve));
    const origin = 'http://127.0.0.1:' + server.address().port;
    for (scene of scenes) {
      const file = path.join(temp, scene + '.png');
      try {
        for (const scale of [2, 1]) {
          ready = false; failure = '';
          const profile = path.join(temp, scene + '-' + scale);
          await fs.promises.rm(file, {force:true});
          await exec(chrome, ['--headless', '--hide-scrollbars', '--window-size=1280,800',
            '--force-device-scale-factor=' + scale, '--virtual-time-budget=8000',
            '--no-first-run', '--no-default-browser-check', '--disable-background-networking', '--no-proxy-server',
            '--user-data-dir=' + profile, '--screenshot=' + file,
            origin + '/#' + (scene === 'new-server' ? 'overview' : scene)], {timeout:45000});
          assert.ok(!failure && ready, failure || '页面未报告就绪');
          const png = await fs.promises.readFile(file);
          assert.ok(png.subarray(0, 8).equals(Buffer.from([137,80,78,71,13,10,26,10])), 'Chrome 未生成 PNG');
          if (png.length <= 1500000) break;
          if (scale === 1) throw Error('降至 1 倍后仍超过 1.5 MB');
        }
      } catch (error) {
        throw Error(scene + '.png：' + error.message);
      }
    }
    await fs.promises.mkdir(output, {recursive:true});
    for (const name of scenes) {
      await fs.promises.rename(path.join(temp, name + '.png'), path.join(output, name + '.png'));
      console.log('docs/images/' + name + '.png');
    }
  } finally {
    await new Promise(resolve => server.close(resolve));
    await fs.promises.rm(temp, {recursive:true, force:true});
  }
}

main().catch(error => { console.error(error.message); process.exitCode = 1; });
