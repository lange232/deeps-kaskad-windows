# Frontend scripts

The dashboard is plain HTML, CSS and JavaScript embedded with `go:embed` from
`uiwails/assets`. There is no bundler, package manager or build step.

`index.html` loads the classic scripts in the order below. They share the
browser's global lexical scope (top-level `const`/`let`/`function` bindings are
visible to later classic scripts), so this order is part of the contract. Do not
wrap a file in an IIFE without explicitly exporting what later files use. Each
script runs in strict mode. `window_controls.js` is an ES module loaded last;
it sees the globals declared by the classic scripts.

| Order | File | Responsibility | Depends on (besides DOM) |
| --- | --- | --- | --- |
| head | `bootstrap.js` | Detect the tunnel-editor window and set its page class/language before CSS. | `location.search`; must run before stylesheets. |
| 1 | `state.js` | Global view/device/editor state, `$`, `closeSignIn`, `editingControl`. | DOM `signInDialog`, `signInPassword`. |
| 2 | `i18n.js` | `t()` and `setHint()` localization/accessibility helpers. | `state`, `document.documentElement.lang`. |
| 3 | `components.js` | `el`, inline icon set, icon/toggle buttons and `clear`. | `t`, `toggleStateText`. |
| 4 | `api.js` | `post()` fetch wrapper and `run()` error wrapper. | `uiError`, `apply`, `renderBanners` (called at runtime). |
| 5 | `format.js` | Status, session, handshake and exit label formatting. | `t`, `state`. |
| 6 | `navigation.js` | Sidebar/window controls, update badge, dashboard tabs, view switching, focus-preserving renders, log start/stop wrappers. | `state`, `t`, components; calls `startLog`/`stopLog`/`syncHeroTrafficMotion` at runtime. |
| 7 | `advanced.js` | Log polling helpers, driver labels, Advanced view rendering. | `state`, `t`, `$`, `setHint`, `post`, `renderPreserving` (runtime). |
| 8 | `dashboard.js` | Main view render, banners, primary tunnel picker, section shell. | All preceding helpers; section renderers from `sections.js` at runtime. |
| 9 | `account.js` | Account block/sign-in/sign-out, work-dialog busy/message helpers. | `state`, `t`, `post`; `renderAccount`/`renderPending` at runtime. |
| 10 | `apps_picker.js` | Installed-app application picker dialog. | `state`, `t`, `post`, `appIcon`, `renderPending`. |
| 11 | `devices_actions.js` | Device list requests, exit-order editing, device edit dialog and status labels. | `state`, `t`, `$`; `renderDevices`/`renderPending` at runtime. |
| 12 | `charts.js` | Hero traffic graph and 24-hour device traffic chart. | Hero SVG ids, `state`, `t`, `el`; called by `devices_view.js` and `app.js`. |
| 13 | `devices_view.js` | Device row rendering, selection animation and polling helpers. | `state`, `charts.js`, `devices_actions.js`, `renderPending`. |
| 14 | `drag.js` | Pointer drag-and-drop for exit and application rows. | `state`, `busy`, `post`; `renderPending` at runtime. |
| 15 | `sections.js` | Renderers for exits, subnets, routes and applications, including groups and the row menu. | All preceding helpers, `drag.js`, `state`. |
| 16 | `dialogs.js` | Confirmation, `vpn://` import and application-group/folder dialogs. | `state`, `t`, `post`, `renderPending`; confirmation helpers used by `actions.js`. |
| 17 | `route_editor.js` | Route selection editor and custom route form. | `state`, `t`, `post`, `renderPreserving`, `renderPending`. |
| 18 | `tunnel_editor.js` | Separate tunnel-editor window load/save/highlight/app picker. | `bootstrap.js` query, `post`, `t`, `$`. |
| 19 | `actions.js` | `data-action` dispatch table, button/form/dialog listeners. | All earlier function declarations and DOM elements; must load after them. |
| 20 | `app.js` | State application, revision/tunnel-view restoration, initial load and polling; starts either the editor or the main dashboard. | Everything above; must be the last classic script. |
| module | `window_controls.js` | Wails window controls (minimize/maximize/close) and maximize state events. | `bootstrap.js`, `state.js` (`$`), `navigation.js` (`renderWindowControls`), `api.js` (`run`), `/wails/runtime.js`. |

`visibilitychange` suspends periodic dashboard reads and discards late poll
results while the main WebView is hidden. On return, fetch state immediately,
resume the log from its cursor, and refresh devices only on the Devices page.
Keep explicit commands and the native tray and tunnel monitors independent.

## Styles

`index.html` loads `theme.css` first, then the inline styles that used to follow
it, split into files in their original cascade order: `base.css`, `layout.css`,
`dashboard.css`, `components.css`, `devices.css`, `controls.css`, `dialogs.css`,
`tabs.css`, `advanced.css`, `editor.css`, `apps.css`, `utilities.css`.
