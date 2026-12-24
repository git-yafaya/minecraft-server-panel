const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const web = name => fs.readFileSync(require.resolve('../web/' + name),'utf8');

// 从页面实际的能力标记和事件入口检查裸服状态，网络回执由用例提供。
function page(platform) {
  const nodes = new Map(), gates = [];
  function make(tag, text = '', className = '') {
    return {
      tag, textContent:text, className, value:'', dataset:{}, children:[], options:[], attrs:new Map(), events:{}, parentElement:null,
      classList:{toggle() {}}, style:{setProperty(k,v) { this[k] = v; }}, get cells() { return this.children; },
      get firstElementChild() { return this.children[0]; },
      append(...items) {
        for (const item of items) {
          if (item && typeof item === 'object') { item.remove(); item.parentElement = this; }
          this.children.push(item);
        }
      },
      appendChild(item) { this.append(item); return item; },
      replaceChildren(...items) { this.children.splice(0).forEach(item => { if (item?.parentElement) item.parentElement = null; }); this.append(...items); },
      insertBefore(item,next) {
        item.remove(); this.children.splice(next ? this.children.indexOf(next) : this.children.length,0,item); item.parentElement = this;
      },
      remove() { if (this.parentElement) { this.parentElement.children.splice(this.parentElement.children.indexOf(this),1); this.parentElement = null; } },
      querySelector(selector) { return byId(tag + selector); }, querySelectorAll(selector) { return selector === 'line' ? this.children.filter(el => el.tag === 'line') : []; },
      setAttribute(k,v) { this.attrs.set(k,String(v)); }, getAttribute(k) { return this.attrs.get(k); },
      hasAttribute(k) { return this.attrs.has(k); }, removeAttribute(k) { this.attrs.delete(k); },
      toggleAttribute(k,on) { if (on) this.attrs.set(k,''); else this.attrs.delete(k); },
      addEventListener(type,fn) { this.events[type] = fn; },
      matches(selector) { return selector === ':disabled' && this.disabled; },
      contains() { return false; }, focus() {}, reset() {}, showPopover() {},
      getBoundingClientRect() { return {right:100,bottom:40,top:10}; }
    };
  }
  function byId(id) {
    if (!nodes.has(id)) nodes.set(id,make(id));
    return nodes.get(id);
  }
  for (const id of ['bindingName','bindingEdition','bindingSoftware','bindingEntry','bindingPack','bindingPackVersion']) {
    make('div').append(byId(id));
  }
  for (const [tag] of web('index.html').matchAll(/<[^<>]*\sdata-(?:capability|edition)="[^"]+"[^<>]*>/g)) {
    const attrs = Object.fromEntries(Array.from(tag.matchAll(/ ([\w-]+)="([^"]*)"/g), m => [m[1],m[2]]));
    const el = byId(attrs.id || attrs.value || attrs.href || attrs['data-capability'] || tag);
    el.dataset.capability = attrs['data-capability']; el.dataset.edition = attrs['data-edition'];
    gates.push(el);
  }
  const document = {documentElement:byId('html'), getElementById:byId, createElement:make, createElementNS:(_,tag) => make(tag),
    querySelector:byId, querySelectorAll:key => key === '[data-capability],[data-edition]' ? gates : [],
    addEventListener() {}};
  const window = {localStorage:{length:0}, addEventListener() {}, removeEventListener() {}};
  const data = {identity:{platform},world:{name:'world',busy:false,rules:null},
    game:{online:true,processActive:true,managed:true,count:0,names:[]}};
  const caps = {worlds:true,players:true,properties:true,restore:true,startup:true,
    rules:false,playerNetwork:false,ranks:false,chunky:false,joinCheck:false,profile:false};
  const ctx = vm.createContext({document,window,byId,make,URL,URLSearchParams,AbortController,TextEncoder,
    Option:function(label,value) { return Object.assign(make('option',label),{value}); }, ResizeObserver:class { observe() {} }, HTMLElement:class {}, customElements:{define() {}},
    location:{hash:'',href:'http://panel.invalid/#overview'}, matchMedia:() => ({addEventListener() {}}),
    setTimeout() {}, clearTimeout() {}, innerWidth:900, innerHeight:600,
    connected:true,pendingWorld:'',panelData:data,managed:g => g.managed, hasCapability:key => caps[key],
    hasPanelInstance:() => true, setText:(id,value) => { byId(id).textContent = value; },
    setupRankEditor() {}, closeInstanceMenu() {}, loadInstances() {}, guardEditor() {}, markMonitorSegment() {}});
  const run = code => vm.runInContext(code,ctx);
  const load = (...names) => names.forEach(name => run(web(name + '.js')));
  load('format','controls');
  return {byId,make,ctx,run,load,data,caps,gates};
}

test('运行端短版本保留来源原串，按平台选择游戏构建号或加载器版本', () => {
  const {ctx,make} = page('paper');
  const node = make('span');
  for (const [platform,software,mc,want] of [
    ['paper','Minecraft Java 1.21.1 · Paper 1.21.1-133-ver/1.21.1@3cb8529','1.21.1','Paper 1.21.1 · #133'],
    ['purpur','Minecraft Java 1.21.4 · Purpur 1.21.4-2416','1.21.4','Purpur 1.21.4 · #2416'],
    ['paper','Minecraft Java 1.20.1 · Paper git-Paper-196','1.20.1','Paper 1.20.1 · #196'],
    ['spigot','Minecraft Java 1.20.1 · Spigot git-Spigot-ce076d7','1.20.1','Spigot 1.20.1'],
    ['neoforge','Minecraft Java 1.21.1 · NeoForge 21.1.265','1.21.1','NeoForge 21.1.265'],
    ['fabric','Minecraft Java 1.21.1 · Fabric 0.20.1','1.21.1','Fabric 0.20.1'],
    ['hybrid','Minecraft Java 1.21.1 · Fabric 0.20.1 · 混合端','1.21.1','Fabric 0.20.1 · 混合端'],
    ['vanilla','Minecraft Java 1.21.1','1.21.1','Vanilla 1.21.1'],
    ['bedrock','Minecraft Bedrock · 1.21.30','1.21.30','Bedrock 1.21.30'],
    ['bedrock','Nukkit · 1.21.30','1.21.30','Nukkit 1.21.30'],
    ['custom','Velocity','','Velocity'],['java','Minecraft Java','','Java']
  ]) {
    ctx.setPlatformVersion(node,{platform,software,minecraftVersion:mc});
    assert.equal(node.textContent,want); assert.equal(node.title,software);
  }
});

test('连续量的低读数、精度边界与未取值有不同显示', () => {
  const {ctx} = page('paper');
  for (const [value,digits,want] of [[0,1,'<0.1'],[0.049,1,'<0.1'],[0.05,1,'0.1'],[0.1,1,'0.1'],[0.12,2,'0.12'],
    [0.051,0,'0.1'],[0.4,0,'0.4'],[20,1,'20.0'],[12,null,'12'],[null,1,'—'],[undefined,1,'—'],[NaN,1,'—']]) {
    assert.equal(ctx.metricNumber(value,digits),want);
  }
});

test('概览、侧栏和设置使用同一短名，重启后图里不残留上一轮的样本', async () => {
  const {ctx,data,load,run,byId,make} = page('paper');
  const cards = ['players','tps','mspt','rssMiB'].map(key => {
    const card = make(key);
    card.dataset.metric = key;
    card.querySelector('.metric-trend').append(card.querySelector('.metric-trend span'));
    card.querySelector('.trend-line').ownerSVGElement = make('svg');
    return card;
  });
  const queryAll = ctx.document.querySelectorAll;
  ctx.document.querySelectorAll = selector => selector === '[data-metric]' ? cards : queryAll(selector);
  const boot = 1200000, now = boot + 60000;
  ctx.panelRequest = async url => {
    assert.equal(url,'/api/performance?minutes=15');
    return {ok:true,json:async () => ({now,interval:15,samples:[
      {at:boot-1,players:3,tps:8,mspt:90,rssMiB:900},{at:boot+15000,players:0,tps:20,mspt:0,rssMiB:512}
    ]})};
  };
  load('workspace');
  run("profile = {edition:'java'}");
  byId('workspace').dataset.view = 'overview';
  Object.assign(data.identity,{software:'Minecraft Java 1.21.1 · Paper 1.21.1-133-ver/1.21.1@3cb8529',minecraftVersion:'1.21.1'});
  Object.assign(data.game,{startedAt:boot,uptimeSeconds:60,performance:{tps:20,mspt:0.049,rssMiB:512}});
  load('dashboard');
  ctx.drawInstanceDetails(data); ctx.window.drawDashboard(data,[]);
  assert.equal(byId('switchInstance').getAttribute('aria-label'),'切换服务端，当前为「Minecraft」');
  await new Promise(setImmediate);
  for (const id of ['dashboardSoftware','version','bindingSoftware']) {
    assert.equal(byId(id).textContent,'Paper 1.21.1 · #133'); assert.equal(byId(id).title,data.identity.software);
  }
  for (const id of ['bindingPack','bindingPackVersion','bindingEntry']) assert.equal(byId(id).parentElement.hidden,true);
  for (const [packName,packVersion] of [['测试包',''],['','2.0'],['测试包','2.0'],['','']]) {
    Object.assign(data.identity,{packName,packVersion}); ctx.drawInstanceDetails(data);
    assert.equal(byId('bindingPack').parentElement.hidden,!packName);
    assert.equal(byId('bindingPackVersion').parentElement.hidden,!packVersion);
  }
  for (const [online,count,expected] of [[false,null,'服务端未响应'],[true,null,'在线人数未知'],
    [true,1,'服务端未返回玩家名'],[true,0,'暂无在线玩家']]) {
    assert.equal(ctx.emptyRosterMessage({online,count}),expected);
  }
  assert.deepEqual(cards.map(c => c.querySelector('strong').textContent),['0','20.0','<0.1','512']);
  assert.equal(cards[2].querySelector('small').textContent,'ms');
  for (const card of cards) {
    const path = card.querySelector('.trend-line');
    assert.equal(path.getAttribute('d'),''); assert.match(card.querySelector('.trend-dots').getAttribute('d'),/^M60\.00 /);
    assert.equal(path.ownerSVGElement.hasAttribute('hidden'),false);
    assert.equal(card.querySelector('.metric-trend span').textContent,'');
  }
  data.game.startedAt = now + 1000;
  data.game.performance.mspt = null;
  ctx.window.drawDashboard(data,[]);
  assert.equal(cards[2].querySelector('strong').textContent,'—');
  for (const card of cards) {
    assert.equal(card.querySelector('.trend-dots').getAttribute('d'),'');
    assert.equal(card.querySelector('.trend-line').ownerSVGElement.hasAttribute('hidden'),true);
  }
  data.game.online = false;
  for (const [state, roster, metric] of [
    ['offline','开服后显示在线玩家','开服后显示读数'],
    ['starting','开服完成后显示在线玩家','开服完成后显示读数'],
    ['unresponsive','服务端未响应','服务端未响应']
  ]) {
    Object.assign(data.game,{state,processActive:state !== 'offline'});
    ctx.window.drawDashboard(data,[]);
    assert.equal(byId('dashboardPlayerList').querySelector('.dash-empty').textContent,roster);
    assert.deepEqual(cards.map(c => c.querySelector('.metric-trend span').textContent),state === 'offline' ? ['','','',''] : [roster,metric,metric,metric]);
    if (state === 'offline') {
      assert.equal(byId('dashboardUptime').hidden,true);
      assert.ok(cards.every(c => c.title === '' && c.querySelector('small').textContent === ''));
    }
    assert.ok(cards.every(c => c.querySelector('strong').textContent === '—'));
  }
  Object.assign(data.game,{managed:false,processActive:false,startFailure:'启动脚本仍在等待输入',lastInactiveAt:Date.now()});
  ctx.window.drawDashboard(data,[]);
  assert.equal(byId('overviewName').textContent,'Minecraft');
  assert.equal(byId('dashboardLogTitle').textContent,'上次运行的日志');
  data.game.stoppedAt = Date.now();
  ctx.window.drawDashboard(data,[]);
  assert.match(byId('dashboardUptime').textContent,/^停于今天 \d\d:\d\d$/);
  assert.equal(byId('dashboardUptime').hidden,false);
  data.game.performance = {tps:12,mspt:60}; Object.assign(data.game,{online:true,processActive:true,startFailure:''});
  ctx.window.drawDashboard(data,[]);
  assert.deepEqual(cards.map(c => c.querySelector('.metric-flag').textContent),['','明显卡顿','过高','']);
});

test('玩家名单在人数不变时也会刷新停服、开服中和未响应提示', () => {
  const {ctx,data,load,byId,make} = page('paper');
  load('world','config','roster','rank_editor','players');
  ctx.profile = {edition:'java'};
  ctx.initialAvatar = () => make('span');
  ctx.syncMonitorRows = (list, rows) => list.replaceChildren(...rows);
  byId('workspace').dataset.view = 'players';
  Object.assign(data.game,{online:false,count:null});
  for (const [state, message] of [
    ['unresponsive','服务端没有响应。'],['offline','服务端没有开服。'],
    ['starting','服务端正在开服，完成后显示在线玩家。'],['unresponsive','服务端没有响应。']
  ]) {
    Object.assign(data.game,{state,processActive:state !== 'offline'});
    ctx.drawPlayers(data.game);
    assert.equal(byId('rosterEmptyText').textContent,message);
    assert.equal(byId('rosterEmpty').hidden,false);
  }
  Object.assign(data.game,{state:'online',online:true,processActive:true,count:2,names:['Steve','Alex']});
  ctx.drawPlayers(data.game);
  assert.deepEqual(byId('rosterList').children.map(item => item.children[0].dataset.player),['Alex','Steve']);
  assert.equal(byId('rosterEmpty').hidden,true);
  assert.deepEqual(byId('targetPlayer').children.map(option => option.value),['','Alex','Steve']);
});

test('诊断图不把停服占位当读数，少量样本按实际首尾绘制和选择', () => {
  const {ctx,byId,make,load,run} = page('paper');
  ctx.document.createElementNS = (_,tag) => make(tag);
  ctx.bindSampleSlider = () => () => {};
  ctx.monitorSegmentValue = () => 'tps';
  ctx.ResizeObserver = class { observe() {} };
  ctx.profile = {edition:'java'};
  byId('networkHistory').hidden = true;
  byId('trendChart').getBoundingClientRect = () => ({width:300,height:160,left:0});
  load('monitor');
  const paint = samples => {
    ctx.readings = samples; run('trendData = {samples:readings,interval:15,start:0,end:3600000}; drawTrend()');
  };
  for (const [samples,message] of [[[],'这段时间服务端没有运行，没有性能记录。'],[[{at:1000,tps:null}],'这段时间没有流畅度读数。']]) {
    paint(samples);
    assert.equal(byId('trendEmpty').textContent,message);
    assert.equal(byId('trendPlot').hidden,true);
  }
  paint([{at:1000,tps:null},{at:20000,tps:20}]);
  assert.equal(byId('trendPlot').hidden,false); assert.equal(byId('trendEmpty').hidden,true);
  assert.match(byId('trendStats').textContent,/只覆盖了 0 秒/); assert.equal(byId('trendStats').title,'1 个样本');
  assert.equal(run('trendScale.x(20000)'),162);
  paint([{at:1000,tps:null},{at:20000,tps:18},{at:35000,tps:null},{at:54000,tps:20},{at:70000,tps:null}]);
  assert.match(byId('trendStats').textContent,/只覆盖了 34 秒/); assert.equal(byId('trendStats').title,'2 个样本');
  assert.equal(run('trendScale.x(20000)'),36); assert.equal(run('trendScale.x(54000)'),288);
  assert.ok(!run("trendTrace.getAttribute('d')").includes('L'));
  run('trackSample(36)'); assert.equal(run('selectedAt'),20000);
  run('selectSample(1)'); assert.match(byId('trendReading').textContent,/无读数/);
  run('trackSample(288)'); assert.equal(run('selectedAt'),null);
  paint(Array.from({length:5},(_,i) => ({at:20000+i*15000,tps:20})));
  assert.match(byId('trendStats').textContent,/只覆盖了 60 秒/);
  paint(Array.from({length:6},(_,i) => ({at:20000+i*15000,tps:20})));
  assert.doesNotMatch(byId('trendStats').textContent,/只覆盖/);
  assert.equal(run('trendScale.first'),0); assert.equal(run('trendScale.last'),3600000);
});

test('设置的访达按钮只请求已绑定目录并在失败时恢复可用', async () => {
  const {ctx,load,byId} = page('fabric');
  load('instances');
  const messages = [], requests = [];
  ctx.notice = (message,error) => messages.push([message,error]);
  ctx.panelRequest = async (url,options) => {
    requests.push([url,options.method,JSON.parse(options.body)]);
    return {ok:false,json:async () => ({error:'服务端目录已变化'})};
  };
  const button = byId('revealBindingDir');
  await button.onclick({currentTarget:button});
  assert.deepEqual(requests,[['/api/finder','POST',{target:'directory'}]]);
  assert.deepEqual(messages,[['服务端目录已变化',true]]); assert.equal(button.disabled,false);
  assert.match(web('index.html'),/id="revealBindingDir"[^>]*aria-label="在访达中显示服务端目录"/);
});

test('裸装 Paper 和 Fabric 的页面按能力隐藏桥接，显示正确的文件目录与空状态', async () => {
  for (const [platform,kind,noun] of [['paper','plugins','插件'],['fabric','mods','模组']]) {
    const {ctx,caps,data,load,byId,gates} = page(platform);
    load('addons','workspace','world');
    ctx.showView = () => {}; // 本用例检查绑定更新，随后分别进入扩展和文件列表。
    ctx.applyProfile({edition:'java',capabilities:caps});
    for (const id of ['worldChunky','playerRankRow','profileCard','joinCheckCard']) {
      assert.equal(byId(id).hasAttribute('data-unavailable'),true,id);
    }
    // 没有规则桥接时，游戏规则仍可通过服务端属性修改。
    for (const id of ['all','addonsNav','playersNav','propertyPanel','worldRules','worldHeap','#backups']) {
      assert.ok(gates.includes(byId(id)),id);
      assert.equal(byId(id).hasAttribute('data-unavailable'),false,id);
    }
    assert.equal(byId('addonsNav').querySelector('span').textContent,noun);
    const badges = ['network','rules','ranks','chunky'].map(key => {
      const row = byId(key); row.dataset.extension = key; return row;
    });
    byId('extensionList').querySelectorAll = () => badges;
    data.extensions = {network:'missing',rules:'missing',ranks:'missing',chunky:'missing'};
    ctx.drawExtensions(data);
    for (const row of badges) {
      assert.equal(row.hidden,platform === 'paper');
      if (!row.hidden) assert.equal(row.querySelector('.extension-state').textContent,'未安装');
    }
    assert.equal(byId('extensionsSection').hidden,platform === 'paper');
    if (platform === 'fabric') {
      data.extensions = Object.fromEntries(badges.map(row => [row.dataset.extension,'unsupported']));
      ctx.drawExtensions(data); assert.equal(byId('extensionsSection').hidden,true);
    }
    const requested = [];
    ctx.panelRequest = async url => { requested.push(url); return {ok:true,json:async () => ({items:[],updates:[]})}; };
    byId('workspace').dataset.view = 'addons';
    ctx.window.updateAddonView(); await new Promise(setImmediate);
    assert.deepEqual(requested,['/api/addons?kind=' + kind]);
    assert.equal(byId('addonEmptyText').textContent,'还没有' + noun + '。把 .jar 文件拖到这里，或点右上角的「上传」。');
    assert.equal(byId('addonRows').children.length,0);
    for (const id of ['addonSearchLabel','addonCheck','addonFilterBar','addonTable']) assert.equal(byId(id).hidden,true,id);
    assert.equal(byId('addonEmpty').hidden,false);
    assert.equal(byId('addonCheck').disabled,true);
    assert.equal(byId('addonUpload').disabled,true);
    assert.equal(byId('addonNote').hidden,false,'运行中顶部说明为什么不能改');
    assert.match(byId('addonNoteText').textContent,new RegExp('服务端运行中，' + noun + '只能查看'));
    assert.equal(byId('addonUploadHint').hidden,true,'不能上传时不提示拖放');
    data.game.online = data.game.processActive = false; ctx.window.paintAddonControls();
    assert.equal(byId('addonUpload').disabled,false);
    assert.equal(byId('addonNote').hidden,true);
    byId('addonFiles').click = () => requested.push('选择 JAR');
    byId('addonUpload').onclick(); assert.equal(requested.at(-1),'选择 JAR');
    byId('workspace').dataset.view = 'overview'; ctx.window.updateAddonView();
    ctx.initialAvatar = () => byId('avatar');
    ctx.panelRequest = async () => ({ok:true,json:async () => ({items:[{name:'示例',file:'test.jar',enabled:true,size:1}]})});
    byId('workspace').dataset.view = 'addons'; ctx.window.updateAddonView(); await new Promise(setImmediate);
    for (const id of ['addonSearchLabel','addonCheck','addonFilterBar','addonTable']) assert.equal(byId(id).hidden,false,id);
    assert.equal(byId('addonEmpty').hidden,true);
    byId('addonSearch').value = '不存在'; byId('addonSearch').oninput();
    assert.equal(byId('addonRows').firstElementChild.cells[0].textContent,'没有匹配的文件');
  }
});

test('Paper 终端和 Fabric 文件日志按级别着色与筛选，原始行仍可导出', () => {
  const {ctx,load} = page('paper');
  load('console_tools');
  const paper = '> \x1b[33m[16:18:18 WARN]:\x1b[0m §eR5-§lPaper§r warning';
  const fabric = '[16:18:19] [Server thread/INFO]: [Not Secure] [Server] R5-Fabric-console';
  const rows = [paper,fabric].map(line => ctx.parseConsoleLine(line));
  for (const [level,query,raw] of [['WARN','R5-PAPER',paper],['INFO','r5-fabric',fabric]]) {
    const matches = ctx.filteredConsoleLines(rows,level,query);
    assert.equal(matches.length,1); assert.equal(matches[0].raw,raw);
    const [time,severity,message] = ctx.createConsoleEntry(matches[0]).children;
    assert.match(time.textContent,/^16:18:/);
    assert.equal(severity.textContent,level); assert.equal(severity.className,level.toLowerCase());
    assert.ok(message.textContent.toLowerCase().includes(query.toLowerCase()));
  }
});

test('两个裸服把白名单、管理员和封禁合成一张名单，详情里的等级和封禁期限随开停服切换', async () => {
  for (const platform of ['paper','fabric']) {
    const {ctx,data,load,byId,make,caps,run} = page(platform);
    caps.operators = true;
    load('world','config','roster','rank_editor','players');
    ctx.profile = {edition:'java',capabilities:caps};
    ctx.initialAvatar = () => make('span');
    ctx.syncMonitorRows = (list, rows) => list.replaceChildren(...rows);
    const lists = {whitelist:[{name:'Alex'}],ops:[{name:'R5Operator',level:4}],
      'banned-players':[{name:'Griefer',reason:'破坏',expires:'forever'}],'banned-ips':[{ip:'192.0.2.9',reason:'刷屏',expires:'forever'}]};
    const response = Object.fromEntries(Object.entries(lists).map(([k,entries]) => [k,{entries,revision:'rev'}]));
    const requests = [];
    ctx.panelRequest = async url => { requests.push(url); return {ok:true,json:async () => response}; };
    byId('workspace').dataset.view = 'players';
    Object.assign(data.game,{online:true,processActive:true,managed:true,names:['Steve','Alex'],count:2});
    await ctx.readGameLists();
    ctx.paintPlayersView();
    const rows = () => byId('rosterList').children.map(item => item.children[0]);
    assert.deepEqual(rows().map(row => row.dataset.player),['Alex','Steve'],'运行中默认显示在线玩家');
    const filter = value => run(`rosterFilter = '${value}'; rosterFilterChosen = true; rosterKey = ''; paintRoster();`);
    filter('all');
    assert.deepEqual(rows().map(row => row.dataset.player),['Alex','Steve','Griefer','R5Operator']);
    const tags = name => rows().find(row => row.dataset.player === name).children[2].children.map(tag => tag.textContent);
    assert.deepEqual(tags('R5Operator'),['管理员 4 级']);
    assert.deepEqual(tags('Griefer'),['已封禁']);
    assert.deepEqual(tags('Alex'),[]);
    run(`propertyData = {values:{'white-list':'true'}}; rosterKey = ''; paintRoster();`);
    assert.deepEqual(tags('Steve'),['不在白名单'],'开启白名单时只标出名单外的人');
    assert.deepEqual(tags('Alex'),[]);
    run(`propertyData = undefined; rosterKey = '';`);
    filter('whitelist'); assert.deepEqual(rows().map(row => row.dataset.player),['Alex']);
    filter('banned'); assert.deepEqual(rows().map(row => row.dataset.player),['Griefer']);
    filter('banned-ips'); assert.equal(byId('rosterList').children[0].children[0].textContent,'192.0.2.9');
    filter('ops'); assert.deepEqual(rows().map(row => row.dataset.player),['R5Operator']);
    const dialog = byId('playerDialog');
    Object.assign(dialog,{open:true}); dialog.dataset.player = 'Alex';
    ctx.paintPlayerDialog();
    assert.equal(byId('playerWhitelist').checked,true);
    assert.equal(byId('playerOp').textContent,'设为管理员……');
    assert.equal(byId('playerOpLevel').hidden,true,'运行中只能授予默认等级');
    assert.equal(byId('playerBanExpiry').disabled,true,'运行中只能永久封禁');
    assert.equal(byId('playerKick').hidden,false);
    Object.assign(data.game,{online:false,processActive:false,names:[]});
    ctx.paintPlayerDialog();
    assert.equal(byId('playerOpLevel').hidden,false);
    assert.equal(byId('playerBanExpiry').disabled,false);
    assert.equal(byId('playerKick').hidden,true);
    dialog.dataset.player = 'R5Operator'; ctx.paintPlayerDialog();
    assert.equal(byId('playerOp').textContent,'撤销管理员');
    assert.match(byId('playerOpHint').textContent,/4 级 · 可以使用全部指令，包括停服/);
    run(`rosterFilterChosen = false; rosterKey = ''; paintRoster();`);
    assert.deepEqual(rows().map(row => row.dataset.player),['Alex','Griefer','R5Operator'],'停服时默认显示全部玩家');
    assert.deepEqual(requests.filter(url => url.endsWith('/lists')),['/api/config/lists']);
  }
});

test('定时任务按能力筛选操作，立即执行核对受管进程，原任务的等空服条件不会丢失', async () => {
  const {ctx,data,caps,load,byId} = page('fabric');
  let action = 'backup';
  ctx.monitorSegmentValue = () => action;
  load('world','schedules');
  byId('workspace').dataset.view = 'schedules';
  byId('scheduleEditor').open = true;
  const task = {id:'1',name:'公告',enabled:true,action:'command',rule:{type:'daily',times:['18:00']}};
  ctx.panelRequest = async () => ({ok:true,json:async () => ({
    now:'2026-12-07T09:00:00Z',timezone:'UTC',tasks:[task]
  })});
  const refresh = ctx.window.updateScheduleView, empty = byId('scheduleEmptyOnly');
  const backup = byId('scheduleAction').querySelector('[value=backup]');
  data.game.online = data.game.processActive = false;
  await refresh();
  assert.equal(backup.hidden,false); assert.equal(backup.disabled,false);
  assert.equal(byId('saveSchedule').disabled,false); assert.equal(byId('scheduleEmptyOption').hidden,false);
  const more = byId('scheduleRows').children[0].children.at(-1);
  const runNow = byId('scheduleMenu').querySelector('[value=run]');
  more.onclick(); assert.equal(runNow.disabled,true); assert.match(runNow.title,/开服后/);
  data.game.online = data.game.processActive = true;
  more.onclick(); assert.equal(runNow.disabled,false);
  data.game.managed = false;
  more.onclick(); assert.equal(runNow.disabled,true);
  caps.worlds = false;
  await refresh(); assert.equal(backup.hidden,false); assert.equal(backup.disabled,true);
  assert.equal(byId('saveSchedule').disabled,true);
  action = 'command'; empty.checked = true;
  await refresh(); assert.equal(backup.hidden,true); assert.equal(empty.checked,true);
  assert.equal(byId('scheduleEmptyOption').hidden,false); assert.match(byId('scheduleSupportHint').textContent,/空服/);
  empty.checked = false;
  await refresh(); assert.equal(byId('scheduleEmptyOption').hidden,true); assert.equal(byId('saveSchedule').disabled,false);
});

test('列表行写清执行条件，已结束的一次性任务单独分组，立即执行影响玩家时先确认', async () => {
  const {ctx,data,load,byId} = page('paper');
  ctx.monitorSegmentValue = () => 'daily';
  load('world','schedules');
  byId('workspace').dataset.view = 'schedules';
  const tasks = [
    {id:'b',name:'每日备份',enabled:true,action:'backup',rule:{type:'daily',times:['04:00']},emptyOnly:true,emptyWait:'30m',
      nextAt:'2026-12-08T04:00:00Z',last:{status:'skipped',at:'2026-12-07T04:30:00Z',message:'一直有玩家在线'}},
    {id:'r',name:'周末重启',enabled:true,action:'restart',rule:{type:'weekly',times:['05:00'],weekdays:[6,0]},
      announcements:[{seconds:300,message:'x'}],nextAt:'2026-12-12T05:00:00Z'},
    {id:'o',name:'等空服时备份',enabled:false,action:'backup',rule:{type:'once',at:'2026-12-07T08:00'},emptyOnly:true,emptyWait:'24h',
      last:{status:'success',at:'2026-12-07T08:03:00Z',message:'当前存档已备份'}}
  ];
  const requests = [];
  ctx.panelRequest = async (url,options) => {
    if (options?.body) requests.push(JSON.parse(options.body));
    return {ok:true,json:async () => ({now:'2026-12-07T09:00:00Z',timezone:'UTC',tasks})};
  };
  const confirms = [];
  ctx.confirmAction = async (title,message,accept,options = {}) => { confirms.push([title,accept,Boolean(options.danger)]); return true; };
  ctx.notice = () => {};
  await ctx.window.updateScheduleView();
  const [first,second] = byId('scheduleRows').children, [done] = byId('scheduleDoneRows').children;
  assert.equal(byId('scheduleRows').children.length,2); assert.equal(byId('scheduleDone').hidden,false);
  assert.equal(first.children[1].children[1].textContent,'备份 · 每天 04:00 · 等空服时，最多等 30 分钟');
  assert.equal(first.children[1].children[2].textContent,'上次跳过 · 今天 04:30 · 一直有玩家在线');
  assert.equal(first.children[1].children[2].dataset.status,'skipped');
  assert.equal(first.children[2].children[1].textContent,'明天 04:00');
  assert.equal(second.children[1].children[1].textContent,'重启 · 周末 05:00 · 到点执行，提前公告');
  assert.equal(done.children[0].children[0].hidden,true); assert.equal(done.children[0].children[1].hidden,false);
  data.game.count = 3;
  second.children.at(-1).onclick();
  await byId('scheduleMenu').onclick({target:{closest:() => ({value:'run'})}});
  assert.deepEqual(confirms,[['立即重启服务端？','立即重启',true]]);
  first.children.at(-1).onclick();
  await byId('scheduleMenu').onclick({target:{closest:() => ({value:'run'})}});
  assert.equal(confirms.length,1);
  assert.deepEqual(requests.map(r => [r.op,r.id]),[['run','r'],['run','b']]);
  await byId('clearScheduleDone').onclick({currentTarget:byId('clearScheduleDone')});
  assert.deepEqual(requests.at(-1),{op:'delete',id:'o'});
});

test('启用开关各自保存，失败时退回原状态并说明原因', async () => {
  const {ctx,load,byId} = page('paper');
  load('world','schedules');
  byId('workspace').dataset.view = 'schedules';
  const task = {id:'t',name:'晚间公告',enabled:true,action:'command',commands:['say hi'],rule:{type:'daily',times:['20:00']},nextAt:'2026-12-07T20:00:00Z'};
  let fail = true;
  const messages = [];
  ctx.notice = (text,error) => messages.push([text,error]);
  ctx.panelRequest = async (url,options) => {
    if (options?.body && fail) return {ok:false,json:async () => ({error:'数据库暂时不可写'})};
    return {ok:true,json:async () => ({now:'2026-12-07T09:00:00Z',timezone:'UTC',tasks:[task]})};
  };
  await ctx.window.updateScheduleView();
  const toggle = byId('scheduleRows').children[0].children[0].children[0];
  toggle.checked = false;
  await toggle.onchange();
  assert.equal(toggle.checked,true); assert.equal(toggle.disabled,false);
  assert.deepEqual(messages,[['数据库暂时不可写',true]]);
});

test('备份页：立即备份和等空服时备份在工具栏，自动备份摘要链接定时任务，等待中可以取消', async () => {
  const {ctx,data,load,byId} = page('paper');
  load('world','schedules','backups');
  const views = web('index.html').split(/<section\b[^>]* data-views="([^"]+)"[^>]*>/);
  const backups = views[views.indexOf('backups') + 1], schedules = views[views.indexOf('schedules') + 1];
  assert.match(backups,/class="page-toolbar"[\s\S]*id="backupWorld"/);
  assert.match(schedules,/class="page-toolbar"[\s\S]*id="newSchedule"/);
  for (const html of [backups,schedules]) assert.doesNotMatch(html,/maintenanceCard|planMaintenance/);
  for (const name of ['schedules.js','backups.js','world.js']) assert.doesNotMatch(web(name),/schedule-empty-(?:backup|restart)/,name);
  let tasks = [];
  const requests = [];
  ctx.panelRequest = async (url,options) => {
    if (options?.body) requests.push(JSON.parse(options.body));
    return {ok:true,json:async () => ({now:'2026-12-07T09:00:10+09:00',timezone:'Asia/Tokyo',tasks})};
  };
  ctx.notice = () => {};
  Object.assign(data,{backups:{points:[
    {id:'split',world:'world',at:1000,reason:'empty',bytes:1024,dimensions:['主世界','下界','末地']},
    {id:'old',world:'旧世界',at:0,reason:'manual',bytes:512,dimensions:['主世界']}
  ]}});
  data.game.managed = true;
  byId('workspace').dataset.view = 'backups';
  ctx.paintWorldViews();
  await new Promise(setImmediate);
  const [split, old] = byId('backupList').children;
  assert.equal(split.children[0].children[0].children[1].textContent,'空服时');
  assert.equal(split.children[0].children[1].hidden,true);
  assert.equal(old.children[0].children[1].textContent,'来自存档 旧世界 · 只含主世界');
  assert.deepEqual(split.children[2].children.map(button => [button.textContent,button.dataset.op,button.dataset.point]),[['恢复','restore','split'],['删除','delete','split']]);
  assert.equal(byId('backupCount').textContent,'共 2 份 · 1.5 KiB');
  assert.equal(byId('backupAutoText').textContent,'还没有设置自动备份');
  assert.equal(byId('backupAutoLink').href,'#schedules?new=backup');
  for (const id of ['scheduleBackup','backupWorld']) assert.equal(byId(id).hidden,false,id);
  await byId('scheduleBackup').onclick({currentTarget:byId('scheduleBackup')});
  assert.deepEqual(requests.at(-1),{op:'create',task:{name:'等空服时备份',enabled:true,action:'backup',
    rule:{type:'once',at:'2026-12-07T09:01'},emptyOnly:true,emptyWait:'24h'}});
  tasks = [{id:'wait',name:'等空服时备份',enabled:false,running:true,action:'backup',emptyOnly:true,emptyWait:'24h',rule:{type:'once',at:'2026-12-07T09:01'}},
    {id:'daily',name:'每日备份',enabled:true,action:'backup',rule:{type:'daily',times:['04:00']},nextAt:'2026-12-08T04:00:00+09:00'}];
  await ctx.window.scheduleBook.read();
  data.game.count = 2;
  ctx.paintWorldViews();
  assert.equal(byId('backupPending').hidden,false); assert.match(byId('backupPendingText').textContent,/当前 2 人在线/);
  assert.equal(byId('scheduleBackup').hidden,true);
  assert.equal(byId('backupAutoText').textContent,'每天 04:00 自动备份 · 下次 明天 04:00');
  assert.equal(byId('backupAutoLink').href,'#schedules');
  await byId('cancelBackup').onclick({currentTarget:byId('cancelBackup')});
  assert.deepEqual(requests.at(-1),{op:'delete',id:'wait'});
  data.game.online = data.game.processActive = false; ctx.paintWorldViews();
  assert.equal(byId('scheduleBackup').hidden,true);
  assert.equal(byId('backupWorld').hidden,false);
});

