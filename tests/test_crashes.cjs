const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const {diagnosticTab,crashHash,crashDateLabel,crashExceptionParts,crashSizeText} = require('../web/crashes.js');
test('诊断只分性能和崩溃，旧的卡顿链接归到性能页，报告标识按原值往返', () => {
  assert.equal(diagnosticTab(new URLSearchParams('at=123')), 'performance');
  assert.equal(diagnosticTab(new URLSearchParams('tab=lag&at=123')), 'performance');
  assert.equal(diagnosticTab(new URLSearchParams()), 'performance');
  assert.equal(crashSizeText(2048),'2 KiB'); assert.equal(crashSizeText(3 * 1048576),'3.0 MiB');
  assert.equal(crashSizeText(undefined),''); assert.equal(crashSizeText(-1),'');
  const id = '中文 & +?/#';
  const params = new URLSearchParams(crashHash(id).split('?')[1]);
  assert.equal(diagnosticTab(params),'crashes');
  assert.equal(params.get('id'),id);
});

test('相对日期按本地日历跨年，保留两位时分', () => {
  const now = new Date(2026,0,1,0,3);
  assert.equal(crashDateLabel(now,now),'今天 00:03');
  assert.equal(crashDateLabel(new Date(2025,11,31,23,8),now),'昨天 23:08');
  assert.equal(crashDateLabel(new Date(2025,11,30,7,1),now),'12 月 30 日 07:01');
});

test('异常名称和消息分别保留 Java 异常、JVM 信号和消息中的冒号', () => {
  assert.deepEqual(crashExceptionParts('java.lang.Exception: bad: input'),['java.lang.Exception','bad: input']);
  assert.deepEqual(crashExceptionParts('example.UnknownError'),['example.UnknownError','']);
  assert.deepEqual(crashExceptionParts('SIGBUS (0x7) at pc=1'),['SIGBUS','(0x7) at pc=1']);
});

// 只替代 DOM 和网络，在 Node 中从实际页面的更新入口驱动同一套事件处理。
function crashView(detail, installed) {
  const ids = new Map(), document = {};
  class Element {
    constructor(tag) { this.tag = tag; this.children = []; this.selectors = new Map(); this.dataset = {}; }
    get firstChild() { return this.children[0]; }
    get firstElementChild() { return this.children.find(c => c instanceof Element); }
    get textContent() { return this.children.map(c => typeof c === 'string' ? c : c.textContent).join(''); }
    set textContent(v) { this.replaceChildren(String(v)); }
    append(...nodes) {
      for (const node of nodes) {
        if (node.tag === 'fragment') { this.append(...node.children); continue; }
        if (typeof node !== 'string') node.parent = this;
        this.children.push(node);
      }
    }
    replaceChildren(...nodes) { this.children = []; this.append(...nodes); }
    replaceWith(node) { this.parent.children[this.parent.children.indexOf(this)] = node; node.parent = this.parent; }
    querySelector(key) {
      if (!this.selectors.has(key)) { const child = new Element(key); this.selectors.set(key,child); this.append(child); }
      return this.selectors.get(key);
    }
    closest(tag) { return this.tag === tag ? this : this.parent?.closest(tag); }
    cloneNode() { return new Element(this.tag); }
    click() { document.clicked = this; }
    focus() { document.focused = this; }
    scrollIntoView() {}
  }
  const make = (tag,text) => { const e = new Element(tag); if (text !== undefined) e.textContent = text; return e; };
  const byId = id => { if (!ids.has(id)) ids.set(id,make(id)); return ids.get(id); };
  const window = {getSelection:() => ''}, location = {hash:'#diagnostics?tab=crashes'};
  const ctx = vm.createContext({window,location,pageInstance:"/test/game",byId,make,URLSearchParams,AbortController,
    setText:(id,text) => { byId(id).textContent = text; }, initialAvatar:name => make('span',name[0]),
    hasPanelInstance:() => true, hasCapability:() => true, hasGenericProperties:() => true,
    panelData:{identity:{platform:'neoforge'}}, panelRequest:async path => ({
      ok:true, json:async () => path === '/api/crashes' ? {reports:[detail]} :
        path.startsWith('/api/crashes/detail?') ? detail : {items:installed}
    })
  });
  const load = name => vm.runInContext(fs.readFileSync(require.resolve('../web/' + name + '.js'),'utf8'),ctx);
  load('addons'); load('console_tools');
  ctx.document = document; document.createDocumentFragment = () => make('fragment');
  byId('workspace').dataset.view = 'diagnostics';
  byId('crashCauseTemplate').content = {firstElementChild:make('li')};
  load('crashes');
  return {window,location,document,byId,ctx};
}

