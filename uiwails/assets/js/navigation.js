'use strict';
function renderNav() {
  const signature = JSON.stringify([
    state.language,
    view,
    state.busy,
    state.tunnels,
    {name: state.primary.name, selected: state.primary.selected, state: state.primary.state},
  ]);
  if (signature === navSignature) return;
  navSignature = signature;
  $('navDashboard').textContent = t('Home', 'Главная');
  $('navAdvanced').textContent = t('Advanced', 'Дополнительно');
  $('navDevices').textContent = t('Devices', 'Устройства');
  $('mainNav').setAttribute('aria-label', t('Sections', 'Разделы'));
  renderWindowControls();
  $('sidebarTunnelsLabel').textContent = t('TUNNELS', 'ТУННЕЛИ');
  const host = $('sidebarTunnels');
  const scroll = host.scrollTop;
  clear(host);
  const tunnels = (state && state.tunnels) || [];
  if (!tunnels.length) {
    host.appendChild(el('div', 'side-muted', t('No tunnels', 'Нет туннелей')));
  }
  for (const tunnel of tunnels) {
    const token = tunnelDisplayState(tunnel);
    const row = el('div', 'side-tunnel' + (tunnel.primary ? ' active' : ''));
    const select = el('button', 'side-tunnel-name');
    select.type = 'button';
    select.dataset.action = 'sidebar-tunnel';
    select.dataset.name = tunnel.name;
    select.dataset.own = tunnel.own ? '1' : '0';
    select.title = tunnel.name + ' · ' + statusText(token);
    select.setAttribute('aria-label', select.title);
    select.appendChild(el('span', 'dot ' + stateDotClass(token)));
    select.appendChild(el('span', 'name', tunnel.name));
    row.appendChild(select);

    const running = token === 'connected';
    const changing = token === 'connecting' || token === 'disconnecting';
    const quick = el('button', 'side-action');
    quick.type = 'button';
    quick.dataset.action = 'side-tunnel-toggle';
    quick.dataset.name = tunnel.name;
    quick.dataset.running = running ? '1' : '0';
    quick.disabled = busy() || changing;
    paintIcon(quick, running ? 'stop' : 'play',
      (running ? t('Disconnect ', 'Отключить ') : t('Connect ', 'Подключить ')) + tunnel.name);
    row.appendChild(quick);
    host.appendChild(row);
  }
  host.scrollTop = scroll;
}

function renderWindowControls() {
  const maximize = $('windowMaximize');
  for (const [button, label] of [
    [$('windowMinimize'), t('Minimize', 'Свернуть')],
    [maximize, maximize.classList.contains('maximized') ? t('Restore', 'Восстановить') : t('Maximize', 'Развернуть')],
    [$('windowClose'), t('Close', 'Закрыть')],
  ]) {
    button.setAttribute('aria-label', label);
    button.title = label;
  }
}

function renderUpdateIndicator() {
  const button = $('windowUpdate');
  button.hidden = !state.updateTag;
  if (button.hidden) return;
  const label = t('Update available: ', 'Доступно обновление: ') + state.updateTag.slice(1);
  button.setAttribute('aria-label', label);
  button.title = label;
}

// applyView makes the frontend-owned view state authoritative on every
// render: polling must never move the user back to another tab.
const contentScroller = document.querySelector('.content');
const heroMotion = matchMedia('(prefers-reduced-motion: no-preference)');
let heroCompact = false;
function syncHeroCompact() {
  const y = contentScroller.scrollTop;
  const collapseAt = 24;
  // Short tabs never collapse the card: there is nothing to make room for.
  // The length gate applies only when entering compact mode; while compact,
  // shrinking the card itself would shrink the measured overflow and flap.
  const longEnough = !heroCompact &&
    contentScroller.scrollHeight - contentScroller.clientHeight > 300;
  const next = view === 'dashboard' && (heroCompact
    ? y >= 12
    : longEnough && y > 0 && (y >= collapseAt || y + contentScroller.clientHeight >= contentScroller.scrollHeight - 1));
  if (next === heroCompact) return;
  const hero = document.querySelector('.hero');
  heroCompact = next;
  hero.classList.toggle('compact', next);
  if (next && y < collapseAt) contentScroller.scrollTop = collapseAt;
  if (!next && view === 'dashboard' && heroMotion.matches) {
    for (const detail of hero.querySelectorAll('.status .dot, .status-main, .meta, .hero-traffic:not([hidden])')) {
      detail.animate([{opacity: 0}, {opacity: 1}], {duration: 180, easing: 'ease-out'});
    }
  }
  syncHeroTrafficMotion();
}
contentScroller.addEventListener('scroll', syncHeroCompact, {passive: true});

const dashboardTabs = [
  {key: 'exits', button: $('tabExits'), en: 'Internet exits', ru: 'Интернет-выходы'},
  {key: 'subnets', button: $('tabSubnets'), en: 'Subnets', ru: 'Подсети'},
  {key: 'routes', button: $('tabRoutes'), en: 'Routes', ru: 'Маршруты'},
  {key: 'apps', button: $('tabApps'), en: 'Applications', ru: 'Приложения'},
];