test('自动备份保留份数：有自动备份才显示，会删掉旧备份时先确认', async () => {
  const {ctx,data,load,byId} = page('paper');
  const select = byId('backupKeep');
  select.options = ['0','5','10'].map(value => ({value})); select.add = option => select.options.push(option); select.value = '0';
  load('world','schedules','backups');
  ctx.actionRevision = 0; ctx.refreshState = () => {}; ctx.Option = function(label,value) { return {label,value}; };
  ctx.panelRequest = async () => ({ok:true,json:async () => ({now:'2026-12-07T09:00:10+09:00',timezone:'Asia/Tokyo',tasks:[]})});
  byId('workspace').dataset.view = 'backups';
  const point = (id,reason,world = 'world') => ({id,world,reason,at:1000,bytes:1});
  data.backups = {points:[point('a','manual')],keep:0};
  ctx.paintWorldViews(); await new Promise(setImmediate);
  assert.equal(byId('backupKeepRow').hidden,true,'只有手动备份时不打扰');
  data.backups = {points:[...Array.from({length:7},(_,i) => point('s' + i,i % 2 ? 'scheduled' : 'empty')),point('m','manual'),point('o','scheduled','旧世界')],keep:12};
  ctx.paintWorldViews();
  assert.equal(byId('backupKeepRow').hidden,false); assert.equal(select.value,'12'); assert.equal(select.options.at(-1).label,'最近 12 份');
  assert.equal(byId('backupList').children.find(row => row.children[2].children[0].dataset.point === 's1').children[0].children[0].children[1].textContent,'定时');
  const sent = [], asked = [];
  ctx.postAction = async body => { sent.push(body); return {message:'已保存'}; };
  ctx.notice = () => {};
  let accept = false;
  ctx.confirmAction = async (title,message) => { asked.push(message); return accept; };
  select.value = '5'; await select.events.change();
  assert.equal(sent.length,0); assert.match(asked[0],/最早的 3 份/); assert.equal(select.value,'12','取消后退回原值');
  accept = true; select.value = '5'; await select.events.change();
  assert.deepEqual({...sent[0]},{action:'set-backup-keep',current:'world',keep:5}); assert.equal(sent.length,1); assert.equal(select.value,'5');
  select.value = '10'; await select.events.change();
  assert.equal(asked.length,2,'不会删东西时直接保存'); assert.equal(sent.at(-1).keep,10);
});

