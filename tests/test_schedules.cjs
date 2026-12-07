const test = require('node:test');
const assert = require('node:assert/strict');
const {scheduleDescription,scheduleRelative,scheduleSpec,scheduleTimeDraft,normalizeScheduleTime,
  normalizeScheduleDate,stepScheduleTime,scheduleZoneHint} = require('../web/schedules.js');

test('按服务端提供的日历时刻描述四种规则', () => {
  assert.equal(scheduleDescription({type:'daily',times:['04:00','19:30']}),'每天 04:00、19:30');
  assert.equal(scheduleDescription({type:'weekly',times:['03:30'],weekdays:[0,4,1]}),'每周一、四、日 03:30');
  assert.equal(scheduleDescription({type:'interval',intervalHours:6,startAt:'2026-12-01T00:00'}),'自 2026-12-01 00:00 起，每 6 小时执行。');
  assert.equal(scheduleDescription({type:'once',at:'2026-12-24T20:00'}),'12 月 24 日 20:00 一次');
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

test('预览在跨时区时标出面板和浏览器时区，支持仅有偏移量的主机', t => {
  const saved = process.env.TZ;
  t.after(() => { if (saved === undefined) delete process.env.TZ; else process.env.TZ = saved; });
  process.env.TZ = 'America/New_York';
  assert.equal(scheduleZoneHint('America/New_York',[]),'');
  assert.equal(scheduleZoneHint('Asia/Tokyo',[]),'面板时区 Asia/Tokyo · 浏览器时区 America/New_York');
  const zone = 'EST (UTC-05:00)', before = '2026-03-08T01:30:00-05:00';
  assert.equal(scheduleZoneHint(zone,[before,'2026-03-08T03:30:00-04:00']),'');
  assert.equal(scheduleZoneHint(zone,[before,'2026-03-08T03:30:00-05:00']),'面板时区 ' + zone + ' · 浏览器时区 America/New_York');
});
