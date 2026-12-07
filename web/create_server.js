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
  const parentKey = 'mc-panel.create-parent';
  const typeNames = {paper:'Paper', fabric:'Fabric', neoforge:'NeoForge', vanilla:'原版'};
  let step, opener, reader, retryAction, task, completed = false, defaults, memory, versionType, loaderKey;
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
  function fillOptions(select, values, empty) {
    if (!Array.isArray(values) || !values.length) throw Error(empty);
    select.replaceChildren(...values.map(value => new Option(value, value)));
    select.selectedIndex = 0; select.disabled = false;
  }
  async function loadVersions() {
    const platform = type(); more.hidden = !usesLoader();
    await readForm('正在读取版本……', async signal => {
      if (versionType !== platform) {
        more.open = false; version.disabled = loader.disabled = true;
        version.replaceChildren(); loader.replaceChildren(); versionType = loaderKey = '';
        const data = await provisionRequest('versions?' + new URLSearchParams({type:platform}), undefined, signal);
        fillOptions(version, data.versions, '没有可用的游戏正式版'); versionType = platform;
        if (usesLoader() && data.loaders?.length) {
          fillOptions(loader, data.loaders, '此游戏版本没有可用的加载器'); loaderKey = platform + '/' + version.value;
        }
      }
      const key = platform + '/' + version.value;
      if (usesLoader() && loaderKey !== key) {
        loader.disabled = true; loader.replaceChildren(); loaderKey = '';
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
  async function loadDefaults() {
    await readForm('正在读取主机配置……', async signal => {
      const data = await provisionRequest('defaults', undefined, signal);
      if (!Number.isInteger(data.maxMemoryGiB) || data.maxMemoryGiB < 1 || !data.port) throw Error('未能读取可用内存或端口');
      defaults = data;
      let lastParent;
      try { lastParent = localStorage.getItem(parentKey); } catch { /* 使用主机建议的目录。 */ }
      parent.value = lastParent || data.parent || ''; port.value = data.port;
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
      if (result.status === 'cancelled') message('已取消创建');
      else message(result.error || '创建失败，请重试', true);
    } catch (error) { message(error.message, true); }
    finally { task = null; paintControls(); }
    retryAction = create; paintControls(); retry.focus();
  }
  cancel.onclick = async () => {
    if (!task || cancel.disabled) return;
    const pending = task;
    cancel.disabled = true; message('正在取消创建……');
    try { await pending.cancel(); }
    catch (error) { if (task === pending) { cancel.disabled = false; message(error.message, true); } }
  };
  form.onsubmit = async event => {
    event.preventDefault();
    if (next.disabled || task) return;
    if (completed) { dialog.close(); startButton().click(); return; }
    if (step === 4) return;
    if (step === 3) { await create(); return; }
    if (step !== 2) { setStep(step + 1); return; }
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
  byId('closeCreate').onclick = () => dialog.close();
  dialog.oncancel = event => { if (task) { event.preventDefault(); void cancel.onclick(); } };
  dialog.onclose = () => {
    if (dialog.open) return;
    reader?.abort(); reader = null; completed = false;
    if (opener?.getClientRects().length && !opener.closest('[inert]')) opener.focus();
    else if (hasPanelInstance()) byId('menuButton').focus();
  };
  window.creatingServer = () => !!task;
  window.openCreateServer = trigger => {
    if (!registry?.canProvision || dialog.open || task || instanceStale) return;
    closeInstanceMenu(); setDrawer(false);
    opener = trigger; form.reset(); defaults = null; completed = false; versionType = loaderKey = '';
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