test('确认接入保存完整路径提示，重选目录沿用完整输入', () => {
  const {ctx,load,run,byId,make} = page('fabric');
  load('instances');
  run('registry = {canBrowse:false}');
  ctx.Option = function(label,value) { return Object.assign(make('option',label),{value}); };
  const entry = byId('instanceEntry'); entry.add = item => entry.append(item); entry.selectedOptions = [];
  for (const dir of ['/test/短路径','C:\\' + '很长的目录📁\\'.repeat(12) + 'Fabric 测试服']) {
    ctx.showInstanceProfile({dir,entries:['start.sh']});
    const path = byId('inspectedDir');
    assert.equal(path.title,dir);
    assert.equal(path.children.map(part => part.textContent).join(''),dir);
    byId('chooseAgain').onclick();
    assert.equal(byId('instanceDir').value,dir);
    assert.equal(byId('chooseInstance').hidden,false);
  }
});

test('Paper 和 Fabric 的命令通过相同发送入口进入上下键历史，快捷查询保留输入草稿', async () => {
  for (const platform of ['paper','fabric']) {
    const {ctx,load,run,byId,data} = page(platform);
    load('console_tools','app');
    ctx.state = data; run('panelData = state; connected = true');
    const command = byId('command'), event = {preventDefault() {}}, sent = [];
    const arrow = key => command.onkeydown({...event,key});
    let accepted = true;
    ctx.panelRequest = async (_url,options) => {
      sent.push(JSON.parse(options.body).command);
      return {ok:accepted,json:async () => accepted ? {message:'已发送'} : {error:'发送失败'}};
    };
    arrow('ArrowUp'); assert.equal(command.value,'');
    command.value = 'say hello'; await byId('commandForm').onsubmit(event);
    command.value = '还在输入';
    const quick = byId('list'); quick.dataset.query = 'list';
    await byId('shortcuts').events.click({target:{closest:() => quick}});
    assert.deepEqual(sent,['say hello','list']); assert.equal(command.value,'还在输入');
    for (const [key,want] of [['ArrowUp','list'],['ArrowUp','say hello'],['ArrowDown','list'],['ArrowDown','还在输入']]) {
      arrow(key); assert.equal(command.value,want);
    }
    accepted = false; command.value = 'failed'; await byId('commandForm').onsubmit(event);
    arrow('ArrowUp'); assert.equal(command.value,'list');
    arrow('ArrowDown'); assert.equal(command.value,'failed');
    load('instances');
    let reloads = 0;
    ctx.beforeDraftUnload = () => {};
    ctx.window.history = {replaceState:(_s,_t,url) => assert.equal(url.hash,'#overview')};
    ctx.location.reload = () => { reloads++; };
    ctx.reloadInstance();
    assert.equal(reloads,1); assert.equal(ctx.hasPanelInstance(),false);
  }
});

