'use strict';
function renderAccount() {
  const title = t('Panel account', 'Аккаунт панели');
  $('accountTitle').textContent = title;
  paintIcon($('panelAccountButton'), 'user', title);
  const accountEmail = $('accountEmail');
  const signedInEmail = state.signedIn ? state.email || '' : '';
  accountEmail.hidden = !state.signedIn;
  accountEmail.textContent = signedInEmail || title;
  accountEmail.title = signedInEmail;
  $('accountSignedOut').hidden = state.signedIn;
  $('accountSignedOut').textContent = t('Not signed in', 'Вход не выполнен');
  $('accountSession').textContent = state.signedIn ? sessionText() : '';
  const versionNode = $('sidebarVersion');
  versionNode.textContent = state.version ? t('Version: ', 'Версия: ') + state.version : '';
  versionNode.title = versionNode.textContent;
  const panelVersion = state.panelVersion ? t('Panel: ', 'Панель: ') + state.panelVersion : '';
  const panelNode = $('sidebarPanelVersion');
  panelNode.textContent = panelVersion;
  panelNode.title = panelVersion;
  const channel = $('accountChannel');
  const route = state.signedIn ? state.panelRoute || '' : '';
  channel.hidden = !route;
  if (route) {
    const tunnel = route === 'tunnel';
    channel.className = 'account-channel' + (tunnel ? ' on' : '');
    const tip = tunnel
      ? t('Panel connection: via tunnel. Requests go to the address inside the tunnel.',
        'Связь с панелью: через туннель. Запросы идут по адресу внутри туннеля.')
      : t('Panel connection: public address. Requests go to the public panel address.',
        'Связь с панелью: публичный адрес. Запросы идут по публичному адресу панели.');
    channel.dataset.tip = tip;
    channel.setAttribute('aria-label', tip);
  }
  const sideIn = $('sideSignIn');
  sideIn.textContent = t('Sign in to the panel', 'Войти в панель');
  sideIn.hidden = state.signedIn;
  const sideOut = $('sideSignOut');
  sideOut.textContent = t('Sign out', 'Выйти');
  sideOut.hidden = !state.signedIn;
  $('signOutBtn').textContent = sideOut.textContent;
  $('signOutBtn').hidden = !state.signedIn;
  $('signInSubmit').hidden = state.signedIn;
  $('signInSubmit').textContent = t('Sign in', 'Войти');
  $('signInCancel').textContent = t('Close', 'Закрыть');
  $('signInLocal').textContent = t('Use without the panel', 'Работать без панели');
  $('accountHelp').textContent = t(
    'Sign in to the Kaskad panel to manage this PC’s profile, exits and subnets.',
    'Войдите в панель Kaskad, чтобы управлять профилем этого ПК, выходами и подсетями.');
  $('signInServerLabel').textContent = $('accountDetailsServerLabel').textContent = t('Panel address', 'Адрес панели');
  $('signInEmailLabel').textContent = $('accountDetailsEmailLabel').textContent = t('Email', 'Электронная почта');
  $('signInPasswordLabel').textContent = t('Password', 'Пароль');
  $('accountDetailsSessionLabel').textContent = t('Session', 'Сеанс');
  $('accountSignedIn').textContent = t('Signed in', 'Вход выполнен');

  const form = $('accountForm');
  const changed = form.hidden !== state.signedIn;
  form.hidden = state.signedIn;
  $('accountDetails').hidden = !state.signedIn;
  $('accountDetailsEmail').textContent = signedInEmail || '—';
  $('accountDetailsServer').textContent = state.server || '—';
  $('accountDetailsSession').textContent = state.signedIn ? sessionText() : '';
  if (!signInTouched) {
    $('signInServer').value = state.server || '';
    $('signInEmail').value = state.email || '';
  }
  if (changed) showDialogMessage('signInStatus', '');
  if (state.busy === 'signout') showDialogMessage('signInStatus', t('Signing out…', 'Выполняется выход…'));
  refreshAccountControls();
  if (changed && $('signInDialog').open && !state.signedIn) focusAccountForm();
}

function refreshAccountControls() {
  const pending = !!signInAbort;
  const server = $('signInServer'), email = $('signInEmail'), password = $('signInPassword');
  server.disabled = email.disabled = password.disabled = pending;
  $('signInSubmit').disabled = pending || busy() || !server.value.trim() || !email.value.trim() || !password.value;
  $('signInLocal').disabled = pending || busy();
  $('signOutBtn').disabled = $('sideSignOut').disabled = signOutPending || busy();
}

function focusAccountForm() {
  const field = ['signInServer', 'signInEmail', 'signInPassword'].map($).find(node => !node.value.trim());
  (field || $('signInPassword')).focus();
}

function openAccountDialog() {
  const dialog = $('signInDialog');
  if (!state || dialog.open) return;
  showDialogMessage('signInStatus', '');
  renderAccount();
  showWorkDialog(dialog);
  if (state.signedIn) $('signInCancel').focus();
  else focusAccountForm();
}

async function submitAccount(event) {
  event.preventDefault();
  if ($('signInSubmit').disabled || state.signedIn || signInAbort) return;
  const controller = new AbortController();
  const password = $('signInPassword');
  signInAbort = controller;
  refreshAccountControls();
  showDialogMessage('signInStatus', t('Signing in…', 'Выполняется вход…'));
  try {
    await post('/api/panel/signin', {server: $('signInServer').value, email: $('signInEmail').value, password: password.value},
      {signal: controller.signal});
    if (signInAbort !== controller) return;
    if (!state.signedIn) throw new Error(t('Sign-in was not confirmed.', 'Панель не подтвердила вход.'));
    signInTouched = false;
    closeSignIn();
  } catch (err) {
    if (signInAbort === controller) showDialogMessage('signInStatus', err.message, true);
  } finally {
    if (signInAbort === controller) {
      signInAbort = null;
      refreshAccountControls();
      if ($('signInDialog').open) password.focus({preventScroll: true});
    }
  }
}

async function signOutAccount() {
  if (!state.signedIn || busy() || signOutPending) return;
  signOutPending = true;
  refreshAccountControls();
  showDialogMessage('signInStatus', t('Signing out…', 'Выполняется выход…'));
  try {
    await post('/api/panel/signout');
    if (state.busy !== 'signout') showDialogMessage('signInStatus', '');
  } catch (err) {
    if (!$('signInDialog').open) throw err;
    showDialogMessage('signInStatus', err.message, true);
  } finally {
    signOutPending = false;
    refreshAccountControls();
  }
}

function showWorkDialog(dialog) {
  const close = dialog.querySelector('.dialog-close');
  close.title = t('Close', 'Закрыть');
  close.setAttribute('aria-label', close.title);
  dialog.showModal();
}

function setWorkDialogBusy(dialog, pending) {
  dialog.toggleAttribute('data-working', pending);
  dialog.querySelector('.dialog-body').inert = pending;
  for (const button of dialog.querySelectorAll('.dialog-close, .dialog-foot > button')) button.disabled = pending;
}

function showDialogMessage(id, message, failed = false) {
  const status = $(id);
  status.classList.toggle('failed', failed);
  if (status.textContent !== message) {
    status.textContent = message;
    status.scrollTop = 0;
  }
  status.tabIndex = status.scrollHeight > status.clientHeight ? 0 : -1;
}
