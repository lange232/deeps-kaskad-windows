'use strict';

const $ = (id) => document.getElementById(id);
let state = null;
let selectedDevice = 0;
let pendingDeviceAnimation = 0;
let deviceAnimating = false;
let deviceRenderQueued = false;
let devicesCache = null;
let devicesRequest = null;
let devicesError = '';
let deviceTask = null;
let deviceEdit = null;
let deviceTraffic = null;
let deviceExitEditor = null;
let trafficLoadToken = 0;
let uiError = '';
let editor = null; // {split, presets:Set, custom:[{name,icon,prefixes,disabled,shareApps}], editing}
let pendingRender = false;
let view = 'dashboard';
let advancedTab = 'tunnels';
let dashboardTab = '';
try {
  if (sessionStorage.getItem('deeps.view') === 'advanced') view = 'advanced';
  dashboardTab = sessionStorage.getItem('deeps.dashboardTab') || '';
  const storedTab = sessionStorage.getItem('deeps.advancedTab');
  if (storedTab === 'log' || storedTab === 'driver' || storedTab === 'tunnels') advancedTab = storedTab;
} catch (_) {
  // sessionStorage can be unavailable; the defaults are still correct.
}
let logCursor = 'all';
let logLines = [];
let logTimer = 0;
let logRequest = null;
let driverOpened = false;
let navSignature = '';
let advancedSignature = '';
let stateSignature = '';
let tunnelEditor = null;
let groupEditor = null; // {original, name, apps:Set, pending:Map}
let folderScan = null; // {folder, apps, selected:Set}
const expandedGroups = new Set();
let signInTouched = false;
let signInAbort = null;
let signOutPending = false;

function closeSignIn() {
  const controller = signInAbort;
  signInAbort = null;
  controller?.abort();
  $('signInPassword').value = '';
  $('signInDialog').close();
}

function editingControl() {
  const active = document.activeElement;
  return !!appMenuTrigger || !!exitDrag || !!appDrag ||
    (!!active && ['SELECT', 'INPUT', 'TEXTAREA'].includes(active.tagName));
}
