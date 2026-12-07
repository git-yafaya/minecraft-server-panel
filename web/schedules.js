'use strict';

const scheduleActions = {restart:'重启',backup:'备份',stop:'停服',start:'开服',command:'执行指令'};
const scheduleResults = {success:'成功',failed:'失败',skipped:'跳过',missed:'错过'};
const dayLabels = '日一二三四五六';
function scheduleDescription(rule) {
  const clocks = (rule.times || []).join('、');
  if (rule.type === 'daily') return '每天 ' + clocks;
  if (rule.type === 'weekly') {
    const days = [1,2,3,4,5,6,0].filter(i => rule.weekdays?.includes(i));
    return '每周' + days.map(i => dayLabels[i]).join('、') + ' ' + clocks;
  }
  if (rule.type === 'interval') return '自 ' + rule.startAt.slice(0,16).replace('T',' ') + ' 起，每 ' + rule.intervalHours + ' 小时执行。';
  const [,month,day] = rule.at.slice(0,10).split('-');
  return Number(month) + ' 月 ' + Number(day) + ' 日 ' + rule.at.slice(11,16) + ' 一次';
}
function scheduleRelative(at, now) {
  if (!at) return '—';
  const seconds = Math.ceil((Date.parse(at) - now) / 1000);
  if (seconds <= 0) return '已到执行时间';
  if (seconds < 60) return seconds + ' 秒后';
  if (seconds < 3600) return Math.ceil(seconds / 60) + ' 分钟后';
  if (seconds < 86400) return Math.ceil(seconds / 3600) + ' 小时后';
  return Math.ceil(seconds / 86400) + ' 天后';
}
function scheduleSpec(task) {
  const {name,enabled,action,rule,commands,emptyOnly,emptyWait,announcements} = task;
  return {name,enabled,action,rule,commands,emptyOnly,emptyWait,announcements};
}

function scheduleRequirement(action, emptyOnly) {
  if (action === 'backup' && !hasCapability('worlds')) return '当前无法备份，请到「设置」查看服务端资料。';
  if (emptyOnly && (!hasCapability('worlds') || !hasCapability('players'))) return '当前无法仅在空服时执行，请取消该选项。';
  return '';
}

function scheduleTimeDraft(value, inserted) {
  if (/^\d{2}$/.test(value) && /^\d$/.test(inserted)) return value + ':';
  if (/^\d{2}::$/.test(value) && inserted === ':') return value.slice(0,-1);
  return value.replace(/^(\d{2})(\d{1,2})$/, '$1:$2');
}
function normalizeScheduleTime(value) {
  const match = /^(\d{1,2}):(\d{1,2})$/.exec(scheduleTimeDraft(value.trim()));
  if (!match || Number(match[1]) > 23 || Number(match[2]) > 59) return '';
  return match[1].padStart(2,'0') + ':' + match[2].padStart(2,'0');
}
function stepScheduleTime(value, hours, direction) {
  const clock = normalizeScheduleTime(value || '00:00');
  if (!clock) return '';
  const [h,m] = clock.split(':').map(Number);
  const minute = (h*60 + m + direction*(hours ? 60 : 1) + 1440) % 1440;
  return String(Math.floor(minute/60)).padStart(2,'0') + ':' + String(minute%60).padStart(2,'0');
}
function normalizeScheduleDate(value) {
  const date = value.trim();
  if (!/^\d{4}-\d{2}-\d{2}$/.test(date) || date.startsWith('0000')) return '';
  const utc = new Date(date + 'T00:00:00Z');
  return Number.isFinite(utc.getTime()) && utc.toISOString().slice(0,10) === date ? date : '';
}
function scheduleZoneHint(zone, times) {
  const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  if (!zone || zone === browserZone) return '';
  try {
    if (new Intl.DateTimeFormat(undefined,{timeZone:zone}).resolvedOptions().timeZone === browserZone) return '';
  } catch (err) {
    if (!(err instanceof RangeError)) throw err;
    // 有些主机只提供时区缩写；逐个比较实际触发时刻的 UTC 偏移，兼容夏令时。
    const differs = times.some(at => {
      const instant = new Date(at), wall = Date.parse(at.replace(/(?:Z|[+-]\d{2}:\d{2})$/, 'Z'));
      return (instant.getTime() - wall) / 60000 !== instant.getTimezoneOffset();
    });
    if (!differs) return '';
  }
  return '面板时区 ' + zone + ' · 浏览器时区 ' + browserZone;
}

