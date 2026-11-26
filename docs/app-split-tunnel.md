# Windows app exclusions

## Driver sources

The driver is installed under an independent file and service name. The package is pinned to the same
[Mullvad binary revision](https://github.com/mullvad/mullvadvpn-app-binaries/tree/ff0e3746c89a04314377cffeb52faaa976413a69)
used by the AmneziaVPN 1.2.5.0 driver recipe. The script checks the SHA-256 of
each file. This checks the downloaded bytes, not whether Windows will trust
or load the driver. There is no 32-bit x86 package at that revision. The
[corresponding source](https://github.com/mullvad/win-split-tunnel/tree/198ecde6e8cf547a01810b9ae87cefba562f7f99)
offers MPL-2.0 or GPL-3.0-or-later. Before redistribution, include the required
license notices and make the corresponding source available under the license
chosen for distribution.

## Integration and limitations

- In the GUI, disconnect the tunnel, choose **Edit**, and open **Excluded apps**.
  The panel profile also offers **Apps outside the VPN** on its main page.
  Paths are stored in the encrypted profile and are not included in exported WireGuard configs.
- App exclusions require a full IPv4 tunnel with one peer, automatic routes,
  and **Block untunneled traffic** enabled. Disable app exclusions to switch
  that profile to selected routes.
- The x64 MSI provides the driver as `DEEPSKASKADSplit.sys` (service
  `DEEPSKASKADSplit`). It starts when a tunnel with app exclusions is activated.
- Wintun is bundled from [Wintun 0.14.1](https://www.wintun.net/); see the
  bundled Wintun license.

Windows can resolve DNS through its shared system cache on behalf of multiple
apps. An excluded app's direct connection does not necessarily imply direct DNS traffic.
