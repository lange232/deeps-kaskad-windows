'use strict';
// ---- Confirmation dialog -------------------------------------------------

let confirmAction = null;
let confirmQuestion = null;

function settleConfirmQuestion(answer) {
  const resolve = confirmQuestion;
  confirmQuestion = null;
  if (resolve) resolve(answer);
}

function openConfirmQuestion({title, message, okLabel}) {
  return new Promise((resolve) => {
    const dialog = $('confirmDialog');
    if (dialog.open) {
      resolve(false);
      return;
    }
    confirmQuestion = resolve;
    confirmAction = {kind: 'question'};
    $('confirmTitle').textContent = title;
    $('confirmMessage').textContent = message;
    $('confirmCancel').textContent = t('Cancel', 'Отмена');
    $('confirmOk').textContent = okLabel;
    $('confirmOk').className = 'primary';
    showDialogMessage('confirmStatus', '');
    showWorkDialog(dialog);
    $('confirmCancel').focus({preventScroll: true});
  });
}

function openDeleteTunnelDialog(name) {
  const dialog = $('confirmDialog');
  if (!name || dialog.open || busy()) return;
  confirmAction = {kind: 'delete-tunnel', name};
  $('confirmTitle').textContent = t('Delete tunnel', 'Удалить туннель');
  $('confirmMessage').textContent = t(
    `Delete the tunnel “${name}”? This cannot be undone.`,
    `Удалить туннель «${name}»? Это действие нельзя отменить.`);
  $('confirmCancel').textContent = t('Cancel', 'Отмена');
  $('confirmOk').textContent = t('Delete', 'Удалить');
  $('confirmOk').className = 'danger';
  showDialogMessage('confirmStatus', '');
  showWorkDialog(dialog);
  $('confirmCancel').focus({preventScroll: true});
}

function closeConfirmDialog() {
  const dialog = $('confirmDialog');
  if (dialog.open && !dialog.hasAttribute('data-working')) dialog.close();
}

async function runConfirm() {
  const dialog = $('confirmDialog');
  const action = confirmAction;
  if (!dialog.open || !action || dialog.hasAttribute('data-working')) return;
  if (action.kind === 'question') {
    const resolve = confirmQuestion;
    confirmQuestion = null;
    confirmAction = null;
    dialog.close();
    if (resolve) resolve(true);
    return;
  }
  setWorkDialogBusy(dialog, true);
  showDialogMessage('confirmStatus', t('Deleting…', 'Удаление…'));
  let error = '';
  try {
    await post('/api/advanced/delete', {name: action.name, confirm: true});
  } catch (err) {
    error = err.message;
  } finally {
    if (dialog.open) setWorkDialogBusy(dialog, false);
  }
  if (error) {
    showDialogMessage('confirmStatus', error, true);
    $('confirmOk').focus({preventScroll: true});
  } else {
    dialog.close();
  }
}

// ---- AmneziaVPN link import ---------------------------------------------

function openVpnLinkDialog() {
  const dialog = $('vpnLinkDialog');
  if (!state?.isAdmin || busy() || dialog.open) return;
  $('vpnLinkTitle').textContent = t('Import vpn:// link', 'Импорт ссылки vpn://');
  $('vpnLinkLabel').textContent = t('AmneziaVPN link', 'Ссылка AmneziaVPN');
  $('vpnLinkHint').textContent = t(
    'Only the AmneziaWG part of a link is imported. OpenVPN, X-Ray and Shadowsocks are not supported.',
    'Из ссылки импортируется только AmneziaWG. OpenVPN, X-Ray и Shadowsocks не поддерживаются.');
  $('vpnLinkCancel').textContent = t('Cancel', 'Отмена');
  $('vpnLinkImport').textContent = t('Import', 'Импортировать');
  $('vpnLinkImport').disabled = !$('vpnLinkInput').value.trim();
  showDialogMessage('vpnLinkStatus', '');
  showWorkDialog(dialog);
  $('vpnLinkInput').focus();
}

