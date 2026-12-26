'use strict';
const exitsBody = $('exitsBody');
let exitDrag = null;

function moveExitGhost(drag) {
  drag.ghost.style.transform = `translate(${drag.x - drag.grabDX}px, ${drag.y - drag.grabDY}px)`;
}

// placeExitGap moves the gap to the cursor: before or after the row under
// it, at the end when the cursor is below the last row, or at the start when
// it is above the first one.
function placeExitGap(drag) {
  const source = drag.source;
  const gap = drag.gap;
  const row = document.elementFromPoint(drag.x, drag.y)?.closest('[data-exit-id]');
  if (row && row !== source && exitsBody.contains(row)) {
    const bounds = row.getBoundingClientRect();
    const after = drag.y > bounds.top + bounds.height / 2;
    if (after) row.after(gap);
    else row.before(gap);
    drag.target = row;
    drag.after = after;
    return;
  }
  const bounds = exitsBody.getBoundingClientRect();
  if (drag.x < bounds.left || drag.x >= bounds.right) return;
  const rows = [...exitsBody.children].filter(child => child !== source && child.hasAttribute('data-exit-id'));
  const last = rows[rows.length - 1];
  if (last && drag.y > last.getBoundingClientRect().bottom) {
    last.after(gap);
    drag.target = last;
    drag.after = true;
    return;
  }
  const first = rows[0];
  if (first && drag.y < first.getBoundingClientRect().top) {
    first.before(gap);
    drag.target = first;
    drag.after = false;
  }
}

function scrollExitDrag(drag) {
  const bounds = contentScroller.getBoundingClientRect();
  const headerBottom = $('dashboardTabs').parentElement.getBoundingClientRect().bottom;
  const top = Math.max(bounds.top, headerBottom);
  if (drag.x >= bounds.left && drag.x < bounds.right && drag.y >= top && drag.y < bounds.bottom) {
    const scroll = contentScroller.scrollTop;
    if (drag.y < top + 24) contentScroller.scrollTop -= 8;
    else if (drag.y > bounds.bottom - 24) contentScroller.scrollTop += 8;
    if (contentScroller.scrollTop !== scroll) placeExitGap(drag);
  }
  drag.frame = requestAnimationFrame(() => scrollExitDrag(drag));
}

function clearExitDrag() {
  if (!exitDrag) return;
  const drag = exitDrag;
  exitDrag = null;
  cancelAnimationFrame(drag.frame);
  drag.ghost?.remove();
  drag.gap?.remove();
  // The source row was hidden for the live preview; show it again. A
  // re-render right after this rebuilds the list anyway.
  drag.source.classList.remove('exit-drag-source');
  if (exitsBody.hasPointerCapture(drag.pointerId)) exitsBody.releasePointerCapture(drag.pointerId);
}

// The ghost and the gap appear only after the pointer moves past the
// threshold, so an ordinary click never hides its row.
function materializeExitDrag(drag) {
  const source = drag.source;
  const rect = source.getBoundingClientRect();
  const ghost = source.cloneNode(true);
  ghost.classList.add('exit-drag-ghost');
  ghost.style.width = rect.width + 'px';
  document.body.appendChild(ghost);
  const gap = el('div', 'exit-drop-gap');
  gap.style.height = rect.height + 'px';
  source.before(gap);
  source.classList.add('exit-drag-source');
  drag.ghost = ghost;
  drag.gap = gap;
  drag.grabDX = drag.startX - rect.left;
  drag.grabDY = drag.startY - rect.top;
  moveExitGhost(drag);
  placeExitGap(drag);
}

exitsBody.addEventListener('pointerdown', (event) => {
  const source = event.target.closest('.exit-draggable');
  if (!source || exitDrag || !event.isPrimary || event.button !== 0 ||
      event.pointerType === 'touch' || event.target.closest('button')) return;
  exitDrag = {
    source, ghost: null, gap: null,
    pointerId: event.pointerId, startX: event.clientX, startY: event.clientY,
    grabDX: 0, grabDY: 0,
    x: event.clientX, y: event.clientY, frame: 0, target: null, after: false,
  };
  exitsBody.setPointerCapture(event.pointerId);
});

