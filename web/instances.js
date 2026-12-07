'use strict';

// undefined 表示正在识别面板，null 表示旧版单实例接口；绑定目录在本页生命周期内固定。
let pageInstance, registry, instanceStale = false, reloadingInstance = false;
function hasPanelInstance() {
  return !instanceStale && !reloadingInstance && (pageInstance === null || Boolean(pageInstance));
}
function reloadInstance(createdDir) {
  reloadingInstance = true;
  const url = new URL(location.href);
  url.searchParams.delete('setup'); url.searchParams.delete('dir'); url.hash = 'overview';
  window.history.replaceState(typeof createdDir === 'string' ? {createdDir} : null, '', url);
  window.removeEventListener('beforeunload', beforeDraftUnload);
  location.reload();
}
function instanceChanged() {
  // 创建成功时后端会先切换绑定，创建窗口收到完成回执后统一重载。
  if (instanceStale || reloadingInstance || window.creatingServer?.()) return;
  instanceStale = true;
  connected = false;
  clearTimeout(pollTimer);
  byId('status').textContent = '服务端已切换';
  byId('status').title = '';
  byId('status').classList.remove('up','busy');
  delete byId('status').dataset.state;
  byId('cancelCrashRestart').hidden = true;
  byId('autoRestart').disabled = true;
  for (const key of ['aria-haspopup','aria-expanded','aria-controls']) switcher.removeAttribute(key);
  switcher.setAttribute('aria-label', '刷新面板');
  switcher.onclick = reloadInstance;
  window.updateDashboardView?.(); window.updateMonitorView?.(); window.updatePlayerHistory?.(); window.updateRoutesView?.();
  const dialog = byId('instanceChanged');
  if (!dialog.open) dialog.showModal();
}
async function panelRequest(path, options = {}) {
  const url = new URL(path, location.origin);
  if (url.origin !== location.origin || !url.pathname.startsWith('/api/')) throw Error('请求地址无效，请刷新页面后重试');
  if (instanceStale || reloadingInstance) throw Error('服务端已切换，请刷新面板');
  if (pageInstance === undefined || (!hasPanelInstance() && !url.pathname.startsWith('/api/instances/') && !url.pathname.startsWith('/api/provision/'))) throw Error('请先确认接入的服务端');
  const headers = new Headers(options.headers);
  if (pageInstance !== null) headers.set('X-MC-Instance', encodeURIComponent(pageInstance));
  const response = await fetch(path, {...options, headers, mode:'same-origin'});
  if (response.status === 412) { instanceChanged(); throw Error('服务端已切换，请刷新面板'); }
  return response;
}

async function showInFinder(button, target) {
  if (button.disabled) return;
  button.disabled = true;
  try {
    const response = await panelRequest('/api/finder',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(target)});
    const result = await response.json();
    if (!response.ok) throw Error(result.error || '无法打开访达');
  } catch (error) { notice(error.message,true); }
  finally { button.disabled = false; }
}
byId('revealBindingDir').onclick = event => showInFinder(event.currentTarget,{target:'directory'});