function closeVpnLinkDialog() {
  const dialog = $('vpnLinkDialog');
  if (dialog.open && !dialog.hasAttribute('data-working')) dialog.close();
}

async function submitVpnLink(event) {
  event.preventDefault();
  const dialog = $('vpnLinkDialog');
  const input = $('vpnLinkInput');
  const link = input.value.trim();
  if (!dialog.open || dialog.hasAttribute('data-working') || !link) return;
  setWorkDialogBusy(dialog, true);
  showDialogMessage('vpnLinkStatus', t('Importing…', 'Импорт…'));
  let error = '';
  try {
    await post('/api/advanced/import-link', {link});
  } catch (err) {
    error = err.message;
  } finally {
    if (dialog.open) setWorkDialogBusy(dialog, false);
  }
  if (error) {
    showDialogMessage('vpnLinkStatus', error, true);
    input.focus({preventScroll: true});
  } else {
    // The link carries private keys: drop it from the field right away.
    input.value = '';
    $('vpnLinkImport').disabled = true;
    dialog.close();
  }
}

// ---- Application groups -------------------------------------------------

function appKey(path) { return String(path || '').toLowerCase(); }

function openGroupDialog(name) {
  const dialog = $('groupDialog');
  if (dialog.open) return;
  const existing = (state.apps.groups || []).find((group) => group.name === name);
  groupEditor = {
    original: existing ? existing.name : '',
    name: existing ? existing.name : '',
    apps: new Set(),
    pending: new Map(),
  };
  if (existing) {
    for (const row of state.apps.rows || []) {
      if (row.group === existing.name) groupEditor.apps.add(appKey(row.path));
    }
  }
  $('groupName').value = groupEditor.name;
  renderGroupDialog();
  showWorkDialog(dialog);
}

function closeGroupDialog() {
  const dialog = $('groupDialog');
  if (dialog.open && !dialog.hasAttribute('data-working')) dialog.close();
}

function groupDialogRows() {
  const rows = (state.apps.rows || []).map((row) => ({path: row.path, name: row.name}));
  if (groupEditor) {
    for (const [key, app] of groupEditor.pending) {
      if (!rows.some((row) => appKey(row.path) === key)) rows.push({path: app.path, name: app.name});
    }
  }
  return rows;
}

function renderGroupDialog() {
  if (!groupEditor) return;
  $('groupDialogTitle').textContent = groupEditor.original
    ? t('Edit group', 'Изменить группу') : t('New group', 'Новая группа');
  $('groupNameLabel').textContent = t('Name', 'Название');
  $('groupName').placeholder = t('For example, Warcraft', 'Например, Warcraft');
  $('groupFolder').textContent = t('Add folder…', 'Добавить папку…');
  $('groupFiles').textContent = t('Add files…', 'Добавить файлы…');
  $('groupCancel').textContent = t('Cancel', 'Отмена');
  $('groupSave').textContent = t('Save', 'Сохранить');

  const list = $('groupAppList');
  const scroll = list.scrollTop;
  const rows = groupDialogRows();
  if (rows.length > 0) {
    list.replaceChildren(...rows.map(app => appChoice(app, appKey(app.path), groupEditor.apps, refreshGroupSave)));
  } else {
    list.replaceChildren(el('div', 'app-empty', t(
      'No applications yet. Add files or a folder.', 'Приложений пока нет. Добавьте файлы или папку.')));
  }
  list.scrollTop = scroll;
  refreshGroupSave();
}

function refreshGroupSave() {
  if (!groupEditor) return;
  $('groupSave').disabled = busy() || !groupEditor.name.trim();
  showDialogMessage('groupDialogStatus', selectionCount(groupEditor.apps.size));
}

