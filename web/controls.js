'use strict';

const themeKey = 'mc-panel-theme';
// data-theme 记录用户的显式选择，data-scheme 是实际生效的明暗，供 theme.css 只写一份深色种子。
const systemDark = typeof matchMedia === 'function' ? matchMedia('(prefers-color-scheme: dark)') : null;
function applyTheme(choice) {
  const root = document.documentElement;
  if (choice === 'light' || choice === 'dark') root.dataset.theme = choice;
  else delete root.dataset.theme;
  root.dataset.scheme = root.dataset.theme || (systemDark?.matches ? 'dark' : 'light');
}
systemDark?.addEventListener?.('change', () => { if (!document.documentElement.dataset.theme) applyTheme('system'); });
try { applyTheme(localStorage.getItem(themeKey)); } catch { applyTheme('system'); }

// 引用页面顶部 SVG 图标表里的符号。
function svgIcon(symbol, className = 'ui-icon') {
  const ns = 'http://www.w3.org/2000/svg', icon = document.createElementNS(ns, 'svg'), use = document.createElementNS(ns, 'use');
  icon.setAttribute('class', className); icon.setAttribute('aria-hidden', 'true');
  use.setAttribute('href', '#' + symbol); icon.append(use);
  return icon;
}

function putMonitorText(element, text) {
  if (element.textContent !== text) element.textContent = text;
}
// 先移掉消失的行，避免仅删除上方一行也把仍获焦的按钮移出 DOM。
function syncMonitorRows(list, items) {
  const retained = new Set(items), focused = document.activeElement;
  for (const row of Array.from(list.children)) {
    if (!retained.has(row)) row.remove();
  }
  items.forEach((item, index) => {
    const next = list.children[index] || null;
    if (item === next) return;
    if (list.moveBefore && item.parentElement === list) list.moveBefore(item, next);
    else list.insertBefore(item, next);
  });
  if (focused?.isConnected && document.activeElement !== focused && list.contains(focused)) focused.focus({preventScroll:true});
}

// 行菜单和切服菜单共用翻转方向，入场和实际展开位置一致。
function positionPanelMenu(menu, anchor, alignStart = false) {
  const rect = anchor.getBoundingClientRect(), width = menu.offsetWidth, height = menu.offsetHeight;
  const below = innerHeight - rect.bottom - 12, above = rect.top - 12;
  const up = height > below && above > below;
  menu.dataset.side = up ? 'top' : 'bottom';
  const left = alignStart ? rect.left : rect.right - width;
  menu.style.left = Math.max(8, Math.min(left, innerWidth - width - 8)) + 'px';
  menu.style.top = Math.max(8, Math.min(up ? rect.top - height - 4 : rect.bottom + 4, innerHeight - height - 8)) + 'px';
}

