const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const http = require('node:http');
const {execFile} = require('node:child_process');
const {promisify} = require('node:util');

const chrome = process.env.CHROME_BIN || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';

// 用游戏服替身提供线上状态，所有操作请求都留在测试页面。
function fakeServer() {
  const world = {name:'test_world', view:'16', simulation:'12', heap:{initialMiB:4096,maxMiB:8192},
    hostMiB:16384, busy:false, rules:{mode:'survival',difficulty:'hard',keepInventory:true}};
  const state = {world, game:{online:true,processActive:true,count:0,limit:7,names:[],performance:{}},
    identity:{name:'Test',software:'NeoForge'}, ops:[], ranks:{members:[],profiles:{},catalog:{},ready:false},
    maintenance:{phase:'idle'}, emptyBackup:{phase:'idle'}, backups:{points:[]}, chunky:{ready:false}};
  let polls = 0;
  window.fetch = async (url, options) => {
    if (url.startsWith('/api/state')) {
      const count = ++polls === 1 ? 400 : 1;
      return Response.json({...state,log:{cursor:String(polls), reset:polls===1,
        lines:Array.from({length:count},(_,i)=>'Log [x+] '+polls+' '+i)}});
    }
    if (url === '/api/action' && options.method === 'POST') {
      await new Promise(r=>setTimeout(r,70));
      return Response.json({error:'测试失败'},{status:503});
    }
    return Response.json({settings:{revision:1,title:'测试入口',entries:[]},frp:{clients:[],checked:1}});
  };
  window.testWorld = world;
}

async function checkInteractions() {
  const get = id => document.getElementById(id);
  const wait = ms => new Promise(resolve => setTimeout(resolve,ms));
  const check = (ok, message) => { if (!ok) throw Error(message); };
  try {
    await wait(20);
    const lines = get('lines');
    lines.scrollTop = 80; lines.dispatchEvent(new Event('scroll'));
    check(get('pauseLog').checked, '阅读历史应暂停滚动');
    const text = lines.firstElementChild.textContent;
    await wait(1650);
    check(lines.scrollTop === 80 && lines.firstElementChild.textContent === text, '轮询改变了历史日志');
    get('logBottom').click();
    check(get('follow').checked && lines.scrollTop > 80, '回到底部应跟随最新');
    get('search').value='[x+]'; get('search').dispatchEvent(new Event('input')); await wait(200);
    check(lines.querySelector('mark')?.textContent === '[x+]', '搜索须按字面高亮');
    location.hash = 'world'; await wait(80);
    const distance = get('viewDistance');
    distance.value='21'; distance.dispatchEvent(new Event('input',{bubbles:true}));
    window.testWorld.simulation='10'; await wait(1650);
    check(distance.value==='21' && get('simulationDistance').value==='10', '轮询覆写了启动设置草稿');
    get('discardStartup').click();
    check(distance.value==='16' && get('saveDistances').disabled, '放弃修改应恢复最新设置');
    get('backupWorld').click();
    check(get('backupWorld').getAttribute('aria-busy')==='true','提交期间应显示进行中');
    await wait(120);
    check(!get('backupWorld').disabled && get('notice').getAttribute('role')==='alert','失败后应立即能重试');
    get('newWorld').click();
    check(get('confirmDialog').open && get('confirmAccept').disabled,'新档须输入当前存档名');
    get('confirmCancel').click();
    location.hash='console'; await wait(80);
    get('editEntries').click(); get('editEntryTitle').value='新标题';
    get('closeEntries').click(); get('confirmCancel').click(); await Promise.resolve();
    check(get('entryDialog').open && get('editEntryTitle').value==='新标题','取消放弃时应保留输入');
    get('closeEntries').click(); get('confirmAccept').click(); await wait(50);
    check(!get('entryDialog').open,'连续确认应只关闭本次编辑');
    document.body.dataset.testResult = 'passed';
  } catch (error) { document.body.dataset.testResult = error.message; }
}

test('Chromium 保留日志和草稿，保护危险操作并在提交失败后立即解锁', {skip:!fs.existsSync(chrome) && '未安装 Chromium，可用 CHROME_BIN 指定'}, async t => {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(),'mc-panel-ui-test-'));
  t.after(()=>fs.rmSync(profile,{recursive:true,force:true}));
  const server = http.createServer((req,res) => {
    const url = req.url;
    if (url === '/') {
      res.setHeader('Content-Type','text/html; charset=utf-8');
      return res.end(fs.readFileSync(path.join(__dirname,'index.html'),'utf8')
        .replace('<script defer', '<script src="/fixture.js"></script><script defer')
        .replace('</head>','<script defer src="/check.js"></script></head>'));
    }
    if (!/^\/[\w.]+$/.test(url)) { res.writeHead(404); return res.end(); }
    res.setHeader('Content-Type',url.endsWith('.css')?'text/css':'application/javascript');
    if (url === '/fixture.js') return res.end('('+fakeServer+')()');
    if (url === '/check.js') return res.end('('+checkInteractions+')()');
    const file = path.join(__dirname,url.slice(1));
    if (['.js','.css'].includes(path.extname(file)) && fs.existsSync(file)) return res.end(fs.readFileSync(file));
    res.writeHead(404); res.end();
  });
  await new Promise(resolve => server.listen(0,'127.0.0.1',resolve));
  t.after(()=>new Promise(resolve=>server.close(resolve)));
  const {stdout} = await promisify(execFile)(chrome,['--headless','--disable-gpu','--no-first-run','--disable-background-networking',
    '--user-data-dir='+profile,'--virtual-time-budget=6000','--dump-dom','http://127.0.0.1:'+server.address().port+'/'],
    {timeout:25000,maxBuffer:4*1024*1024});
  assert.equal(stdout.match(/data-test-result="([^"]*)"/)?.[1],'passed');
});
