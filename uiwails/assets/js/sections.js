'use strict';
function renderListApply(id, canApply) {
  const button = paintIcon($(id), 'check', t('Apply', 'Применить'));
  button.disabled = !canApply || busy();
  button.classList.toggle('primary', !button.disabled);
}

function renderExits() {
  clearExitDrag();
  $('exitsTitle').textContent = t('Internet exits', 'Интернет-выходы');
  setHint('exitsHint', t('Drag a row or use ↑ · Pin selects',
    'Перетащите строку или ↑ · «Закрепить» — выбор'));
  renderListApply('exitsApply', state.exits.canApply);
  const body = exitsBody;
  if (!sectionShell(body, state.exits, t('No exits are available.', 'Выходы недоступны.'))) return;
  state.exits.rows.forEach((row, index) => {
    const item = el('div', 'row');
    const main = el('div', 'row-main');
    const nameLine = el('div', 'row-name');
    nameLine.appendChild(el('span', 'dot ' + (row.status === 'alive' ? 'on' : row.status === 'degraded' ? 'warn' : row.status === 'down' ? 'down' : '')));
    nameLine.appendChild(document.createTextNode(' ' + (row.name || '—')));
    main.appendChild(nameLine);
    main.appendChild(el('div', 'row-meta', exitMeta(row)));
    item.appendChild(main);
    const actions = el('div', 'row-actions');
    const up = el('button', 'small row-action', '↑');
    up.dataset.action = 'move-exit';
    up.dataset.id = String(row.id);
    up.dataset.delta = '-1';
    up.title = t('Move up', 'Выше');
    up.setAttribute('aria-label', t('Move up', 'Выше'));
    up.disabled = busy() || !state.exits.editable || index === 0;
    actions.appendChild(up);
    const pin = iconButton('pin', row.pin === 'pinned' || row.pin === 'willPin' ? t('Unpin', 'Открепить') : t('Pin', 'Закрепить'), 'small pin row-action' + (row.pin === 'pinned' || row.pin === 'willPin' ? ' on' : ''));
    pin.dataset.action = 'pin-exit';
    pin.dataset.id = String(row.id);
    pin.disabled = busy() || !state.exits.editable;
    actions.appendChild(pin);
    item.appendChild(actions);

    // Keep this inside the WebView; composition hosting may not deliver HTML drag events.
    item.classList.toggle('exit-draggable', !busy() && state.exits.editable);
    item.dataset.exitId = String(row.id);
    body.appendChild(item);
  });
}

function renderSubnets() {
  $('subnetsTitle').textContent = t('Subnets', 'Подсети');
  setHint('subnetsHint', t('Apply saves subnets and updates local VPN routes.', '«Применить» сохраняет подсети и обновляет локальные маршруты VPN.'));
  renderListApply('subnetsApply', state.subnets.canApply);
  const body = $('subnetsBody');
  if (!sectionShell(body, state.subnets, t('No subnets are granted.', 'Подсети не выданы.'))) return;
  for (const row of state.subnets.rows) {
    const item = el('div', 'row');
    const main = el('div', 'row-main');
    main.appendChild(el('div', 'row-name', row.name));
    main.appendChild(el('div', 'row-meta', row.routes));
    item.appendChild(main);
    const toggle = toggleButton('toggle-subnet', row.name || row.routes || t('Subnet', 'Подсеть'), row.enabled, {
      disabled: busy() || !state.subnets.editable,
      pending: row.changed,
    });
    toggle.dataset.id = String(row.id);
    item.appendChild(toggle);
    body.appendChild(item);
  }
}

function renderRoutes() {
  $('routesTitle').textContent = t('Routes through VPN', 'Маршруты через VPN');
  setHint('routesHint', t('Changes take effect after Apply.', 'Изменения вступят в силу после «Применить».'));
  paintIcon($('routesEdit'), 'pencil', t('Edit…', 'Изменить…'));
  $('routesEdit').disabled = !state.routes.editable || busy();
  renderListApply('routesApply', state.routes.canApply);
  const body = $('routesBody');
  if (!sectionShell(body, state.routes, t('No routes are configured.', 'Маршруты не настроены.'))) return;
  for (const row of state.routes.rows) {
    const item = el('div', 'row');
    if (row.kind === 'preset') {
      const image = document.createElement('img');
      image.className = 'route-icon';
      image.alt = '';
      image.src = '/api/routes/icon?id=' + encodeURIComponent(row.presetId);
      image.onerror = () => { image.style.visibility = 'hidden'; };
      item.appendChild(image);
    }
    const main = el('div', 'row-main');
    const name = routeName(row);
    main.appendChild(el('div', 'row-name', name));
    main.appendChild(el('div', 'row-meta', routeMeta(row)));
    item.appendChild(main);
    if (row.shareApps) item.appendChild(el('span', 'tag blue', t('All apps', 'Все приложения')));
    if (row.unavailable) item.appendChild(el('span', 'tag warn', t('Unavailable', 'Недоступен')));
    const action = row.kind === 'full' ? 'toggle-split' : row.kind === 'preset' ? 'toggle-preset' : 'toggle-custom';
    const toggle = toggleButton(action, name, row.enabled, {disabled: busy() || !state.routes.editable});
    if (row.kind === 'preset') toggle.dataset.id = row.presetId;
    if (row.kind === 'custom') toggle.dataset.index = String(row.index);
    item.appendChild(toggle);
    body.appendChild(item);
  }
}

