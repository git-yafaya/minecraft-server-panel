'use strict';

// 概览的联机入口卡：地址、复制、连通情况和关联隧道的状态都在同一行，右上角「编辑」直接打开编辑弹窗。
const relayStates = {connected:['隧道已连接','ok'], running:['隧道运行中','ok'], unverified:['隧道状态未知','']};

// 入口行的状态文字。停服时不探测，也不把探测失败说成故障。
function routeReading({online, probing, result}) {
  if (!online) return {text:'开服后检测', state:'idle'};
  if (!result) return {text:probing ? '检测中' : '待检测', state:'idle'};
  if (result.online) return {text:Number.isFinite(result.ms) ? result.ms + ' ms' : '可连接', state:'up'};
  return {text:result.identityMismatch ? '地址指向了别的服务端' : '连不上', state:'down'};
}
function relayStatus(relay, detected, supported) {
  if (!relay || supported === false) return null;
  const client = detected.find(item => item.id === relay);
  if (!client) return {text:'隧道未运行', state:'down'};
  const [text,state] = relayStates[client.state] || ['隧道状态未知',''];
  return {text,state};
}

if (typeof document !== 'undefined') (() => {
  const list = byId('entryList'), dialog = byId('entryDialog'), drafts = byId('entryDrafts');
  const feedback = byId('entryFeedback'), edit = byId('editEntries');
  const rows = new Map();
  const probeNote = /经公网入口往返.*每分钟更新/;
  let settings, draftRevision, originalDraft, saving = false, pollTimer, requestNumber = 0;
  let view = '', probeEnabled = false, detected = [], relayChoicesKey = '', supportsRelays, serverOnline = false;

  const clock = at => new Date(at).toLocaleTimeString('zh-CN', {hour12:false});
  const isOnline = () => Boolean(panelData?.game?.online);
  async function copyAddress(row) {
    const text = row.address.textContent;
    try { await navigator.clipboard.writeText(text); }
    catch {
      const range = document.createRange(), selection = window.getSelection();
      range.selectNodeContents(row.address); selection.removeAllRanges(); selection.addRange(range);
      if (!document.execCommand('copy')) {
        notice('地址已选中，可按 ⌘C 或 Ctrl+C 复制', true);
        return;
      }
      selection.removeAllRanges();
    }
    notice('已复制联机地址');
  }
  function createRow(entry) {
    const el = make('div', undefined, 'entry-row'), caption = make('div', undefined, 'entry-caption');
    const row = {el, name:make('strong'), provider:make('span','','ops-tag'), relay:make('span','','entry-relay-state'),
      address:make('code'), copy:make('button','复制','ghost entry-copy'), reading:make('button','','ghost entry-reading probe'),
      note:make('p', '', 'entry-note'), abort:new AbortController(), timer:0, result:null, probing:false};
    el.dataset.route = entry.id;
    row.copy.type = row.reading.type = 'button';
    caption.append(row.name, row.provider, row.relay);
    el.append(caption, row.address, row.copy, row.reading, row.note);
    row.copy.onclick = () => copyAddress(row);
    row.reading.onclick = () => { void measure(row, true); if (!row.relay.hidden) void load(true); };
    return row;
  }
  function paintRow(row) {
    const reading = routeReading({online:serverOnline, probing:row.probing, result:row.result});
    putMonitorText(row.reading, reading.text);
    row.reading.dataset.state = reading.state;
    row.reading.disabled = !serverOnline || row.probing;
    const checked = row.result?.checked ? '检测于 ' + clock(row.result.checked) + '。' : '';
    row.reading.title = !serverOnline ? '服务端开着时，面板每分钟测一次从本机到这个地址的延迟。' :
      reading.state === 'down' ? (row.result?.error || '这个地址暂时连不上') + '。点击重新检测。' : checked + '面板主机到这个地址的延迟，点击重新检测。';
    row.reading.setAttribute('aria-label', '「' + row.name.textContent + '」的连接情况：' + reading.text + (row.reading.disabled ? '' : '，点击重新检测'));
    row.reading.hidden = !probeEnabled;
    const reason = serverOnline && reading.state === 'down' ? row.result?.error || '' : '';
    putMonitorText(row.note, [row.note.dataset.entry, reason].filter(Boolean).join(' · '));
    row.note.hidden = !row.note.textContent;
  }
  async function measure(row, force) {
    const signal = row.abort.signal;
    if (!view || !probeEnabled || !serverOnline || row.probing || signal.aborted) return;
    clearTimeout(row.timer);
    row.probing = true; paintRow(row);
    try {
      const r = await panelRequest('/api/probe', {method:'POST', headers:{'Content-Type':'application/json'},
        body:JSON.stringify({route:row.el.dataset.route, force}), signal});
      const data = await r.json();
      if (signal.aborted) return;
      if (!r.ok) throw new Error(data.error || '没有收到检测结果，请重试');
      if (data.address !== row.address.textContent) { void load(); return; }
      row.result = {online:data.online, ms:Number.isFinite(data.ms) ? Math.round(data.ms) : null, identityMismatch:data.identityMismatch,
        error:data.online ? '' : data.error || '', checked:data.checked};
    } catch (error) {
      if (!signal.aborted) row.result = {online:false, error:error.message, checked:Date.now()};
    } finally {
      if (!signal.aborted) {
        row.probing = false; paintRow(row);
        row.timer = setTimeout(() => measure(row, false), 60000);
      }
    }
  }
  function paintRelays() {
    for (const row of rows.values()) {
      const entry = settings?.entries.find(e => e.id === row.el.dataset.route);
      const status = relayStatus(entry?.relay, detected, supportsRelays);
      putMonitorText(row.relay, status?.text || '');
      row.relay.dataset.state = status?.state || '';
      row.relay.hidden = !status;
    }
  }
  function applySettings(next) {
    if (settings && next.revision <= settings.revision) return;
    settings = next;
    setText('routes-title', next.title || '联机入口');
    // 旧版本写进说明里的测速说明已由行内提示代替。
    opsNote('entryNotice', probeNote.test(next.note) ? '' : next.note || '');
    for (const [id, row] of rows) {
      if (!next.entries.some(e => e.id === id && e.address === row.address.textContent)) {
        row.abort.abort(); clearTimeout(row.timer); row.el.remove(); rows.delete(id);
      }
    }
    list.querySelector('.entry-empty')?.remove();
    list.querySelector('.hint')?.remove();
    if (!next.entries.length) {
      const box = make('div', undefined, 'entry-empty'), add = make('button', '添加入口');
      add.type = 'button';
      add.onclick = () => openEditor(true);
      box.append(make('p', '还没有联机入口。填上服务端地址，朋友照着就能连进来。'), add);
      list.append(box);
    }
    next.entries.forEach((entry, i) => {
      const existing = rows.get(entry.id), row = existing || createRow(entry);
      row.address.textContent = entry.address;
      row.name.textContent = entry.name;
      putMonitorText(row.provider, entry.provider || ''); row.provider.hidden = !entry.provider;
      row.note.dataset.entry = probeNote.test(entry.note) ? '' : entry.note || '';
      row.copy.setAttribute('aria-label', '复制「' + entry.name + '」的联机地址');
      if (list.children[i] !== row.el) list.insertBefore(row.el, list.children[i] || null);
      paintRow(row);
      if (!existing) { rows.set(entry.id, row); void measure(row, false); }
    });
    paintRelays();
    edit.disabled = false;
  }

  function relayName(client, index) {
    const names = {tencent:'腾讯云隧道', sakura:'Sakura 隧道', frpc:'frp 隧道'};
    return client.name || names[client.id] || '本机隧道 ' + (index + 1);
  }
  function fillRelayChoices(relay, selected) {
    const choices = detected.map((client, i) => new Option(relayName(client, i), client.id));
    // 隧道可能在编辑期间断开，草稿保留原关联，也允许主动解除。
    if (selected && !detected.some(client => client.id === selected)) {
      choices.push(new Option('原来关联的隧道（现在没有运行）', selected));
    }
    relay.replaceChildren(new Option('不关联',''), ...choices);
    relay.value = selected;
    relay.closest('label').hidden = !choices.length;
  }
  function drawFrp(frp) {
    detected = (frp?.clients || []).filter(client =>
      client.pids?.length || ['connected','running','unverified'].includes(client.state));
    const choices = JSON.stringify(detected.map((client, i) => [client.id, relayName(client, i)]));
    if (choices !== relayChoicesKey) {
      relayChoicesKey = choices;
      if (dialog.open) for (const relay of drafts.querySelectorAll('[name=relay]')) fillRelayChoices(relay, relay.value);
    }
    paintRelays();
  }
  // 只有入口关联了隧道、或正在编辑时才检测本机隧道，平时不多跑一次进程扫描。
  const wantsRelays = () => supportsRelays !== false && (dialog.open || Boolean(settings?.entries.some(entry => entry.relay)));
  async function load(force = false) {
    clearTimeout(pollTimer);
    if (!view) return false;
    if (isOnline() !== serverOnline) window.updateRoutesView();
    const number = ++requestNumber;
    let ok = false, follow = false;
    try {
      const query = wantsRelays() ? (force ? '?refresh=1' : '') : '?frp=0';
      const r = await panelRequest('/api/routes' + query);
      if (!r.ok) throw new Error('无法读取联机入口');
      const data = await r.json();
      if (number !== requestNumber) return false;
      supportsRelays = data.frpSupported;
      applySettings(data.settings);
      if (data.frp || supportsRelays === false) drawFrp(supportsRelays === false ? null : data.frp);
      // 第一次读到入口才知道有没有关联隧道，需要时马上补一次隧道检测。
      follow = !data.frp && wantsRelays();
      ok = true;
    } catch {
      if (number !== requestNumber) return false;
      if (!settings) list.replaceChildren(make('p', '暂时读不到联机入口，稍后自动重试。', 'hint'));
    } finally {
      if (number === requestNumber && view) pollTimer = setTimeout(load, follow ? 0 : 10000);
    }
    return ok;
  }

  function appendDraft(entry) {
    const field = byId('entryTemplate').content.firstElementChild.cloneNode(true);
    field.querySelector('[name=address]').placeholder = profile?.edition === 'bedrock' ? 'mc.example.com:19132' : 'mc.example.com:25565';
    field.dataset.id = entry.id;
    drafts.append(field);
    fillRelayChoices(field.querySelector('[name=relay]'), entry.relay || '');
    for (const input of field.querySelectorAll('[name]')) input.value = entry[input.getAttribute('name')] || '';
    const name = field.querySelector('[name=name]'), remove = field.querySelector('.remove-entry');
    const setLabel = () => {
      field.querySelector('legend').textContent = name.value.trim() || '新入口';
      remove.setAttribute('aria-label', '移除「' + (name.value.trim() || '新入口') + '」');
    };
    name.oninput = setLabel;
    setLabel();
    remove.onclick = () => {
      const next = field.nextElementSibling || field.previousElementSibling;
      field.remove(); updateEntryDirty(); (next?.querySelector('[name=address]') || byId('addEntry')).focus();
    };
    return field.querySelector('[name=address]');
  }
  function readDraft() {
    const entries = Array.from(drafts.children, field => {
      const entry = {id:field.dataset.id};
      for (const input of field.querySelectorAll('[name]')) entry[input.getAttribute('name')] = input.value.trim();
      return entry;
    });
    return {revision:draftRevision, title:byId('editEntryTitle').value.trim(), note:byId('editEntryNote').value.trim(), entries};
  }
  function entryDirty() { return JSON.stringify(readDraft()) !== originalDraft; }
  function updateEntryDirty() {
    byId('entryForm').dataset.dirty = String(dialog.open && entryDirty());
    syncUnloadGuard();
  }
  byId('entryForm').addEventListener('input',updateEntryDirty);
  byId('entryForm').addEventListener('change',updateEntryDirty);
  function fillEditor() {
    draftRevision = settings.revision;
    byId('editEntryTitle').value = settings.title;
    byId('editEntryNote').value = probeNote.test(settings.note) ? '' : settings.note;
    drafts.replaceChildren();
    settings.entries.forEach(appendDraft);
    feedback.textContent = '';
    byId('reloadEntries').hidden = true;
    originalDraft = JSON.stringify(readDraft());
    updateEntryDirty();
  }
  function openEditor(addFirst = false) {
    if (!settings) return;
    fillEditor(); dialog.showModal();
    if (addFirst || !settings.entries.length) { appendDraft({id:crypto.randomUUID()}).focus(); updateEntryDirty(); }
    if (supportsRelays !== false) void load(true);
  }
  edit.onclick = () => openEditor();
  guardEditor(dialog, byId('closeEntries'), entryDirty, () => saving);
  dialog.onclose = () => { if (!dialog.open) { updateEntryDirty(); edit.focus(); } };
  byId('addEntry').onclick = () => { appendDraft({id:crypto.randomUUID()}).focus(); updateEntryDirty(); };
  byId('reloadEntries').onclick = async () => {
    if (entryDirty() && !await confirmAction('载入别处保存的最新设置？', '本次修改会被放弃。', '放弃修改并载入', {danger:true})) return;
    if (await load()) fillEditor();
    else feedback.textContent = '读取失败，请再试一次。';
  };
  byId('entryForm').onsubmit = async event => {
    event.preventDefault();
    if (saving) return;
    const body = readDraft();
    saving = true;
    dialog.querySelector('.entry-editor-body').inert = true;
    byId('closeEntries').disabled = byId('reloadEntries').disabled = byId('saveEntries').disabled = true;
    byId('saveEntries').textContent = '正在保存……';
    byId('saveEntries').setAttribute('aria-busy','true');
    feedback.textContent = '';
    try {
      const r = await panelRequest('/api/routes', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body)});
      const result = await r.json();
      if (!r.ok) {
        byId('reloadEntries').hidden = r.status !== 409;
        throw new Error(r.status === 409 ? '入口刚在别处改过，可以载入最新设置后再改。' : result.error || '保存失败');
      }
      applySettings(result);
      dialog.close(); notice('联机入口已保存');
      void load();
    } catch (error) {
      feedback.textContent = error.message;
    } finally {
      saving = false;
      byId('saveEntries').textContent = '保存';
      byId('saveEntries').removeAttribute('aria-busy');
      dialog.querySelector('.entry-editor-body').inert = false;
      byId('closeEntries').disabled = byId('reloadEntries').disabled = byId('saveEntries').disabled = false;
    }
  };
  window.updateRoutesView = () => {
    const page = byId('workspace').dataset.view;
    if (page !== 'overview' && dialog.open && !saving) dialog.close();
    const next = hasPanelInstance() && !document.hidden && profile !== undefined && page === 'overview' ? page : '';
    const canProbe = hasCapability('routesProbe'), online = isOnline();
    if (view === next && probeEnabled === canProbe && serverOnline === online) return;
    const restartProbes = Boolean(view) !== Boolean(next) || probeEnabled !== canProbe || serverOnline !== online;
    const reload = view !== next;
    view = next;
    probeEnabled = canProbe;
    serverOnline = online;
    if (restartProbes) for (const row of rows.values()) {
      clearTimeout(row.timer);
      row.abort.abort();
      row.abort = new AbortController();
      row.probing = false;
      if (!serverOnline) row.result = null;
      paintRow(row);
      if (view && probeEnabled && serverOnline) void measure(row, false);
    }
    if (reload) { clearTimeout(pollTimer); requestNumber++; if (view) void load(); }
  };
  document.addEventListener('visibilitychange', window.updateRoutesView);
  // 开服、停服或换了服务端类型后，一秒内切换入口行的检测状态。
  setInterval(() => { if (view && (isOnline() !== serverOnline || hasCapability('routesProbe') !== probeEnabled)) window.updateRoutesView(); }, 1000);
  window.updateRoutesView();
})();

if (typeof module !== 'undefined') module.exports = {routeReading, relayStatus};
