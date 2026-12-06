const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const http = require('node:http');
const {execFile} = require('node:child_process');
const {promisify} = require('node:util');

const webDir = path.join(__dirname, '..', 'web');
const chrome = process.env.CHROME_BIN || [
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/chromium', '/usr/bin/google-chrome',
  path.join(process.env.ProgramFiles || '', 'Google/Chrome/Application/chrome.exe')
].find(file => fs.existsSync(file));

// 用游戏服替身提供线上状态，所有操作请求都留在测试页面。
function fakeServer() {
  const world = {name:'test_world', directory:'/test/合成服务端', view:'16', simulation:'12', heap:{initialMiB:4096,maxMiB:8192},
    hostMiB:16384, busy:false, rules:{mode:'survival',difficulty:'hard',keepInventory:true}};
  const state = {world, game:{online:true,managed:true,processActive:true,count:0,limit:7,names:[],performance:{}},
    identity:{name:'Test',software:'NeoForge'}, ops:[], ranks:{members:[],profiles:{},catalog:{},ready:false},
    maintenance:{phase:'idle'}, emptyBackup:{phase:'idle'}, backups:{points:[]}, chunky:{ready:false},
    compatibility:{edition:'java',entry:'run.sh',capabilities:{players:true,worlds:true,startup:true,rules:true,ranks:true,
      chunky:true,profile:true,joinCheck:true,routesProbe:true,restore:true}}};
  const requests = [], errors = [];
  window.addEventListener('error', event => errors.push(event.message));
  window.addEventListener('unhandledrejection', event => errors.push(String(event.reason)));
  let polls = 0;
  window.fetch = async (url, options) => {
    requests.push(url);
    if (url.startsWith('/api/state')) {
      if (window.testDisconnected) return Response.json({error:'模拟状态读取失败'}, {status:503});
      const count = ++polls === 1 ? 400 : 1;
      const data = {...state,log:{cursor:String(polls), reset:polls===1,
        lines:Array.from({length:count},(_,i)=>'Log [x+] '+polls+' '+i)}};
      const query = new URL(url,location.origin).searchParams;
      if (query.get('access') === '0') { delete data.ops; delete data.ranks; }
      if (query.get('backups') !== '1') { delete data.backups; delete data.emptyBackup; delete data.chunky; }
      return Response.json(data);
    }
    if (url === '/api/action' && options.method === 'POST') {
      await new Promise(r=>setTimeout(r,70));
      return Response.json({error:'测试失败'},{status:503});
    }
    if (url.startsWith('/api/performance')) return Response.json({samples:[],warnings:[],warningCount:0,profiles:[],interval:15,now:Date.now()});
    if (url === '/api/probe') return Response.json({address:'mc.example.invalid:25565',online:true,ms:20,checked:Date.now()});
    const routes = {settings:{revision:1,title:'测试入口',note:'',entries:[{id:'test',name:'测试',address:'mc.example.invalid:25565'}]},
      frpSupported:window.testFrpSupported !== false};
    if (!url.includes('frp=0')) routes.frp = {clients:[],checked:1};
    return Response.json(routes);
  };
  window.fixture = {state,requests,errors};
}

