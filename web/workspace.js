'use strict';

const root = document.documentElement;
const viewLinks = [...document.querySelectorAll('.view-nav a')];
const editionNames = {java:'Java 版', bedrock:'基岩版', custom:'自定义程序'};
let profile, profileKey;
function hasCapability(key) {
  if (key === 'addons') return addonKindsFor(panelData?.identity?.platform).length > 0;
  if (key === 'operators') return profile === null || profile?.edition === 'java';
  return profile === null || profile?.capabilities?.[key] === true;
}
function available(element) {
  const {edition, capability} = element.dataset;
  return (!edition || edition === (profile?.edition || 'java')) &&
    (!capability || capability.split(' ').some(hasCapability));
}
function setText(id, value) {
  const el = byId(id);
  if (el.textContent !== value) el.textContent = value;
}
function setPath(id, path, missingText = '') {
  const button = byId(id);
  const label = id === 'dataLocation' ? '数据位置' : '服务端目录';
  const description = path ? '复制' + label + '路径：' + path : missingText || label + '路径不可用';
  if (button.getAttribute('aria-label') === description) return;
  button.setAttribute('aria-label', description);
  button.title = path || '';
  const letters = Array.from(path || missingText || '—');
  setText(id, letters.length > 40 ? letters.slice(0, 16).join('') + '…' + letters.slice(-20).join('') : letters.join(''));
  button.disabled = !path;
  button.onclick = path ? async () => {
    try { await navigator.clipboard.writeText(path); notice('已复制完整路径'); }
    catch { notice('复制失败，请从按钮提示中查看完整路径', true); }
  } : null;
}
function applyProfile(next) {
  const kinds = addonKindsFor(panelData?.identity?.platform);
  const key = JSON.stringify([next ?? null, kinds]);
  if (key === profileKey) return;
  profileKey = key;
  byId('addonsNav').querySelector('span').textContent = kinds.length === 2 ? '模组与插件' : kinds[0] === 'plugins' ? '插件' : '模组';
  profile = next ?? null;
  root.dataset.binding = 'ready';
  for (const el of document.querySelectorAll('[data-capability],[data-edition]')) el.toggleAttribute('data-unavailable', !available(el));
  setText('bindingWorldReason',profile?.worldReason || '');
  byId('bindingWorldReason').hidden = !profile?.worldReason;
  const support = byId('featureSupport');
  const features = [['players','在线名单'],['worlds','存档备份与新档'],['restore','恢复存档'],['startup','启动设置'],['rules','在线规则'],['ranks','指令权限'],['chunky','区块预生成'],['profile','卡顿诊断'],['routesProbe','入口延迟检测'],['joinCheck','进服自检页']];
  byId('capabilityGuide').hidden = !profile;
  if (profile) support.replaceChildren(...features.map(([key,label]) => {
    const row = make('div'); row.append(make('dt',label),make('dd',hasCapability(key) ? '可用' : '不适用')); return row;
  }));
  showView();
}
function drawInstanceDetails({identity,world}) {
  const name = identity.name || 'Minecraft';
  setText('serverName', name);
  setText('headServer', name);
  byId('switchInstance').setAttribute('aria-label', '切换服务端，当前为「' + name + '」');
  setPlatformVersion(byId('version'), identity);
  const software = byId('bindingSoftware');
  const known = setPlatformVersion(software, identity);
  software.parentElement.hidden = !known;
  for (const [id,value] of Object.entries({
    bindingName:name, bindingPack:identity.packName, bindingPackVersion:identity.packVersion,
    // 类型里已经写了 Paper、Fabric 等具体名称，读不到时才单列 Java 版或基岩版。
    bindingEdition:known ? '' : editionNames[profile?.edition || 'java'],
    bindingEntry:profile?.entry
  })) {
    setText(id, value || '');
    byId(id).parentElement.hidden = !value;
  }
  setPath('bindingDir', world.directory);
  document.title = (identity.name || 'Minecraft') + ' · ' + byId('viewTitle').textContent;
}

