# Kaskad on Windows

The client has one interface: the Wails/WebView2 dashboard. It requires the
Microsoft Edge WebView2 Runtime; the MSI checks for it and a direct launch
explains how to install it. Build notes and the runtime prerequisite are in
`README.md`. The interface exposes the local-tunnel dashboard, panel sign-in,
**Advanced** tunnel list with a profile editor (kill-switch and application
routing), log viewer and test-driver page.

Open **DEEPS KASKAD** from Start. Enter the HTTPS address of the panel and
sign in with a regular panel account. The first sign-in with Windows
administrator privileges creates or reuses this PC's server configuration.
If its local tunnel is missing, the client imports it without overwriting
existing tunnels. If initial setup could not complete, use **Set up this PC**
to retry. The local configuration page is titled after its tunnel, named after
the panel's short name (`panel` for `panel.example.org`). Its public key
identifies it even after a rename. **Connect / Disconnect** on that page controls the local VPN;
signing in does not connect automatically, and **Edit** opens the profile
editor.

Use **Applications** between this PC and **Devices** to choose applications
for split or VPN-only routing, switch each application on or off, and add
several applications from the running list or the Start menu. Use **Devices**
for the other server configurations and traffic history. Use **Advanced** for manual tunnel
imports, the original tunnel editor, logs, and every other tunnel; this PC's
configuration is not repeated there.

On the local configuration page, **Internet exits** slides in without opening
another window. To reorder exits, drag their handles (or select a row and
press Ctrl+Up/Down). Click a row's pin or press Space to pin it; do the same
again to return to automatic selection. **Save** submits only the changed
priority and pin. The current exit is displayed separately from the draft.

The client uses Windows' trusted certificates; HTTPS verification remains
enabled. A panel with a self-signed certificate requires a trust anchor
installed and verified separately. The password is not saved. The session
token and the stable device identifier are protected by Windows DPAPI.

The configuration selector identifies the server-side target for exit
priority, pinning, subnet switches, statistics, enable/disable, and deletion.
These operations do not download a `.conf`, rewrite local settings, or
restart the tunnel. Server-side deletion does not remove the local copy.

An internet-enabled profile already sends the default IPv4 route through
the tunnel. On a subnet-only profile, enabling a subnet on the server does
not create a missing client route or update local DNS. Traffic for a newly
enabled subnet must already be covered by the local profile to use it.

With **Selected apps only**, the panel's SOCKS5 proxy stays reachable without
a manual route: when `/api/me` reports `socks` for this PC's configuration, the
client adds the proxy's host address to the shared subnets before connecting.
The proxy listens on the panel gateway (`10.80.0.1` by default); the port is
not part of the API and is not needed for routing. As with panel subnets, that
address is then open to every application, not only the selected ones.

## Routes through VPN

**Routes through VPN** on the local configuration page chooses what the local profile sends through
the tunnel. The panel serves curated presets from `GET /api/me/presets`
(Telegram, Claude, Cloudflare and presets added by the panel administrator);
the panel does not route these prefixes itself. Turning the full tunnel off
writes only the selected prefixes into the profile's `AllowedIPs`: selected
presets plus your own groups with a local name and icon, all stored in the
client settings rather than on the panel.

The catalogue and its icons are cached, so the list still opens offline;
the client revalidates it with `ETag` when the panel is reachable. A selected
preset that is no longer available stays visible until you clear it. The client
shows PNG and SVG icons supplied by the panel, with a built-in symbol when artwork
is unavailable. Applying routes rewrites the local profile, so
the tunnel must be stopped: a running VPN is reconnected after a warning, and
current connections drop. The full-tunnel mode restores the original
`AllowedIPs`. Split mode removes `0.0.0.0/0`, which also turns off the
"block untunneled traffic" firewall; returning to the full tunnel restores it.

The Windows client does not call the Android update endpoint or the public
panel monitoring endpoints.

The MSI upgrades only the DEEPS KASKAD installer family, including the
previous previews with temporary 3.1.x version numbers. It installs to
`C:\Program Files\DEEPS KASKAD`, keeps profiles in
`C:\Program Files\AmneziaWG\Data`, and replaces the preview driver with
`DEEPSKASKADSplit`. Disconnect any
active tunnel and quit the old client before installing. The client uses
the branded Android launcher icon (`icon/deeps-kaskad.ico`,
converted from `deeps-kaskad-awg`'s `mipmap-xxxhdpi/ic_launcher.webp`) and the
same graphite and peach theme.
