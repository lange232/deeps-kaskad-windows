'use strict';
const tunnelViews = new Map();
let activeTunnelView = '';
let pendingTunnelScroll = null;

function restoreTunnelView(next, sessionChanged) {
  const {primary} = next;
  const name = primary.selected || primary.name;
  const key = name ? JSON.stringify([primary.source, name.toLowerCase(), primary.profileKey]) : '';
  if (key === activeTunnelView && !sessionChanged) return;

  if (sessionChanged) {
    tunnelViews.clear();
  } else if (activeTunnelView) {
    tunnelViews.set(activeTunnelView, {
      view, dashboardTab, advancedTab, groups: [...expandedGroups],
      scroll: pendingTunnelScroll ?? contentScroller.scrollTop,
    });
  }
  const saved = tunnelViews.get(key);
  tunnelViews.delete(key);
  if (saved) {
    dashboardTab = saved.dashboardTab;
    advancedTab = saved.advancedTab;
  }
  expandedGroups.clear();
  for (const group of saved?.groups || []) expandedGroups.add(group);
  if (state) pendingTunnelScroll = saved?.view === view ? saved.scroll : 0;

  activeTunnelView = key;
}

function apply(next) {
  // Polls and command responses may arrive out of snapshot order.
  if (state && next.revision <= state.revision) return;
  const updateChanged = next.updateTag !== state?.updateTag || next.language !== state?.language;
  const sessionChanged = state && (state.signedIn !== next.signedIn || state.email !== next.email ||
    state.server !== next.server);
  const refreshDeviceSession = !state || sessionChanged;
  restoreTunnelView(next, sessionChanged);
  state = next;
  if (refreshDeviceSession) {
    resetDeviceSession();
    refreshDevices();
  }
  if (updateChanged) renderUpdateIndicator();
  updateTunnelGraphs(next);
  renderHeroTraffic();
  // The graph is updated in place; a sample alone must not repaint the page.
  const signature = JSON.stringify({
    ...next, revision: undefined, tunnelTraffic: undefined,
  });
  if (signature === stateSignature) return;
  stateSignature = signature;
  if (editor || editingControl()) {
    pendingRender = true;
    return;
  }
  pendingRender = false;
  renderPreserving();
}

function renderPending() {
  if (pendingRender && !editor && !editingControl()) {
    pendingRender = false;
    renderPreserving();
  }
}

document.addEventListener('focusout', () => setTimeout(renderPending, 0), true);

let pollSequence = 0;
let lastPollResult = 0;
async function load(poll) {
  const sequence = ++pollSequence;
  let message = '';
  try {
    const response = await fetch('/api/state', {cache: 'no-store', signal: poll?.controller.signal});
    if (!response.ok) throw new Error('HTTP ' + response.status);
    const next = await response.json();
    if (!poll?.discarded) apply(next);
  } catch (err) {
    message = t('Backend unavailable: ', 'Сервер недоступен: ') + err.message;
  }
  // An older poll can finish after a newer failure or recovery.
  if (sequence <= lastPollResult || poll?.discarded) return;
  lastPollResult = sequence;
  setPollError(message);
}

if (isTunnelEditorWindow) {
  loadTunnelEditor(editorQuery.get('edit'));
  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape' && !tunnelEditor?.busy) run(closeTunnelEditor);
  });
} else {
  const narrowWindow = matchMedia('(max-width: 720px)');
  function placeMainNavigation() {
    const nav = $('mainNav');
    const next = $(narrowWindow.matches ? 'windowDrag' : 'sidebarTunnelsLabel');
    if (nav.nextElementSibling === next) return;
    const focused = document.activeElement;
    next.before(nav);
    if (nav.contains(focused)) focused.focus({preventScroll: true});
  }
  placeMainNavigation();
  narrowWindow.addEventListener('change', placeMainNavigation);
  $('windowUpdate').addEventListener('click', () => run(() => post('/api/about/open')));
  // Explicit reads after commands are independent of periodic polling.
  let stateTimer = 0;
  let pollRequest = null;
  async function pollState() {
    if (document.hidden || pollRequest) return;
    const request = {controller: new AbortController(), discarded: false};
    pollRequest = request;
    // A stalled response must not block all subsequent updates.
    const timeout = setTimeout(() => request.controller.abort(), 15000);
    try {
      await load(request);
    } finally {
      clearTimeout(timeout);
      if (pollRequest === request) pollRequest = null;
    }
  }
  function syncPolling() {
    syncDevicePolling();
    if (document.hidden) {
      clearInterval(stateTimer);
      stateTimer = 0;
      // Aborting a local fetch while WebView2 hides can race Wails' request
      // handler. Let it finish, but discard its data even after a quick show.
      if (pollRequest) pollRequest.discarded = true;
      pollRequest = null;
      stopLog();
      return;
    }
    if (stateTimer) return;
    stateTimer = setInterval(pollState, 1500);
    pollState();
    if (view === 'advanced' && advancedTab === 'log') {
      if (state) resumeLog();
      else startLog();
    }
  }
  document.addEventListener('visibilitychange', syncPolling);
  syncPolling();
}
