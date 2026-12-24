'use strict';

const dashboardWindowMS = 15 * 60000;

function dashboardRunStart(game, series) {
  if (Number.isFinite(game?.startedAt)) return game.startedAt;
  const stopped = game?.lastInactiveAt;
  if (!series || !Number.isFinite(stopped) || stopped < series.now - dashboardWindowMS) return;
  // 外部进程的启动时刻未知，只从已确认停服之后的首个运行样本开始显示。
  const first = series.samples.find(row => row.at > stopped &&
    [row.players, row.tps, row.mspt, row.rssMiB].some(Number.isFinite));
  return first?.at ?? stopped + 1;
}

// 横轴覆盖本次进程的可见时段，短暂漏采后仍按两个有效样本的时间差连线。
function dashboardSparkline(samples, key, end, interval, startedAt) {
  const start = Math.max(end - dashboardWindowMS, startedAt ?? -Infinity);
  const rows = samples.filter(row => row.at >= start && row.at <= end && Number.isFinite(row[key]));
  let line = '', area = '', dots = '';
  if (!rows.length) return {line, area, dots};
  const values = rows.map(row => row[key]);
  const min = Math.min(...values), max = Math.max(...values), margin = (max - min) * 0.1;
  const lower = key === 'tps' ? 0 : min - margin, upper = key === 'tps' ? Math.max(21, Math.ceil(max)) : max + margin;
  const maxGap = interval * 1000 * 2.5;
  let points = [], previous;
  function finish() {
    if (points.length === 1) dots += 'M' + points[0].join(' ') + 'h0';
    else if (points.length > 1) {
      const stroke = 'M' + points.map(p => p.join(' ')).join('L');
      line += stroke;
      area += stroke + 'L' + points.at(-1)[0] + ' 32L' + points[0][0] + ' 32Z';
    }
    points = [];
  }
  for (const row of rows) {
    const value = row[key];
    if (row.at - previous > maxGap) finish();
    points.push([start === end ? '120' : (240 * (row.at - start) / (end - start)).toFixed(2),
      lower === upper ? '16' : (30 - 28 * (value - lower) / (upper - lower)).toFixed(2)]);
    previous = row.at;
  }
  finish();
  return {line, area, dots};
}

function dashboardSeverity(key, value) {
  if (!Number.isFinite(value)) return '';
  if ((key === 'tps' && value < 15) || (key === 'mspt' && value > 50)) return 'danger';
  return key === 'tps' && value < 18 ? 'warn' : '';
}

// 读数旁的一句话结论，不懂 TPS 也能看出服务端卡不卡。
function metricFlag(key, severity, data) {
  if (key === 'tps') return severity === 'danger' ? '明显卡顿' : severity ? '有点卡' : '流畅';
  if (key === 'mspt') return severity ? '过高' : '';
  const heap = data?.world?.heap?.maxMiB;
  return key === 'rssMiB' && heap > 0 ? '分配 ' + metricNumber(heap / 1024, heap % 1024 ? 1 : 0) + ' GiB' : '';
}

function dashboardUptime(seconds) {
  if (!Number.isFinite(seconds) || seconds < 0) return '—';
  const minutes = Math.floor(seconds / 60), hours = Math.floor(minutes / 60);
  if (hours >= 24) return Math.floor(hours / 24) + ' 天' + (hours % 24 ? ' ' + hours % 24 + ' 小时' : '');
  if (hours) return hours + ' 小时' + (minutes % 60 ? ' ' + minutes % 60 + ' 分钟' : '');
  return minutes ? minutes + ' 分钟' : '不足 1 分钟';
}

