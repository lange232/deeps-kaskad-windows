'use strict';
// ---- Tunnel editor ------------------------------------------------------

function openTunnelEditor(name) {
  return post('/api/advanced/edit/open', {name: name || ''});
}

function showTunnelEditorStatus(message, failed = false) {
  const status = $('tunnelEditorStatus');
  status.textContent = message;
  status.classList.toggle('failed', failed);
  status.scrollTop = 0;
  status.tabIndex = status.scrollHeight > status.clientHeight ? 0 : -1;
}

async function loadTunnelEditor(name) {
  $('tunnelEditorWindow').hidden = false;
  $('tunnelEditorNameLabel').textContent = t('Name', 'Название');
  $('tunnelEditorPublicKeyLabel').textContent = t('Public key', 'Открытый ключ');
  $('tunnelEditorTabs').setAttribute('aria-label', t('Tunnel editor', 'Редактор туннеля'));
  $('tunnelConfigTab').textContent = t('Configuration', 'Конфигурация');
  $('tunnelRoutingTab').textContent = t('Routing', 'Маршрутизация');
  $('tunnelEditorBlockLabel').textContent = t('Block untunneled traffic (kill-switch)', 'Блокировать трафик вне туннеля (kill-switch)');
  $('tunnelEditorAppsTitle').textContent = t('Application routing', 'Маршрутизация приложений');
  $('tunnelEditorAppRoutingLabel').textContent = t('Enable app routing', 'Включить маршрутизацию приложений');
  $('tunnelEditorVPNOnlyLabel').textContent = t('Selected apps only', 'Только выбранные приложения');
  $('tunnelEditorRoutingNote').textContent = t(
    'Local subnets are kept from this profile. Individual app switches and shared subnets are managed on the Dashboard.',
    'Локальные подсети сохраняются из текущего профиля. Отдельные переключатели приложений и общие подсети настраиваются на панели управления.');
  $('tunnelCancel').textContent = t('Cancel', 'Отмена');
  $('tunnelSave').textContent = t('Save', 'Сохранить');
  showTunnelEditorStatus(t('Loading tunnel…', 'Загрузка туннеля…'));
  let view;
  try {
    const response = await fetch('/api/advanced/edit/load', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({name: name || ''}),
    });
    if (!response.ok) throw new Error((await response.text()).trim() || ('HTTP ' + response.status));
    view = await response.json();
  } catch (err) {
    showTunnelEditorStatus(err.message, true);
    return;
  }
  tunnelEditor = {
    name: view.name || '',
    newName: view.name || '',
    publicKey: view.publicKey || '',
    config: view.config || '',
    blockAvailable: !!view.blockAvailable,
    blockChecked: !!view.blockChecked,
    blockTouched: false,
    apps: Array.isArray(view.apps) ? view.apps.slice() : [],
    vpnOnly: !!view.vpnOnly,
    routingEnabled: !view.appRoutingDisabled,
    vpnOnlyAvailable: !!view.vpnOnlyAvailable,
    busy: false,
  };
  renderTunnelEditor();
  showTunnelEditorStatus('');
  setTunnelEditorBusy(false);
  const firstField = tunnelEditor.name ? $('tunnelEditorConfig') : $('tunnelEditorName');
  firstField.focus({preventScroll: true});
}

async function closeTunnelEditor() {
  const {Window} = await import('/wails/runtime.js');
  await Window.Close();
}

function setTunnelEditorBusy(busy) {
  tunnelEditor.busy = busy;
  $('tunnelEditorFields').inert = busy;
  $('tunnelCancel').disabled = $('tunnelSave').disabled = busy;
}

