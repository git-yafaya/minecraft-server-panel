'use strict';

const trendMetrics = {
  tps: {label:'TPS', unit:'TPS', divisor:1, digits:1, step:5, baseline:20},
  mspt: {label:'每 tick 用时', unit:'ms', divisor:1, digits:1, step:10, baseline:50},
  rssMiB: {label:'内存占用', unit:'GiB', divisor:1024, digits:2, step:1, baseline:1}
};
const trendClock = new Intl.DateTimeFormat('zh-CN', {hour:'2-digit', minute:'2-digit', second:'2-digit', hourCycle:'h23'});
const trendDate = new Intl.DateTimeFormat('zh-CN', {month:'2-digit', day:'2-digit', hour:'2-digit', minute:'2-digit', second:'2-digit', hourCycle:'h23'});
const chart = byId('trendChart'), point = byId('trendPoint');
let trendData, trendUrl, trendRequest, trendTimer, trendError = '', selectedAt = null;

function monitorSvg(tag, attributes = {}, text) {
  const element = document.createElementNS('http://www.w3.org/2000/svg', tag);
  for (const [name, value] of Object.entries(attributes)) element.setAttribute(name, value);
  if (text !== undefined) element.textContent = text;
  return element;
}

function nearestSample(rows, at) {
  return rows.reduce((best, row, i) => Math.abs(row.at - at) < Math.abs(rows[best].at - at) ? i : best, 0);
}

function plotAttribute(node, key, value) {
  if (node.getAttribute(key) !== String(value)) node.setAttribute(key,value);
}

function syncNetworkWarnings(parent, events, render, title) {
  const previous = new Map(Array.from(parent.children,node => [node.dataset.at,node]));
  const items = events.map(event => {
    const key = String(event.at);
    const node = render(previous.get(key),event);
    node.dataset.at = key; previous.delete(key);
    return node;
  });
  if (title) items.unshift(title);
  syncMonitorRows(parent,items);
}

function makeNetworkSeries(box, key, selectTime) {
  const latency = key === 'ms', label = latency ? '玩家延迟' : '服务端 TPS';
  const section = make('div', undefined, 'drop-series ' + key), head = make('div', undefined, 'drop-series-head'), value = make('span');
  const missing = make('p', latency ? '这次连接没有延迟读数' : '这个时段没有 TPS 读数', 'drop-missing');
  const graph = make('div', undefined, 'drop-graph'), axis = make('div', undefined, 'drop-y');
  const max = make('span'), plot = monitorSvg('svg', {viewBox:'0 0 300 42', preserveAspectRatio:'none', role:'img'});
  const trace = monitorSvg('path', {class:'drop-line'}), cursor = monitorSvg('line', {y1:0, y2:42, class:'drop-cursor'});
  const markers = monitorSvg('g');
  head.append(make('strong',label),value); axis.append(max,make('span','0'));
  plot.append(trace,cursor,markers); graph.append(axis,plot); section.append(head,missing,graph); box.append(section);
  let rows, data;
  const x = at => data.end === data.start ? 150 : 300 * (at - data.start) / (data.end - data.start);
  plot.onclick = event => {
    if (event.target.closest('a')) return;
    const bounds = plot.getBoundingClientRect();
    selectTime(data.start + (event.clientX - bounds.left) / bounds.width * (data.end - data.start));
  };
  return {
    update(nextRows, nextData) {
      rows = nextRows; data = nextData;
      const valid = rows.filter(row => Number.isFinite(row[key]));
      graph.hidden = !valid.length; missing.hidden = Boolean(valid.length);
      if (!valid.length) { putMonitorText(value,''); return; }
      const peak = Math.max(...valid.map(row => row[key]));
      const limit = latency ? Math.max(25, Math.ceil(peak / 25) * 25) : Math.max(20, Math.ceil(peak));
      putMonitorText(max,String(limit));
      plotAttribute(plot,'aria-label',label + '曲线，范围 0 至 ' + limit + (latency ? ' 毫秒' : ' TPS'));
      let path = '', previous;
      for (const row of rows) {
        if (Number.isFinite(row[key])) {
          const connect = previous && Number.isFinite(previous[key]) && row.at - previous.at <= data.interval * 1500;
          // 单个样本也绘成点，间断处不跨线。
          path += (connect ? 'L' : 'M') + x(row.at) + ' ' + (40 - 38 * row[key] / limit) + 'l0 .01';
        }
        previous = row;
      }
      plotAttribute(trace,'d',path);
      syncNetworkWarnings(markers,data.warnings || [],(marker,event) => {
        if (!marker) {
          marker = monitorSvg('a', {href:'#diagnostics?tab=lag&at=' + event.at, tabindex:'-1', 'aria-hidden':'true'});
          marker.append(monitorSvg('title',{},trendClock.format(event.at) + ' · 查看卡顿日志'),
            monitorSvg('line',{y1:0,y2:42,class:'network-mark'}),monitorSvg('line',{y1:0,y2:42,class:'network-hit'}));
        }
        for (const line of marker.querySelectorAll('line')) {
          plotAttribute(line,'x1',x(event.at)); plotAttribute(line,'x2',x(event.at));
        }
        return marker;
      });
    },
    read(at) {
      if (graph.hidden) return '';
      plotAttribute(cursor,'x1',x(at)); plotAttribute(cursor,'x2',x(at));
      const row = rows[nearestSample(rows, at)];
      const reading = Math.abs(row.at - at) <= data.interval * 500 && Number.isFinite(row[key])
        ? (latency ? metricNumber(row.ms, 0) + ' ms' : metricNumber(row.tps) + ' TPS') + ' · ' + trendClock.format(row.at) : '附近无读数';
      putMonitorText(value,reading);
      return label + ' ' + reading;
    }
  };
}

