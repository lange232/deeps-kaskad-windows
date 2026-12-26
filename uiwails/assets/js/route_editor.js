'use strict';
// ---- Route editor -------------------------------------------------------

function openEditor() {
  const routes = state.routes;
  if (editor || !routes.available) return;
  editor = {
    split: !routes.full,
    presets: new Set((routes.catalog.presets || []).filter((preset) => preset.visible).map((preset) => preset.id)),
    custom: (routes.catalog.custom || []).map((route) => ({
      name: route.name,
      icon: route.icon,
      prefixes: (route.cidrs || []).join('\n'),
      disabled: route.disabled,
      shareApps: route.shareApps,
    })),
    editing: null, // index or 'new'
    form: {name:'', icon:'route', prefixes:'', disabled:false, shareApps:false},
  };
  $('routeDialogTitle').textContent = t('Routes through VPN', 'Маршруты через VPN');
  $('routeCancel').textContent = t('Cancel', 'Отмена');
  $('routeApply').textContent = t('Apply', 'Применить');
  showWorkDialog($('routeDialog'));
  renderEditor();
  $('routeDialogBody').scrollTop = 0;
  $('routeMode').focus({preventScroll: true});
}

function closeEditor() {
  const dialog = $('routeDialog');
  if (!dialog.open || dialog.hasAttribute('data-working')) return;
  editor = null;
  dialog.close();
  renderPending();
}

function renderEditor() {
  const dialog = $('routeDialog');
  if (!editor || !dialog.open) return;
  const editing = editor.editing !== null;
  $('routeApply').disabled = busy() || editing;
  showDialogMessage('routeDialogStatus', editing
    ? t('Save or cancel this route first.', 'Сначала сохраните или отмените правку маршрута.') : '');

  const body = $('routeDialogBody');
  const scroll = body.scrollTop;
  clear(body);

  const fullLabel = el('label', 'check');
  const full = document.createElement('input');
  full.type = 'checkbox';
  full.id = 'routeMode';
  full.checked = !editor.split;
  const modeNote = el('p', 'dialog-message');
  modeNote.id = 'routeModeNote';
  const updateModeNote = () => {
    modeNote.textContent = editor.split
      ? t('Only the selected prefixes go through the VPN. Other traffic goes directly.',
        'Через VPN идут только выбранные префиксы. Остальной трафик идёт напрямую.')
      : t('All traffic goes through the VPN.', 'Весь трафик идёт через VPN.');
  };
  full.setAttribute('aria-describedby', modeNote.id);
  full.onchange = () => { editor.split = !full.checked; updateModeNote(); };
  fullLabel.appendChild(full);
  fullLabel.appendChild(document.createTextNode(t('Send all traffic through the VPN (full tunnel)', 'Весь трафик через VPN (полный туннель)')));
  body.appendChild(fullLabel);
  body.appendChild(modeNote);
  updateModeNote();

  const presetsSection = el('section', 'section route-editor-section');
  const presetsHead = el('div', 'section-head');
  presetsHead.appendChild(el('h3', 'section-title', t('Presets', 'Пресеты')));
  presetsSection.appendChild(presetsHead);
  presetsSection.appendChild(el('p', 'route-help', t('Checked presets are shown on the main screen. Unchecking hides and disables a preset but keeps it in the profile.',
    'Отмеченные пресеты показываются на главном экране. Снятая отметка скрывает и выключает пресет, но сохраняет его в профиле.')));
  const presets = (state.routes.catalog && state.routes.catalog.presets) || [];
  if (presets.length === 0) {
    presetsSection.appendChild(el('div', 'empty', t('No presets are available.', 'Доступных пресетов нет.')));
  }
  for (const preset of presets) {
    const row = el('label', 'row route-preset');
    const image = document.createElement('img');
    image.className = 'route-icon';
    image.alt = '';
    image.src = '/api/routes/icon?id=' + encodeURIComponent(preset.id);
    image.onerror = () => { image.style.visibility = 'hidden'; };
    const box = document.createElement('input');
    box.type = 'checkbox';
    box.checked = editor.presets.has(preset.id);
    box.onchange = () => {
      if (box.checked) editor.presets.add(preset.id); else editor.presets.delete(preset.id);
    };
    row.append(box, image);
    const text = el('span', 'row-main');
    text.appendChild(el('span', 'row-name', preset.name || preset.id));
    const count = prefixCount(preset.prefixCount || 0) + (preset.available ? '' : ' · ' + t('unavailable', 'недоступен'));
    text.appendChild(el('span', 'row-meta', count));
    if (preset.description) {
      text.appendChild(el('span', 'row-meta', preset.description));
      row.title = preset.description;
    }
    row.appendChild(text);
    presetsSection.appendChild(row);
  }
  body.appendChild(presetsSection);

  const customSection = el('section', 'section route-editor-section');
  const customHead = el('div', 'section-head');
  customHead.appendChild(el('h3', 'section-title', t('Custom routes', 'Свои маршруты')));
  const add = el('button', 'quiet', t('Add route…', 'Добавить маршрут…'));
  add.id = 'routeCustomAdd';
  add.dataset.action = 'new-custom';
  add.disabled = editing;
  customHead.appendChild(add);
  customSection.appendChild(customHead);
  if (editor.custom.length === 0) {
    customSection.appendChild(el('div', 'empty', t('No custom routes yet.', 'Своих маршрутов пока нет.')));
  }
  editor.custom.forEach((route, index) => {
    const row = el('div', 'row');
    const main = el('div', 'row-main');
    main.appendChild(el('div', 'row-name', (route.name || '—') + (route.disabled ? ' · ' + t('off', 'выкл.') : '')));
    main.appendChild(el('div', 'row-meta', (route.prefixes || '').split('\n').filter(Boolean).join(', ') + (route.shareApps ? ' · ' + t('All apps', 'Все приложения') : '')));
    row.appendChild(main);
    const edit = iconButton('pencil', t('Edit', 'Изменить'), 'small');
    edit.dataset.action = 'edit-custom';
    edit.dataset.index = String(index);
    edit.disabled = editing;
    const remove = iconButton('trash', t('Remove', 'Удалить'), 'small danger');
    remove.dataset.action = 'delete-custom';
    remove.dataset.index = String(index);
    remove.disabled = editing;
    row.append(edit, remove);
    customSection.appendChild(row);
  });

  body.appendChild(customSection);
  if (editing) body.appendChild(renderCustomForm());
  body.scrollTop = scroll;
}

