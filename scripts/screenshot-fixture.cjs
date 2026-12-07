'use strict';

const now = new Date(2026, 11, 7, 17, 30).getTime();
const dir = '/Users/demo/Minecraft 服务端/生存服';
const address = 'play.example.com';
const names = ['Steve', 'Alex', 'Kai', 'Sunny'];
const world = {name:'生存世界', directory:dir, view:'10', simulation:'8', busy:false,
  hostMiB:16384, heap:{initialMiB:2048, maxMiB:4096}};
const identity = {name:'生存服', platform:'paper', minecraftVersion:'1.21.1', software:'Paper 1.21.1-133'};
const samples = Array.from({length:61}, (_, i) => ({
  at:now - (60 - i) * 15000,
  players:i < 12 ? 2 : i < 40 ? 3 : 4,
  tps:19.96 + 0.035 * Math.sin(i / 7),
  mspt:13 + 1.4 * Math.sin(i / 7) + 0.8 * Math.cos(i / 3),
  rssMiB:2540 + 36 * Math.sin(i / 8) + 1.5 * i
}));
const {tps, mspt, rssMiB} = samples.at(-1);
const game = {online:true, managed:true, processActive:true, state:'online', names,
  count:names.length, limit:20, startedAt:now - 3 * 3600000, uptimeSeconds:10800,
  countSource:'Java 状态协议', performance:{tps, mspt, rssMiB, tpsSource:'Paper', msptSource:'Paper', rssSource:'系统进程'}};
const points = ['manual', 'empty', 'before-restore'].map((reason, i) => ({
  id:'demo-' + i, world:world.name, at:now - [1, 9, 27][i] * 3600000,
  bytes:(186 - 4 * i) * 1048576, reason, dimensions:['主世界', '下界', '末地']
}));
const lines = [
  '[14:30:00 INFO]: Starting minecraft server version 1.21.1',
  '[14:30:01 INFO]: Preparing level "生存世界"',
  '[14:30:04 INFO]: Done (3.824s)! For help, type "help"',
  '[16:54:13 INFO]: Steve joined the game',
  '[17:02:50 INFO]: Alex joined the game',
  '[17:16:04 INFO]: <Steve> 我在河边修桥，木头放在出生点的箱子里。',
  '[17:17:22 INFO]: Alex has made the advancement [Stone Age]',
  '[17:18:00 INFO]: Kai joined the game',
  '[17:19:35 INFO]: <Alex> 看到了，我去种树。',
  '[17:21:48 INFO]: Steve has made the advancement [Acquire Hardware]',
  '[17:25:00 INFO]: Sunny joined the game',
  '[17:26:10 INFO]: <Sunny> 桥修好了吗？',
  '[17:28:42 INFO]: <Kai> 还差两节台阶，我带过去。',
  '[17:29:53 INFO]: <Steve> 东边可以过河了。'
];

function fixture(url, scene) {
  switch (url.pathname) {
    case '/api/instances':
      return {version:'0.6.0', canBrowse:true, canProvision:true, canReveal:true,
        dataDirectory:'/Users/demo/Library/Application Support/MC Server Panel',
        active:scene === 'new-server' ? '' : dir,
        recent:scene === 'new-server' ? [] : [{dir, name:identity.name}]};
    case '/api/state': {
      const first = !url.searchParams.get('cursor');
      return {identity, world, game, maintenance:{phase:'idle'}, crashRestart:{enabled:true},
        compatibility:{edition:'java', entry:'start.sh', capabilities:{
          players:true, worlds:true, restore:true, startup:true, properties:true, profile:true, routesProbe:true}},
        log:{cursor:'demo', reset:first, lines:first ? lines : []},
        ...(url.searchParams.get('backups') === '1' && {emptyBackup:{phase:'idle'}, backups:{points}})};
    }
    case '/api/performance':
      return {interval:15, now, samples, warnings:[], warningCount:0, profiles:[]};
    case '/api/routes':
      return {frpSupported:true, settings:{revision:1, title:'联机入口', note:'',
        entries:[{id:'survival', name:'生存服入口', address}]}};
    case '/api/probe':
      return {address, online:true, ms:28, checked:now};
    case '/api/provision/versions':
      return {versions:['1.21.1']};
  }
}

module.exports = fixture;