// 玩家页每 15 秒会移动时间窗口；曲线、滑块和可获焦的告警链接在原节点更新。
function makeNetworkChart(box) {
  const header = make('div',undefined,'drop-chart-head'), title = make('strong'), routeLabel = make('span',undefined,'drop-route');
  header.append(title,routeLabel); box.replaceChildren(header);
  const player = makeNetworkSeries(box,'ms',selectTime), server = makeNetworkSeries(box,'tps',selectTime);
  const slider = make('button'), time = make('span'), label = make('div',undefined,'drop-scrubber');
  const ends = make('div',undefined,'drop-times'), start = make('span'), end = make('span'), note = make('p',undefined,'drop-note');
  const warnings = make('div',undefined,'network-warnings'), count = make('strong');
  slider.setAttribute('aria-label','对照采样时刻');
  ends.append(start,end); label.append(time,slider); warnings.append(count); box.append(ends,label,note,warnings);
  let data, lastSecond;
  const updateSlider = bindSampleSlider(slider,second => selectTime(data.start + second * 1000));
  function selectTime(at) {
    const second = Math.max(0,Math.min(lastSecond,Math.round((at - data.start) / 1000)));
    const selected = data.start + second * 1000;
    putMonitorText(time,'对照时刻 ' + trendClock.format(selected));
    updateSlider(second,lastSecond,[time.textContent,player.read(selected),server.read(selected)].filter(Boolean).join('，'));
  }
  return next => {
    data = next; lastSecond = Math.floor((data.end - data.start) / 1000);
    const route = data.player.findLast(row => row.route), closed = data.closedAt !== null;
    putMonitorText(title,(closed ? '掉线前 ' : '最近 ') + (data.end - data.start) / 60000 + ' 分钟');
    putMonitorText(routeLabel,route ? entryLabel(route.route) + ' · ' + (closed ? '掉线前 ' + Math.ceil((data.end - route.at) / 1000) + ' 秒确认' : trendClock.format(route.at) + ' 确认')
      : data.player.length ? '入口未识别' : '入口未记录');
    player.update(data.player,data); server.update(data.server,data);
    const last = data.player.findLast(row => Number.isFinite(row.ms)) || data.server.findLast(row => Number.isFinite(row.tps));
    ends.hidden = label.hidden = note.hidden = !last;
    if (last) {
      putMonitorText(start,trendClock.format(data.start)); putMonitorText(end,trendClock.format(data.end) + (closed ? ' 掉线' : ''));
      putMonitorText(note,'每 ' + data.interval + ' 秒采样'); selectTime(last.at);
    }
    warnings.hidden = !data.warnings;
    if (data.warnings) {
      putMonitorText(count,'同期全服卡顿 · ' + data.warnings.length + ' 次');
      syncNetworkWarnings(warnings,data.warnings,(link,event) => {
        if (!link) { link = make('a'); link.href = '#diagnostics?tab=lag&at=' + event.at; }
        putMonitorText(link,trendClock.format(event.at) + ' · 落后 ' + metricNumber(event.behindMs / 1000,2) + ' 秒 · 查看日志');
        return link;
      },count);
    }
  };
}