const compact = matchMedia('(max-width:899.98px)');
function setDrawer(open, focus = false) {
  root.toggleAttribute('data-drawer',open);
  byId('menuButton').setAttribute('aria-expanded',String(open));
  byId('mainContent').inert = open;
  byId('sidebar').inert = compact.matches && !open;
  if (open) byId('switchInstance').disabled ? viewLinks[0].focus() : byId('switchInstance').focus();
  else { closeInstanceMenu(); if (focus) byId('menuButton').focus(); }
}
byId('menuButton').onclick = () => setDrawer(true);
byId('drawerShade').onclick = () => setDrawer(false,true);
compact.addEventListener('change',() => setDrawer(false));
document.addEventListener('keydown', event => {
  if (!root.hasAttribute('data-drawer') || document.querySelector('dialog[open]') || byId('instancePop').matches(':popover-open')) return;
  if (event.key === 'Escape') setDrawer(false,true);
  if (event.key !== 'Tab') return;
  const items = [...byId('sidebar').querySelectorAll('a,button:not(:disabled)')].filter(el => el.getClientRects().length);
  if (event.shiftKey && document.activeElement === items[0]) { event.preventDefault(); items.at(-1).focus(); }
  else if (!event.shiftKey && document.activeElement === items.at(-1)) { event.preventDefault(); items[0].focus(); }
});
document.querySelector('.view-nav').addEventListener('click', event => {
  if (event.target.closest('a') && root.hasAttribute('data-drawer')) setDrawer(false,true);
});
// 初次实例发现和状态请求完成后先绘制静态首屏，通知和状态变化从下一帧起可用动效。
function enableMotionAfterPaint() {
  requestAnimationFrame(() => requestAnimationFrame(() => { root.dataset.motion = ''; }));
}
const themeButtons = [...document.querySelectorAll('[data-theme-choice]')];
function paintTheme() {
  for (const b of themeButtons) b.setAttribute('aria-pressed', String(b.dataset.themeChoice === (root.dataset.theme || 'system')));
}
for (const b of themeButtons) b.onclick = () => {
  applyTheme(b.dataset.themeChoice); paintTheme();
  try { localStorage.setItem(themeKey,b.dataset.themeChoice); } catch { /* 当前窗口仍保留选择。 */ }
};
window.addEventListener('storage', event => {
  if (event.key === themeKey || event.key === null) { applyTheme(event.newValue); paintTheme(); }
});
paintTheme();

const groups = [...document.querySelectorAll('.segments,.view-nav')];
const reducedMotion = matchMedia('(prefers-reduced-motion: reduce)');
const segmentTimers = new Map();
function clearSegment(pane) {
  clearTimeout(segmentTimers.get(pane));
  segmentTimers.delete(pane);
  delete pane.dataset.segmentEnter;
}
function enterSegment(pane) {
  clearSegment(pane);
  if (!root.hasAttribute('data-motion') || reducedMotion.matches || !pane.getClientRects().length) return;
  pane.dataset.segmentEnter = '';
  const animation = pane.getAnimations().find(a => a.animationName === 'segment-in');
  const timing = animation?.effect?.getComputedTiming();
  if (!timing?.activeDuration || !Number.isFinite(timing.endTime) || timing.endTime <= 0) {
    delete pane.dataset.segmentEnter;
    return;
  }
  animation.currentTime = 0;
  // 标记只影响绘制。结束事件可能缺失或属于上一次切换。
  const timer = setTimeout(() => {
    if (segmentTimers.get(pane) === timer) clearSegment(pane);
  }, timing.endTime + 50);
  segmentTimers.set(pane,timer);
}
reducedMotion.addEventListener('change',() => {
  if (reducedMotion.matches) for (const pane of segmentTimers.keys()) clearSegment(pane);
});
function slide(group) {
  const selected = group.querySelector('[aria-current=page],[aria-pressed=true],label:has(:checked)');
  if (!selected || !selected.getClientRects().length) { group.removeAttribute('data-slide'); return; }
  const {offsetLeft:x,offsetTop:y,offsetWidth:w,offsetHeight:h} = selected;
  for (const [name,value] of Object.entries({x,y,w,h})) group.style.setProperty('--slider-'+name,value+'px');
  group.dataset.slide = '';
}
const sizes = new ResizeObserver(entries => entries.forEach(({target}) => slide(target)));
for (const g of groups) {
  sizes.observe(g);
  let selected = g.querySelector('[aria-pressed=true]');
  new MutationObserver(() => {
    slide(g);
    const next = g.querySelector('[aria-pressed=true]');
    if (selected === next) return;
    selected = next;
    if (!g.hasAttribute('aria-controls') || !g.getClientRects().length) return;
    for (const id of g.getAttribute('aria-controls').split(' ')) enterSegment(byId(id));
  }).observe(g,{subtree:true,attributes:true,attributeFilter:['aria-current','aria-pressed','hidden','data-unavailable']});
  g.addEventListener('change', () => slide(g));
}

