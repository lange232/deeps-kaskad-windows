'use strict';
function animateDeviceDetails(details) {
  if (heroTrafficReducedMotion.matches || typeof details.animate !== 'function') return;
  deviceAnimating = true;
  details.style.overflow = 'hidden';
  details.style.maxHeight = '0px';
  details.style.opacity = '0.4';
  let settled = false;
  let fallback = 0;
  const settle = () => {
    if (settled) return;
    settled = true;
    if (fallback) clearTimeout(fallback);
    details.style.overflow = '';
    details.style.maxHeight = '';
    details.style.opacity = '';
    deviceAnimating = false;
    if (deviceRenderQueued) {
      deviceRenderQueued = false;
      renderDevices();
    }
  };
  // A generous limit keeps the animation independent of the chart's final
  // height: the content may grow while the traffic data is still loading.
  const animation = details.animate(
    [{maxHeight: '0px', opacity: 0.4}, {maxHeight: '640px', opacity: 1}],
    {duration: 220, easing: 'cubic-bezier(0.2, 0.7, 0.3, 1)'});
  animation.finished.then(settle, settle);
  // A hidden or throttled window may never advance the animation; unlock the
  // list instead of freezing it.
  fallback = setTimeout(settle, 700);
}

function renderDevices() {
  // A traffic response or a poll must not replace the node mid-animation.
  if (deviceAnimating) {
    deviceRenderQueued = true;
    return;
  }
  $('devicesTitle').textContent = t('Devices', 'Устройства');
  setHint('devicesHint', t('Devices of the panel account', 'Устройства аккаунта панели'));
  const disabled = deviceActionsDisabled();
  paintIcon($('deviceAdd'), 'plus', t('Add device', 'Добавить устройство')).disabled = disabled;
  const body = $('devicesBody');
  const active = document.activeElement;
  const focusAction = active && body.contains(active) && active.dataset ? (active.dataset.action || '') : '';
  const focusId = focusAction ? (active.dataset.id || '') : '';
  // Rebuilding the rows must not move the page: focus restoration below and
  // an empty list in between can otherwise scroll the content to the top.
  const scroller = body.closest('.content');
  const scrollTop = scroller ? scroller.scrollTop : 0;
  if (pendingDeviceAnimation !== selectedDevice) pendingDeviceAnimation = 0;
  clear(body);
  if (!state?.signedIn || devicesCache?.signedIn === false) {
    selectedDevice = 0;
    showDialogMessage('devicesNote', '');
    const row = el('div', 'row');
    row.appendChild(el('span', 'row-main', t('Sign in to the panel to manage devices.', 'Войдите в панель, чтобы управлять устройствами.')));
    const signIn = el('button', 'primary small', t('Sign in', 'Войти'));
    signIn.dataset.action = 'open-signin';
    row.appendChild(signIn);
    body.appendChild(row);
    return;
  }
  if (!devicesCache) {
    showDialogMessage('devicesNote', devicesError, !!devicesError);
    body.appendChild(el('div', 'empty', devicesError ? t('Could not load devices.', 'Не удалось загрузить устройства.')
      : t('Loading devices…', 'Загрузка устройств…')));
    return;
  }
  const devices = devicesCache.devices || [];
  const title = $('devicesTitle');
  title.textContent = t('Devices', 'Устройства') + ' · ' + devices.length;
  title.title = title.textContent;
  const note = deviceTask ? t('Updating devices…', 'Обновление устройств…') : devicesError;
  showDialogMessage('devicesNote', note || '', !deviceTask && !!devicesError);
  if (!devices.some((device) => device.id === selectedDevice)) selectedDevice = 0;
  if (!devices.length) {
    body.appendChild(el('div', 'row', t('No devices yet.', 'Устройств пока нет.')));
    return;
  }
  for (const device of devices) {
    const selected = device.id === selectedDevice;
    const item = el('button', 'row device-row' + (selected ? ' selected' : ''));
    item.type = 'button';
    item.dataset.action = 'select-device';
    item.dataset.id = String(device.id);
    item.title = device.ip ? `${device.name} · ${device.ip}` : device.name;
    item.setAttribute('aria-expanded', selected ? 'true' : 'false');
    const main = el('span', 'row-main');
    main.append(el('span', 'row-name', device.name), el('span', 'row-meta device-ip', device.ip || '—'));
    if (device.own) main.appendChild(el('span', 'row-meta device-own', t('This PC', 'Этот ПК')));
    const status = deviceStatus(device);
    const badge = el('span', 'tag device-status' + (status.className === 'on' ? ' online' : ''));
    badge.append(el('span', 'dot ' + status.className), document.createTextNode(status.label));
    item.append(main, badge);
    const chevron = el('span', 'chevron');
    chevron.innerHTML = icons.chevron;
    chevron.setAttribute('aria-hidden', 'true');
    item.appendChild(chevron);
    body.appendChild(item);
    if (!selected) continue;

    // Actions live in their own row and appear for the chosen device only.
    const actions = el('div', 'row device-actions');
    const toggle = toggleButton('toggle-device', t('Device: ', 'Устройство: ') + device.name, device.enabled, {disabled});
    toggle.dataset.id = String(device.id);
    const exits = el('button', 'small', t('Internet exits…', 'Интернет-выходы…'));
    exits.dataset.action = 'device-exits';
    exits.dataset.id = String(device.id);
    exits.disabled = disabled;
    actions.appendChild(exits);
    actions.appendChild(toggle);
    const save = iconButton('export', t('Export configuration', 'Экспортировать конфигурацию'), 'small');
    save.dataset.action = 'device-export';
    save.dataset.id = String(device.id);
    save.disabled = disabled;
    actions.appendChild(save);
    if (!device.own) {
      const remove = iconButton('trash', t('Delete', 'Удалить'), 'small danger');
      remove.dataset.action = 'delete-device';
      remove.dataset.id = String(device.id);
      remove.disabled = disabled;
      actions.appendChild(remove);
    }
    // Actions and the chart share one animated block so opening a device
    // grows the row instead of jumping.
    const details = el('div', 'device-details');
    actions.dataset.deviceDetails = 'actions';
    details.appendChild(actions);
    body.appendChild(details);

    // The 24-hour chart sits under the actions, like the panel's traffic card.
    const chart = el('div', 'row device-chart');
    details.appendChild(chart);
    renderDeviceChart(chart, device.id, Math.max(320, (body.clientWidth || 720) - 24));
    if (pendingDeviceAnimation === device.id) {
      pendingDeviceAnimation = 0;
      animateDeviceDetails(details);
    }
  }
  if (focusAction) {
    const selector = '[data-action="' + focusAction + '"]' + (focusId ? '[data-id="' + focusId + '"]' : '');
    const next = body.querySelector(selector);
    if (next) {
      try {
        next.focus({preventScroll: true});
      } catch (_) {
        next.focus();
      }
    }
  }
  if (scroller && scroller.scrollTop !== scrollTop) scroller.scrollTop = scrollTop;
}