async function loadDisconnectChart(box, at, name) {
  if (box.dataset.state) return;
  box.dataset.state = 'loading';
  box.textContent = '正在读取掉线前的采样……';
  try {
    const response = await panelRequest('/api/disconnect?' + new URLSearchParams({at, name}));
    if (response.status === 404) {
      box.dataset.state = 'expired';
      box.textContent = '这条掉线记录已过期或不存在';
      return;
    }
    if (!response.ok) throw new Error();
    const data = await response.json();
    makeNetworkChart(box)(data);
    box.dataset.state = 'ready';
  } catch {
    delete box.dataset.state;
    box.textContent = '读取失败，收起后可重试。';
  }
}

const networkChart = byId('networkChart'), networkStatus = byId('networkStatus'), networkRefresh = byId('networkRefresh');
let networkUrl = '', networkChartKey, paintNetworkChart, networkTimer, networkRequest, networkPaused = false;
let animateNetworkWindow = false;

async function updatePlayerHistory() {
  clearTimeout(networkTimer);
  networkRequest?.abort();
  networkRequest = null;
  if (byId('networkHistory').hidden || !hasPlayerNetwork() || !hasCapability('players')) { networkUrl = ''; return; }
  if (document.hidden || !hasPanelInstance()) return;
  const name = new URLSearchParams(location.hash.split('?')[1]).get('player');
  const minutes = monitorSegmentValue('networkWindows');
  const url = '/api/player-history?' + new URLSearchParams({name, minutes});
  if (url !== networkUrl) {
    const title = byId('networkTitle');
    animateNetworkWindow = networkUrl !== '' && title.dataset.player === name;
    if (!animateNetworkWindow) title.focus({preventScroll:true});
    title.dataset.player = name;
    networkUrl = url;
    networkChartKey = null;
    networkPaused = false;
    networkChart.hidden = true;
    networkStatus.textContent = '正在读取玩家采样……';
    networkStatus.title = '';
  }
  if (networkPaused) return;
  putMonitorText(networkRefresh, '刷新');
  const request = new AbortController();
  networkRequest = request;
  try {
    const response = await panelRequest(url, {signal:request.signal});
    if (!response.ok) throw new Error();
    const data = await response.json();
    if (request.signal.aborted) return;
    const key = JSON.stringify(data);
    if (key !== networkChartKey) {
      paintNetworkChart ??= makeNetworkChart(networkChart);
      paintNetworkChart(data);
      networkChartKey = key;
    }
    networkChart.hidden = false;
    if (animateNetworkWindow) {
      animateNetworkWindow = false;
      enterSegment(networkChart);
    }
    const last = data.player.at(-1);
    if (data.closedAt !== null) {
      putMonitorText(networkStatus, '已断开，重连后更新');
      networkStatus.title = '断开于 ' + trendDate.format(data.closedAt);
    } else if (!last || data.end - last.at > data.interval * 2000) {
      putMonitorText(networkStatus, '等待新的玩家采样……');
      networkStatus.title = last ? '末次采样于 ' + trendDate.format(last.at) : '';
    } else {
      putMonitorText(networkStatus, '每 ' + data.interval + ' 秒更新');
      networkStatus.title = '';
    }
  } catch {
    if (!request.signal.aborted) putMonitorText(networkStatus, '读取失败，15 秒后重试。');
  } finally {
    if (!request.signal.aborted) networkTimer = setTimeout(updatePlayerHistory, 15000);
  }
}

function pauseNetworkChart() {
  if (networkPaused || networkChart.hidden) return;
  networkPaused = true;
  clearTimeout(networkTimer);
  networkRequest?.abort();
  networkRefresh.textContent = '跟随最新';
  networkStatus.textContent = '已暂停跟随，后台继续采样。';
}
networkChart.addEventListener('pointerdown', event => {
  if (!event.target.closest('a') && event.target.closest('svg,[role=slider]')) pauseNetworkChart();
});
networkRefresh.onclick = () => { networkPaused = false; updatePlayerHistory(); };
networkChart.addEventListener('focusin', pauseNetworkChart);
byId('networkWindows').onclick = event => {
  const button = event.target.closest('button[value]');
  if (!button || button.getAttribute('aria-pressed') === 'true') return;
  const name = new URLSearchParams(location.hash.split('?')[1]).get('player');
  location.hash = playerHistoryHash(name, button.value);
};

