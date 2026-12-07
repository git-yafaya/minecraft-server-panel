const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

test('采样滑块支持键盘、指针拖动、越界钳制和禁用状态', () => {
  const track = {style:{setProperty() {}}, setAttribute() {}, getBoundingClientRect:() => ({left:10,width:100})};
  const button = {appendChild:() => track, setAttribute(key,value) { this[key] = value; },
    focus() {}, setPointerCapture(id) { this.capture = id; }, hasPointerCapture(id) { return this.capture === id; }};
  const context = {HTMLElement:class {}, customElements:{define() {}},
    document:{documentElement:{dataset:{}},createElement:() => track}};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname,'../web/controls.js'),'utf8'),context);
  const update = context.bindSampleSlider(button, value => update(value,20,'采样 ' + value));
  const key = key => button.onkeydown({key,preventDefault() {}});
  update(4,20,'采样 4');
  key('ArrowRight');
  assert.equal(button['aria-valuenow'],'5');
  key('PageUp');
  assert.equal(button['aria-valuenow'],'15');
  key('End'); key('ArrowUp');
  assert.equal(button['aria-valuenow'],'20');
  key('Home');
  assert.equal(button['aria-valuenow'],'0');
  button.onpointerdown({pointerId:1, isPrimary:true, button:0, clientX:61});
  assert.equal(button['aria-valuetext'],'采样 10');
  button.onpointermove({pointerId:1, clientX:160});
  assert.equal(button['aria-valuenow'],'20');
  update(0,0,'暂无采样'); key('ArrowRight');
  assert.equal(button.disabled,true);
  assert.equal(button['aria-valuenow'],'0');
});