function routeName(row) {
  if (row.kind === 'full') return t('Full tunnel', 'Полный туннель');
  return row.name || '—';
}

function routeMeta(row) {
  if (row.kind === 'full') return t('Send all traffic through the VPN', 'Весь трафик через VPN');
  if (row.kind === 'custom') return (row.cidrs || []).join(', ');
  return prefixCount(row.prefixCount || 0);
}

function prefixCount(n) {
  if (state && state.language === 'ru') {
    const mod10 = n % 10, mod100 = n % 100;
    if (mod10 === 1 && mod100 !== 11) return n + ' префикс';
    if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return n + ' префикса';
    return n + ' префиксов';
  }
  return n === 1 ? '1 prefix' : n + ' prefixes';
}

function appIcon(path, size) {
  const img = document.createElement('img');
  img.className = 'app-icon';
  img.width = size;
  img.height = size;
  img.alt = '';
  img.src = '/api/apps/icon?size=' + size + '&path=' + encodeURIComponent(path);
  img.addEventListener('error', () => { img.style.visibility = 'hidden'; });
  return img;
}

function renderApps() {
  closeAppRowMenu();
  clearAppDrag();
  $('appsTitle').textContent = t('Applications', 'Приложения');
  setHint('appsHint', state.apps.canApplyLive
    ? (state.apps.vpnOnly
      ? t('Apply updates the list without reconnecting. Child processes of selected apps may connect directly, and open connections may drop. Drag rows to reorder.',
          '«Применить» обновит список без переподключения. Дочерние процессы выбранных приложений могут выйти в интернет напрямую, а открытые соединения — оборваться. Строки можно перетаскивать для смены порядка.')
      : t('Apply updates the list without reconnecting. Open connections of changed applications may drop. Drag rows to reorder.',
          '«Применить» обновит список без переподключения. Открытые соединения изменённых приложений могут оборваться. Строки можно перетаскивать для смены порядка.'))
    : t('Changes take effect at the next connection. Drag rows to reorder.', 'Изменения вступят в силу при следующем подключении. Строки можно перетаскивать для смены порядка.'));
  paintIcon($('appsGroupAdd'), 'folderPlus', t('Add group…', 'Добавить группу…'));
  $('appsGroupAdd').disabled = busy() || !state.apps.editable;
  paintIcon($('appsAdd'), 'plus', t('Add apps…', 'Добавить приложения…'));
  $('appsAdd').disabled = !state.apps.canAdd || busy();
  renderListApply('appsApply', state.apps.canApply);
  const body = $('appsBody');
  const active = document.activeElement;
  const inBody = !!(active && body.contains(active) && active.dataset && active.dataset.action);
  const focusAction = inBody ? active.dataset.action : '';
  const focusKey = inBody ? (active.dataset.path || active.dataset.name || '') : '';
  // Rebuilding the rows must not move the page: focus restoration below and
  // an empty list in between can otherwise scroll the content to the top.
  const scrollTop = contentScroller ? contentScroller.scrollTop : 0;
  clear(body);
  if (state.apps.error) body.appendChild(el('div', 'error', state.apps.error.message));

  const controls = el('div', 'row');
  const routing = el('div', 'row-main');
  const routingLabel = t('Enable app routing', 'Маршрутизация приложений');
  routing.appendChild(el('div', 'row-name', routingLabel));
  controls.appendChild(routing);
  controls.appendChild(toggleButton('toggle-app-routing', routingLabel, state.apps.routingEnabled, {
    disabled: busy() || !state.apps.editable,
  }));
  body.appendChild(controls);

  const mode = el('div', 'row');
  const modeMain = el('div', 'row-main');
  const modeLabel = t('Selected apps only', 'Только выбранные приложения');
  modeMain.appendChild(el('div', 'row-name', modeLabel));
  if (!state.apps.vpnOnlyAvailable && !state.apps.vpnOnly) {
    modeMain.appendChild(el('div', 'row-meta', t('The experimental driver is not available.', 'Экспериментальный драйвер недоступен.')));
  }
  mode.appendChild(modeMain);
  mode.appendChild(toggleButton('toggle-app-mode', modeLabel, state.apps.vpnOnly, {
    disabled: busy() || !state.apps.editable || (!state.apps.vpnOnlyAvailable && !state.apps.vpnOnly),
  }));
  body.appendChild(mode);

  if (!state.apps.loaded) return;
  const groups = state.apps.groups || [];
  const rows = state.apps.rows || [];
  if (rows.length === 0 && groups.length === 0) {
    body.appendChild(el('div', 'empty', t('No applications are selected.', 'Приложения не выбраны.')));
    return;
  }
  const members = new Map(groups.map((group) => [group.name, []]));
  const loose = [];
  for (const row of rows) {
    if (row.group && members.has(row.group)) members.get(row.group).push(row);
    else loose.push(row);
  }
  for (const [index, group] of groups.entries()) {
    const list = members.get(group.name);
    const membersID = list.length && expandedGroups.has(group.name) ? 'appGroupMembers-' + index : '';
    body.appendChild(renderAppGroup(group, list, membersID));
    if (membersID) {
      const wrap = el('div', 'group-members');
      wrap.id = membersID;
      for (const row of list) appendAppRow(wrap, row);
      body.appendChild(wrap);
    }
  }
  for (const row of loose) appendAppRow(body, row);
  if (focusAction) {
    const next = [...body.querySelectorAll('[data-action="' + focusAction + '"]')]
      .find((button) => (button.dataset.path || button.dataset.name || '') === focusKey);
    if (next) {
      try {
        next.focus({preventScroll: true});
      } catch (_) {
        next.focus();
      }
    }
  }
  if (contentScroller && contentScroller.scrollTop !== scrollTop) contentScroller.scrollTop = scrollTop;
}

