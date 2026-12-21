const test = require('node:test');
const assert = require('node:assert/strict');
const {scheduleDescription,scheduleCondition,scheduleRelative,scheduleWhen,panelMinuteAfter,scheduleSpec,scheduleFinished,
  scheduleTimeDraft,normalizeScheduleTime,normalizeScheduleDate,stepScheduleTime,scheduleDateChoices,scheduleZoneHint} = require('../web/schedules.js');
const {routeReading,relayStatus} = require('../web/routes.js');

test('按服务端提供的日历时刻描述四种规则和执行条件', () => {
  assert.equal(scheduleDescription({type:'daily',times:['04:00','19:30']}),'每天 04:00、19:30');
  assert.equal(scheduleDescription({type:'weekly',times:['03:30'],weekdays:[0,4,1]}),'每周一、四、日 03:30');
  assert.equal(scheduleDescription({type:'weekly',times:['03:30'],weekdays:[1,2,3,4,5]}),'工作日 03:30');
  assert.equal(scheduleDescription({type:'weekly',times:['10:00'],weekdays:[6,0]}),'周末 10:00');
  assert.equal(scheduleDescription({type:'interval',intervalHours:6,startAt:'2026-12-01T00:00'}),'每 6 小时，从 12 月 1 日 00:00 起');
  assert.equal(scheduleDescription({type:'once',at:'2026-12-24T20:00'}),'只在 12 月 24 日 20:00 执行一次');
  assert.equal(scheduleCondition({emptyOnly:true,emptyWait:'2h'}),'等空服时，最多等 2 小时');
  assert.equal(scheduleCondition({emptyOnly:true}),'等空服时，最多等 30 分钟');
  assert.equal(scheduleCondition({announcements:[{seconds:60}]}),'到点执行，提前公告');
  assert.equal(scheduleCondition({}),'');
  assert.equal(scheduleFinished({rule:{type:'once'},enabled:false,last:{status:'success'}}),true);
  assert.equal(scheduleFinished({rule:{type:'once'},enabled:false,running:true,last:{status:'success'}}),false);
  assert.equal(scheduleFinished({rule:{type:'daily'},enabled:false,last:{status:'success'}}),false);
});
test('下次执行按面板时区写今天、明天或日期，一小时内写相对时间', () => {
  const now = '2026-12-07T23:30:00+09:00';
  assert.equal(scheduleWhen('2026-12-07T23:50:00+09:00',now),'20 分钟后');
  assert.equal(scheduleWhen('2026-12-08T04:00:00+09:00',now),'明天 04:00');
  assert.equal(scheduleWhen('2026-12-07T04:00:00+09:00',now),'今天 04:00');
  assert.equal(scheduleWhen('2026-12-06T04:00:00+09:00',now),'昨天 04:00');
  assert.equal(scheduleWhen('2027-01-02T04:00:00+09:00',now),'1 月 2 日 04:00');
  assert.equal(scheduleWhen(null,now),'—');
});
test('立即开始的一次性任务按面板时区取下一个整分钟', () => {
  assert.equal(panelMinuteAfter('2026-12-07T09:00:10+09:00'),'2026-12-07T09:01');
  assert.equal(panelMinuteAfter('2026-12-07T09:00:45+09:00'),'2026-12-07T09:02');
  assert.equal(panelMinuteAfter('2026-12-31T23:59:50-05:00'),'2027-01-01T00:01');
  assert.equal(panelMinuteAfter('2026-12-07T09:00:10.5Z'),'2026-12-07T09:01');
});
test('日期下拉从今天起列出 60 天，一次性任务可选现在，并保留原任务日期', () => {
  const choices = scheduleDateChoices('2026-12-30',null,true);
  assert.deepEqual(choices.slice(0,4),[['now','现在'],['2026-12-30','今天，12 月 30 日 周三'],['2026-12-31','明天，12 月 31 日 周四'],['2027-01-01','1 月 1 日 周五']]);
  assert.equal(choices.length,61);
  const kept = scheduleDateChoices('2026-12-30','2026-11-01',false);
  assert.deepEqual(kept[0],['2026-11-01','11 月 1 日 周日']); assert.equal(kept.length,61);
});
test('联机入口停服时不报故障，关联隧道未运行时提示', () => {
  assert.deepEqual(routeReading({online:false,result:{online:false}}),{text:'开服后检测',state:'idle'});
  assert.deepEqual(routeReading({online:true,probing:true}),{text:'检测中',state:'idle'});
  assert.deepEqual(routeReading({online:true,result:{online:true,ms:32}}),{text:'32 ms',state:'up'});
  assert.deepEqual(routeReading({online:true,result:{online:false}}),{text:'连不上',state:'down'});
  assert.equal(relayStatus('',[],true),null);
  assert.equal(relayStatus('sakura',[],false),null);
  assert.deepEqual(relayStatus('sakura',[],true),{text:'隧道未运行',state:'down'});
  assert.deepEqual(relayStatus('sakura',[{id:'sakura',state:'connected'}],true),{text:'隧道已连接',state:'ok'});
});
test('相对时间覆盖分界、停用任务和跨时区显示', () => {
  const now = Date.parse('2026-12-07T15:30:00+09:00');
  assert.equal(scheduleRelative(null,now),'—');
  assert.equal(scheduleRelative('2026-12-07T06:30:00Z',now),'已到执行时间');
  assert.equal(scheduleRelative('2026-12-07T06:30:59Z',now),'59 秒后');
  assert.equal(scheduleRelative('2026-12-07T06:31:00Z',now),'1 分钟后');
  assert.equal(scheduleRelative('2026-12-07T07:30:00Z',now),'1 小时后');
  assert.equal(scheduleRelative('2026-12-08T06:30:00Z',now),'1 天后');
});
test('启用开关更新计划时保留指令和公告字段并排除上次结果', () => {
  const spec = scheduleSpec({name:'测试',id:'abc',commands:['list'],last:{status:'failed'}});
  assert.deepEqual(spec.commands,['list']);
  assert.equal(Object.hasOwn(spec,'last'),false);
  assert.equal(Object.hasOwn(spec,'id'),false);
});

