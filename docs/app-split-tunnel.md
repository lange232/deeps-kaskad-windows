# Windows app exclusions

## Driver sources

The driver is installed under an independent file and service name. The package is pinned to the
[Mullvad binary revision](https://github.com/mullvad/mullvadvpn-app-binaries/tree/48ee0bab6ca6f12ca7ab745cd7af1ac22cabe6fd)
used by Mullvad VPN 2026.6, which ships win-split-tunnel 1.3.0.0. The script checks the SHA-256 of
each file. This checks the downloaded bytes, not whether Windows will trust
or load the driver. There is no 32-bit x86 package at that revision. The
[corresponding source](https://github.com/mullvad/win-split-tunnel/tree/0a0eb97f67d1dbcb3d08bda66d3b24f465d95475)
offers MPL-2.0 or GPL-3.0-or-later. Before redistribution, include the required
license notices and make the corresponding source available under the license
chosen for distribution.

## Integration and limitations

- In the GUI, open **Applications**, choose **Add apps…**, and switch on
  **Enable app routing**. The profile editor keeps the same list under
  **Excluded apps**.
  The panel profile also offers **Apps outside the VPN** on its main page.
  Paths are stored in the encrypted profile and are not included in exported WireGuard configs.
- App exclusions require a full IPv4 tunnel with one peer, automatic routes,
  and **Block untunneled traffic** enabled. Disable app exclusions to switch
  that profile to selected routes.
- The x64 MSI provides the driver as `DEEPSKASKADSplit.sys` (service
  `DEEPSKASKADSplit`). It starts when a tunnel with app exclusions is activated.
- The client passes DEEPS KASKAD's own Windows Filtering Platform sublayer IDs
  to the 1.3 driver. The driver still uses the shared `MULLVADSPLITTUNNEL`
  device name, so the check for conflicting VPN services remains in place.
- Wintun is bundled from [Wintun 0.14.1](https://www.wintun.net/); see the
  bundled Wintun license.

Windows can resolve DNS through its shared system cache on behalf of multiple
apps. An excluded app's direct connection does not necessarily imply direct DNS traffic.
