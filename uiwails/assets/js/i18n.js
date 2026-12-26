'use strict';
function t(en, ru) {
  return (state?.language ?? document.documentElement.lang) === 'ru' ? ru : en;
}

// The tooltip is drawn with CSS, so screen readers need the text as a label.
function setHint(id, text) {
  const node = $(id);
  if (!node) return;
  node.dataset.tip = text;
  node.setAttribute('aria-label', text);
}
