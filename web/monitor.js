'use strict';

const trendMetrics = {
  tps: {label:'TPS', unit:'TPS', divisor:1, digits:1, step:5, baseline:20},
  mspt: {label:'每 tick 用时', unit:'ms', divisor:1, digits:1, step:10, baseline:50},
  rssMiB: {label:'常驻内存', unit:'GiB', divisor:1024, digits:2, step:1, baseline:1}
};
const trendClock = new Intl.DateTimeFormat('zh-CN', {hour:'2-digit', minute:'2-digit', second:'2-digit', hourCycle:'h23'});
const trendDate = new Intl.DateTimeFormat('zh-CN', {month:'2-digit', day:'2-digit', hour:'2-digit', minute:'2-digit', second:'2-digit', hourCycle:'h23'});
const chart = byId('trendChart'), point = byId('trendPoint');
let trendData, trendUrl, trendRequest, trendTimer, trendError = '', selectedAt = null;

function nearestSample(rows, at) {
  return rows.reduce((best, row, i) => Math.abs(row.at - at) < Math.abs(rows[best].at - at) ? i : best, 0);
}

function makeNetworkSeries(box, rows, key, data, selectTime) {
  const latency = key === 'ms';
  const label = latency ? '玩家延迟' : '服务器 TPS';
  const section = make('div', undefined, 'drop-series ' + key);
  const head = make('div', undefined, 'drop-series-head'), value = make('span');
  head.append(make('strong', label), value);
  section.append(head);
  box.append(section);
  const valid = rows.filter(row => Number.isFinite(row[key]));
  if (!valid.length) {
    section.append(make('p', latency ? '这次连接没有延迟读数' : '这个时段没有 TPS 读数', 'drop-missing'));
    return null;
  }
  const peak = Math.max(...valid.map(row => row[key]));
  const limit = latency ? Math.max(25, Math.ceil(peak / 25) * 25) : Math.max(20, Math.ceil(peak));
  const graph = make('div', undefined, 'drop-graph'), axis = make('div', undefined, 'drop-y');
  axis.append(make('span', limit), make('span', '0'));
  const svg = (tag, attrs) => {
    const el = document.createElementNS('http://www.w3.org/2000/svg', tag);
    for (const [attr, val] of Object.entries(attrs)) el.setAttribute(attr, val);
    return el;
  };
  const plot = svg('svg', {viewBox:'0 0 300 42', preserveAspectRatio:'none', role:'img',
    'aria-label':label + '曲线，范围 0 至 ' + limit + (latency ? ' 毫秒' : ' TPS')});
  const x = at => 300 * (at - data.start) / (data.end - data.start);
  const y = reading => 40 - 38 * reading / limit;
  let path = '', previous;
  for (const row of rows) {
    if (Number.isFinite(row[key])) {
      const connect = previous && Number.isFinite(previous[key]) && row.at - previous.at <= data.interval * 1500;
      const pos = x(row.at) + ' ' + y(row[key]);
      // 单个样本也绘成点，间断处不跨线。
      path += (connect ? 'L' : 'M') + pos + 'l0 .01';
    }
    previous = row;
  }
  const cursor = svg('line', {y1:0, y2:42, class:'drop-cursor'});
  plot.append(svg('path', {d:path, class:'drop-line'}), cursor);
  for (const warning of data.warnings || []) {
    const stamp = x(warning.at);
    const marker = svg('a', {href:'#performance?at=' + warning.at, tabindex:'-1', 'aria-hidden':'true'});
    const title = svg('title', {});
    title.textContent = trendClock.format(warning.at) + ' · 查看卡顿日志';
    marker.append(title, svg('line', {x1:stamp, x2:stamp, y1:0, y2:42, class:'network-mark'}),
      svg('line', {x1:stamp, x2:stamp, y1:0, y2:42, class:'network-hit'}));
    plot.append(marker);
  }
  plot.onclick = event => {
    if (event.target.closest('a')) return;
    const bounds = plot.getBoundingClientRect();
    selectTime(data.start + (event.clientX - bounds.left) / bounds.width * (data.end - data.start));
  };
  graph.append(axis, plot); section.append(graph);
  return at => {
    cursor.setAttribute('x1', x(at)); cursor.setAttribute('x2', x(at));
    const row = rows[nearestSample(rows, at)];
    value.textContent = Math.abs(row.at - at) <= data.interval * 500 && Number.isFinite(row[key])
      ? (latency ? row.ms + ' ms' : row.tps.toFixed(1) + ' TPS') + ' · ' + trendClock.format(row.at)
      : '附近无读数';
    return label + ' ' + value.textContent;
  };
}

