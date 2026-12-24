'use strict';

function consoleText(raw) {
  const stripped = raw.replace(/\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\))/g, '')
    .replace(/§[0-9a-fk-orx]/gi, '').replace(/\r+$/, '');
  // 交互终端会回车覆写提示符。只在可辨认的时间戳前剥掉 >，保留正文中的 >。
  const text = stripped.slice(stripped.lastIndexOf('\r') + 1);
  if (/^(?:[ \t]*>[ \t]*)+$/.test(text)) return '';
  return text.replace(/^(?:[ \t]*>[ \t]*)+(?=(?:\[[^\]]*)?\d\d:\d\d:\d\d)/, '');
}

function joinAnnouncement(message) {
  const event = message.match(/^([\p{L}\p{M}\p{N}_.-]{1,16})(?: \(formerly known as [\p{L}\p{M}\p{N}_.-]{1,16}\))? (joined|left) the game$/u);
  return event ? {name:event[1], action:event[2] === 'joined' ? '加入' : '离开'} : null;
}

function parseConsoleLine(raw, previousSeverity = '') {
  const text = consoleText(raw);
  const match = text.match(/^\[[^\]]*?(\d\d:\d\d:\d\d(?:\.\d+)?)\] \[([^\]]+)\/(\w+)\](?: \[([^\]]*)\])?:?\s*(.*)$/);
  if (!match) {
    const short = text.match(/^\[(\d\d:\d\d:\d\d)\s+([A-Z]+)\s*\]:\s*(.*)$/) ||
      text.match(/^(\d\d:\d\d:\d\d)\s+\[\s*([A-Z]+)\s*\]\s*(.*)$/) ||
      text.match(/^(?:NO LOG FILE! - )?\[\d{4}-\d{2}-\d{2} (\d\d:\d\d:\d\d(?::\d{3})?) ([A-Z]+)\]\s*(.*)$/);
    if (short) {
      const [, time, level, message] = short;
      return {raw, text, time:time.replace(/:(\d{3})$/, '.$1'), severity:level === 'WARNING' ? 'WARN' : level, message,
        activity:level === 'INFO' && /^\[\d\d:\d\d:\d\d INFO\]/.test(text) ? joinAnnouncement(message) : null};
    }
    return {raw, text, time:'', severity:previousSeverity, message:text, activity:null};
  }
  const [, time, thread, severity, logger, message] = match;
  let activity = null;
  const source = logger?.replace(/\/$/, '');
  if (thread === 'Server thread' && severity === 'INFO' &&
      (!source || source === 'net.minecraft.server.MinecraftServer' || source === 'minecraft/MinecraftServer')) {
    activity = joinAnnouncement(message);
  }
  return {raw, text, time, severity, message, activity};
}

function filteredConsoleLines(rows, level, search, includeCollection = false) {
  const query = search.trim().toLowerCase();
  return rows.filter(row => (includeCollection || !row.collection) &&
    (!level || row.severity === level) && (!query || row.text.toLowerCase().includes(query)));
}

function escapeSearch(query) {
  return query.replace(/[.*+?^$()|[\]{}\\]/g, '\\$&');
}

function createConsoleEntry(row, pattern) {
  const el = make('div', undefined, row.time ? 'entry' : 'entry plain');
  const time = make('time', row.time);
  const severity = make('b', row.time ? row.severity : '', row.severity.toLowerCase());
  const message = make('span', row.message, 'message');
  if (pattern) {
    const hits = [time, severity, message].map(part => highlight(part, pattern));
    if (!hits.includes(true)) { message.textContent = row.text; highlight(message, pattern); }
  }
  if (row.panel || row.collection) message.prepend(make('span', row.panel ? '面板' : '面板查询', 'collection-label'));
  el.title = row.text;
  el.append(time, severity, message);
  return el;
}

function fillPlayerTarget(template, name) {
  // Brigadier 的非 ASCII 昵称需要作为带引号的参数传入。
  const argument = /^[A-Za-z0-9_.+-]+$/.test(name) ? name : '"' + name.replace(/["\\]/g, '\\$&') + '"';
  return template.replace('<玩家>', () => argument);
}

// 收藏和历史按服务端目录分开保存；旧版单实例接口没有目录时沿用原来的全局键。
const favoritePrefix = 'mc-panel.favorite:';
function favoritePrefixFor(scope) {
  return scope ? 'mc-panel.favorite@' + encodeURIComponent(scope) + ':' : favoritePrefix;
}
function historyKeyFor(scope) {
  return 'mc-panel.history' + (scope ? '@' + encodeURIComponent(scope) : '');
}

function favoriteText(value) {
  const text = value.trim();
  if (!text || !text.replace(/^\//, '').trim()) throw new Error('请先在控制台输入或选择一条指令');
  if (/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(value) || new TextEncoder().encode(text).length > 2048) {
    throw new Error('收藏仅支持 2048 字节以内的单行指令');
  }
  return text;
}

function favoriteCommands(store, prefix = favoritePrefix) {
  const saved = [];
  for (let i = 0; i < store.length; i++) {
    const key = store.key(i);
    if (key?.startsWith(prefix)) saved.push({text:key.slice(prefix.length), at:Number(store.getItem(key))});
  }
  return saved.sort((a, b) => b.at - a.at || a.text.localeCompare(b.text)).map(item => item.text);
}