function showView(focus = false) {
  const [hash,query] = location.hash.slice(1).split('?');
  const params = new URLSearchParams(query);
  let view = hash || 'overview';
  if (view === 'performance') {
    view = 'diagnostics';
    if (params.has('at')) params.set('tab','lag');
    window.history.replaceState(null,'','#diagnostics' + (params.size ? '?' + params : ''));
  }
  if (view.startsWith('addons/')) view = 'addons';
  if (view === 'overview' && params.get('section') === 'setup' || view === 'setup') view = 'settings';
  if (view === 'access') view = 'players';
  if (view === 'world' && params.get('section') === 'backups') view = 'backups';
  // 联机入口搬到了概览，可选扩展搬到了插件页；旧书签仍落到新位置。
  const moved = view === 'settings' && {routes:'overview',extensions:'addons'}[params.get('section')];
  if (moved) { view = moved; window.history.replaceState(null,'','#' + moved + '?section=' + params.get('section')); }
  let link = viewLinks.find(item => item.hash === '#' + view) || viewLinks[0];
  // 当前服务端不支持的页面不再跳到设置：整页不适用就回概览，诊断里只有卡顿分区不适用就留在诊断。
  const edition = editionNames[profile?.edition] || '当前服务端';
  if (profile !== undefined && !available(link)) {
    const title = link.querySelector('span').textContent;
    link = viewLinks[0]; window.history.replaceState(null,'','#overview');
    notice(edition + '没有「' + title + '」页面，已回到概览');
  } else if (profile !== undefined && view === 'diagnostics' && diagnosticTab(params) === 'lag' && profile && profile.edition !== 'java') {
    window.history.replaceState(null,'','#diagnostics');
    notice(edition + '不提供卡顿分析，已显示性能记录');
  }
  view = link.hash.slice(1);
  const workspace = byId('workspace'), before = workspace.dataset.view;
  workspace.dataset.view = view;
  if (before === 'world' && view !== before && hasWorldDraft()) notice('世界设置的修改已保留');
  for (const item of viewLinks) {
    if (link === item) item.setAttribute('aria-current','page');
    else item.removeAttribute('aria-current');
  }
  for (const section of document.querySelectorAll('[data-views]')) section.hidden = !section.dataset.views.split(' ').includes(view);
  const title = link.querySelector('span').textContent;
  setText('viewTitle', title);
  document.title = (panelData?.identity?.name || 'Minecraft') + ' · ' + title;
  const player = showPlayersView(view, params, focus);
  if (view === 'console') drawLog();
  if (focus && !player && !(view === 'diagnostics' && params.has('at')) && before !== view) byId('viewTitle').focus({preventScroll:true});
  if (hasPanelInstance()) {
    paintWorldControls();
    if (focus && ['world','backups','settings'].includes(view)) refreshState();
    window.updateAddonView?.();
    window.updateDashboardView?.();
    window.updateScheduleView?.();
    window.updateCrashView?.();
    window.updateMonitorView?.();
    window.updatePlayerHistory?.();
    window.updateRoutesView?.();
    window.updateJavaView?.();
  }
  groups.forEach(slide);
  if (focus && view === 'overview' && params.get('section') === 'routes') byId('routeCard')?.scrollIntoView({block:'start'});
  if (focus && view === 'addons' && params.get('section') === 'extensions') byId('extensionsSection')?.scrollIntoView({block:'start'});
  if (view === 'world') {
    const target = {heap:'worldHeap',properties:'propertyPanel',chunks:'worldChunky',rules:'worldRules'}[params.get('section')];
    const section = target && byId(target);
    if (section && !section.hidden && !section.hasAttribute('data-unavailable')) {
      section.scrollIntoView({block:'start'});
      if (focus) section.querySelector('h2[tabindex]')?.focus({preventScroll:true});
    }
  }
}
document.querySelector('.skip-link').onclick = e => { e.preventDefault(); byId(picking || !hasPanelInstance() ? 'instanceLanding' : 'mainContent').focus(); };
window.addEventListener('hashchange', () => {
  if (!hasPanelInstance()) return;
  if (playerDialog.open) playerDialog.close();
  window.scrollTo(0,0);
  showView(true);
});
window.addEventListener('scroll', () => document.querySelector('.page-head').classList.toggle('scrolled',window.scrollY > 0), {passive:true});
setDrawer(false);
window.addEventListener('DOMContentLoaded',loadInstances,{once:true});