function renderDashboardTabs() {
  const available = dashboardTabs.filter(({key}) => state[key].available);
  const active = available.find(({key}) => key === dashboardTab) || available[0];
  const tablist = $('dashboardTabs');
  tablist.hidden = !active;
  tablist.setAttribute('aria-label', t('Dashboard sections', 'Разделы панели'));
  for (const tab of dashboardTabs) {
    const {key, button, en, ru} = tab;
    const selected = tab === active;
    button.textContent = t(en, ru);
    button.hidden = !available.includes(tab);
    button.classList.toggle('active', selected);
    button.setAttribute('aria-selected', String(selected));
    button.tabIndex = selected ? 0 : -1;
    $(key + 'Header').hidden = !selected;
    $(button.getAttribute('aria-controls')).hidden = !selected;
  }
}

function selectDashboardTab(tab) {
  if (tab.button.hidden) return;
  const changed = tab.button.getAttribute('aria-selected') !== 'true';
  dashboardTab = tab.key;
  try {
    sessionStorage.setItem('deeps.dashboardTab', dashboardTab);
  } catch (_) {
    // Persistence is best effort.
  }
  if (changed) {
    contentScroller.scrollTop = 0;
    syncHeroCompact();
    renderDashboardTabs();
  }
  tab.button.focus({preventScroll: true});
}

for (const tab of dashboardTabs) {
  tab.button.addEventListener('click', () => selectDashboardTab(tab));
}
$('dashboardTabs').addEventListener('keydown', (event) => {
  const tabs = dashboardTabs.filter(({button}) => !button.hidden);
  const index = tabs.findIndex(({button}) => button === event.target);
  if (index < 0) return;
  let next;
  switch (event.key) {
    case 'ArrowLeft': next = (index + tabs.length - 1) % tabs.length; break;
    case 'ArrowRight': next = (index + 1) % tabs.length; break;
    case 'Home': next = 0; break;
    case 'End': next = tabs.length - 1; break;
    default: return;
  }
  event.preventDefault();
  selectDashboardTab(tabs[next]);
});

function applyView() {
  $('dashboardView').hidden = view !== 'dashboard';
  $('advancedView').hidden = view !== 'advanced';
  $('devicesView').hidden = view !== 'devices';
  const controls = $('narrowControls');
  const slot = $({dashboard: 'heroControls', devices: 'devicesControls', advanced: 'advancedControls'}[view]);
  if (controls.parentElement !== slot) slot.appendChild(controls);
  $('advTunnels').hidden = advancedTab !== 'tunnels';
  $('advLog').hidden = advancedTab !== 'log';
  $('advDriver').hidden = advancedTab !== 'driver';
  for (const [id, section] of [['navDashboard', 'dashboard'], ['navDevices', 'devices'], ['navAdvanced', 'advanced']]) {
    const button = $(id);
    const selected = view === section;
    button.classList.toggle('active', selected);
    if (selected) button.setAttribute('aria-current', 'page');
    else button.removeAttribute('aria-current');
  }
  $('tabTunnels').classList.toggle('active', advancedTab === 'tunnels');
  $('tabLog').classList.toggle('active', advancedTab === 'log');
  $('tabDriver').classList.toggle('active', advancedTab === 'driver');
  syncHeroCompact();
  syncHeroTrafficMotion();
  try {
    sessionStorage.setItem('deeps.view', view);
    sessionStorage.setItem('deeps.advancedTab', advancedTab);
  } catch (_) {
    // Persistence is best effort.
  }
  const logVisible = view === 'advanced' && advancedTab === 'log';
  if (logVisible && !logTimer) startLog();
  if (!logVisible && logTimer) stopLog();
  // Re-read the driver status (certificate stores, test mode) on every open.
  if (view === 'advanced' && advancedTab === 'driver') {
    if (!driverOpened) {
      driverOpened = true;
      run(() => post('/api/advanced/driver/refresh'));
    }
  } else {
    driverOpened = false;
  }
}

function captureFocus() {
  const node = document.activeElement;
  if (!node || node === document.body) return null;
  return {
    id: node.id || '',
    action: node.dataset ? node.dataset.action || '' : '',
    name: node.dataset ? node.dataset.name || '' : '',
    path: node.dataset ? node.dataset.path || '' : '',
    index: node.dataset ? node.dataset.index || '' : '',
  };
}

function restoreFocus(focus) {
  if (!focus) return;
  let node = null;
  if (focus.id) node = document.getElementById(focus.id);
  if (!node && focus.action) {
    node = Array.from(document.querySelectorAll('[data-action="' + focus.action + '"]'))
      .find((candidate) => (candidate.dataset.name || '') === focus.name &&
        (candidate.dataset.path || '') === focus.path &&
        (candidate.dataset.index || '') === focus.index) || null;
  }
  if (node && typeof node.focus === 'function') {
    try { node.focus({preventScroll: true}); } catch (_) { node.focus(); }
  }
}

// renderPreserving keeps the page scroll position and keyboard focus across
// the part of the DOM that a poll rebuilds.
function renderPreserving() {
  const scroll = window.scrollY;
  const focus = captureFocus();
  render();
  if (pendingTunnelScroll !== null) {
    contentScroller.scrollTop = pendingTunnelScroll;
    pendingTunnelScroll = null;
    syncHeroCompact();
  }
  if (window.scrollY !== scroll) window.scrollTo(0, scroll);
  restoreFocus(focus);
}

function setView(next) {
  view = next;
  if (next === 'advanced') {
    setAdvancedTab(advancedTab);
  } else {
    stopLog();
  }
  applyView();
  if (state) renderPreserving();
  if (next === 'devices') refreshDevices();
}

function setAdvancedTab(tab) {
  advancedTab = tab;
  applyView();
  if (state) renderPreserving();
}
