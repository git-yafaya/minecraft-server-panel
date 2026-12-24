'use strict';

const crashKinds = {minecraft:'游戏崩溃', jvm:'JVM 崩溃', startup:'启动失败', exit:'异常退出'};
const crashClock = new Intl.DateTimeFormat('zh-CN',{hour:'2-digit',minute:'2-digit',hourCycle:'h23'});
const crashFullDate = new Intl.DateTimeFormat('zh-CN',{year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'});

// 诊断只有性能和崩溃两页；旧链接里的 tab=lag 和卡顿详情都归到性能页。
function diagnosticTab(params) {
  return params.get('tab') === 'crashes' ? 'crashes' : 'performance';
}
function crashSizeText(size) {
  if (!Number.isFinite(size) || size < 0) return '';
  return size < 1048576 ? Math.max(1, Math.ceil(size / 1024)) + ' KiB' : (size / 1048576).toFixed(1) + ' MiB';
}
function crashHash(id) {
  return '#diagnostics?' + new URLSearchParams({tab:'crashes',id});
}
function crashDateLabel(at, now = new Date()) {
  const date = new Date(at), yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  const day = date.toDateString() === now.toDateString() ? '今天' : date.toDateString() === yesterday.toDateString() ? '昨天' : (date.getMonth()+1) + ' 月 ' + date.getDate() + ' 日';
  return day + ' ' + crashClock.format(date);
}
function setCrashTime(el, at) {
  el.dateTime = new Date(at).toISOString();
  el.title = crashFullDate.format(at);
  el.textContent = crashDateLabel(at);
}
function crashExceptionParts(text) {
  const match = /^(SIG[A-Z]+|EXCEPTION_[A-Z_]+|Internal Error|Out of Memory Error|(?:[\w$]+\.)+[\w$]+)(?::\s*|\s+|$)([\s\S]*)/.exec(text);
  return match ? [match[1],match[2]] : [text,''];
}
function drawCrashFrames(pre, frames) {
  const content = frames.map(line => line.trim()).join('\n'), fragment = document.createDocumentFragment();
  let start = 0;
  for (const match of content.matchAll(/TRANSFORMER\/([\w.-]+)@/g)) {
    const idStart = match.index + 'TRANSFORMER/'.length;
    fragment.append(content.slice(start,idStart),make('strong',match[1]));
    start = idStart + match[1].length;
  }
  fragment.append(content.slice(start));
  pre.replaceChildren(fragment);
}

if (typeof document !== 'undefined') (() => {
  let loading, current, searchIndex = -1, dismissed = '';
  const raw = byId('crashRaw'), query = byId('crashQuery');
  function modLink(key, label, canBrowse) {
    const a = make(canBrowse ? 'a' : 'span',label);
    if (canBrowse) a.href = '#addons/' + encodeURIComponent(key) + '?kind=mods';
    return a;
  }
  function causeItem(c, canBrowse) {
    const item = byId('crashCauseTemplate').content.firstElementChild.cloneNode(true);
    item.querySelector('h4').textContent = c.title;
    const advice = item.querySelector('p');
    advice.textContent = c.advice;
    let action;
    if (c.kind === 'memory' && hasCapability('startup')) action = ['世界 → 启动内存','#world?section=heap'];
    if (c.kind === 'port' && hasGenericProperties()) action = ['世界 → 服务端属性','#world?section=properties'];
    const mods = c.mods || [];
    if (canBrowse && !mods.length && ['dependency','client'].includes(c.kind)) action = ['查看模组','#addons?kind=mods'];
    if (action) {
      const link = make('a',action[0]);
      link.href = action[1]; advice.append(' ',link);
    }
    item.querySelector('blockquote').textContent = c.evidence.map(line => line.trim()).join('\n');
    const tags = item.querySelector('.crash-tags');
    tags.hidden = !mods.length;
    for (const mod of mods) tags.append(modLink(mod.id || mod.jar,mod.id || mod.name || mod.jar,canBrowse));
    return item;
  }
  async function showSuspects(mods, canBrowse, signal) {
    const section = byId('crashMods'), body = section.querySelector('tbody');
    section.hidden = !mods.length; body.replaceChildren();
    if (!mods.length) return;
    const rows = mods.map(mod => {
      const row = make('tr'), cell = make('td'), identity = make('div',undefined,'addon-name'), key = mod.jar || mod.id;
      const label = make('div',undefined,'addon-label'), name = modLink(key,mod.name || mod.id || key,canBrowse);
      const version = make('td',mod.version || '—'), file = make('td',mod.jar || (canBrowse ? '核对中……' : '未提供模组清单'));
      const id = make('small',mod.id || '');
      label.append(name,id); identity.append(addonAvatar({name:name.textContent}),label);
      cell.append(identity); row.append(cell,version,file); body.append(row);
      return (items, error) => {
        if (error) { file.textContent = mod.jar || '无法核对安装情况'; file.title = error.message; return; }
        const installed = (mod.jar && findAddonTarget(items,mod.jar)) || (mod.id && findAddonTarget(items,mod.id));
        if (!installed) { file.textContent = '未安装'; file.title = mod.jar || ''; return; }
        identity.firstElementChild.replaceWith(addonAvatar(installed));
        name.href = '#addons/' + encodeURIComponent(installed.file) + '?kind=mods';
        name.textContent = mod.name || installed.name || key;
        id.textContent = mod.id || installed.id || '';
        version.textContent = mod.version || installed.version || '—';
        file.textContent = installed.file;
      };
    });
    if (!canBrowse) return;
    try {
      const response = await panelRequest('/api/addons?kind=mods',{signal});
      const data = await response.json();
      if (!response.ok) throw Error(data.error || '无法读取模组清单');
      if (!signal.aborted) rows.forEach(fill => fill(data.items));
    } catch (error) { if (!signal.aborted) rows.forEach(fill => fill(null,error)); }
  }
  // 搜索原文：Enter 或「下一处」逐个跳转，显示第几处、共几处。
  function findText(step = 1) {
    setText('crashMatches','');
    const source = current?.raw || '';
    const needle = query.value;
    if (!needle) { raw.textContent = source; searchIndex = -1; return; }
    const matches = [...source.matchAll(new RegExp(escapeSearch(needle),'giu'))];
    if (!matches.length) { raw.textContent = source; searchIndex = -1; setText('crashMatches','没有找到'); return; }
    searchIndex = (searchIndex + step + matches.length) % matches.length;
    const match = matches[searchIndex], end = match.index + match[0].length;
    const mark = make('mark',match[0]);
    raw.replaceChildren(source.slice(0, match.index), mark, source.slice(end));
    mark.scrollIntoView({block:'nearest'});
    setText('crashMatches','第 ' + (searchIndex + 1) + ' 处，共 ' + matches.length + ' 处');
  }
  function renderDetail(d, signal) {
    current = d;
    setText('crashTitle',crashKinds[d.type] || '崩溃详情');
    setCrashTime(byId('crashDate'),d.at);
    setText('crashSize',crashSizeText(d.size));
    byId('crashSize').hidden = !byId('crashSize').textContent;
    setText('crashSummary',d.summary);
    byId('crashSummary').title = d.summary;
    const causes = byId('crashCauses'), exception = byId('crashException');
    const canBrowse = addonKindsFor(panelData?.identity?.platform).includes('mods');
    causes.hidden = !d.causes?.length;
    causes.querySelector('ul').replaceChildren(...(d.causes || []).map(c => causeItem(c,canBrowse)));
    void showSuspects(d.suspectedMods || [],canBrowse,signal);
    const stack = d.stack || [];
    exception.hidden = !d.exception && !stack.length;
    const [name,message] = crashExceptionParts(d.exception || '');
    byId('crashExceptionHead').hidden = !name;
    setText('crashExceptionName',name); setText('crashExceptionMessage',message);
    const frames = byId('crashFrames');
    frames.hidden = !stack.length;
    drawCrashFrames(frames,stack.slice(0,12));
    const extra = byId('crashMoreFrames'), remaining = extra.querySelector('pre');
    extra.hidden = stack.length <= 12; extra.open = false;
    const summary = extra.querySelector('summary'), count = Math.max(0,stack.length - 12);
    summary.textContent = '展开其余 ' + count + ' 帧';
    remaining.replaceChildren();
    extra.ontoggle = () => {
      summary.textContent = (extra.open ? '收起' : '展开') + '其余 ' + count + ' 帧';
      if (extra.open && !remaining.firstChild) drawCrashFrames(remaining,stack.slice(12));
    };
    query.value = ''; searchIndex = -1;
    setText('crashMatches',''); raw.textContent = d.raw;
    byId('crashTruncated').hidden = !d.truncated;
    setText('copyCrash', d.truncated ? '复制报告节选' : '复制完整报告');
    byId('crashOriginal').open = false;
    byId('crashDetail').hidden = false;
    byId('crashSummary').focus({preventScroll:true});
  }
  function renderRows(reports, returnId) {
    byId('crashTable').hidden = !reports?.length;
    setText('crashCount',reports?.length ? reports.length + ' 份' : '');
    byId('crashEmpty').hidden = !reports || reports.length !== 0;
    let returnLink;
    byId('crashRows').replaceChildren(...(reports || []).map(d => {
      const tr = make('tr'), summary = make('td'), link = make('a',d.summary || '查看报告');
      link.href = crashHash(d.id); link.title = link.textContent; summary.append(link);
      if (returnId === d.id) returnLink = link;
      const date = make('td'), time = make('time');
      setCrashTime(time,d.at); date.append(time);
      tr.append(date,make('td',crashKinds[d.type] || '其他'),summary,make('td',crashSizeText(d.size) || '—','numeric'));
      tr.onclick = e => { if (!e.target.closest('a') && !window.getSelection()?.toString()) link.click(); };
      return tr;
    }));
    returnLink?.focus();
  }
  window.updateCrashView = async function () {
    loading?.abort();
    const params = new URLSearchParams(location.hash.split('?')[1]);
    if (!hasPanelInstance() || byId('workspace').dataset.view !== 'diagnostics' || diagnosticTab(params) !== 'crashes') { current = null; return; }
    const id = params.get('id'), request = new AbortController();
    const returnId = current?.id;
    loading = request; current = null;
    byId('crashList').hidden = Boolean(id); byId('crashDetail').hidden = true;
    renderRows(null);
    setText('crashStatus','正在读取……');
    try {
      const response = await panelRequest(id ? '/api/crashes/detail?' + new URLSearchParams({id}) : '/api/crashes',{signal:request.signal});
      const data = await response.json();
      if (request.signal.aborted) return;
      if (!response.ok) throw Error(data.error || '无法读取报告，请刷新后重试。');
      setText('crashStatus','');
      if (id) renderDetail(data,request.signal);
      else renderRows(data.reports,returnId);
    } catch (error) {
      if (!request.signal.aborted) {
        setText('crashStatus',error.message);
        if (id) {
          const link = make('a','回到崩溃报告'); link.href = '#diagnostics?tab=crashes';
          byId('crashStatus').append(' · ',link);
        }
      }
    }
  };
  byId('diagnosticTabs').onclick = e => {
    const button = e.target.closest('button[value]');
    if (button) location.hash = button.value === 'performance' ? 'diagnostics' : 'diagnostics?tab=' + button.value;
  };
  query.oninput = () => { searchIndex = -1; findText(); };
  query.onkeydown = event => { if (event.key === 'Enter') { event.preventDefault(); findText(event.shiftKey ? -1 : 1); } };
  byId('crashNext').onclick = () => findText();
  byId('revealCrash').onclick = event => {
    if (current) return showInFinder(event.currentTarget,{target:'report',id:current.id});
  };
  byId('copyCrash').onclick = async () => {
    const report = current;
    try { await navigator.clipboard.writeText(report.raw); notice(report.truncated ? '已复制报告节选' : '已复制完整报告'); }
    catch { notice('无法复制，请下载报告',true); }
  };
  byId('downloadCrash').onclick = async () => {
    const report = current;
    try {
      const res = await panelRequest('/api/crashes/download?' + new URLSearchParams({id:report.id}));
      if (!res.ok) throw Error('无法下载报告，请重新打开报告后重试。');
      const url = URL.createObjectURL(await res.blob()), a = make('a');
      a.href = url; a.download = 'crash-' + report.at + (report.truncated ? '.excerpt.txt' : '.txt'); a.click();
      setTimeout(() => URL.revokeObjectURL(url),1000);
    } catch (error) { notice(error.message,true); }
  };
  window.drawCrashBanner = function (alert, restart) {
    const box = byId('crashBanner');
    const key = 'mc-panel-dismissed-crash:' + (pageInstance || panelData?.world?.directory);
    try { dismissed = localStorage.getItem(key) || dismissed; } catch { /* 当前页保留关闭状态。 */ }
    if (restart?.limited) {
      box.hidden = false;
      box.dataset.restartLimit = 'true';
      setText('crashBannerText','10 分钟内已自动开服 3 次，服务端仍然异常退出，已保持停服。');
      const link = byId('crashBannerLink');
      link.hidden = !restart.reportId;
      if (restart.reportId) link.href = crashHash(restart.reportId);
      byId('dismissCrash').hidden = true;
      return;
    }
    delete box.dataset.restartLimit;
    byId('crashBannerLink').hidden = byId('dismissCrash').hidden = false;
    const occurrence = alert && JSON.stringify([alert.id,alert.at]);
    box.hidden = !alert || dismissed === occurrence;
    if (box.hidden) return;
    setText('crashBannerText','上次异常退出 · ' + alert.summary);
    byId('crashBannerLink').href = crashHash(alert.id);
    byId('dismissCrash').onclick = () => {
      dismissed = occurrence; box.hidden = true;
      try { localStorage.setItem(key,dismissed); } catch { /* 当前页已关闭。 */ }
    };
  };
})();

if (typeof module !== 'undefined') module.exports = {diagnosticTab,crashHash,crashDateLabel,crashExceptionParts,crashSizeText};
