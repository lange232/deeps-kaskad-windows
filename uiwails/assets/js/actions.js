'use strict';
// ---- events -------------------------------------------------------------

const actions = {
  'dismiss-primary-notice': dismissPrimaryNotice,
  'pin-exit': (node) => post('/api/exits/pin', {id: Number(node.dataset.id)}),
  'move-exit': (node) => post('/api/exits/move', {id: Number(node.dataset.id), delta: Number(node.dataset.delta)}),
  'apply-exits': () => post('/api/exits/apply'),
  'toggle-subnet': (node) => post('/api/subnets/toggle', {id: Number(node.dataset.id)}),
  'apply-subnets': () => post('/api/subnets/apply', {restart: false}),
  'toggle-split': () => post('/api/routes/split'),
  'toggle-preset': (node) => {
    const row = (state.routes.rows || []).find((item) => item.kind === 'preset' && item.presetId === node.dataset.id);
    return post('/api/routes/preset', {id: node.dataset.id, enabled: !(row && row.enabled)});
  },
  'toggle-custom': (node) => post('/api/routes/custom/toggle', {index: Number(node.dataset.index)}),
  'apply-routes': () => post('/api/routes/apply', {restart: false}),
  'edit-routes': () => { openEditor(); },
  'close-routes': () => closeEditor(),
  'save-routes': () => saveEditor(),
  'new-custom': () => {
    editor.editing = 'new';
    editor.form = {name: '', icon: 'route', prefixes: '', disabled: false, shareApps: false};
    renderEditor();
    $('routeCustomName').focus();
  },
  'edit-custom': (node) => {
    const index = Number(node.dataset.index);
    const route = editor.custom[index];
    editor.editing = index;
    editor.form = {...route};
    renderEditor();
    $('routeCustomName').focus();
  },
  'delete-custom': (node) => {
    const index = Number(node.dataset.index);
    editor.custom.splice(index, 1);
    finishCustomEdit(Math.min(index, editor.custom.length - 1));
  },
  'cancel-custom': () => finishCustomEdit(),
  'save-custom': () => {
    const form = editor.form;
    if (!form.name.trim() || !form.prefixes.trim()) {
      const missingName = !form.name.trim();
      const field = $(missingName ? 'routeCustomName' : 'routeCustomPrefixes');
      field.setAttribute('aria-invalid', 'true');
      field.focus();
      showDialogMessage('routeDialogStatus', missingName
        ? t('Enter a name for the route.', 'Введите название маршрута.')
        : t('Enter at least one IP prefix.', 'Введите хотя бы один IP-префикс.'), true);
      return;
    }
    const route = {...form};
    if (editor.editing === 'new') editor.custom.push(route);
    else editor.custom[editor.editing] = route;
    finishCustomEdit();
  },
  'toggle-app': (node) => post('/api/apps/toggle', {path: node.dataset.path, enabled: node.dataset.enabled === '1'}),
  'open-app-menu': openAppRowMenu,
  'remove-app': (node) => post('/api/apps/remove', {path: node.dataset.path}),
  'edit-app': (node) => {
    const index = state.apps.rows.findIndex(row => row.path === node.dataset.path);
    if (index >= 0) return post('/api/apps/edit', {index});
  },
  'add-app': () => openAppsDialog(),
  'close-apps': () => $('appsDialog').close(),
  'browse-apps': () => { $('appsDialog').close(); return post('/api/apps/add'); },
  'add-selected-apps': () => addSelectedApps(),
  'toggle-app-routing': () => post('/api/apps/routing', {enabled: !state.apps.routingEnabled}),
  'toggle-app-mode': () => post('/api/apps/mode', {vpnOnly: !state.apps.vpnOnly}),
  'apply-apps': () => post('/api/apps/apply'),
  'new-group': () => openGroupDialog(''),
  'edit-group': (node) => openGroupDialog(node.dataset.name),
  'delete-group': (node) => {
    if (!window.confirm(t('Delete this group and its applications? Routing changes after Apply.',
      'Удалить группу и её приложения? Маршрутизация изменится после «Применить».'))) return;
    return post('/api/apps/group', {action: 'delete', name: node.dataset.name});
  },
  'toggle-group': (node) => post('/api/apps/group', {
    action: 'toggle',
    name: node.dataset.name,
    enabled: node.dataset.enabled === '1',
  }),
  'save-group': () => saveGroupDialog(),
  'close-group': () => closeGroupDialog(),
  'group-folder': () => scanGroupApps('folder'),
  'group-files': () => scanGroupApps('files'),
  'add-folder-apps': () => addFolderApps(),
  'close-folder': () => closeFolderDialog(),
  'toggle-group-expand': (node) => {
    const name = node.dataset.name;
    if (expandedGroups.has(name)) expandedGroups.delete(name);
    else expandedGroups.add(name);
    renderPreserving();
  },
  'show-dashboard': () => setView('dashboard'),
  'show-advanced': () => setView('advanced'),
  'show-devices': () => setView('devices'),
  'add-device': () => openDeviceEdit(),
  'select-device': (node) => {
    const id = Number(node.dataset.id);
    if (selectedDevice === id) {
      selectedDevice = 0;
      deviceTraffic = null;
    } else {
      selectedDevice = id;
      pendingDeviceAnimation = id;
      deviceTraffic = null;
      if (devicesCache) renderDevices();
      loadDeviceTraffic(id);
      return;
    }
    if (devicesCache) renderDevices();
  },
  'device-export': (node) => deviceCommand('/api/devices/export', {id: Number(node.dataset.id)}),
  'device-exits': (node) => openDeviceExits(Number(node.dataset.id)),
  'move-device-exit': (node) => moveDeviceExit(Number(node.dataset.id), Number(node.dataset.delta)),
  'apply-device-exits': applyDeviceExitOrder,
  'close-device-exits': closeDeviceExits,
  'delete-device': (node) => openDeviceEdit(Number(node.dataset.id)),
  'close-device-edit': closeDeviceEdit,
  'toggle-device': (node) => deviceCommand('/api/devices/toggle', {id: Number(node.dataset.id)}),
  'advanced-tunnels': () => setAdvancedTab('tunnels'),
  'advanced-log': () => setAdvancedTab('log'),
  'advanced-driver': () => setAdvancedTab('driver'),
  'advanced-connect': (node) => post('/api/advanced/tunnel', {
    name: node.dataset.name,
    action: node.dataset.start === '1' ? 'start' : 'stop',
  }),
  'advanced-delete': () => openDeleteTunnelDialog(state.advanced?.details?.name),
  'close-confirm': closeConfirmDialog,
  'confirm-ok': runConfirm,
  'advanced-import': () => post('/api/advanced/import'),
  'import-vpn-link': openVpnLinkDialog,
  'close-vpn-link': closeVpnLinkDialog,
  'advanced-export': () => post('/api/advanced/export'),
  'advanced-log-copy': () => {
    const node = $('logView');
    if (!logLines.length) return;
    const selection = logSelectionOffsets(node) ? window.getSelection().toString() : '';
    return post('/api/advanced/log/copy', {text: selection || node.textContent});
  },
  'advanced-log-save': () => post('/api/advanced/log/save'),
  'advanced-driver-rollback': () => post('/api/advanced/driver', {enable: false}),
  'sidebar-tunnel': (node) => post('/api/primary', state.signedIn && node.dataset.own === '1'
    ? {source: 'panel'}
    : {source: 'local', name: node.dataset.name}),
  'side-tunnel-toggle': (node) => post('/api/tunnels/toggle', {
    name: node.dataset.name,
    action: node.dataset.running === '1' ? 'stop' : 'start',
  }),
  'add-tunnel': () => openTunnelEditor(''),
  'edit-tunnel': (node) => openTunnelEditor(node.dataset.name),
  'close-tunnel-editor': () => closeTunnelEditor(),
  'save-tunnel': () => saveTunnelEditor(),
  'open-signin': openAccountDialog,
  'close-signin': closeSignIn,
  'panel-signout': signOutAccount,
  'panel-setup': () => post('/api/panel/setup'),
  'panel-local': () => post('/api/primary', {source: 'local', name: ''}),
};

