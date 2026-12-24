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
    crashRestart:{enabled:true}, maintenance:{phase:'idle'}, emptyBackup:{phase:'idle'}, backups:{points:[]}, chunky:{ready:false},
    compatibility:{edition:'java',entry:'run.sh',capabilities:{players:true,worlds:true,startup:true,rules:true,ranks:true,
      chunky:true,profile:true,joinCheck:true,routesProbe:true,restore:true}}};
  const requests = [], errors = [];
  window.addEventListener('error', event => errors.push(event.message));
  window.addEventListener('unhandledrejection', event => errors.push(String(event.reason)));
  let polls = 0;
  window.fetch = async (url, options) => {
    requests.push(url);
    if (url === '/api/instances') return Response.json({error:'旧版面板'}, {status:404});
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
      const body = JSON.parse(options.body);
      if (body.action === 'cancel-crash-restart' && body.id === state.crashRestart.id) {
        delete state.crashRestart.id;
        return Response.json({message:'已取消本次自动重启'});
      }
      if (body.action === 'set-crash-restart') {
        state.crashRestart.enabled = body.enabled;
        return Response.json({message:'已保存自动重启设置'});
      }
      await new Promise(r=>setTimeout(r,70));
      return Response.json({error:'测试失败'},{status:503});
    }
    if (url === '/api/schedules') return Response.json({now:new Date().toISOString(),timezone:'UTC',tasks:[]});
    if (url.startsWith('/api/performance')) return Response.json({samples:[],warnings:[],warningCount:0,profiles:[],interval:15,now:Date.now()});
    if (url === '/api/probe') return Response.json({address:'mc.example.invalid:25565',online:true,ms:20,checked:Date.now()});
    const routes = {settings:{revision:1,title:'测试入口',note:'',entries:[{id:'test',name:'测试',address:'mc.example.invalid:25565',relay:'stored-inactive'}]},
      frpSupported:window.testFrpSupported !== false};
    if (!url.includes('frp=0')) routes.frp = {clients:window.testFrpSupported === false ? [] : [{id:'frpc',pids:[24],state:'running',externalTCP:0}],checked:1};
    return Response.json(routes);
  };
  window.fixture = {state,requests,errors};
}

function testStep(name) {
  const ids = ['status', 'serverName', document.activeElement?.id];
  if (window.managerFixture) ids.push('chooseInstance', 'instanceDir', 'instanceProfile', 'instanceEntry', 'instanceName', 'retryInstances', 'instanceChanged');
  const elements = {};
  for (const id of ids.filter(Boolean)) {
    const el = document.getElementById(id);
    if (el) elements[id] = {hidden:el.hidden, disabled:el.disabled, open:el.open,
      value:el.type === 'password' ? undefined : el.value, text:el.childElementCount ? undefined : el.textContent.slice(0,120)};
  }
  const messages = [...document.querySelectorAll('[role="alert"], .field-error, #instanceFeedback, #connectionIssue, #noticeText')]
    .filter(el => el.textContent.trim() && el.getClientRects().length).map(el => el.textContent.trim());
  const state = JSON.stringify({entry:performance.getEntriesByType('navigation')[0]?.name, url:location.href,
    phase:sessionStorage.getItem('browserStep'), session:document.documentElement.dataset.session,
    binding:document.documentElement.dataset.binding, elements, messages, errors:window.fixture?.errors,
    requests:window.managerFixture?.events.slice(-5).map(event => event.url), browser:navigator.userAgent});
  document.body.dataset.testStep = name;
  document.body.dataset.testState = encodeURIComponent(state);
  // 进程被宿主强制超时终止时可能没有 DOM 输出，保留最后一次现场。
  navigator.sendBeacon('/test-step?' + new URLSearchParams({name,state}));
}

function browserFailure(error) {
  document.body.dataset.testResult = error.message;
  testStep(document.body.dataset.testStep);
}

