'use strict';

// 以真实采样时间定位折线，停机和空读数之间留白。
function dashboardSparkline(samples, key, end, interval) {
  const start = end - 15 * 60000;
  const rows = samples.filter(row => row.at >= start && row.at <= end);
  const values = rows.map(row => row[key]).filter(Number.isFinite);
  if (values.length < 2) return {line:'', area:''};
  const min = Math.min(...values), max = Math.max(...values);
  const first = rows[0].at, span = Math.max(1, rows.at(-1).at - first);
  let line = '', area = '', points = [], previous;
  function finish() {
    if (points.length >= 2) {
      const stroke = 'M' + points.map(p => p.join(' ')).join('L');
      line += stroke;
      area += stroke + 'L' + points.at(-1)[0] + ' 32L' + points[0][0] + ' 32Z';
    }
    points = [];
  }
  for (const row of rows) {
    const value = row[key];
    if (!Number.isFinite(value) || row.at - previous > interval * 2500) finish();
    if (Number.isFinite(value)) points.push([(240 * (row.at - first) / span).toFixed(2),
      min === max ? '16' : (29 - 26 * (value - min) / (max - min)).toFixed(2)]);
    previous = row.at;
  }
  finish();
  return {line, area};
}

function dashboardSeverity(key, value) {
  if (!Number.isFinite(value)) return '';
  if ((key === 'tps' && value < 15) || (key === 'mspt' && value > 50)) return 'danger';
  return key === 'tps' && value < 18 ? 'warn' : '';
}

function dashboardUptime(seconds) {
  if (!Number.isFinite(seconds) || seconds < 0) return '—';
  const minutes = Math.floor(seconds / 60), hours = Math.floor(minutes / 60);
  if (hours >= 24) return Math.floor(hours / 24) + ' 天 ' + hours % 24 + ' 小时';
  if (hours) return hours + ' 小时 ' + minutes % 60 + ' 分钟';
  return minutes ? minutes + ' 分钟' : '不足 1 分钟';
}

