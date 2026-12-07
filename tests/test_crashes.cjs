const test = require('node:test');
const assert = require('node:assert/strict');
const {diagnosticTab,crashHash} = require('../web/crashes.js');
test('诊断分页保留旧的卡顿详情，报告标识按原值往返', () => {
  assert.equal(diagnosticTab(new URLSearchParams('at=123')), 'lag');
  assert.equal(diagnosticTab(new URLSearchParams()), 'performance');
  const id = '中文 & +?/#';
  const params = new URLSearchParams(crashHash(id).split('?')[1]);
  assert.equal(diagnosticTab(params),'crashes');
  assert.equal(params.get('id'),id);
});