test('自定义程序的停服和重启确认说明实际操作，Java 服务端说明存档影响', async () => {
  const {ctx,load,run,byId,data} = page('custom');
  load('console_tools','app');
  ctx.state = data;
  run('panelData = state');
  let confirmation;
  ctx.confirmAction = (title, message, verb) => { confirmation = [title,message,verb]; return false; };
  for (const [edition,action,expected] of [
    ['custom','stop-server',['确定停止程序？','将向当前程序发送停止指令。','停止程序']],
    ['custom','restart-server',['确定重启程序？','程序退出后将重新启动。','重启程序']],
    ['java','stop-server',['确定停服？','将保存 world，在线玩家会断开连接。','保存并停服']]
  ]) {
    ctx.profile = {edition};
    await byId('powerActions').onclick({target:{closest:() => ({dataset:{power:action}})}});
    assert.deepEqual(confirmation,expected);
  }
});

test('停服迟迟停不下来才出现强制结束，确认说明后果，已经停好时不再发送', async () => {
  const {ctx,load,run,byId,data} = page('paper');
  const powers = ['start-server','restart-server','stop-server'].map(power => Object.assign(ctx.make('button'),{dataset:{power}}));
  byId('powerActions').querySelectorAll = () => powers;
  load('console_tools','app');
  Object.assign(ctx,{state:data,paintWorldViews() {},refreshState() {},profile:{edition:'java'}});
  run('panelData = state; connected = true; trendData = undefined; paintWorldViews = refreshState = () => {}');
  const sent = [], notices = [];
  ctx.postAction = async body => { sent.push(body); return {message:'服务端已强制结束'}; };
  ctx.notice = text => notices.push(text);
  let asked;
  ctx.confirmAction = async (title,message,verb,options) => { asked = {title,message,verb,...options}; return true; };
  const force = byId('forceStop'), shown = () => powers.filter(button => !button.hidden).map(button => button.dataset.power);
  Object.assign(data.world,{busy:true,progress:'正在停服'});
  ctx.paintWorldControls();
  assert.equal(force.hidden,true); assert.deepEqual(shown(),['restart-server','stop-server']);
  Object.assign(data.world,{progress:'正在停服，服务端还没停下来，已等 45 秒'}); data.game.stopStalled = true;
  ctx.paintWorldControls();
  assert.equal(force.hidden,false); assert.deepEqual(shown(),[]);
  await force.onclick();
  assert.deepEqual({...sent[0]},{action:'force-stop-server',current:'world'}); assert.equal(sent.length,1);
  assert.equal(asked.danger,true); assert.match(asked.items.join(),/进度会丢失[\s\S]*重启或恢复，会接着做完/);
  // 等满之后操作已经结束，还能再停一次，也还能强制结束。
  data.world.busy = false; ctx.paintWorldControls();
  assert.equal(force.hidden,false); assert.deepEqual(shown(),['restart-server','stop-server']);
  ctx.confirmAction = async () => { delete data.game.stopStalled; return true; };
  await force.onclick();
  assert.equal(sent.length,1); assert.match(notices.at(-1),/不用强制结束/);
  ctx.paintWorldControls(); assert.equal(force.hidden,true);
});

