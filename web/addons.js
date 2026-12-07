'use strict';

function addonKindsFor(platform) {
  if (platform === 'hybrid') return ['mods','plugins'];
  if (['forge','neoforge','fabric','quilt'].includes(platform)) return ['mods'];
  if (['paper','purpur','spigot'].includes(platform)) return ['plugins'];
  return [];
}
function addonMatches(item, needle) {
  return [item.name,item.id,item.file].some(value => String(value || '').toLowerCase().includes(needle.trim().toLowerCase()));
}
function addonSize(size) {
  return size < 1048576 ? Math.ceil(size / 1024) + ' KiB' : (size / 1048576).toFixed(1) + ' MiB';
}
function addonLink(value) {
  try { const url = new URL(value); return ['https:','http:'].includes(url.protocol) && !url.username && !url.password ? url.href : ''; }
  catch { return ''; }
}
function addonInFilter(item, filter, updates) {
  if (filter === 'available') return updates.get(item.file)?.state === 'available';
  if (filter === 'disabled') return !item.enabled;
  return true;
}
function addonCheckedLabel(checkedAt, now = Date.now()) {
  const time = Date.parse(checkedAt);
  if (!Number.isFinite(time)) return '';
  return '检查于 ' + Math.max(0,Math.floor((now - time) / 60000)) + ' 分钟前';
}
function addonRouteTarget(hash) {
  const path = hash.split('?')[0];
  if (!path.startsWith('#addons/')) return '';
  const value = path.slice('#addons/'.length);
  try { return decodeURIComponent(value); } catch { return value; }
}
function findAddonTarget(items, target) {
  const id = target.toLowerCase();
  return items.find(item => item.file === target) || items.find(item => item.file === target + '.disabled') ||
    items.find(item => item.enabled && item.id?.toLowerCase() === id) || items.find(item => item.id?.toLowerCase() === id);
}
function addonAvatar(item) {
  const box = initialAvatar(item.name || item.file);
  if (item.logo?.startsWith('/api/addons/')) {
    const image = make('img');
    image.alt = ''; image.loading = 'lazy'; image.onerror = () => image.replaceWith(box);
    image.src = item.logo;
    return image;
  }
  return box;
}

