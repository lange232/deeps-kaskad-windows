'use strict';
function startLog() {
  stopLog();
  logLines = [];
  logCursor = 'all';
  $('logView').textContent = t('Waiting for log lines…', 'Ожидание строк журнала…');
  resumeLog();
}

// Keep the cursor and the current selection when returning from the tray.
function resumeLog() {
  if (document.hidden || logTimer) return;
  pollLog();
  logTimer = setInterval(pollLog, 1000);
}

function stopLog() {
  if (logTimer) {
    clearInterval(logTimer);
    logTimer = 0;
  }
  logRequest = null;
}

async function pollLog() {
  if (logRequest || document.hidden) return;
  const request = {};
  logRequest = request;
  try {
    const response = await fetch('/api/log?cursor=' + encodeURIComponent(logCursor),
      {cache: 'no-store'});
    if (!response.ok) return;
    const batch = await response.json();
    if (logRequest !== request) return;
    logCursor = String(batch.cursor);
    const lines = batch.lines || [];
    if (!lines.length) return;
    const node = $('logView');
    const atBottom = node.scrollTop + node.clientHeight >= node.scrollHeight - 24;
    // Rebuilding the text wipes the selection, which would make copying a
    // fragment nearly impossible while lines keep arriving.
    const selected = logLines.length ? logSelectionOffsets(node) : null;
    for (const line of lines) logLines.push(line.time + '  ' + line.text);
    const trimmed = logLines.splice(0, Math.max(0, logLines.length - 800));
    const removed = selected ? trimmed.reduce((length, line) => length + line.length + 1, 0) : 0;
    node.textContent = logLines.join('\n');
    restoreLogSelection(node, selected, removed);
    if (atBottom) node.scrollTop = node.scrollHeight;
  } catch (_) {
    // The next poll retries; the dashboard state already reports a dead panel.
  } finally {
    if (logRequest === request) logRequest = null;
  }
}

function logSelectionOffsets(node) {
  try {
    const selection = window.getSelection();
    if (!selection || !selection.rangeCount || selection.isCollapsed) return null;
    const range = selection.getRangeAt(0);
    if (!node.contains(range.startContainer) || !node.contains(range.endContainer)) return null;
    const before = range.cloneRange();
    before.selectNodeContents(node);
    before.setEnd(range.startContainer, range.startOffset);
    const after = range.cloneRange();
    after.selectNodeContents(node);
    after.setEnd(range.endContainer, range.endOffset);
    return {
      start: before.toString().length,
      end: after.toString().length,
      backward: selection.anchorNode !== range.startContainer || selection.anchorOffset !== range.startOffset,
    };
  } catch (_) {
    return null;
  }
}

function restoreLogSelection(node, offsets, removed) {
  if (!offsets || !node.firstChild) return;
  const selection = window.getSelection();
  if (offsets.end <= removed) {
    selection.removeAllRanges();
    return;
  }
  const start = Math.max(0, offsets.start - removed);
  const end = offsets.end - removed;
  selection.setBaseAndExtent(node.firstChild, offsets.backward ? end : start,
    node.firstChild, offsets.backward ? start : end);
}

function driverCertificateValue(token) {
  switch (token) {
    case 'installed': return t('Installed', 'Установлен');
    case 'partial': return t('Partially installed', 'Установлен частично');
    case 'missing': return t('Not installed', 'Не установлен');
    default: return t('Unknown', 'Неизвестно');
  }
}

function driverModeValue(token) {
  switch (token) {
    case 'willDisable': return t('Will turn off after restart', 'Выключится после перезагрузки');
    case 'willEnable': return t('Will turn on after restart', 'Включится после перезагрузки');
    case 'active': return t('On', 'Включён');
    case 'off': return t('Off', 'Выключен');
    default: return t('Unknown', 'Неизвестно');
  }
}

function detailRow(list, label, value, id) {
  list.appendChild(el('dt', null, label));
  const cell = el('dd', null, value || '—');
  if (id) cell.id = id;
  list.appendChild(cell);
}

function trafficUnavailable() {
  return t('Traffic counters unavailable', 'Счётчики трафика недоступны');
}

function detailTrafficText(tunnel) {
  return tunnel.traffic || (tunnel.state === 'connected' ? trafficUnavailable() : '—');
}