// renderAppGroup draws the master row of one group: its name, the number of
// member applications and one switch for all of them. The chevron expands the
// members; groups start collapsed.
function renderAppGroup(group, members, membersID) {
  const item = el('div', 'row group-row');
  const expandLabel = membersID ? t('Collapse group: ', 'Свернуть группу: ') : t('Expand group: ', 'Развернуть группу: ');
  const chevron = iconButton('chevron', expandLabel + group.name, 'small group-chevron');
  chevron.dataset.action = 'toggle-group-expand';
  chevron.dataset.name = group.name;
  chevron.disabled = members.length === 0;
  chevron.setAttribute('aria-expanded', String(!!membersID));
  if (membersID) chevron.setAttribute('aria-controls', membersID);
  item.appendChild(chevron);

  const main = el('div', 'row-main');
  if (members.length > 0) {
    main.dataset.action = 'toggle-group-expand';
    main.dataset.name = group.name;
  }
  const name = el('div', 'row-name');
  const groupName = el('span', 'group-name', group.name);
  groupName.title = group.name;
  name.appendChild(groupName);
  name.appendChild(el('span', 'group-count', String(members.length)));
  main.appendChild(name);
  const on = members.filter((row) => row.enabled).length;
  main.appendChild(el('div', 'row-meta', members.length === 0
    ? t('No applications', 'Нет приложений')
    : t(`${on} of ${members.length} on`, `${on} из ${members.length} вкл.`)));
  item.appendChild(main);

  const actions = el('div', 'row-actions');
  const allOn = members.length > 0 && on === members.length;
  const value = on > 0 && !allOn ? 'mixed' : allOn;
  const status = el('span', 'group-state', toggleStateText(value));
  status.classList.toggle('on', allOn);
  status.classList.toggle('mixed', value === 'mixed');
  status.setAttribute('aria-hidden', 'true');
  const toggle = toggleButton('toggle-group', t('App group: ', 'Группа приложений: ') + group.name, value, {
    disabled: busy() || !state.apps.editable || members.length === 0,
    group: true,
    pending: members.some(row => row.changed),
  });
  toggle.dataset.name = group.name;
  toggle.dataset.enabled = allOn ? '0' : '1';
  actions.append(status, appRowMenuButton(group.name, {name: group.name}), toggle);
  item.appendChild(actions);
  return item;
}

// appendAppRow draws one selected application inside a group or the list of
// ungrouped applications. Rows are draggable within their own container:
// the loose list or one expanded group.
function appendAppRow(container, row) {
  const item = el('div', 'row');
  item.dataset.appPath = row.path;
  item.dataset.appGroup = row.group || '';
  item.appendChild(appIcon(row.path, 24));
  const main = el('div', 'row-main');
  main.appendChild(el('div', 'row-name', row.name));
  main.appendChild(el('div', 'row-meta', row.path));
  item.appendChild(main);
  const actions = el('div', 'row-actions');
  const toggle = toggleButton('toggle-app', row.name, row.enabled, {
    disabled: busy() || !state.apps.editable,
    pending: row.changed,
  });
  toggle.dataset.path = row.path;
  toggle.dataset.enabled = row.enabled ? '0' : '1';
  actions.append(appRowMenuButton(row.name, {path: row.path}), toggle);
  item.appendChild(actions);
  // Keep this inside the WebView; composition hosting may not deliver HTML drag events.
  item.classList.toggle('app-draggable', !busy() && state.apps.editable);
  container.appendChild(item);
}

