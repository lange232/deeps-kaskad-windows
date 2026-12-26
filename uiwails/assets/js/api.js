'use strict';
async function post(path, body, options = {}) {
  uiError = '';
  const response = await fetch(path, {
    method: 'POST',
    headers: {'Content-Type': 'application/json'},
    body: body ? JSON.stringify(body) : '',
    signal: options.signal,
  });
  if (response.status === 204) return;
  if (!response.ok) {
    throw new Error((await response.text()).trim() || ('HTTP ' + response.status));
  }
  const next = await response.json();
  if (!options.signal?.aborted) apply(next);
  return next;
}

function run(action) {
  try {
    const result = action();
    if (result && typeof result.catch === 'function') {
      result.catch((err) => {
        uiError = err.message;
        renderBanners();
      });
    }
  } catch (err) {
    uiError = err.message;
    renderBanners();
  }
}