document.addEventListener('click', (event) => {
  const node = event.target.closest('[data-action]');
  if (!node || node.disabled) return;
  const handler = actions[node.dataset.action];
  if (!handler) return;
  event.preventDefault();
  run(() => handler(node));
});

// While connected the button reads as a state; hovering turns it into the
// action it performs.
let connectHover = false;
function updateConnectLabel() {
  const connect = $('connectBtn');
  const token = state && state.primary ? state.primary.state : '';
  let label = t('Connect', 'Подключить');
  if (token === 'connecting' || token === 'disconnecting') label = statusText(token);
  else if (token === 'connected') label = connectHover ? t('Disconnect', 'Отключить') : t('Connected', 'Подключено');
  connect.textContent = label;
}

$('connectBtn').addEventListener('mouseenter', () => { connectHover = true; updateConnectLabel(); });
$('connectBtn').addEventListener('mouseleave', () => { connectHover = false; updateConnectLabel(); });
$('connectBtn').addEventListener('focus', () => { connectHover = true; updateConnectLabel(); });
$('connectBtn').addEventListener('blur', () => { connectHover = false; updateConnectLabel(); });
$('connectBtn').addEventListener('click', () => {
  const start = state.primary.state !== 'connected';
  run(() => post('/api/tunnel', {action: start ? 'start' : 'stop'}));
});
$('refreshBtn').addEventListener('click', () => run(() => post('/api/refresh')));