const appRowMenu = $('appRowMenu');
const appMenuItems = [$('appRowEdit'), $('appRowRemove')];
let appMenuTrigger = null;

function appRowMenuButton(name, target) {
  const button = iconButton('more', t('Actions: ', 'Действия: ') + name, 'quiet row-action');
  Object.assign(button.dataset, target, {action: 'open-app-menu'});
  button.disabled = busy() || !state.apps.editable;
  button.setAttribute('aria-haspopup', 'menu');
  button.setAttribute('aria-controls', appRowMenu.id);
  button.setAttribute('aria-expanded', 'false');
  button.setAttribute('popovertarget', appRowMenu.id);
  return button;
}

function openAppRowMenu(trigger, last = false) {
  if (appMenuTrigger === trigger && appRowMenu.matches(':popover-open')) {
    closeAppRowMenu(true);
    return;
  }
  closeAppRowMenu();
  appRowMenu.setAttribute('aria-label', trigger.getAttribute('aria-label'));
  const isApp = !!trigger.dataset.path;
  const [edit, remove] = appMenuItems;
  edit.textContent = t('Edit', 'Изменить');
  remove.textContent = t('Remove', 'Удалить');
  edit.dataset.action = isApp ? 'edit-app' : 'edit-group';
  remove.dataset.action = isApp ? 'remove-app' : 'delete-group';
  for (const item of appMenuItems) {
    item.dataset.path = trigger.dataset.path || '';
    item.dataset.name = trigger.dataset.name || '';
  }

  appRowMenu.showPopover({source: trigger});
  appMenuTrigger = trigger;
  trigger.setAttribute('aria-expanded', 'true');
  const anchor = trigger.getBoundingClientRect();
  const {width, height} = appRowMenu.getBoundingClientRect();
  const top = anchor.bottom + height + 12 <= window.innerHeight ? anchor.bottom + 4 : anchor.top - height - 4;
  appRowMenu.style.left = `${Math.max(8, Math.min(anchor.right - width, window.innerWidth - width - 8))}px`;
  appRowMenu.style.top = `${Math.max(8, Math.min(top, window.innerHeight - height - 8))}px`;
  appMenuItems[last ? 1 : 0].focus({preventScroll: true});
}

function closeAppRowMenu(restore = false) {
  if (!appMenuTrigger) return;
  const trigger = appMenuTrigger;
  appMenuTrigger = null;
  trigger.setAttribute('aria-expanded', 'false');
  if (appRowMenu.matches(':popover-open')) appRowMenu.hidePopover();
  if (restore && trigger.isConnected) trigger.focus({preventScroll: true});
}

$('appsBody').addEventListener('keydown', (event) => {
  const trigger = event.target.closest('button[data-action="open-app-menu"]');
  if (!trigger || trigger.disabled || !['ArrowDown', 'ArrowUp'].includes(event.key)) return;
  event.preventDefault();
  openAppRowMenu(trigger, event.key === 'ArrowUp');
});

appRowMenu.addEventListener('keydown', (event) => {
  if (event.key === 'Escape' || event.key === 'Tab') {
    if (event.key === 'Escape') event.preventDefault();
    closeAppRowMenu(true);
    return;
  }
  const index = appMenuItems.indexOf(document.activeElement);
  let next;
  switch (event.key) {
    case 'ArrowDown': next = (index + 1) % appMenuItems.length; break;
    case 'ArrowUp': next = (index + appMenuItems.length - 1) % appMenuItems.length; break;
    case 'Home': next = 0; break;
    case 'End': next = appMenuItems.length - 1; break;
    default: return;
  }
  event.preventDefault();
  appMenuItems[next].focus({preventScroll: true});
});

appRowMenu.addEventListener('click', (event) => {
  if (!event.target.closest('button')) return;
  if (busy() || !state.apps.editable) event.stopPropagation();
  closeAppRowMenu(true);
});
appRowMenu.addEventListener('toggle', () => {
  if (appRowMenu.matches(':popover-open')) return;
  closeAppRowMenu();
  renderPending();
});
contentScroller.addEventListener('scroll', () => closeAppRowMenu(), {passive: true});
window.addEventListener('resize', () => closeAppRowMenu());
