'use strict';

function consoleText(raw) {
  const stripped = raw.replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, '').replace(/\r+$/, '');
  // 交互终端会回车覆写提示符。只在可辨认的时间戳前剥掉 >，保留正文中的 >。
  const text = stripped.slice(stripped.lastIndexOf('\r') + 1);
  if (/^(?:[ \t]*>[ \t]*)+$/.test(text)) return '';
  return text.replace(/^(?:[ \t]*>[ \t]*)+(?=(?:\[[^\]]*)?\d\d:\d\d:\d\d)/, '');
}

function parseConsoleLine(raw, previousSeverity = '') {
  const text = consoleText(raw);
  const match = text.match(/^\[[^\]]*?(\d\d:\d\d:\d\d(?:\.\d+)?)\] \[([^\]]+)\/(\w+)\](?: \[([^\]]*)\])?:?\s*(.*)$/);
  if (!match) {
    const short = text.match(/^\[(\d\d:\d\d:\d\d)\s+([A-Z]+)\s*\]:\s*(.*)$/) ||
      text.match(/^(\d\d:\d\d:\d\d)\s+\[\s*([A-Z]+)\s*\]\s*(.*)$/);
    if (short) {
      const [, time, level, message] = short;
      return {raw, text, time, severity:level === 'WARNING' ? 'WARN' : level, message, activity:null};
    }
    return {raw, text, time:'', severity:previousSeverity, message:text, activity:null};
  }
  const [, time, thread, severity, logger, message] = match;
  let activity = null;
  const source = logger?.replace(/\/$/, '');
  if (thread === 'Server thread' && severity === 'INFO' &&
      (!source || source === 'net.minecraft.server.MinecraftServer' || source === 'minecraft/MinecraftServer')) {
    const event = message.match(/^([\p{L}\p{M}\p{N}_.-]{1,16})(?: \(formerly known as [\p{L}\p{M}\p{N}_.-]{1,16}\))? (joined|left) the game$/u);
    if (event) activity = {name:event[1], action:event[2] === 'joined' ? '加入' : '离开'};
  }
  return {raw, text, time, severity, message, activity};
}

function filteredConsoleLines(rows, level, search) {
  const query = search.trim().toLowerCase();
  return rows.filter(row => (!level || row.severity === level) && (!query || row.text.toLowerCase().includes(query)));
}

function escapeSearch(query) {
  return query.replace(/[.*+?^$()|[\]{}\\]/g, '\\$&');
}

function fillPlayerTarget(template, name) {
  // Brigadier 的非 ASCII 昵称需要作为带引号的参数传入。
  const argument = /^[A-Za-z0-9_.+-]+$/.test(name) ? name : '"' + name.replace(/["\\]/g, '\\$&') + '"';
  return template.replace('<玩家>', () => argument);
}

const favoritePrefix = 'mc-panel.favorite:';

function favoriteText(value) {
  const text = value.trim();
  if (!text || !text.replace(/^\//, '').trim()) throw new Error('先在控制台输入或选择一条指令');
  if (/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(value) || new TextEncoder().encode(text).length > 2048) {
    throw new Error('收藏仅支持 2048 字节以内的单行指令');
  }
  return text;
}

function favoriteCommands(store) {
  const saved = [];
  for (let i = 0; i < store.length; i++) {
    const key = store.key(i);
    if (key?.startsWith(favoritePrefix)) saved.push({text:key.slice(favoritePrefix.length), at:Number(store.getItem(key))});
  }
  return saved.sort((a, b) => b.at - a.at || a.text.localeCompare(b.text)).map(item => item.text);
}