async function checkInteractions() {
  const get = id => document.getElementById(id);
  const wait = ms => new Promise(resolve => setTimeout(resolve,ms));
  const check = (ok, message) => { if (!ok) throw Error(message); };
  const navigate = async hash => { location.hash = hash; await wait(60); };
  const visible = element => Boolean(element?.getClientRects().length);
  try {
    const {state,requests,errors} = window.fixture;
    await wait(40);
    check(get('workspace').dataset.view === 'overview' && get('overviewWorld').textContent === 'test_world','默认首页应展示已绑定存档');
    check(requests.find(url => url.startsWith('/api/state')).includes('access=0'), '概览不应加载管理员完整目录');
    check(requests.includes('/api/routes?frp=0') && !requests.includes('/api/routes'),'默认收起时不应采集本机 FRP');
    const relays = get('refreshFrp').closest('details');
    relays.open = true; await wait(30);
    check(requests.includes('/api/routes') && get('frpChecked').textContent.includes('本机检测于'),'展开本机 FRP 应立即读取');
    relays.open = false;
    get('mainContent').querySelector('a[href="#overview?section=setup"]').click(); await wait(60);
    check(visible(get('bindingEntry')) && get('bindingEntry').textContent === 'run.sh','接入信息应显示真实启动入口');
    check(document.activeElement === get('viewTitle'),'切换工作分区应移动键盘焦点');
    await navigate('console');
    const lines = get('lines');
    const retained = lines.children[300]; await wait(1600);
    check(lines.contains(retained),'追加一条日志不应重建保留的 399 行');
    lines.scrollTop = 80; lines.dispatchEvent(new Event('scroll'));
    check(get('pauseLog').checked, '阅读历史应暂停滚动');
    const text = lines.firstElementChild.textContent;
    await wait(1650);
    check(lines.scrollTop === 80 && lines.firstElementChild.textContent === text, '轮询改变了历史日志');
    get('logBottom').click();
    check(get('follow').checked && lines.scrollTop > 80, '回到底部应跟随最新');
    get('search').value='[x+]'; get('search').dispatchEvent(new Event('input')); await wait(200);
    check(lines.querySelector('mark')?.textContent === '[x+]', '搜索须按字面高亮');
    await navigate('world');
    const distance = get('viewDistance');
    distance.value='21'; distance.dispatchEvent(new Event('input',{bubbles:true}));
    state.world.simulation='10'; await wait(1650);
    check(distance.value==='21' && get('simulationDistance').value==='10', '轮询覆写了启动设置草稿');
    get('discardStartup').click();
    check(distance.value==='16' && get('saveDistances').disabled, '放弃修改应恢复最新设置');
    await navigate('world?section=backups'); await wait(1550);
    check(visible(get('backupWorld')) && !visible(get('ruleForm')), '备份与维护应只显示对应的控件');
    get('backupWorld').click();
    check(get('backupWorld').getAttribute('aria-busy')==='true','提交期间应显示进行中');
    await wait(120);
    check(!get('backupWorld').disabled && get('notice').getAttribute('role')==='alert','失败后应立即能重试');
    get('newWorld').closest('details').open = true; get('newWorld').click();
    check(get('confirmDialog').open && get('confirmAccept').disabled,'新档须输入当前存档名');
    get('confirmCancel').click();
    await navigate('console');
    get('editEntries').click(); get('editEntryTitle').value='新标题';
    get('closeEntries').click(); get('confirmCancel').click(); await Promise.resolve();
    check(get('entryDialog').open && get('editEntryTitle').value==='新标题','取消放弃时应保留输入');
    get('closeEntries').click(); get('confirmAccept').click(); await wait(50);
    check(!get('entryDialog').open,'连续确认应只关闭本次编辑');
    state.game.managed = false; await wait(1550);
    check(get('sendCommand').disabled && get('commandHint').textContent.includes('原控制台'),'外部运行的游戏服应解释怎样接管');
    await navigate('overview');
    check(document.querySelector('[data-power="stop-server"]').disabled,'外部进程不能从面板停服');
    const probes = requests.filter(url => url === '/api/probe').length;
    state.game.managed = true;
    state.compatibility = {edition:'bedrock',entry:'bedrock_server',capabilities:{}};
    window.testFrpSupported = false;
    await wait(1550);
    check(!visible(document.querySelector('.view-nav a[href="#world"]')) && !visible(get('playerCount')), '基岩版不应出现 Java 存档和玩家管理');
    check(!visible(document.querySelector('.probe')) && !visible(get('exportJoinCheck')), '基岩版不应显示 Java 入口测速和模组自检');
    check(!visible(relays), '不提供本机 FRP 检测的平台不应展示其入口');
    await navigate('world?section=backups');
    check(get('workspace').dataset.view === 'setup' && get('bindingEdition').textContent === '基岩版','不支持的旧深链应说明本服能力');
    await navigate('console');
    check(!visible(get('preset')) && !get('sendCommand').disabled,'基岩服仍可手动发送命令');
    check(requests.filter(url => url === '/api/probe').length === probes,'基岩版不应发送 Java 探测');
    state.compatibility = {edition:'custom',entry:'velocity.jar',capabilities:{players:true,routesProbe:true}};
    state.game.names=['Alex']; state.game.count=1; await wait(1550);
    await navigate('access');
    check(get('playersNav').textContent==='玩家' && visible(get('playerCount')) && !visible(get('adminCard')),'代理可显示名单但不能展示 Java OP');
    get('players').querySelector('.player-link').click();
    check(visible(get('playerLogs')) && !visible(get('playerCommand')), '代理玩家操作只展示适用项');
    get('playerClose').click(); await navigate('console');
    window.testDisconnected = true; await wait(1550);
    check(visible(get('connectionIssue')) && get('connectionIssue').textContent.includes('模拟状态读取失败') && get('sendCommand').disabled,'读取失败应显示原因并锁定命令');
    window.testDisconnected = false; state.compatibility.edition = 'custom';
    state.game.online = state.game.processActive = state.game.managed = false; await wait(1550);
    await navigate('overview');
    check(!visible(get('connectionIssue')) && !document.querySelector('[data-power="start-server"]').disabled,'恢复连接后应能启动自定义服务端');
    delete state.compatibility; await wait(1550);
    check(visible(document.querySelector('.view-nav a[href="#world"]')), '旧版状态应保留原 Java 面板入口');
    await navigate('access');
    check(requests.at(-1).includes('access=1') && get('adminCard').getAttribute('aria-busy') === 'false', '进入 Java 权限页应立即读取管理员数据');
    Object.defineProperty(document,'hidden',{configurable:true,value:true});
    document.dispatchEvent(new Event('visibilitychange'));
    const hiddenCount = requests.length; await wait(1800);
    check(requests.length === hiddenCount, '后台页签不应持续请求状态或入口');
    delete document.hidden; document.dispatchEvent(new Event('visibilitychange')); await wait(30);
    check(requests.length > hiddenCount,'回到面板应立即重新同步');
    check(!errors.length, '浏览器错误 ' + errors.join(' / '));
    document.body.dataset.testResult = 'passed';
  } catch (error) { document.body.dataset.testResult = error.message; }
}

