const test = require('node:test');
const assert = require('node:assert/strict');
const {scheduleDescription,scheduleRelative,scheduleSpec} = require('../web/schedules.js');

test('按服务端提供的日历时刻描述四种规则', () => {
  assert.equal(scheduleDescription({type:'daily',times:['04:00','19:30']}),'每天 04:00、19:30');
  assert.equal(scheduleDescription({type:'weekly',times:['03:30'],weekdays:[0,4,1]}),'每周一、四、日 03:30');
  assert.equal(scheduleDescription({type:'interval',intervalHours:6,startAt:'2026-12-01T00:00'}),'每 6 小时，从 00:00 起');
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