function renderTunnelEditor() {
  const tablist = $('tunnelEditorTabs');
  const tabs = Array.from(tablist.querySelectorAll('[role="tab"]'));
  const selectTab = (button) => {
    for (const tab of tabs) {
      const selected = tab === button;
      tab.classList.toggle('active', selected);
      tab.setAttribute('aria-selected', String(selected));
      tab.tabIndex = selected ? 0 : -1;
      $(tab.getAttribute('aria-controls')).inert = !selected;
    }
    button.focus({preventScroll: true});
  };
  for (const tab of tabs) tab.onclick = () => selectTab(tab);
  tablist.onkeydown = (event) => {
    const index = tabs.indexOf(event.target);
    if (index < 0) return;
    let next;
    switch (event.key) {
      case 'ArrowLeft': next = (index + tabs.length - 1) % tabs.length; break;
      case 'ArrowRight': next = (index + 1) % tabs.length; break;
      case 'Home': next = 0; break;
      case 'End': next = tabs.length - 1; break;
      default: return;
    }
    event.preventDefault();
    selectTab(tabs[next]);
  };

  const name = $('tunnelEditorName');
  name.value = tunnelEditor.newName;
  name.oninput = () => { tunnelEditor.newName = name.value; };
  $('tunnelEditorPublicKey').value = tunnelEditor.publicKey || '—';

  const highlight = $('tunnelEditorHighlight');
  const config = $('tunnelEditorConfig');
  config.value = tunnelEditor.config;
  const alignHighlight = () => {
    highlight.style.width = config.clientWidth + 'px';
    highlight.style.height = config.clientHeight + 'px';
    highlight.scrollTop = config.scrollTop;
    highlight.scrollLeft = config.scrollLeft;
  };
  const sync = () => {
    highlight.innerHTML = highlightConf(config.value);
    alignHighlight();
  };
  config.oninput = () => { tunnelEditor.config = config.value; sync(); };
  config.addEventListener('scroll', alignHighlight);
  new ResizeObserver(alignHighlight).observe(config);
  sync();

  $('tunnelEditorBlockField').hidden = !tunnelEditor.blockAvailable;
  const blockBox = $('tunnelEditorBlock');
  blockBox.checked = tunnelEditor.blockChecked;
  blockBox.onchange = () => {
    tunnelEditor.blockChecked = blockBox.checked;
    tunnelEditor.blockTouched = true;
  };
  const routingBox = $('tunnelEditorAppRouting');
  routingBox.checked = tunnelEditor.routingEnabled;
  routingBox.onchange = () => {
    tunnelEditor.routingEnabled = routingBox.checked;
    renderEditorAppSummary();
  };
  const onlyBox = $('tunnelEditorVPNOnly');
  onlyBox.checked = tunnelEditor.vpnOnly;
  onlyBox.disabled = !tunnelEditor.vpnOnlyAvailable && !tunnelEditor.vpnOnly;
  onlyBox.onchange = () => {
    tunnelEditor.vpnOnly = onlyBox.checked;
    renderEditorAppSummary();
  };
  paintIcon($('tunnelEditorAddApp'), 'plus', t('Add apps…', 'Добавить приложения…')).onclick = pickEditorApps;
  renderEditorAppSummary();
  renderEditorApps();
}

function highlightConf(text) {
  const escape = (value) => value.replace(/[&<>]/g, (c) => ({'&':'&amp;','<':'&lt;','>':'&gt;'}[c]));
  return text.split('\n').map((line) => {
    const trimmed = line.trimStart();
    if (trimmed.startsWith('#') || trimmed.startsWith(';')) {
      return '<span class="hl-comment">' + escape(line) + '</span>';
    }
    if (trimmed.startsWith('[') && trimmed.endsWith(']')) {
      return '<span class="hl-section">' + escape(line) + '</span>';
    }
    const eq = line.indexOf('=');
    if (eq > 0) {
      return '<span class="hl-key">' + escape(line.slice(0, eq)) + '</span>=<span class="hl-value">' +
        escape(line.slice(eq + 1)) + '</span>';
    }
    return escape(line);
  }).join('\n') + '\n';
}

function editorAppName(path) {
  const parts = String(path || '').split(/[\\/]/);
  return parts[parts.length - 1] || path;
}

