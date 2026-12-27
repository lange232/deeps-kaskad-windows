'use strict';
async function deviceRequest(path, body, signal) {
  const response = await fetch(path, body ? {
    method: 'POST',
    headers: {'Content-Type': 'application/json'},
    body: JSON.stringify(body),
    signal,
  } : {cache: 'no-store', signal});
  if (!response.ok) throw new Error((await response.text()).trim() || 'HTTP ' + response.status);
  return response.json();
}

function deviceActionsDisabled() {
  return !state?.signedIn || devicesCache?.signedIn === false || !!deviceTask || busy();
}

async function deviceCommand(path, body) {
  if (deviceActionsDisabled()) return null;
  const focus = $('devicesView').contains(document.activeElement) ? captureFocus() : null;
  const task = {};
  deviceTask = task;
  cancelDeviceRefresh();
  devicesError = '';
  renderDevices();
  try {
    const data = await deviceRequest(path, body);
    if (deviceTask !== task) return null;
    devicesCache = data;
    devicesError = data.error || '';
    return data;
  } catch (err) {
    if (deviceTask !== task) return null;
    devicesError = err.message;
    return {error: devicesError};
  } finally {
    if (deviceTask === task) {
      deviceTask = null;
      renderDevices();
      if (view === 'devices' && document.activeElement === document.body) restoreFocus(focus);
    }
  }
}

async function openDeviceExits(id) {
  if ($('deviceExitsDialog').open || deviceActionsDisabled()) return;
  const device = devicesCache?.devices?.find(device => device.id === id);
  if (!device) return;
  const draft = {id, name: device.name, rows: [], original: [], loading: true, saving: false, error: ''};
  draft.request = new AbortController();
  deviceExitEditor = draft;
  renderDeviceExits();
  showWorkDialog($('deviceExitsDialog'));
  try {
    draft.rows = await deviceRequest('/api/devices/exits', {id}, draft.request.signal);
    draft.original = draft.rows.map(row => row.id);
  } catch (err) {
    draft.error = err.message;
  } finally {
    draft.loading = false;
    if (deviceExitEditor === draft && $('deviceExitsDialog').open) renderDeviceExits();
  }
}

function renderDeviceExits() {
  const draft = deviceExitEditor;
  const title = $('deviceExitsTitle');
  title.textContent = t('Internet exits', 'Интернет-выходы') + ' — ' + draft.name;
  title.title = title.textContent;
  const close = t('Close', 'Закрыть');
  $('deviceExitsCancel').textContent = close;
  $('deviceExitsClose').disabled = $('deviceExitsCancel').disabled = draft.saving;
  const applyButton = $('deviceExitsApply');
  applyButton.textContent = t('Apply', 'Применить');
  applyButton.disabled = draft.loading || draft.saving || draft.rows.every((row, index) => row.id === draft.original[index]);

  const message = draft.loading ? t('Loading exits…', 'Загрузка выходов…')
    : draft.saving ? t('Saving order…', 'Сохранение порядка…')
    : draft.error || (draft.rows.length ? t('Earlier exits have higher priority.', 'Выходы в начале списка имеют более высокий приоритет.')
      : t('No exits are available for this device.', 'Для этого устройства нет доступных выходов.'));
  showDialogMessage('deviceExitsMessage', message, !!draft.error && !draft.saving);

  const list = $('deviceExitsList');
  const scroll = list.scrollTop;
  const focus = list.contains(document.activeElement) ? document.activeElement.dataset : null;
  clear(list);
  for (const [index, row] of draft.rows.entries()) {
    const item = el('div', 'row');
    const main = el('div', 'row-main');
    main.append(el('div', 'row-name', row.name || '—'), el('div', 'row-meta', exitMeta(row)));
    item.appendChild(main);
    const actions = el('div', 'row-actions');
    for (const [delta, symbol, label] of [[-1, '↑', t('Move up', 'Выше')], [1, '↓', t('Move down', 'Ниже')]]) {
      const button = el('button', 'small', symbol);
      Object.assign(button.dataset, {action: 'move-device-exit', id: String(row.id), delta: String(delta)});
      button.title = label;
      button.setAttribute('aria-label', label + ': ' + row.name);
      button.disabled = draft.saving || index + delta < 0 || index + delta >= draft.rows.length;
      actions.appendChild(button);
    }
    item.appendChild(actions);
    list.appendChild(item);
  }
  list.scrollTop = scroll;
  if (focus?.id) {
    const buttons = [...list.querySelectorAll('button:not(:disabled)')].filter(button => button.dataset.id === focus.id);
    (buttons.find(button => button.dataset.delta === focus.delta) || buttons[0])?.focus({preventScroll: true});
  }
}

