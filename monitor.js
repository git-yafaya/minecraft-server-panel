'use strict';

const trendMetrics = {
  tps: {label:'TPS', unit:'TPS', divisor:1, digits:1, step:5, baseline:20},
  mspt: {label:'每 tick 用时', unit:'ms', divisor:1, digits:1, step:10, baseline:50},
  rssMiB: {label:'常驻内存', unit:'GiB', divisor:1024, digits:2, step:1, baseline:1}
};
const trendClock = new Intl.DateTimeFormat('zh-CN', {hour:'2-digit', minute:'2-digit', second:'2-digit', hourCycle:'h23'});
const trendDate = new Intl.DateTimeFormat('zh-CN', {month:'2-digit', day:'2-digit', hour:'2-digit', minute:'2-digit', second:'2-digit', hourCycle:'h23'});
const chart = byId('trendChart'), point = byId('trendPoint');
let trendData, trendWindow, trendRequest, trendTimer, selectedAt = null;

function drawTrend() {
  const {width, height} = chart.getBoundingClientRect();
  if (!width || !height) return;
  const ratio = window.devicePixelRatio || 1;
  const ctx = chart.getContext('2d');
  chart.width = Math.round(width * ratio);
  chart.height = Math.round(height * ratio);
  ctx.setTransform(ratio, 0, 0, ratio, 0, 0);

  const key = document.querySelector('[name=trendMetric]:checked').value;
  const metric = trendMetrics[key];
  const display = n => n.toFixed(metric.digits) + ' ' + metric.unit;
  const rows = trendData?.samples || [];
  const values = rows.map(r => Number.isFinite(r[key]) ? r[key] / metric.divisor : null);
  const valid = values.filter(v => v !== null);
  let index = selectedAt === null ? rows.length - 1 : rows.findIndex(row => row.at >= selectedAt);
  if (index < 0) index = rows.length - 1;
  point.max = Math.max(0, rows.length - 1);
  point.value = Math.max(0, index);
  point.disabled = rows.length < 2;
  const reading = rows[index] ? trendDate.format(rows[index].at) + ' · ' +
    (values[index] === null ? '无读数' : display(values[index])) : '—';
  point.setAttribute('aria-valuetext', reading);
  byId('trendReading').textContent = reading;
  const stats = !trendData ? '正在读取采样…' : valid.length ?
    '最低 ' + display(Math.min(...valid)) + ' · 最高 ' + display(Math.max(...valid)) + ' · ' + valid.length + ' 个有效样本' :
    '所选时段暂无' + metric.label + '读数';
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
  for (const tick of [0, ceiling / 2, ceiling]) {
    ctx.strokeStyle = color('--border');
    ctx.beginPath(); ctx.moveTo(left, y(tick)); ctx.lineTo(right, y(tick)); ctx.stroke();
    ctx.fillStyle = color('--muted'); ctx.fillText(String(tick), left - 6, y(tick) + 4);
  }
  if (!rows.length) return;
  const first = rows[0].at, last = rows.at(-1).at;
  const x = at => first === last ? (left + right) / 2 : left + (right - left) * (at - first) / (last - first);
  ctx.textAlign = first === last ? 'center' : 'left';
  ctx.fillText(trendClock.format(first), x(first), height - 7);
  if (first !== last) {
    ctx.textAlign = 'right'; ctx.fillText(trendClock.format(last), right, height - 7);
  }
  // 缺失读数或面板停机期间留白，单独一个采样也显示为点。
  ctx.strokeStyle = ctx.fillStyle = color('--accent');
  ctx.lineWidth = 2;
  ctx.beginPath();
  const maxGapMs = trendData.interval * 1000 * 1.5;
  for (let i = 0; i < rows.length; i++) {
    if (values[i] === null) continue;
    const px = x(rows[i].at), py = y(values[i]);
    if (i > 0 && values[i - 1] !== null && rows[i].at - rows[i - 1].at <= maxGapMs) ctx.lineTo(px, py);
    else ctx.moveTo(px, py);
    ctx.fillRect(px - 1, py - 1, 2, 2);
  }
  ctx.stroke();
  const px = x(rows[index].at);
  ctx.strokeStyle = color('--muted'); ctx.lineWidth = 1; ctx.setLineDash([3, 4]);
  ctx.beginPath(); ctx.moveTo(px, top); ctx.lineTo(px, bottom); ctx.stroke();
  if (values[index] !== null) {
    ctx.beginPath(); ctx.arc(px, y(values[index]), 4, 0, 2 * Math.PI); ctx.fill();
  }
}

