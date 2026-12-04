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

function fillPlayerTarget(template, name) {
  // Brigadier 的非 ASCII 昵称需要作为带引号的参数传入。
  const argument = /^[A-Za-z0-9_.+-]+$/.test(name) ? name : '"' + name.replace(/["\\]/g, '\\$&') + '"';
  return template.replace('<玩家>', () => argument);
}