function trendBand(key, value) {
  if (!Number.isFinite(value)) return '';
  if ((key === 'tps' && value < 15) || (key === 'mspt' && value > 50)) return 'danger';
  return key === 'tps' && value < 18 ? 'caution' : '';
}
const trendAxes = monitorSvg('g', {class:'trend-axes'});
const trendTrace = monitorSvg('path', {class:'trend-trace'});
const trendCaution = monitorSvg('path', {class:'trend-points caution'});
const trendDanger = monitorSvg('path', {class:'trend-points danger'});
const trendCursor = monitorSvg('line', {class:'trend-cursor'});
const trendDot = monitorSvg('circle', {class:'trend-dot', r:4});
chart.append(trendAxes, trendTrace, trendCaution, trendDanger, trendCursor, trendDot);
let trendPlotKey, trendScale;

function updateTrendSelection() {
  if (!trendScale) return;
  const {rows, values, x, y, top, bottom, key, display} = trendScale;
  const target = selectedAt ?? trendData?.warning?.at;
  const index = target == null || !rows.length ? rows.length - 1 : nearestSample(rows, target);
  byId('sampleRow').hidden = !rows.length;
  const row = rows[index], value = values[index], band = trendBand(key, value);
  const reading = row ? trendDate.format(row.at) + ' · ' + (value === null ? '无读数' : display(value)) : '—';
  updateTrendSlider(index, rows.length - 1, reading);
  byId('trendReading').dataset.band = band;
  setText('trendReading', reading + (band === 'danger' ? ' · 超出警戒范围' : band ? ' · 低于目标' : ''));
  trendCursor.style.display = row ? '' : 'none';
  trendDot.style.display = row && value !== null ? '' : 'none';
  if (!row) return;
  const px = x(row.at);
  trendCursor.setAttribute('x1', px); trendCursor.setAttribute('x2', px);
  trendCursor.setAttribute('y1', top); trendCursor.setAttribute('y2', bottom);
  if (value !== null) {
    trendDot.dataset.band = band;
    trendDot.setAttribute('cx', px); trendDot.setAttribute('cy', y(value));
  }
}