test('Chromium 通过概览、接入能力、控制台与备份流程并保护草稿', {skip:!chrome && '未安装 Chromium，可用 CHROME_BIN 指定'}, async t => {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(),'mc-panel-ui-test-'));
  t.after(()=>fs.rmSync(profile,{recursive:true,force:true}));
  const server = http.createServer((req,res) => {
    const url = req.url;
    if (url === '/') {
      res.setHeader('Content-Type','text/html; charset=utf-8');
      return res.end(fs.readFileSync(path.join(webDir,'index.html'),'utf8')
        .replace('<script defer', '<script src="/fixture.js"></script><script defer')
        .replace('</head>','<script defer src="/check.js"></script></head>'));
    }
    if (!/^\/[\w.]+$/.test(url)) { res.writeHead(404); return res.end(); }
    if (url === '/favicon.png') { res.setHeader('Content-Type','image/png'); return res.end(fs.readFileSync(path.join(webDir,'favicon.png'))); }
    res.setHeader('Content-Type',url.endsWith('.css')?'text/css':'application/javascript');
    if (url === '/fixture.js') return res.end('('+fakeServer+')()');
    if (url === '/check.js') return res.end('('+checkInteractions+')()');
    const file = path.join(webDir,url.slice(1));
    if (['.js','.css'].includes(path.extname(file)) && fs.existsSync(file)) return res.end(fs.readFileSync(file));
    res.writeHead(404); res.end();
  });
  await new Promise(resolve => server.listen(0,'127.0.0.1',resolve));
  t.after(()=>new Promise(resolve=>server.close(resolve)));
  const {stdout} = await promisify(execFile)(chrome,['--headless','--disable-gpu','--no-first-run','--disable-background-networking',
    '--user-data-dir='+profile,'--virtual-time-budget=26000','--dump-dom','http://127.0.0.1:'+server.address().port+'/'],
    {timeout:25000,maxBuffer:4*1024*1024});
  assert.equal(stdout.match(/data-test-result="([^"]*)"/)?.[1],'passed');
});