test('控制台记住采集开关，导出的原文跟随当前选择', async () => {
  const saved = new Map();
  function openConsole() {
    const p = page('paper');
    p.ctx.localStorage = {getItem:k => saved.get(k), setItem:(k,v) => saved.set(k,v)};
    p.ctx.document.hidden = true;
    p.load('console_tools','app');
    return p;
  }
  const {ctx, byId, run} = openConsole();
  let exported;
  ctx.Blob = Blob;
  ctx.URL = {createObjectURL:blob => { exported = blob; return 'blob:test'; }};
  ctx.document.body = {append() {}};
  ctx.document.createElement = () => ({click() {}, remove() {}});
  ctx.raw = fs.readFileSync(require.resolve('../backend/testdata/paper-1.21.1-133-ticks.log'),'utf8').split('\n')[0];
  run('entries = [appendLog(raw, true), appendLog(raw, false)]');
  const toggle = byId('showCollection');
  assert.equal(toggle.checked,false);
  byId('exportLog').onclick();
  assert.equal(await exported.text(),ctx.raw + '\n');
  toggle.checked = true;
  toggle.onchange();
  assert.equal(openConsole().byId('showCollection').checked,true);
  byId('exportLog').onclick();
  assert.equal(await exported.text(),(ctx.raw + '\n').repeat(2));
});

test('开服失败后全局横幅显示原因，下一次启动清除旧提示', () => {
  const {ctx,load,run,byId,data} = page('paper');
  load('console_tools','app','instances');
  Object.assign(ctx,{state:data, trendData:null, paintWorldViews() {}});
  run("panelData = state; connected = true; pageInstance = '/game'");
  Object.assign(data.game,{online:false,processActive:false,state:'startup-failed',startFailure:'找不到 Java'});
  byId('workspace').dataset.view = 'settings';
  ctx.paintWorldControls();
  assert.equal(byId('status').textContent,'启动失败');
  assert.equal(byId('status').title,'找不到 Java');
  assert.equal(byId('controlHint').hidden,false);
  assert.equal(byId('controlHint').dataset.tone,'danger');
  assert.equal(byId('controlHintText').textContent,'启动失败：找不到 Java');
  assert.equal(byId('controlHintLink').hidden,false);
  assert.equal(byId('worldProgress').textContent,'');
  Object.assign(data.game,{processActive:true,state:'starting',startFailure:''});
  ctx.paintWorldControls();
  assert.equal(byId('status').textContent,'开服中');
  assert.equal(byId('status').title,'');
  assert.equal(byId('controlHint').hidden,true);
  Object.assign(data.game,{processActive:true,online:true,managed:false,state:'online'});
  ctx.paintWorldControls();
  assert.equal(byId('controlHint').hidden,false);
  assert.match(byId('controlHintText').textContent,/其他控制台运行/);
});

test('从面板移除需要停服并输入完整服名', async () => {
  const {ctx,load,run,byId,data,make} = page('paper');
  load('console_tools','app','instances');
  data.identity.name = '海岛服';
  ctx.state = data; ctx.trendData = null;
  ctx.paintWorldViews = () => {};
  run("panelData = state; connected = true; pageInstance = '/game'");
  const button = byId('removeInstance'), dialog = byId('confirmDialog');
  byId('confirmMatchLabel').append(make('span'));
  dialog.showModal = () => { dialog.open = true; };
  dialog.close = () => { dialog.open = false; };
  ctx.paintWorldControls();
  assert.equal(button.disabled,true);
  assert.equal(button.title,'请先停服');
  Object.assign(data.game,{online:false, processActive:false});
  ctx.paintWorldControls();
  assert.equal(button.disabled,false);
  const sent = []; let reloads = 0;
  ctx.postInstance = async (action,body) => sent.push([action,body.name]);
  ctx.reloadInstance = () => { reloads++; };
  const wait = button.onclick({currentTarget:button});
  assert.match(byId('confirmMessage').textContent,/不删除服务端文件和存档/);
  assert.match(byId('confirmMatchLabel').firstElementChild.textContent,/输入服务端名称 海岛服/);
  const field = byId('confirmMatch'), accept = byId('confirmAccept');
  for (const [value,blocked] of [['',true],['海岛',true],['海岛服',false]]) {
    field.value = value; field.oninput(); assert.equal(accept.disabled,blocked);
  }
  byId('confirmForm').onsubmit({preventDefault() {}});
  await wait;
  assert.deepEqual(sent,[['remove','海岛服']]);
  assert.equal(reloads,1);
});

test('确认框直接关闭也会取消，上一轮排队的 close 不影响刚打开的确认', async () => {
  const {ctx,load,byId,make} = page('paper');
  load('console_tools','app');
  const dialog = byId('confirmDialog'), queued = [];
  byId('confirmMatchLabel').append(make('span'));
  dialog.showModal = () => { dialog.open = true; };
  dialog.close = () => {
    dialog.open = false;
    queued.push(() => dialog.onclose?.());
  };
  function open() {
    const call = {};
    ctx.confirmAction('确认备份？','','备份').then(result => { call.result = result; });
    return call;
  }
  const first = open();
  dialog.close();
  const second = open();
  queued.shift()();
  await Promise.resolve();
  assert.equal(first.result,false);
  assert.equal(second.result,undefined);
  byId('confirmForm').onsubmit({preventDefault() {}});
  const third = open();
  queued.shift()();
  await Promise.resolve();
  assert.equal(second.result,true);
  assert.equal(third.result,undefined);
  dialog.close(); queued.shift()();
  await Promise.resolve();
  assert.equal(third.result,false);
  const fourth = open();
  dialog.oncancel({preventDefault() {}});
  await Promise.resolve();
  assert.equal(dialog.open,false);
  assert.equal(fourth.result,false);
});

test('首屏绘制后才启用动效，菜单按视口两侧剩余空间选择方向并对齐触发按钮', () => {
  const {ctx,byId,load} = page('paper'), frames = [];
  ctx.requestAnimationFrame = fn => { frames.push(fn); };
  load('workspace');
  ctx.enableMotionAfterPaint();
  assert.equal(byId('html').dataset.motion,undefined);
  frames.shift()();
  assert.equal(byId('html').dataset.motion,undefined);
  frames.shift()();
  assert.equal(byId('html').dataset.motion,'');
  const menu = byId('instancePop'), button = byId('switchInstance');
  Object.assign(menu,{offsetWidth:140,offsetHeight:100});
  button.getBoundingClientRect = () => ({left:10,right:110,top:16,bottom:48});
  ctx.positionPanelMenu(menu,button,true);
  assert.deepEqual([menu.dataset.side,menu.style.top,menu.style.left],['bottom','52px','10px']);
  button.getBoundingClientRect = () => ({left:780,right:880,top:530,bottom:562});
  ctx.positionPanelMenu(menu,button);
  assert.deepEqual([menu.dataset.side,menu.style.top,menu.style.left],['top','426px','740px']);
});

test('分段切换丢失结束事件仍会收尾，旧定时、隐藏面板和减弱动效不会留下入场标记', () => {
  const {ctx,byId,load} = page('paper');
  const group = byId('levelButtons'), pane = byId('lines'), timers = new Set();
  const reduced = {matches:false,addEventListener(type,fn) { this.change = fn; }};
  ctx.matchMedia = query => query.includes('prefers-reduced-motion') ? reduced : {addEventListener() {}};
  const queryAll = ctx.document.querySelectorAll;
  ctx.document.querySelectorAll = selector => selector === '.segments,.view-nav' ? [group] : queryAll(selector);
  let update, selected;
  ctx.MutationObserver = class { constructor(fn) { update = fn; } observe() {} };
  group.setAttribute('aria-controls','lines');
  group.querySelector = () => selected;
  group.getClientRects = () => [1];
  pane.getClientRects = () => pane.hidden ? [] : [1];
  const timing = {activeDuration:240,endTime:305};
  const animation = {animationName:'segment-in',effect:{getComputedTiming:() => timing},
    get finished() { throw Error('不应等动画的 finished 回执'); }};
  let animations = [animation];
  pane.getAnimations = () => animations;
  ctx.setTimeout = (fn,delay) => { const timer = {fn,delay}; timers.add(timer); return timer; };
  ctx.clearTimeout = timer => timers.delete(timer);
  load('workspace');
  function switchSegment() { selected = {getClientRects:() => [1]}; update(); }
  const hasMarker = () => Object.hasOwn(pane.dataset,'segmentEnter');
  switchSegment();
  assert.equal(hasMarker(),false);
  byId('html').setAttribute('data-motion','');
  switchSegment();
  assert.equal(hasMarker(),true);
  const [old] = timers;
  assert.ok(old,'入场动效应有独立的收尾定时器');
  assert.ok(old.delay > timing.endTime && old.delay <= timing.endTime + 100);
  update();
  assert.deepEqual([...timers],[old]);
  animation.currentTime = 80;
  switchSegment();
  assert.equal(animation.currentTime,0);
  const [current] = timers;
  assert.equal(timers.size,1); assert.notEqual(current,old);
  old.fn(); assert.equal(hasMarker(),true);
  current.fn(); assert.equal(hasMarker(),false); assert.equal(timers.size,0);
  switchSegment();
  reduced.matches = true; reduced.change();
  assert.equal(hasMarker(),false); assert.equal(timers.size,0);
  switchSegment(); assert.equal(hasMarker(),false);
  reduced.matches = false;
  pane.hidden = true; switchSegment(); assert.equal(hasMarker(),false);
  pane.hidden = false;
  for (const [activeDuration,endTime] of [[0,100],[240,0],[Infinity,Infinity]]) {
    Object.assign(timing,{activeDuration,endTime}); switchSegment(); assert.equal(hasMarker(),false);
  }
  for (const inactive of [[{animationName:'segment-in',effect:null}],[]]) {
    animations = inactive;
    switchSegment(); assert.equal(hasMarker(),false); assert.equal(timers.size,0);
  }
});