function drawTrend() {
  const key = monitorSegmentValue('trendMetrics'), metric = trendMetrics[key];
  const samples = trendData?.samples || [], event = trendData?.warning;
  const readings = samples.filter(row => Number.isFinite(row[key]));
  const empty = Boolean(trendData && !event && !readings.length);
  byId('trendEmpty').hidden = !empty;
  setText('trendEmpty',empty ? '所选时段没有记录' : '');
  byId('trendPlot').hidden = empty;
  byId('trendStatus').hidden = empty && !trendError;
  if (empty) {
    byId('sampleRow').hidden = true;
    trendPlotKey = trendScale = null;
    return;
  }
  const bounds = chart.getBoundingClientRect();
  const width = Math.round(bounds.width), height = Math.round(bounds.height);
  if (!width || !height) return;
  // 首尾的停服占位不算有效覆盖，中间的缺测仍保留断线。
  const sparse = !event && readings.length > 0 && readings.length <= 5;
  const rows = sparse ? samples.filter(row => row.at >= readings[0].at && row.at <= readings.at(-1).at) : samples;
  const values = rows.map(row => Number.isFinite(row[key]) ? row[key] / metric.divisor : null);
  const first = sparse ? rows[0].at : trendData?.start ?? rows[0]?.at;
  const last = sparse ? rows.at(-1).at : trendData?.end ?? rows.at(-1)?.at;
  const signature = JSON.stringify([width, height, key, rows.map(row => row.at), values, first, last,
    event?.at, trendData?.firstSampleAt, trendData?.interval, Boolean(trendData), trendError]);
  if (trendPlotKey === signature) return;
  trendPlotKey = signature;
  const valid = values.filter(value => value !== null);
  const display = n => metricNumber(n, metric.digits) + ' ' + metric.unit;
  const guide = key === 'tps' ? '目标 20 · 提醒 18 · 警戒 15 TPS' : key === 'mspt' ? '警戒 50 ms' : '';
  setText('trendGuide', guide);
  let stats = !trendData ? trendError || '正在读取采样……' : valid.length ?
    '最低 ' + display(Math.min(...valid)) + ' · 最高 ' + display(Math.max(...valid)) + ' · ' + valid.length + ' 个样本' :
    '所选时段暂无' + (key === 'tps' ? ' TPS ' : metric.label) + '读数';
  const beforeSampling = event && !rows.length && trendData.firstSampleAt > trendData.end;
  if (beforeSampling) stats = '告警时尚无采样';
  if (sparse) stats += ' · 实际覆盖 ' + ((last - first) / 1000).toLocaleString('zh-CN',{maximumFractionDigits:2}) + ' 秒';
  byId('trendStats').title = beforeSampling ? '最早的采样在 ' + trendDate.format(trendData.firstSampleAt) : '';
  setText('trendStats', stats);
  chart.setAttribute('aria-label', metric.label + (key === 'tps' ? ' 趋势，' : '趋势，') + stats);
  chart.setAttribute('viewBox', '0 0 ' + width + ' ' + height);
  const left = 36, right = width - 12, top = 16, bottom = height - 28;
  const ceiling = Math.ceil(Math.max(metric.baseline, ...valid) / metric.step) * metric.step;
  const y = n => bottom - (bottom - top) * n / ceiling;
  const x = at => first === last ? (left + right) / 2 : left + (right - left) * (at - first) / (last - first);
  trendScale = {rows, values, x, y, left, right, top, bottom, key, display, first, last};
  const axis = [], existing = new Map(Array.from(trendAxes.children,node => [node.dataset.tick,node]));
  function axisMark(key, tag, attributes, text) {
    const node = existing.get(key) || monitorSvg(tag);
    node.dataset.tick = key;
    for (const [name,value] of Object.entries(attributes)) plotAttribute(node,name,value);
    if (text !== undefined) putMonitorText(node,String(text));
    axis.push(node);
  }
  const references = key === 'tps' ? [15, 18, 20] : key === 'mspt' ? [50] : [];
  for (const tick of [0, ceiling / 2, ceiling]) {
    axisMark('y-' + tick,'text',{x:left - 8,y:y(tick) + 3,'text-anchor':'end'},tick);
    if (!references.includes(tick)) axisMark('grid-' + tick,'line',{x1:left,x2:right,y1:y(tick),y2:y(tick),class:'chart-grid'});
  }
  for (const value of references) axisMark('ref-' + value,'line',{x1:left,x2:right,y1:y(value),y2:y(value),class:'chart-reference'});
  if (first != null) {
    axisMark('first','text',{x:x(first),y:height - 6,'text-anchor':first === last ? 'middle' : 'start'},trendClock.format(first));
    if (last !== first) axisMark('last','text',{x:right,y:height - 6,'text-anchor':'end'},trendClock.format(last));
  }
  if (event) {
    const at = x(event.at), onRight = at > right - 40;
    axisMark('incident','line',{x1:at,x2:at,y1:top,y2:bottom,class:'chart-incident'});
    axisMark('label','text',{x:at + (onRight ? -6 : 6),y:top + 13,'text-anchor':onRight ? 'end' : 'start',class:'chart-incident-label'},'卡顿');
  }
  syncMonitorRows(trendAxes,axis);
  const paths = [], dots = {danger:[], caution:[]};
  const maxGap = (trendData?.interval || 15) * 1500;
  for (let i = 0; i < rows.length; i++) {
    if (values[i] === null) continue;
    const pos = x(rows[i].at).toFixed(2) + ' ' + y(values[i]).toFixed(2);
    const contiguous = i > 0 && values[i - 1] !== null && rows[i].at - rows[i - 1].at <= maxGap;
    // 断采时只画已知端点，独立的单个读数也要可见。
    paths.push(contiguous ? 'L' + pos : 'M' + pos + 'h.01');
    const band = trendBand(key, values[i]);
    if (band) dots[band].push('M' + pos + 'h.01');
  }
  trendTrace.setAttribute('d', paths.join(''));
  trendCaution.setAttribute('d', dots.caution.join(''));
  trendDanger.setAttribute('d', dots.danger.join(''));
  updateTrendSelection();
}

