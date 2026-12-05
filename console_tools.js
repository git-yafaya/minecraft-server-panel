'use strict';

function parseConsoleLine(raw, previousSeverity = '') {
  const match = raw.match(/^\[[^\]]*?(\d\d:\d\d:\d\d(?:\.\d+)?)\] \[([^\]]+)\/(\w+)\](?: \[([^\]]*)\])?:?\s*(.*)$/);
  if (!match) return {raw, time:'', severity:previousSeverity, message:raw, activity:null};
  const [, time, thread, severity, logger, message] = match;
  let activity = null;
  const source = logger?.replace(/\/$/, '');
  if (thread === 'Server thread' && severity === 'INFO' &&
      (!source || source === 'net.minecraft.server.MinecraftServer' || source === 'minecraft/MinecraftServer')) {
    const event = message.match(/^([\p{L}\p{M}\p{N}_.-]{1,16})(?: \(formerly known as [\p{L}\p{M}\p{N}_.-]{1,16}\))? (joined|left) the game$/u);
    if (event) activity = {name:event[1], action:event[2] === 'joined' ? '加入' : '离开'};
  }
  return {raw, time, severity, message, activity};
}

function filteredConsoleLines(rows, level, search) {
  const query = search.trim().toLowerCase();
  return rows.filter(row => (!level || row.severity === level) && (!query || row.raw.toLowerCase().includes(query)));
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