(() => {
  const metrics = Array.from(document.querySelectorAll('[data-metric]'), card => ({
    card, key:card.dataset.metric, value:card.querySelector('strong'), unit:card.querySelector('small'),
    path:card.querySelector('.trend-line'), area:card.querySelector('.trend-area'), dots:card.querySelector('.trend-dots'),
    note:card.querySelector('.metric-trend span'), flag:card.querySelector('.metric-flag')
  }));
  const logList = byId('dashboardLogList'), playerList = byId('dashboardPlayerList');
  const logNodes = new Map(), playerNodes = new Map();
  let current, logs = [], lastLogs, series, drawnSeries, drawnStart, trendError = false, visible = false, request, timer;

  function write(node, value) {
    if (node.textContent !== value) node.textContent = value;
  }

  // 概览标题与侧栏一致用服务端名称，存档名作为一项资料列在下面，不再把两者混成一个标题。
  function drawIdentity({world, game, identity}) {
    const java = !profile || profile.edition === 'java';
    setText('overviewName', identity.name || 'Minecraft');
    setText('overviewWorld', (java ? world.name : '') || '—');
    byId('overviewWorldItem').hidden = !java || !world.name;
    setPlatformVersion(byId('dashboardSoftware'), identity);
    const pack = [identity.packName, identity.packVersion].filter(Boolean).join(' ');
    setText('dashboardPack', pack);
    byId('dashboardPack').hidden = !pack;
    const running = game.online || game.processActive;
    const uptime = running && Number.isFinite(game.uptimeSeconds) && game.uptimeSeconds >= 0;
    const stopped = !game.processActive && game.state !== 'starting';
    const since = uptime ? '已运行 ' + dashboardUptime(game.uptimeSeconds) :
      stopped && Number.isFinite(game.stoppedAt) ? '停于' + panelTimeLabel(game.stoppedAt) : '';
    byId('dashboardUptime').hidden = !since;
    setText('dashboardUptime', since);
    const run = stopped ? 'stopped' : game.online ? 'running' : 'starting';
    const board = byId('overviewName').closest?.('.dashboard');
    if (board && board.dataset.run !== run) board.dataset.run = run;
    setText('dashboardLogTitle', stopped ? '上次运行的日志' : '最近日志');
  }

  function drawMetrics() {
    const game = current?.game;
    const start = dashboardRunStart(game, series);
    const redraw = game?.online && series && (series !== drawnSeries || start !== drawnStart);
    for (const {card, key, value, unit, path, area, dots, note, flag} of metrics) {
      if (redraw) {
        const d = dashboardSparkline(series.samples, key, series.now, series.interval, start);
        for (const [node, shape] of [[path,d.line],[area,d.area],[dots,d.dots]]) {
          if (node.getAttribute('d') !== shape) node.setAttribute('d', shape);
        }
      }
      const plotted = path.getAttribute('d') || dots.getAttribute('d');
      const raw = game?.online ? (key === 'players' ? game.count : game.performance?.[key]) : null;
      const valid = Number.isFinite(raw);
      let number = '—', suffix = '';
      if (valid) {
        if (key === 'players') { number = String(raw); suffix = Number.isFinite(game.limit) ? ' / ' + game.limit : ''; }
        else if (key === 'rssMiB') { number = raw >= 1024 ? metricNumber(raw / 1024, 2) : metricNumber(raw, 0); suffix = raw >= 1024 ? 'GiB' : 'MiB'; }
        else { number = metricNumber(raw); suffix = key === 'mspt' ? 'ms' : 'TPS'; }
      }
      write(value, number);
      write(unit, suffix);
      const severity = dashboardSeverity(key, raw);
      if (card.dataset.severity !== severity) card.dataset.severity = severity;
      // 严重程度写进 DOM，读屏也能读到。
      write(flag, valid ? metricFlag(key, severity, current) : '');
      const stopped = game && !game.online && game.processActive === false && game.state !== 'starting';
      note.parentElement.hidden = Boolean(stopped);
      const noteText = !game ? '未同步' : stopped ? '' : !game.online ? unavailableGameMessage(game, key === 'players' ? '显示在线玩家' : '显示读数') :
        !valid ? '暂无读数' : plotted ? '' : trendError ? '趋势未同步' : '等待采样';
      write(note, noteText);
      path.ownerSVGElement.toggleAttribute('hidden', !game?.online || !plotted);
      const meaning = severity ? (key === 'tps' ? 'TPS 偏低' : '每刻耗时偏高') : '';
      const source = key === 'players' ? (game?.countSource || '服务端状态协议') :
        game?.performance?.[key === 'rssMiB' ? 'rssSource' : key + 'Source'];
      const period = Number.isFinite(game?.uptimeSeconds) && game.uptimeSeconds < 900 ? '本次开服以来' : '最近 15 分钟';
      const title = game?.online ? [meaning || period, valid && source ? '来源：' + source : ''].filter(Boolean).join(' · ') : '';
      if (card.title !== title) card.title = title;
    }
    if (redraw) { drawnSeries = series; drawnStart = start; }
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
    const message = !game ? '名单未同步' : !names.length || !game.online ? emptyRosterMessage(game) :
      names.length < game.count ? '仅显示已返回的玩家名' : '';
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
      write(row.lastElementChild, Number.isFinite(latency) ? metricNumber(latency, 0) + ' ms' : '—');
      if (playerList.children[i] !== row) playerList.insertBefore(row, playerList.children[i] || null);
    }
  }

  function render() {
    if (current) drawIdentity(current);
    else if (current === null) byId('dashboardUptime').hidden = true;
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
      series = data;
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

})();