function moveDeviceExit(id, delta) {
  const draft = deviceExitEditor;
  if (!draft || draft.saving) return;
  const index = draft.rows.findIndex(row => row.id === id);
  const to = index + delta;
  if (index < 0 || to < 0 || to >= draft.rows.length) return;
  [draft.rows[index], draft.rows[to]] = [draft.rows[to], draft.rows[index]];
  renderDeviceExits();
}

function closeDeviceExits() {
  const id = deviceExitEditor?.id;
  deviceExitEditor?.request.abort();
  deviceExitEditor = null;
  $('deviceExitsDialog').close();
  $('deviceExitsList').replaceChildren();
  if (id) $('devicesBody').querySelector(`[data-action="device-exits"][data-id="${id}"]`)?.focus({preventScroll: true});
}

async function applyDeviceExitOrder() {
  const draft = deviceExitEditor;
  if (!draft || $('deviceExitsApply').disabled) return;
  draft.saving = true;
  renderDeviceExits();
  try {
    await post('/api/devices/exits/order', {
      id: draft.id, original: draft.original, order: draft.rows.map(row => row.id),
    });
    if (deviceExitEditor === draft) closeDeviceExits();
  } catch (err) {
    draft.error = err.message;
  } finally {
    draft.saving = false;
    if (deviceExitEditor === draft && $('deviceExitsDialog').open) renderDeviceExits();
  }
}

function openDeviceEdit(id = 0) {
  const dialog = $('deviceEditDialog');
  if (dialog.open || deviceActionsDisabled()) return;
  const device = id ? devicesCache?.devices?.find(row => row.id === id) : null;
  if (id && (!device || device.own)) return;
  deviceEdit = {id};
  $('deviceEditTitle').textContent = id ? t('Delete device', 'Удалить устройство') : t('Add device', 'Добавить устройство');
  $('deviceNameLabel').textContent = t('Device name', 'Имя устройства');
  $('deviceNameField').hidden = !!id;
  $('deviceName').value = id ? '' : 'windows';
  const description = $('deviceEditDescription');
  description.hidden = !id;
  description.textContent = device
    ? t(`Delete “${device.name}” and its keys?`, `Удалить устройство «${device.name}» и его ключи?`) : '';
  $('deviceEditCancel').textContent = t('Cancel', 'Отмена');
  const submit = $('deviceEditSubmit');
  submit.className = id ? 'danger' : 'primary';
  submit.textContent = id ? t('Delete', 'Удалить') : t('Add', 'Добавить');
  submit.disabled = false;
  showDialogMessage('deviceEditStatus', '');
  showWorkDialog(dialog);
  if (id) $('deviceEditCancel').focus();
  else {
    $('deviceName').focus();
    $('deviceName').select();
  }
}

function closeDeviceEdit() {
  const dialog = $('deviceEditDialog');
  if (!dialog.open || dialog.hasAttribute('data-working')) return;
  dialog.close();
  if (view === 'devices' && document.activeElement === document.body) {
    const id = deviceEdit?.id;
    const remove = id ? $('devicesBody').querySelector(`[data-action="delete-device"][data-id="${id}"]`) : null;
    (remove || $('deviceAdd')).focus({preventScroll: true});
  }
}

async function submitDeviceEdit(event) {
  event.preventDefault();
  const dialog = $('deviceEditDialog');
  const draft = deviceEdit;
  if (!draft || !dialog.open || dialog.hasAttribute('data-working') || deviceActionsDisabled()) return;
  const name = $('deviceName').value.trim();
  if (!draft.id && !name) return;
  setWorkDialogBusy(dialog, true);
  showDialogMessage('deviceEditStatus', draft.id ? t('Deleting device…', 'Удаление устройства…') : t('Adding device…', 'Добавление устройства…'));
  const result = await (draft.id ? deviceCommand('/api/devices/delete', {id: draft.id}) : deviceCommand('/api/devices/add', {name}));
  if (deviceEdit !== draft) return;
  setWorkDialogBusy(dialog, false);
  if (result?.error && !result.changed) {
    showDialogMessage('deviceEditStatus', result.error, true);
    $('deviceEditSubmit').focus({preventScroll: true});
  } else {
    closeDeviceEdit();
  }
}

function deviceStatus(device) {
  if (!device.enabled) {
    return {className: 'off', label: t('Disabled', 'Отключено')};
  }
  const handshake = Number(device.handshake || 0);
  const online = handshake > 0 && (Date.now() / 1000 - handshake) < 180;
  return online
    ? {className: 'on', label: t('Online', 'В сети')}
    : {className: 'off', label: t('Offline', 'Не в сети')};
}