async function saveGroupDialog() {
  const dialog = $('groupDialog');
  if (!dialog.open || dialog.hasAttribute('data-working') || !groupEditor || busy()) return;
  const name = groupEditor.name.trim();
  if (!name) return;
  const apps = groupDialogRows()
    .filter((row) => groupEditor.apps.has(appKey(row.path)))
    .map((row) => row.path);
  const body = {
    action: 'save',
    name: groupEditor.original || name,
    newName: name,
    apps,
  };
  setWorkDialogBusy(dialog, true);
  showDialogMessage('groupDialogStatus', t('Saving group…', 'Сохранение группы…'));
  let error;
  try {
    const next = await post('/api/apps/group', body);
    error = next?.apps?.error?.message;
  } catch (err) {
    error = err.message;
  } finally {
    setWorkDialogBusy(dialog, false);
  }
  if (error) {
    refreshGroupSave();
    showDialogMessage('groupDialogStatus', error, true);
    $('groupSave').focus({preventScroll: true});
  } else {
    closeGroupDialog();
  }
}

async function scanGroupApps(source) {
  const dialog = $('groupDialog');
  if (!dialog.open || dialog.hasAttribute('data-working') || !groupEditor) return;
  const fromFolder = source === 'folder';
  setWorkDialogBusy(dialog, true);
  showDialogMessage('groupDialogStatus', fromFolder ? t('Choose a folder…', 'Выберите папку…') : t('Choose files…', 'Выберите файлы…'));
  let result, error;
  try {
    const response = await fetch('/api/apps/' + source, {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: '{}',
    });
    if (!response.ok) throw new Error((await response.text()).trim() || ('HTTP ' + response.status));
    result = await response.json();
  } catch (err) {
    error = err.message;
  } finally {
    setWorkDialogBusy(dialog, false);
    refreshGroupSave();
    $(fromFolder ? 'groupFolder' : 'groupFiles').focus({preventScroll: true});
  }
  if (error) {
    showDialogMessage('groupDialogStatus', error, true);
    return;
  }
  const apps = result.apps || [];
  if (fromFolder) {
    if (!result.folder) return; // Windows file dialog was canceled.
    folderScan = {folder: result.folder, apps, selected: new Set(apps.map(app => appKey(app.path)))};
    renderFolderDialog();
    showWorkDialog($('folderDialog'));
  } else {
    for (const app of apps) addPendingApp(app);
    renderGroupDialog();
  }
}

function addPendingApp(app) {
  if (!groupEditor || !app.path) return;
  const key = appKey(app.path);
  groupEditor.pending.set(key, {path: app.path, name: app.name || app.path});
  groupEditor.apps.add(key);
}

function closeFolderDialog() {
  folderScan = null;
  const dialog = $('folderDialog');
  if (dialog.open) dialog.close();
}

function renderFolderDialog() {
  if (!folderScan) return;
  $('folderDialogTitle').textContent = t('Add from folder', 'Добавить из папки');
  $('folderCancel').textContent = t('Cancel', 'Отмена');
  $('folderAdd').textContent = t('Add selected', 'Добавить выбранные');
  const found = t(`Found: ${folderScan.apps.length} · `, `Найдено: ${folderScan.apps.length} · `) + folderScan.folder;
  showDialogMessage('folderDialogNote', found);
  $('folderDialogNote').title = found;
  const list = $('folderDialogList');
  if (folderScan.apps.length > 0) {
    list.replaceChildren(...folderScan.apps.map(app =>
      appChoice(app, appKey(app.path), folderScan.selected, refreshFolderAdd, false)));
  } else {
    list.replaceChildren(el('div', 'app-empty', t(
      'No applications were found in this folder.', 'В этой папке приложений не найдено.')));
  }
  list.scrollTop = 0;
  refreshFolderAdd();
}

function refreshFolderAdd() {
  const size = folderScan.selected.size;
  $('folderAdd').disabled = size === 0;
  showDialogMessage('folderDialogStatus', selectionCount(size));
}

function addFolderApps() {
  if (!groupEditor || !folderScan) return;
  for (const app of folderScan.apps) {
    const key = appKey(app.path);
    if (!folderScan.selected.has(key)) continue;
    addPendingApp(app);
  }
  closeFolderDialog();
  renderGroupDialog();
}
