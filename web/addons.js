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
  try { const url = new URL(value); return ['https:','http:'].includes(url.protocol) ? url.href : ''; }
  catch { return ''; }
}

if (typeof document !== 'undefined') (() => {
  const rows = byId('addonRows'), menu = byId('addonMenu'), detail = byId('addonDetail');
  const listPanel = byId('addonDrop'), search = byId('addonSearch'), input = byId('addonFiles');
  let kind = '', items = [], selected, anchor, listing, listed = false, working = false, controlsKey = '';
  const updates = new Map();
  const status = (message, error = false) => {
    setText('addonStatus', message);
    byId('addonStatus').classList.toggle('field-error', error);
  };
  function current() { return hasPanelInstance() && byId('workspace').dataset.view === 'addons'; }
  function locked() { return !connected || panelData?.game?.processActive || panelData?.game?.online || panelData?.world?.busy; }
  function controls(force = false) {
    if (!current()) return;
    const stop = locked(), blocked = working || stop || !listed;
    const key = [stop,working,listed].join('/');
    if (!force && controlsKey === key) return;
    controlsKey = key;
    for (const el of [byId('addonUpload'), byId('addonTrash'), byId('addonUpdateAll'), ...rows.querySelectorAll('[data-stop]')]) {
      el.disabled = blocked;
      el.title = stop ? '停服后可改' : '';
    }
    byId('addonCheck').disabled = working || !listed;
    for (const tab of byId('addonKinds').querySelectorAll('button')) tab.disabled = working;
  }
  function more(item, button) {
    if (menu.matches(':popover-open')) menu.hidePopover();
    selected = item; anchor = button;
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
  menu.onkeydown = event => {
    if (event.key === 'Escape') { event.preventDefault(); closeMenu(); }
    if (['ArrowUp','ArrowDown'].includes(event.key)) {
      event.preventDefault();
      const buttons = [...menu.querySelectorAll('button:not(:disabled)')];
      buttons[(buttons.indexOf(document.activeElement) + (event.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length].focus();
    }
  };
  function avatar(item) {
    const letters = Array.from(item.name || item.file);
    const box = make('span',(letters[0] || '·').toLocaleUpperCase(),'dash-avatar');
    box.setAttribute('aria-hidden','true');
    box.dataset.tone = Math.abs(letters.reduce((h,c) => (Math.imul(h,31) + c.codePointAt(0)) | 0,0)) % 5;
    if (item.logo?.startsWith('/api/addons/')) {
      const image = make('img');
      image.alt = ''; image.loading = 'lazy'; image.onerror = () => image.replaceWith(box);
      image.src = item.logo;
      return image;
    }
    return box;
  }
  function renderRow(item) {
    const row = make('tr'), name = make('td'), label = make('div',undefined,'addon-label'), wrap = make('div',undefined,'addon-name');
    const title = make('strong',item.name || item.file);
    if (item.version) title.append(make('span',' ' + item.version,'addon-version'));
    const caption = [item.id && item.id !== item.file && item.id,item.file].filter(Boolean).join(' · ');
    label.append(title,make('small',caption)); name.title = caption;
    if (item.warning) label.append(make('small','无法读取信息','warn'));
    const update = updates.get(item.file);
    if (update?.state === 'available') {
      const apply = make('button','可更新 ' + update.version,'ghost addon-update');
      apply.type = 'button'; apply.dataset.stop = ''; apply.onclick = () => applyUpdates(item.file);
      label.append(apply);
    }
    wrap.append(avatar(item),label); name.append(wrap);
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
    button.type = 'button'; button.setAttribute('aria-label',(item.name || item.file) + '的操作'); button.setAttribute('aria-haspopup','menu');
    button.onclick = () => more(item,button); actions.append(button);
    row.append(name,side,make('td',addonSize(item.size),'numeric'),stateCell,actions);
    return row;
  }
  function draw() {
    const visible = items.filter(item => addonMatches(item,search.value));
    setText('addonCount', items.length + ' 个 · 已禁用 ' + items.filter(item => !item.enabled).length);
    rows.replaceChildren(...visible.map(renderRow));
    if (!visible.length) {
      const row = make('tr'), cell = make('td',items.length ? '没有匹配的文件' : '目录中还没有文件','empty');
      cell.colSpan = 5; row.append(cell); rows.append(row);
    }
    byId('addonUpdateAll').hidden = !items.some(item => updates.get(item.file)?.state === 'available');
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
  async function list() {
    listing?.abort();
    const request = new AbortController();
    listing = request;
    try {
      const data = await read(await panelRequest('/api/addons?kind=' + kind,{signal:request.signal}));
      if (listing !== request) return;
      items = data.items || []; listed = true; draw();
    } catch (error) { if (!request.signal.aborted) { listed = false; controls(true); status(error.message,true); } }
    finally { if (listing === request) listing = null; }
  }
  async function action(run) {
    if (working || !current() || !listed) return;
    working = true; controls(true);
    byId('addonResults').hidden = true;
    try { await run(); }
    catch (error) { status(error.message,true); }
    finally { working = false; controls(true); }
  }
  function results(entries) {
    const list = byId('addonResults');
    list.replaceChildren(...entries.map(entry => make('li',entry.file + ' · ' + (entry.message || entry.state),entry.state === 'error' ? 'field-error' : 'hint')));
    list.hidden = !entries.length;
  }
  function applyUpdates(file) {
    if (locked()) return;
    void action(async () => {
      if (!await confirmAction(file ? '更新这个文件？' : '更新所有可更新的文件？','下载并校验新文件后，旧文件将移到废纸篓。','更新')) return;
      status('正在下载并校验…');
      const data = await post('update',file ? {file} : {all:true});
      for (const row of data.results) if (row.state === 'updated') updates.delete(row.file);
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
          const replace = () => confirmAction('替换同名文件？',file.name + ' 已存在。旧文件将移到废纸篓。','替换文件',{danger:true});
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
          completed.push({file:file.name,message:data.warning || data.message || '已上传'});
        } catch (error) { completed.push({file:file.name,state:'error',message:error.message}); }
      }
      status('上传结束'); results(completed); await list();
    });
  }
  byId('addonTrash').onclick = () => {
    const item = selected; closeMenu();
    if (locked()) return;
    void action(async () => {
      if (!await confirmAction('移到废纸篓？',item.file,'移到废纸篓',{danger:true})) return;
      const data = await post('delete',{file:item.file});
      status(data.message || '已移到废纸篓'); updates.delete(item.file); await list();
    });
  };
  byId('addonDetails').onclick = () => {
    closeMenu();
    const item = selected, info = byId('addonInfo');
    setText('addonTitle',item.name || item.file);
    setText('addonDescription',item.description || item.warning || '');
    info.replaceChildren();
    for (const [key,value] of [['文件',item.file],['ID',item.id],['版本',item.version],['大小',addonSize(item.size)],['适用端',{client:'仅客户端',server:'仅服务端',both:'客户端与服务端'}[item.environment]],
      ['作者',item.authors?.join('、')],['依赖声明',item.dependencies?.join('\n')],['主页',addonLink(item.homepage)],['源码',addonLink(item.source)],['SHA-1',item.sha1]]) {
      if (!value) continue;
      const group = make('div'), dd = make('dd');
      if (key === '主页' || key === '源码') { const link = make('a',value); link.href = value; link.target = '_blank'; link.rel = 'noopener noreferrer'; dd.append(link); }
      else dd.textContent = value;
      group.append(make('dt',key),dd); info.append(group);
    }
    detail.showModal(); byId('addonClose').focus();
  };
  byId('addonClose').onclick = () => detail.close();
  detail.addEventListener('close',() => anchor?.focus());
  byId('addonCheck').onclick = () => action(async () => {
    status('正在检查 Modrinth 更新…');
    const data = await post('check',{});
    updates.clear();
    for (const row of data.results) updates.set(row.file,row);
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
  window.paintAddonControls = controls;
  window.updateAddonView = () => {
    if (!current()) { listing?.abort(); listing = null; if (!working) kind = ''; return; }
    const kinds = addonKindsFor(panelData?.identity?.platform);
    if (!kinds.length) return;
    byId('addonKinds').hidden = kinds.length !== 2;
    const requested = new URLSearchParams(location.hash.split('?')[1]).get('kind');
    const next = kinds.includes(requested) ? requested : kinds[0];
    if (kind === next || working) return;
    kind = next; listed = false; items = []; updates.clear();
    search.value = ''; rows.replaceChildren(); setText('addonCount','');
    byId('addonResults').hidden = true; byId('addonUpdateAll').hidden = true;
    markMonitorSegment('addonKinds',kind);
    status('读取文件中…'); controls(true);
    void list().then(() => { if (listed && kind === next && byId('addonStatus').textContent === '读取文件中…') status(''); });
  };
})();