function renderCustomForm() {
  const form = el('div', 'route-form');
  const nameLabel = el('label', 'field');
  nameLabel.appendChild(el('span', null, t('Name', 'Название')));
  const name = document.createElement('input');
  name.type = 'text';
  name.id = 'routeCustomName';
  name.value = editor.form.name;
  name.placeholder = t('e.g. Home office', 'например, Домашний офис');
  name.oninput = () => {
    editor.form.name = name.value;
    name.removeAttribute('aria-invalid');
  };
  nameLabel.appendChild(name);
  form.appendChild(nameLabel);

  const iconLabel = el('div', 'field');
  const iconText = t('Icon', 'Иконка');
  iconLabel.appendChild(el('span', null, iconText));
  const iconChoices = el('div', 'icon-pick');
  iconChoices.setAttribute('role', 'group');
  iconChoices.setAttribute('aria-label', iconText);
  for (const [id, en, ru] of [
    ['globe', 'Globe', 'Глобус'], ['shield', 'Shield', 'Щит'], ['cloud', 'Cloud', 'Облако'],
    ['chat', 'Chat', 'Чат'], ['lock', 'Lock', 'Замок'], ['route', 'Route', 'Маршрут'],
  ]) {
    const button = el('button', 'small', iconGlyph(id));
    button.type = 'button';
    button.title = t(en, ru);
    button.setAttribute('aria-label', button.title);
    button.setAttribute('aria-pressed', String(editor.form.icon === id));
    button.onclick = () => {
      editor.form.icon = id;
      for (const choice of iconChoices.children) choice.setAttribute('aria-pressed', String(choice === button));
    };
    iconChoices.appendChild(button);
  }
  iconLabel.appendChild(iconChoices);
  form.appendChild(iconLabel);

  const prefixesLabel = el('label', 'field');
  prefixesLabel.appendChild(el('span', null, t('IP prefixes', 'IP-префиксы')));
  const prefixes = document.createElement('textarea');
  prefixes.id = 'routeCustomPrefixes';
  prefixes.value = editor.form.prefixes;
  prefixes.placeholder = '10.0.0.0/8\n192.168.1.1';
  prefixes.oninput = () => {
    editor.form.prefixes = prefixes.value;
    prefixes.removeAttribute('aria-invalid');
  };
  prefixesLabel.appendChild(prefixes);
  form.appendChild(prefixesLabel);

  const share = el('label', 'check');
  const shareBox = document.createElement('input');
  shareBox.type = 'checkbox';
  shareBox.checked = editor.form.shareApps;
  shareBox.onchange = () => { editor.form.shareApps = shareBox.checked; };
  share.appendChild(shareBox);
  share.appendChild(document.createTextNode(t('Available to all apps', 'Доступен всем приложениям')));
  form.appendChild(share);

  const off = el('label', 'check');
  const offBox = document.createElement('input');
  offBox.type = 'checkbox';
  offBox.checked = editor.form.disabled;
  offBox.onchange = () => { editor.form.disabled = offBox.checked; };
  off.appendChild(offBox);
  off.appendChild(document.createTextNode(t('Disabled', 'Выключен')));
  form.appendChild(off);

  const buttons = el('div', 'row-actions');
  const cancel = el('button', 'small', t('Cancel edit', 'Отменить правку'));
  cancel.dataset.action = 'cancel-custom';
  const save = el('button', 'primary small', t('Save route', 'Сохранить маршрут'));
  save.dataset.action = 'save-custom';
  buttons.append(cancel, save);
  form.appendChild(buttons);
  return form;
}