exitsBody.addEventListener('pointermove', (event) => {
  const drag = exitDrag;
  if (!drag || drag.pointerId !== event.pointerId) return;
  drag.x = event.clientX;
  drag.y = event.clientY;
  if (!drag.frame) {
    if (Math.abs(drag.y - drag.startY) < 4 && Math.abs(drag.x - drag.startX) < 4) return;
    materializeExitDrag(drag);
    drag.frame = requestAnimationFrame(() => scrollExitDrag(drag));
  } else {
    moveExitGhost(drag);
    placeExitGap(drag);
  }
});

function finishExitDrag(event) {
  const drag = exitDrag;
  if (!drag || (event && 'pointerId' in event && drag.pointerId !== event.pointerId)) return;
  let move;
  if (event?.type === 'pointerup' && drag.frame && state.exits.editable && !busy()) {
    drag.x = event.clientX;
    drag.y = event.clientY;
    moveExitGhost(drag);
    placeExitGap(drag);
    if (drag.target) {
      const id = Number(drag.source.dataset.exitId);
      const targetId = Number(drag.target.dataset.exitId);
      const from = state.exits.rows.findIndex(row => row.id === id);
      const to = state.exits.rows.findIndex(row => row.id === targetId);
      if (from >= 0 && to >= 0) {
        // The API expects the final index after the source row is removed.
        const gap = to + (drag.after ? 1 : 0);
        const index = gap > from ? gap - 1 : gap;
        if (index !== from) move = {id, index};
      }
    }
  }
  clearExitDrag();
  renderPending();
  if (move) run(() => post('/api/exits/reorder', move));
}

exitsBody.addEventListener('pointerup', finishExitDrag);
exitsBody.addEventListener('pointercancel', finishExitDrag);
exitsBody.addEventListener('lostpointercapture', finishExitDrag);
window.addEventListener('blur', finishExitDrag);
document.addEventListener('keydown', (event) => {
  if (exitDrag && event.key === 'Escape') {
    event.preventDefault();
    finishExitDrag();
  }
});

const appsBody = $('appsBody');
let appDrag = null;

// Rows of one container in display order, without the dragged row.
function appContainerRows(container, source) {
  const rows = [];
  for (const child of container.children) {
    if (child !== source && child.hasAttribute('data-app-path')) rows.push(child);
  }
  return rows;
}

function moveAppGhost(drag) {
  drag.ghost.style.transform = `translate(${drag.x - drag.grabDX}px, ${drag.y - drag.grabDY}px)`;
}

// placeAppGap moves the gap to the cursor: before or after the row under it,
// at the end when the cursor is below the last row of the container, or at
// the start when it is above the first one. Only rows of the dragged row's
// own container count: the loose list or one expanded group.
function placeAppGap(drag) {
  const source = drag.source;
  const container = drag.container;
  const gap = drag.gap;
  const row = document.elementFromPoint(drag.x, drag.y)?.closest('[data-app-path]');
  if (row && row !== source && appsBody.contains(row) &&
      row.dataset.appGroup === source.dataset.appGroup) {
    const bounds = row.getBoundingClientRect();
    const after = drag.y > bounds.top + bounds.height / 2;
    if (after) row.after(gap);
    else row.before(gap);
    drag.target = row;
    drag.after = after;
    return;
  }
  const bounds = container.getBoundingClientRect();
  if (drag.x < bounds.left || drag.x >= bounds.right) return;
  const rows = appContainerRows(container, source);
  const last = rows[rows.length - 1];
  if (last && drag.y > last.getBoundingClientRect().bottom) {
    last.after(gap);
    drag.target = last;
    drag.after = true;
    return;
  }
  const first = rows[0];
  if (first && drag.y < first.getBoundingClientRect().top) {
    first.before(gap);
    drag.target = first;
    drag.after = false;
  }
}

function scrollAppDrag(drag) {
  const bounds = contentScroller.getBoundingClientRect();
  const headerBottom = $('dashboardTabs').parentElement.getBoundingClientRect().bottom;
  const top = Math.max(bounds.top, headerBottom);
  if (drag.x >= bounds.left && drag.x < bounds.right && drag.y >= top && drag.y < bounds.bottom) {
    const scroll = contentScroller.scrollTop;
    if (drag.y < top + 24) contentScroller.scrollTop -= 8;
    else if (drag.y > bounds.bottom - 24) contentScroller.scrollTop += 8;
    if (contentScroller.scrollTop !== scroll) placeAppGap(drag);
  }
  drag.frame = requestAnimationFrame(() => scrollAppDrag(drag));
}