let devicesTimer = 0;
function syncDevicePolling() {
  if (document.hidden || view !== 'devices') {
    clearInterval(devicesTimer);
    devicesTimer = 0;
    cancelDeviceRefresh();
    return;
  }
  if (!devicesTimer) devicesTimer = setInterval(refreshDevices, 5000);
  refreshDevices();
}

function cancelDeviceRefresh() {
  devicesRequest = null;
}

async function refreshDevices() {
  if (document.hidden || view !== 'devices' || !state?.signedIn || devicesRequest || deviceTask) return;
  const request = {};
  devicesRequest = request;
  try {
    const data = await deviceRequest('/api/devices');
    if (devicesRequest !== request) return;
    devicesCache = data;
    devicesError = data.error || '';
  } catch (err) {
    if (devicesRequest === request) devicesError = err.message;
  } finally {
    if (devicesRequest === request) {
      devicesRequest = null;
      if (view === 'devices') renderDevices();
    }
  }
}

function resetDeviceSession() {
  cancelDeviceRefresh();
  deviceTask = devicesCache = deviceTraffic = deviceEdit = null;
  trafficLoadToken++;
  selectedDevice = 0;
  pendingDeviceAnimation = 0;
  deviceAnimating = false;
  deviceRenderQueued = false;
  devicesError = '';
  if ($('deviceExitsDialog').open) closeDeviceExits();
  if ($('deviceEditDialog').open) {
    setWorkDialogBusy($('deviceEditDialog'), false);
    closeDeviceEdit();
  }
}
