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
  if (rule.type === 'interval') return '每 ' + rule.intervalHours + ' 小时，从 ' + rule.startAt.slice(11,16) + ' 起';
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

if (typeof document !== 'undefined') (() => {
  const dialog = byId('scheduleEditor'), form = byId('scheduleForm'), menu = byId('scheduleMenu');
  const empty = byId('scheduleEmptyOnly'), announce = byId('scheduleAnnounce');
  const clocks = byId('scheduleClocks'), days = byId('scheduleDays');
  const absolute = iso => iso ? iso.replace('T',' ') : '';
  let editing, initialEnabled, poll, reading, timer, preview, saving = false, dirty = false, lastList = '', selected, anchor, serverNow;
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
    menu.querySelector('[value=run]').disabled = task.running;
    menu.showPopover({source:button}); button.setAttribute('aria-expanded','true');
    const box = button.getBoundingClientRect();
    menu.style.left = Math.max(8, Math.min(innerWidth-menu.offsetWidth-8, box.right-menu.offsetWidth)) + 'px';
    menu.style.top = Math.max(8, box.bottom + menu.offsetHeight + 4 > innerHeight ? box.top-menu.offsetHeight-4 : box.bottom+4) + 'px';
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
  function taskRow(task, now) {
    const tr = make('tr'), on = make('input'), toggle = make('td'), next = make('td',scheduleRelative(task.nextAt,now));
    on.type = 'checkbox'; on.setAttribute('role','switch'); on.checked = task.enabled;
    on.setAttribute('aria-label','启用 ' + task.name);
    on.onchange = () => {
      const enabled = on.checked; on.checked = task.enabled;
      change(() => api({op:'update',id:task.id,task:{...scheduleSpec(task),enabled}}));
    };
    toggle.append(on); next.title = absolute(task.nextAt);
    const last = task.last;
    const result = make('td',last ? [scheduleResults[last.status],last.message].filter(Boolean).join(' · ') : '—');
    result.title = absolute(last?.at);
    if (task.running) next.textContent = '执行中';
    const end = make('td'), more = make('button','…','ghost player-more'); more.type = 'button';
    more.setAttribute('aria-label',task.name + ' 的操作'); more.setAttribute('aria-haspopup','menu');
    more.setAttribute('aria-expanded','false'); more.onclick = () => openMenu(task,more); end.append(more);
    const rule = make('td',scheduleDescription(task.rule));
    if (task.rule.startAt) rule.title = absolute(task.rule.startAt);
    tr.append(toggle,make('td',task.name),make('td',scheduleActions[task.action]),rule,next,result,end); return tr;
  }
  function pendingRow(plan, action) {
    const backup = action === 'cancel-empty-backup', tr = make('tr'), end = make('td'), cancel = make('button','取消','ghost');
    cancel.onclick = async () => {
      if (await confirmAction('取消这次空服计划？',plan.message,'取消计划')) change(() => postAction({action,id:plan.id}));
    };
    end.append(cancel);
    tr.append(make('td','等待中'),make('td',backup ? '等空服再备份' : '空服维护'),make('td',backup ? '备份' : '重启'),make('td','仅此一次'),make('td',plan.message),make('td','—'),end);
    return tr;
  }
  async function load() {
    clearTimeout(poll); reading?.abort();
    if (!current()) { closeMenu(); return; }
    const req = new AbortController(); reading = req;
    try {
      const d = await api(null,req.signal);
      if (req.signal.aborted || !current()) return;
      serverNow = d.now;
      setText('scheduleZone', '面板时区 · ' + d.timezone);
      setText('scheduleStatus',''); byId('newSchedule').disabled = false;
      const plans = [[d.maintenance,'cancel-empty-restart'],[d.emptyBackup,'cancel-empty-backup']].filter(([p]) => ['waiting','countdown'].includes(p?.phase));
      const now = Date.parse(d.now), key = JSON.stringify([plans,d.tasks,d.tasks.map(t => scheduleRelative(t.nextAt,now))]);
      if (key !== lastList && !menu.matches(':popover-open')) {
        lastList = key;
        const rows = [...plans.map(([p,a]) => pendingRow(p,a)),...d.tasks.map(t => taskRow(t,now))];
        byId('scheduleRows').replaceChildren(...rows);
        byId('scheduleEmpty').hidden = Boolean(rows.length); byId('scheduleTable').hidden = !rows.length;
      }
    } catch (error) { if (!req.signal.aborted) setText('scheduleStatus',error.message); }
    finally { if (reading === req && current()) poll = setTimeout(load,5000); }
  }
  window.updateScheduleView = load;
  document.addEventListener('visibilitychange',load);
  function clock(value) {
    const row = make('div',undefined,'schedule-clock row'), label = make('label','执行时刻'), input = make('input');
    input.type = 'time'; input.required = true; input.value = value; label.append(input);
    const remove = make('button','移除','ghost'); remove.type = 'button';
    remove.onclick = () => { row.remove(); dirty = true; updateForm(); };
    row.append(label,remove); clocks.append(row);
  }
  for (const i of [1,2,3,4,5,6,0]) {
    const label = make('label'), cb = make('input');
    cb.type = 'checkbox'; cb.value = i; label.append(cb,'周' + dayLabels[i]); days.querySelector('div').append(label);
  }
  function getRule() {
    const type = monitorSegmentValue('scheduleRule');
    if (type === 'interval') return {type,intervalHours:Number(byId('scheduleHours').value),startAt:byId('scheduleAt').value};
    if (type === 'once') return {type,at:byId('scheduleAt').value};
    const times = [...clocks.querySelectorAll('input')].map(i => i.value);
    if (type === 'daily') return {type,times};
    return {type,times:times.slice(0,1),weekdays:[...days.querySelectorAll(':checked')].map(i => Number(i.value))};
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
    const request = new AbortController(); preview = request;
    const rule = getRule();
    timer = setTimeout(async () => {
      if (!dialog.open) return;
      try {
        const d = await api({op:'preview',task:{rule}},request.signal);
        if (request.signal.aborted) return;
        byId('schedulePreview').replaceChildren(...d.times.map(at => make('li',absolute(at))));
        setText('schedulePreviewHint',d.times.length ? '' : '没有后续执行时间');
      } catch (err) {
        if (!request.signal.aborted) { byId('schedulePreview').replaceChildren(); setText('schedulePreviewHint',err.message); }
      }
    },180);
  }
  function updateForm() {
    const action = monitorSegmentValue('scheduleAction'), type = monitorSegmentValue('scheduleRule');
    const daily = type === 'daily', weekly = type === 'weekly', power = ['restart','stop'].includes(action);
    days.hidden = !weekly; byId('scheduleTimes').hidden = !daily && !weekly;
    for (const [n,row] of [...clocks.children].entries()) {
      row.hidden = weekly && n > 0;
      row.querySelector('input').disabled = !daily && !(weekly && n === 0);
      row.querySelector('button').hidden = !daily || clocks.children.length === 1;
    }
    byId('addScheduleClock').hidden = !daily;
    byId('scheduleHoursLabel').hidden = type !== 'interval';
    byId('scheduleHours').disabled = type !== 'interval';
    byId('scheduleAtLabel').hidden = daily || weekly; byId('scheduleAt').disabled = daily || weekly;
    byId('scheduleAtLabel').firstElementChild.textContent = type === 'once' ? '执行日期和时间' : '起始日期和时间';
    byId('scheduleCmdLabel').hidden = action !== 'command';
    byId('scheduleEmptyOption').hidden = action === 'start';
    if (action === 'start') empty.checked = false;
    if (!power) announce.checked = false;
    byId('scheduleWaitLabel').hidden = !empty.checked;
    byId('scheduleWait').querySelector('[value=next]').disabled = type === 'once';
    if (type === 'once' && byId('scheduleWait').value === 'next') byId('scheduleWait').value = '30m';
    byId('scheduleAnnounceOption').hidden = !power;
    byId('scheduleMessageLabel').hidden = !announce.checked;
    const msg = byId('scheduleMessage');
    msg.placeholder = '服务器将在 {剩余} 后' + scheduleActions[action];
    updatePreview();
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
    byId('scheduleAt').value = rule.startAt || rule.at || tomorrow.toISOString().slice(0,10) + 'T04:00';
    clocks.replaceChildren(); (rule.times?.length ? rule.times : ['04:00']).forEach(clock);
    for (const cb of days.querySelectorAll('input')) cb.checked = (rule.weekdays || [1]).includes(Number(cb.value));
    setText('scheduleFeedback',''); setText('schedulePreviewHint',''); byId('schedulePreview').replaceChildren();
    dirty = false; dialog.showModal(); updateForm(); byId('scheduleName').focus();
  }
  byId('newSchedule').disabled = true;
  byId('newSchedule').onclick = byId('emptyNewSchedule').onclick = () => editor(null);
  byId('addScheduleClock').onclick = () => { clock(''); dirty = true; updateForm(); clocks.lastElementChild.querySelector('input').focus(); };
  for (const id of ['scheduleAction','scheduleRule']) byId(id).onclick = event => {
    const b = event.target.closest('button[value]'); if (!b) return;
    dirty = true; markMonitorSegment(id,b.value); updateForm();
  };
  form.addEventListener('input', e => {
    dirty = true;
    if (e.target === empty && empty.checked) announce.checked = false;
    if (e.target === announce && announce.checked) empty.checked = false;
    updateForm();
  });
  form.addEventListener('change', () => { dirty = true; });
  guardEditor(dialog,byId('closeSchedule'),() => dirty,() => saving);
  dialog.addEventListener('close',() => { clearTimeout(timer); preview?.abort(); });
  form.onsubmit = async e => {
    e.preventDefault(); if (saving) return;
    saving = true; byId('saveSchedule').disabled = true;
    const task = getSpec();
    try {
      await api({op:editing ? 'update' : 'create',id:editing?.id,task});
      dirty = false; dialog.close(); notice('计划任务已保存'); await load();
    } catch (err) { setText('scheduleFeedback',err.message); }
    finally { saving = false; byId('saveSchedule').disabled = false; }
  };
  menu.onclick = async e => {
    const op = e.target.closest('button')?.value, t = selected;
    closeMenu(); anchor?.focus();
    if (op === 'edit' || op === 'copy') { editor(t, op === 'copy'); return; }
    if (op === 'delete' && !await confirmAction('删除计划任务？','删除「' + t.name + '」后，将不再按此规则执行。','删除任务',{danger:true})) return;
    if (op === 'delete' || op === 'run') change(() => api({op,id:t.id}));
  };
})();

if (typeof module !== 'undefined') module.exports = {scheduleDescription,scheduleRelative,scheduleSpec};
