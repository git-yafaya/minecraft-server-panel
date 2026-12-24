'use strict';

// 新建向导三步：类型与版本、名称与位置、确认并创建。只在第三步点「创建服务端」后才写文件，前面的输入可往返修改。
// 第四个面板是创建进度，它占用第三步的位置，不单独算一步。
(() => {
  const dialog = byId('createDialog'), form = byId('createForm');
  const steps = [...byId('createSteps').querySelectorAll('button')];
  const panes = [['createType','createVersionPane'],['createLocationPane'],['createEulaPane'],['createProgress']].map(ids => ids.map(byId));
  const progressStep = 3;
  const version = byId('createVersion'), loader = byId('createLoader'), more = byId('createMore');
  const name = byId('createName'), parent = byId('createParent'), port = byId('createPort'), eula = byId('createEula');
  const next = byId('createNext'), previous = byId('createBack'), retry = byId('retryCreate'), cancel = byId('cancelCreate');
  const type = () => form.elements.serverType.value;
  const usesLoader = () => ['fabric','neoforge'].includes(type());
  const parentKey = 'mc-panel.create-parent.v2';
  const java8Reason = '需要 Java 8，当前系统无法自动安装';
  const versionHint = byId('createVersionHint'), catalogs = new Map();
  const typeNames = {paper:'Paper', fabric:'Fabric', neoforge:'NeoForge', vanilla:'原版'};
  let step, opener, reader, retryAction, task, dirty = false, leaveOnCancel = false;
  let prefetch, defaults, memory, versionType, loaderKey;
  function message(text, error = false) {
    const field = byId('createFeedback');
    field.classList.toggle('field-error', error);
    putMonitorText(field, text);
  }
  function paintControls() {
    const shown = Math.min(step, progressStep - 1);
    steps.forEach((button, i) => {
      button.disabled = !!task || step === progressStep || i >= shown;
      button.toggleAttribute('data-complete', i < shown);
      if (i === shown) button.setAttribute('aria-current','step'); else button.removeAttribute('aria-current');
    });
    previous.hidden = step === 0 || step === progressStep || !!task;
    retry.hidden = !retryAction;
    cancel.hidden = !task;
    byId('closeCreate').hidden = !!task;
    next.hidden = step === progressStep;
    next.textContent = step === 2 ? '创建服务端' : '下一步';
    next.disabled = !!reader || step === 0 && (!version.value || usesLoader() && !loader.value) || step === 1 && !defaults || step === 2 && !eula.checked;
    panes[1][0].inert = !!reader;
    form.setAttribute('aria-busy', String(!!reader || !!task));
    version.setAttribute('aria-busy', String(step === 0 && !!reader && type() !== versionType));
    loader.setAttribute('aria-busy', String(step === 0 && !!reader && usesLoader() && type() + '/' + version.value !== loaderKey));
  }
  function setStep(index, focus = true) {
    reader?.abort(); reader = null; retryAction = null; step = index;
    panes.forEach((group, i) => group.forEach(pane => { pane.hidden = i !== step; }));
    message(''); paintControls();
    if (focus) {
      (step === 0 ? form.querySelector('input:checked') : panes[step][0]).focus();
      enterSegment(panes[step][0]);
    }
    if (step === 0) void loadVersions();
    if (step === 1 && !defaults) void loadDefaults();
    if (step === 2) showSummary();
  }
  async function readForm(hint, work, onRetry, onError) {
    reader?.abort();
    const request = new AbortController();
    reader = request; retryAction = null; message(hint); paintControls();
    try {
      const result = await work(request.signal);
      if (reader === request) message(result || '');
    } catch (error) {
      if (reader === request) { retryAction = onRetry; message(error.message, true); onError?.(error); }
    } finally { if (reader === request) { reader = null; paintControls(); } }
  }
  function catalogFor(platform) {
    if (!catalogs.has(platform)) {
      const request = provisionRequest('versions?' + new URLSearchParams({type:platform}), undefined, prefetch.signal).then(data => {
        if (!Array.isArray(data?.versions) || !data.versions.length) throw Error('没有可用的游戏正式版');
        return data;
      });
      catalogs.set(platform, request);
      // 预取失败只在当前步骤提示，下次选择或重试会重新请求。
      request.catch(() => { if (catalogs.get(platform) === request) catalogs.delete(platform); });
    }
    return catalogs.get(platform);
  }
  function fillOptions(select, values, empty, disabled = []) {
    if (!Array.isArray(values) || !values.length) throw Error(empty);
    const blocked = new Set(disabled);
    const options = values.map(value => {
      const option = new Option(value, value);
      if (blocked.has(value)) { option.disabled = true; option.title = java8Reason; }
      return option;
    });
    const first = options.findIndex(option => !option.disabled);
    if (first < 0) {
      const placeholder = new Option('无可用版本', '');
      placeholder.hidden = true; options.unshift(placeholder);
    }
    select.replaceChildren(...options);
    select.selectedIndex = Math.max(0, first); select.disabled = false;
  }
  async function loadVersions() {
    const platform = type(); more.hidden = !usesLoader();
    await readForm('正在读取版本……', async signal => {
      if (versionType !== platform) {
        more.open = false; version.disabled = loader.disabled = true;
        version.replaceChildren(); loader.replaceChildren(); versionType = loaderKey = '';
        versionHint.hidden = true; versionHint.textContent = ''; version.removeAttribute('aria-description');
        const data = await catalogFor(platform);
        signal.throwIfAborted();
        fillOptions(version, data.versions, '没有可用的游戏正式版', data.disabledVersions);
        versionType = platform;
        if (data.disabledVersions?.length) {
          versionHint.textContent = '1.16.5 及更早版本' + java8Reason + '。'; versionHint.hidden = false;
          version.setAttribute('aria-description', versionHint.textContent);
        }
        if (usesLoader() && version.value === data.versions[0] && data.loaders?.length) {
          fillOptions(loader, data.loaders, '此游戏版本没有可用的加载器'); loaderKey = platform + '/' + version.value;
        }
      }
      const key = platform + '/' + version.value;
      if (usesLoader() && version.value && loaderKey !== key) {
        loader.disabled = true; loader.replaceChildren(); loaderKey = '';
        paintControls();
        const data = await provisionRequest('loaders?' + new URLSearchParams({type:platform, version:version.value}), undefined, signal);
        fillOptions(loader, data.loaders, '此游戏版本没有稳定加载器'); loaderKey = key;
      }
    }, loadVersions);
  }
  const drawSlider = bindSampleSlider(byId('createMemory'), value => setMemory(value), 1);
  function setMemory(value) {
    memory = value;
    const label = value + ' GiB';
    byId('createMemoryValue').value = label;
    drawSlider(value, defaults.maxMemoryGiB, label);
  }
  function targetPath() {
    const base = parent.value.trim(), folder = name.value.trim();
    if (!base || !folder) return '';
    const separator = /^(?:[a-z]:|\\\\)/i.test(base) && !base.includes('/') ? '\\' : '/';
    return base + (base.endsWith(separator) ? '' : separator) + folder;
  }
  function drawTarget() {
    const path = targetPath();
    setText('createTarget', path && '服务端目录：' + path);
  }
  function rememberedParent(suggested) {
    try {
      const saved = localStorage.getItem(parentKey);
      if (saved) return saved;
      const old = localStorage.getItem('mc-panel.create-parent');
      const comparable = path => (/^(?:[a-z]:|\\\\)/i.test(path) ? path.replaceAll('\\','/').toLowerCase() : path).replace(/\/+$/, '');
      // 旧向导会把默认主目录自动写入记忆，新版只继承其他位置。
      if (old && comparable(old) !== comparable(suggested).replace(/\/[^/]+$/, '')) return old;
    } catch { /* 浏览器存储不可用时采用主机建议。 */ }
    return suggested;
  }
  async function loadDefaults() {
    await readForm('正在读取主机配置……', async signal => {
      const data = await provisionRequest('defaults', undefined, signal);
      if (!Number.isInteger(data.maxMemoryGiB) || data.maxMemoryGiB < 1 || !data.port) throw Error('未能读取可用内存或端口');
      defaults = data;
      parent.value = rememberedParent(data.parent || ''); port.value = data.port;
      setMemory(Math.max(1, Math.min(data.maxMemoryGiB, data.memoryGiB || 1)));
      setText('createMemoryLimit', '可选 1–' + data.maxMemoryGiB + ' GiB');
      drawTarget();
    }, loadDefaults);
  }
  function payload() {
    return {type:type(), version:version.value, loader:usesLoader() ? loader.value : '', name:name.value.trim(), parent:parent.value.trim(), memoryGiB:memory, port:port.valueAsNumber, eula:eula.checked};
  }
  function showSummary() {
    const software = [typeNames[type()], version.value, usesLoader() && loader.value].filter(Boolean).join(' · ');
    const choices = [['名称', name.value.trim()], ['类型与版本', software], ['位置', targetPath()], ['内存', memory + ' GiB'], ['端口', String(port.value)]];
    byId('createSummary').replaceChildren(...choices.flatMap(([label,value]) => [make('dt',label), make('dd',value)]));
  }
  async function create() {
    if (task || !eula.checked) return;
    setStep(progressStep); cancel.disabled = false;
    message('正在创建服务端……');
    task = startProvisionTask('create', payload(), panes[progressStep][0], ['server','java','install','config'], message);
    paintControls();
    try {
      const result = await task.done;
      if (result.status === 'done' && result.dir) {
        reloadInstance(result.dir); return;
      }
      if (result.status === 'cancelled' && leaveOnCancel) { dialog.close(); return; }
      if (result.status === 'cancelled') message('已取消创建');
      else message(result.error || '创建失败，请重试', true);
    } catch (error) { message(error.message, true); }
    finally { task = null; leaveOnCancel = false; paintControls(); }
    retryAction = create; paintControls(); retry.focus();
  }
  async function cancelTask(leave = false) {
    if (!task || cancel.disabled) return;
    const pending = task;
    leaveOnCancel = leave;
    cancel.disabled = true; message('正在取消创建……');
    try { await pending.cancel(); }
    catch (error) { if (task === pending) { leaveOnCancel = false; cancel.disabled = false; message(error.message, true); } }
  }
  cancel.onclick = () => cancelTask();
  form.oninput = () => { dirty = true; };
  // 类型和版本在同一步：换类型时就地读取该类型的版本列表。
  form.onchange = event => {
    dirty = true;
    if (event?.target?.name === 'serverType' && step === 0) void loadVersions();
  };
  form.onsubmit = async event => {
    event.preventDefault();
    if (next.disabled || task) return;
    if (step === progressStep) return;
    if (step === 2) { await create(); return; }
    if (step === 0) { dirty = true; setStep(1); return; }
    for (const input of [name, parent, port]) {
      if (!input.reportValidity()) { if (input === port) byId('createAdvanced').open = true; return; }
    }
    await readForm('正在检查目录和端口……', async signal => {
      await provisionRequest('validate', payload(), signal);
      try { localStorage.setItem(parentKey, parent.value.trim()); } catch { /* 可继续使用当前目录。 */ }
      setStep(2);
    }, null, error => { if (/端口/.test(error.message)) byId('createAdvanced').open = true; });
  };
  version.onchange = loadVersions;
  eula.onchange = paintControls;
  name.oninput = parent.oninput = drawTarget;
  byId('browseCreate').onclick = () => readForm('正在打开文件夹选择器……', async signal => {
    const choice = await postInstance('browse', {}, signal);
    signal.throwIfAborted();
    if (choice.dir) {
      parent.value = choice.dir; drawTarget();
      try { localStorage.setItem(parentKey, choice.dir); } catch { /* 当前目录已经填入表单。 */ }
    }
  });
  steps.forEach((button, i) => { button.onclick = () => { if (!task && i < step) setStep(i); }; });
  previous.onclick = () => { if (!task && step > 0) setStep(step - 1); };
  retry.onclick = () => retryAction?.();
  async function requestClose() {
    if (!dirty) { dialog.close(); return; }
    const pending = task;
    if (pending && cancel.disabled) return;
    const detail = pending ? '将取消正在执行的创建任务。' : '关闭后，已填写的内容会丢失。';
    if (!await confirmAction('放弃新建？', detail, '放弃新建', {danger:true})) return;
    if (!dialog.open || task !== pending || reloadingInstance) return;
    if (pending) await cancelTask(true); else dialog.close();
  }
  byId('closeCreate').onclick = requestClose;
  dialog.oncancel = event => { event.preventDefault(); void requestClose(); };
  dialog.onclose = () => {
    if (dialog.open) return;
    reader?.abort(); reader = null; prefetch?.abort(); catalogs.clear();
    if (opener?.getClientRects().length && !opener.closest('[inert]')) opener.focus();
    else if (hasPanelInstance()) byId('menuButton').focus();
  };
  window.creatingServer = () => !!task;
  window.openCreateServer = trigger => {
    if (!registry?.canProvision || dialog.open || task || instanceStale) return;
    closeInstanceMenu(); setDrawer(false);
    opener = trigger; form.reset(); defaults = null; dirty = false; versionType = loaderKey = '';
    byId('createAdvanced').open = false;
    prefetch?.abort(); catalogs.clear(); prefetch = new AbortController();
    Object.keys(typeNames).forEach(catalogFor);
    setText('createTitle','新建服务端');
    byId('browseCreate').hidden = !registry.canBrowse;
    setStep(0, false); dialog.showModal(); form.querySelector('input:checked').focus();
  };
  // 创建完成后面板会重新载入并绑定新服务端。这里不再重新弹出向导，焦点交给页头的「开服」。
  window.focusCreatedServer = () => {
    if (!pageInstance || window.history.state?.createdDir !== pageInstance) return;
    window.history.replaceState(null, '', location.href);
    notice('已创建「' + (panelData?.identity?.name || pageInstance) + '」，点「开服」即可启动');
    const start = document.querySelector('[data-power="start-server"]');
    (start.hidden || start.disabled ? byId('viewTitle') : start).focus();
  };
})();