function renderEditorApps() {
  const list = $('tunnelEditorApps');
  const panel = $('tunnelRoutingPanel');
  const scroll = panel.scrollTop;
  list.replaceChildren();
  if (tunnelEditor.apps.length === 0) {
    list.appendChild(el('div', 'app-empty', t('No applications selected.', 'Приложения не выбраны.')));
  }
  tunnelEditor.apps.forEach((path, index) => {
    const row = el('div', 'row');
    const main = el('div', 'row-main');
    const name = editorAppName(path);
    main.title = path;
    main.appendChild(el('div', 'row-name', name));
    main.appendChild(el('div', 'row-meta', path));
    row.appendChild(main);
    const remove = iconButton('trash', t(`Remove ${name}`, `Удалить ${name}`), 'small danger');
    remove.onclick = () => {
      tunnelEditor.apps.splice(index, 1);
      renderEditorApps();
      const next = list.querySelectorAll('button')[index] || $('tunnelEditorAddApp');
      next.focus();
    };
    row.appendChild(remove);
    list.appendChild(row);
  });
  panel.scrollTop = scroll;
}

function renderEditorAppSummary() {
  let summary;
  if (!tunnelEditor.routingEnabled) {
    summary = t('App routing is off. The list is saved with this tunnel.',
      'Маршрутизация приложений выключена. Список сохраняется вместе с туннелем.');
  } else if (tunnelEditor.vpnOnly) {
    summary = t('Listed apps use the VPN; everything else connects directly.',
      'Приложения из списка идут через VPN, остальные — напрямую.');
  } else {
    summary = t('Listed apps connect directly; everything else uses the VPN.',
      'Приложения из списка идут напрямую, остальные — через VPN.');
  }
  $('tunnelEditorAppSummary').textContent = summary;
}

async function pickEditorApps() {
  if (!tunnelEditor || tunnelEditor.busy) return;
  setTunnelEditorBusy(true);
  showTunnelEditorStatus('');
  try {
    const response = await fetch('/api/advanced/apps/pick', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({
        vpnOnly: tunnelEditor.vpnOnly,
        appRoutingDisabled: !tunnelEditor.routingEnabled,
      }),
    });
    if (!response.ok) throw new Error((await response.text()).trim() || ('HTTP ' + response.status));
    const data = await response.json();
    for (const path of data.apps || []) {
      if (!tunnelEditor.apps.includes(path)) tunnelEditor.apps.push(path);
    }
    renderEditorApps();
  } catch (err) {
    showTunnelEditorStatus(err.message, true);
  } finally {
    setTunnelEditorBusy(false);
    $('tunnelEditorAddApp').focus();
  }
}

async function saveTunnelEditor() {
  if (!tunnelEditor || tunnelEditor.busy) return;
  const focused = document.activeElement;
  setTunnelEditorBusy(true);
  showTunnelEditorStatus(t('Saving tunnel…', 'Сохранение туннеля…'));
  let confirmReconnect = false;
  try {
    while (true) {
      const response = await fetch('/api/advanced/edit/save', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({
          name: tunnelEditor.name,
          newName: tunnelEditor.newName,
          config: tunnelEditor.config,
          expectedKey: tunnelEditor.publicKey,
          blockUntunneled: tunnelEditor.blockChecked,
          blockTouched: tunnelEditor.blockTouched,
          apps: tunnelEditor.apps,
          vpnOnly: tunnelEditor.vpnOnly,
          appRoutingDisabled: !tunnelEditor.routingEnabled,
          confirmReconnect,
        }),
      });
      if (response.status === 409 && !confirmReconnect &&
          response.headers.get('X-Kaskad-Confirm') === 'reconnect') {
        confirmReconnect = await openConfirmQuestion({
          title: t('Reconnect the VPN?', 'Переподключить VPN?'),
          message: t(
            'The VPN is connected. Saving this tunnel will reconnect it and interrupt current connections. Continue?',
            'VPN подключён. Сохранение переподключит его и оборвёт текущие соединения. Продолжить?'),
          okLabel: t('Save and reconnect', 'Сохранить и переподключить'),
        });
        if (!confirmReconnect) {
          showTunnelEditorStatus(t('Save canceled.', 'Сохранение отменено.'));
          return;
        }
        showTunnelEditorStatus(t('Saving tunnel…', 'Сохранение туннеля…'));
        continue;
      }
      if (!response.ok) throw new Error((await response.text()).trim() || ('HTTP ' + response.status));
      await closeTunnelEditor();
      return;
    }
  } catch (err) {
    showTunnelEditorStatus(err.message, true);
  } finally {
    setTunnelEditorBusy(false);
    focused?.focus({preventScroll: true});
  }
}
