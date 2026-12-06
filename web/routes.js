'use strict';

(() => {
  const list = byId('entryList'), dialog = byId('entryDialog'), drafts = byId('entryDrafts');
  const feedback = byId('entryFeedback'), refresh = byId('refreshFrp');
  const relayDetails = refresh.closest('details');
  const clients = {tencent:'自建 frpc', sakura:'樱花 frpc'};
  const rows = new Map();
  let settings, draftRevision, originalDraft, saving = false, pollTimer, requestNumber = 0;
  let active = false, probeEnabled = false;

  const clock = at => new Date(at).toLocaleTimeString('zh-CN', {hour12:false});
  const button = text => { const b = make('button', text); b.type = 'button'; return b; };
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
    notice('已复制' + entryLabel(row.name.textContent) + ' · ' + text);
  }
  function createRow(entry) {
    const el = make('div', undefined, 'address'), caption = make('span');
    const row = {el, name:make('strong'), provider:make('span'), address:make('code'), copy:button('复制'),
      probe:button('测速'), reading:make('small', '等待检测', 'reading'), note:make('p', '', 'entry-note'),
      abort:new AbortController(), timer:0};
    el.dataset.route = entry.id;
    row.probe.className = 'probe';
    row.reading.setAttribute('role', 'status');
    caption.append(row.name, row.provider);
    el.append(caption, row.address, row.copy, row.probe, row.note, row.reading);
    row.copy.onclick = () => copyAddress(row);
    row.probe.onclick = () => measure(row, true);
    return row;
  }
  async function measure(row, force) {
    const signal = row.abort.signal;
    if (!active || !probeEnabled || row.probe.disabled || signal.aborted) return;
    clearTimeout(row.timer);
    row.probe.disabled = true;
    row.reading.dataset.state = '';
    row.reading.textContent = '正在检测游戏入口…';
    try {
      const r = await panelRequest('/api/probe', {method:'POST', headers:{'Content-Type':'application/json'},
        body:JSON.stringify({route:row.el.dataset.route, force}), signal});
      const data = await r.json();
      if (signal.aborted) return;
      if (!r.ok) throw new Error(data.error || '未收到测速结果');
      if (data.address !== row.address.textContent) {
        row.reading.textContent = '入口地址已更新，正在同步…';
        void load();
        return;
      }
      row.reading.dataset.state = data.online ? 'up' : 'down';
      row.reading.textContent = (data.online ? '可达 · ' + data.ms + ' ms' : '不通 · ' + data.error) + ' · ' + clock(data.checked);
    } catch (error) {
      if (!signal.aborted) row.reading.textContent = '检测未完成 · ' + error.message;
    } finally {
      if (!signal.aborted) {
        row.probe.disabled = false;
        row.timer = setTimeout(() => measure(row, false), 60000);
      }
    }
  }
  function applySettings(next) {
    if (settings && next.revision <= settings.revision) return;
    settings = next;
    byId('routes-title').textContent = next.title;
    byId('entryNotice').textContent = next.note;
    byId('entryNotice').hidden = !next.note;
    for (const [id, row] of rows) {
      if (!next.entries.some(e => e.id === id && e.address === row.address.textContent)) {
        row.abort.abort(); clearTimeout(row.timer); row.el.remove(); rows.delete(id);
      }
    }
    list.querySelector('.hint')?.remove();
    if (!next.entries.length) list.append(make('p', '还没有联机入口，可点「编辑入口」添加。', 'hint'));
    next.entries.forEach((entry, i) => {
      const existing = rows.get(entry.id), row = existing || createRow(entry);
      row.address.textContent = entry.address;
      row.name.textContent = entry.name;
      row.provider.textContent = entry.provider ? ' · ' + entry.provider : '';
      row.note.textContent = entry.note; row.note.hidden = !entry.note;
      row.copy.setAttribute('aria-label', '复制' + entryLabel(entry.name) + '地址');
      row.probe.setAttribute('aria-label', '测速' + entryLabel(entry.name));
      if (list.children[i] !== row.el) list.insertBefore(row.el, list.children[i] || null);
      row.probe.hidden = row.reading.hidden = !probeEnabled;
      if (!existing) { rows.set(entry.id, row); void measure(row, false); }
    });
    byId('editEntries').disabled = false;
  }

  function drawFrp(frp) {
    const stateText = {connected:'已连接', running:'运行中，未见对外 TCP', stopped:'未运行', unknown:'未能读取进程', unverified:'运行中，连接状态未知'};
    const items = frp.clients.map(client => {
      const item = make('li'), name = make('strong', clients[client.id]);
      const state = make('span', stateText[client.state] || '状态未知', 'frp-state');
      state.dataset.state = client.state;
      const entry = settings.entries.find(e => e.relay === client.id);
      if (entry) name.append(make('small', ' · ' + entry.name));
      item.append(name, state);
      if (client.pids.length) {
        const parts = ['PID ' + client.pids.join('、')];
        if (client.externalTCP) parts.push(client.externalTCP + ' 条对外 TCP');
        item.append(make('small', parts.join(' · '), 'frp-detail'));
      }
      return item;
    });
    byId('frpClients').replaceChildren(...items);
    byId('frpChecked').textContent = '本机检测于 ' + clock(frp.checked) + ' · 每 10 秒更新';
  }
  async function load(force = false) {
    clearTimeout(pollTimer);
    if (!active) return false;
    const number = ++requestNumber;
    refresh.disabled = true;
    try {
      const query = !relayDetails.open || relayDetails.hidden ? '?frp=0' : force ? '?refresh=1' : '';
      const r = await panelRequest('/api/routes' + query);
      if (!r.ok) throw new Error('无法读取入口设置');
      const data = await r.json();
      if (number !== requestNumber) return;
      applySettings(data.settings);
      if (typeof data.frpSupported === 'boolean') {
        relayDetails.hidden = !data.frpSupported;
        byId('entryTemplate').content.querySelector('[name=relay]').closest('label').hidden = !data.frpSupported;
      }
      if (data.frp && !relayDetails.hidden && relayDetails.open) drawFrp(data.frp);
      return true;
    } catch {
      if (number !== requestNumber) return;
      byId('frpClients').replaceChildren();
      byId('frpChecked').textContent = '未能读取本机 frp 状态，可点「刷新状态」重试。';
      if (!settings) list.replaceChildren(make('p', '联机入口暂时无法读取', 'hint'));
      return false;
    } finally {
      if (number === requestNumber) {
        refresh.disabled = false;
        pollTimer = setTimeout(load, 10000);
      }
    }
  }
  refresh.onclick = () => load(true);
  relayDetails.ontoggle = () => { if (relayDetails.open && !relayDetails.hidden) void load(); };

  function appendDraft(entry) {
    const field = byId('entryTemplate').content.firstElementChild.cloneNode(true);
    field.querySelector('[name=address]').placeholder = profile?.edition === 'bedrock' ? 'mc.example.com:19132' : 'mc.example.com:25565';
    field.dataset.id = entry.id;
    for (const input of field.querySelectorAll('[name]')) input.value = entry[input.name] || '';
    const name = field.querySelector('[name=name]'), remove = field.querySelector('.remove-entry');
    const setLabel = () => {
      field.querySelector('legend').textContent = name.value.trim() || '新入口';
      remove.setAttribute('aria-label', '移除' + (name.value.trim() || '新入口'));
    };
    name.oninput = setLabel;
    setLabel();
    remove.onclick = () => {
      const next = field.nextElementSibling || field.previousElementSibling;
      field.remove(); updateEntryDirty(); (next?.querySelector('[name=name]') || byId('addEntry')).focus();
    };
    drafts.append(field);
    return name;
  }
  function readDraft() {
    const entries = Array.from(drafts.children, field => {
      const entry = {id:field.dataset.id};
      for (const input of field.querySelectorAll('[name]')) entry[input.name] = input.value.trim();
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
    byId('editEntryNote').value = settings.note;
    drafts.replaceChildren();
    settings.entries.forEach(appendDraft);
    feedback.textContent = '';
    byId('reloadEntries').hidden = true;
    originalDraft = JSON.stringify(readDraft());
    updateEntryDirty();
  }
  byId('editEntries').onclick = () => { fillEditor(); dialog.showModal(); };
  guardEditor(dialog, byId('closeEntries'), entryDirty, () => saving);
  dialog.onclose = () => { if (!dialog.open) { updateEntryDirty(); byId('editEntries').focus(); } };
  byId('addEntry').onclick = () => { appendDraft({id:crypto.randomUUID()}).focus(); updateEntryDirty(); };
  byId('reloadEntries').onclick = async () => {
    if (entryDirty() && !await confirmAction('载入最新入口设置？', '本次编辑将被服务器上的设置替换。', '放弃修改并载入', {danger:true})) return;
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
    byId('saveEntries').textContent = '正在保存…';
    byId('saveEntries').setAttribute('aria-busy','true');
    feedback.textContent = '正在保存…';
    try {
      const r = await panelRequest('/api/routes', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body)});
      const result = await r.json();
      if (!r.ok) {
        byId('reloadEntries').hidden = r.status !== 409;
        throw new Error(result.error || '保存失败');
      }
      applySettings(result);
      dialog.close(); notice('联机入口设置已保存');
      void load();
    } catch (error) {
      feedback.textContent = error.message;
    } finally {
      saving = false;
      byId('saveEntries').textContent = '保存设置';
      byId('saveEntries').removeAttribute('aria-busy');
      dialog.querySelector('.entry-editor-body').inert = false;
      byId('closeEntries').disabled = byId('reloadEntries').disabled = byId('saveEntries').disabled = false;
    }
  };
  window.updateRoutesView = () => {
    const visible = hasPanelInstance() && !document.hidden && !list.closest('.routes').hidden && profile !== undefined;
    const canProbe = hasCapability('routesProbe');
    if (active === visible && probeEnabled === canProbe) return;
    active = visible;
    probeEnabled = canProbe;
    clearTimeout(pollTimer);
    requestNumber++;
    for (const row of rows.values()) {
      clearTimeout(row.timer);
      row.abort.abort();
      row.abort = new AbortController();
      row.probe.hidden = row.reading.hidden = !probeEnabled;
      row.probe.disabled = false;
      if (active && probeEnabled) void measure(row, false);
    }
    if (active) void load();
  };
  document.addEventListener('visibilitychange', window.updateRoutesView);
  window.updateRoutesView();
})();
