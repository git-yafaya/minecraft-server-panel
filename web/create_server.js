'use strict';

// 新建向导只在第五步创建文件，前四步的输入可往返修改。
(() => {
  const dialog = byId('createDialog'), form = byId('createForm');
  const steps = [...byId('createSteps').querySelectorAll('button')];
  const panes = ['createType','createVersionPane','createLocationPane','createEulaPane','createProgress'].map(byId);
  const version = byId('createVersion'), loader = byId('createLoader'), more = byId('createMore');
  const name = byId('createName'), parent = byId('createParent'), port = byId('createPort'), eula = byId('createEula');
  const next = byId('createNext'), previous = byId('createBack'), retry = byId('retryCreate'), cancel = byId('cancelCreate');
  const type = () => form.elements.serverType.value;
  const usesLoader = () => ['fabric','neoforge'].includes(type());
  const parentKey = 'mc-panel.create-parent.v2';
  const java8Reason = '需要 Java 8，当前系统无法自动安装';
  const versionHint = byId('createVersionHint'), catalogs = new Map();
  const typeNames = {paper:'Paper', fabric:'Fabric', neoforge:'NeoForge', vanilla:'原版'};
  let step, opener, reader, retryAction, task, completed = false, dirty = false, leaveOnCancel = false;
  let prefetch, defaults, memory, versionType, loaderKey;
  const startButton = () => document.querySelector('[data-power="start-server"]');
  function message(text, error = false) {
    const field = byId('createFeedback');
    field.classList.toggle('field-error', error);
    putMonitorText(field, text);
  }
  function paintControls() {
    steps.forEach((button, i) => {
      button.disabled = !!task || completed || i >= step;
      button.toggleAttribute('data-complete', i < step);
      if (i === step) button.setAttribute('aria-current','step'); else button.removeAttribute('aria-current');
    });
    previous.hidden = step === 0 || completed || !!task;
    retry.hidden = !retryAction;
    cancel.hidden = !task;
    byId('closeCreate').hidden = !!task;
    next.hidden = step === 4 && !completed;
    next.textContent = completed ? '开服' : step === 3 ? '创建服务端' : '下一步';
    next.disabled = completed ? !connected || startButton().disabled || startButton().hidden :
      !!reader || step === 1 && (!version.value || usesLoader() && !loader.value) || step === 2 && !defaults || step === 3 && !eula.checked;
    panes[2].inert = !!reader;
    form.setAttribute('aria-busy', String(!!reader || !!task));
    version.setAttribute('aria-busy', String(step === 1 && !!reader && type() !== versionType));
    loader.setAttribute('aria-busy', String(step === 1 && !!reader && usesLoader() && type() + '/' + version.value !== loaderKey));
  }
  function setStep(index, focus = true) {
    reader?.abort(); reader = null; retryAction = null; step = index;
    panes.forEach((pane, i) => { pane.hidden = i !== step; });
    message(''); paintControls();
    if (focus) {
      (step === 0 ? form.querySelector('input:checked') : panes[step]).focus();
      enterSegment(panes[step]);
    }
    if (step === 1) void loadVersions();
    if (step === 2 && !defaults) void loadDefaults();
    if (step === 3) showSummary();
  }
  async function readForm(hint, work, onRetry) {
    reader?.abort();
    const request = new AbortController();
    reader = request; retryAction = null; message(hint); paintControls();
    try {
      const result = await work(request.signal);
      if (reader === request) message(result || '');
    } catch (error) {
      if (reader === request) { retryAction = onRetry; message(error.message, true); }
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
    const choices = [['服务端', name.value.trim()], ['版本', software], ['目录', targetPath()], ['内存与端口', memory + ' GiB · ' + port.value]];
    byId('createSummary').replaceChildren(...choices.flatMap(([label,value]) => [make('dt',label), make('dd',value)]));
  }
  async function create() {
    if (task || !eula.checked) return;
    setStep(4); cancel.disabled = false;
    message('正在创建服务端……');
    task = startProvisionTask('create', payload(), panes[4], ['server','java','install','config'], message);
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
  form.oninput = form.onchange = () => { dirty = true; };
  form.onsubmit = async event => {
    event.preventDefault();
    if (next.disabled || task) return;
    if (completed) { dialog.close(); startButton().click(); return; }
    if (step === 4) return;
    if (step === 3) { await create(); return; }
    if (step !== 2) { dirty = true; setStep(step + 1); return; }
    for (const input of [name, parent, port]) if (!input.reportValidity()) return;
    await readForm('正在检查目录和端口……', async signal => {
      await provisionRequest('validate', payload(), signal);
      try { localStorage.setItem(parentKey, parent.value.trim()); } catch { /* 可继续使用当前目录。 */ }
      setStep(3);
    });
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
    if (completed || !dirty) { dialog.close(); return; }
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
    reader?.abort(); reader = null; prefetch?.abort(); catalogs.clear(); completed = false;
    if (opener?.getClientRects().length && !opener.closest('[inert]')) opener.focus();
    else if (hasPanelInstance()) byId('menuButton').focus();
  };
  window.creatingServer = () => !!task;
  window.openCreateServer = trigger => {
    if (!registry?.canProvision || dialog.open || task || instanceStale) return;
    closeInstanceMenu(); setDrawer(false);
    opener = trigger; form.reset(); defaults = null; dirty = completed = false; versionType = loaderKey = '';
    prefetch?.abort(); catalogs.clear(); prefetch = new AbortController();
    Object.keys(typeNames).forEach(catalogFor);
    setText('createTitle','新建服务端');
    byId('browseCreate').hidden = !registry.canBrowse;
    setStep(0, false); dialog.showModal(); form.querySelector('input:checked').focus();
  };
  window.focusCreatedServer = () => {
    if (!pageInstance || window.history.state?.createdDir !== pageInstance) return;
    window.history.replaceState(null, '', location.href);
    completed = true; opener = startButton();
    setText('createTitle','服务端已创建');
    setStep(4, false);
    makeProvisionProgress(panes[4], ['server','java','install','config'])({status:'done',stage:'config'});
    message('已接入「' + (panelData?.identity?.name || pageInstance) + '」');
    dialog.showModal();
    (next.disabled ? byId('closeCreate') : next).focus();
  };
  window.updateCreatedStart = () => { if (completed && dialog.open) paintControls(); };
})();
