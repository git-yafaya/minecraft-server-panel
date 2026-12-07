'use strict';

// Java 选择绑定当前服务端，只有用户从开服错误发起的下载才会接着开服。
(() => {
  const row = byId('bindingJava'), choice = byId('javaChoice'), retry = byId('retryJava');
  const dialog = byId('javaDialog'), download = byId('downloadJava'), cancel = byId('cancelJava');
  let status, visible = false, reading = 0, saving = false, pendingStart, flow;
  const runtimeLabel = r => 'Java ' + (r.version || r.major) + ' · ' + r.source;
  function feedback(id, text, error = false) {
    const field = byId(id);
    field.classList.toggle('field-error', error); putMonitorText(field, text);
  }
  function paintStatus(data) {
    status = data;
    const pinned = data.override ? 'launch.json 指定' : data.fixedScript ? '启动脚本指定' : '';
    const missing = (data.required ? '需要 Java ' + data.required + '，' : '') + '当前没有可用的 Java';
    const current = data.current ? runtimeLabel(data.current) : missing;
    setText('javaCurrent', current + (pinned ? ' · ' + pinned : ''));
    byId('javaCurrent').title = data.current?.path || '';
    const selected = data.selected || '', options = [];
    if (pinned) options.push(new Option('由' + (data.override ? ' launch.json ' : '启动脚本') + '指定', 'override'));
    const auto = new Option('自动选择', ''); auto.disabled = !!pinned; options.push(auto);
    for (const r of data.runtimes || []) {
      const item = new Option(runtimeLabel(r) + ' · ' + r.arch + ' · ' + r.path, r.path);
      item.disabled = !!pinned || r.arch !== data.nativeArch; options.push(item);
    }
    if (selected && !options.some(option => option.value === selected)) {
      const missing = new Option('已选 Java 不可用 · ' + selected, selected);
      missing.disabled = true; options.push(missing);
    }
    const majors = new Set([data.required, 8, 17, 21, 25].filter(n => [8,17,21,25].includes(n)));
    for (const major of majors) options.push(new Option('下载 Java ' + major, 'download:' + major));
    choice.replaceChildren(...options); choice.value = pinned ? 'override' : selected;
    choice.disabled = false; retry.hidden = true;
  }
  async function loadStatus() {
    const request = ++reading;
    choice.disabled = true; retry.hidden = true;
    feedback('javaFeedback','正在识别 Java……');
    try {
      const data = await provisionRequest('java');
      if (request !== reading || !visible) return;
      paintStatus(data); feedback('javaFeedback','');
    } catch (error) {
      if (request !== reading || !visible) return;
      retry.hidden = false; feedback('javaFeedback', error.message, true);
    }
  }
  window.updateJavaView = () => {
    const show = !!registry?.canManageJava && profile?.edition === 'java' && byId('workspace').dataset.view === 'settings';
    row.hidden = !show;
    if (show === visible) return;
    visible = show;
    if (show && !saving) void loadStatus(); else reading++;
  };
  retry.onclick = loadStatus;
  choice.onchange = async () => {
    if (!status || saving) return;
    const value = choice.value;
    choice.value = status.override || status.fixedScript ? 'override' : status.selected || '';
    if (value.startsWith('download:')) { openDownload(Number(value.slice(9))); return; }
    if (status.override || status.fixedScript) return;
    saving = true; choice.disabled = true; feedback('javaFeedback','正在保存……');
    try {
      await provisionRequest('java/select', {path:value});
      if (visible) await loadStatus();
    } catch (error) { if (visible) { feedback('javaFeedback',error.message,true); choice.disabled = false; } }
    finally { saving = false; }
  };
  function sameServer(intent) {
    return hasPanelInstance() && pageInstance === intent.dir && panelData?.world.name === intent.body.current;
  }
  function missingJava(intent, error) {
    const match = /需要 Java (8|17|21|25)\b/.exec(error);
    if (!match || !sameServer(intent) || dialog.open) return;
    dismissNotice(); openDownload(Number(match[1]), {...intent,reason:error});
  }
  async function start(body, button, offer = true) {
    const intent = {dir:pageInstance, body, button}, before = panelData;
    pendingStart = null;
    let failure = '';
    const ok = await submitWorld(body, button, null, async payload => {
      try { return await postAction(payload); }
      catch (error) { failure = error.message; throw error; }
    });
    if (!offer && !ok) throw Error(failure || 'Java 已下载，服务端暂未就绪，请重试开服');
    if (!offer || !sameServer(intent)) return ok;
    if (!ok) missingJava(intent, failure);
    else {
      pendingStart = intent;
      if (panelData !== before) window.checkJavaStart(panelData);
    }
    return ok;
  }
  window.startWithJava = start;
  window.checkJavaStart = data => {
    const intent = pendingStart;
    if (!intent || data.world.busy) return;
    pendingStart = null;
    if (!data.game.processActive) missingJava(intent, data.world.progress || '');
  };
  function openDownload(major, intent) {
    if (dialog.open) return;
    flow = {major, intent, dir:pageInstance, task:null, installed:false, cancelling:false};
    const label = '下载 Java ' + major;
    setText('javaTitle', intent ? '需要 Java ' + major : label);
    setText('javaMessage', intent ? intent.reason + '。下载后将再次检查，Java 就绪后继续开服。' : '');
    byId('javaProgress').hidden = true; feedback('javaDownloadFeedback','');
    download.textContent = label; download.hidden = false; download.disabled = false;
    cancel.textContent = '取消'; cancel.disabled = false;
    dialog.showModal();
    if (intent) download.focus(); else void download.onclick();
  }
  async function finishDownload(request) {
    if (pageInstance !== request.dir || !hasPanelInstance()) throw Error('服务端已切换，请刷新面板');
    const data = await provisionRequest('java');
    if (visible) { paintStatus(data); feedback('javaFeedback',''); }
    const intent = request.intent;
    if (intent && sameServer(intent) && !panelData.game.processActive) {
      const installed = data.runtimes?.find(r => r.major === request.major && r.arch === data.nativeArch && r.source === '面板下载');
      if (!data.current || data.current.arch !== data.nativeArch || data.current.major < request.major) {
        if (data.override || data.fixedScript) throw Error('Java 已下载，请在' + (data.override ? ' launch.json ' : '启动脚本') + '中指定可用的 Java' + (installed ? '：' + installed.path : ''));
        if (!installed) throw Error('未能识别下载的 Java，请重试');
        await provisionRequest('java/select', {path:installed.path});
      }
      if (flow !== request || request.cancelling || !sameServer(intent)) return;
      await start(intent.body, intent.button, false);
      dialog.close();
      if (visible) void loadStatus();
      return;
    }
    dialog.close(); notice('Java ' + request.major + ' 已下载');
  }
  download.onclick = async () => {
    const request = flow;
    if (!request || request.task || download.disabled) return;
    download.disabled = true; download.hidden = true;
    const host = byId('javaProgress'); host.hidden = false;
    const report = (text,error) => { if (flow === request) feedback('javaDownloadFeedback',text,error); };
    try {
      if (!request.installed) {
        cancel.textContent = '取消下载'; report('正在准备下载……');
        request.task = startProvisionTask('java/download', {major:request.major}, host, ['java'], report);
        const result = await request.task.done; request.task = null;
        if (result.status === 'cancelled' || request.cancelling) { dialog.close(); notice('已取消下载'); return; }
        if (result.status !== 'done') throw Error(result.error || '下载失败，请重试');
        request.installed = true;
      }
      cancel.disabled = true; report('正在确认 Java……');
      await finishDownload(request);
    } catch (error) {
      request.task = null; request.cancelling = false;
      report(error.message, true); cancel.textContent = '关闭';
      download.textContent = '重试'; download.disabled = false; download.hidden = false;
    } finally { if (flow === request) cancel.disabled = false; }
  };
  cancel.onclick = async () => {
    if (!flow || cancel.disabled) return;
    const request = flow;
    if (!request.task) { dialog.close(); return; }
    request.cancelling = true; cancel.disabled = true; feedback('javaDownloadFeedback','正在取消下载……');
    try { await request.task.cancel(); }
    catch (error) { if (flow === request) { request.cancelling = false; cancel.disabled = false; feedback('javaDownloadFeedback',error.message,true); } }
  };
  dialog.oncancel = event => { event.preventDefault(); void cancel.onclick(); };
  dialog.onclose = () => { if (!dialog.open) flow = null; };
})();