function renderAdvanced() {
  if (!state) return;
  const advanced = state.advanced || {};
  const current0 = advanced.details;
  const signature = JSON.stringify([
    state.language, state.busy, state.isAdmin, state.primary.loading,
    advanced.notice, advanced.driver,
    current0 ? {
      name: current0.name, state: current0.state, failed: current0.failed, own: current0.own, primary: current0.primary,
      endpoint: current0.endpoint, addresses: current0.addresses, dns: current0.dns,
      allowedIps: current0.allowedIps, canConnect: current0.canConnect,
      canDelete: current0.canDelete,
    } : null,
  ]);
  if (signature === advancedSignature) {
    const handshake = $('detailHandshake');
    if (handshake && current0) handshake.textContent = current0.handshake || '—';
    const traffic = $('detailTraffic');
    if (traffic && current0) traffic.textContent = detailTrafficText(current0);
    return;
  }
  advancedSignature = signature;
  $('tabTunnels').textContent = t('Tunnels', 'Туннели');
  $('tabLog').textContent = t('Log', 'Журнал');
  $('tabDriver').textContent = t('Test driver', 'Тестовый драйвер');
  $('advLogTitle').textContent = t('Log', 'Журнал');
  paintIcon($('logCopy'), 'copy', t('Copy', 'Копировать'));
  paintIcon($('logSave'), 'save', t('Save…', 'Сохранить…'));
  $('advTunnelsTitle').textContent = t('Tunnels', 'Туннели');
  setHint('advTunnelsHint', t('All local profiles.', 'Все локальные профили.'));
  paintIcon($('advAdd'), 'plus', t('Add empty tunnel', 'Добавить пустой туннель'));
  $('advAdd').disabled = !state.isAdmin || busy();
  paintIcon($('advImport'), 'import', t('Import…', 'Импорт…'));
  $('advImport').disabled = !state.isAdmin || busy();
  paintIcon($('advLink'), 'link', t('Import vpn:// link', 'Импорт ссылки vpn://'));
  $('advLink').disabled = !state.isAdmin || busy();
  paintIcon($('advExport'), 'export', t('Export…', 'Экспорт…'));
  $('advExport').disabled = !state.isAdmin || busy() || !(state.tunnels || []).length;

  const notice = $('advancedNotice');
  const message = advanced.notice?.message || '';
  notice.classList.toggle('warning', !!message && advanced.notice.kind === 'warning');
  notice.classList.toggle('info', !!message && advanced.notice.kind !== 'warning');
  if (notice.textContent !== message) {
    notice.textContent = message;
    notice.scrollTop = 0;
  }
  notice.tabIndex = notice.scrollHeight > notice.clientHeight ? 0 : -1;

  const details = $('advTunnelDetails');
  clear(details);
  const current = advanced.details;
  if (!current) {
    const text = state.primary.loading ? t('Loading tunnel…', 'Загрузка туннеля…')
      : t('No primary tunnel.', 'Основной туннель не выбран.');
    details.appendChild(el('div', 'empty', text));
  } else {
    const token = tunnelDisplayState(current);
    const header = el('div', 'status');
    header.appendChild(el('span', 'dot ' + stateDotClass(token)));
    header.appendChild(el('span', 'status-main', current.name));
    details.appendChild(header);
    details.appendChild(el('div', 'row-meta' + (token === 'error' ? ' status-error' : ''), statusText(token)));

    const grid = el('dl', 'detail-grid');
    grid.style.marginTop = '12px';
    detailRow(grid, t('Endpoint', 'Endpoint'), current.endpoint);
    detailRow(grid, t('Addresses', 'Адреса'), (current.addresses || []).join(', '));
    detailRow(grid, 'DNS', (current.dns || []).join(', '));
    detailRow(grid, t('Allowed', 'Разрешено'), (current.allowedIps || []).join(', '));
    detailRow(grid, t('Handshake', 'Обмен'), current.handshake, 'detailHandshake');
    detailRow(grid, t('Traffic', 'Трафик'), detailTrafficText(current), 'detailTraffic');
    details.appendChild(grid);

    const actions = el('div', 'detail-actions');
    const running = current.state === 'connected';
    const changing = current.state === 'connecting' || current.state === 'disconnecting';
    const label = changing ? statusText(current.state) : running ? t('Disconnect', 'Отключить') : t('Connect', 'Подключить');
    const connect = el('button', running ? 'primary small' : 'small', label);
    connect.dataset.action = 'advanced-connect';
    connect.dataset.name = current.name;
    connect.dataset.start = running ? '0' : '1';
    connect.disabled = busy() || !current.canConnect;
    actions.appendChild(connect);
    if (current.canEdit) {
      const edit = iconButton('pencil', t('Edit', 'Изменить'), 'small');
      edit.dataset.action = 'edit-tunnel';
      edit.dataset.name = current.name;
      edit.disabled = busy();
      actions.appendChild(edit);
    }
    if (current.canDelete) {
      const remove = iconButton('trash', t('Delete', 'Удалить'), 'small danger');
      remove.dataset.action = 'advanced-delete';
      remove.disabled = busy();
      actions.appendChild(remove);
    }
    details.appendChild(actions);
  }

  const driver = $('advDriverBody');
  $('advDriverTitle').textContent = t('Test driver', 'Тестовый драйвер');
  clear(driver);
  const status = advanced.driver || {};
  driver.appendChild(el('div', 'row-name', t('Test driver', 'Тестовый драйвер')));
  driver.appendChild(el('div', 'row-meta', t('Only the retired prototype driver needed this. Use Undo setup to restore Windows.', 'Это требовалось только прежнему опытному драйверу. Нажмите «Отменить настройку», чтобы вернуть Windows в исходное состояние.')));
  // Statuses wrap in the grid; single-line rows would cut long translations.
  const driverGrid = el('dl', 'detail-grid');
  driverGrid.style.marginTop = '10px';
  detailRow(driverGrid, t('Certificate', 'Сертификат'), driverCertificateValue(status.certificate));
  detailRow(driverGrid, t('Test mode', 'Тестовый режим'), driverModeValue(status.testMode));
  if (status.secureBoot) detailRow(driverGrid, 'Secure Boot', t('Enabled', 'Включён'));
  driver.appendChild(driverGrid);
  if (status.notice) {
    driver.appendChild(el('div', 'note', status.notice));
  }
  const driverActions = el('div', 'detail-actions');
  const rollback = el('button', 'small', t('Undo setup', 'Отменить настройку'));
  rollback.dataset.action = 'advanced-driver-rollback';
  rollback.disabled = busy() || !status.canRollback;
  driverActions.appendChild(rollback);
  driver.appendChild(driverActions);
}