test('玩家详情的延迟图首屏和刷新保持静态，切换时段只在最新响应已显示时淡入', async () => {
  const {ctx,byId,load} = page('paper');
  const chart = byId('networkChart'), shown = [];
  let minutes = '60', deliver;
  byId('playerStatusSection').hidden = true;
  ctx.profile = {edition:'java'};
  ctx.hasPlayerNetwork = () => true;
  ctx.monitorSegmentValue = () => minutes;
  ctx.enterSegment = pane => shown.push(pane === chart && !pane.hidden);
  ctx.panelRequest = () => new Promise(resolve => { deliver = resolve; });
  load('monitor');
  Object.assign(byId('playerDialog'),{open:true}); byId('playerDialog').dataset.player = 'Alex';
  byId('playerStatusSection').hidden = false;
  function startRead(value) {
    minutes = value;
    const done = ctx.updatePlayerHistory(), send = deliver;
    return async (ok = true) => {
      send({ok,json:async () => ({start:0,end:60000,interval:15,closedAt:null,player:[],server:[]})});
      await done;
    };
  }
  const first = startRead('60');
  assert.equal(chart.hidden,true); await first();
  const refresh = startRead('60'); await refresh();
  assert.equal(chart.hidden,false); assert.deepEqual(shown,[]);
  const old = startRead('15'), latest = startRead('60');
  await old(); assert.equal(chart.hidden,true); assert.deepEqual(shown,[]);
  await latest(false); assert.equal(chart.hidden,true); assert.deepEqual(shown,[]);
  const retry = startRead('60'); await retry();
  const poll = startRead('60'); await poll();
  assert.deepEqual(shown,[true]);
});

test('倒计时和任务状态变化后保留任务行、开关及行菜单按钮', async () => {
  const {ctx,byId,load} = page('paper');
  byId('workspace').dataset.view = 'schedules';
  const task = {id:'task',name:'保存',action:'command',enabled:true,rule:{type:'daily',times:['08:00']},nextAt:'2026-12-07T09:00:20Z'};
  const state = {now:'2026-12-07T09:00:00Z',timezone:'UTC',tasks:[task]};
  ctx.panelRequest = async () => ({ok:true,json:async () => state});
  load('world','schedules');
  await ctx.window.updateScheduleView();
  const list = byId('scheduleRows'), row = list.firstElementChild;
  const checkbox = row.children[0].children[0], menu = row.children[3];
  assert.equal(row.children[2].children[1].textContent,'20 秒后');
  state.now = '2026-12-07T09:00:05Z';
  state.tasks = [{...task,id:'other',name:'另一任务'}, {...task,name:'新名称',enabled:false}];
  await ctx.window.updateScheduleView();
  assert.equal(list.children[1],row); assert.equal(row.children[2].children[1].textContent,'已停用');
  assert.equal(row.children[0].children[0],checkbox); assert.equal(checkbox.checked,false);
  assert.equal(row.children[3],menu); assert.equal(menu.getAttribute('aria-label'),'「新名称」的操作');
  state.tasks.shift(); await ctx.window.updateScheduleView();
  assert.equal(list.firstElementChild,row);
});

test('玩家网络图移动采样窗口时只更新读数和坐标，保留滑块和同一告警链接', () => {
  const {ctx,byId,make,load} = page('paper');
  ctx.profile = {edition:'java'}; ctx.entryLabel = name => name + '入口';
  byId('workspace').dataset.view = 'overview'; byId('networkHistory').hidden = true;
  load('monitor');
  const box = make('div'), paint = ctx.makeNetworkChart(box);
  const data = {start:0,end:90000,interval:15,closedAt:null,player:[{at:75000,ms:30,route:'测试'}],server:[{at:75000,tps:20}],
    warnings:[{at:72000,behindMs:2000}]};
  paint(data);
  const [header,series,,,scrubber,,warnings] = box.children;
  const plot = series.children[2].children[1], [path,,marks] = plot.children;
  const [slider,warning,mark] = [scrubber.children[1],warnings.children[1],marks.firstElementChild];
  const before = path.getAttribute('d'), position = mark.children[1].getAttribute('x1');
  Object.assign(data,{start:15000,end:105000}); data.player.push({at:90000,ms:60});
  paint(data);
  assert.equal(box.firstElementChild,header); assert.equal(box.children[4].children[1],slider);
  assert.equal(plot.firstElementChild,path); assert.notEqual(path.getAttribute('d'),before);
  assert.equal(marks.firstElementChild,mark); assert.notEqual(mark.children[1].getAttribute('x1'),position);
  assert.equal(warnings.children[1],warning); assert.match(slider.getAttribute('aria-valuetext'),/60 ms/);
  data.player = []; data.server = []; data.warnings = []; paint(data);
  assert.equal(scrubber.hidden,true); assert.equal(warnings.children.length,1);
  assert.equal(series.children[1].hidden,false); assert.equal(series.children[2].hidden,true);
});

// 使用页面脚本实际的表单、任务回调和按钮入口，测试期间不启动系统文件选择器或浏览器。
function provisionPage() {
  const p = page('paper'), {ctx,byId,make,data,load} = p;
  const streams = [], stored = new Map(), stepButtons = Array.from({length:3}, () => make('button')), notices = [];
  Object.assign(ctx, {
    registry:{canProvision:true,canManageJava:true,canBrowse:true}, instanceStale:false, reloadingInstance:false, pageInstance:'/servers/old',
    profile:{edition:'java'}, enterSegment() {}, setDrawer() {}, notice:text => notices.push(text), dismissNotice() {},
    backupSize:n => n + ' B', localStorage:{getItem:k => stored.get(k),setItem:(k,v) => stored.set(k,v)},
    EventSource:class { constructor(url) { this.url = url; streams.push(this); } close() { this.closed = true; }
      send(job) { this.onmessage({data:JSON.stringify(job)}); } }
  });
  data.game.online = data.game.processActive = false;
  byId('createSteps').querySelectorAll = () => stepButtons;
  for (const id of ['createDialog','javaDialog']) {
    const dialog = byId(id);
    dialog.showModal = () => { dialog.open = true; };
    dialog.close = () => { dialog.open = false; dialog.onclose?.(); };
  }
  const form = byId('createForm');
  form.elements = {serverType:{value:'paper'}};
  form.reset = () => {
    form.elements.serverType.value = 'paper'; byId('createName').value = '我的服务器'; byId('createEula').checked = false;
  };
  for (const id of ['createName','createParent','createPort']) byId(id).reportValidity = () => true;
  Object.defineProperty(byId('createPort'), 'valueAsNumber', {get() { return Number(this.value); }});
  for (const id of ['createVersion','createLoader','javaChoice']) {
    const el = byId(id), replace = el.replaceChildren;
    el.replaceChildren = function(...options) { replace.call(this,...options); this.value = options[0]?.value || ''; };
    Object.defineProperty(el, 'selectedIndex', {set(i) { this.value = this.children[i]?.value || ''; }});
  }
  load('provision');
  const chooseType = type => { form.elements.serverType.value = type; form.onchange({target:{name:'serverType'}}); };
  return {...p,streams,stored,stepButtons,notices,chooseType,flush:() => new Promise(setImmediate),submit:() => form.onsubmit({preventDefault() {}})};
}

test('四类版本从打开时并发预取，同一步切换类型后丢弃旧回包，版本和加载器可分别重试', async () => {
  const {ctx,byId,load,flush,chooseType} = provisionPage();
  const waiting = new Map(), requests = [], version = byId('createVersion'), loader = byId('createLoader');
  ctx.panelRequest = url => new Promise(resolve => {
    const endpoint = url.slice('/api/provision/'.length);
    requests.push(endpoint); waiting.set(endpoint, (body,status = 200) => resolve(Response.json(body,{status})));
  });
  load('create_server'); ctx.window.openCreateServer();
  assert.deepEqual(requests.slice().sort(), ['fabric','neoforge','paper','vanilla'].map(type => 'versions?type=' + type));
  assert.equal(version.getAttribute('aria-busy'),'true'); assert.equal(byId('createVersionPane').hidden,false);
  const selectType = async type => { chooseType(type); await Promise.resolve(); };
  await selectType('fabric');
  waiting.get('versions?type=paper')({versions:['1.19']}); await flush();
  assert.equal(version.value,''); assert.equal(version.getAttribute('aria-busy'),'true');
  waiting.get('versions?type=fabric')({versions:['1.16.5','1.21.1','1.20.1'],disabledVersions:['1.16.5'],loaders:['仅适用于首项']});
  await flush();
  assert.equal(version.value,'1.21.1'); assert.equal(version.getAttribute('aria-busy'),'false');
  assert.equal(version.children[0].disabled,true); assert.equal(version.children[0].title,'需要 Java 8，当前系统无法自动安装');
  assert.match(version.getAttribute('aria-description'),/1\.16\.5/); assert.equal(byId('createVersionHint').hidden,false);
  assert.equal(loader.getAttribute('aria-busy'),'true'); assert.equal(byId('createNext').disabled,true);
  version.value = '1.20.1'; const changed = version.onchange();
  const selected = 'loaders?type=fabric&version=1.20.1';
  waiting.get(selected)({error:'加载器暂不可用'},503); await changed;
  waiting.get('loaders?type=fabric&version=1.21.1')({loaders:['旧回复']}); await flush();
  assert.equal(loader.value,''); assert.equal(loader.getAttribute('aria-busy'),'false');
  assert.equal(byId('retryCreate').hidden,false); assert.match(byId('createFeedback').textContent,/暂不可用/);
  const retry = byId('retryCreate').onclick(); waiting.get(selected)({loaders:['0.19']}); await retry;
  assert.equal(loader.value,'0.19'); assert.equal(byId('createNext').disabled,false);
  await selectType('vanilla');
  waiting.get('versions?type=vanilla')({error:'官方列表暂不可用'},503); await flush();
  assert.equal(byId('retryCreate').hidden,false); assert.equal(version.getAttribute('aria-busy'),'false');
  const reread = byId('retryCreate').onclick();
  waiting.get('versions?type=vanilla')({versions:['1.16.5','1.15'],disabledVersions:['1.16.5','1.15']}); await reread;
  assert.equal(version.value,''); assert.equal(byId('createNext').disabled,true);
  await selectType('neoforge');
  waiting.get('versions?type=neoforge')({versions:['1.21.1'],disabledVersions:[],loaders:['21.1']}); await flush();
  assert.equal(byId('createVersionHint').hidden,true); assert.equal(loader.value,'21.1');
  await selectType('paper'); await flush();
  assert.equal(version.value,'1.19'); assert.equal(byId('createMore').hidden,true);
  assert.deepEqual(requests.filter(path => path.startsWith('versions?')).slice(4),['versions?type=vanilla']);
});