(() => {
  const metrics = Array.from(document.querySelectorAll('[data-metric]'), card => ({
    card, key:card.dataset.metric, value:card.querySelector('strong'), unit:card.querySelector('small'),
    path:card.querySelector('.trend-line'), area:card.querySelector('.trend-area'), note:card.querySelector('.metric-trend span')
  }));
  const logList = byId('dashboardLogList'), playerList = byId('dashboardPlayerList');
  const logNodes = new Map(), playerNodes = new Map();
  let current, logs = [], lastLogs, trendError = false, visible = false, request, timer;

  function write(node, value) {
    if (node.textContent !== value) node.textContent = value;
  }

  function drawIdentity({world, game, identity}) {
    const java = !profile || profile.edition === 'java';
    setText('overviewKind', java ? '当前存档' : '当前服务端');
    setText('overviewWorld', (java ? world.name : identity.name) || '—');
    const parts = (identity.software || '').split(/\s*·\s*/).filter(Boolean);
    const software = parts.length > 1 && java ? parts.pop() : parts.shift();
    const version = parts.join(' · ').replace(/^Minecraft\s+(?=Java\b)/, '');
    setText('dashboardSoftware', software || '—');
    setText('dashboardEdition', version);
    byId('dashboardEdition').hidden = !version;
    const pack = [identity.packName, identity.packVersion].filter(Boolean).join(' ');
    setText('dashboardPack', pack);
    byId('dashboardPack').hidden = !pack;
    const running = game.online || game.processActive;
    setText('dashboardUptime', running ? '运行时长 ' + dashboardUptime(game.uptimeSeconds) : '未运行');
    const hint = game.processActive && game.managed === false ? '服务端由其他控制台运行' :
      game.processActive && !game.online ? '正在等待服务端响应' : '';
    setText('controlHint', hint);
    byId('controlHint').hidden = !hint;
    byId('controlHint').title = game.managed === false ? '请在原控制台正常停服，再从面板开服以接管。' : '';
  }

  function drawMetrics() {
    const game = current?.game;
    for (const {card, key, value, unit, path, note} of metrics) {
      const raw = game?.online ? (key === 'players' ? game.count : game.performance?.[key]) : null;
      const valid = Number.isFinite(raw);
      let number = '—', suffix = '';
      if (valid) {
        if (key === 'players') { number = String(raw); suffix = Number.isFinite(game.limit) ? '/ ' + game.limit : ''; }
        else if (key === 'rssMiB') { number = raw >= 1024 ? (raw / 1024).toFixed(2) : raw.toFixed(0); suffix = raw >= 1024 ? 'GiB' : 'MiB'; }
        else { number = raw.toFixed(1); suffix = key === 'mspt' ? 'ms' : ''; }
      }
      write(value, number);
      write(unit, suffix);
      const severity = dashboardSeverity(key, raw);
      if (card.dataset.severity !== severity) card.dataset.severity = severity;
      const noteText = !game ? '未同步' : !game.online ? '' :
        !valid ? '暂无读数' : path.getAttribute('d') ? '' : trendError ? '趋势未同步' : '等待采样';
      write(note, noteText);
      path.ownerSVGElement.toggleAttribute('hidden', !game?.online || !path.getAttribute('d'));
      const meaning = severity ? (key === 'tps' ? 'TPS 偏低' : 'tick 用时偏高') : '';
      const source = key === 'players' ? (game?.countSource || '服务端状态协议') :
        game?.performance?.[key === 'rssMiB' ? 'rssSource' : key + 'Source'];
      const title = [meaning || '最近 15 分钟', valid && source ? '来源：' + source : ''].filter(Boolean).join(' · ');
      if (card.title !== title) card.title = title;
    }
  }

  function drawLogs() {
    if (lastLogs === logs) return;
    lastLogs = logs;
    const recent = logs.filter(row => !row.collection && (row.text || !row.raw)).slice(-8);
    const keep = new Set(recent);
    for (const [row, node] of logNodes) {
      if (!keep.has(row)) { node.remove(); logNodes.delete(row); }
    }
    const empty = logList.querySelector('.dash-empty');
    if (!recent.length) {
      if (empty) write(empty, '暂无日志');
      else logList.append(make('p', '暂无日志', 'dash-empty'));
      return;
    }
    empty?.remove();
    for (const row of recent) {
      if (logNodes.has(row)) continue;
      const node = createConsoleEntry(row);
      if (row.time) node.firstElementChild.textContent = row.time.split('.')[0];
      logNodes.set(row, node);
      logList.append(node);
    }
  }

  function drawRoster(game) {
    const names = game?.online ? [...new Set(game.names || [])].sort() : [];
    const keep = new Set(names);
    for (const [name, node] of playerNodes) {
      if (!keep.has(name)) { node.remove(); playerNodes.delete(name); }
    }
    let empty = playerList.querySelector('.dash-empty');
    const message = !game ? '名单未同步' : !game.online ? '未运行' :
      !names.length ? (game.count ? '服务端未返回昵称' : '暂无在线玩家') :
      names.length < game.count ? '仅显示已返回的昵称' : '';
    if (message) {
      if (!empty) { empty = make('li', message, 'dash-empty'); playerList.append(empty); }
      else write(empty, message);
    } else empty?.remove();
    for (const [i, name] of names.entries()) {
      let row = playerNodes.get(name);
      if (!row) {
        row = make('li', undefined, 'dash-player-row');
        row.append(initialAvatar(name), make('span', name, 'dash-player-name'), make('span', '', 'dash-latency'));
        playerNodes.set(name, row);
      }
      const latency = game.network?.[name]?.ms;
      row.lastElementChild.hidden = !hasPlayerNetwork();
      write(row.lastElementChild, Number.isFinite(latency) ? latency + ' ms' : '—');
      if (playerList.children[i] !== row) playerList.insertBefore(row, playerList.children[i] || null);
    }
  }

  function render() {
    if (current) drawIdentity(current);
    else if (current === null) { setText('dashboardUptime', '运行时长 —'); byId('controlHint').hidden = true; }
    const schedule = current?.nextSchedule, item = byId('dashboardSchedule');
    item.hidden = !schedule;
    if (schedule) {
      const link = item.firstElementChild;
      write(link, '下次：' + scheduleActions[schedule.action] + ' · ' + scheduleRelative(schedule.nextAt, Date.parse(schedule.now)));
      link.title = schedule.name + ' · ' + schedule.nextAt.replace('T',' ');
    }
    drawMetrics();
    drawLogs();
    drawRoster(current?.game);
  }
  window.drawDashboard = (data, rows) => {
    current = data;
    logs = rows;
    if (byId('workspace').dataset.view === 'overview') render();
  };

  async function loadSeries() {
    if (!visible || !hasPanelInstance()) return;
    const pending = new AbortController();
    request = pending;
    try {
      const response = await panelRequest('/api/performance?minutes=15', {signal:pending.signal});
      if (!response.ok) throw Error('趋势读取失败');
      const data = await response.json();
      if (request !== pending) return;
      trendError = false;
      for (const {key, path, area} of metrics) {
        const d = dashboardSparkline(data.samples, key, data.now, data.interval);
        if (path.getAttribute('d') !== d.line) path.setAttribute('d', d.line);
        if (area.getAttribute('d') !== d.area) area.setAttribute('d', d.area);
      }
    } catch {
      if (pending.signal.aborted || request !== pending) return;
      trendError = true;
    } finally {
      if (request === pending) {
        request = null;
        drawMetrics();
        timer = setTimeout(loadSeries, 15000);
      }
    }
  }
  window.updateDashboardView = () => {
    const next = hasPanelInstance() && !document.hidden && profile !== undefined && byId('workspace').dataset.view === 'overview';
    if (visible === next) return;
    visible = next;
    clearTimeout(timer);
    request?.abort(); request = null;
    if (visible) { render(); void loadSeries(); }
  };
  document.addEventListener('visibilitychange', window.updateDashboardView);
  window.updateDashboardView();

  const levels = byId('levelButtons');
  window.syncConsoleLevel = () => {
    for (const button of levels.querySelectorAll('button')) {
      const pressed = String(button.value === byId('level').value);
      if (button.getAttribute('aria-pressed') !== pressed) button.setAttribute('aria-pressed', pressed);
    }
  };
  levels.onclick = event => {
    const button = event.target.closest('button');
    if (!button || button.value === byId('level').value) return;
    byId('level').value = button.value;
    applyLogFilter();
  };
  const toggle = byId('consoleToolsToggle'), tools = byId('consoleTools');
  toggle.onclick = () => {
    tools.hidden = !tools.hidden;
    toggle.setAttribute('aria-expanded', String(!tools.hidden));
  };
})();
