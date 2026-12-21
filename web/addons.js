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

// 检查更新等接口出错时，把脚本异常换成看得懂的中文原因。
function addonErrorText(error) {
  if (error?.name === 'AbortError') return '';
  if (error instanceof TypeError && /fetch|network|load/i.test(error.message)) return '连不上面板，请检查网络后重试。';
  if (error instanceof SyntaxError) return '面板返回了无法识别的数据，请稍后重试。';
  if (error instanceof TypeError || error instanceof RangeError) return '返回的数据不完整，请稍后重试。';
  return error?.message || '操作失败，请重试。';
}
function checkResults(data) {
  if (!data || !Array.isArray(data.results) || data.results.some(row => !row || typeof row.file !== 'string')) throw Error('更新服务返回的数据不完整，请稍后重试。');
  return data.results;
}

// 面板桥接的连接状态，显示在模组页。
const extensionLabels = {connected:'已连接',missing:'未安装',waiting:'等待同步',offline:'开服后检测',unsupported:'不适用',unknown:'检测中',fault:'未就绪'};
function drawExtensions(data) {
  const modPlatform = (!profile || profile.edition === 'java') && addonKindsFor(data.identity?.platform).includes('mods');
  const states = data.extensions, caps = profile?.capabilities || {};
  const live = {network:Boolean(data.game.network),rules:Boolean(data.world.rules),ranks:data.ranks?.ready,chunky:data.chunky?.ready};
  let applicable = false;
  for (const row of byId('extensionList').querySelectorAll('[data-extension]')) {
    const key = row.dataset.extension, flag = key === 'network' ? (caps.playerNetwork ?? caps.rules) : caps[key];
    row.hidden = !modPlatform || states?.[key] === 'unsupported';
    if (row.hidden) continue;
    applicable = true;
    const fallback = live[key] ? 'connected' : flag === false ? 'missing' : flag === true && !data.game.online ? 'offline' : 'unknown';
    const state = connected ? states?.[key] || fallback : 'unknown';
    const badge = row.querySelector('.extension-state');
    badge.dataset.state = state;
    const label = extensionLabels[state] || extensionLabels.unknown;
    if (badge.textContent !== label) badge.textContent = label;
  }
  byId('extensionsSection').hidden = !applicable;
  if (!applicable) return;
  const values = Object.values(states || {});
  const hint = !connected ? '面板连接中断，正在重试。' : values.includes('offline') ? '开服后才能检测连接。' : values.includes('waiting') ? '等待游戏里的桥接脚本同步。' : '';
  worldMessage('extensionStatus',hint);
}