test('24 小时输入可连续键入、手输冒号或整段粘贴，方向键按光标所在段调整', () => {
  for (const [typed,want] of [['0400','04:00'],['04:00','04:00'],['4:0','4:0']]) {
    let value = '';
    for (const key of typed) value = scheduleTimeDraft(value + key,key);
    assert.equal(value,want);
    assert.equal(normalizeScheduleTime(value),'04:00');
  }
  assert.equal(scheduleTimeDraft('1930','1930'),'19:30');
  assert.equal(scheduleTimeDraft('04',null),'04');
  assert.equal(stepScheduleTime('23:59',false,1),'00:00');
  assert.equal(stepScheduleTime('0:1',true,-1),'23:01');
  for (const value of ['', '12:', '24:00', '03:60', '3:222', '3点']) assert.equal(normalizeScheduleTime(value),'');
});

test('执行日期使用面板日历，拒绝不存在的日和自动进位', () => {
  for (const value of ['2028-02-29','2000-02-29','0001-01-01']) assert.equal(normalizeScheduleDate(value),value);
  for (const value of ['0000-02-29','1900-02-29','2026-02-29','2026-04-31','2026-13-01','2026-2-01','']) {
    assert.equal(normalizeScheduleDate(value),'');
  }
});

test('面板和浏览器时区不同时提示一次，支持仅有偏移量的主机', t => {
  const saved = process.env.TZ;
  t.after(() => { if (saved === undefined) delete process.env.TZ; else process.env.TZ = saved; });
  process.env.TZ = 'America/New_York';
  assert.equal(scheduleZoneHint('America/New_York',[]),'');
  assert.equal(scheduleZoneHint('Asia/Tokyo',[]),'时间按面板所在时区 Asia/Tokyo 显示');
  const zone = 'EST (UTC-05:00)', before = '2026-03-08T01:30:00-05:00';
  assert.equal(scheduleZoneHint(zone,[before,'2026-03-08T03:30:00-04:00']),'');
  assert.equal(scheduleZoneHint(zone,[before,'2026-03-08T03:30:00-05:00']),'时间按面板所在时区 ' + zone + ' 显示');
});