const instanceDialog = byId('instanceDialog');
let picking = false, setupTrigger;
let inspected, pendingInstance;
function instanceFeedback(text, error = false) {
  const message = byId('instanceFeedback');
  message.classList.toggle('field-error', error);
  message.textContent = text;
}
function chooseDirectory(dir) {
  inspected = null;
  byId('instanceTitle').textContent = '接入服务端';
  byId('chooseInstance').hidden = false;
  byId('instanceProfile').hidden = true;
  byId('instanceDir').value = dir;
  byId('browseInstance').hidden = !registry.canBrowse;
  instanceFeedback('');
}
function setupVisible(visible) {
  byId('instanceLanding').hidden = !visible;
  byId('sidebar').hidden = byId('mainContent').hidden = visible;
}
function openInstancePicker(dir = '') {
  if (!registry || instanceStale || pendingInstance) return;
  closeInstanceMenu();
  setDrawer(false);
  setupTrigger = document.activeElement;
  picking = true;
  chooseDirectory(dir);
  byId('setupChoices').hidden = true;
  byId('savedSetup').hidden = true;
  byId('closeInstance').hidden = false;
  setupVisible(true);
  byId('instanceDir').focus();
}
function closePicker() {
  if (!picking || byId('closeInstance').disabled) return;
  pendingInstance?.abort();
  pendingInstance = null;
  picking = false;
  setInstanceBusy(false);
  byId('chooseInstance').hidden = byId('instanceProfile').hidden = byId('closeInstance').hidden = true;
  instanceFeedback('');
  if (hasPanelInstance()) {
    setupVisible(false);
    showView();
    (setupTrigger?.getClientRects().length ? setupTrigger : byId('menuButton').getClientRects().length ? byId('menuButton') : byId('switchInstance')).focus();
  } else {
    showSetupChoices();
    byId(registry.canProvision ? 'createSetup' : 'openSetup').focus();
  }
}
function showSetupChoices() {
  setText('instanceTitle',registry.canProvision ? '添加服务端' : '接入服务端');
  byId('createSetup').hidden = !registry.canProvision;
  byId('setupChoices').hidden = false;
  byId('savedSetup').hidden = !registry?.recent?.length;
}
function setInstanceBusy(busy, selecting = false) {
  byId('chooseInstance').inert = byId('instanceProfile').inert = busy;
  byId('closeInstance').disabled = selecting;
  instanceDialog.setAttribute('aria-busy', String(busy));
}
async function instanceWork(text, selecting, action) {
  if (pendingInstance || !picking) return;
  const request = new AbortController();
  const current = () => request === pendingInstance && picking;
  pendingInstance = request;
  setInstanceBusy(true, selecting);
  instanceFeedback(text);
  try { await action(current, request.signal); }
  catch (error) { if (current()) instanceFeedback(error.message || '操作失败，请重试', true); }
  finally { if (request === pendingInstance) { pendingInstance = null; setInstanceBusy(false); } }
}
async function postInstance(action, body, signal) {
  const response = await panelRequest('/api/instances/' + action, {
    method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body), signal
  });
  const data = await response.json();
  if (!response.ok) throw Error(data.error || '面板未能完成这项操作');
  return data;
}
function entryMode() {
  const manual = byId('instanceEntry').selectedOptions[0]?.dataset.manual === 'true';
  byId('manualEntryLabel').hidden = !manual;
  byId('manualEntry').required = manual;
  byId('manualEntry').disabled = !manual;
  return manual;
}
function showInstanceProfile(data) {
  if (!data || typeof data.dir !== 'string' || !data.dir || (data.entries != null && !Array.isArray(data.entries))) throw Error('无法识别服务端目录，请重选后再试');
  inspected = data;
  byId('chooseInstance').hidden = true;
  byId('instanceProfile').hidden = false;
  const editing = data.confirmed && data.dir === pageInstance;
  byId('instanceTitle').textContent = editing ? '编辑服务端资料' : '确认服务端资料';
  byId('selectInstance').textContent = editing ? '保存服务端资料' : '确认接入';
  const path = byId('inspectedDir'), letters = Array.from(data.dir), middle = Math.ceil(letters.length / 2);
  path.title = data.dir;
  path.replaceChildren(make('span',letters.slice(0,middle).join('')),make('span',letters.slice(middle).join('')));
  const select = byId('instanceEntry'), entries = [...new Set([...(data.entries || []), data.entry].filter(Boolean))];
  select.replaceChildren(new Option('选择启动入口', ''));
  for (const entry of entries) select.add(new Option(entry === '.mc-panel/launch.json' ? (data.configPath || entry) + '（自定义命令）' : entry, entry));
  const manual = new Option('手动填写……', 'manual:');
  manual.dataset.manual = 'true';
  select.add(manual);
  if (data.entry) select.value = data.entry;
  else if (entries.length === 1) select.value = entries[0];
  else if (!entries.length) select.value = manual.value;
  else select.selectedIndex = 0;
  byId('manualEntry').value = '';
  entryMode();
  byId('instanceName').value = data.name || '';
  byId('instancePack').value = data.packName || '';
  byId('instancePackVersion').value = data.packVersion || '';
  instanceFeedback('');
}
async function inspectInstance(browse = false) {
  await instanceWork(browse ? '正在打开文件夹选择器……' : '正在识别目录……', false, async (current, signal) => {
    const input = byId('instanceDir');
    if (browse) {
      const choice = await postInstance('browse', {}, signal);
      if (!current()) return;
      if (!choice.dir) { instanceFeedback('已取消选择文件夹'); return; }
      input.value = choice.dir;
      instanceFeedback('正在识别目录……');
    }
    const data = await postInstance('inspect', {dir:input.value}, signal);
    if (current()) showInstanceProfile(data);
  });
  if (picking && inspected && !pendingInstance) byId('instanceEntry').focus();
}
async function selectInstance(body) {
  await instanceWork('正在切换服务端……', true, async (current, signal) => {
    const selected = await postInstance('select', body, signal);
    if (!selected.active) throw Error('服务端未确认，请重试');
    if (current()) reloadInstance();
  });
}

