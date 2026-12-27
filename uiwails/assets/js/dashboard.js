'use strict';
function dismissPrimaryNotice() {
  const notice = $('primaryNotice');
  const hadFocus = notice.contains(document.activeElement);
  notice.hidden = true;
  if (hadFocus && view === 'dashboard') {
    ($('dashboardTabs').querySelector('[aria-selected="true"]') || $('navDashboard')).focus({preventScroll: true});
  }
}

function renderPrimaryNotice(primary) {
  const notice = $('primaryNotice');
  const message = primary.note || '';
  const key = message ? JSON.stringify([state.mode, primary.selected, primary.name, primary.profileKey, message]) : '';
  if (notice.dataset.key === key) return;
  notice.dataset.key = key;
  if (message) {
    const close = $('primaryNoticeClose');
    close.title = t('Close notice', 'Закрыть уведомление');
    close.setAttribute('aria-label', close.title);
    notice.hidden = false;
  } else {
    dismissPrimaryNotice();
  }
  showDialogMessage('primaryNote', message);
}

function render() {
  if (!state) return;
  applyView();
  document.documentElement.lang = state.language === 'ru' ? 'ru' : 'en';
  const primary = state.primary;
  $('tunnelTitle').textContent = primary.name || primary.selected || t('No tunnel selected', 'Туннель не выбран');
  const token = tunnelDisplayState(primary);
  const status = $('statusText');
  const label = primary.loading ? t('Loading tunnel…', 'Загрузка туннеля…') : statusText(token);
  if (status.textContent !== label) status.textContent = label;
  status.classList.toggle('status-error', token === 'error');
  const dot = $('statusDot');
  dot.className = 'dot ' + stateDotClass(token);
  const exitSummary = $('exitSummary');
  exitSummary.hidden = state.mode !== 'panel' || !state.exits.available;
  exitSummary.textContent = exitSummary.hidden ? '' : primary.exitSummary
    ? t('Current exit: ', 'Текущий выход: ') + primary.exitSummary
    : t('No active exit', 'Нет активного выхода');
  $('handshake').textContent = primary.available && state.mode === 'panel' ? handshakeText() : '';

  const connect = $('connectBtn');
  const connected = primary.state === 'connected';
  connect.classList.toggle('primary', connected);
  connect.disabled = busy() || !primary.available || (!connected && primary.state !== 'disconnected') ||
    (state.mode === 'panel' && (!state.signedIn || !primary.enabled && !connected));
  updateConnectLabel();
  if (connected) connect.setAttribute('aria-label', t('Disconnect', 'Отключить'));
  else connect.removeAttribute('aria-label');
  paintIcon($('refreshBtn'), 'refresh', t('Refresh', 'Обновить'));
  $('refreshBtn').disabled = busy();

  // Provisioning lives in the Tunnels header: it is only useful when the
  // account exists but this PC has no panel profile yet.
  const setup = $('setupBtn');
  setup.textContent = t('Set up this PC', 'Настроить этот ПК');
  setup.inert = !(state.signedIn && state.isAdmin && !state.primary.available);
  setup.disabled = busy();

  renderDashboardTabs();
  renderPrimaryNotice(primary);
  renderNav();
  renderTunnelPicker();
  renderAccount();
  renderExits();
  renderSubnets();
  renderRoutes();
  renderApps();
  renderAdvanced();
  if (view === 'devices') renderDevices();
  renderBanners();
}

let bannerKey = '';
let pollError = '';
let pollErrorDismissed = false;

function setPollError(message) {
  if (message === pollError) return;
  pollError = message;
  pollErrorDismissed = false;
  renderBanners();
}

