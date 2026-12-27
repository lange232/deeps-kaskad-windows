'use strict';
function selectionCount(size) {
  return t(`Selected: ${size}`, `Выбрано: ${size}`);
}

function appChoice(app, key, selection, onChange, withIcon = true) {
  const item = el('label', 'app-item');
  const box = el('input');
  const name = app.name || app.path;
  box.type = 'checkbox';
  box.setAttribute('aria-label', name);
  box.checked = selection.has(key);
  item.classList.toggle('selected', box.checked);
  box.onchange = () => {
    if (box.checked) selection.add(key); else selection.delete(key);
    item.classList.toggle('selected', box.checked);
    onChange();
  };
  item.appendChild(box);
  if (withIcon) item.appendChild(appIcon(app.path, 20));
  const text = el('span', 'row-main');
  text.append(el('span', 'row-name', name), el('span', 'row-meta', app.path));
  item.appendChild(text);
  item.title = app.path;
  return item;
}

let appsPicker = null;

async function openAppsDialog() {
  const dialog = $('appsDialog');
  if (dialog.open) return;
  const picker = {apps: null, selected: new Set(), loadError: '', request: new AbortController()};
  appsPicker = picker;
  $('appsDialogTitle').textContent = t('Add applications', 'Добавить приложения');
  $('appsDialogSearch').placeholder = t('Search by name or path', 'Поиск по имени или пути');
  $('appsDialogSearch').setAttribute('aria-label', $('appsDialogSearch').placeholder);
  $('appsDialogBrowse').textContent = t('Browse…', 'Обзор…');
  $('appsDialogCancel').textContent = t('Cancel', 'Отмена');
  $('appsDialogAdd').textContent = t('Add selected', 'Добавить выбранные');
  $('appsDialogSearch').value = '';
  $('appsDialogSearch').oninput = () => renderInstalledApps();
  showWorkDialog(dialog);
  renderInstalledApps();
  try {
    const response = await fetch('/api/apps/installed', {cache: 'no-store', signal: picker.request.signal});
    if (!response.ok) throw new Error((await response.text()).trim() || 'HTTP ' + response.status);
    const payload = await response.json();
    picker.apps = payload.apps || [];
  } catch (err) {
    picker.apps = [];
    picker.loadError = err.message;
  }
  if (dialog.open && appsPicker === picker) renderInstalledApps();
}

function renderInstalledApps() {
  if (!appsPicker) return;
  const {apps, selected, loadError} = appsPicker;
  const query = $('appsDialogSearch').value.trim().toLowerCase();
  const list = $('appsDialogList');
  const matches = (apps || []).filter(app =>
    !query || (app.name || '').toLowerCase().includes(query) || app.path.toLowerCase().includes(query));
  if (matches.length > 0) {
    list.replaceChildren(...matches.map(app => appChoice(app, app.path, selected, refreshAppsAdd)));
  } else {
    let text = t('No applications found. Use Browse…', 'Приложения не найдены. Используйте «Обзор…»');
    if (apps === null) text = t('Loading…', 'Загрузка…');
    else if (loadError) text = t('Could not load applications. Use Browse…', 'Не удалось загрузить приложения. Используйте «Обзор…»');
    list.replaceChildren(el('div', 'app-empty', text));
  }
  list.scrollTop = 0;
  refreshAppsAdd();
  if (loadError) showDialogMessage('appsDialogStatus', loadError, true);
}

function refreshAppsAdd() {
  const size = appsPicker?.selected.size || 0;
  $('appsDialogAdd').disabled = size === 0 || busy();
  showDialogMessage('appsDialogStatus', selectionCount(size));
}

async function addSelectedApps() {
  const dialog = $('appsDialog');
  if (!dialog.open || dialog.hasAttribute('data-working') || !appsPicker?.selected.size || busy()) return;
  setWorkDialogBusy(dialog, true);
  showDialogMessage('appsDialogStatus', t('Adding applications…', 'Добавление приложений…'));
  let error;
  try {
    const next = await post('/api/apps/paths', {paths: [...appsPicker.selected]});
    error = next?.apps?.error?.message;
  } catch (err) {
    error = err.message;
  } finally {
    setWorkDialogBusy(dialog, false);
  }
  if (error) {
    refreshAppsAdd();
    showDialogMessage('appsDialogStatus', error, true);
    $('appsDialogAdd').focus({preventScroll: true});
  } else {
    dialog.close();
  }
}