// 选项保存在宿主，脚本可直接替换列表，表单仍能读取当前值。
let activeChoice;
let choiceSequence = 0;
class PanelSelect extends HTMLElement {
  static formAssociated = true;
  static observedAttributes = ['required', 'aria-label', 'aria-description'];
  #form = this.attachInternals();
  #root = this.attachShadow({mode:'open', delegatesFocus:true});
  #trigger;
  #list;
  #selected;
  #cursor = 0;
  #blocked = false;
  #observer;
  #outside = event => { if (!event.composedPath().includes(this)) this.close(); };
  #position = () => {
    const rect = this.getBoundingClientRect();
    const below = innerHeight - rect.bottom - 8, above = rect.top - 8;
    const up = below < Math.min(240, this.#list.scrollHeight) && above > below;
    const width = Math.min(innerWidth - 16, Math.max(rect.width, this.#list.scrollWidth));
    this.#list.dataset.side = up ? 'top' : 'bottom';
    this.#list.style.width = width + 'px';
    this.#list.style.left = Math.max(8, Math.min(rect.left, innerWidth - width - 8)) + 'px';
    this.#list.style.top = up ? 'auto' : rect.bottom + 4 + 'px';
    this.#list.style.bottom = up ? innerHeight - rect.top + 4 + 'px' : 'auto';
    this.#list.style.maxHeight = Math.max(32, Math.min(320, up ? above : below)) + 'px';
  };
  constructor() {
    super();
    const uid = 'choices-' + ++choiceSequence;
    this.#root.innerHTML = '<link rel="stylesheet" href="/dropdown.css"><button part="trigger" type="button" role="combobox" aria-autocomplete="none" aria-haspopup="listbox" aria-expanded="false"><span></span><svg viewBox="0 0 24 24" aria-hidden="true"><path d="m7 10 5 5 5-5"/></svg></button><div part="menu" popover="manual" role="listbox"></div>';
    this.#trigger = this.#root.querySelector('button');
    this.#list = this.#root.querySelector('[role=listbox]');
    this.#list.id = uid;
    this.#trigger.setAttribute('aria-controls', uid);
    this.#trigger.onclick = () => activeChoice === this ? this.close() : this.open();
    this.#trigger.onkeydown = event => this.#key(event);
    this.#list.onpointerdown = event => event.preventDefault();
    this.#list.onclick = event => {
      const item = event.target.closest('[role=option]');
      if (item) this.#choose(Number(item.dataset.index));
    };
    this.#observer = new MutationObserver(() => this.#sync());
  }
  connectedCallback() {
    this.#observer.observe(this, {childList:true, subtree:true, characterData:true, attributes:true, attributeFilter:['value','selected','label','disabled','hidden','title']});
    this.#sync();
    this.addEventListener('click', this.#labelClick);
  }
  disconnectedCallback() { this.close(); this.#observer.disconnect(); this.removeEventListener('click', this.#labelClick); }
  #labelClick = event => { if (event.composedPath()[0] === this) this.focus(); };
  attributeChangedCallback() { if (this.#trigger) this.#sync(); }
  formDisabledCallback(disabled) { this.#blocked = disabled; this.#trigger.disabled = disabled; if (disabled) this.close(); }
  get name() { return this.getAttribute('name') || ''; }
  get disabled() { return this.hasAttribute('disabled'); }
  set disabled(value) { this.toggleAttribute('disabled', Boolean(value)); }
  get required() { return this.hasAttribute('required'); }
  set required(value) { this.toggleAttribute('required', Boolean(value)); }
  get options() { return Array.from(this.querySelectorAll('option')); }
  get selectedOptions() { const opt = this.options[this.selectedIndex]; return opt ? [opt] : []; }
  get selectedIndex() {
    const options = this.options;
    if (this.#selected && options.includes(this.#selected)) return options.indexOf(this.#selected);
    const i = options.findIndex(option => option.selected || option.defaultSelected);
    return i >= 0 ? i : options.length ? 0 : -1;
  }
  set selectedIndex(index) { this.#selected = this.options[index]; this.#sync(); }
  get value() { return this.selectedOptions[0]?.value ?? ''; }
  set value(value) { this.selectedIndex = this.options.findIndex(option => option.value === String(value)); }
  add(option) { this.append(option); }
  focus(options) { this.#trigger.focus(options); }
  #sync() {
    const selected = this.selectedOptions[0];
    putMonitorText(this.#trigger.firstElementChild,selected?.label || '—');
    const label = this.getAttribute('aria-label') || Array.from(this.#form.labels || []).map(el =>
      Array.from(el.childNodes).filter(node => node.nodeType === 3).map(node => node.textContent.trim()).join('')).join(' ');
    if (label) this.#trigger.setAttribute('aria-label', selected?.label && selected.label !== label ? label + '，' + selected.label : label);
    if (this.hasAttribute('aria-description')) this.#trigger.setAttribute('aria-description', this.getAttribute('aria-description'));
    else this.#trigger.removeAttribute('aria-description');
    this.#form.setFormValue(this.value);
    this.#form.setValidity(this.required && !this.value ? {valueMissing:true} : {}, this.required && !this.value ? '请选择一项' : '', this.#trigger);
    if (activeChoice === this) this.#render();
  }
  #render() {
    const options = this.options;
    const selected = this.selectedIndex;
    options.forEach((option, index) => {
      let item = this.#list.children[index];
      if (!item) {
        item = document.createElement('div');
        item.id = this.#list.id + '-' + index;
        item.dataset.index = index;
        item.setAttribute('role','option');
        item.setAttribute('part','option');
        this.#list.append(item);
      }
      putMonitorText(item,option.label);
      item.title = option.title;
      if (option.title) item.setAttribute('aria-description',option.title);
      else item.removeAttribute('aria-description');
      item.hidden = option.hidden;
      item.setAttribute('aria-selected', String(index === selected));
      if (option.disabled) item.setAttribute('aria-disabled','true');
      else item.removeAttribute('aria-disabled');
    });
    while (this.#list.children.length > options.length) this.#list.lastElementChild.remove();
    this.#highlight(this.#cursor);
  }
  #highlight(index) {
    if (index < 0) return;
    this.#cursor = index;
    this.#list.querySelector('[data-current]')?.removeAttribute('data-current');
    const item = this.#list.children[index];
    if (!item) return;
    item.dataset.current = '';
    this.#trigger.setAttribute('aria-activedescendant', item.id);
    if (this.#list.matches(':popover-open')) item.scrollIntoView({block:'nearest'});
  }
  open() {
    if (this.#blocked || activeChoice === this || !this.options.length) return;
    activeChoice?.close();
    activeChoice = this;
    this.#cursor = this.options[this.selectedIndex]?.hidden ? this.#choices()[0] : this.selectedIndex;
    this.#render();
    this.#list.showPopover();
    this.#position();
    this.#highlight(this.#cursor);
    this.#trigger.setAttribute('aria-expanded','true');
    document.addEventListener('pointerdown', this.#outside, true);
    window.addEventListener('resize', this.#position);
    document.addEventListener('scroll', this.#position, true);
  }
  close() {
    if (activeChoice !== this) return;
    activeChoice = null;
    this.#list.hidePopover();
    this.#trigger.setAttribute('aria-expanded','false');
    this.#trigger.removeAttribute('aria-activedescendant');
    document.removeEventListener('pointerdown', this.#outside, true);
    window.removeEventListener('resize', this.#position);
    document.removeEventListener('scroll', this.#position, true);
  }
  #choices() { return this.options.flatMap((opt, i) => opt.disabled || opt.hidden ? [] : [i]); }
  #choose(index) {
    if (!this.#choices().includes(index)) return;
    const changed = this.selectedIndex !== index;
    this.selectedIndex = index;
    this.close();
    this.focus();
    if (changed) for (const type of ['input','change']) this.dispatchEvent(new Event(type,{bubbles:true}));
  }
  #key(event) {
    const {key} = event, opened = activeChoice === this;
    if (key === 'Tab') { this.close(); return; }
    if (key === 'Escape' && opened) { event.preventDefault(); event.stopPropagation(); this.close(); return; }
    if (!['ArrowDown','ArrowUp','Home','End','Enter',' '].includes(key)) return;
    event.preventDefault(); event.stopPropagation();
    if (!opened) { this.open(); return; }
    if (key === 'Enter' || key === ' ') { this.#choose(this.#cursor); return; }
    const choices = this.#choices(), i = choices.indexOf(this.#cursor);
    const index = key === 'Home' ? 0 : key === 'End' ? choices.length - 1 :
      Math.max(0, Math.min(choices.length - 1, i + (key === 'ArrowDown' ? 1 : -1)));
    this.#highlight(choices[index]);
  }
}
customElements.define('mc-select', PanelSelect);

// 采样和内存滑块共用整数刻度，读屏范围与键盘、指针的取值一致。
function bindSampleSlider(button, select, minimum = 0) {
  const track = button.appendChild(document.createElement('span'));
  track.setAttribute('aria-hidden','true');
  button.type = 'button';
  button.setAttribute('role','slider');
  button.setAttribute('aria-valuemin',String(minimum));
  let current = minimum, maximum = minimum;
  const clamp = value => Math.max(minimum,Math.min(maximum,Math.round(value)));
  function drag(event) {
    const rect = track.getBoundingClientRect();
    if (rect.width) select(clamp(minimum + (maximum - minimum) * (event.clientX - rect.left) / rect.width));
  }
  button.onpointerdown = event => {
    if (button.disabled || !event.isPrimary || event.button !== 0) return;
    button.focus({preventScroll:true});
    button.setPointerCapture(event.pointerId);
    drag(event);
  };
  button.onpointermove = event => { if (button.hasPointerCapture(event.pointerId)) drag(event); };
  button.onkeydown = event => {
    const targets = {Home:minimum, End:maximum, ArrowLeft:current-1, ArrowDown:current-1,
      ArrowRight:current+1, ArrowUp:current+1, PageDown:current-10, PageUp:current+10};
    if (button.disabled || !Object.hasOwn(targets,event.key)) return;
    event.preventDefault();
    select(clamp(targets[event.key]));
  };
  return (value, max, label) => {
    maximum = Math.max(minimum,max);
    current = clamp(value);
    button.disabled = maximum === minimum;
    button.setAttribute('aria-valuemax', String(maximum));
    button.setAttribute('aria-valuenow', String(current));
    button.setAttribute('aria-valuetext', label);
    track.style.setProperty('--sample-position', (maximum > minimum ? 100 * (current - minimum) / (maximum - minimum) : 0) + '%');
  };
}