function drawNetworkChart(box, data) {
  const route = data.player.findLast(row => row.route);
  const closed = data.closedAt !== null;
  const header = make('div', undefined, 'drop-chart-head');
  header.append(make('strong', (closed ? '掉线前 ' : '最近 ') + (data.end - data.start) / 60000 + ' 分钟'), make('span', route
    ? entryLabel(route.route) + ' · ' + (closed ? '掉线前 ' + Math.ceil((data.end - route.at) / 1000) + ' 秒确认' : trendClock.format(route.at) + ' 确认')
    : data.player.length ? '入口未识别' : '入口未记录', 'drop-route'));
  box.replaceChildren(header);
  const range = make('input'), time = make('span'), label = make('label', undefined, 'drop-scrubber');
  range.type = 'range'; range.min = 0; range.max = data.end - data.start; range.step = 1000;
  range.setAttribute('aria-label', '对照采样时刻');
  const readers = [];
  function selectTime(at) {
    range.value = Math.round((at - data.start) / 1000) * 1000;
    const selected = data.start + Number(range.value);
    time.textContent = '对照时刻 ' + trendClock.format(selected);
    range.setAttribute('aria-valuetext', [time.textContent, ...readers.map(read => read(selected))].join('，'));
  }
  for (const [rows, key] of [[data.player, 'ms'], [data.server, 'tps']]) {
    const read = makeNetworkSeries(box, rows, key, data, selectTime);
    if (read) readers.push(read);
  }
  if (readers.length) {
    const ends = make('div', undefined, 'drop-times');
    ends.append(make('span', trendClock.format(data.start)), make('span', trendClock.format(data.end) + (closed ? ' 掉线' : '')));
    label.append(time, range);
    box.append(ends, label, make('p', '每 ' + data.interval + ' 秒记录已有读数，缺测处留白。', 'drop-note'));
    range.oninput = () => selectTime(data.start + Number(range.value));
    const last = data.player.findLast(row => Number.isFinite(row.ms)) || data.server.findLast(row => Number.isFinite(row.tps));
    selectTime(last.at);
  }
  if (data.warnings) {
    const warnings = make('div', undefined, 'network-warnings');
    warnings.append(make('strong', '同期全服卡顿 · ' + data.warnings.length + ' 次'));
    for (const event of data.warnings) {
      const link = make('a', trendClock.format(event.at) + ' · 落后 ' + (event.behindMs / 1000).toFixed(2) + ' 秒 · 查看日志');
      link.href = '#performance?at=' + event.at;
      warnings.append(link);
    }
    box.append(warnings);
  }
}

async function loadDisconnectChart(box, at, name) {
  if (box.dataset.state) return;
  box.dataset.state = 'loading';
  box.textContent = '正在读取掉线前的采样…';
  try {
    const response = await panelRequest('/api/disconnect?' + new URLSearchParams({at, name}));
    if (response.status === 404) {
      box.dataset.state = 'expired';
      box.textContent = '这条掉线记录已过期或不存在';
      return;
    }
    if (!response.ok) throw new Error();
    drawNetworkChart(box, await response.json());
    box.dataset.state = 'ready';
  } catch {
    delete box.dataset.state;
    box.textContent = '暂时无法读取采样，收起后再点开可重试。';
  }
}

const networkChart = byId('networkChart'), networkStatus = byId('networkStatus'), networkRefresh = byId('networkRefresh');
let networkUrl = '', networkTimer, networkRequest, networkPaused = false;