function drawWarnings(data) {
  const rows = data.warnings.map(event => {
    const row = make('tr'), time = make('time', trendDate.format(event.at));
    time.dateTime = new Date(event.at).toISOString();
    const cell = make('td'); cell.append(time);
    row.append(cell, make('td', (event.behindMs / 1000).toFixed(2) + ' 秒'), make('td', String(event.ticks)));
    return row;
  });
  if (!rows.length) {
    const row = make('tr'), cell = make('td', '这段时间没有记录到卡顿警告', 'empty');
    cell.colSpan = 3; row.append(cell); rows.push(row);
  }
  byId('lagRows').replaceChildren(...rows);
  byId('lagCount').textContent = data.warningCount + ' 条';
}

async function updateMonitorView() {
  clearTimeout(trendTimer);
  trendRequest?.abort();
  trendRequest = null;
  if (byId('workspace').dataset.view !== 'performance') return;
  const minutes = document.querySelector('[name=trendWindow]:checked').value;
  if (minutes !== trendWindow) {
    trendWindow = minutes; selectedAt = null; trendData = null;
    byId('lagRows').replaceChildren(); byId('lagCount').textContent = '—';
    byId('trendStatus').textContent = '';
    drawTrend();
  }
  const request = new AbortController();
  trendRequest = request;
  try {
    const response = await fetch('/api/performance?minutes=' + minutes, {signal:request.signal});
    if (!response.ok) throw new Error();
    const data = await response.json();
    if (trendRequest !== request) return;
    trendData = data;
    drawTrend();
    drawWarnings(data);
    const latest = data.samples.at(-1);
    byId('trendStatus').textContent = latest && data.now - latest.at > data.interval * 3000 ?
      '采样暂时中断，末次记录于 ' + trendDate.format(latest.at) :
      '每 ' + data.interval + ' 秒采样 · 关闭网页后面板后台继续记录';
  } catch {
    if (trendRequest !== request) return;
    byId('trendStatus').textContent = '暂时无法读取性能记录，稍后自动重试';
    if (!trendData) byId('trendStats').textContent = '暂无可显示的采样';
  } finally {
    if (trendRequest === request) trendTimer = setTimeout(updateMonitorView, 15000);
  }
}

for (const radio of document.querySelectorAll('[name=trendWindow]')) radio.onchange = updateMonitorView;
for (const radio of document.querySelectorAll('[name=trendMetric]')) radio.onchange = drawTrend;
point.oninput = () => {
  const index = Number(point.value);
  selectedAt = index === trendData.samples.length - 1 ? null : trendData.samples[index].at;
  drawTrend();
};
chart.onpointerdown = event => {
  const rows = trendData?.samples;
  if (!rows?.length) return;
  const bounds = chart.getBoundingClientRect();
  const fraction = Math.max(0, Math.min(1, (event.clientX - bounds.left - 37) / (bounds.width - 49)));
  const at = rows[0].at + fraction * (rows.at(-1).at - rows[0].at);
  const closest = rows.reduce((best, row) => Math.abs(row.at - at) < Math.abs(best.at - at) ? row : best);
  selectedAt = closest === rows.at(-1) ? null : closest.at;
  drawTrend();
};
new ResizeObserver(drawTrend).observe(chart);
window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', drawTrend);
updateMonitorView();
