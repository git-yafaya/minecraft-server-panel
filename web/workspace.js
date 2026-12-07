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
function setPath(id, path) {
  const button = byId(id);
  if (button.title === (path || '')) return;
  button.title = path || '';
  const letters = Array.from(path || '—');
  setText(id, letters.length > 40 ? letters.slice(0, 16).join('') + '…' + letters.slice(-20).join('') : letters.join(''));
  button.disabled = !path;
  button.onclick = async () => {
    try { await navigator.clipboard.writeText(path); notice('已复制完整路径'); }
    catch { notice('复制失败，请从按钮提示中查看完整路径', true); }
  };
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
  const features = [['players','在线名单'],['worlds','存档备份与新档'],['restore','恢复存档'],['startup','启动设置'],['rules','在线规则'],['ranks','指令权限'],['chunky','区块预生成'],['profile','卡顿诊断'],['routesProbe','入口测速'],['joinCheck','进服自检页']];
  byId('capabilityGuide').hidden = !profile;
  if (profile) support.replaceChildren(...features.map(([key,label]) => {
    const row = make('div'); row.append(make('dt',label),make('dd',hasCapability(key) ? '可用' : '不适用')); return row;
  }));
  showView();
}
function drawInstanceDetails({identity,world}) {
  setText('serverName', identity.name || 'Minecraft');
  const software = (identity.software || '').replace(/^Minecraft\s+/, '');
  const java = software.match(/^Java (\S+) · (\S+)/);
  const platforms = {vanilla:'Vanilla',paper:'Paper',purpur:'Purpur',spigot:'Spigot',fabric:'Fabric',quilt:'Quilt',forge:'Forge',neoforge:'NeoForge',hybrid:'混合端',bedrock:'Bedrock',custom:'自定义程序',java:'Java'};
  const platform = platforms[identity.platform];
  const subtitle = platform ? [platform,identity.minecraftVersion].filter(Boolean).join(' ') : java ? java[2] + ' ' + java[1] : software;
  setText('version', subtitle || editionNames[profile?.edition] || '—');
  byId('version').title = software;
  for (const [id,value] of Object.entries({
    bindingName:identity.name, bindingPack:identity.packName, bindingPackVersion:identity.packVersion,
    bindingSoftware:identity.software, bindingEdition:editionNames[profile?.edition || 'java'],
    bindingEntry:profile?.entry
  })) setText(id, value || '—');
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
let motionTimer;
for (const event of ['pointerdown','keydown']) document.addEventListener(event, () => {
  root.dataset.motion = '';
  clearTimeout(motionTimer);
  motionTimer = setTimeout(() => delete root.dataset.motion, 240);
}, {capture:true});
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
  new MutationObserver(() => slide(g)).observe(g,{subtree:true,attributes:true,attributeFilter:['aria-current','aria-pressed','hidden','data-unavailable']});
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
  let link = viewLinks.find(item => item.hash === '#' + view) || viewLinks[0];
  if (profile !== undefined && (!available(link) || view === 'diagnostics' && diagnosticTab(params) === 'lag' && profile && profile.edition !== 'java')) {
    link = viewLinks.at(-1); window.history.replaceState(null,'','#settings');
    notice('当前实例未提供此功能');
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
  }
  groups.forEach(slide);
  if (focus && view === 'settings' && params.get('section') === 'routes') byId('routeSettings').scrollIntoView({block:'start'});
  if (focus && view === 'settings' && params.get('section') === 'extensions') byId('extensionsSection').scrollIntoView({block:'start'});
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
