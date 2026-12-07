'use strict';

const crashKinds = {minecraft:'游戏崩溃', jvm:'JVM 崩溃', startup:'启动失败', exit:'异常退出'};

function diagnosticTab(params) {
  if (params.get('tab') === 'crashes') return 'crashes';
  return params.get('tab') === 'lag' || params.has('at') ? 'lag' : 'performance';
}
function crashHash(id) {
  return '#diagnostics?' + new URLSearchParams({tab:'crashes',id});
}

if (typeof document !== 'undefined') (() => {
  let loading, current, searchFrom = 0, dismissed = '';
  const raw = byId('crashRaw'), query = byId('crashQuery');
  const stamp = at => new Date(at).toLocaleString('zh-CN', {hour12:false});
  function modLink(mod) {
    const key = mod.id || mod.jar || mod.name;
    const a = make('a',mod.name || key);
    a.href = '#addons/' + encodeURIComponent(key);
    return a;
  }
  function findText() {
    setText('crashMatches','');
    const source = current?.raw || '';
    const needle = query.value;
    if (!needle) { raw.textContent = source; searchFrom = 0; return; }
    const pattern = new RegExp(escapeSearch(needle),'giu');
    pattern.lastIndex = searchFrom;
    let match = pattern.exec(source);
    if (!match && searchFrom) match = pattern.exec(source);
    if (!match) { raw.textContent = source; setText('crashMatches','无匹配'); return; }
    const mark = make('mark',match[0]);
    searchFrom = match.index + match[0].length;
    raw.replaceChildren(source.slice(0, match.index), mark, source.slice(searchFrom));
    mark.scrollIntoView({block:'nearest'});
    setText('crashMatches','第 ' + (match.index + 1) + ' 个字符处');
  }
  function renderDetail(d) {
    current = d;
    setText('crashTitle',crashKinds[d.type] || '崩溃详情');
    setText('crashDate',stamp(d.at) + ' · ' + addonSize(d.size));
    setText('crashSummary',d.summary);
    const causes = byId('crashCauses'), mods = byId('crashMods'), exception = byId('crashException');
    causes.hidden = !d.causes?.length;
    causes.querySelector('div').replaceChildren(...(d.causes || []).map(c => {
      const item = make('div',undefined,'stack');
      item.append(make('strong',c.title),make('blockquote',[c.evidence].flat().join('\n')));
      for (const mod of c.mods || []) item.append(modLink(mod));
      return item;
    }));
    mods.hidden = !d.suspectedMods?.length;
    mods.querySelector('tbody').replaceChildren(...(d.suspectedMods || []).map(mod => {
      const tr = make('tr'), name = make('td'); name.append(modLink(mod)); tr.append(name,make('td',mod.version || '—'),make('td',mod.jar || '—')); return tr;
    }));
    const stack = d.stack || [];
    exception.hidden = !d.exception && !stack.length;
    exception.querySelector('code').textContent = d.exception || '';
    exception.querySelector('pre').textContent = stack.slice(0,12).join('\n');
    const extra = exception.querySelector('details');
    extra.hidden = stack.length <= 12; extra.open = false;
    extra.querySelector('summary').textContent = '其余 ' + Math.max(0,stack.length-12) + ' 帧';
    extra.querySelector('pre').textContent = stack.slice(12).join('\n');
    query.value = ''; searchFrom = 0;
    setText('crashMatches',''); raw.textContent = d.raw;
    byId('crashTruncated').hidden = !d.truncated;
    byId('crashDetail').hidden = false;
    byId('crashTitle').focus({preventScroll:true});
  }
  function renderRows(reports) {
    byId('crashRows').replaceChildren(...reports.map(d => {
      const tr = make('tr'), summary = make('td'), link = make('a',d.summary || '查看报告');
      link.href = crashHash(d.id); summary.append(link);
      tr.append(make('td',stamp(d.at)),make('td',crashKinds[d.type]),summary,make('td',addonSize(d.size),'numeric'));
      tr.onclick = e => { if (!e.target.closest('a') && !window.getSelection()?.toString()) link.click(); };
      return tr;
    }));
  }
  window.updateCrashView = async function () {
    loading?.abort();
    const params = new URLSearchParams(location.hash.split('?')[1]);
    if (!hasPanelInstance() || byId('workspace').dataset.view !== 'diagnostics' || diagnosticTab(params) !== 'crashes') return;
    const id = params.get('id'), request = new AbortController();
    loading = request; current = null;
    byId('crashList').hidden = Boolean(id); byId('crashDetail').hidden = true;
    renderRows([]);
    setText('crashStatus','正在读取报告…');
    try {
      const response = await panelRequest(id ? '/api/crashes/detail?' + new URLSearchParams({id}) : '/api/crashes',{signal:request.signal});
      const data = await response.json();
      if (request.signal.aborted) return;
      if (!response.ok) throw Error(data.error || '无法读取报告');
      setText('crashStatus','');
      if (id) renderDetail(data);
      else { renderRows(data.reports); if (!data.reports.length) setText('crashStatus','暂无崩溃报告'); }
    } catch (error) {
      if (!request.signal.aborted) {
        setText('crashStatus',error.message);
        if (id) {
          const link = make('a','返回报告列表'); link.href = '#diagnostics?tab=crashes';
          byId('crashStatus').append(' · ',link);
        }
      }
    }
  };
  byId('diagnosticTabs').onclick = e => {
    const button = e.target.closest('button[value]');
    if (button) location.hash = button.value === 'performance' ? 'diagnostics' : 'diagnostics?tab=' + button.value;
  };
  query.oninput = () => { searchFrom = 0; findText(); };
  query.onkeydown = event => { if (event.key === 'Enter') findText(); };
  byId('crashNext').onclick = findText;
  byId('copyCrash').onclick = async () => {
    try { await navigator.clipboard.writeText(current.raw); notice('已复制报告原文'); }
    catch { notice('无法复制，请下载报告',true); }
  };
  byId('downloadCrash').onclick = async () => {
    const report = current;
    try {
      const res = await panelRequest('/api/crashes/download?' + new URLSearchParams({id:report.id}));
      if (!res.ok) throw Error('无法下载报告');
      const url = URL.createObjectURL(await res.blob()), a = make('a');
      a.href = url; a.download = 'crash-' + report.at + (report.truncated ? '.excerpt.txt' : '.txt'); a.click();
      setTimeout(() => URL.revokeObjectURL(url),1000);
    } catch (error) { notice(error.message,true); }
  };
  window.drawCrashBanner = function (alert) {
    const box = byId('crashBanner');
    const key = 'mc-panel-dismissed-crash:' + (pageInstance || panelData?.world?.directory);
    try { dismissed = localStorage.getItem(key) || dismissed; } catch { /* 当前页保留关闭状态。 */ }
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

if (typeof module !== 'undefined') module.exports = {diagnosticTab,crashHash};
