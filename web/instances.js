'use strict';

// undefined 表示正在识别面板，null 表示旧版单实例接口；绑定目录在本页生命周期内固定。
let pageInstance, registry, instanceStale = false, reloadingInstance = false;
function hasPanelInstance() {
  return !instanceStale && !reloadingInstance && (pageInstance === null || Boolean(pageInstance));
}
function reloadInstance() {
  reloadingInstance = true;
  const url = new URL(location.href);
  url.searchParams.delete('setup'); url.searchParams.delete('dir'); url.hash = 'overview';
  window.history.replaceState(null, '', url);
  window.removeEventListener('beforeunload', beforeDraftUnload);
  location.reload();
}
function instanceChanged() {
  if (instanceStale || reloadingInstance) return;
  instanceStale = true;
  connected = false;
  clearTimeout(pollTimer);
  byId('status').textContent = '服务端已切换';
  byId('status').classList.remove('up');
  byId('sync').textContent = '旧页已停止同步';
  for (const id of ['switchInstance', 'openSetup']) {
    const button = byId(id);
    button.textContent = '刷新面板'; button.onclick = reloadInstance; button.removeAttribute('aria-haspopup');
  }
  window.updateMonitorView?.(); window.updatePlayerHistory?.(); window.updateRoutesView?.();
  const dialog = byId('instanceChanged');
  if (!dialog.open) dialog.showModal();
}
async function panelRequest(path, options = {}) {
  const url = new URL(path, location.origin);
  if (url.origin !== location.origin || !url.pathname.startsWith('/api/')) throw Error('需要本机面板接口');
  if (instanceStale || reloadingInstance) throw Error('服务端已切换，请刷新面板');
  if (pageInstance === undefined || (!hasPanelInstance() && !url.pathname.startsWith('/api/instances/'))) throw Error('请先确认接入的服务端');
  const headers = new Headers(options.headers);
  if (pageInstance !== null) headers.set('X-MC-Instance', encodeURIComponent(pageInstance));
  const response = await fetch(path, {...options, headers, mode:'same-origin'});
  if (response.status === 412) { instanceChanged(); throw Error('服务端已切换，请刷新面板'); }
  return response;
}

const instanceDialog = byId('instanceDialog');
let inspected, pendingInstance;
function instanceFeedback(text, error = false) {
  const message = byId('instanceFeedback');
  message.classList.toggle('field-error', error);
  message.textContent = text;
}
function chooseDirectory(dir) {
  inspected = null;
  byId('instanceTitle').textContent = pageInstance ? '切换服务端' : '接入服务端';
  byId('chooseInstance').hidden = false;
  byId('instanceProfile').hidden = true;
  byId('instanceDir').value = dir;
  byId('browseInstance').hidden = !registry.canBrowse;
  const recent = registry.recent.filter(item => typeof item?.dir === 'string' && item.dir && item.dir !== pageInstance);
  byId('recentGroup').hidden = !recent.length;
  byId('recentInstances').replaceChildren(...recent.map(item => {
    const li = make('li'), use = make('button');
    use.type = 'button';
    use.append(make('strong', item.name || item.dir), make('small', item.dir));
    use.setAttribute('aria-label', '切换到 ' + (item.name || item.dir) + '，' + item.dir);
    use.onclick = () => {
      // 已保存的入口若改名，保留目录供重新识别。
      byId('instanceDir').value = item.dir;
      void selectInstance({dir:item.dir});
    };
    li.append(use);
    return li;
  }));
  instanceFeedback('');
}
function openInstancePicker(dir = '') {
  if (!registry || instanceStale || instanceDialog.open) return;
  chooseDirectory(dir);
  byId('instanceDraftWarning').hidden = !(document.querySelector('[data-dirty="true"]') || byId('command').value.trim());
  instanceDialog.showModal();
  byId('instanceDir').focus();
}
function closePicker() {
  if (byId('closeInstance').disabled) return;
  pendingInstance?.abort();
  pendingInstance = null;
  setInstanceBusy(false);
  instanceDialog.close();
  if (!pageInstance) byId('openSetup').focus();
}
function setInstanceBusy(busy, selecting = false) {
  byId('chooseInstance').inert = byId('instanceProfile').inert = busy;
  byId('closeInstance').disabled = selecting;
  instanceDialog.setAttribute('aria-busy', String(busy));
}
async function instanceWork(text, selecting, action) {
  if (pendingInstance || !instanceDialog.open) return;
  const request = new AbortController();
  const current = () => request === pendingInstance && instanceDialog.open;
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
  byId('instanceTitle').textContent = editing ? '编辑接入资料' : '确认接入资料';
  byId('selectInstance').textContent = editing ? '保存接入资料' : '确认并接入';
  byId('inspectedDir').textContent = data.dir;
  const select = byId('instanceEntry'), entries = [...new Set([...(data.entries || []), data.entry].filter(Boolean))];
  select.replaceChildren(new Option('请选择启动入口', ''));
  for (const entry of entries) select.add(new Option(entry === '.mc-panel/launch.json' ? (data.configPath || entry) + '（自定义命令）' : entry, entry));
  const manual = new Option('手动填写…', 'manual:');
  manual.dataset.manual = 'true';
  select.add(manual);
  if (data.entry) select.value = data.entry;
  else if (entries.length === 1) select.value = entries[0];
  else if (!entries.length) manual.selected = true;
  byId('manualEntry').value = '';
  entryMode();
  byId('instanceName').value = data.name || '';
  byId('instancePack').value = data.packName || '';
  byId('instancePackVersion').value = data.packVersion || '';
  instanceFeedback('');
}
async function inspectInstance(browse = false) {
  await instanceWork(browse ? '正在打开文件夹选择器…' : '正在识别目录…', false, async (current, signal) => {
    const input = byId('instanceDir');
    if (browse) {
      const choice = await postInstance('browse', {}, signal);
      if (!current()) return;
      if (!choice.dir) { instanceFeedback('已取消选择文件夹'); return; }
      input.value = choice.dir;
      instanceFeedback('正在识别目录…');
    }
    const data = await postInstance('inspect', {dir:input.value}, signal);
    if (current()) showInstanceProfile(data);
  });
  if (instanceDialog.open && inspected && !pendingInstance) byId('instanceEntry').focus();
}
async function selectInstance(body) {
  await instanceWork('正在切换服务端…', true, async (current, signal) => {
    const selected = await postInstance('select', body, signal);
    if (!selected.active) throw Error('服务端未确认，请重试');
    if (current()) reloadInstance();
  });
}