async function updatePlayerHistory() {
  clearTimeout(networkTimer);
  networkRequest?.abort();
  networkRequest = null;
  if (byId('networkHistory').hidden || !hasCapability('players')) { networkUrl = ''; return; }
  if (document.hidden || !hasPanelInstance()) return;
  const name = new URLSearchParams(location.hash.split('?')[1]).get('player');
  const minutes = document.querySelector('[name=networkWindow]:checked').value;
  const url = '/api/player-history?' + new URLSearchParams({name, minutes});
  if (url !== networkUrl) {
    const title = byId('networkTitle');
    if (networkUrl === '' || title.dataset.player !== name) title.focus({preventScroll:true});
    title.dataset.player = name;
    networkUrl = url;
    networkPaused = false;
    networkChart.hidden = true;
    networkStatus.textContent = '正在读取玩家采样…';
  }
  if (networkPaused) return;
  networkRefresh.textContent = '刷新';
  const request = new AbortController();
  networkRequest = request;
  try {
    const response = await panelRequest(url, {signal:request.signal});
    if (!response.ok) throw new Error();
    const data = await response.json();
    if (request.signal.aborted) return;
    drawNetworkChart(networkChart, data);
    networkChart.hidden = false;
    const last = data.player.at(-1);
    if (data.closedAt !== null) {
      networkStatus.textContent = trendDate.format(data.closedAt) + ' 已断开，重连后自动切换。';
    } else if (!last || data.end - last.at > data.interval * 2000) {
      networkStatus.textContent = (last ? '末次玩家采样于 ' + trendClock.format(last.at) + '。' : '') + '等待新的玩家采样…';
    } else {
      networkStatus.textContent = '每 ' + data.interval + ' 秒自动更新。';
    }
  } catch {
    if (!request.signal.aborted) networkStatus.textContent = '暂时无法读取玩家记录，15 秒后重试。';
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
  networkStatus.textContent = '曲线已暂停在当前窗口，后台继续采样。';
}
networkChart.addEventListener('pointerdown', event => {
  if (!event.target.closest('a') && event.target.closest('svg,input[type=range]')) pauseNetworkChart();
});
networkChart.addEventListener('input', event => {
  if (event.target.matches('input[type=range]')) pauseNetworkChart();
});
networkRefresh.onclick = () => { networkPaused = false; updatePlayerHistory(); };
for (const radio of document.querySelectorAll('[name=networkWindow]')) radio.onchange = () => {
  const name = new URLSearchParams(location.hash.split('?')[1]).get('player');
  location.hash = playerHistoryHash(name, radio.value);
};

function trendBand(key, value) {
  if (!Number.isFinite(value)) return '';
  if ((key === 'tps' && value < 18) || (key === 'mspt' && value > 50)) return 'danger';
  return key === 'tps' && value < 20 ? 'caution' : '';
}
function drawTrend() {
  const {width, height} = chart.getBoundingClientRect();
  if (!width || !height) return;
  const ratio = window.devicePixelRatio || 1;
  const ctx = chart.getContext('2d');
  if (chart.width !== Math.round(width * ratio) || chart.height !== Math.round(height * ratio)) {
    chart.width = Math.round(width * ratio); chart.height = Math.round(height * ratio);
  }
  ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
  ctx.clearRect(0, 0, width, height);
  ctx.setLineDash([]);

  const key = document.querySelector('[name=trendMetric]:checked').value;
  const metric = trendMetrics[key];
  const display = n => n.toFixed(metric.digits) + ' ' + metric.unit;
  const rows = trendData?.samples || [];
  const values = rows.map(r => Number.isFinite(r[key]) ? r[key] / metric.divisor : null);
  const valid = values.filter(v => v !== null);
  const event = trendData?.warning;
  const target = selectedAt ?? event?.at;
  const index = target == null || !rows.length ? rows.length - 1 : nearestSample(rows, target);
  point.max = Math.max(0, rows.length - 1);
  point.value = Math.max(0, index);
  point.disabled = rows.length < 2;
  point.hidden = byId('sampleRow').hidden = !byId('incidentBack').hidden && !rows.length;
  const reading = rows[index] ? trendDate.format(rows[index].at) + ' · ' +
    (values[index] === null ? '无读数' : display(values[index])) : '—';
  point.setAttribute('aria-valuetext', reading);
  const band = trendBand(key,values[index]);
  byId('trendReading').dataset.band = band;
  byId('trendReading').textContent = reading + (band === 'danger' ? ' · 超出警戒范围' : band ? ' · 低于目标' : '');
  const guide = key === 'tps' ? '参考虚线 20 TPS（目标） · 18 TPS（警戒）' : key === 'mspt' ? '参考虚线 50 ms（警戒）' : '';
  byId('trendGuide').textContent = guide;
  let stats = !trendData ? trendError || '正在读取采样…' : valid.length ?
    '最低 ' + display(Math.min(...valid)) + ' · 最高 ' + display(Math.max(...valid)) + ' · ' + valid.length + ' 个有效样本' :
    '所选时段暂无' + metric.label + '读数';
  if (event && !rows.length && trendData.firstSampleAt > trendData.end) {
    stats = '当时还没有性能采样。最早保留的读数在 ' + trendDate.format(trendData.firstSampleAt) + '。';
  }
  byId('trendStats').textContent = stats;
  chart.setAttribute('aria-label', metric.label + '趋势，' + stats);

  const style = getComputedStyle(chart);
  const color = name => style.getPropertyValue(name).trim();
  const left = 37, right = width - 12, top = 15, bottom = height - 26;
  const roundedPeak = Number(Math.max(metric.baseline, ...valid).toFixed(metric.digits));
  const ceiling = Math.ceil(roundedPeak / metric.step) * metric.step;
  const y = value => bottom - (bottom - top) * value / ceiling;
  ctx.font = '11px system-ui, sans-serif';
  ctx.lineWidth = 1;
  ctx.textAlign = 'right';
  const references = key === 'tps' ? [[20,'--good'],[18,'--danger']] : key === 'mspt' ? [[50,'--danger']] : [];
  for (const tick of [0, ceiling / 2, ceiling]) {
    if (!references.some(([value]) => value === tick)) {
      ctx.strokeStyle = color('--border');
      ctx.beginPath(); ctx.moveTo(left, y(tick)); ctx.lineTo(right, y(tick)); ctx.stroke();
    }
    ctx.fillStyle = color('--muted'); ctx.fillText(String(tick), left - 6, y(tick) + 4);
  }
  ctx.save();
  ctx.setLineDash([4,4]);
  for (const [value,ink] of references) {
    ctx.strokeStyle = color(ink);
    ctx.beginPath(); ctx.moveTo(left,y(value)); ctx.lineTo(right,y(value)); ctx.stroke();
  }
  ctx.restore();
  const first = trendData?.start ?? rows[0]?.at, last = trendData?.end ?? rows.at(-1)?.at;
  if (first == null) return;
  const x = at => first === last ? (left + right) / 2 : left + (right - left) * (at - first) / (last - first);
  ctx.textAlign = first === last ? 'center' : 'left';
  ctx.fillText(trendClock.format(first), x(first), height - 7);
  if (first !== last) {
    ctx.textAlign = 'right'; ctx.fillText(trendClock.format(last), right, height - 7);
  }
  if (event) {
    ctx.save();
    ctx.fillStyle = ctx.strokeStyle = color('--danger'); ctx.setLineDash([5, 3]);
    const mark = x(event.at);
    ctx.beginPath(); ctx.moveTo(mark, top); ctx.lineTo(mark, bottom); ctx.stroke();
    const onRight = mark > right - 40;
    ctx.textAlign = onRight ? 'right' : 'left';
    ctx.fillText('卡顿', mark + (onRight ? -5 : 5), top + 11);
    ctx.restore();
  }
  if (!rows.length) return;
  // 缺失读数或面板停机期间留白，单独一个采样也显示为点。
  const baseColor = color('--accent'), bands = {danger:color('--danger'), caution:color('--caution')};
  ctx.strokeStyle = ctx.fillStyle = baseColor;
  ctx.lineWidth = 2;
  ctx.beginPath();
  const maxGapMs = trendData.interval * 1000 * 1.5;
  for (let i = 0; i < rows.length; i++) {
    if (values[i] === null) continue;
    const px = x(rows[i].at), py = y(values[i]);
    if (i > 0 && values[i - 1] !== null && rows[i].at - rows[i - 1].at <= maxGapMs) ctx.lineTo(px, py);
    else ctx.moveTo(px, py);
    const severity = trendBand(key,values[i]);
    ctx.fillStyle = bands[severity] || baseColor;
    const size = severity ? 4 : 2;
    ctx.fillRect(px - size/2, py - size/2, size, size);
  }
  ctx.stroke();
  const px = x(rows[index].at);
  ctx.strokeStyle = color('--muted'); ctx.lineWidth = 1; ctx.setLineDash([3, 4]);
  ctx.beginPath(); ctx.moveTo(px, top); ctx.lineTo(px, bottom); ctx.stroke();
  if (values[index] !== null) {
    ctx.fillStyle = bands[band] || baseColor;
    ctx.beginPath(); ctx.arc(px, y(values[index]), 4, 0, 2 * Math.PI); ctx.fill();
  }
}

function drawWarnings(data) {
  const body = byId('lagRows');
  const keys = data.warnings.map(event => event.at).join(',');
  byId('lagCount').textContent = data.warningCount + ' 条';
  if (body.dataset.events === keys) return;
  body.dataset.events = keys;
  const rows = data.warnings.map(event => {
    const row = make('tr'), time = make('time', trendDate.format(event.at));
    time.dateTime = new Date(event.at).toISOString();
    const link = make('a', undefined, 'incident-link');
    link.href = '#performance?at=' + event.at;
    link.setAttribute('aria-label', '查看 ' + trendDate.format(event.at) + ' 的卡顿详情');
    link.append(time);
    const cell = make('td'); cell.append(link);
    row.append(cell, make('td', (event.behindMs / 1000).toFixed(2) + ' 秒'), make('td', String(event.ticks)));
    return row;
  });
  if (!rows.length) {
    const row = make('tr'), cell = make('td', '这段时间没有记录到卡顿警告', 'empty');
    cell.colSpan = 3; row.append(cell); rows.push(row);
  }
  body.replaceChildren(...rows);
}

function drawIncidentLog(center = false) {
  const log = trendData?.log, list = byId('incidentLines'), toggle = byId('expandLog');
  list.hidden = !log;
  toggle.hidden = !log || (log.index <= 5 && log.lines.length - log.index <= 6);
  if (!log) {
    byId('incidentLogSource').textContent = '未在当前或归档日志中找到这条告警。';
    return;
  }
  const expanded = toggle.getAttribute('aria-expanded') === 'true';
  const from = expanded ? 0 : Math.max(0, log.index - 5);
  const end = expanded ? log.lines.length : Math.min(log.lines.length, log.index + 6);
  toggle.textContent = expanded ? '收起日志' : '展开更多行';
  byId('incidentLogSource').textContent = log.source + ' · 告警前 ' + (log.index - from) + ' 行 / 后 ' + (end - log.index - 1) + ' 行';
  const rows = log.lines.slice(from, end).map((raw, i) => make('div', consoleText(raw), from + i === log.index ? 'incident-line marked' : 'incident-line'));
  const scroll = list.scrollTop;
  list.replaceChildren(...rows);
  const mark = rows[log.index - from];
  list.scrollTop = center ? mark.offsetTop + (mark.offsetHeight - list.clientHeight) / 2 : scroll;
}

let selectedProfile = '';
function drawProfiles(reports, focused) {
  const select = byId('profileSelect'), hint = byId('profileHint');
  byId('profileServer').hidden = focused;
  byId('profileChoice').hidden = reports.length < 2;
  byId('profileReport').hidden = !reports.length;
  if (!reports.length) {
    hint.textContent = focused ? '这条告警发生时没有对应的线程采样。' : '所选时段还没有诊断记录。出现卡顿时可采集接下来的 10 秒。';
    return;
  }
  const choices = reports.map(item => String(item.at)).join(',');
  if (select.dataset.choices !== choices) {
    select.replaceChildren(...reports.map(item => new Option(trendDate.format(item.at) + ' · ' + item.world, String(item.at))));
    select.dataset.choices = choices;
  }
  const report = reports.find(item => String(item.at) === selectedProfile) || reports[0];
  select.value = String(report.at);
  hint.textContent = (focused ? '与这条告警的落后时段重合。' : '') + '采样于 ' + trendDate.format(report.at) +
    '，持续 ' + (report.durationMs / 1000).toFixed(2) + ' 秒，共 ' + report.ticks + ' tick。';
  const avg = report.durationMs * report.tickPct / 100 / report.ticks;
  byId('profileStats').textContent = '平均每 tick 工作约 ' + avg.toFixed(2) + ' ms' +
    (report.longestMs == null ? '' : ' · 最长 tick 周期 ' + report.longestMs.toFixed(2) + ' ms（含等待）');
  byId('profileTiming').textContent = 'tick 工作占整段时间 ' + report.tickPct + '%' +
    (report.idlePct == null ? '。' : '，等待下一 tick 占 ' + report.idlePct + '%。') + '下表按 tick 内的工作耗时排序。';
  const names = {levels:'维度', unspecified:'未细分', entities:'实体', chunkSource:'区块管理', tickingBlockEntities:'方块实体'};
  const rows = report.hot.map(item => {
    const row = make('tr'), path = make('td', item.path.map(part => names[part] || part).join(' › '));
    path.title = item.path.join(' / ');
    row.append(path, make('td', item.share.toFixed(1) + '%'));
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
  if (document.hidden || !hasPanelInstance() || profile === undefined || byId('workspace').dataset.view !== 'performance') return;
  const at = new URLSearchParams(location.hash.split('?')[1]).get('at');
  const focused = at !== null;
  const minutes = document.querySelector('[name=trendWindow]:checked').value;
  const url = focused ? '/api/performance/warning?at=' + encodeURIComponent(at) : '/api/performance?minutes=' + minutes;
  const changed = url !== trendUrl;
  const returnAt = changed && !focused ? trendData?.warning?.at : null;
  if (changed) {
    const wasIncident = byId('incidentBack').hidden === false;
    trendUrl = url; selectedAt = null; trendData = null; trendError = '';
    selectedProfile = '';
    drawProfiles([], focused);
    byId('profileHint').textContent = '正在读取诊断记录…';
    byId('trendTitle').textContent = focused ? '卡顿详情' : '性能趋势';
    if (focused || wasIncident) byId('trendTitle').focus({preventScroll:true});
    byId('trendWindows').hidden = byId('lagListCard').hidden = focused;
    byId('incidentBack').hidden = byId('incidentSummary').hidden = byId('incidentLogs').hidden = !focused;
    byId('incidentSummary').textContent = '';
    byId('incidentLogSource').textContent = '正在定位原始日志…';
    byId('incidentLines').hidden = byId('expandLog').hidden = true;
    byId('expandLog').setAttribute('aria-expanded', 'false');
    if (focused && Date.now() - Number(at) > minutes * 60000) document.querySelector('[name=trendWindow][value="1440"]').checked = true;
    delete byId('lagRows').dataset.events;
    byId('lagRows').replaceChildren(); byId('lagCount').textContent = '—';
    byId('trendStatus').textContent = '';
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
      byId('incidentSummary').textContent = trendDate.format(event.at) + ' · 落后 ' + (event.behindMs / 1000).toFixed(3) + ' 秒（' + event.ticks + ' tick）';
      repeat = data.now < data.end;
      byId('trendStatus').textContent = '告警前后各 ' + (data.end - event.at) / 60000 + ' 分钟，每 ' + data.interval + ' 秒采样。' +
        (repeat ? '后续采样会自动补入。' : '');
      drawIncidentLog(firstLog);
    } else {
      drawWarnings(data);
      if (returnAt) byId('lagRows').querySelector('a[href="#performance?at=' + returnAt + '"]')?.focus({preventScroll:true});
      const latest = data.samples.at(-1);
      byId('trendStatus').textContent = latest && data.now - latest.at > data.interval * 3000 ?
        '采样暂时中断，末次记录于 ' + trendDate.format(latest.at) :
        '每 ' + data.interval + ' 秒采样 · 关闭网页后面板后台继续记录';
    }
  } catch (error) {
    if (trendRequest !== request) return;
    trendError = repeat ? '暂时无法读取性能记录，稍后自动重试' : error.message;
    byId('trendStatus').textContent = trendError;
    if (!trendData) {
      drawTrend();
      if (focused) byId('incidentLogSource').textContent = '暂无现场日志';
    }
  } finally {
    if (trendRequest === request && repeat) trendTimer = setTimeout(updateMonitorView, 15000);
  }
}

for (const radio of document.querySelectorAll('[name=trendWindow]')) radio.onchange = updateMonitorView;
for (const radio of document.querySelectorAll('[name=trendMetric]')) radio.onchange = drawTrend;
function selectSample(index) {
  const at = !trendData.warning && index === trendData.samples.length - 1 ? null : trendData.samples[index].at;
  if (selectedAt === at) return;
  selectedAt = at;
  drawTrend();
}
point.oninput = () => selectSample(Number(point.value));
byId('expandLog').onclick = event => {
  const button = event.currentTarget;
  button.setAttribute('aria-expanded', String(button.getAttribute('aria-expanded') !== 'true'));
  drawIncidentLog(true);
};
function trackSample(clientX) {
  const rows = trendData?.samples;
  if (!rows?.length) return;
  const bounds = chart.getBoundingClientRect();
  const fraction = Math.max(0, Math.min(1, (clientX - bounds.left - 37) / (bounds.width - 49)));
  const start = trendData.start ?? rows[0].at, end = trendData.end ?? rows.at(-1).at;
  selectSample(nearestSample(rows, start + fraction * (end - start)));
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
window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', drawTrend);
document.addEventListener('visibilitychange', () => { updateMonitorView(); updatePlayerHistory(); });
updateMonitorView();
updatePlayerHistory();
