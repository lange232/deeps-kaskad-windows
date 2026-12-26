'use strict';
function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined && text !== null) node.textContent = text;
  return node;
}

// Compact line icons; the button keeps the words for screen readers.
const icons = {
  plus: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 3v10M3 8h10"/></svg>',
  folderPlus: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M2.2 4.3h4l1.1 1.4h6.5v7H2.2z"/><path d="M8 7.5v4M6 9.5h4"/></svg>',
  check: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3 8.5 6.5 12 13 4.5"/></svg>',
  pencil: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M11.2 2.6 13.4 4.8 5.2 13H3v-2.2z"/></svg>',
  trash: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3 4.5h10M6.5 4.5V3h3v1.5M4.7 4.5l.5 8.5h5.6l.5-8.5M6.8 7v3.5M9.2 7v3.5"/></svg>',
  more: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3 8h.1M8 8h.1M13 8h.1" stroke-width="2.4"/></svg>',
  pin: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 14s4.5-4.3 4.5-7A4.5 4.5 0 0 0 3.5 7C3.5 9.7 8 14 8 14z"/><circle cx="8" cy="6.9" r="1.6"/></svg>',
  chart: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3 13V9M6.3 13V5M9.7 13V7.5M13 13V3.5"/></svg>',
  import: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 2.5v7M5 7l3 3 3-3M3 13h10"/></svg>',
  export: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 10.5v-7M5 6l3-3 3 3M3 13h10"/></svg>',
  copy: '<svg viewBox="0 0 16 16" aria-hidden="true"><rect x="5.5" y="5.5" width="7" height="7" rx="1"/><path d="M10.5 5.5v-2h-7v7h2"/></svg>',
  save: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3 3h7.5L13 5.5V13H3z"/><path d="M5.5 3v3h5V3M5.5 13V9h5v4"/></svg>',
  chevron: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M6 4l4 4-4 4"/></svg>',
  play: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M6 4.6 11 8l-5 3.4z"/></svg>',
  stop: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M5.6 5.6h4.8v4.8H5.6z"/></svg>',
  link: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M6.6 9.4 9.4 6.6"/><path d="M7.3 5.2 8.5 4a2.5 2.5 0 0 1 3.5 3.5l-1.2 1.2M8.7 10.8 7.5 12A2.5 2.5 0 0 1 4 8.5l1.2-1.2"/></svg>',
  refresh: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M13 8a5 5 0 1 1-1.7-3.8M13 2.6V5.2h-2.6"/></svg>',
  user: '<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="5.4" r="2.6"/><path d="M3.4 13.2c.6-2.5 2.4-3.8 4.6-3.8s4 1.3 4.6 3.8"/></svg>',
};

function paintIcon(button, name, label) {
  button.innerHTML = icons[name];
  button.setAttribute('aria-label', label);
  button.title = label;
  return button;
}

function iconButton(name, label, classes) {
  const button = el('button', 'icon' + (classes ? ' ' + classes : ''));
  return paintIcon(button, name, label);
}

function toggleStateText(value) {
  if (value === 'mixed') return t('Mixed', 'Частично');
  return value ? t('On', 'Вкл.') : t('Off', 'Выкл.');
}

function toggleButton(action, label, value, {disabled = false, group = false, pending = false} = {}) {
  const button = el('button', 'toggle');
  button.type = 'button';
  button.dataset.action = action;
  button.disabled = disabled;
  // A group is a pressed button: the switch role has no mixed state.
  if (!group) button.setAttribute('role', 'switch');
  button.setAttribute(group ? 'aria-pressed' : 'aria-checked', value === 'mixed' ? value : String(!!value));
  button.setAttribute('aria-label', label);
  button.title = label + ' · ' + toggleStateText(value);
  if (pending) {
    const change = t('Pending change', 'Будет изменено');
    const marker = el('span', 'toggle-pending');
    marker.setAttribute('aria-hidden', 'true');
    button.appendChild(marker);
    button.title += ' · ' + change;
    button.setAttribute('aria-description', change);
  }
  return button;
}

function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