function drawWarnings(data) {
  const body = byId('lagRows');
  const keys = JSON.stringify(data.warnings);
  setText('lagCount', data.warningCount > data.warnings.length ? '最近 ' + data.warnings.length + ' / 共 ' + data.warningCount + ' 条' : data.warningCount + ' 条');
  if (body.dataset.events === keys) return;
  body.dataset.events = keys;
  const existing = new Map(Array.from(body.children, row => [row.dataset.reading,row]));
  const rows = data.warnings.map(event => {
    const reading = [event.at,event.behindMs,event.ticks].join('/');
    if (existing.has(reading)) return existing.get(reading);
    const row = make('tr'), time = make('time', trendDate.format(event.at));
    row.dataset.reading = reading;
    time.dateTime = new Date(event.at).toISOString();
    const link = make('a', undefined, 'incident-link');
    link.href = '#diagnostics?tab=lag&at=' + event.at;
    link.setAttribute('aria-label', '查看 ' + trendDate.format(event.at) + ' 的卡顿详情');
    link.append(time);
    const cell = make('td'); cell.append(link);
    row.append(cell, make('td', metricNumber(event.behindMs / 1000, 2) + ' 秒'), make('td', String(event.ticks)));
    return row;
  });
  if (!rows.length) {
    const row = make('tr'), cell = make('td', '此时段无卡顿记录', 'empty');
    cell.colSpan = 3; row.append(cell); rows.push(row);
  }
  syncMonitorRows(body, rows);
}

function drawIncidentLog(center = false) {
  const log = trendData?.log, list = byId('incidentLines'), toggle = byId('expandLog');
  list.hidden = !log;
  toggle.hidden = !log || (log.index <= 5 && log.lines.length - log.index <= 6);
  if (!log) {
    setText('incidentLogSource', '没有找到对应的原始日志。');
    return;
  }
  const expanded = toggle.getAttribute('aria-expanded') === 'true';
  const from = expanded ? 0 : Math.max(0, log.index - 5);
  const end = expanded ? log.lines.length : Math.min(log.lines.length, log.index + 6);
  putMonitorText(toggle, expanded ? '收起日志' : '展开更多行');
  setText('incidentLogSource', log.source + ' · 前 ' + (log.index - from) + ' 行 / 后 ' + (end - log.index - 1) + ' 行');
  const logKey = JSON.stringify([log.source, log.index, from, end, log.lines.slice(from, end)]);
  if (list.dataset.log === logKey) return;
  list.dataset.log = logKey;
  const existing = new Map(Array.from(list.children,node => [node.dataset.offset,node]));
  const rows = log.lines.slice(from,end).map((raw,i) => {
    const offset = String(from + i - log.index), node = existing.get(offset) || make('div',undefined,offset === '0' ? 'incident-line marked' : 'incident-line');
    node.dataset.offset = offset; putMonitorText(node,consoleText(raw)); return node;
  });
  const scroll = list.scrollTop;
  syncMonitorRows(list,rows);
  const mark = rows[log.index - from];
  list.scrollTop = center ? mark.offsetTop + (mark.offsetHeight - list.clientHeight) / 2 : scroll;
}

let selectedProfile = '', drawnProfile;
function drawEmptyProfileHint(focused) {
  const next = !focused && !byId('profileServer').disabled ? '，可点「采样 10 秒」记录当前状态' : '';
  putMonitorText(byId('profileHint'), focused ? '此次告警没有游戏线程采样' : '所选时段无游戏线程采样' + next);
}
function drawProfiles(reports, focused) {
  const select = byId('profileSelect'), hint = byId('profileHint');
  byId('profileServer').hidden = focused;
  byId('profileChoice').hidden = reports.length < 2;
  byId('profileReport').hidden = !reports.length;
  if (!reports.length) {
    drawnProfile = null;
    drawEmptyProfileHint(focused);
    return;
  }
  const choices = JSON.stringify(reports.map(item => [item.at, item.world]));
  if (select.dataset.choices !== choices) {
    select.replaceChildren(...reports.map(item => new Option(trendDate.format(item.at) + ' · ' + item.world, String(item.at))));
    select.dataset.choices = choices;
  }
  const report = reports.find(item => String(item.at) === selectedProfile) || reports[0];
  if (select.value !== String(report.at)) select.value = String(report.at);
  const reportKey = JSON.stringify([focused, report]);
  if (drawnProfile === reportKey) return;
  drawnProfile = reportKey;
  hint.textContent = trendDate.format(report.at) + ' · ' + metricNumber(report.durationMs / 1000, 2) + ' 秒 · ' + report.ticks + ' tick';
  const avg = report.durationMs * report.tickPct / 100 / report.ticks;
  byId('profileStats').textContent = '平均 ' + metricNumber(avg, 2) + ' ms/tick' +
    (report.longestMs == null ? '' : ' · 最长周期 ' + metricNumber(report.longestMs, 2) + ' ms（含等待）');
  byId('profileTiming').textContent = '工作 ' + metricNumber(report.tickPct, null) + '%' + (report.idlePct == null ? '' : ' · 等待 ' + metricNumber(report.idlePct, null) + '%');
  const names = {levels:'维度', unspecified:'未细分', entities:'实体', chunkSource:'区块管理', tickingBlockEntities:'方块实体'};
  const rows = report.hot.map(item => {
    const row = make('tr'), path = make('td', item.path.map(part => names[part] || part).join(' › '));
    path.title = item.path.join(' / ');
    row.append(path, make('td', metricNumber(item.share) + '%'));
    return row;
  });
  if (!rows.length) {
    const row = make('tr'), empty = make('td', '游戏报告未细分本次 tick 工作');
    empty.colSpan = 2; row.append(empty); rows.push(row);
  }
  byId('profileRows').replaceChildren(...rows);
}
byId('profileSelect').onchange = event => {
  selectedProfile = event.currentTarget.value;
  if (trendData) drawProfiles(trendData.profiles || [], Boolean(trendData.warning));
};