function renderBanners() {
  const host = $('banners');
  const problems = state?.problems || [];
  const messageKey = () => JSON.stringify([
    state?.language, problems.map(p => p.message), uiError, pollErrorDismissed ? '' : pollError,
  ]);
  const key = messageKey();
  // Polling must preserve scroll, focus and dismissal until the messages change.
  if (key === bannerKey) return;
  bannerKey = key;
  clear(host);
  if (!problems.length && !uiError && (!pollError || pollErrorDismissed)) return;
  const messages = document.createElement('div');
  for (const problem of problems) {
    messages.appendChild(el('div', 'banner', problem.message));
  }
  if (uiError) {
    messages.appendChild(el('div', 'banner', uiError));
  }
  if (pollError && !pollErrorDismissed) {
    messages.appendChild(el('div', 'banner', pollError));
  }
  const close = el('button', 'icon quiet', '×');
  close.title = t('Close notice', 'Закрыть уведомление');
  close.setAttribute('aria-label', close.title);
  close.addEventListener('click', () => {
    uiError = '';
    pollErrorDismissed = !!pollError;
    bannerKey = messageKey();
    clear(host);
  });
  host.append(messages, close);
  host.scrollTop = 0;
}

function renderTunnelPicker() {
  const select = $('tunnelSelect');
  select.setAttribute('aria-label', t('Tunnel', 'Туннель'));
  const tunnels = state.tunnels || [];

  // The menu lists tunnels only. This PC's panel profile is one of them: while
  // signed in it switches to panel mode, otherwise it is a local profile.
  const options = [['', tunnels.length ? t('Choose a tunnel', 'Выберите туннель') : t('No tunnels', 'Нет туннелей')]];
  for (const tunnel of tunnels) {
    options.push([state.signedIn && tunnel.own ? 'panel' : 'local:' + tunnel.name, tunnel.name]);
  }

  const signature = JSON.stringify(options);
  if (select.dataset.options !== signature) {
    select.dataset.options = signature;
    clear(select);
    for (const [value, label] of options) {
      const option = el('option', null, label);
      option.value = value;
      option.disabled = value === '';
      select.appendChild(option);
    }
  }

  const desired = state.mode === 'panel' && state.signedIn
    ? 'panel'
    : (state.primary.selected ? 'local:' + state.primary.selected : '');
  const selected = options.find(([value]) => value === desired) || options[0];
  if (select.value !== selected[0]) select.value = selected[0];
  select.title = selected[1];
  select.disabled = !tunnels.length || busy();
}

let changingTunnel = false;

function chooseTunnel(select, value) {
  if (!value || changingTunnel || select.disabled) return;
  changingTunnel = true;
  // A focused select defers page rendering; release focus so the new
  // primary is visible straight away.
  select.blur();
  run(async () => {
    try {
      await post('/api/primary', value === 'panel' ? {source: 'panel'} : {source: 'local', name: value.slice('local:'.length)});
    } finally {
      changingTunnel = false;
      renderTunnelPicker();
    }
  });
}

$('tunnelSelect').addEventListener('change', (event) => {
  const select = event.currentTarget;
  chooseTunnel(select, select.value);
});

$('tunnelSelect').addEventListener('wheel', (event) => {
  const select = event.currentTarget;
  if (select.disabled || select.options.length < 3 || !event.deltaY ||
      Math.abs(event.deltaX) > Math.abs(event.deltaY) || event.ctrlKey || event.shiftKey ||
      event.altKey || event.metaKey) return;
  event.preventDefault();
  const next = select.options[select.selectedIndex + Math.sign(event.deltaY)];
  if (next && !next.disabled) chooseTunnel(select, next.value);
}, {passive: false});

function sectionShell(body, section, emptyText) {
  clear(body);
  if (section.error) {
    body.appendChild(el('div', 'error', section.error.message));
  }
  if (!section.available) {
    const text = state.mode === 'panel' && !state.signedIn
      ? t('Sign in with the panel account in the native interface.', 'Войдите с аккаунтом панели в нативном интерфейсе.')
      : t('Not available for this profile.', 'Недоступно для этого профиля.');
    body.appendChild(el('div', 'empty', text));
    return false;
  }
  if (!section.loaded) {
    body.appendChild(el('div', 'empty', t('Loading…', 'Загрузка…')));
    return false;
  }
  if (!section.rows || section.rows.length === 0) {
    body.appendChild(el('div', 'empty', emptyText));
  }
  return true;
}
