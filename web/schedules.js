'use strict';

// 定时任务：做什么、什么时候、执行条件三件事。"等空服时"是唯一的空服概念：在线人数为 0 并持续 60 秒，停服也算。
const scheduleActions = {restart:'重启',backup:'备份',stop:'停服',start:'开服',command:'执行指令'};
const scheduleResults = {success:'成功',failed:'失败',skipped:'跳过',missed:'错过'};
const scheduleWaits = {'30m':'最多等 30 分钟','2h':'最多等 2 小时','24h':'最多等 1 天',next:'最多等到下一次'};
const dayLabels = '日一二三四五六';

// 写一行说明：没有内容时连同容器一起隐藏。运维区各页共用。
function opsNote(id, value) {
  const node = byId(id);
  if (node.textContent !== value) node.textContent = value;
  node.hidden = !value;
}
function scheduleDayLabel(date) {
  const [,month,day] = date.split('-');
  return Number(month) + ' 月 ' + Number(day) + ' 日';
}
function scheduleDescription(rule) {
  const clocks = (rule.times || []).join('、');
  if (rule.type === 'daily') return '每天 ' + clocks;
  if (rule.type === 'weekly') {
    const days = [1,2,3,4,5,6,0].filter(i => rule.weekdays?.includes(i));
    const key = days.join('');
    const label = key === '12345' ? '工作日' : key === '60' ? '周末' : days.length === 7 ? '每天' : '每周' + days.map(i => dayLabels[i]).join('、');
    return label + ' ' + clocks;
  }
  if (rule.type === 'interval') return '每 ' + rule.intervalHours + ' 小时，从 ' + scheduleDayLabel(rule.startAt.slice(0,10)) + ' ' + rule.startAt.slice(11,16) + ' 起';
  return '只在 ' + scheduleDayLabel(rule.at.slice(0,10)) + ' ' + rule.at.slice(11,16) + ' 执行一次';
}
function scheduleCondition(task) {
  if (task.emptyOnly) return '等空服时，' + (scheduleWaits[task.emptyWait] || scheduleWaits['30m']);
  if (task.announcements?.length) return '到点执行，提前公告';
  return '';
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
// 按面板时区读墙上时刻：一小时内用相对时间，其余用"今天 / 明天 / 几月几日"加时刻。
function scheduleWhen(at, nowIso) {
  if (!at) return '—';
  const left = Date.parse(at) - Date.parse(nowIso);
  if (left > 0 && left < 3600000) return scheduleRelative(at, Date.parse(nowIso));
  const day = at.slice(0,10), today = nowIso.slice(0,10);
  const shifted = delta => { const d = new Date(today + 'T00:00:00Z'); d.setUTCDate(d.getUTCDate() + delta); return d.toISOString().slice(0,10); };
  const label = day === today ? '今天' : day === shifted(1) ? '明天' : day === shifted(-1) ? '昨天' : scheduleDayLabel(day);
  return label + ' ' + at.slice(11,16);
}
// 面板时间 nowIso 之后至少 lead 毫秒的第一个整分钟，按 nowIso 的时区写成 YYYY-MM-DDTHH:MM。
function panelMinuteAfter(nowIso, lead = 30000) {
  const zone = /([+-])(\d{2}):(\d{2})$/.exec(nowIso);
  const offset = zone ? (zone[1] === '-' ? -1 : 1) * (Number(zone[2]) * 60 + Number(zone[3])) : 0;
  const target = Math.ceil((Date.parse(nowIso) + lead) / 60000) * 60000;
  return new Date(target + offset * 60000).toISOString().slice(0,16);
}
function scheduleSpec(task) {
  const {name,enabled,action,rule,commands,emptyOnly,emptyWait,announcements} = task;
  return {name,enabled,action,rule,commands,emptyOnly,emptyWait,announcements};
}
function scheduleFinished(task) {
  return task.rule?.type === 'once' && !task.enabled && !task.running && Boolean(task.last);
}

function scheduleRequirement(action, emptyOnly) {
  if (action === 'backup' && !hasCapability('worlds')) return '这个服务端不支持备份。';
  if (emptyOnly && (!hasCapability('worlds') || !hasCapability('players'))) return '这个服务端读不到在线人数，不能等空服时执行，请改成到点直接执行。';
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
// 日期下拉：今天起 60 天，额外保留原任务的日期；一次性任务可以选"现在"。
function scheduleDateChoices(today, keep, withNow) {
  const choices = withNow ? [['now','现在']] : [];
  const start = Date.parse(today + 'T00:00:00Z');
  const dates = Array.from({length:60}, (_, i) => new Date(start + i * 86400000).toISOString().slice(0,10));
  if (keep && normalizeScheduleDate(keep) && !dates.includes(keep)) dates.push(keep);
  dates.sort();
  for (const date of dates) {
    const index = Math.round((Date.parse(date + 'T00:00:00Z') - start) / 86400000);
    const week = '周' + dayLabels[new Date(date + 'T00:00:00Z').getUTCDay()];
    const prefix = index === 0 ? '今天，' : index === 1 ? '明天，' : '';
    choices.push([date, prefix + scheduleDayLabel(date) + ' ' + week]);
  }
  return choices;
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
  return '时间按面板所在时区 ' + zone + ' 显示';
}

if (typeof document !== 'undefined') (() => {
  const dialog = byId('scheduleEditor'), form = byId('scheduleForm'), menu = byId('scheduleMenu');
  const empty = byId('scheduleEmptyOnly'), atTime = byId('scheduleRunAtTime'), announce = byId('scheduleAnnounce');
  const clocks = byId('scheduleClocks'), days = byId('scheduleDays'), dayList = days.querySelector('div');
  const date = byId('scheduleDate'), clockAt = byId('scheduleTime'), addClock = byId('addScheduleClock'), hours = byId('scheduleHours');
  const rowParts = new Map();
  let editing, initialEnabled, poll, reading, timer, preview, saving = false, dirty = false, selected, anchor, clockNumber = 0;
  let serverNow, serverNowRead = 0, book = null;
  const current = () => hasPanelInstance() && !document.hidden && byId('workspace').dataset.view === 'schedules';
  // 面板当前时间：上次读取的面板时刻加上之后经过的时间，保留面板时区的偏移。
  const panelNow = () => {
    if (!serverNow) return new Date().toISOString();
    const zone = /(?:Z|[+-]\d{2}:\d{2})$/.exec(serverNow)?.[0] || 'Z';
    const shift = zone === 'Z' ? 0 : (zone[0] === '-' ? -1 : 1) * (Number(zone.slice(1,3)) * 60 + Number(zone.slice(4,6)));
    const at = Date.parse(serverNow) + (Date.now() - serverNowRead);
    return new Date(at + shift * 60000).toISOString().slice(0,19) + zone;
  };
  async function api(body, signal) {
    const request = body ? {method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)} : {};
    const r = await panelRequest('/api/schedules',{...request,signal});
    const data = await r.json();
    if (!r.ok) throw Object.assign(Error(data.error || '无法读取定时任务'),{fromPanel:true});
    return data;
  }
  async function readBook(signal) {
    const data = await api(null,signal);
    serverNow = data.now; serverNowRead = Date.now(); book = data;
    return data;
  }
  // 供备份页使用：读取任务、按面板时间安排一次性任务、取消、打开预设好的编辑器。
  window.scheduleBook = {
    read: readBook,
    latest: () => book,
    now: panelNow,
    async create(task) { const result = await api({op:'create',task}); await readBook().catch(() => {}); return result; },
    async remove(id) { const result = await api({op:'delete',id}); await readBook().catch(() => {}); return result; }
  };

  function closeMenu() {
    if (menu.matches(':popover-open')) menu.hidePopover();
    anchor?.setAttribute('aria-expanded','false');
  }
  function runHint(task) {
    const game = panelData?.game;
    let hint = scheduleRequirement(task.action,task.emptyOnly);
    if (task.running) hint = '任务正在执行。';
    else if (!connected) hint = '等待面板重新连接。';
    else if (game.processActive && !managed(game)) hint = '请先从面板接管服务端。';
    else if (task.action === 'start' && game.processActive) hint = '服务端已经在运行。';
    else if (!game.processActive && (task.action === 'command' || !task.emptyOnly && ['stop','restart'].includes(task.action))) hint = '服务端已停服，开服后才能执行。';
    return hint;
  }
  function openMenu(task, button) {
    closeMenu(); selected = task; anchor = button;
    const run = menu.querySelector('[value=run]'), hint = runHint(task);
    run.disabled = Boolean(hint); run.title = hint;
    menu.showPopover({source:button}); button.setAttribute('aria-expanded','true');
    positionPanelMenu(menu,button);
    menu.querySelector('[value=edit]').focus();
  }
  menu.addEventListener('toggle', () => { if (!menu.matches(':popover-open')) anchor?.setAttribute('aria-expanded','false'); });
  menu.onkeydown = e => {
    const buttons = [...menu.querySelectorAll('button:not(:disabled)')];
    if (e.key === 'Escape') { e.preventDefault(); closeMenu(); anchor?.focus(); }
    if (!['ArrowDown','ArrowUp'].includes(e.key)) return;
    e.preventDefault();
    buttons[(buttons.indexOf(document.activeElement) + (e.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length].focus();
  };
  // 立即执行会影响玩家时先说明后果；开服和备份不打扰。
  async function confirmRun(task) {
    const count = panelData?.game?.online ? panelData.game.count || 0 : 0;
    const people = count ? '在线的 ' + count + ' 位玩家会断开连接。' : '';
    if (task.action === 'restart') {
      return task.emptyOnly ? confirmAction('现在开始等空服重启？','玩家都下线满 60 秒后，服务端保存并重新开服。','开始等待') :
        confirmAction('立即重启服务端？',people + '服务端保存后重新开服，通常需要一两分钟。','立即重启',{danger:count > 0});
    }
    if (task.action === 'stop') {
      return task.emptyOnly ? confirmAction('现在开始等空服停服？','玩家都下线满 60 秒后，服务端保存并停服。','开始等待') :
        confirmAction('立即停服？',people + '服务端保存后停止，需要时再手动开服。','立即停服',{danger:count > 0});
    }
    if (task.action === 'command') {
      const lines = task.commands || [];
      return confirmAction('立即发送这些指令？',task.emptyOnly ? '玩家都下线满 60 秒后按顺序发送。' : '按顺序发送到控制台。','立即发送',
        {items:lines.slice(0,5).map(line => '/' + line).concat(lines.length > 5 ? ['另外 ' + (lines.length - 5) + ' 条'] : [])});
    }
    return true;
  }
  function makeRow(key) {
    const row = make('li',undefined,'task-row'), cell = make('div',undefined,'task-switch');
    const toggle = make('input',undefined,'task-toggle'), ended = make('span','已结束','task-ended');
    const main = make('div',undefined,'task-main'), title = make('div',undefined,'task-title'), name = make('strong'), badge = make('span','','task-badge');
    const meta = make('p','','task-meta'), last = make('p','','task-last'), next = make('div',undefined,'task-next');
    const nextLabel = make('small','下次'), nextValue = make('span'), more = make('button','⋯','ghost task-more');
    toggle.type = 'checkbox'; toggle.setAttribute('role','switch');
    more.type = 'button'; more.setAttribute('aria-haspopup','menu'); more.setAttribute('aria-expanded','false');
    title.append(name,badge); main.append(title,meta,last); next.append(nextLabel,nextValue); cell.append(toggle,ended);
    row.append(cell,main,next,more);
    row.dataset.key = key;
    rowParts.set(row,{toggle,ended,name,badge,meta,last,nextLabel,nextValue,more});
    return row;
  }
  function taskRow(task, nowIso, row) {
    row ||= makeRow('task:' + task.id);
    const {toggle,ended,name,badge,meta,last,nextLabel,nextValue,more} = rowParts.get(row);
    const finished = scheduleFinished(task);
    row.dataset.state = task.running ? 'running' : finished ? 'finished' : task.enabled ? 'enabled' : 'disabled';
    toggle.hidden = finished; ended.hidden = !finished;
    if (!toggle.hasAttribute('aria-busy')) toggle.checked = task.enabled;
    toggle.setAttribute('aria-label','启用「' + task.name + '」');
    toggle.onchange = () => setEnabled(task,toggle);
    putMonitorText(name,task.name);
    putMonitorText(badge,task.running ? (task.emptyOnly ? '等空服中' : '执行中') : '');
    badge.hidden = !task.running;
    putMonitorText(meta,[scheduleActions[task.action],scheduleDescription(task.rule),scheduleCondition(task)].filter(Boolean).join(' · '));
    const result = task.last;
    putMonitorText(last,result ? '上次' + scheduleResults[result.status] + ' · ' + scheduleWhen(result.at,nowIso) + (result.message && result.status !== 'success' ? ' · ' + result.message : '') : '');
    last.title = result?.message || '';
    last.dataset.status = result?.status || '';
    last.hidden = !result;
    nextLabel.hidden = !task.enabled || task.running || !task.nextAt;
    putMonitorText(nextValue,task.running || finished ? '' : task.enabled && task.nextAt ? scheduleWhen(task.nextAt,nowIso) : '已停用');
    nextValue.title = task.nextAt ? task.nextAt.slice(0,16).replace('T',' ') : '';
    more.setAttribute('aria-label','「' + task.name + '」的操作');
    more.onclick = () => openMenu(task,more);
    return row;
  }
  // 开关立即显示新状态，各任务独立保存，失败时退回并说明原因。
  async function setEnabled(task, toggle) {
    const enabled = toggle.checked;
    toggle.setAttribute('aria-busy','true'); toggle.disabled = true;
    try {
      await api({op:'update',id:task.id,task:{...scheduleSpec(task),enabled}});
      task.enabled = enabled;
    } catch (error) {
      toggle.checked = !enabled;
      notice(error.message,true);
    } finally {
      toggle.removeAttribute('aria-busy'); toggle.disabled = false;
      void load();
    }
  }
  function order(a, b) {
    if (Boolean(a.running) !== Boolean(b.running)) return a.running ? -1 : 1;
    if (a.enabled !== b.enabled) return a.enabled ? -1 : 1;
    if (a.enabled && a.nextAt && b.nextAt && a.nextAt !== b.nextAt) return Date.parse(a.nextAt) - Date.parse(b.nextAt);
    return a.name.localeCompare(b.name,'zh-CN');
  }
  function render(d) {
    const live = d.tasks.filter(t => !scheduleFinished(t)).sort(order), done = d.tasks.filter(scheduleFinished);
    for (const [listId, tasks] of [['scheduleRows',live],['scheduleDoneRows',done]]) {
      const list = byId(listId), existing = new Map(Array.from(list.children, row => [row.dataset.key,row]));
      syncMonitorRows(list,tasks.map(t => taskRow(t,d.now,existing.get('task:' + t.id))));
    }
    byId('scheduleEmpty').hidden = Boolean(d.tasks.length);
    byId('scheduleTable').hidden = !live.length;
    byId('scheduleDone').hidden = !done.length;
  }
  async function load() {
    clearTimeout(poll); reading?.abort();
    // 离开本页（例如浏览器后退）时收起编辑器，不让隐藏的弹窗挡住其他页面。
    if (byId('workspace').dataset.view !== 'schedules' && dialog.open && !saving) dialog.close();
    if (!current()) { closeMenu(); return; }
    const params = new URLSearchParams(location.hash.split('?')[1]);
    const req = new AbortController(); reading = req;
    try {
      const d = await readBook(req.signal);
      if (req.signal.aborted || !current()) return;
      setText('scheduleZone',scheduleZoneHint(d.timezone,[d.now,...d.tasks.map(t => t.nextAt).filter(Boolean)]));
      opsNote('scheduleStatus','');
      byId('newSchedule').disabled = false;
      render(d);
      if (scheduleActions[params.get('new')] && !dialog.open) {
        window.history.replaceState(null,'','#schedules');
        editor(null,false,params.get('new'));
      }
    } catch (error) {
      if (!req.signal.aborted) opsNote('scheduleStatus',error.fromPanel ? error.message : '暂时读不到定时任务，稍后自动重试。');
    } finally { if (reading === req && current()) poll = setTimeout(load,5000); }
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
    const remove = make('button','×','ghost'); remove.type = 'button'; remove.title = '删除这个时刻';
    const nameRemove = () => {
      const value = (normalizeScheduleTime(input.value) || input.value).trim();
      remove.setAttribute('aria-label', value ? '删除时刻 ' + value : '删除空白时刻');
    };
    input.addEventListener('input',nameRemove); nameRemove();
    remove.onclick = () => {
      const next = (row.nextElementSibling || row.previousElementSibling)?.querySelector('input') || addClock;
      row.remove(); dirty = true; updateForm(); next.focus();
    };
    chip.append(input,remove); row.append(chip,error); clocks.append(row); return input;
  }
  function validateField(input, finish) {
    const value = normalizeScheduleTime(input.value);
    const message = value ? '' : '请输入 00:00 到 23:59 之间的时刻';
    if (finish && value) input.value = value;
    input.setCustomValidity(message);
    if (message) input.setAttribute('aria-invalid','true');
    else input.removeAttribute('aria-invalid');
    setText(input.getAttribute('aria-describedby'),message);
    return Boolean(value);
  }
  for (const i of [1,2,3,4,5,6,0]) {
    const label = make('label',undefined,'ops-day'), cb = make('input');
    cb.type = 'checkbox'; cb.value = i; label.append(cb,make('span',dayLabels[i]));
    label.setAttribute('aria-label','周' + dayLabels[i]);
    dayList.append(label);
  }
  const hourValue = () => Math.min(24,Math.max(1,Math.round(Number(hours.value)) || 6));
  function getRule() {
    const type = monitorSegmentValue('scheduleRule');
    if (type === 'interval' || type === 'once') {
      const day = date.value;
      if (type === 'once' && day === 'now') return {type,at:panelMinuteAfter(panelNow())};
      const time = normalizeScheduleTime(clockAt.value);
      if (!normalizeScheduleDate(day || '') || !time) return null;
      const at = day + 'T' + time;
      return type === 'once' ? {type,at} : {type,intervalHours:hourValue(),startAt:at};
    }
    const times = [...clocks.querySelectorAll('input')].map(i => normalizeScheduleTime(i.value));
    if (!times.length || times.includes('')) return null;
    if (type === 'daily') return {type,times};
    const weekdays = [...days.querySelectorAll(':checked')].map(i => Number(i.value));
    return weekdays.length ? {type,times,weekdays} : null;
  }
  function getSpec() {
    const action = monitorSegmentValue('scheduleAction');
    const spec = {action,enabled:initialEnabled,name:byId('scheduleName').value.trim(),rule:getRule()};
    if (action === 'command') spec.commands = byId('scheduleCmd').value.split(/\r?\n/).map(s => s.trim()).filter(Boolean);
    if (action !== 'start' && empty.checked) { spec.emptyOnly = true; spec.emptyWait = byId('scheduleWait').value; }
    else if (['stop','restart'].includes(action) && announce.checked) {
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
      byId('schedulePreviewTitle').hidden = true;
      return;
    }
    const request = new AbortController(); preview = request;
    timer = setTimeout(async () => {
      if (!dialog.open) return;
      try {
        const d = await api({op:'preview',task:{rule}},request.signal);
        if (request.signal.aborted) return;
        const labels = Array.isArray(d.labels) ? d.labels : [];
        byId('schedulePreviewTitle').hidden = !labels.length;
        byId('schedulePreviewTitle').textContent = rule.type === 'once' ? '执行时间' : '接下来';
        byId('schedulePreview').replaceChildren(...labels.map(label => make('li',label)));
        setText('schedulePreviewZone',scheduleZoneHint(d.timezone,[serverNow,...(d.times || [])]));
        setText('schedulePreviewHint',labels.length ? '' : rule.type === 'once' ? '这个时间已经过去，请选择以后的时间。' : '按这个规则不会再执行。');
      } catch (err) {
        if (request.signal.aborted) return;
        byId('schedulePreview').replaceChildren(); byId('schedulePreviewTitle').hidden = true;
        setText('schedulePreviewHint',err.fromPanel ? err.message : '暂时无法预览执行时间。');
      }
    },180);
  }
  // 默认选明天；prefer 在新列表里还存在时保留它。
  function fillDates(keep, prefer) {
    const type = monitorSegmentValue('scheduleRule'), today = panelNow().slice(0,10);
    const choices = scheduleDateChoices(today,keep,type === 'once');
    date.replaceChildren(...choices.map(([value,label]) => new Option(label,value)));
    date.value = choices.some(([value]) => value === prefer) ? prefer : choices[type === 'once' ? 2 : 1][0];
  }
  function updateForm() {
    const action = monitorSegmentValue('scheduleAction'), type = monitorSegmentValue('scheduleRule');
    const repeating = type === 'daily' || type === 'weekly', power = ['restart','stop'].includes(action);
    days.hidden = type !== 'weekly';
    const noDay = type === 'weekly' && !days.querySelector(':checked');
    setText('scheduleDaysError',noDay ? '请至少选一天' : '');
    byId('scheduleTimes').hidden = !repeating;
    setText('scheduleClocksError',repeating && !clocks.children.length ? '请至少添加一个时刻' : '');
    byId('scheduleHoursLabel').hidden = type !== 'interval';
    byId('scheduleAtLabel').hidden = repeating;
    setText('scheduleAtCaption',type === 'once' ? '日期' : '从哪天开始');
    byId('scheduleTimeLabel').hidden = type === 'once' && date.value === 'now';
    byId('scheduleCmdLabel').hidden = action !== 'command';
    byId('scheduleCondition').hidden = action === 'start';
    if (action === 'start') empty.checked = false;
    if (!empty.checked) atTime.checked = true;
    if (!power) announce.checked = false;
    byId('scheduleAnnounceOption').hidden = !power || empty.checked;
    byId('scheduleMessageLabel').hidden = !announce.checked;
    byId('scheduleWaitLabel').hidden = !empty.checked;
    setText('scheduleRunAtTimeHint',power ? '时间一到就执行，在线玩家会断开' : '时间一到就执行，不管有没有玩家在线');
    const wait = byId('scheduleWait');
    wait.querySelector('[value=next]').disabled = type === 'once';
    if (type === 'once' && wait.value === 'next') wait.value = '24h';
    byId('scheduleMessage').placeholder = '服务器将在 {剩余} 后' + scheduleActions[action];
    paintScheduleSupport();
    updatePreview();
  }
  function paintScheduleSupport() {
    const action = monitorSegmentValue('scheduleAction');
    const backup = byId('scheduleAction').querySelector('[value=backup]');
    backup.disabled = !hasCapability('worlds');
    backup.hidden = backup.disabled && action !== 'backup';
    // 已存任务仍显示原条件，只有用户明确改掉时才放开空服限制。
    byId('scheduleEmptyOption').hidden = action === 'start' || !empty.checked && Boolean(scheduleRequirement(action,true));
    const hint = scheduleRequirement(action,empty.checked);
    opsNote('scheduleSupportHint',hint);
    const noDay = monitorSegmentValue('scheduleRule') === 'weekly' && !days.querySelector(':checked');
    byId('saveSchedule').disabled = saving || Boolean(hint) || noDay;
  }
  function editor(task, copy = false, preset = '') {
    closeMenu();
    editing = copy ? null : task;
    initialEnabled = copy ? true : task?.enabled ?? true;
    const rule = task?.rule || {type:'daily',times:['04:00']};
    setText('scheduleEditorTitle',copy ? '复制任务' : task ? '编辑任务' : '新建任务');
    markMonitorSegment('scheduleAction',task?.action || (scheduleActions[preset] ? preset : 'backup'));
    markMonitorSegment('scheduleRule',rule.type);
    byId('scheduleName').value = task ? task.name + (copy ? ' 副本' : '') : '';
    empty.checked = Boolean(task?.emptyOnly); atTime.checked = !empty.checked;
    announce.checked = Boolean(task?.announcements?.length);
    byId('scheduleWait').value = task?.emptyWait || '30m';
    byId('scheduleMessage').value = task?.announcements?.[0]?.message || '';
    byId('scheduleCmd').value = (task?.commands || []).join('\n');
    hours.value = String(rule.intervalHours || 6);
    const stamp = rule.startAt || rule.at || '';
    fillDates(stamp.slice(0,10),stamp.slice(0,10));
    clockAt.value = stamp.slice(11,16) || '04:00';
    validateField(clockAt,true);
    clocks.replaceChildren(); (rule.times?.length ? rule.times : ['04:00']).forEach(clock);
    for (const cb of days.querySelectorAll('input')) cb.checked = (rule.weekdays || [1,2,3,4,5,6,0]).includes(Number(cb.value));
    setText('scheduleFeedback',''); setText('schedulePreviewHint',''); byId('schedulePreview').replaceChildren();
    setText('schedulePreviewZone',byId('scheduleZone').textContent);
    dirty = false; dialog.showModal(); updateForm(); byId('scheduleName').focus();
  }
  window.scheduleBook.open = preset => editor(null,false,preset);
  byId('newSchedule').onclick = byId('emptyNewSchedule').onclick = () => editor(null);
  addClock.onclick = () => { const input = clock(''); dirty = true; updateForm(); input.focus(); };
  for (const id of ['scheduleAction','scheduleRule']) byId(id).onclick = event => {
    const b = event.target.closest('button[value]'); if (!b) return;
    dirty = true; markMonitorSegment(id,b.value);
    if (id === 'scheduleRule') fillDates('',date.value);
    updateForm();
  };
  const stepHours = direction => { hours.value = String(Math.min(24,Math.max(1,hourValue() + direction))); dirty = true; updateForm(); };
  byId('scheduleHoursDown').onclick = () => stepHours(-1);
  byId('scheduleHoursUp').onclick = () => stepHours(1);
  hours.addEventListener('change',() => { hours.value = String(hourValue()); });
  date.addEventListener('change',() => { dirty = true; updateForm(); });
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
    updateForm();
  });
  form.addEventListener('focusout', e => {
    if (e.target.matches('.schedule-time') && !e.target.matches(':disabled')) validateField(e.target,true);
  });
  form.addEventListener('keydown', e => {
    const input = e.target;
    if (input === hours && ['ArrowUp','ArrowDown'].includes(e.key)) { e.preventDefault(); stepHours(e.key === 'ArrowUp' ? 1 : -1); return; }
    if (!input.matches('.schedule-time') || !['ArrowUp','ArrowDown'].includes(e.key)) return;
    e.preventDefault();
    const divider = input.value.indexOf(':'), byHour = input.selectionStart <= (divider < 0 ? 2 : divider);
    const value = stepScheduleTime(input.value,byHour,e.key === 'ArrowUp' ? 1 : -1);
    if (!value) return;
    input.value = value; input.setSelectionRange(byHour ? 0 : 3,byHour ? 2 : 5);
    input.dispatchEvent(new Event('input',{bubbles:true}));
  });
  form.addEventListener('change', () => { dirty = true; });
  guardEditor(dialog,byId('closeSchedule'),() => dirty,() => saving);
  byId('cancelSchedule').onclick = () => byId('closeSchedule').click();
  dialog.addEventListener('close',() => { clearTimeout(timer); preview?.abort(); });
  form.onsubmit = async e => {
    e.preventDefault(); if (byId('saveSchedule').disabled) return;
    const fields = [...form.querySelectorAll('.schedule-time')].filter(input => !input.closest('[hidden]'));
    const invalid = fields.filter(input => !validateField(input,true));
    if (invalid.length) { invalid[0].focus(); return; }
    if (!getRule()) { (monitorSegmentValue('scheduleRule') === 'weekly' ? dayList.querySelector('input') : addClock).focus(); return; }
    if (!form.reportValidity()) return;
    saving = true; byId('saveSchedule').disabled = true;
    const task = getSpec();
    try {
      await api({op:editing ? 'update' : 'create',id:editing?.id,task});
      dirty = false; dialog.close(); notice(editing ? '任务已保存' : '已新建任务「' + (task.name || scheduleActions[task.action]) + '」'); await load();
    } catch (err) { setText('scheduleFeedback',err.fromPanel ? err.message : '保存失败，请再试一次。'); }
    finally { saving = false; paintScheduleSupport(); }
  };
  menu.onclick = async e => {
    const op = e.target.closest('button')?.value, t = selected;
    if (!op) return;
    closeMenu(); anchor?.focus();
    if (op === 'edit' || op === 'copy') { editor(t, op === 'copy'); return; }
    if (op === 'delete' && !await confirmAction('删除任务「' + t.name + '」？','删除后不再按这个规则执行，正在等待的这一次也会取消。','删除任务',{danger:true})) return;
    if (op === 'run' && !await confirmRun(t)) return;
    try {
      const result = await api({op,id:t.id});
      notice(op === 'run' ? (t.emptyOnly ? '已开始等空服' : '已开始执行「' + t.name + '」') : result.message || '任务已删除');
    } catch (error) { notice(error.message,true); }
    finally { void load(); }
  };
  byId('clearScheduleDone').onclick = async event => {
    const button = event.currentTarget, ids = (book?.tasks || []).filter(scheduleFinished).map(t => t.id);
    if (!ids.length || button.disabled) return;
    button.disabled = true;
    try {
      for (const id of ids) await api({op:'delete',id});
      notice('已清除 ' + ids.length + ' 个已结束的任务');
    } catch (error) { notice(error.message,true); }
    finally { button.disabled = false; void load(); }
  };
})();

if (typeof module !== 'undefined') module.exports = {scheduleDescription,scheduleCondition,scheduleRelative,scheduleWhen,panelMinuteAfter,
  scheduleSpec,scheduleFinished,scheduleTimeDraft,normalizeScheduleTime,normalizeScheduleDate,stepScheduleTime,scheduleDateChoices,scheduleZoneHint};