// Escape closes an idle dialog without going through its buttons.
for (const dialog of document.querySelectorAll('dialog.work-dialog')) {
  dialog.addEventListener('cancel', (event) => {
    if (dialog.hasAttribute('data-working')) event.preventDefault();
  });
}
$('routeDialog').addEventListener('close', () => {
  if (!$('routeDialog').open) {
    editor = null;
    $('routeDialogBody').replaceChildren();
    renderPending();
  }
});

$('groupName').addEventListener('input', () => {
  if (!groupEditor) return;
  groupEditor.name = $('groupName').value;
  refreshGroupSave();
});
$('appsDialog').addEventListener('close', () => {
  if ($('appsDialog').open) return;
  appsPicker?.request.abort();
  appsPicker = null;
  $('appsDialogSearch').oninput = null;
  $('appsDialogList').replaceChildren();
});
$('groupDialog').addEventListener('close', () => {
  if ($('groupDialog').open) return;
  groupEditor = null;
  $('groupAppList').replaceChildren();
});
$('folderDialog').addEventListener('close', () => {
  if ($('folderDialog').open) return;
  folderScan = null;
  $('folderDialogList').replaceChildren();
  if ($('groupDialog').open) $('groupFolder').focus({preventScroll: true});
});
$('accountForm').addEventListener('submit', submitAccount);
$('accountForm').addEventListener('input', (event) => {
  if (event.target.id === 'signInServer' || event.target.id === 'signInEmail') signInTouched = true;
  refreshAccountControls();
});
$('signInDialog').addEventListener('cancel', (event) => {
  event.preventDefault();
  closeSignIn();
});
$('signInDialog').addEventListener('close', () => {
  if ($('signInDialog').open) return;
  signInAbort?.abort();
  signInAbort = null;
  $('signInPassword').value = '';
  if (state) renderAccount();
  renderPending();
});
$('deviceEditForm').addEventListener('submit', submitDeviceEdit);
$('deviceName').addEventListener('input', () => {
  $('deviceEditSubmit').disabled = !$('deviceName').value.trim();
});
$('deviceEditDialog').addEventListener('close', () => {
  if (!$('deviceEditDialog').open) deviceEdit = null;
});
$('vpnLinkForm').addEventListener('submit', submitVpnLink);
$('vpnLinkInput').addEventListener('input', () => {
  $('vpnLinkImport').disabled = !$('vpnLinkInput').value.trim();
});
$('vpnLinkDialog').addEventListener('close', () => {
  $('vpnLinkInput').value = '';
  showDialogMessage('vpnLinkStatus', '');
});
$('confirmDialog').addEventListener('close', () => {
  if ($('confirmDialog').open) return;
  confirmAction = null;
  showDialogMessage('confirmStatus', '');
  settleConfirmQuestion(false);
});
$('deviceExitsDialog').addEventListener('cancel', (event) => {
  event.preventDefault();
  if (!deviceExitEditor?.saving) closeDeviceExits();
});