if (typeof document !== 'undefined') (() => {
  const rows = byId('addonRows'), menu = byId('addonMenu'), detail = byId('addonDetail');
  const listPanel = byId('addonDrop'), search = byId('addonSearch'), input = byId('addonFiles');
  let kind = '', items = [], selected, anchor, listing, listed = false, working = false, controlsKey = '';
  let filter = 'all', checkedAt = '', updateRevision = '', handledTarget = '';
  const updates = new Map();
  const status = (message, error = false) => {
    setText('addonStatus', message);
    byId('addonStatus').classList.toggle('field-error', error);
  };
  function current() { return hasPanelInstance() && byId('workspace').dataset.view === 'addons'; }
  function locked() { return !connected || panelData?.game?.processActive || panelData?.game?.online || panelData?.world?.busy; }
  function controls(force = false) {
    if (!current()) return;
    setText('addonChecked',addonCheckedLabel(checkedAt));
    const stop = locked(), blocked = working || stop || !listed;
    const hasFiles = items.length > 0, empty = listed && !hasFiles;
    const key = [stop,working,listed,hasFiles].join('/');
    if (!force && controlsKey === key) return;
    controlsKey = key;
    byId('addonToolbar').hidden = !listed && !hasFiles;
    byId('addonEmpty').hidden = !empty;
    setText('addonEmpty',kind === 'plugins' ? '暂无插件 JAR' : '暂无模组 JAR');
    for (const id of ['addonSearchLabel','addonFilterBar','addonCheck','addonTable']) byId(id).hidden = !hasFiles;
    for (const el of [byId('addonUpload'), byId('addonTrash'), byId('addonUpdateAll'), byId('addonMenuUpdate'), byId('addonDetailUpdate'), ...rows.querySelectorAll('[data-stop]')]) {
      el.disabled = blocked;
      el.title = stop ? '停服后可改' : '';
    }
    byId('addonCheck').disabled = working || !listed || !items.length;
    for (const tab of byId('addonKinds').querySelectorAll('button')) tab.disabled = working;
  }
  function updateButton(id, item) {
    const update = updates.get(item.file);
    byId(id).hidden = update?.state !== 'available';
    if (update?.state === 'available') setText(id,'更新到 ' + update.version);
  }
  function more(item, button) {
    if (menu.matches(':popover-open')) menu.hidePopover();
    selected = item; anchor = button;
    updateButton('addonMenuUpdate',item);
    button.setAttribute('aria-expanded','true');
    menu.showPopover();
    const box = button.getBoundingClientRect();
    menu.style.left = Math.max(8, Math.min(box.right - menu.offsetWidth, innerWidth - menu.offsetWidth - 8)) + 'px';
    menu.style.top = Math.max(8, Math.min(box.bottom + 4, innerHeight - menu.offsetHeight - 8)) + 'px';
    byId('addonDetails').focus();
  }
  function closeMenu() {
    if (menu.matches(':popover-open')) menu.hidePopover();
    anchor?.focus();
  }
  menu.addEventListener('beforetoggle', e => { if (e.newState === 'closed') anchor?.setAttribute('aria-expanded','false'); });
  menu.onkeydown = event => {
    if (event.key === 'Escape') { event.preventDefault(); closeMenu(); }
    if (['ArrowUp','ArrowDown'].includes(event.key)) {
      event.preventDefault();
      const buttons = [...menu.querySelectorAll('button:not(:disabled,[hidden])')];
      buttons[(buttons.indexOf(document.activeElement) + (event.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length].focus();
    }
  };
  function renderRow(item) {
    const row = make('tr'), name = make('td'), label = make('div',undefined,'addon-label'), wrap = make('div',undefined,'addon-name');
    row.dataset.file = item.file;
    const title = make('strong',item.name || item.file);
    if (item.version) title.append(make('span',' ' + item.version,'addon-version'));
    const caption = [item.id && item.id !== item.file && item.id,item.file].filter(Boolean).join(' · ');
    label.append(title,make('small',caption)); name.title = caption;
    if (item.warning) label.append(make('small','文件信息读取异常，请查看详情。','warn'));
    const update = updates.get(item.file);
    if (update?.state === 'available') {
      const apply = make('button','更新到 ' + update.version,'ghost addon-update');
      apply.type = 'button'; apply.dataset.stop = ''; apply.onclick = () => applyUpdates(item.file);
      apply.setAttribute('aria-label','将 ' + (item.name || item.file) + ' 更新到 ' + update.version);
      label.append(apply);
    }
    wrap.append(addonAvatar(item),label); name.append(wrap);
    const side = make('td'), sideName = {client:'仅客户端',server:'仅服务端'}[item.environment];
    if (sideName) side.append(make('small',sideName,'dash-software'));
    const stateCell = make('td'), toggle = make('input');
    toggle.type = 'checkbox'; toggle.setAttribute('role','switch'); toggle.checked = item.enabled; toggle.dataset.stop = '';
    toggle.setAttribute('aria-label','启用 ' + (item.name || item.file));
    toggle.onchange = () => {
      const enabled = toggle.checked; toggle.checked = item.enabled;
      void action(async () => {
        const data = await post('toggle',{file:item.file,enabled});
        status(data.message || (enabled ? '已启用' : '已禁用')); await list();
      });
    };
    stateCell.append(toggle);
    const actions = make('td'), button = make('button','…','ghost');
    button.type = 'button'; button.setAttribute('aria-label','打开「' + (item.name || item.file) + '」的操作菜单'); button.setAttribute('aria-haspopup','menu');
    button.setAttribute('aria-controls','addonMenu'); button.setAttribute('aria-expanded','false');
    button.onclick = () => more(item,button); actions.append(button);
    row.append(name,side,make('td',addonSize(item.size),'numeric'),stateCell,actions);
    return row;
  }
  function draw() {
    const visible = items.filter(item => addonInFilter(item,filter,updates) && addonMatches(item,search.value));
    const available = items.filter(item => addonInFilter(item,'available',updates)).length;
    setText('addonTotal',String(items.length)); setText('addonAvailable',String(available));
    setText('addonDisabled',String(items.filter(item => !item.enabled).length));
    rows.replaceChildren(...visible.map(renderRow));
    if (items.length && !visible.length) {
      const row = make('tr'), cell = make('td','没有匹配的文件','empty');
      cell.colSpan = 5; row.append(cell); rows.append(row);
    }
    byId('addonUpdateAll').hidden = !available;
    controls(true);
  }
  async function read(response) {
    const data = await response.json();
    if (!response.ok) { const error = Error(data.error || '请求失败'); error.code = data.code; throw error; }
    return data;
  }
  async function post(name, body) {
    return read(await panelRequest('/api/addons/' + name,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({kind,...body})}));
  }
  function loadUpdates(results, data) {
    updates.clear();
    for (const row of results || []) updates.set(row.file,row);
    checkedAt = data.checkedAt || ''; updateRevision = data.updateRevision || '';
  }
  async function list() {
    listing?.abort();
    const request = new AbortController();
    listing = request;
    try {
      const data = await read(await panelRequest('/api/addons?kind=' + kind,{signal:request.signal}));
      if (listing !== request) return;
      items = data.items || [];
      loadUpdates(data.updates,data);
      listed = true; draw();
      if (byId('addonStatus').textContent === '读取文件中……') status('');
      consumeRoute();
    } catch (error) { if (!request.signal.aborted) { listed = false; controls(true); status(error.message,true); } }
    finally { if (listing === request) listing = null; }
  }
  async function action(run) {
    if (working || !current() || !listed) return;
    working = true; controls(true);
    byId('addonResults').hidden = true;
    try { await run(); }
    catch (error) { status(error.message,true); }
    finally { working = false; controls(true); window.updateAddonView(); }
  }
  function results(entries) {
    const list = byId('addonResults');
    list.replaceChildren(...entries.map(entry => make('li',entry.file + ' · ' + (entry.message || entry.state),entry.state === 'error' ? 'field-error' : 'hint')));
    list.hidden = !entries.length;
  }
  function applyUpdates(file) {
    if (locked()) return;
    const pending = items.filter(item => (!file || item.file === file) && addonInFilter(item,'available',updates));
    if (!pending.length) return;
    const noun = kind === 'mods' ? '模组' : '插件';
    const count = pending.length + ' 个' + noun;
    const changes = pending.map(item => (item.name || item.file) + ' · ' + (item.version || '版本未知') + ' → ' + updates.get(item.file).version);
    const hint = '下载并校验新文件后，旧文件会保留在系统废纸篓或服务端归档目录。' + (kind === 'mods' ? '请提醒玩家同步更新客户端需要的模组。' : '');
    const revision = updateRevision;
    void action(async () => {
      if (!await confirmAction('更新 ' + count + '？',hint,'更新 ' + count,{items:changes})) return;
      if (locked()) { status('停服后可更新',true); return; }
      status('正在下载并校验……');
      let data;
      try { data = await post('update',file ? {file,revision} : {all:true,revision}); }
      catch (error) { if (error.code === 'updates_changed') { if (detail.open) detail.close(); await list(); } throw error; }
      for (const row of data.results) if (row.state === 'updated') updates.delete(row.file);
      if (detail.open) detail.close();
      status('更新结束'); results(data.results); await list();
    });
  }
  async function upload(files) {
    if (locked() || !files.length) return;
    await action(async () => {
      const completed = [];
      for (const file of files) {
        status('正在上传 ' + file.name);
        const send = async replace => {
          const body = new FormData(); body.append('file',file,file.name);
          return read(await panelRequest('/api/addons/upload?kind=' + kind + (replace ? '&overwrite=true' : ''),{method:'POST',body}));
        };
        try {
          if (!file.name.toLowerCase().endsWith('.jar') || file.size > 256*1024*1024) throw Error('请选择 256 MiB 以内的 .jar 文件');
          const replace = () => confirmAction('替换同名文件？',file.name + ' 已存在。旧文件会保留在系统废纸篓或服务端归档目录。','替换文件',{danger:true});
          const exists = items.some(item => item.file === file.name);
          let data;
          if (exists && !await replace()) {
            completed.push({file:file.name,message:'已跳过'}); continue;
          }
          try { data = await send(exists); }
          catch (error) {
            if (error.code !== 'exists' || exists) throw error;
            if (!await replace()) { completed.push({file:file.name,message:'已跳过'}); continue; }
            data = await send(true);
          }
          updates.delete(file.name);
          completed.push({file:file.name,message:[data.warning || data.message || '已上传', data.retired && '旧文件位置：' + data.retired].filter(Boolean).join('。')});
        } catch (error) { completed.push({file:file.name,state:'error',message:error.message}); }
      }
      status('上传结束'); results(completed); await list();
    });
  }
  byId('addonTrash').onclick = () => {
    const item = selected; closeMenu();
    if (locked()) return;
    void action(async () => {
      if (!await confirmAction('移除文件？',item.file + ' 会保留在系统废纸篓或服务端归档目录。','移除文件',{danger:true})) return;
      const data = await post('delete',{file:item.file});
      status(data.message || '已移除文件'); updates.delete(item.file); await list();
    });
  };
  function openDetail(item) {
    selected = item;
    const info = byId('addonInfo'), links = byId('addonLinks');
    byId('addonIcon').replaceChildren(addonAvatar(item));
    setText('addonTitle',item.name || item.file);
    setText('addonVersion',item.version || '');
    byId('addonVersion').hidden = !item.version;
    setText('addonDescription',item.description || item.warning || '');
    byId('addonDescription').hidden = !item.description && !item.warning;
    links.replaceChildren();
    for (const [label,raw] of [['主页',item.homepage],['源码',item.source],['问题反馈',item.issues]]) {
      const href = addonLink(raw);
      if (!href) continue;
      const domain = new URL(href).hostname;
      const group = make('div'), link = make('a',domain);
      link.href = href; link.target = '_blank'; link.rel = 'noopener noreferrer';
      link.setAttribute('aria-label',label + ' · ' + domain);
      group.append(make('small',label),link); links.append(group);
    }
    links.hidden = !links.children.length;
    info.replaceChildren();
    for (const [key,value] of [['文件',item.file],['ID',item.id],['大小',addonSize(item.size)],['适用端',{client:'仅客户端',server:'仅服务端',both:'客户端与服务端'}[item.environment]],
      ['作者',item.authors?.join('、')],['加载器',item.loader],['依赖声明',item.dependencies?.join('\n')],['SHA-1',item.sha1]]) {
      if (!value) continue;
      const group = make('div');
      group.append(make('dt',key),make('dd',value)); info.append(group);
    }
    updateButton('addonDetailUpdate',item);
    if (!detail.open) detail.showModal();
    byId('addonClose').focus();
  }
  function consumeRoute() {
    if (!current() || !listed) return;
    const target = addonRouteTarget(location.hash);
    if (target === handledTarget) return;
    handledTarget = target;
    if (!target) { if (detail.open) detail.close(); return; }
    const item = findAddonTarget(items,target);
    if (!item) {
      if (detail.open) detail.close();
      status('未找到「' + target + '」，请核对文件名或检查文件是否已移除。',true); return;
    }
    const row = [...rows.rows].find(row => row.dataset.file === item.file);
    anchor = row?.querySelector('[aria-haspopup]') || search;
    row?.scrollIntoView({block:'nearest'});
    openDetail(item);
  }
  byId('addonDetails').onclick = () => { closeMenu(); openDetail(selected); };
  byId('addonMenuUpdate').onclick = () => { closeMenu(); applyUpdates(selected.file); };
  byId('addonDetailUpdate').onclick = () => applyUpdates(selected.file);
  byId('addonClose').onclick = () => detail.close();
  detail.addEventListener('close',() => {
    if (!current() || detail.open) return;
    if (handledTarget && handledTarget === addonRouteTarget(location.hash)) {
      const query = location.hash.split('?')[1];
      window.history.replaceState(null,'','#addons' + (query ? '?' + query : ''));
      handledTarget = '';
    }
    (anchor?.isConnected ? anchor : search).focus();
  });
  byId('addonCheck').onclick = () => action(async () => {
    status('正在检查 Modrinth 更新……');
    const data = await post('check',{});
    loadUpdates(data.results,data);
    const available = data.results.filter(row => row.state === 'available').length;
    const errors = [...new Set(data.results.filter(row => row.state === 'error').map(row => row.message))];
    const summary = available + ' 个可更新' + (data.cached ? ' · 6 小时内缓存' : '');
    status(errors.length ? summary + ' · ' + errors.join('；') : '检查完成 · ' + summary,errors.length > 0);
    draw();
  });
  byId('addonUpdateAll').onclick = () => applyUpdates('');
  byId('addonUpload').onclick = () => input.click();
  input.onchange = () => { const files = [...input.files]; input.value = ''; void upload(files); };
  for (const event of ['dragenter','dragover']) listPanel.addEventListener(event,e => {
    if (!e.dataTransfer.types.includes('Files')) return;
    e.preventDefault(); listPanel.toggleAttribute('data-dragging',!locked() && !working);
  });
  listPanel.ondragleave = e => { if (!listPanel.contains(e.relatedTarget)) listPanel.removeAttribute('data-dragging'); };
  listPanel.ondrop = e => { e.preventDefault(); listPanel.removeAttribute('data-dragging'); void upload([...e.dataTransfer.files]); };
  search.oninput = draw;
  byId('addonKinds').onclick = e => { const key = e.target.closest('button')?.value; if (key) location.hash = 'addons?kind=' + key; };
  byId('addonFilters').onclick = e => {
    const value = e.target.closest('button[value]')?.value;
    if (!value || value === filter) return;
    const params = new URLSearchParams(location.hash.split('?')[1]);
    if (value === 'all') params.delete('filter'); else params.set('filter',value);
    location.hash = 'addons' + (params.size ? '?' + params : '');
  };
  window.paintAddonControls = controls;
  window.updateAddonView = () => {
    if (!current()) {
      listing?.abort(); listing = null; handledTarget = '';
      if (detail.open) detail.close();
      if (menu.matches(':popover-open')) menu.hidePopover();
      if (!working) kind = '';
      return;
    }
    const kinds = addonKindsFor(panelData?.identity?.platform);
    if (!kinds.length) return;
    byId('addonKinds').hidden = kinds.length !== 2;
    const params = new URLSearchParams(location.hash.split('?')[1]), requested = params.get('kind');
    const next = kinds.includes(requested) ? requested : kinds[0];
    const wanted = ['available','disabled'].includes(params.get('filter')) ? params.get('filter') : 'all';
    if (filter !== wanted) {
      filter = wanted; markMonitorSegment('addonFilters',filter);
      if (kind === next && listed) draw();
    }
    if (kind === next) { consumeRoute(); return; }
    if (working) return;
    kind = next; listed = false; items = []; checkedAt = ''; updates.clear(); handledTarget = '';
    if (detail.open) detail.close();
    if (menu.matches(':popover-open')) menu.hidePopover();
    search.value = ''; rows.replaceChildren();
    byId('addonResults').hidden = true; byId('addonUpdateAll').hidden = true;
    markMonitorSegment('addonKinds',kind);
    status('读取文件中……'); controls(true);
    void list();
  };
})();