function iconGlyph(id) {
  switch (id) {
    case 'globe': return '◎';
    case 'shield': return '◆';
    case 'cloud': return '≋';
    case 'chat': return '…';
    case 'lock': return '▣';
    default: return '▸';
  }
}

function collectSelection(apply) {
  return {
    split: editor.split,
    presets: Array.from(editor.presets),
    custom: editor.custom.map((route) => ({
      name: route.name,
      icon: route.icon,
      prefixes: route.prefixes,
      disabled: route.disabled,
      shareApps: route.shareApps,
    })),
    apply: apply,
    restart: false,
  };
}

async function saveEditor() {
  const dialog = $('routeDialog');
  if (!editor || editor.editing !== null || !dialog.open || dialog.hasAttribute('data-working') || busy()) return;
  setWorkDialogBusy(dialog, true);
  showDialogMessage('routeDialogStatus', t('Applying routes…', 'Применение маршрутов…'));
  uiError = '';
  const body = collectSelection(true);
  let succeeded = false;
  try {
    const response = await fetch('/api/routes/selection', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify(body),
    });
    if (response.status === 409 && response.headers.get('X-Kaskad-Cancel') === 'reconnect') {
      await load();
      showDialogMessage('routeDialogStatus', t('Reconnect canceled. Your edits are still here.',
        'Переподключение отменено. Правки остались в диалоге.'));
      return;
    }
    if (!response.ok) throw new Error((await response.text()).trim() || ('HTTP ' + response.status));
    apply(await response.json());
    succeeded = true;
  } catch (err) {
    await load();
    showDialogMessage('routeDialogStatus', err.message, true);
  } finally {
    setWorkDialogBusy(dialog, false);
    $('routeApply').disabled = busy();
    if (!succeeded) $('routeApply').focus({preventScroll: true});
  }
  if (succeeded) closeEditor();
}

function finishCustomEdit(index = editor.editing) {
  editor.editing = null;
  renderEditor();
  const edit = $('routeDialogBody').querySelector(`[data-action="edit-custom"][data-index="${index}"]`);
  (edit || $('routeCustomAdd')).focus();
}