async function checkInteractions() {
  const get = id => document.getElementById(id);
  const wait = ms => new Promise(resolve => setTimeout(resolve,ms));
  const check = (ok, message) => { if (!ok) throw Error(message); };
  const navigate = async hash => { location.hash = hash; await wait(60); };
  const visible = element => Boolean(element?.getClientRects().length);
  try {
    testStep('概览载入');
    const {state,requests,errors} = window.fixture;
    await wait(40);
    check(get('workspace').dataset.view === 'overview' && get('overviewName').textContent === 'Test' && get('overviewWorld').textContent === 'test_world','默认首页应展示服务端名称和已绑定存档');
    check(get('workspace').querySelector('.dashboard').dataset.run === 'running' && document.querySelectorAll('[data-power="start-server"]').length === 1,'开服按钮只在页头有一处');
    check(requests.find(url => url.startsWith('/api/state')).includes('access=0'), '概览不应加载管理员完整目录');
    testStep('概览联机入口与隧道状态');
    await wait(1100);
    const route = get('entryList').querySelector('.entry-row'), relay = route?.querySelector('.entry-relay-state');
    check(requests.includes('/api/routes?frp=0') && requests.includes('/api/routes'),'入口关联了隧道时才检测本机隧道');
    check(visible(relay) && relay.textContent === '隧道未运行','关联的隧道没有运行时应在入口行提示');
    const reading = route.querySelector('.entry-reading');
    check(visible(reading) && reading.textContent === '20 ms','运行中的服务端应显示入口延迟');
    const oldChecks = requests.filter(url => url === '/api/routes?refresh=1').length;
    reading.click(); await wait(40);
    check(requests.filter(url => url === '/api/routes?refresh=1').length > oldChecks,'重新检测入口时应同时刷新隧道状态');
    check(!get('editEntries').disabled && get('editEntries').closest('.dash-routes'),'编辑入口应在概览的入口卡上');
    await navigate('settings');
    check(!get('tunnelSettings') && !get('routeSettings'),'设置页不再放联机入口和隧道');
    check(visible(get('bindingEntry')) && get('bindingEntry').textContent === 'run.sh','接入信息应显示真实启动入口');
    check(document.activeElement === get('viewTitle'),'切换工作分区应移动键盘焦点');
    testStep('控制台追加与暂停跟随');
    await navigate('console');
    const lines = get('lines');
    const retained = lines.children[300]; await wait(1600);
    check(lines.contains(retained),'追加一条日志不应重建保留的 399 行');
    lines.scrollTop = 80; lines.dispatchEvent(new Event('scroll'));
    check(visible(get('logBottom')), '阅读历史应暂停跟随并显示回到最新');
    const text = lines.firstElementChild.textContent;
    await wait(1650);
    check(lines.scrollTop === 80 && lines.firstElementChild.textContent === text, '轮询改变了历史日志');
    check(/有 \d+ 条新日志/.test(get('logBottomText').textContent), '暂停跟随时应累计新日志条数');
    get('logBottom').click();
    check(get('logBottom').hidden && lines.scrollTop > 80 && get('logBottomText').textContent === '回到最新', '回到最新应恢复跟随并清零');
    testStep('日志搜索、键盘下拉与主题');
    get('search').value='[x+]'; get('search').dispatchEvent(new Event('input')); await wait(200);
    check(lines.querySelector('mark')?.textContent === '[x+]', '搜索须按字面高亮');
    get('consoleToolsToggle').click();
    const preset = get('preset'), trigger = preset.shadowRoot.querySelector('button');
    const key = value => trigger.dispatchEvent(new KeyboardEvent('keydown',{key:value,bubbles:true,composed:true,cancelable:true}));
    trigger.focus(); key('ArrowDown'); key('ArrowDown'); key('Enter');
    check(get('command').value && !preset.shadowRoot.querySelector('[popover]').matches(':popover-open'),'键盘应能选择常用指令');
    trigger.click(); key('Escape'); check(trigger.getAttribute('aria-expanded') === 'false','Esc 应收起自绘下拉');
    check(!document.querySelector('.sidebar [data-theme-choice]') && document.querySelector('[data-theme-choice]').closest('[data-views]').dataset.views === 'settings','主题切换只在设置页外观里');
    document.querySelector('[data-theme-choice=dark]').click();
    check(document.documentElement.dataset.theme === 'dark' && document.documentElement.dataset.scheme === 'dark','深色主题应立即生效');
    document.querySelector('[data-theme-choice=system]').click();
    check(!document.documentElement.dataset.theme && document.documentElement.dataset.scheme === (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'),'系统主题应移除显式覆盖并按系统明暗显示');
    testStep('世界设置草稿');
    await navigate('world');
    const distance = get('viewDistance');
    distance.value='21'; distance.dispatchEvent(new Event('input',{bubbles:true}));
    state.world.simulation='10'; await wait(1650);
    check(distance.value==='21' && get('simulationDistance').value==='10', '轮询覆写了启动设置草稿');
    get('discardWorld').click();
    check(distance.value==='16' && get('saveWorld').disabled, '放弃修改应恢复最新设置');
    testStep('备份记录与恢复入口');
    state.backups.points = [{id:'point',world:'test_world',bytes:1024,at:1000,reason:'manual'}];
    await navigate('backups'); await wait(1550);
    check(visible(get('backupWorld')) && visible(get('scheduleBackup')) && !visible(get('worldForm')), '备份页工具栏应有立即备份和等空服时备份');
    check(get('backupWorld').closest('.page-toolbar') && visible(get('backupAuto')),'立即备份在工具栏，下面是自动备份摘要');
    const restoreItem = get('backupList').querySelector('[data-op=restore]');
    check(visible(restoreItem) && visible(get('backupList').querySelector('[data-op=delete]')),'每份备份直接给出恢复和删除');
    restoreItem.click(); await wait(10);
    check(get('confirmDialog').open && get('confirmItems').children.length >= 3,'恢复前应逐条说明会发生什么');
    get('confirmCancel').click(); await wait(10);
    testStep('立即备份与提交失败');
    get('backupWorld').click(); await wait(10);
    check(!get('confirmDialog').open && get('backupWorld').getAttribute('aria-busy')==='true','立即备份不再多问一次，提交期间显示进行中');
    await wait(120);
    check(!get('backupWorld').disabled && get('noticeText').getAttribute('role')==='alert','失败后应立即能重试');
    testStep('新档输入确认');
    await navigate('world'); get('newWorld').click();
    check(get('newWorldDialog').open && get('newWorldAccept').disabled && get('newWorldConsequences').textContent.includes('test_world'),'新档须说明后果并输入当前存档名');
    get('newWorldMatch').value='test_world'; get('newWorldMatch').dispatchEvent(new Event('input',{bubbles:true}));
    check(!get('newWorldAccept').disabled,'输入存档名后可以确认');
    get('newWorldCancel').click();
    check(!get('newWorldDialog').open,'取消后关闭新档窗口');
    testStep('联机入口与连续确认');
    await navigate('overview'); await wait(40);
    get('editEntries').click();
    check(get('entryDrafts').querySelector('[name=relay]').value === 'stored-inactive','应保留原先关联的离线隧道');
    get('editEntryTitle').value='新标题';
    get('closeEntries').click(); get('confirmCancel').click(); await Promise.resolve();
    check(get('entryDialog').open && get('editEntryTitle').value==='新标题','取消放弃时应保留输入');
    get('closeEntries').click(); get('confirmAccept').click(); await wait(50);
    check(!get('entryDialog').open,'连续确认应只关闭本次编辑');
    testStep('未接管服务端的操作限制');
    await navigate('console'); state.game.managed = false; await wait(1550);
    check(get('sendCommand').disabled && get('commandHint').textContent.includes('原控制台'),'外部运行的游戏服应解释怎样接管');
    check(visible(get('controlHint')) && get('controlHintText').textContent.includes('其他控制台'),'任何页面的全局横幅都应说明外部运行');
    await navigate('overview');
    check(document.querySelector('[data-power="stop-server"]').disabled,'外部进程不能从面板停服');
    testStep('基岩版能力与旧深链');
    const probes = requests.filter(url => url === '/api/probe').length;
    state.game.managed = true;
    state.compatibility = {edition:'bedrock',entry:'bedrock_server',capabilities:{}};
    window.testFrpSupported = false;
    await wait(1550);
    check(!visible(document.querySelector('.view-nav a[href="#world"]')) && !visible(document.querySelector('.view-nav a[href="#players"]')), '基岩版不应出现 Java 存档和玩家管理');
    check(!visible(document.querySelector('.probe')) && !visible(get('exportJoinCheck')), '基岩版不应显示 Java 入口测速和模组自检');
    await navigate('console'); await navigate('overview'); await wait(60);
    check(!visible(get('entryList').querySelector('.entry-relay-state')), '不提供本机 FRP 检测的平台不应显示隧道状态');
    await navigate('world?section=backups');
    check(get('workspace').dataset.view === 'overview' && location.hash === '#overview' && get('noticeText').textContent.includes('基岩版'),'不支持的旧深链应回概览并说明本服能力');
    await navigate('console');
    check(!visible(get('preset')) && !get('sendCommand').disabled,'基岩服仍可手动发送命令');
    check(requests.filter(url => url === '/api/probe').length === probes,'基岩版不应发送 Java 探测');
    testStep('自定义服务端的玩家详情');
    state.compatibility = {edition:'custom',entry:'velocity.jar',capabilities:{players:true,routesProbe:true}};
    state.game.names=['Alex']; state.game.count=1; await wait(1550);
    await navigate('players');
    check(get('playersNav').textContent==='玩家' && visible(get('rosterList')) && !visible(get('addPlayer')) && !visible(get('rosterFilters')),'代理可显示在线名单但不能管理 Java 名单');
    get('rosterList').querySelector('.roster-row').click();
    check(get('playerDialog').open && visible(get('playerLogs')) && !visible(get('playerAccessSection')) && !visible(get('playerQuerySection')), '代理玩家详情只展示适用项');
    get('playerLogs').click(); await wait(60);
    check(get('workspace').dataset.view === 'console' && get('search').value === 'Alex','玩家详情应可打开相关日志');
    testStep('面板断开连接');
    window.testDisconnected = true; await wait(1550);
    check(visible(get('connectionIssue')) && get('connectionIssue').textContent.includes('模拟状态读取失败') && get('sendCommand').disabled,'读取失败应显示原因并锁定命令');
    testStep('面板恢复连接');
    window.testDisconnected = false; state.compatibility.edition = 'custom';
    state.game.online = state.game.processActive = state.game.managed = false; await wait(1550);
    await navigate('overview');
    // hidden 是恢复连接的业务状态，退出过渡的最后一帧不影响开服操作。
    check(get('connectionIssue').hidden && !document.querySelector('[data-power="start-server"]').disabled,'恢复连接后应能启动自定义服务端');
    testStep('崩溃重启倒计时与取消');
    state.crashRestart.id = 'fixture-crash';
    state.crashRestart.remainingMs = 8730;
    await poll();
    check(get('status').dataset.state === 'restart-pending' && get('status').textContent.includes('9 秒') && visible(get('cancelCrashRestart')),'等待重启应显示徽标、倒计时和取消按钮');
    get('cancelCrashRestart').click(); await wait(80);
    check(!visible(get('cancelCrashRestart')) && !state.crashRestart.id && !get('status').dataset.state,'取消应立即恢复离线状态');
    testStep('自动重启开关');
    await navigate('settings');
    const restartSwitch = get('autoRestart');
    check(restartSwitch.checked && !restartSwitch.disabled,'每服默认启用恢复');
    restartSwitch.click(); await wait(80);
    check(!state.crashRestart.enabled && !restartSwitch.checked,'资料卡开关应保存到当前服务端');
    testStep('旧版权限与在线昵称选择');
    delete state.compatibility; await wait(1550);
    check(visible(document.querySelector('.view-nav a[href="#world"]')), '旧版状态应保留原 Java 面板入口');
    await navigate('players?tab=permissions');
    check(requests.filter(url=>url.startsWith('/api/state')).at(-1).includes('access=1') && get('adminCard').getAttribute('aria-busy') === 'false', '进入 Java 玩家页应立即读取管理员数据');
    get('addPlayer').click();
    check(get('addPlayerDialog').open && !visible(get('addPlayerSuggestions')), '没有在线玩家时不显示建议');
    get('addPlayerClose').click();
    state.game.online=state.game.managed=true; await poll();
    get('addPlayer').click();
    const chip=get('addPlayerSuggestions').querySelector('button');
    check(chip?.textContent==='Alex', '在线玩家出现在添加玩家的建议里');
    chip.click();
    check(get('addPlayerName').value==='Alex' && document.activeElement===get('addPlayerName'), '点选在线玩家后应填入可编辑昵称');
    get('addPlayerClose').click();
    state.game.online=state.game.managed=false; await poll();
    testStep('后台暂停与恢复轮询');
    Object.defineProperty(document,'hidden',{configurable:true,value:true});
    document.dispatchEvent(new Event('visibilitychange'));
    const hiddenCount = requests.length; await wait(1800);
    check(requests.length === hiddenCount, '后台页签不应持续请求状态或入口');
    delete document.hidden; document.dispatchEvent(new Event('visibilitychange')); await wait(30);
    check(requests.length > hiddenCount,'回到面板应立即重新同步');
    check(!errors.length, '浏览器错误 ' + errors.join(' / '));
    document.body.dataset.testResult = 'passed';
  } catch (error) { browserFailure(error); }
}

function fakeManager() {
  const first = '/test/' + '服务端目录/'.repeat(12) + '云杉 A+%', other = '/test/矿镇 B';
  const stored = JSON.parse(sessionStorage.getItem('mockInstances') || 'null') || {active:'', profiles:{
    [other]:{dir:other,entry:'run.sh',entries:['run.sh'],name:'矿镇',packName:'',packVersion:'',confirmed:true}
  }};
  const events = [], legacyFetch = window.fetch;
  window.managerFixture = {first,other,stored,events};
  window.fetch = async (url, options={}) => {
    const pin = new Headers(options.headers).get('X-MC-Instance');
    const body = options.body && JSON.parse(options.body);
    events.push({url,pin,body});
    if (url === '/api/instances' || url === '/api/instances?versions=1') {
      // 首次发现刻意慢于旧测试的 100 ms，覆盖延迟响应及重载。
      await new Promise(resolve => setTimeout(resolve, 250));
      const recent = Object.values(stored.profiles).map(({dir,name}) => {
        const identity = dir === other ? {platform:'paper',minecraftVersion:'1.21.1',software:'Minecraft Java 1.21.1 · Paper 1.21.1-133-ver/1.21.1@3cb8529'} : {software:'NeoForge'};
        return {dir,name,identity:url.includes('?versions=1') ? identity : undefined};
      });
      return Response.json({active:stored.active,recent,initialDir:first,canBrowse:true});
    }
    if (pin !== encodeURIComponent(stored.active)) return Response.json({code:'instance_changed'}, {status:412});
    if (url === '/api/instances/browse') return Response.json({dir:''});
    if (url === '/api/instances/inspect') {
      if (body.dir !== first && !stored.profiles[body.dir]) return Response.json({error:'找不到该目录'}, {status:400});
      return Response.json(stored.profiles[body.dir] || {dir:first,entry:'',entries:[],name:'',packName:'',packVersion:'',confirmed:false});
    }
    if (url === '/api/instances/select') {
      if (body.name === '模拟失败') return Response.json({error:'入口暂时不可用'}, {status:400});
      if (body.entry) stored.profiles[body.dir] = {...body, entries:[body.entry],confirmed:true};
      if (!stored.profiles[body.dir]) return Response.json({error:'请先确认资料'}, {status:400});
      stored.active = body.dir;
      sessionStorage.setItem('mockInstances',JSON.stringify(stored));
      sessionStorage.setItem('lastSelection',JSON.stringify({pin,body}));
      return Response.json({active:stored.active});
    }
    const profile = stored.profiles[stored.active];
    if (profile) {
      Object.assign(window.fixture.state.identity, {name:profile.name,packName:profile.packName,packVersion:profile.packVersion});
      window.fixture.state.world.directory = profile.dir;
      window.fixture.state.compatibility.entry = profile.entry;
    }
    return legacyFetch(url,options);
  };
}

async function checkInstances() {
  const get = id => document.getElementById(id), wait = ms => new Promise(resolve => setTimeout(resolve,ms));
  const check = (ok, message) => { if (!ok) throw Error(message); };
  const waitFor = async (ready, message) => {
    const deadline = performance.now() + 3000;
    while (!ready()) {
      check(get('retryInstances').hidden && !window.fixture.errors.length && performance.now() < deadline, message);
      await wait(20);
    }
  };
  const waitForForm = () => waitFor(() => get('instanceDialog').getAttribute('aria-busy') === 'false', '等待接入表单操作完成');
  try {
    testStep('发现当前服务端');
    const {first,other,stored,events} = window.managerFixture;
    const phase = sessionStorage.getItem('browserStep');
    const root = document.documentElement;
    await waitFor(() => phase ? root.dataset.binding === 'ready' : root.dataset.session === 'unbound', '等待服务端发现和页面初始化');
    check(!window.fixture.errors.length && get('retryInstances').hidden,'初始化失败');
    if (!phase) {
      testStep('首次接入与取消选择');
      check(events.length===1 && events[0].url==='/api/instances','首次确认前应只发服务端列表请求');
      check(!get('chooseInstance').hidden && get('instanceDir').value==='/test/启动器建议','启动器目录应进入待确认表单');
      get('closeInstance').click(); check(get('chooseInstance').hidden && get('mainContent').hidden,'取消接入不能管理未确认目录');
      get('openSetup').click(); get('browseInstance').click(); await waitForForm();
      check(get('instanceDir').value===first && events.some(e=>e.url.endsWith('/browse')) && !events.some(e=>e.url.endsWith('/inspect')),'取消原生选目录应保留原输入');
      testStep('目录错误与手动入口');
      get('instanceDir').value='/test/不存在'; get('inspectInstance').click(); await waitForForm();
      check(get('instanceFeedback').textContent.includes('找不到') && get('instanceDir').value.endsWith('不存在'),'错误应保留目录');
      get('instanceDir').value=first; get('inspectInstance').click(); await waitForForm();
      check(!get('manualEntryLabel').hidden && !get('instanceProfile').hidden && !events.some(e=>e.url.endsWith('/select')),'缺少识别信息应允许手填并等待确认');
      testStep('长路径布局');
      const path = get('inspectedDir'), prefix = path.firstElementChild, choose = get('chooseAgain');
      const tail = document.createRange(), text = path.lastElementChild.firstChild;
      tail.setStart(text,text.length - 1); tail.setEnd(text,text.length);
      check(path.title === first && prefix.scrollWidth > prefix.clientWidth && getComputedStyle(prefix).textOverflow === 'ellipsis' &&
        tail.getBoundingClientRect().right <= path.getBoundingClientRect().right + 1 && getComputedStyle(choose).whiteSpace === 'nowrap',
        '长路径应在中间省略，保留末尾，重选目录保持单行');
      testStep('首次提交失败后重试');
      get('manualEntry').value='start.sh'; get('instanceName').value='模拟失败'; get('instancePack').value='稻谷'; get('instancePackVersion').value='2.0';
      get('selectInstance').click(); await waitForForm();
      check(get('instanceFeedback').textContent.includes('入口暂时不可用') && get('instancePackVersion').value==='2.0','提交失败应保留编辑');
      testStep('确认接入并重载');
      get('instanceName').value='云杉服'; sessionStorage.setItem('browserStep','edit'); get('selectInstance').click();
      return;
    }
    const last = JSON.parse(sessionStorage.getItem('lastSelection'));
    if (phase === 'edit') {
      testStep('重载接入资料并编辑');
      check(last.pin==='' && last.body.entry==='start.sh' && get('instanceLanding').hidden,'首次确认应使用空实例头并完整重载');
      location.hash='overview?section=setup';
      await waitFor(() => get('workspace').dataset.view === 'settings', '等待接入资料显示');
      check(get('bindingName').textContent==='云杉服' && get('bindingPack').textContent==='稻谷' && get('bindingPackVersion').textContent==='2.0' && get('bindingSoftware').textContent==='NeoForge','服名、整合包、版本和运行端应分别显示');
      get('editInstance').click(); await waitForForm();
      check(get('inspectedDir').textContent===first && get('instanceEntry').value==='start.sh','已确认资料应能重新编辑');
      get('instanceName').value='云杉二服'; get('instancePack').value=''; get('instancePackVersion').value='';
      testStep('保存资料并重载');
      sessionStorage.setItem('browserStep','switch'); get('selectInstance').click(); return;
    }
    if (phase === 'switch') {
      testStep('切换菜单与未保存草稿');
      check(last.pin===encodeURIComponent(first) && get('serverName').textContent==='云杉二服' && last.body.packName==='' && last.body.packVersion==='','已确认资料可保存为空整合包并刷新');
      location.hash='console'; await waitFor(() => get('workspace').dataset.view === 'console', '等待控制台显示');
      get('command').value='say 未提交草稿'; get('switchInstance').click();
      check(!get('instanceDraftWarning').hidden,'切换前应提示草稿清空');
      const otherVersion = () => get('recentInstances').querySelector('li:first-child small[title]');
      await waitFor(otherVersion, '等待最近服务端版本载入');
      const version = otherVersion();
      check(version.textContent==='Paper 1.21.1 · #133' && version.title.endsWith('@3cb8529'),'切换器应显示短版本并保留完整来源');
      testStep('选择最近服务端并重载');
      sessionStorage.setItem('browserStep','stale');
      get('recentInstances').querySelector('button').click(); return;
    }
    testStep('确认新页面绑定');
    check(last.pin===encodeURIComponent(first) && Object.keys(last.body).length===1 && last.body.dir===other,'最近服务端应用已确认资料直接切换');
    check(get('serverName').textContent==='矿镇' && get('command').value==='' && location.hash==='#overview','切换后必须清除旧草稿和分区');
    check(events.filter(e=>e.url!=='/api/instances').every(e=>e.pin===encodeURIComponent(other)),'所有状态和入口请求都应绑定当前页目录');
    testStep('拒绝旧页写入');
    stored.active=first; await poll();
    check(get('instanceChanged').open,'旧页应提示刷新');
    const count=events.length;
    await panelRequest('/api/action',{method:'POST',body:'{}'}).then(()=>{throw Error('旧页不应发送操作');},()=>{});
    check(events.length===count && !window.fixture.errors.length,'旧页须在发出请求前阻止写入');
    document.body.dataset.testResult = 'passed';
  } catch(error) { browserFailure(error); }
}

function fakeAddons() {
  const {state} = window.fixture;
  state.identity.platform = 'hybrid';
  state.game.online = state.game.processActive = false;
  const handlers = window.fetch;
  const calls = window.addonCalls = [];
  let enabled = true;
  const checkedAt = new Date(Date.now() - 5*60000).toISOString();
  window.fetch = async (url, options) => {
    if (!url.startsWith('/api/addons')) return handlers(url, options);
    const body = typeof options?.body === 'string' ? JSON.parse(options.body) : {};
    calls.push([url, body]);
    const demo = {name:'Example',id:'example',file:enabled ? 'fixture.jar' : 'fixture.jar.disabled',enabled,
      size:2048,environment:'server',authors:['Ada'],dependencies:['Minecraft'],homepage:'javascript:alert(1)',source:'https://example.test/project',issues:'https://example.test/project/issues',version:'1.0'};
    const second = {name:'Second',id:'second',file:'second.jar.disabled',version:'2.0',enabled:false,size:1024};
    const stable = {name:'Stable',id:'stable',file:'stable.jar',version:'3.0',enabled:true,size:1024};
    const updates = [{file:demo.file,state:'available',version:'1.1'},{file:second.file,state:'available',version:'2.1'}];
    if (url.startsWith('/api/addons?')) return Response.json(url.endsWith('plugins') ? {items:[],updates:[]} : {items:[demo,second,stable],updates,checkedAt,updateRevision:'v1'});
    if (url.endsWith('/check')) return Response.json({results:updates,checkedAt,updateRevision:'v1'});
    if (url.endsWith('/toggle')) enabled = body.enabled;
    if (url.includes('/upload')) return Response.json({code:'exists',error:'同名文件已存在'},{status:409});
    return Response.json({message:'成功'});
  };
}

async function checkAddons() {
  const get = id => document.getElementById(id);
  const visible = element => Boolean(element?.getClientRects().length);
  const wait = ms => new Promise(resolve => setTimeout(resolve,ms));
  const require = (ok, message) => { if (!ok) throw Error(message); };
  try {
    testStep('混合端导航与缓存');
    await wait(100);
    require(get('addonsNav').textContent === '模组与插件','混合端导航');
    get('addonsNav').click(); await wait(100);
    const rows = get('addonRows');
    require(get('addonTotal').textContent === '3' && get('addonAvailable').textContent === '2' && get('addonDisabled').textContent === '1','分段文件计数');
    require(get('addonChecked').textContent.includes('5 分钟前') && !window.addonCalls.some(([url]) => url.endsWith('/check')),'进入页面显示缓存且不请求检查');
    testStep('文件筛选与搜索');
    get('addonFilters').querySelector('[value=available]').click(); await wait(50);
    require(rows.rows.length === 2 && !rows.textContent.includes('Stable'),'仅显示可更新文件');
    get('addonFilters').querySelector('[value=disabled]').click(); await wait(50);
    require(rows.rows.length === 1 && rows.textContent.includes('Second'),'仅显示禁用文件');
    get('addonFilters').querySelector('[value=all]').click(); await wait(50);
    get('addonSearch').value = 'absent'; get('addonSearch').dispatchEvent(new Event('input'));
    require(rows.textContent.includes('没有匹配'),'搜索空态');
    testStep('文件菜单与详情');
    get('addonSearch').value = 'fixture'; get('addonSearch').dispatchEvent(new Event('input'));
    require(rows.textContent.includes('有新版本 1.1'),'行内标出新版本');
    rows.querySelector('button[aria-haspopup]').click();
    require(visible(get('addonTrash')) && get('addonTrash').classList.contains('danger-text'),'行菜单的移除使用危险样式');
    get('addonDetails').click();
    const links = [...get('addonLinks').querySelectorAll('a')];
    require(get('addonDetail').open && get('addonInfo').textContent.includes('Ada') && get('addonIcon').firstElementChild && get('addonVersion').textContent === '1.0','详情头像、名称和版本头部');
    require(links.length === 2 && links.every(a => a.textContent === 'example.test') && links[0].href !== links[1].href && get('addonDetailUpdate').textContent === '更新到 1.1','详情域名按钮与更新入口');
    require(get('addonDetailToggle').checked && visible(get('addonDetailRemove')) && document.activeElement === get('addonTitle'),'详情可以启用禁用和移除，焦点落在标题');
    testStep('诊断深链与批量更新确认');
    get('addonClose').click(); location.hash='addons/example'; await wait(60);
    require(get('addonDetail').open && get('addonTitle').textContent === 'Example','诊断路由按 ID 打开模组');
    get('addonClose').click(); await wait(40); get('addonUpdateAll').click(); await wait(30);
    require(get('confirmItems').children.length === 2 && get('confirmItems').textContent.includes('Second · 2.0 → 2.1') && get('confirmTitle').textContent.includes('2 个模组') && get('confirmMessage').textContent.includes('玩家'),'确认列出全部更新并提醒同步客户端');
    testStep('检查更新与禁用文件');
    get('confirmCancel').click(); await wait(40); get('addonCheck').click(); await wait(50);
    require(rows.textContent.includes('有新版本 1.1') && visible(get('addonUpdateAll')) && get('addonUpdateText').textContent.includes('2 个'),'显示更新');
    rows.querySelector('input').click(); await wait(40);
    require(get('addonDisabled').textContent === '2' && rows.querySelector('[data-file="fixture.jar.disabled"]'),'禁用后按新文件名刷新行');
    testStep('上传同名文件并取消替换');
    const transfer = new DataTransfer(); transfer.items.add(new File(['PK'],'fixture.jar'));
    get('addonDrop').dispatchEvent(new DragEvent('drop',{dataTransfer:transfer})); await wait(40);
    require(get('confirmDialog').open && get('confirmTitle').textContent.includes('替换'),'上传冲突应二次确认');
    get('confirmCancel').click(); await wait(40);
    require(get('addonResults').textContent.includes('已跳过') && window.addonCalls.filter(([url]) => url.includes('upload')).length === 1,'取消替换未重传');
    testStep('空插件目录与运行中限制');
    get('addonKinds').querySelector('[value=plugins]').click(); await wait(80);
    require(!get('addonEmpty').hidden && get('addonEmptyText').textContent.startsWith('还没有插件') && get('addonTable').hidden && get('addonFilterBar').hidden && !get('addonUpload').disabled,'切换到空插件目录');
    get('addonKinds').querySelector('[value=mods]').click(); await wait(80);
    window.fixture.state.game.online = window.fixture.state.game.processActive = true;
    await wait(1700);
    require(rows.querySelector('input').disabled && get('addonUpload').title === '停服后可改','运行中禁止写入');
    require(visible(get('addonNote')) && get('addonNoteText').textContent.includes('只能查看') && visible(document.querySelector('[data-power="stop-server"]')),'运行中顶部说明原因，停服按钮在页头');
    require(!window.fixture.errors.length,window.fixture.errors.join('/'));
    document.body.dataset.testResult = 'passed';
  } catch (e) { browserFailure(e); }
}

function fakeConfig() {
  const {state} = window.fixture;
  state.compatibility.capabilities.properties = true;
  state.world.rules.allowFlight = true;
  let version = 1;
  const values = {motd:'朋友服', 'max-players':'20',gamemode:'survival',difficulty:'hard','allow-flight':'true',
    'view-distance':'16','simulation-distance':'12', 'level-name':'test_world','level-seed':'','online-mode':'true','unlisted.key':'保留'};
  const lists = Object.fromEntries(['whitelist','ops','banned-players','banned-ips'].map(list => [list,{entries:[],revision:'v1'}]));
  lists.ops.entries.push({name:'Alex',level:3});
  const previous = window.fetch;
  window.configWrites = [];
  window.fetch = async(url,options) => {
    if (!url.startsWith('/api/config/')) return previous(url,options);
    const body = options?.body && JSON.parse(options.body);
    if (body) window.configWrites.push(body);
    if (url.endsWith('/properties')) {
      if (body) {
        if (body.revision !== String(version)) return Response.json({error:'版本冲突'},{status:409});
        Object.assign(values,body.changes); version++;
      }
      return Response.json({revision:String(version),values,writeOnly:['rcon.password']});
    }
    if (body) {
      const list = lists[body.list];
      if (body.action === 'add') list.entries.push(body.list === 'banned-ips' ? {ip:body.target,reason:body.reason,expires:'forever'} : {name:body.target,level:body.level});
      else list.entries = list.entries.filter(row => (row.name || row.ip) !== body.target);
      list.revision += 'x'; return Response.json({...list,message:'名单已保存'});
    }
    return Response.json(lists);
  };
}

async function checkConfig() {
  const get = id => document.getElementById(id), wait = ms => new Promise(resolve => setTimeout(resolve,ms));
  const visible = element => Boolean(element?.getClientRects().length);
  const check = (ok,message) => { if (!ok) throw Error(message); };
  const prop = key => document.querySelector('[data-property="'+key+'"]');
  try {
    testStep('世界页分组与实时规则');
    const {state} = window.fixture;
    await wait(70); location.hash='world'; await wait(100);
    check(visible(get('propertyPanel')) && visible(get('viewDistance')) && !prop('view-distance'),'视距只在性能组出现一次');
    check(!prop('difficulty') && visible(get('ruleDifficulty')) && !prop('allow-flight') && get('rulesTiming').textContent === '立即生效','难度和悬空只在游戏规则组出现');
    check(!prop('white-list') && prop('level-name').readOnly && prop('level-seed').readOnly && prop('rcon.password').type === 'password','进服权限不在世界页，只读和口令字段');
    testStep('全部属性与未保存草稿');
    get('worldAdvanced').open = true; check(visible(prop('unlisted.key')),'全部属性里的未知属性可编辑');
    prop('motd').value='新的公告'; prop('motd').dispatchEvent(new Event('input',{bubbles:true}));
    await wait(1550);
    check(prop('motd').value==='新的公告' && !get('saveWorld').disabled && get('worldDraftStatus').textContent.includes('1 项修改'),'轮询应保留属性草稿');
    check(visible(get('saveRestartWorld')),'运行中可以保存并重启');
    testStep('只保存与重启提示');
    get('saveWorld').click(); await wait(120);
    check(Object.keys(window.configWrites[0].changes).join() === 'motd' && window.configWrites[0].revision === '1','只提交发生变化的字段和原版本');
    check(visible(get('worldNote')) && get('worldNoteText').textContent.includes('重启服务端后生效') && get('worldSaveBar').hidden,'保存后说明要重启才生效');
    testStep('在线管理员与白名单');
    location.hash='players?tab=lists&list=ops'; await wait(120);
    check(get('rosterList').textContent.includes('Alex') && get('rosterList').textContent.includes('管理员 3 级'),'旧链接落到管理员筛选并显示等级');
    check(get('rosterList').querySelector('.dash-avatar').textContent === 'A','名单显示头像');
    get('addPlayer').click(); get('addPlayerName').value='Steve'; get('addPlayerSubmit').click(); await wait(120);
    check(!get('addPlayerDialog').open && window.configWrites.at(-1).list==='whitelist' && window.configWrites.at(-1).running===true,'在线加入白名单');
    get('rosterFilters').querySelector('[value="whitelist"]').click(); await wait(30);
    check(get('rosterList').textContent.includes('Steve'),'白名单回执后刷新名单');
    testStep('名单移除确认');
    get('rosterList').querySelector('[data-player="Steve"]').click(); await wait(30);
    check(get('playerDialog').open && get('playerWhitelist').checked,'详情显示白名单身份');
    get('playerWhitelist').click(); await wait(15);
    check(get('confirmDialog').open,'移出白名单需确认'); get('confirmCancel').click(); await wait(15);
    check(get('playerWhitelist').checked,'取消后保留原身份');
    get('playerClose').click();
    testStep('停服编辑封禁与世界设置');
    state.game.online = state.game.processActive = state.game.managed = false;
    await poll(); get('addPlayer').click();
    get('addPlayerAction').querySelector('[value="banned-ips"]').click();
    check(visible(get('addPlayerExpiryRow')) && !get('addPlayerExpiry').disabled,'停服时可以设置封禁期限');
    get('addPlayerName').value='192.0.2.9'; get('addPlayerReason').value='测试原因'; get('addPlayerSubmit').click(); await wait(15);
    get('confirmAccept').click(); await wait(90);
    get('rosterFilters').querySelector('[value="banned-ips"]').click(); await wait(30);
    check(get('rosterList').textContent.includes('测试原因') && get('rosterList').textContent.includes('永久') && window.configWrites.at(-1).running===false,'离线封禁展示原因期限');
    location.hash='world'; await wait(90);
    check(visible(get('ruleDifficulty')) && visible(document.querySelector('[data-world-rule="allowFlight"]')) && get('rulesTiming').textContent === '下次开服生效','停服后同一个设置仍在原处');
    testStep('基岩版名单能力');
    state.compatibility.edition='bedrock'; state.compatibility.capabilities={players:true}; await poll();
    location.hash='players?tab=lists'; await wait(70);
    check(!visible(get('addPlayer')) && !visible(get('rosterFilters')) && !visible(get('playerTabs').querySelector('[value=activity]')),'基岩版隐藏 Java 名单');
    check(!window.fixture.errors.length,window.fixture.errors.join('/'));
    document.body.dataset.testResult='passed';
  } catch(e) { browserFailure(e); }
}

function assertBrowserResult(dom, last = {}, error) {
  const body = dom.match(/<body\b(?:[^>"']|"[^"]*"|'[^']*')*>/i)?.[0] || '';
  const step = body.match(/\sdata-test-step="([^"]*)"/)?.[1] || last.step || '等待检查脚本载入';
  const encoded = body.match(/\sdata-test-state="([^"]*)"/)?.[1];
  const state = encoded ? decodeURIComponent(encoded) : last.state;
  const result = body.match(/\sdata-test-result="([^"]*)"/)?.[1];
  const context = state ? '\n页面现场 ' + state : '';
  if (error) assert.fail(`浏览器进程未完成（最后阶段：${step}）：${error.message}${context}`);
  assert.equal(result, 'passed', `最后阶段：${step}；${result || '虚拟时间结束时未收到检查结果'}${context}`);
}

test('浏览器检查失败和超时报告 DOM 中的最后阶段，未输出 DOM 时保留步骤回执', () => {
  assertBrowserResult('<body data-test-result="passed">');
  const last = {step:'首次重载',state:'目录尚未载入'};
  const state = encodeURIComponent('{"instanceDir":"/test/启动器建议","messages":["目录错误"]}');
  for (const result of ['', ' data-test-result="断言失败"']) {
    assert.throws(() => assertBrowserResult('<body data-test-step="恢复连接" data-test-state="' + state + '"' + result + '>', last),
      /最后阶段：恢复连接[\s\S]*"instanceDir":"\/test\/启动器建议"[\s\S]*目录错误/);
  }
  assert.throws(() => assertBrowserResult('<body data-test-step="选择目录">', last, Error('超时')), /最后阶段：选择目录.*超时/);
  assert.throws(() => assertBrowserResult('', last, Error('超时')), /最后阶段：首次重载.*超时[\s\S]*目录尚未载入/);
});

// 只防浏览器卡死，页面检查的时限由虚拟时间控制。Windows 机器忙时，首次启动 Chrome 就可能用掉二十多秒。
const browserLimit = 60000;
async function runBrowserTest(t, manager = false, addons = false, config = false) {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(),'mc-panel-ui-test-'));
  t.after(()=>fs.rmSync(profile,{recursive:true,force:true}));
  let last = {};
  const server = http.createServer((req,res) => {
    const url = req.url, parsed = new URL(url,'http://localhost');
    if (parsed.pathname === '/test-step' && req.method === 'POST') {
      last = {step:parsed.searchParams.get('name'),state:parsed.searchParams.get('state')};
      res.writeHead(204); return res.end();
    }
    if (parsed.pathname === '/') {
      res.setHeader('Content-Type','text/html; charset=utf-8');
      return res.end(fs.readFileSync(path.join(webDir,'index.html'),'utf8')
        .replace('<body>', '<body data-test-step="加载页面与检查脚本">')
        .replace('<script defer', '<script src="/fixture.js"></script><script defer')
        .replace('</head>','<script defer src="/check.js"></script></head>'));
    }
    if (!/^\/[\w.]+$/.test(url)) { res.writeHead(404); return res.end(); }
    if (url === '/favicon.png') { res.setHeader('Content-Type','image/png'); return res.end(fs.readFileSync(path.join(webDir,'favicon.png'))); }
    res.setHeader('Content-Type',url.endsWith('.css')?'text/css':'application/javascript');
    if (url === '/fixture.js') return res.end('('+fakeServer+')();' + (manager ? '('+fakeManager+')();' : addons ? '('+fakeAddons+')();' : config ? '('+fakeConfig+')();' : ''));
    if (url === '/check.js') return res.end(testStep.toString()+'\n'+browserFailure.toString()+'\n;('+(manager ? checkInstances : addons ? checkAddons : config ? checkConfig : checkInteractions)+')()');
    const file = path.join(webDir,url.slice(1));
    if (['.js','.css'].includes(path.extname(file)) && fs.existsSync(file)) return res.end(fs.readFileSync(file));
    res.writeHead(404); res.end();
  });
  await new Promise(resolve => server.listen(0,'127.0.0.1',resolve));
  t.after(()=>new Promise(resolve=>server.close(resolve)));
  const args = ['--headless','--disable-gpu','--no-first-run','--disable-background-networking',
    '--user-data-dir='+profile,'--virtual-time-budget=26000','--dump-dom','http://127.0.0.1:'+server.address().port+'/' +
      (manager ? '?setup=1&dir=' + encodeURIComponent('/test/启动器建议') : '')];
  let dom;
  try {
    ({stdout:dom} = await promisify(execFile)(chrome,args,{timeout:browserLimit,maxBuffer:4*1024*1024}));
  } catch (error) {
    assertBrowserResult(error.stdout || '',last,error);
  }
  assertBrowserResult(dom,last);
}
const browserOptions = {skip: process.env.MC_PANEL_SKIP_BROWSER_TESTS === '1'
  ? 'MC_PANEL_SKIP_BROWSER_TESTS=1，真实浏览器交互由沙箱外验收'
  : !chrome && '未安装 Chromium，可用 CHROME_BIN 指定'};
test('Chromium 通过概览、接入能力、控制台与备份流程并保护草稿', browserOptions, t => runBrowserTest(t));
test('首次明确确认、最近服务端切换和旧页隔离均通过真实浏览器重载', browserOptions, t => runBrowserTest(t, true));
test('混合端文件筛选、详情、切换、上传冲突与更新提示', browserOptions, t => runBrowserTest(t, false, true));
test('世界设置一条保存栏、规则不随开停服搬家，玩家名单与详情在停服和在线时的交互', browserOptions, t => runBrowserTest(t, false, false, true));