test('自定义版本选项传递悬停和读屏说明，点击或键盘均不能选中禁用项', () => {
  const {ctx,run,make} = page('paper');
  const host = make('host'), trigger = make('button'), list = make('list');
  trigger.append(make('span')); host.setAttribute('aria-description','旧版本需要 Java 8');
  const options = ['1.21.1','1.20.1','1.16.5'].map(value => ({label:value,value,title:''}));
  Object.assign(options[2],{disabled:true,title:'需要 Java 8，当前系统无法自动安装'});
  Object.assign(ctx.HTMLElement.prototype,{
    attachInternals:() => ({setFormValue() {},setValidity() {}}),
    attachShadow:() => ({querySelector:s => s === 'button' ? trigger : list}),
    querySelectorAll:() => options, getAttribute:k => host.getAttribute(k), hasAttribute:k => host.hasAttribute(k),
    getBoundingClientRect:() => ({width:120,top:10,bottom:40,left:8}), dispatchEvent() {}
  });
  ctx.MutationObserver = class {}; ctx.Event = Event; ctx.document.removeEventListener = () => {};
  list.showPopover = () => { list.open = true; }; list.hidePopover = () => { list.open = false; };
  list.matches = selector => selector === ':popover-open' && list.open;
  ctx.document.createElement = tag => Object.assign(make(tag),{scrollIntoView() {}});
  const select = new (run('PanelSelect'))(); select.selectedIndex = 0; select.open();
  const item = list.children[2], key = key => trigger.onkeydown({key,preventDefault() {},stopPropagation() {}});
  assert.equal(trigger.getAttribute('aria-description'),'旧版本需要 Java 8');
  assert.equal(item.title,options[2].title); assert.equal(item.getAttribute('aria-description'),item.title);
  assert.equal(item.getAttribute('aria-disabled'),'true');
  list.onclick({target:{closest:() => item}}); assert.equal(select.value,'1.21.1');
  key('End'); key('Enter'); assert.equal(select.value,'1.20.1'); assert.equal(list.open,false);
  Object.assign(options[2],{disabled:false,title:''}); select.open();
  assert.equal(item.title,''); assert.equal(item.hasAttribute('aria-description'),false);
  key('End'); key('Enter'); assert.equal(select.value,'1.16.5');
});

test('向导仅在放弃已修改或已确认的步骤时询问，放弃运行中的任务等到取消回执才退出', async () => {
  const {ctx,byId,load,flush,submit,streams,stored} = provisionPage();
  const dialog = byId('createDialog'), form = byId('createForm'), titles = [], cancels = [];
  let discard = false;
  ctx.confirmAction = async title => { titles.push(title); return discard; };
  ctx.panelRequest = async (url, options) => {
    if (url.includes('/versions?')) return Response.json({versions:['1.21.1','1.16.5'],disabledVersions:[]});
    if (url.endsWith('/defaults')) return Response.json({parent:'/home/服主/Minecraft 服务端',memoryGiB:4,maxMemoryGiB:8,port:25565});
    if (url.endsWith('/validate')) return Response.json({ok:true});
    if (url.endsWith('/create')) return Response.json({id:'tracked'});
    if (url.endsWith('/cancel')) { cancels.push(JSON.parse(options.body)); return Response.json({ok:true}); }
    throw Error(url);
  };
  const escape = async () => { let blocked = false; dialog.oncancel({preventDefault() { blocked = true; }}); assert.ok(blocked); await flush(); };
  load('create_server'); ctx.window.openCreateServer(); await escape();
  assert.equal(dialog.open,false); assert.equal(titles.length,0);
  ctx.window.openCreateServer(); form.onchange(); await byId('closeCreate').onclick();
  assert.deepEqual(titles,['放弃新建？']); assert.equal(dialog.open,true);
  discard = true; await escape(); assert.equal(dialog.open,false);
  stored.set('mc-panel.create-parent','/home/服主/');
  ctx.window.openCreateServer(); await submit(); await flush();
  assert.ok(!byId('createVersion').children[1].disabled);
  await submit(); await flush(); assert.equal(byId('createParent').value,'/home/服主/Minecraft 服务端');
  byId('createParent').value = '/home/服主'; await submit();
  await byId('closeCreate').onclick(); ctx.window.openCreateServer();
  await submit(); await flush(); await submit(); await flush(); assert.equal(byId('createParent').value,'/home/服主');
  await submit(); byId('createEula').checked = true; byId('createEula').onchange();
  const work = submit(); await flush(); discard = false; await escape();
  assert.deepEqual(cancels,[]); assert.equal(ctx.window.creatingServer(),true);
  discard = true; await escape();
  assert.deepEqual(cancels,[{id:'tracked'}]); assert.equal(dialog.open,true);
  await escape(); assert.equal(cancels.length,1);
  streams[0].send({id:'tracked',status:'cancelled',stage:'server'}); await work;
  assert.equal(dialog.open,false); assert.equal(ctx.window.creatingServer(),false);
  const wizard = web('index.html').match(/<dialog id="createDialog"[\s\S]*?<\/dialog>/)[0];
  assert.match(wizard,/closedby="closerequest"/);
  for (const [input] of wizard.matchAll(/<(?:input|mc-select)\b[^>]*>/g)) {
    const id = input.match(/\bid="([^"]+)"/)[1];
    assert.match(wizard,new RegExp('<label\\b[^>]*\\bfor="' + id + '"'),input);
  }
});

test('新建三步保留选择，校验目录和端口，逐项显示下载进度，取消和失败后都可重试，完成后不再弹回向导', async () => {
  const {ctx,byId,load,streams,stored,stepButtons,notices,flush,submit,chooseType} = provisionPage();
  const calls = [], completed = [], form = byId('createForm'), next = byId('createNext');
  let jobs = 0;
  stored.set('mc-panel.create-parent','/last');
  ctx.panelRequest = async (url, options) => {
    const request = url.slice('/api/provision/'.length), body = options.body && JSON.parse(options.body);
    calls.push([request,body]);
    if (request.startsWith('versions?')) return Response.json({versions:['1.21.4','1.21.1']});
    if (request.startsWith('loaders?')) return Response.json({loaders:['0.20','0.19']});
    if (request === 'defaults') return Response.json({parent:'/suggested',memoryGiB:4,maxMemoryGiB:8,port:25565});
    if (request === 'validate') return body.port === 25565 ? Response.json({error:'端口已占用，可改用 25566'}, {status:400}) : Response.json({ok:true});
    if (request === 'create') return Response.json({id:'job' + ++jobs});
    if (request === 'cancel') return Response.json({ok:true});
    throw Error(request);
  };
  ctx.postInstance = async action => { assert.equal(action,'browse'); return {dir:'/games'}; };
  ctx.reloadInstance = dir => completed.push(dir);
  load('create_server');
  ctx.window.openCreateServer();
  assert.equal(byId('createDialog').open,true);
  assert.equal(form.elements.serverType.value,'paper');
  await flush();
  assert.equal(byId('createVersion').value,'1.21.4'); assert.equal(byId('createMore').hidden,true);
  assert.equal(byId('createType').hidden,false); assert.equal(byId('createVersionPane').hidden,false);
  assert.equal(stepButtons[0].getAttribute('aria-current'),'step'); assert.equal(next.textContent,'下一步');
  chooseType('fabric'); await flush();
  assert.equal(byId('createMore').hidden,false); assert.equal(byId('createLoader').value,'0.20');
  byId('createVersion').value = '1.21.1'; await byId('createVersion').onchange(); byId('createLoader').value = '0.19';
  await submit(); await flush();
  assert.equal(byId('createParent').value,'/last'); assert.equal(byId('createName').value,'我的服务器');
  await byId('browseCreate').onclick(); assert.equal(byId('createTarget').textContent,'服务端目录：/games/我的服务器');
  const memory = byId('createMemory'), key = key => memory.onkeydown({key,preventDefault() {}});
  key('Home'); key('ArrowDown'); assert.equal(memory.getAttribute('aria-valuenow'),'1');
  key('End'); key('ArrowUp'); assert.equal(memory.getAttribute('aria-valuenow'),'8');
  await submit(); assert.match(byId('createFeedback').textContent,/25566/); assert.equal(byId('createAdvanced').open,true);
  byId('createPort').value = 25566; await submit(); assert.equal(next.disabled,true);
  assert.equal(stepButtons[2].getAttribute('aria-current'),'step'); assert.equal(next.textContent,'创建服务端');
  assert.equal(stepButtons[0].disabled,false); assert.equal(byId('createLocationPane').hidden,true);
  await submit(); assert.equal(jobs,0);
  byId('createEula').checked = true; byId('createEula').onchange();
  let work = submit(); await flush();
  assert.deepEqual(calls.at(-1),['create',{type:'fabric',version:'1.21.1',loader:'0.19',name:'我的服务器',parent:'/games',memoryGiB:8,port:25566,eula:true}]);
  const stream = streams[0]; assert.match(stream.url,/events\?id=job1$/);
  stream.send({id:'job1',status:'running',stage:'server',downloaded:200,total:800,speed:40});
  const rows = byId('createProgress').firstElementChild.children;
  assert.equal(rows[0].children[1].textContent,'200 B / 800 B · 40 B/s'); assert.equal(rows[0].children[2].value,200);
  stream.send({id:'job1',status:'error',stage:'java',error:'下载 Java 失败，请重试'}); await work;
  assert.equal(byId('retryCreate').hidden,false); assert.match(byId('createFeedback').textContent,/下载 Java 失败/);
  work = byId('retryCreate').onclick(); await flush(); await byId('cancelCreate').onclick();
  assert.deepEqual(calls.at(-1),['cancel',{id:'job2'}]);
  streams[1].send({id:'job2',status:'cancelled',stage:'server'}); await work;
  assert.equal(byId('createFeedback').textContent,'已取消创建'); assert.equal(completed.length,0);
  work = byId('retryCreate').onclick(); await flush();
  streams[2].send({id:'job3',status:'done',stage:'config',dir:'/games/我的服务器'}); await work;
  assert.deepEqual(completed,['/games/我的服务器']);
  // 重新载入后只提示一次，把焦点给页头的「开服」，不再打开向导。
  byId('createDialog').close();
  let focused = 0;
  byId('[data-power="start-server"]').focus = () => { focused++; };
  ctx.window.history = {state:{createdDir:completed[0]},replaceState(value) { this.state = value; }};
  ctx.pageInstance = completed[0]; ctx.window.focusCreatedServer();
  assert.equal(byId('createDialog').open,false); assert.equal(ctx.window.history.state,null);
  assert.equal(focused,1); assert.match(notices.at(-1),/已创建「.+」，点「开服」即可启动/);
  ctx.window.focusCreatedServer(); assert.equal(focused,1);
});