byId('switchInstance').onclick = () => openInstancePicker();
byId('openSetup').onclick = () => openInstancePicker(registry.initialDir || '');
byId('editInstance').onclick = () => { openInstancePicker(pageInstance); void inspectInstance(); };
byId('closeInstance').onclick = closePicker;
instanceDialog.oncancel = event => { event.preventDefault(); closePicker(); };
byId('chooseAgain').onclick = () => { chooseDirectory(inspected.dir); byId('instanceDir').focus(); };
byId('browseInstance').onclick = () => inspectInstance(true);
byId('instancePathForm').onsubmit = event => { event.preventDefault(); void inspectInstance(); };
byId('instanceEntry').onchange = () => { if (entryMode()) byId('manualEntry').focus(); };
byId('instanceProfile').onsubmit = event => {
  event.preventDefault();
  if (!inspected || pendingInstance) return;
  const entry = (entryMode() ? byId('manualEntry') : byId('instanceEntry')).value;
  const name = byId('instanceName').value.trim();
  if (!entry.trim() || !name) { instanceFeedback('请填写启动入口和服务器名称', true); return; }
  void selectInstance({dir:inspected.dir, entry, name, packName:byId('instancePack').value.trim(), packVersion:byId('instancePackVersion').value.trim()});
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
      if (typeof data.active !== 'string' || !Array.isArray(data.recent)) throw Error('服务端列表格式无效，请重新读取');
      registry = data;
      pageInstance = data.active;
    }
    const active = hasPanelInstance();
    document.documentElement.dataset.session = active ? 'active' : 'unbound';
    byId('instanceLanding').hidden = active;
    byId('mainContent').hidden = !active;
    byId('switchInstance').hidden = byId('editInstance').hidden = !registry || !active;
    if (!active) {
      byId('landingTitle').textContent = '接入第一台服务端';
      byId('landingText').textContent = '选择服务端根目录，再确认启动入口和服名。';
      byId('openSetup').hidden = false;
    }
    const launch = new URL(location.href);
    const setup = launch.searchParams.get('setup') === '1';
    const dir = launch.searchParams.get('dir') || registry?.initialDir || '';
    if (setup) {
      launch.searchParams.delete('setup'); launch.searchParams.delete('dir');
      window.history.replaceState(null, '', launch);
    }
    if (registry && (setup || !active)) openInstancePicker(dir);
    if (active) { showView(); void poll(); }
  } catch (error) {
    byId('landingTitle').textContent = '无法读取接入资料';
    byId('landingText').textContent = error.message;
    retry.hidden = false;
  }
}
byId('retryInstances').onclick = loadInstances;
