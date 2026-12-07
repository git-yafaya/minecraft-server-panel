'use strict';

(() => {
  const list = byId('entryList'), dialog = byId('entryDialog'), drafts = byId('entryDrafts');
  const feedback = byId('entryFeedback'), refresh = byId('refreshFrp');
  const relays = byId('tunnelSettings'), listings = byId('routeListings');
  const rows = new Map(), relayRows = new Map();
  let settings, draftRevision, originalDraft, saving = false, pollTimer, requestNumber = 0;
  let view = '', probeEnabled = false, detected = [], relayChoicesKey = '', supportsRelays;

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
    notice('已复制联机地址');
  }
  function createRow(entry) {
    const el = make('div', undefined, 'route-row'), caption = make('div', undefined, 'route-caption');
    const actions = make('div', undefined, 'route-actions');
    const row = {el, name:make('strong'), provider:make('small'), address:make('code'), copy:button('复制地址'),
      probe:button('测延迟'), reading:make('small', '', 'reading'), note:make('p', '', 'entry-note'),
      abort:new AbortController(), timer:0};
    el.dataset.route = entry.id;
    row.copy.className = 'secondary'; row.probe.className = 'secondary probe';
    row.reading.setAttribute('role', 'status');
    caption.append(row.name, row.provider);
    actions.append(row.copy, row.probe);
    el.append(caption, row.address, row.reading, actions, row.note);
    row.copy.onclick = () => copyAddress(row);
    row.probe.onclick = () => measure(row, true);
    return row;
  }
  function updateNote(row) {
    row.note.textContent = [row.note.dataset.entry, row.reading.dataset.reason].filter(Boolean).join(' · ');
    row.note.hidden = !row.note.textContent;
  }
  async function measure(row, force) {
    const signal = row.abort.signal;
    if (!view || !probeEnabled || row.probe.disabled || signal.aborted) return;
    clearTimeout(row.timer);
    row.probe.disabled = true;
    row.probe.setAttribute('aria-busy','true');
    if (!row.reading.dataset.state) row.reading.textContent = '检测中';
    try {
      const r = await panelRequest('/api/probe', {method:'POST', headers:{'Content-Type':'application/json'},
        body:JSON.stringify({route:row.el.dataset.route, force}), signal});
      const data = await r.json();
      if (signal.aborted) return;
      if (!r.ok) throw new Error(data.error || '未收到延迟检测结果，请重试');
      if (data.address !== row.address.textContent) {
        row.reading.textContent = '入口已更新';
        void load();
        return;
      }
      row.reading.dataset.state = data.online ? 'up' : 'down';
      row.reading.dataset.reason = data.online ? '' : data.error || '';
      updateNote(row);
      const title = (data.online ? '入口可达' : data.error || '检测未通过') + ' · ' + clock(data.checked);
      row.reading.title = [title, row.reading.dataset.note].filter(Boolean).join(' · ');
      const reading = data.online ? (Number.isFinite(data.ms) ? '可达 · ' + metricNumber(data.ms, null) + ' ms' : '可达') : data.identityMismatch ? '入口与本服不符' : '检测未通过';
      if (row.reading.textContent !== reading) row.reading.textContent = reading;
    } catch (error) {
      if (!signal.aborted) {
        row.reading.dataset.state = '';
        row.reading.textContent = '检测未通过'; row.reading.title = error.message;
        row.reading.dataset.reason = error.message;
        updateNote(row);
      }
    } finally {
      if (!signal.aborted) {
        row.probe.disabled = false;
        row.probe.removeAttribute('aria-busy');
        row.timer = setTimeout(() => measure(row, false), 60000);
      }
    }
  }
  function applySettings(next) {
    if (settings && next.revision <= settings.revision) return;
    settings = next;
    setText('routes-title', next.title || '联机入口');
    setText('routeSettingsTitle', next.title || '联机入口');
    const probeNote = /经公网入口往返.*每分钟更新/.test(next.note) ? next.note : '';
    byId('entryNotice').textContent = probeNote ? '' : next.note;
    byId('entryNotice').hidden = !!probeNote || !next.note;
    for (const [id, row] of rows) {
      if (!next.entries.some(e => e.id === id && e.address === row.address.textContent)) {
        row.abort.abort(); clearTimeout(row.timer); row.el.remove(); rows.delete(id);
      }
    }
    list.querySelector('.hint')?.remove();
    if (!next.entries.length) list.append(make('p', '暂无联机入口，可在设置中添加。', 'hint'));
    next.entries.forEach((entry, i) => {
      const existing = rows.get(entry.id), row = existing || createRow(entry);
      row.address.textContent = entry.address;
      row.name.textContent = entry.name;
      row.provider.textContent = entry.provider || ''; row.provider.hidden = !entry.provider;
      const entryProbeNote = /经公网入口往返.*每分钟更新/.test(entry.note);
      row.note.dataset.entry = entryProbeNote ? '' : entry.note || '';
      updateNote(row);
      row.reading.dataset.note = ['面板主机到入口的延迟，每分钟更新', entryProbeNote ? entry.note : probeNote].filter(Boolean).join(' · ');
      row.reading.title = row.reading.dataset.note;
      row.copy.setAttribute('aria-label', '复制「' + entry.name + '」的联机地址');
      row.probe.setAttribute('aria-label', '检测「' + entry.name + '」的延迟');
      if (list.children[i] !== row.el) list.insertBefore(row.el, list.children[i] || null);
      row.probe.hidden = row.reading.hidden = !probeEnabled;
      if (!existing) { rows.set(entry.id, row); void measure(row, false); }
    });
    byId('editEntries').disabled = false;
  }

  function relayName(client, index) {
    return settings?.entries.find(entry => entry.relay === client.id)?.name || client.name || '本机隧道 ' + (index + 1);
  }
  function fillRelayChoices(relay, selected) {
    const choices = detected.map((client, i) => new Option(relayName(client, i), client.id));
    // 隧道可能在编辑期间断开，草稿保留原关联，也允许主动解除。
    if (selected && !detected.some(client => client.id === selected)) {
      choices.push(new Option('原关联隧道（未检测到）', selected));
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
    relays.hidden = !detected.length;
    const list = byId('frpClients');
    for (const [id, row] of relayRows) {
      if (!detected.some(client => client.id === id)) { row.remove(); relayRows.delete(id); }
    }
    const states = {connected:'已连接', running:'运行中', unverified:'连接状态未知'};
    detected.forEach((client, i) => {
      let item = relayRows.get(client.id);
      if (!item) {
        item = make('li');
        item.append(make('strong'), make('span', '', 'frp-state'));
        relayRows.set(client.id, item);
      }
      const bits = [];
      if (client.pids?.length) bits.push('PID ' + client.pids.join('、'));
      if (Number.isFinite(client.externalTCP)) bits.push('对外 TCP 连接数：' + client.externalTCP);
      item.title = bits.join(' · ');
      const fields = [relayName(client, i), states[client.state] || '状态未知'];
      fields.forEach((value, index) => { if (item.children[index].textContent !== value) item.children[index].textContent = value; });
      if (item.lastElementChild.dataset.state !== client.state) item.lastElementChild.dataset.state = client.state;
      if (list.children[i] !== item) list.insertBefore(item, list.children[i] || null);
    });
    if (detected.length) setText('frpChecked', '检测于 ' + clock(frp.checked));
  }
  async function load(force = false) {
    clearTimeout(pollTimer);
    if (!view) return false;
    const number = ++requestNumber;
    if (force) refresh.disabled = true;
    try {
      const checkRelays = view === 'settings' && supportsRelays !== false;
      const query = checkRelays ? (force ? '?refresh=1' : '') : '?frp=0';
      const r = await panelRequest('/api/routes' + query);
      if (!r.ok) throw new Error('无法读取入口设置');
      const data = await r.json();
      if (number !== requestNumber) return;
      applySettings(data.settings);
      supportsRelays = data.frpSupported;
      if (checkRelays || supportsRelays === false) drawFrp(supportsRelays === false ? null : data.frp);
      return true;
    } catch {
      if (number !== requestNumber) return;
      setText('frpChecked', '隧道状态暂未同步');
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
      field.remove(); updateEntryDirty(); (next?.querySelector('[name=name]') || byId('addEntry')).focus();
    };
    return name;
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
    if (entryDirty() && !await confirmAction('载入最新入口设置？', '将载入最新设置，并放弃本次修改。', '放弃修改并载入', {danger:true})) return;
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
    feedback.textContent = '正在保存……';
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
    const page = byId('workspace').dataset.view;
    const next = hasPanelInstance() && !document.hidden && profile !== undefined && (page === 'overview' || page === 'settings') ? page : '';
    const canProbe = hasCapability('routesProbe');
    if (view === next && probeEnabled === canProbe) return;
    const restartProbes = Boolean(view) !== Boolean(next) || probeEnabled !== canProbe;
    view = next;
    probeEnabled = canProbe;
    clearTimeout(pollTimer);
    requestNumber++;
    if (view) {
      const holder = byId(view === 'overview' ? 'routeOverviewBody' : 'routeSettingsBody');
      if (listings.parentElement !== holder) holder.append(listings);
    }
    if (restartProbes) for (const row of rows.values()) {
      clearTimeout(row.timer);
      row.abort.abort();
      row.abort = new AbortController();
      row.probe.hidden = row.reading.hidden = !probeEnabled;
      if (!probeEnabled) { delete row.reading.dataset.reason; updateNote(row); }
      row.probe.disabled = false;
      row.probe.removeAttribute('aria-busy');
      if (view && probeEnabled) void measure(row, false);
    }
    if (view) void load();
  };
  document.addEventListener('visibilitychange', window.updateRoutesView);
  window.updateRoutesView();
})();