if (typeof document !== 'undefined') (() => {
  const dialog = byId('scheduleEditor'), form = byId('scheduleForm'), menu = byId('scheduleMenu');
  const empty = byId('scheduleEmptyOnly'), announce = byId('scheduleAnnounce');
  const clocks = byId('scheduleClocks'), days = byId('scheduleDays');
  const date = byId('scheduleDate'), atTime = byId('scheduleTime'), addClock = byId('addScheduleClock');
  const absolute = iso => iso ? iso.replace('T',' ') : '';
  let editing, initialEnabled, poll, reading, timer, preview, saving = false, dirty = false, lastList = '', selected, anchor, serverNow, clockNumber = 0;
  const current = () => hasPanelInstance() && !document.hidden && byId('workspace').dataset.view === 'schedules';
  async function api(body, signal) {
    const request = body ? {method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)} : {};
    const r = await panelRequest('/api/schedules',{...request,signal});
    const data = await r.json();
    if (!r.ok) throw Error(data.error || '无法读取计划任务');
    return data;
  }
  function closeMenu() {
    if (menu.matches(':popover-open')) menu.hidePopover();
    anchor?.setAttribute('aria-expanded','false');
  }
  function openMenu(task, button) {
    closeMenu(); selected = task; anchor = button;
    const run = menu.querySelector('[value=run]'), game = panelData?.game;
    let hint = scheduleRequirement(task.action,task.emptyOnly);
    if (task.running) hint = '任务正在执行。';
    else if (!connected) hint = '等待面板重新连接。';
    else if (game.processActive && !managed(game)) hint = '请先从面板接管服务端。';
    else if (task.action === 'start' && game.processActive) hint = '服务端已经开服。';
    else if (!game.processActive && (task.action === 'command' || !task.emptyOnly && ['stop','restart'].includes(task.action))) hint = '开服后可立即执行。';
    run.disabled = Boolean(hint); run.title = hint;
    menu.showPopover({source:button}); button.setAttribute('aria-expanded','true');
    positionPanelMenu(menu,button);
    menu.querySelector('button:not(:disabled)').focus();
  }
  menu.addEventListener('toggle', () => { if (!menu.matches(':popover-open')) anchor?.setAttribute('aria-expanded','false'); });
  menu.onkeydown = e => {
    const buttons = [...menu.querySelectorAll('button:not(:disabled)')];
    if (e.key === 'Escape') { e.preventDefault(); closeMenu(); anchor?.focus(); }
    if (!['ArrowDown','ArrowUp'].includes(e.key)) return;
    e.preventDefault();
    buttons[(buttons.indexOf(document.activeElement) + (e.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length].focus();
  };
  async function change(fn) {
    if (saving) return;
    saving = true;
    try { const result = await fn(); if (result.message) notice(result.message); }
    catch (error) { notice(error.message,true); }
    finally { saving = false; lastList = ''; load(); }
  }
  function taskRow(task, now, row) {
    if (!row) {
      row = make('tr');
      row.dataset.key = 'task:' + task.id;
      const toggle = make('input'), more = make('button','…','ghost player-more');
      toggle.type = 'checkbox'; toggle.setAttribute('role','switch');
      more.type = 'button'; more.setAttribute('aria-haspopup','menu'); more.setAttribute('aria-expanded','false');
      const cells = Array.from({length:7}, () => make('td'));
      cells[0].append(toggle); cells[6].append(more); row.append(...cells);
    }
    const [toggle,name,action,rule,next,result,menuCell] = row.cells;
    const on = toggle.firstElementChild, more = menuCell.firstElementChild;
    on.checked = task.enabled;
    on.setAttribute('aria-label','启用 ' + task.name);
    on.onchange = () => {
      const enabled = on.checked; on.checked = task.enabled;
      change(() => api({op:'update',id:task.id,task:{...scheduleSpec(task),enabled}}));
    };
    putMonitorText(name,task.name); putMonitorText(action,scheduleActions[task.action]);
    putMonitorText(rule,scheduleDescription(task.rule));
    rule.title = absolute(task.rule.startAt);
    putMonitorText(next,task.running ? '执行中' : scheduleRelative(task.nextAt,now));
    next.title = absolute(task.nextAt);
    const last = task.last;
    putMonitorText(result,last ? [scheduleResults[last.status],last.message].filter(Boolean).join(' · ') : '—');
    result.title = absolute(last?.at);
    more.setAttribute('aria-label',task.name + ' 的操作');
    more.onclick = () => openMenu(task,more);
    return row;
  }
  function pendingRow(plan, action, row) {
    if (!row) {
      const backup = action === 'cancel-empty-backup', end = make('td'), cancel = make('button','取消','ghost');
      row = make('tr'); row.dataset.key = action + ':' + plan.id;
      cancel.setAttribute('aria-label',backup ? '取消空服备份计划' : '取消空服重启计划');
      cancel.onclick = async () => {
        if (await confirmAction('取消这次空服计划？',row.cells[4].textContent,'取消计划')) change(() => postAction({action,id:plan.id}));
      };
      end.append(cancel);
      row.append(make('td','等待中'),make('td',backup ? '空服备份' : '空服重启'),make('td',backup ? '备份' : '重启'),make('td','仅此一次'),make('td'),make('td','—'),end);
    }
    putMonitorText(row.cells[4],plan.message);
    return row;
  }
  async function load() {
    clearTimeout(poll); reading?.abort();
    byId('newSchedule').hidden = !current() || !byId('scheduleRows').children.length;
    if (!current()) { closeMenu(); return; }
    const req = new AbortController(); reading = req;
    try {
      const d = await api(null,req.signal);
      if (req.signal.aborted || !current()) return;
      serverNow = d.now;
      setText('scheduleZone',scheduleZoneHint(d.timezone,[d.now,...d.tasks.map(t => t.nextAt).filter(Boolean)]));
      setText('scheduleStatus',''); byId('newSchedule').disabled = false;
      const plans = [[d.maintenance,'cancel-empty-restart'],[d.emptyBackup,'cancel-empty-backup']].filter(([p]) => ['waiting','countdown'].includes(p?.phase));
      const now = Date.parse(d.now), key = JSON.stringify([plans,d.tasks,d.tasks.map(t => scheduleRelative(t.nextAt,now))]);
      if (key !== lastList && !menu.matches(':popover-open')) {
        lastList = key;
        const list = byId('scheduleRows'), existing = new Map(Array.from(list.children, row => [row.dataset.key,row]));
        const rows = [
          ...plans.map(([p,a]) => pendingRow(p,a,existing.get(a + ':' + p.id))),
          ...d.tasks.map(t => taskRow(t,now,existing.get('task:' + t.id)))
        ];
        syncMonitorRows(list,rows);
        list.dataset.maintenance = plans.find(([,action]) => action === 'cancel-empty-restart')?.[0].id || '';
        byId('scheduleEmpty').hidden = Boolean(rows.length);
        byId('scheduleTable').hidden = byId('newSchedule').hidden = !rows.length;
        if (panelData) drawMaintenancePlan(panelData);
      }
    } catch (error) { if (!req.signal.aborted) setText('scheduleStatus',error.message); }
    finally { if (reading === req && current()) poll = setTimeout(load,5000); }
  }
  window.updateScheduleView = () => { if (dialog.open) paintScheduleSupport(); return load(); };
  document.addEventListener('visibilitychange',load);
  function clock(value) {
    const row = make('div',undefined,'schedule-clock'), chip = make('div',undefined,'schedule-clock-chip');
    const input = make('input',undefined,'schedule-time'), error = make('small',undefined,'field-error');
    error.id = 'scheduleClockError' + ++clockNumber; error.setAttribute('aria-live','polite');
    input.type = 'text'; input.inputMode = 'numeric'; input.autocomplete = 'off'; input.spellcheck = false;
    input.required = true; input.placeholder = 'HH:MM'; input.value = value;
    input.setAttribute('aria-label','执行时刻'); input.setAttribute('aria-describedby',error.id);
    const remove = make('button','×','ghost'); remove.type = 'button'; remove.title = '删除时刻';
    const nameRemove = () => {
      const value = (normalizeScheduleTime(input.value) || input.value).trim();
      remove.setAttribute('aria-label', value ? '删除时刻 ' + value : '删除空白执行时刻');
    };
    input.addEventListener('input',nameRemove); nameRemove();
    remove.onclick = () => {
      const next = (row.nextElementSibling || row.previousElementSibling)?.querySelector('input') || addClock;
      row.remove(); dirty = true; updateForm(); next.focus();
    };
    chip.append(input,remove); row.append(chip,error); clocks.append(row); return input;
  }
  function validateField(input, finish) {
    const isDate = input === date, value = isDate ? normalizeScheduleDate(input.value) : normalizeScheduleTime(input.value);
    const message = value ? '' : isDate ? '请输入有效日期（YYYY-MM-DD）' : '请输入 00:00–23:59 的时刻';
    if (finish && value) input.value = value;
    input.setCustomValidity(message);
    if (message) input.setAttribute('aria-invalid','true');
    else input.removeAttribute('aria-invalid');
    setText(input.getAttribute('aria-describedby'),message);
    return Boolean(value);
  }
  for (const i of [1,2,3,4,5,6,0]) {
    const label = make('label'), cb = make('input');
    cb.type = 'checkbox'; cb.value = i; label.append(cb,'周' + dayLabels[i]); days.querySelector('div').append(label);
  }
  function getRule() {
    const type = monitorSegmentValue('scheduleRule');
    if (type === 'interval' || type === 'once') {
      const day = normalizeScheduleDate(date.value), time = normalizeScheduleTime(atTime.value);
      if (!day || !time) return null;
      const at = day + 'T' + time;
      return type === 'once' ? {type,at} : {type,intervalHours:Number(byId('scheduleHours').value),startAt:at};
    }
    const times = [...clocks.querySelectorAll('input')].map(i => normalizeScheduleTime(i.value));
    if (!times.length || times.includes('')) return null;
    if (type === 'daily') return {type,times};
    return {type,times,weekdays:[...days.querySelectorAll(':checked')].map(i => Number(i.value))};
  }
  function getSpec() {
    const action = monitorSegmentValue('scheduleAction');
    const spec = {action,enabled:initialEnabled,name:byId('scheduleName').value.trim(),rule:getRule()};
    if (action === 'command') spec.commands = byId('scheduleCmd').value.split(/\r?\n/).map(s => s.trim()).filter(Boolean);
    if (action !== 'start' && empty.checked) { spec.emptyOnly = true; spec.emptyWait = byId('scheduleWait').value; }
    if (['stop','restart'].includes(action) && announce.checked) {
      const msg = byId('scheduleMessage').value.trim() || byId('scheduleMessage').placeholder;
      spec.announcements = [300,60,10].map(seconds => ({seconds,message:msg}));
    }
    return spec;
  }
  function updatePreview() {
    clearTimeout(timer); preview?.abort();
    const rule = getRule();
    if (!rule) {
      byId('schedulePreview').replaceChildren(); setText('schedulePreviewHint','');
      return;
    }
    const request = new AbortController(); preview = request;
    timer = setTimeout(async () => {
      if (!dialog.open) return;
      try {
        const d = await api({op:'preview',task:{rule}},request.signal);
        if (request.signal.aborted) return;
        byId('schedulePreview').replaceChildren(...d.labels.map(label => make('li',label)));
        setText('schedulePreviewZone',scheduleZoneHint(d.timezone,[serverNow,...d.times]));
        setText('schedulePreviewHint',d.times.length ? '' : '没有后续执行时间');
      } catch (err) {
        if (!request.signal.aborted) { byId('schedulePreview').replaceChildren(); setText('schedulePreviewHint',err.message); }
      }
    },180);
  }
  function updateForm() {
    const action = monitorSegmentValue('scheduleAction'), type = monitorSegmentValue('scheduleRule');
    const repeating = type === 'daily' || type === 'weekly', power = ['restart','stop'].includes(action);
    days.hidden = type !== 'weekly';
    byId('scheduleTimes').disabled = byId('scheduleTimes').hidden = !repeating;
    setText('scheduleClocksError',repeating && !clocks.children.length ? '请至少添加一个执行时刻' : '');
    byId('scheduleHoursLabel').hidden = type !== 'interval';
    byId('scheduleHours').disabled = type !== 'interval';
    byId('scheduleAtLabel').disabled = byId('scheduleAtLabel').hidden = repeating;
    byId('scheduleAtLabel').firstElementChild.textContent = type === 'once' ? '执行日期和时间' : '起始日期和时间';
    byId('scheduleCmdLabel').hidden = action !== 'command';
    if (action === 'start') empty.checked = false;
    if (!power) announce.checked = false;
    byId('scheduleWaitLabel').hidden = !empty.checked;
    byId('scheduleWait').querySelector('[value=next]').disabled = type === 'once';
    if (type === 'once' && byId('scheduleWait').value === 'next') byId('scheduleWait').value = '30m';
    byId('scheduleAnnounceOption').hidden = !power;
    byId('scheduleMessageLabel').hidden = !announce.checked;
    const msg = byId('scheduleMessage');
    msg.placeholder = '服务器将在 {剩余} 后' + scheduleActions[action];
    paintScheduleSupport();
    updatePreview();
  }
  function paintScheduleSupport() {
    const action = monitorSegmentValue('scheduleAction');
    const backup = byId('scheduleAction').querySelector('[value=backup]');
    backup.disabled = !hasCapability('worlds');
    backup.hidden = backup.disabled && action !== 'backup';
    // 已存任务仍显示原条件，只有用户明确取消时才放开空服限制。
    byId('scheduleEmptyOption').hidden = action === 'start' || !empty.checked && Boolean(scheduleRequirement(action,true));
    const hint = scheduleRequirement(action,empty.checked);
    worldMessage('scheduleSupportHint',hint);
    byId('saveSchedule').disabled = saving || Boolean(hint);
  }
  function editor(task, copy = false) {
    closeMenu();
    editing = copy ? null : task;
    initialEnabled = task?.enabled ?? true;
    const rule = task?.rule || {type:'daily',times:['04:00']};
    setText('scheduleEditorTitle',copy ? '复制任务' : task ? '编辑任务' : '新建任务');
    markMonitorSegment('scheduleAction',task?.action || 'restart'); markMonitorSegment('scheduleRule',rule.type);
    byId('scheduleName').value = task ? task.name + (copy ? ' 副本' : '') : '';
    empty.checked = Boolean(task?.emptyOnly); announce.checked = Boolean(task?.announcements?.length);
    byId('scheduleWait').value = task?.emptyWait || '30m';
    byId('scheduleMessage').value = task?.announcements?.[0]?.message || '';
    byId('scheduleCmd').value = (task?.commands || []).join('\n'); byId('scheduleHours').value = rule.intervalHours || 6;
    const tomorrow = new Date(serverNow.slice(0,10) + 'T00:00:00Z');
    tomorrow.setUTCDate(tomorrow.getUTCDate() + 1);
    [date.value,atTime.value] = (rule.startAt || rule.at || tomorrow.toISOString().slice(0,10) + 'T04:00').split('T');
    validateField(date,true); validateField(atTime,true);
    clocks.replaceChildren(); (rule.times?.length ? rule.times : ['04:00']).forEach(clock);
    for (const cb of days.querySelectorAll('input')) cb.checked = (rule.weekdays || [1]).includes(Number(cb.value));
    setText('scheduleFeedback',''); setText('schedulePreviewHint',''); byId('schedulePreview').replaceChildren();
    setText('schedulePreviewZone',byId('scheduleZone').textContent);
    dirty = false; dialog.showModal(); updateForm(); byId('scheduleName').focus();
  }
  byId('newSchedule').disabled = true;
  byId('newSchedule').onclick = byId('emptyNewSchedule').onclick = () => editor(null);
  addClock.onclick = () => { const input = clock(''); dirty = true; updateForm(); input.focus(); };
  for (const id of ['scheduleAction','scheduleRule']) byId(id).onclick = event => {
    const b = event.target.closest('button[value]'); if (!b) return;
    dirty = true; markMonitorSegment(id,b.value); updateForm();
  };
  form.addEventListener('input', e => {
    dirty = true;
    const input = e.target;
    if (input.matches('.schedule-time') && !e.isComposing) {
      const draft = scheduleTimeDraft(input.value,e.data);
      if (draft !== input.value) {
        const caret = input.selectionStart, shift = draft.length - input.value.length;
        input.value = draft;
        const next = caret < 2 ? caret : caret + shift;
        input.setSelectionRange(next,next);
      }
    }
    if (input.getAttribute('aria-invalid') === 'true') validateField(input,false);
    if (e.target === empty && empty.checked) announce.checked = false;
    if (e.target === announce && announce.checked) empty.checked = false;
    updateForm();
  });
  form.addEventListener('focusout', e => {
    if (e.target.matches('.schedule-time,#scheduleDate') && !e.target.matches(':disabled')) validateField(e.target,true);
  });
  form.addEventListener('keydown', e => {
    const input = e.target;
    if (!input.matches('.schedule-time') || !['ArrowUp','ArrowDown'].includes(e.key)) return;
    e.preventDefault();
    const divider = input.value.indexOf(':'), hours = input.selectionStart <= (divider < 0 ? 2 : divider);
    const value = stepScheduleTime(input.value,hours,e.key === 'ArrowUp' ? 1 : -1);
    if (!value) return;
    input.value = value; input.setSelectionRange(hours ? 0 : 3,hours ? 2 : 5);
    input.dispatchEvent(new Event('input',{bubbles:true}));
  });
  form.addEventListener('change', () => { dirty = true; });
  guardEditor(dialog,byId('closeSchedule'),() => dirty,() => saving);
  byId('cancelSchedule').onclick = () => byId('closeSchedule').click();
  dialog.addEventListener('close',() => { clearTimeout(timer); preview?.abort(); });
  form.onsubmit = async e => {
    e.preventDefault(); if (byId('saveSchedule').disabled) return;
    const invalid = [...form.querySelectorAll('.schedule-time,#scheduleDate')].filter(input => !input.matches(':disabled') && !validateField(input,true));
    if (invalid.length) { invalid[0].focus(); return; }
    if (!getRule()) { addClock.focus(); return; }
    if (!form.reportValidity()) return;
    saving = true; byId('saveSchedule').disabled = true;
    const task = getSpec();
    try {
      await api({op:editing ? 'update' : 'create',id:editing?.id,task});
      dirty = false; dialog.close(); notice('计划任务已保存'); await load();
    } catch (err) { setText('scheduleFeedback',err.message); }
    finally { saving = false; paintScheduleSupport(); }
  };
  menu.onclick = async e => {
    const op = e.target.closest('button')?.value, t = selected;
    closeMenu(); anchor?.focus();
    if (op === 'edit' || op === 'copy') { editor(t, op === 'copy'); return; }
    if (op === 'delete' && !await confirmAction('删除计划任务？','删除「' + t.name + '」后，将不再按此规则执行。','删除任务',{danger:true})) return;
    if (op === 'delete' || op === 'run') change(() => api({op,id:t.id}));
  };
})();

if (typeof module !== 'undefined') module.exports = {scheduleDescription,scheduleRelative,scheduleSpec,scheduleTimeDraft,normalizeScheduleTime,normalizeScheduleDate,stepScheduleTime,scheduleZoneHint};