const instanceMenu = byId('instancePop'), switcher = byId('switchInstance');
let menuAnchor = switcher;
function closeInstanceMenu(focus = false) {
  if (!instanceMenu.matches(':popover-open')) return;
  instanceMenu.hidePopover();
  menuAnchor.setAttribute('aria-expanded','false');
  if (focus) menuAnchor.focus();
}
function showServerIcon(mark, record) {
  if (!record?.icon) return;
  const image = make('img');
  image.alt = '';
  image.onload = () => mark.replaceChildren(image);
  image.src = '/api/instances/icon?' + new URLSearchParams({dir:record.dir});
}
async function openInstanceMenu(event) {
  if (!registry || instanceStale || pendingInstance) return;
  menuAnchor = event?.currentTarget || switcher;
  if (instanceMenu.matches(':popover-open')) { closeInstanceMenu(true); return; }
  const render = data => {
    const target = byId('recentInstances');
    const existing = new Map(Array.from(target.children,li => [li.dataset.key,li]));
    const rows = data.recent.map(record => {
      const key = JSON.stringify([record.dir,Boolean(record.icon)]);
      let li = existing.get(key);
      if (!li) {
        li = make('li'); li.dataset.key = key;
        const use = make('button',undefined,'ghost'), label = make('span',undefined,'instance-label');
        use.type = 'button'; use.setAttribute('role','menuitem');
        label.append(make('strong'),make('small'),make('small',record.dir));
        const mark = byId('switchInstance').querySelector('.server-mark').cloneNode(false);
        const icon = monitorSvg('svg',{class:'ui-icon','aria-hidden':'true'});
        icon.append(monitorSvg('use',{href:'#i-server'})); mark.append(icon); showServerIcon(mark,record);
        use.append(mark,label,make('span',undefined,'dot')); li.append(use);
        use.onclick = async () => {
          if (pendingInstance) return;
          if (record.dir === pageInstance) { closeInstanceMenu(true); return; }
          const request = new AbortController();
          pendingInstance = request; instanceMenu.inert = true;
          try { await postInstance('select',{dir:record.dir},request.signal); reloadInstance(); }
          catch (error) { setText('switchFeedback',error.message); }
          finally { pendingInstance = null; instanceMenu.inert = false; }
        };
      }
      const use = li.firstElementChild, [,label,dot] = use.children, [name,version] = label.children;
      const state = record.dir === pageInstance && connected ? panelData?.game.state : data.states?.[record.dir];
      const stateText = {online:'运行中',starting:'开服中','startup-failed':'启动失败','restart-pending':'即将重启',offline:'已停服',unresponsive:'服务端未响应'}[state] || '状态未知';
      dot.dataset.state = state || ''; dot.title = stateText;
      putMonitorText(name,record.name || record.dir);
      const identity = (record.dir === pageInstance && panelData?.identity) || record.identity;
      version.hidden = !identity;
      if (identity) setPlatformVersion(version,identity);
      use.title = stateText + ' · ' + record.dir;
      use.setAttribute('aria-label',[record.name, identity && version.textContent, stateText, record.dir].filter(Boolean).join('，'));
      return li;
    });
    syncMonitorRows(target,rows);
  };
  byId('instanceDraftWarning').hidden = !(hasWorldDraft() || command.value.trim());
  byId('addInstanceChoices').hidden = true;
  if (registry.canProvision) byId('addInstance').setAttribute('aria-expanded','false');
  setText('switchFeedback','');
  // 先显示缓存，只在打开切换器时重新核对其他实例的状态。
  render(registry);
  instanceMenu.showPopover();
  positionPanelMenu(instanceMenu,menuAnchor,true);
  menuAnchor.setAttribute('aria-expanded','true');
  instanceMenu.querySelector('button').focus();
  try {
    const res = await panelRequest('/api/instances?versions=1');
    if (!res.ok || !instanceMenu.matches(':popover-open')) return;
    const data = await res.json();
    if (data.active !== pageInstance) { closeInstanceMenu(); instanceChanged(); return; }
    if (JSON.stringify([data.recent,data.states]) !== JSON.stringify([registry.recent,registry.states])) {
      const focused = document.activeElement;
      registry = data; render(data); positionPanelMenu(instanceMenu,menuAnchor,true);
      if (focused && !focused.isConnected) instanceMenu.querySelector('button')?.focus();
    }
  } catch (error) { if (instanceMenu.matches(':popover-open')) setText('switchFeedback',error.message); }
}
switcher.onclick = openInstanceMenu;
switcher.onkeydown = event => {
  if (event.key === 'ArrowDown') { event.preventDefault(); void openInstanceMenu(); }
};
instanceMenu.onkeydown = event => {
  const buttons = [...instanceMenu.querySelectorAll('button')].filter(button => !button.closest('[hidden]')), i = buttons.indexOf(document.activeElement);
  if (event.key === 'ArrowLeft' && !byId('addInstanceChoices').hidden) {
    event.preventDefault(); toggleAddChoices(false); byId('addInstance').focus(); return;
  }
  if (registry.canProvision && event.key === 'ArrowRight' && document.activeElement === byId('addInstance')) {
    event.preventDefault(); toggleAddChoices(true); return;
  }
  if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); closeInstanceMenu(true); }
  if (event.key === 'Tab') closeInstanceMenu(true);
  if (['ArrowDown','ArrowUp'].includes(event.key)) {
    event.preventDefault(); buttons[(i + (event.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length].focus();
  }
};
document.addEventListener('pointerdown', e => {
  if (!instanceMenu.contains(e.target) && !menuAnchor.contains(e.target)) closeInstanceMenu();
});
function toggleAddChoices(open) {
  byId('addInstanceChoices').hidden = !open;
  byId('addInstance').setAttribute('aria-expanded', String(open));
  positionPanelMenu(instanceMenu,menuAnchor,true);
  if (open) byId('createFromMenu').focus();
}
byId('addInstance').onclick = () => registry.canProvision ? toggleAddChoices(byId('addInstanceChoices').hidden) : openInstancePicker();
byId('createFromMenu').onclick = () => window.openCreateServer(menuAnchor);
byId('attachFromMenu').onclick = () => openInstancePicker();
byId('savedSetup').onclick = openInstanceMenu;
byId('openSetup').onclick = () => openInstancePicker(registry.initialDir || '');
byId('createSetup').onclick = event => window.openCreateServer(event.currentTarget);
byId('editInstance').onclick = () => { openInstancePicker(pageInstance); void inspectInstance(); };
byId('removeInstance').onclick = async event => {
  const button = event.currentTarget, name = panelData?.identity?.name;
  if (!name || button.disabled) return;
  if (!await confirmAction('从面板移除「' + name + '」？', '只从面板列表移除，不删除服务端文件和存档。面板为它保存的计划任务、指标历史和联机入口等记录会一起清除。', '移除', {danger:true, match:name, matchLabel:'服名'})) return;
  button.disabled = true;
  button.setAttribute('aria-busy','true');
  try { await postInstance('remove', {name}); reloadInstance(); }
  catch (error) { notice(error.message || '移除失败，请重试', true); }
  finally { button.removeAttribute('aria-busy'); paintWorldControls(); }
};
byId('closeInstance').onclick = closePicker;
document.addEventListener('keydown', event => { if (picking && event.key === 'Escape' && !event.defaultPrevented) closePicker(); });
byId('chooseAgain').onclick = () => { chooseDirectory(inspected.dir); byId('instanceDir').focus(); };
byId('browseInstance').onclick = () => inspectInstance(true);
byId('instancePathForm').onsubmit = event => { event.preventDefault(); void inspectInstance(); };
byId('instanceEntry').onchange = () => { if (entryMode()) byId('manualEntry').focus(); };
byId('instanceProfile').onsubmit = event => {
  event.preventDefault();
  if (!inspected || pendingInstance) return;
  const entry = (entryMode() ? byId('manualEntry') : byId('instanceEntry')).value;
  const name = byId('instanceName').value.trim();
  if (!entry.trim() || !name) { instanceFeedback('请填写启动入口和服名', true); return; }
  const values = {entry, name, packName:byId('instancePack').value.trim(), packVersion:byId('instancePackVersion').value.trim()};
  const saved = inspected.confirmed && Object.entries(values).every(([k,v]) => (inspected[k] || '') === v);
  void selectInstance(saved ? {dir:inspected.dir} : {dir:inspected.dir,...values});
};
byId('refreshInstance').onclick = reloadInstance;
byId('viewOldInstance').onclick = () => byId('instanceChanged').close();

async function loadInstances() {
  if (pageInstance !== undefined) return;
  const retry = byId('retryInstances');
  retry.hidden = true;
  try {
    // 启动时这一个发现请求不带实例，任何读取与操作都要等它完成。
    const response = await fetch('/api/instances');
    if (response.status === 404 || response.status === 405) pageInstance = null;
    else {
      if (!response.ok) throw Error('读取服务端列表失败，请重试');
      const data = await response.json();
      if (typeof data.active !== 'string' || !Array.isArray(data.recent)) throw Error('服务端列表格式无效，请刷新后重试');
      registry = data;
      pageInstance = data.active;
    }
    const active = hasPanelInstance();
    document.documentElement.dataset.session = active ? 'active' : 'unbound';
    setupVisible(!active);
    switcher.disabled = !registry;
    if (!registry?.canProvision) {
      setText('addInstanceLabel','接入已有目录');
      byId('addInstance').removeAttribute('aria-controls');
      byId('addInstance').removeAttribute('aria-expanded');
    }
    byId('removeInstance').hidden = byId('editInstance').hidden = !registry || !active;
    for (const id of ['revealBindingDir','revealCrash']) byId(id).hidden = !active || !registry?.canReveal;
    byId('savedSetup').hidden = active || !registry?.recent?.length;
    for (const el of document.querySelectorAll('.panel-version')) el.textContent = registry?.version || '—';
    const dataLocation = [registry?.dataDirectory, registry?.database].find(path => typeof path === 'string' && path.trim());
    setPath('dataLocation', dataLocation, '当前面板未提供数据目录');
    if (!active) byId('instanceLanding').append(byId('panelAbout'));
    const record = registry?.recent.find(item => item.dir === pageInstance);
    for (const mark of document.querySelectorAll('.instance-switch .server-mark,.dash-world-icon')) showServerIcon(mark,record);
    const launch = new URL(location.href);
    const setup = launch.searchParams.get('setup') === '1';
    const dir = launch.searchParams.get('dir') || registry?.initialDir || '';
    if (setup) {
      launch.searchParams.delete('setup'); launch.searchParams.delete('dir');
      window.history.replaceState(null, '', launch);
    }
    if (active) showView();
    if (registry && (setup || !active && !registry.canProvision)) openInstancePicker(dir);
    else if (registry && !active) showSetupChoices();
    if (active) { await poll(); window.focusCreatedServer?.(); }
  } catch (error) {
    setText('instanceTitle','无法读取接入资料');
    instanceFeedback(error.message, true);
    retry.hidden = false;
  } finally { enableMotionAfterPaint(); }
}
byId('retryInstances').onclick = loadInstances;