test('报告列表到诊断详情可定位模组、跳转设置、展开栈和搜索原文', async () => {
  const detail = {id:'minecraft/report #1.txt',type:'minecraft',at:Date.now(),size:2048,summary:'报告摘要',raw:'<raw> matched',
    exception:'java.lang.RuntimeException: unexpected: value',
    stack:Array.from({length:13},(_,i) => '  at TRANSFORMER/ui_mod@1.0/test.run(Test.java:' + i + ')'),
    causes:[{kind:'memory',title:'内存不足',advice:'调高最大堆内存。',evidence:['  reported  '],mods:[]},
      {kind:'port',title:'端口被占用',advice:'检查端口。',evidence:['bind'],mods:[]},
      {kind:'client',title:'客户端类',advice:'检查适用端。',evidence:['client'],mods:[{id:'ui_mod'}]}],
    suspectedMods:[{id:'ui_mod',name:'UI',version:'1',jar:'old.jar'},{jar:'missing.jar'}]};
  const installed = [{id:'ui_mod',name:'UI',file:'改名 #1.jar.disabled',logo:'/api/addons/logo?kind=mods',enabled:false}];
  const {window,location,document,byId,ctx} = crashView(detail,installed);
  await window.updateCrashView();
  const row = byId('crashRows').firstElementChild, time = row.children[0].firstElementChild, link = row.children[2].firstElementChild;
  assert.equal(link.title,detail.summary); assert.match(time.textContent,/^今天 /); assert.ok(time.title.includes(String(new Date().getFullYear())));
  row.onclick({target:row.children[0]}); assert.equal(document.clicked,link);
  location.hash = link.href; await window.updateCrashView(); await new Promise(setImmediate);
  const reveal = byId('revealCrash');
  ctx.showInFinder = (button,target) => {
    assert.equal(button,reveal); assert.deepEqual({...target},{target:'report',id:detail.id});
  };
  await reveal.onclick({currentTarget:reveal});
  assert.equal(document.focused,byId('crashSummary')); assert.equal(document.focused.title,detail.summary);
  const causes = byId('crashCauses').querySelector('ul').children;
  assert.equal(causes[0].querySelector('blockquote').textContent,'reported');
  assert.equal(causes[0].querySelector('p').firstElementChild.href,'#world?section=heap');
  assert.equal(causes[1].querySelector('p').firstElementChild.href,'#world?section=properties');
  assert.equal(causes[2].querySelector('.crash-tags').firstElementChild.href,'#addons/ui_mod?kind=mods');
  const mods = byId('crashMods').querySelector('tbody').children, identity = mods[0].children[0].firstElementChild;
  assert.equal(identity.firstElementChild.src,installed[0].logo);
  assert.equal(identity.children[1].firstElementChild.href,'#addons/' + encodeURIComponent(installed[0].file) + '?kind=mods');
  assert.equal(mods[0].children[2].textContent,installed[0].file); assert.equal(mods[1].children[2].textContent,'未安装');
  assert.equal(byId('crashExceptionName').textContent,'java.lang.RuntimeException');
  assert.equal(byId('crashExceptionMessage').textContent,'unexpected: value');
  assert.equal(byId('crashFrames').textContent.split('\n').length,12);
  assert.equal(byId('crashFrames').firstElementChild.tag,'strong'); assert.equal(byId('crashFrames').firstElementChild.textContent,'ui_mod');
  const more = byId('crashMoreFrames');
  assert.equal(more.querySelector('summary').textContent,'展开其余 1 帧'); assert.equal(more.querySelector('pre').textContent,'');
  more.open = true; more.ontoggle(); assert.equal(more.querySelector('pre').textContent,detail.stack[12].trim());
  assert.equal(byId('crashOriginal').open,false); byId('crashOriginal').open = true;
  byId('crashQuery').value = '<raw>'; byId('crashQuery').oninput();
  assert.equal(byId('crashRaw').firstElementChild.tag,'mark'); assert.equal(byId('crashRaw').textContent,detail.raw);
  assert.equal(byId('crashMatches').textContent,'第 1 处，共 1 处');
  location.hash = '#diagnostics?tab=crashes'; await window.updateCrashView();
  assert.equal(document.focused.href,link.href);
  detail.causes = []; detail.suspectedMods = []; detail.stack = []; detail.exception = '';
  location.hash = link.href; await window.updateCrashView();
  for (const id of ['crashCauses','crashMods','crashException']) assert.equal(byId(id).hidden,true);
  assert.equal(byId('crashOriginal').open,false);
});


test('连续重启触顶的概览链接指向本次退出，正常状态恢复旧提示行为', () => {
  const {window, byId} = crashView({},[]);
  const alert = {id:'minecraft/old.txt', at:1, summary:'旧报告'};
  const reportId = 'minecraft/最后一次 #4.txt';
  window.drawCrashBanner(alert, {limited:true,reportId});
  assert.equal(byId('crashBanner').hidden,false);
  assert.equal(byId('crashBanner').dataset.restartLimit,'true');
  assert.match(byId('crashBannerText').textContent,/10 分钟.*3 次/);
  assert.equal(byId('crashBannerLink').href,crashHash(reportId));
  assert.equal(byId('dismissCrash').hidden,true);
  window.drawCrashBanner(alert, {limited:true});
  assert.equal(byId('crashBannerLink').hidden,true);
  window.drawCrashBanner(alert, {});
  assert.equal(byId('crashBannerLink').href,crashHash(alert.id));
  assert.equal(byId('crashBannerLink').hidden,false);
  assert.equal(byId('dismissCrash').hidden,false);
});