async function updateMonitorView() {
  clearTimeout(trendTimer);
  trendRequest?.abort();
  trendRequest = null;
  if (document.hidden || !hasPanelInstance() || profile === undefined || byId('workspace').dataset.view !== 'diagnostics') return;
  const params = new URLSearchParams(location.hash.split('?')[1]);
  const tab = diagnosticTab(params);
  const at = params.get('at');
  const focused = tab === 'lag' && at !== null;
  markMonitorSegment('diagnosticTabs', tab);
  byId('crashPane').hidden = tab !== 'crashes';
  byId('trendCard').hidden = tab !== 'performance' && !focused;
  byId('lagListCard').hidden = tab !== 'lag' || focused;
  byId('profileCard').hidden = tab !== 'lag';
  byId('trendWindows').hidden = focused || tab === 'crashes';
  byId('incidentLogs').hidden = !focused;
  if (tab === 'crashes') return;
  const minutes = ['15', '1440'].includes(params.get('minutes')) ? params.get('minutes') : '60';
  const metric = (!profile || profile.edition === 'java') ? (Object.hasOwn(trendMetrics, params.get('metric')) ? params.get('metric') : 'tps') : 'rssMiB';
  markMonitorSegment('trendWindows', minutes);
  markMonitorSegment('trendMetrics', metric);
  const url = focused ? '/api/performance/warning?at=' + encodeURIComponent(at) : '/api/performance?minutes=' + minutes;
  const changed = url !== trendUrl;
  const returnAt = changed && !focused ? trendData?.warning?.at : null;
  if (changed) {
    const wasIncident = byId('incidentBack').hidden === false;
    trendUrl = url; selectedAt = null; trendData = null; trendError = '';
    selectedProfile = '';
    drawProfiles([], focused);
    byId('profileHint').textContent = '正在读取诊断记录……';
    byId('trendTitle').textContent = focused ? '卡顿详情' : '性能趋势';
    if (focused || wasIncident) byId('trendTitle').focus({preventScroll:true});
    byId('incidentBack').hidden = byId('incidentSummary').hidden = byId('incidentLogs').hidden = !focused;
    byId('incidentSummary').textContent = '';
    byId('incidentLogSource').textContent = '正在定位原始日志……';
    byId('incidentLines').hidden = byId('expandLog').hidden = true;
    byId('expandLog').setAttribute('aria-expanded', 'false');
    const back = new URLSearchParams(params);
    back.delete('at');
    if (focused && Date.now() - Number(at) > Number(minutes) * 60000) back.set('minutes', '1440');
    byId('incidentBack').href = '#diagnostics' + (back.size ? '?' + back : '');
    delete byId('incidentLines').dataset.log;
    delete byId('lagRows').dataset.events;
    byId('lagRows').replaceChildren(); byId('lagCount').textContent = '—';
    byId('trendStatus').textContent = '';
    byId('trendStatus').title = '';
    drawTrend();
  }
  const request = new AbortController();
  trendRequest = request;
  let repeat = true;
  try {
    const response = await panelRequest(url, {signal:request.signal});
    if (focused && (response.status === 400 || response.status === 404)) {
      repeat = false;
      throw new Error('这条卡顿记录已过期或不存在');
    }
    if (!response.ok) throw new Error();
    const data = await response.json();
    if (trendRequest !== request) return;
    const firstLog = !trendData?.log;
    trendData = data;
    trendError = '';
    drawProfiles(data.profiles || [], focused);
    drawTrend();
    if (focused) {
      const event = data.warning;
      setText('incidentSummary', trendDate.format(event.at) + ' · 落后 ' + metricNumber(event.behindMs / 1000, 3) + ' 秒（' + event.ticks + ' tick）');
      repeat = data.now < data.end;
      setText('trendStatus', '告警前后各 ' + (data.end - event.at) / 60000 + ' 分钟');
      byId('trendStatus').title = '每 ' + data.interval + ' 秒采样' + (repeat ? '，后续采样自动补入。' : '。');
      drawIncidentLog(firstLog);
    } else {
      drawWarnings(data);
      if (returnAt) byId('lagRows').querySelector('a[href="#diagnostics?tab=lag&at=' + returnAt + '"]')?.focus({preventScroll:true});
      const latest = data.samples.at(-1);
      const stale = latest && data.now - latest.at > data.interval * 3000;
      setText('trendStatus', stale ? '采样暂时中断' : '每 ' + data.interval + ' 秒采样');
      byId('trendStatus').title = stale ? '末次记录于 ' + trendDate.format(latest.at) : '';
    }
  } catch (error) {
    if (trendRequest !== request) return;
    trendError = repeat ? '暂时无法读取性能记录，稍后自动重试' : error.message;
    byId('trendStatus').hidden = false;
    setText('trendStatus', trendError);
    if (tab === 'lag' && !focused) setText('lagCount', trendError);
    if (!trendData) {
      drawTrend();
      if (focused) byId('incidentLogSource').textContent = '暂无现场日志';
    }
  } finally {
    if (trendRequest === request && repeat) trendTimer = setTimeout(updateMonitorView, 15000);
  }
}