test('Java 设置显示标记与来源，缺少 Java 时下载后只在原服务端继续开服', async () => {
  const {ctx,data,load,byId,streams,flush} = provisionPage();
  const arm = {path:'/panel/java21',version:'21.0.4',major:21,arch:'arm64',source:'面板下载'};
  const intel = {...arm,path:'/system/java21',arch:'x86_64',source:'本机'};
  let status = {current:null,selected:'/missing',runtimes:[intel],required:21,override:false,nativeArch:'arm64'};
  const calls = []; let starts = 0, jobs = 0, canStart = false;
  ctx.panelRequest = async (url, options) => {
    const path = url.slice('/api/provision/'.length), body = options.body && JSON.parse(options.body);
    calls.push([path,body]);
    if (path === 'java') return Response.json(status);
    if (path === 'java/download') return Response.json({id:'j' + ++jobs});
    if (path === 'java/select') { status.selected = body.path; return Response.json({ok:true}); }
    if (path === 'cancel') return Response.json({ok:true});
    throw Error(path);
  };
  ctx.postAction = async () => { starts++; if (!canStart) throw Error('需要 Java 21，请选择兼容的运行环境或下载'); return {message:'已受理'}; };
  ctx.submitWorld = async (body,_button,_feedback,perform) => { try { await perform(body); return true; } catch { return false; } };
  load('java'); byId('workspace').dataset.view = 'settings'; ctx.window.updateJavaView(); await flush();
  const choice = byId('javaChoice');
  assert.equal(choice.children.find(opt => opt.value === intel.path).disabled,true);
  assert.ok(choice.children.some(opt => opt.value === 'download:21'));
  const clickStart = () => ctx.window.startWithJava({action:'start-server',current:data.world.name},byId('start'));
  await clickStart(); assert.equal(byId('javaTitle').textContent,'需要 Java 21'); assert.equal(byId('downloadJava').textContent,'下载 Java 21');
  let work = byId('downloadJava').onclick(); await flush();
  status.runtimes = [intel,arm]; canStart = true;
  streams[0].send({id:'j1',status:'done',stage:'java'}); await work;
  assert.equal(starts,2); assert.deepEqual(calls.find(([p]) => p === 'java/select'),['java/select',{path:arm.path}]);
  canStart = false; await clickStart(); work = byId('downloadJava').onclick(); await flush();
  ctx.pageInstance = '/switched';
  streams[1].send({id:'j2',status:'done',stage:'java'}); await work;
  assert.equal(starts,3); assert.match(byId('javaDownloadFeedback').textContent,/服务端已切换/);
  await byId('cancelJava').onclick(); ctx.pageInstance = '/servers/old';
  status = {...status,current:arm,override:true}; await byId('retryJava').onclick();
  assert.match(byId('javaCurrent').textContent,/21\.0\.4 · 面板下载 · launch\.json/);
  assert.equal(choice.value,'override'); assert.equal(choice.children.find(opt => opt.value === '').disabled,true);
  choice.value = 'download:17'; await choice.onchange(); await flush();
  streams[2].send({id:'j3',status:'done',stage:'java'}); await flush();
  assert.equal(starts,3); assert.equal(byId('javaDialog').open,false);
});

test('Windows 仅开放 Java 管理，按 x64 筛选并显示 Forge 缺少 Java 的处理路径', async () => {
  const {ctx,data,load,run,byId,streams,flush} = provisionPage();
  load('console_tools','app'); ctx.state = data; run('panelData = state');
  ctx.registry.canProvision = false;
  const x64 = {path:'C:/Panel/jre/bin/java.exe',version:'17.0.13',major:17,arch:'x86_64',source:'面板下载'};
  const arm = {...x64,path:'C:/other/bin/java.exe',arch:'arm64',source:'本机'};
  const status = {nativeArch:'x86_64',current:null,selected:'',runtimes:[arm],required:17,override:false};
  let starts = 0, downloadMajor, selected;
  ctx.panelRequest = async (url, options) => {
    if (url.endsWith('/java')) return Response.json(status);
    if (url.endsWith('/java/download')) {
      downloadMajor = JSON.parse(options.body).major;
      return Response.json({id:'win'});
    }
    if (url.endsWith('/java/select')) {
      selected = JSON.parse(options.body).path;
      return Response.json({ok:true});
    }
    throw Error(url);
  };
  ctx.postAction = async () => {
    if (++starts === 1) throw Error('需要 Java 17，当前没有可用的 Java。请前往「设置 → 服务端资料 → Java」选择或下载兼容版本');
  };
  ctx.submitWorld = async (body,_button,_feedback,perform) => { try { await perform(body); return true; } catch { return false; } };
  load('java'); byId('workspace').dataset.view = 'settings'; ctx.window.updateJavaView(); await flush();
  assert.equal(byId('bindingJava').hidden,false);
  const choice = byId('javaChoice');
  assert.equal(choice.children.find(opt => opt.value === arm.path).disabled,true);
  await byId('powerActions').onclick({target:{closest:() => ({dataset:{power:'start-server'}})}});
  assert.match(byId('javaMessage').textContent,/设置 → 服务端资料 → Java/);
  const work = byId('downloadJava').onclick(); await flush();
  status.runtimes.push(x64);
  streams[0].send({id:'win',status:'done',stage:'java'}); await work;
  assert.equal(downloadMajor,17); assert.equal(selected,x64.path); assert.equal(starts,2);
  assert.equal(choice.children.find(opt => opt.value === x64.path).disabled,false);
  status.fixedScript = true; status.current = x64; await byId('retryJava').onclick();
  assert.match(byId('javaCurrent').textContent,/启动脚本指定/);
  assert.equal(choice.children.find(opt => opt.value === x64.path).disabled,true);
});

test('Linux x64 和 ARM64 可选择同架构 Java，添加服务端仍只提供接入', async () => {
  for (const nativeArch of ['x86_64','arm64']) {
    const {ctx,load,byId,flush} = provisionPage();
    ctx.registry.canProvision = false;
    const runtimes = ['x86_64','arm64'].map(arch => ({arch,major:21,version:'21.0.5',source:'本机',path:'/usr/lib/jvm/21-' + arch + '/bin/java'}));
    const status = {nativeArch,current:null,selected:'',runtimes,required:21};
    ctx.panelRequest = async (url, options) => {
      if (url.endsWith('/java')) return Response.json(status);
      if (url.endsWith('/java/select')) {
        status.selected = JSON.parse(options.body).path;
        return Response.json({ok:true});
      }
      throw Error(url);
    };
    load('create_server','java'); ctx.window.openCreateServer();
    assert.equal(!!byId('createDialog').open,false);
    byId('workspace').dataset.view = 'settings'; ctx.window.updateJavaView(); await flush();
    assert.equal(byId('bindingJava').hidden,false);
    const choice = byId('javaChoice');
    for (const r of runtimes) assert.equal(choice.children.find(o => o.value === r.path).disabled,r.arch !== nativeArch);
    const local = runtimes.find(r => r.arch === nativeArch);
    choice.value = local.path; await choice.onchange();
    assert.equal(status.selected,local.path);
    ctx.profile.edition = 'bedrock'; ctx.window.updateJavaView();
    assert.equal(byId('bindingJava').hidden,true);
  }
});

test('进度推送断线后以原任务编号读取终态，不重复创建任务', async () => {
  const {ctx,streams,byId} = provisionPage(), paths = [];
  ctx.panelRequest = async url => {
    paths.push(url);
    return Response.json(url.endsWith('/create') ? {id:'lost'} : {id:'lost',status:'done',dir:'/test',stage:'config'});
  };
  const transfer = ctx.startProvisionTask('create',{},byId('progress'),['server','java','install','config'],() => {});
  await new Promise(setImmediate); streams[0].onerror();
  assert.equal((await transfer.done).dir,'/test'); assert.equal(streams[0].closed,true);
  assert.deepEqual(paths,['/api/provision/create','/api/provision/job?id=lost']);
});

test('支持创建的未绑定面板优先展示最近使用和新建，指定目录和较旧平台仍进入原接入流程', async () => {
  for (const [canProvision,search,choose] of [[true,'',true],[true,'?setup=1&dir=/from-launcher',false],[false,'',false]]) {
    const {ctx,byId,load} = page('paper'), posts = [];
    Object.assign(ctx,{Headers,setPath() {},setDrawer() {},enableMotionAfterPaint() {}});
    ctx.location.href = 'http://panel.invalid/' + search; ctx.location.origin = 'http://panel.invalid';
    ctx.window.history = {replaceState() {}};
    ctx.fetch = async (url,options) => {
      if (url === '/api/instances') return Response.json({active:'',recent:[{dir:'/srv/生存服',name:'生存服'}],initialDir:'/suggested',canProvision});
      posts.push([url,options.headers.get('X-MC-Instance')]); return Response.json({ok:true});
    };
    byId('chooseInstance').hidden = byId('setupChoices').hidden = true;
    load('instances'); await ctx.loadInstances();
    assert.equal(byId('setupChoices').hidden,!choose); assert.equal(byId('chooseInstance').hidden,choose);
    if (choose) {
      assert.equal(byId('createSetup').hidden,false);
      assert.equal(byId('instanceTitle').textContent,'开始使用',byId('instanceFeedback').textContent);
      assert.equal(byId('recentSetup').hidden,false);
      assert.equal(byId('recentSetupList').children.length,1);
      assert.equal(byId('recentSetupList').children[0].children[0].getAttribute('aria-label'),'打开「生存服」');
      assert.match(web('index.html'),/id="setupChoices"[^>]*>\s*<button id="createSetup"[^>]*>[\s\S]*?新建服务端[\s\S]*?<\/button>\s*<button id="openSetup"/);
      await ctx.panelRequest('/api/provision/validate',{method:'POST'});
      assert.deepEqual(posts,[['/api/provision/validate','']]);
    } else assert.equal(byId('instanceDir').value,search ? '/from-launcher' : '/suggested');
  }
});

test('设置页的关于面板支持旧接口，能复制真实路径，缺少目录时说明原因；首次接入页只留版本小字', async () => {
  for (const [active,dataDirectory,database] of [['','/panel/data',''],['/server','/panel/data','/panel/history/db'],['/server','','/old/db'],['','',''],[null,'','']]) {
    const {ctx,byId,load} = page('paper'), copies = [];
    byId('settings').append(byId('panelAbout'));
    load('workspace');
    Object.assign(ctx,{showView() {},poll() {},enableMotionAfterPaint() {},notice() {},
      navigator:{clipboard:{writeText:async value => copies.push(value)}}});
    ctx.fetch = async () => active === null ? new Response(null,{status:404}) : Response.json({active,recent:[],canProvision:true,dataDirectory,database});
    load('instances'); await ctx.loadInstances();
    const path = dataDirectory || database, button = byId('dataLocation');
    assert.equal(byId('panelAbout').parentElement,byId('settings'));
    assert.equal(byId(active === '' ? 'instanceLanding' : 'mainContent').hidden,false);
    assert.equal(button.title,path); assert.equal(button.disabled,!path);
    if (path) { await button.onclick(); assert.deepEqual(copies,[path]); }
    else { assert.equal(button.textContent,'当前面板未提供数据目录'); assert.equal(button.onclick,null); }
  }
});

test('设置页状态请求错误时保留已知数据路径并显示自动重试提示', async () => {
  const {ctx,byId,load} = page('paper');
  load('console_tools','app','workspace');
  Object.assign(ctx, {
    wantsPlayerDisconnects:() => false,wantsPlayerPermissions:() => false,wantsPlayerSessions:() => false,
    lastDisconnects:null,rankState:null,drawActivity() {},drawDashboard() {},paintWorldControls() {},
    panelRequest:async () => Response.json({error:'维护中'},{status:503})
  });
  byId('workspace').dataset.view = 'settings'; byId('status').classList.remove = () => {};
  ctx.setPath('dataLocation','/panel/data'); await ctx.poll();
  assert.equal(byId('connectionIssue').hidden,false); assert.match(byId('connectionIssue').textContent,/自动重试。维护中/);
  assert.equal(byId('dataLocation').title,'/panel/data');
});