function clearAppDrag() {
  if (!appDrag) return;
  const drag = appDrag;
  appDrag = null;
  cancelAnimationFrame(drag.frame);
  drag.ghost?.remove();
  drag.gap?.remove();
  // The source row was hidden for the live preview; show it again. A
  // re-render right after this rebuilds the list anyway.
  drag.source.classList.remove('app-drag-source');
  if (appsBody.hasPointerCapture(drag.pointerId)) appsBody.releasePointerCapture(drag.pointerId);
}

// The ghost and the gap appear only after the pointer moves past the
// threshold, so an ordinary click never hides its row.
function materializeAppDrag(drag) {
  const source = drag.source;
  const rect = source.getBoundingClientRect();
  const ghost = source.cloneNode(true);
  ghost.classList.add('app-drag-ghost');
  ghost.style.width = rect.width + 'px';
  document.body.appendChild(ghost);
  const gap = el('div', 'app-drop-gap');
  gap.style.height = rect.height + 'px';
  source.before(gap);
  source.classList.add('app-drag-source');
  drag.ghost = ghost;
  drag.gap = gap;
  drag.container = source.parentElement;
  drag.grabDX = drag.startX - rect.left;
  drag.grabDY = drag.startY - rect.top;
  moveAppGhost(drag);
  placeAppGap(drag);
}

appsBody.addEventListener('pointerdown', (event) => {
  const source = event.target.closest('.app-draggable');
  if (!source || appDrag || !event.isPrimary || event.button !== 0 ||
      event.pointerType === 'touch' || event.target.closest('button')) return;
  appDrag = {
    source, ghost: null, gap: null, container: null,
    pointerId: event.pointerId, startX: event.clientX, startY: event.clientY,
    grabDX: 0, grabDY: 0,
    x: event.clientX, y: event.clientY, frame: 0, target: null, after: false,
  };
  appsBody.setPointerCapture(event.pointerId);
});

appsBody.addEventListener('pointermove', (event) => {
  const drag = appDrag;
  if (!drag || drag.pointerId !== event.pointerId) return;
  drag.x = event.clientX;
  drag.y = event.clientY;
  if (!drag.frame) {
    if (Math.abs(drag.y - drag.startY) < 4 && Math.abs(drag.x - drag.startX) < 4) return;
    materializeAppDrag(drag);
    drag.frame = requestAnimationFrame(() => scrollAppDrag(drag));
  } else {
    moveAppGhost(drag);
    placeAppGap(drag);
  }
});

function finishAppDrag(event) {
  const drag = appDrag;
  if (!drag || (event && 'pointerId' in event && drag.pointerId !== event.pointerId)) return;
  let move;
  if (event?.type === 'pointerup' && drag.frame && state.apps.editable && !busy()) {
    drag.x = event.clientX;
    drag.y = event.clientY;
    moveAppGhost(drag);
    placeAppGap(drag);
    if (drag.target) {
      const path = drag.source.dataset.appPath;
      const targetPath = drag.target.dataset.appPath;
      const from = state.apps.rows.findIndex(row => row.path === path);
      const to = state.apps.rows.findIndex(row => row.path === targetPath);
      if (from >= 0 && to >= 0) {
        // The API expects the final index after the source row is removed.
        const gap = to + (drag.after ? 1 : 0);
        const index = gap > from ? gap - 1 : gap;
        if (index !== from) move = {path, index};
      }
    }
  }
  clearAppDrag();
  renderPending();
  if (move) run(() => post('/api/apps/move', move));
}

appsBody.addEventListener('pointerup', finishAppDrag);
appsBody.addEventListener('pointercancel', finishAppDrag);
appsBody.addEventListener('lostpointercapture', finishAppDrag);
window.addEventListener('blur', finishAppDrag);
document.addEventListener('keydown', (event) => {
  if (appDrag && event.key === 'Escape') {
    event.preventDefault();
    finishAppDrag();
  }
});