for (const [group, key, initial] of [['trendWindows', 'minutes', '60'], ['trendMetrics', 'metric', 'tps']]) {
  byId(group).onclick = event => {
    const button = event.target.closest('button[value]');
    if (!button || button.getAttribute('aria-pressed') === 'true') return;
    const params = new URLSearchParams(location.hash.split('?')[1]);
    if (button.value === initial) params.delete(key);
    else params.set(key, button.value);
    markMonitorSegment(group, button.value);
    window.history.replaceState(null, '', '#diagnostics' + (params.size ? '?' + params : ''));
    if (key === 'minutes') updateMonitorView();
    else drawTrend();
  };
}
function selectSample(index) {
  const rows = trendScale?.rows;
  if (!rows?.[index]) return;
  const at = !trendData.warning && index === rows.length - 1 ? null : rows[index].at;
  if (selectedAt === at) return;
  selectedAt = at;
  updateTrendSelection();
}
const updateTrendSlider = bindSampleSlider(point, selectSample);
byId('expandLog').onclick = event => {
  const button = event.currentTarget;
  button.setAttribute('aria-expanded', String(button.getAttribute('aria-expanded') !== 'true'));
  drawIncidentLog(true);
};
function trackSample(clientX) {
  const rows = trendScale?.rows;
  if (!rows?.length) return;
  const bounds = chart.getBoundingClientRect();
  const {left, right, first, last} = trendScale;
  const fraction = Math.max(0, Math.min(1, (clientX - bounds.left - left) / (right - left)));
  selectSample(nearestSample(rows, first + fraction * (last - first)));
}
let pointerFrame = 0, pointerX;
chart.onpointermove = event => {
  if (!event.isPrimary || (event.pointerType !== 'mouse' && !chart.hasPointerCapture(event.pointerId))) return;
  pointerX = event.clientX;
  if (!pointerFrame) pointerFrame = requestAnimationFrame(() => { pointerFrame = 0; trackSample(pointerX); });
};
chart.onpointerdown = event => {
  if (!event.isPrimary || event.button !== 0) return;
  chart.setPointerCapture(event.pointerId);
  pointerX = event.clientX; trackSample(pointerX);
};
chart.onpointerup = chart.onpointercancel = event => {
  if (chart.hasPointerCapture(event.pointerId)) chart.releasePointerCapture(event.pointerId);
};
new ResizeObserver(drawTrend).observe(chart);
document.addEventListener('visibilitychange', () => { updateMonitorView(); updatePlayerHistory(); });
updateMonitorView();
updatePlayerHistory();
