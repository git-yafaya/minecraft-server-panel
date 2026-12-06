'use strict';

// 服务器能力决定哪些操作可见，URL 保留当前工作分区。
const viewLinks = [...document.querySelectorAll('.view-nav a')];
const worldLinks = [...document.querySelectorAll('.world-nav a')];
const viewNames = {overview:'服务器概览', setup:'接入信息', console:'控制台', access:'玩家与权限', world:'世界设置', performance:'性能记录'};
const editionNames = {java:'Java 版', bedrock:'基岩版', custom:'自定义服务端'};
const featureRows = [
  ['players','玩家列表'], ['worlds','存档备份与新档'], ['restore','恢复所选存档'],
  ['startup','启动设置'], ['rules','游戏规则与运行指标'], ['ranks','按指令授权'],
  ['chunky','区块预生成'], ['profile','游戏线程采样'], ['routesProbe','联机入口测速'], ['joinCheck','朋友进服自检页']
];
let profile, profileKey;

function hasCapability(key) {
  // 旧版状态接口没有能力清单，保留原有 Java 面板的功能入口。
  if (key === 'operators') return profile === null || profile?.edition === 'java';
  return profile === null || profile?.capabilities?.[key] === true;
}
function available(element) {
  const {edition, capability} = element.dataset;
  return (!edition || edition === (profile?.edition || 'java')) &&
    (!capability || capability.split(' ').some(hasCapability));
}
function setText(id, value) {
  const element = byId(id);
  if (element.textContent !== value) element.textContent = value;
}
function applyProfile(next) {
  const key = JSON.stringify(next ?? null);
  if (key === profileKey) return;
  profileKey = key;
  profile = next ?? null;
  document.documentElement.dataset.binding = 'ready';
  setText('playersNav', hasCapability('operators') ? '玩家与权限' : '玩家');
  for (const el of document.querySelectorAll('[data-capability], [data-edition]')) {
    el.toggleAttribute('data-unavailable', !available(el));
  }
  if (!hasCapability('rules')) document.querySelector('[name=trendMetric][value=rssMiB]').checked = true;
  setText('bindingWorldReason', profile?.worldReason || '');
  byId('bindingWorldReason').hidden = !profile?.worldReason;
  const support = byId('featureSupport');
  if (!profile) support.replaceChildren(make('li', '此版面板未报告逐项能力，可在各功能中查看实际状态。', 'hint'));
  else support.replaceChildren(...featureRows.map(([key, label]) => {
    const row = make('li'), enabled = hasCapability(key);
    row.append(make('span', label), make('small', enabled ? '可用' : '当前未提供', enabled ? 'supported' : ''));
    return row;
  }));
  showView();
}

function drawOverview({game, world, identity}) {
  const external = game.processActive && game.managed === false;
  const java = !profile || profile.edition === 'java';
  setText('overviewKind', java ? '当前存档' : '当前服务端');
  setText('overviewWorld', java ? world.name : identity.name);
  setText('overviewPlayers', game.online && Number.isFinite(game.count) ? String(game.count) + (game.limit ? ' / ' + game.limit : '') : '—');
  const hint = external ? '服务端由其他控制台运行。请在原控制台正常停服，再从这里开服以接管。' :
    !game.processActive ? '已停服。点「开服」启动当前服务端。' :
    !game.online ? '已检测到游戏进程，正在等待服务端响应。' : '';
  setText('controlHint', hint);
  byId('controlHint').hidden = !hint;
  setText('overviewPack', identity.packName || '未设置');
  setText('overviewPackVersion', identity.packVersion || '未设置');
  setText('bindingName', identity.name || '未填写');
  setText('bindingPack', identity.packName || '未设置');
  setText('bindingPackVersion', identity.packVersion || '未设置');
  setText('bindingSoftware', identity.software || '未识别');
  setText('bindingEdition', profile ? editionNames[profile.edition] || profile.edition : 'Java 版（旧版接口）');
  setText('bindingEntry', profile?.entry || '面板未报告启动入口');
  setText('bindingDir', world.directory || '面板未报告目录');
  setText('bindingGuide', external ? hint : '');
}

function showView(focus = false) {
  const [hash, query] = location.hash.split('?');
  const params = new URLSearchParams(query);
  let current = viewLinks.find(link => link.hash === hash) || viewLinks[0];
  let view = current.hash.slice(1);
  if (profile !== undefined && (!available(current) || (view === 'performance' && params.has('at') && profile && profile.edition !== 'java'))) {
    notice('当前服务端未提供此功能，可在接入信息中查看支持项。');
    window.history.replaceState(null, '', '#overview?section=setup');
    current = viewLinks[0];
    view = 'setup';
  } else if (view === 'overview' && params.get('section') === 'setup') view = 'setup';
  const workspace = byId('workspace');
  if (workspace.dataset.view === 'world' && view !== 'world' && !byId('worldDraftBadge').hidden) {
    notice('世界设置有未保存的更改，返回后可继续编辑。');
  }
  workspace.dataset.view = view;
  for (const link of viewLinks) {
    if (link === current) link.setAttribute('aria-current', 'page');
    else link.removeAttribute('aria-current');
  }
  for (const section of document.querySelectorAll('[data-views]')) section.hidden = !section.dataset.views.split(' ').includes(view);
  const groups = worldLinks.filter(link => profile === undefined || available(link));
  const group = groups.find(link => link.dataset.section === (params.get('section') || 'settings')) || groups[0];
  workspace.dataset.section = group?.dataset.section || '';
  for (const link of worldLinks) {
    if (link === group) link.setAttribute('aria-current', 'page');
    else link.removeAttribute('aria-current');
  }
  for (const section of document.querySelectorAll('[data-world-section]')) {
    section.hidden = section.dataset.worldSection !== group?.dataset.section;
  }
  const title = view === 'access' ? byId('playersNav').textContent : viewNames[view];
  setText('viewTitle', title);
  document.title = (panelData?.identity?.name || 'Minecraft') + ' · ' + title;
  const player = view === 'access' && hasCapability('players') && hasCapability('rules') && params.get('player');
  workspace.classList.toggle('network-view', Boolean(player));
  byId('networkHistory').hidden = !player;
  if (player) {
    byId('activityCard').hidden = byId('adminCard').hidden = true;
    setText('networkTitle', player + ' 的网络记录');
    document.querySelector('[name=networkWindow][value="' + (params.get('minutes') === '60' ? '60' : '15') + '"]').checked = true;
  }
  syncPlayerHistoryLinks();
  if (view === 'console') drawLog();
  if (view === 'access' && !player) {
    byId(params.get('activity') === 'disconnects' ? 'activityDisconnects' : 'activitySessions').checked = true;
    drawActivity();
    if (hasCapability('operators')) { setAccessPending(true); refreshState(); }
  }
  if (focus && !player && !(view === 'performance' && params.has('at'))) byId('viewTitle').focus({preventScroll:true});
  if (view === 'world') {
    paintWorldControls();
    if (focus && ['backups','chunks'].includes(workspace.dataset.section)) refreshState();
  }
  window.updateMonitorView?.();
  window.updatePlayerHistory?.();
  window.updateRoutesView?.();
}
document.querySelector('.skip-link').onclick = event => {
  event.preventDefault();
  byId(hasPanelInstance() ? 'mainContent' : 'instanceLanding').focus();
};
window.addEventListener('hashchange', () => {
  if (playerDialog.open) playerDialog.close();
  showView(true);
  window.scrollTo(0, 0);
});
void loadInstances();