if (typeof document !== 'undefined') (() => {
  const rows = byId('addonRows'), menu = byId('addonMenu'), detail = byId('addonDetail');
  const listPanel = byId('addonDrop'), search = byId('addonSearch'), input = byId('addonFiles');
  let kind = '', items = [], selected, anchor, listing, listed = false, working = false, controlsKey = '';
  let filter = 'all', checkedAt = '', updateRevision = '', handledTarget = '', retry = null;
  const updates = new Map();
  const noun = () => kind === 'plugins' ? '插件' : '模组';
  const status = (message, error = false, again = null) => {
    setText('addonStatus', message);
    byId('addonStatus').classList.toggle('field-error', error);
    byId('addonStatusRow').hidden = !message;
    retry = again;
    byId('addonRetry').hidden = !again;
  };
  function current() { return hasPanelInstance() && byId('workspace').dataset.view === 'addons'; }
  function running() { return Boolean(panelData?.game?.processActive || panelData?.game?.online); }
  function locked() { return !connected || running() || panelData?.world?.busy; }
  function lockReason() {
    if (!connected) return '面板连接中断，正在重试。';
    if (panelData?.world?.busy) return '正在处理存档操作，完成后才能修改' + noun() + '。';
    if (running()) return '服务端运行中，' + noun() + '只能查看。停服后才能启用、禁用、上传和更新。';
    return '';
  }
  // 运行中顶部说明原因并给出停服按钮；开关和按钮都有禁用外观。
  function controls(force = false) {
    if (!current()) return;
    setText('addonChecked',addonCheckedLabel(checkedAt));
    const stop = locked(), blocked = working || stop || !listed;
    const hasFiles = items.length > 0, empty = listed && !hasFiles;
    const reason = lockReason(), game = panelData?.game;
    byId('addonNote').hidden = !reason;
    setText('addonNoteText', reason);
    const stopButton = byId('addonStop');
    stopButton.hidden = !(connected && running() && game && managed(game));
    stopButton.disabled = Boolean(pendingWorld || panelData?.world?.busy);
    const key = [stop,working,listed,hasFiles,kind].join('/');
    if (!force && controlsKey === key) return;
    controlsKey = key;
    byId('addonEmpty').hidden = !empty;
    setText('addonEmptyText','还没有' + noun() + '。把 .jar 文件拖到这里，或点右上角的「上传」。');
    for (const id of ['addonSearchLabel','addonFilterBar','addonCheck','addonTable']) byId(id).hidden = !hasFiles;
    for (const el of [byId('addonUpload'), byId('addonTrash'), byId('addonUpdateAll'), byId('addonDetailUpdate'), byId('addonDetailToggle'), byId('addonDetailRemove'), ...rows.querySelectorAll('[data-stop]')]) {
      el.disabled = blocked;
      el.title = stop ? '停服后可改' : '';
    }
    byId('addonCheck').disabled = working || !listed || !items.length;
    for (const tab of byId('addonKinds').querySelectorAll('button')) tab.disabled = working;
  }
  function more(item, button) {
    if (menu.matches(':popover-open')) menu.hidePopover();
    selected = item; anchor = button;
    button.setAttribute('aria-expanded','true');
    menu.showPopover();
    positionPanelMenu(menu,button);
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
  function toggle(item, enabled) {
    void action(async () => {
      const data = await post('toggle',{file:item.file,enabled});
      status(data.message || (enabled ? '已启用' : '已禁用'));
      await list();
    });
  }
  function renderRow(item) {
    const row = make('tr'), name = make('td'), label = make('div',undefined,'addon-label'), wrap = make('div',undefined,'addon-name');
    row.dataset.file = item.file;
    if (!item.enabled) row.classList.add('addon-off');
    const title = make('strong',item.name || item.file);
    if (item.version) title.append(make('span',' ' + item.version,'addon-version'));
    const caption = make('small');
    const side = {client:'仅客户端',server:'仅服务端'}[item.environment];
    if (side) caption.append(make('span',side,'tag'));
    const update = updates.get(item.file);
    if (update?.state === 'available') caption.append(make('span','有新版本 ' + update.version,'tag accent'));
    if (item.warning) caption.append(make('span','文件信息读取异常','tag warn'));
    if (!item.enabled) caption.append(make('span','已禁用','tag'));
    label.append(title);
    if (caption.children.length) label.append(caption);
    name.title = [item.id && item.id !== item.file && item.id,item.file].filter(Boolean).join(' · ');
    wrap.append(addonAvatar(item),label); name.append(wrap);
    const stateCell = make('td',undefined,'addon-switch-cell'), switchInput = make('input');
    switchInput.type = 'checkbox'; switchInput.setAttribute('role','switch'); switchInput.checked = item.enabled; switchInput.dataset.stop = '';
    switchInput.setAttribute('aria-label','启用 ' + (item.name || item.file));
    switchInput.onchange = () => { const enabled = switchInput.checked; switchInput.checked = item.enabled; toggle(item, enabled); };
    stateCell.append(switchInput);
    const actions = make('td'), button = make('button',undefined,'ghost icon-button addon-more');
    const dots = document.createElementNS('http://www.w3.org/2000/svg','svg');
    dots.setAttribute('class','ui-icon'); dots.setAttribute('viewBox','0 0 24 24'); dots.setAttribute('aria-hidden','true');
    for (const cx of [5,12,19]) {
      const dot = document.createElementNS('http://www.w3.org/2000/svg','circle');
      dot.setAttribute('cx',cx); dot.setAttribute('cy',12); dot.setAttribute('r',1.2); dots.append(dot);
    }
    button.append(dots);
    button.type = 'button'; button.setAttribute('aria-label','「' + (item.name || item.file) + '」的更多操作'); button.setAttribute('aria-haspopup','menu');
    button.setAttribute('aria-controls','addonMenu'); button.setAttribute('aria-expanded','false');
    button.onclick = () => more(item,button); actions.append(button);
    row.append(name,stateCell,actions);
    return row;
  }
  function draw() {
    const visible = items.filter(item => addonInFilter(item,filter,updates) && addonMatches(item,search.value));
    const available = items.filter(item => addonInFilter(item,'available',updates)).length;
    setText('addonTotal',String(items.length)); setText('addonAvailable',available ? String(available) : '');
    const disabledCount = items.filter(item => !item.enabled).length;
    setText('addonDisabled',disabledCount ? String(disabledCount) : '');
    rows.replaceChildren(...visible.map(renderRow));
    if (items.length && !visible.length) {
      const row = make('tr'), cell = make('td',search.value.trim() ? '没有匹配的文件' : filter === 'available' ? '全部都是最新版本' : '没有已禁用的文件','empty');
      cell.colSpan = 3; row.append(cell); rows.append(row);
    }
    byId('addonUpdateBar').hidden = !available;
    setText('addonUpdateText',available + ' 个' + noun() + '有新版本');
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
    for (const row of Array.isArray(results) ? results : []) if (row?.file) updates.set(row.file,row);
    checkedAt = data?.checkedAt || ''; updateRevision = data?.updateRevision || '';
  }
  async function list() {
    listing?.abort();
    const request = new AbortController();
    listing = request;
    try {
      const data = await read(await panelRequest('/api/addons?kind=' + kind,{signal:request.signal}));
      if (listing !== request) return;
      if (!Array.isArray(data?.items)) throw Error('文件列表数据不完整，请重试。');
      items = data.items;
      loadUpdates(data.updates,data);
      listed = true; draw();
      if (byId('addonStatus').textContent === '读取文件中……') status('');
      consumeRoute();
    } catch (error) {
      if (request.signal.aborted) return;
      listed = false; controls(true);
      status(addonErrorText(error),true,() => list());
    }
    finally { if (listing === request) listing = null; }
  }
  async function action(run, again = null) {
    if (working || !current() || !listed) return;
    working = true; controls(true);
    byId('addonResults').hidden = true;
    try { await run(); }
    catch (error) { const text = addonErrorText(error); if (text) status(text,true,again); }
    finally { working = false; controls(true); window.updateAddonView(); }
  }
  function results(entries) {
    const box = byId('addonResults');
    box.replaceChildren(...entries.map(entry => make('li',entry.file + ' · ' + (entry.message || entry.state),entry.state === 'error' ? 'field-error' : 'hint')));
    box.hidden = !entries.length;
  }
  function applyUpdates(file) {
    if (locked()) return;
    const pending = items.filter(item => (!file || item.file === file) && addonInFilter(item,'available',updates));
    if (!pending.length) return;
    const count = pending.length + ' 个' + noun();
    const changes = pending.map(item => (item.name || item.file) + ' · ' + (item.version || '版本未知') + ' → ' + updates.get(item.file).version);
    const hint = '下载并校验新文件后，旧文件会保留在系统废纸篓或服务端归档目录。' + (kind === 'mods' ? '请提醒玩家同步更新客户端需要的模组。' : '');
    const revision = updateRevision;
    void action(async () => {
      if (!await confirmAction('更新 ' + count + '？',hint,'更新 ' + count,{items:changes})) return;
      if (locked()) { status('停服后才能更新',true); return; }
      status('正在下载并校验……');
      let data;
      try { data = await post('update',file ? {file,revision} : {all:true,revision}); }
      catch (error) { if (error.code === 'updates_changed') { if (detail.open) detail.close(); await list(); } throw error; }
      const done = checkResults(data);
      for (const row of done) if (row.state === 'updated') updates.delete(row.file);
      if (detail.open) detail.close();
      status('更新结束'); results(done); await list();
    });
  }
  async function upload(files) {
    if (!files.length) return;
    if (locked()) { status(lockReason() || '现在不能上传',true); return; }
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
        } catch (error) { completed.push({file:file.name,state:'error',message:addonErrorText(error)}); }
      }
      status('上传结束'); results(completed); await list();
    });
  }
  function remove(item) {
    if (locked() || !item) return;
    void action(async () => {
      if (!await confirmAction('移除 ' + (item.name || item.file) + '？',item.file + ' 会移到系统废纸篓或服务端的归档目录，需要时可以找回。','移除文件',{danger:true})) return;
      const data = await post('delete',{file:item.file});
      if (detail.open) detail.close();
      status(data.message || '已移除文件'); updates.delete(item.file); await list();
    });
  }
  byId('addonTrash').onclick = () => { const item = selected; closeMenu(); remove(item); };
  function paintDetail(item) {
    const update = updates.get(item.file);
    byId('addonDetailUpdateRow').hidden = update?.state !== 'available';
    if (update?.state === 'available') {
      setText('addonDetailUpdateText','有新版本 ' + update.version);
      setText('addonDetailUpdate','更新到 ' + update.version);
    }
    byId('addonDetailToggle').checked = item.enabled;
    setText('addonDetailToggleHint', item.enabled ? '下次开服时载入' : '已禁用，下次开服时不会载入');
  }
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
    paintDetail(item);
    if (!detail.open) detail.showModal();
    controls(true);
    byId('addonTitle').focus();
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
      status('没有找到「' + target + '」，可能已经移除或改了文件名。',true); return;
    }
    const row = [...rows.rows].find(row => row.dataset.file === item.file);
    anchor = row?.querySelector('[aria-haspopup]') || search;
    row?.scrollIntoView({block:'nearest'});
    openDetail(item);
  }
  byId('addonDetails').onclick = () => { closeMenu(); openDetail(selected); };
  byId('addonDetailUpdate').onclick = () => applyUpdates(selected.file);
  byId('addonDetailRemove').onclick = () => remove(selected);
  byId('addonDetailToggle').onchange = event => {
    const enabled = event.currentTarget.checked;
    event.currentTarget.checked = selected.enabled;
    if (detail.open) detail.close();
    toggle(selected, enabled);
  };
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
  const check = () => action(async () => {
    status('正在检查 Modrinth 上的新版本……');
    const data = await post('check',{});
    const found = checkResults(data);
    loadUpdates(found,data);
    const available = found.filter(row => row.state === 'available').length;
    const errors = [...new Set(found.filter(row => row.state === 'error').map(row => row.message).filter(Boolean))];
    const summary = available ? available + ' 个有新版本' : '全部都是最新版本';
    status(errors.length ? summary + '；有些文件没能检查：' + errors.join('；') : summary + (data.cached ? '（6 小时内检查过）' : ''),errors.length > 0, errors.length ? check : null);
    draw();
  }, () => check());
  byId('addonCheck').onclick = check;
  byId('addonRetry').onclick = () => { const again = retry; status(''); again?.(); };
  byId('addonUpdateAll').onclick = () => applyUpdates('');
  byId('addonUpload').onclick = () => input.click();
  byId('addonStop').onclick = () => byId('powerActions').querySelector('[data-power="stop-server"]')?.click();
  input.onchange = () => { const files = [...input.files]; input.value = ''; void upload(files); };
  for (const event of ['dragenter','dragover']) listPanel.addEventListener(event,e => {
    if (!e.dataTransfer.types.includes('Files')) return;
    e.preventDefault(); listPanel.toggleAttribute('data-dragging',!locked() && !working);
  });
  listPanel.ondragleave = e => { if (!listPanel.contains(e.relatedTarget)) listPanel.removeAttribute('data-dragging'); };
  listPanel.ondrop = e => { e.preventDefault(); listPanel.removeAttribute('data-dragging'); void upload([...e.dataTransfer.files]); };
  search.oninput = draw;
  byId('addonKinds').onclick = e => { const key = e.target.closest('button')?.value; if (key) location.hash = 'addons?kind=' + key; };
  // 筛选只改地址栏、不触发路由，列表不会跳回顶部。
  byId('addonFilters').onclick = e => {
    const value = e.target.closest('button[value]')?.value;
    if (!value || value === filter) return;
    const params = new URLSearchParams(location.hash.split('?')[1]);
    if (value === 'all') params.delete('filter'); else params.set('filter',value);
    window.history.replaceState(null,'','#addons' + (params.size ? '?' + params : ''));
    filter = value; markMonitorSegment('addonFilters',filter);
    draw();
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
    byId('addonResults').hidden = true; byId('addonUpdateBar').hidden = true;
    markMonitorSegment('addonKinds',kind);
    status('读取文件中……'); controls(true);
    void list();
  };
})();
