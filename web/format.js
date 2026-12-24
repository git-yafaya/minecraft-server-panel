'use strict';

// 面板和离线自检页共用同一份运行端显示规则。
function platformVersion(identity) {
  const names = {vanilla:'Vanilla',paper:'Paper',purpur:'Purpur',spigot:'Spigot',fabric:'Fabric',quilt:'Quilt',forge:'Forge',neoforge:'NeoForge',hybrid:'混合端',bedrock:'Bedrock',custom:'自定义程序',java:'Java'};
  const raw = identity?.software || '', platform = identity?.platform;
  const [edition, detail] = raw.split(' · ');
  const java = edition.match(/^(?:Minecraft )?Java(?: (.+))?$/);
  const mc = identity?.minecraftVersion || java?.[1];
  if (platform === 'bedrock' || platform === 'custom') {
    return [edition.replace(/^Minecraft (?=Bedrock$)/, '') || names[platform], mc || detail].filter(Boolean).join(' ');
  }
  const engine = (java ? detail : edition) || names[platform] || (java ? 'Java' : '');
  const bukkit = engine.match(/^(Paper|Purpur|Spigot)(?: (\S+))?$/i);
  let label = engine;
  if (bukkit) {
    const version = bukkit[2] || '';
    const build = version.match(/^(?:(\d+(?:\.\d+)+)-|git-(?:Paper|Purpur|Spigot)-)?(\d+)(?:$|[-+])/i);
    const gameVersion = mc || build?.[1] || (/^\d+(?:\.\d+)+$/.test(version) ? version : '');
    label = [names[bukkit[1].toLowerCase()], gameVersion].filter(Boolean).join(' ');
    if (build) label += ' · #' + build[2];
  } else if ((java && !detail || !raw || engine === '混合端') && mc) {
    label = [engine, mc].filter(Boolean).join(' ');
  }
  return platform === 'hybrid' && !label.startsWith('混合端') ? label + ' · 混合端' : label;
}

function setPlatformVersion(element, identity) {
  const label = platformVersion(identity), full = identity?.software || '';
  if (element.textContent !== (label || '—')) element.textContent = label || '—';
  if (element.title !== full) element.title = full;
  return label;
}

// 全站统一的短时间：今天 19:10、昨天 19:10、12 月 19 日 19:10，悬停处另给完整时间。卡顿等需要区分先后的地方带秒。
function panelTimeLabel(at, now = Date.now(), seconds = false) {
  const date = new Date(at), today = new Date(now);
  if (!Number.isFinite(date.getTime())) return '—';
  const clock = [date.getHours(), date.getMinutes(), ...(seconds ? [date.getSeconds()] : [])].map(n => String(n).padStart(2, '0')).join(':');
  const day = d => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const diff = Math.round((day(today) - day(date)) / 86400000);
  if (diff === 0) return '今天 ' + clock;
  if (diff === 1) return '昨天 ' + clock;
  return (date.getFullYear() !== today.getFullYear() ? date.getFullYear() + ' 年 ' : '') + (date.getMonth() + 1) + ' 月 ' + date.getDate() + ' 日 ' + clock;
}

// 整数计数保留精确的零。连续量的已采样零与 null 分别显示。
function metricNumber(value, digits = 1) {
  if (!Number.isFinite(value)) return '—';
  if (value >= 0 && value < 0.05) return '<0.1';
  if (digits === null) return String(value);
  return value.toFixed(digits === 0 && value > 0 && value < 1 ? 1 : digits);
}

function unavailableGameMessage(game, action) {
  if (game.state === 'starting') return '开服完成后' + action;
  if (game.processActive === false) return '开服后' + action;
  return '服务端未响应';
}

function emptyRosterMessage(game) {
  if (!game.online) return unavailableGameMessage(game, '显示在线玩家');
  if (!Number.isFinite(game.count) || game.count < 0) return '在线人数未知';
  return game.count ? '服务端未返回玩家名' : '暂无在线玩家';
}
