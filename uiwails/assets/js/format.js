'use strict';
function statusText(token) {
  switch (token) {
    case 'connected': return t('Connected', 'Подключено');
    case 'connecting': return t('Connecting…', 'Подключение…');
    case 'disconnecting': return t('Disconnecting…', 'Отключение…');
    case 'disconnected': return t('Disconnected', 'Отключено');
    case 'error': return t('Connection error', 'Ошибка соединения');
    default: return t('Status unavailable', 'Статус недоступен');
  }
}

function sessionText() {
  if (!state.signedIn) return t('Not signed in', 'Вход не выполнен');
  if (!state.expiresAt) return t('Session expiry unknown', 'Срок сеанса неизвестен');
  const when = new Date(state.expiresAt * 1000);
  return t('Session until ', 'Сеанс до ') + when.toLocaleString(state.language === 'ru' ? 'ru-RU' : 'en-GB', {day:'2-digit', month:'2-digit', hour:'2-digit', minute:'2-digit'});
}

function handshakeText() {
  const value = state.primary.handshake || 0;
  if (value <= 0) return t('Last handshake: —', 'Последний обмен: —');
  const when = new Date(value * 1000);
  return t('Last handshake: ', 'Последний обмен: ') + when.toLocaleString(state.language === 'ru' ? 'ru-RU' : 'en-GB');
}

function exitStatusLabel(status) {
  switch (status) {
    case 'alive': return t('available', 'доступен');
    case 'degraded': return t('degraded', 'нестабильный');
    case 'down': return t('offline', 'недоступен');
    default: return t('status unavailable', 'статус неизвестен');
  }
}

function exitMeta(row) {
  const parts = [];
  if (row.country) parts.push(row.country);
  if (row.status === 'alive' && typeof row.rttMs === 'number') {
    parts.push(Math.round(row.rttMs) + t(' ms', ' мс'));
  } else {
    parts.push(exitStatusLabel(row.status));
  }
  if (row.current) parts.push(t('Active', 'Активный'));
  if (row.pin === 'pinned') parts.push(t('Pinned', 'Закреплён'));
  if (row.pin === 'willPin') parts.push(t('Will be pinned', 'Будет закреплён'));
  if (row.pin === 'willUnpin') parts.push(t('Will be unpinned', 'Будет откреплён'));
  return parts.join(' · ');
}

function busy() { return !!state.busy; }

function stateDotClass(token) {
  if (token === 'connected') return 'on';
  if (token === 'connecting' || token === 'disconnecting') return 'progress';
  if (token === 'error') return 'down';
  return '';
}

function tunnelDisplayState(tunnel) {
  return tunnel.failed ? 'error' : tunnel.state;
}
