# DEEPS KASKAD for Windows

An independent Windows x64 client for the DEEPS KASKAD panel, based on AmneziaWG and Wintun. It includes account and device screens, server-managed exits and subnets, manual tunnels, and Windows app exclusions.

## Build an MSI on Linux

Use Go 1.25 or newer, the x64 MinGW GCC/binutils toolchain, `wixl`, `msitools`, `rsvg-convert`, Python 3 with Pillow, `curl` and `unzip`. On Debian/Ubuntu the relevant packages include `gcc-mingw-w64-x86-64`, `wixl`, `librsvg2-bin` and `python3-pil`.

```sh
make test
make msi
```

On Debian/Ubuntu the packaged binutils need the host preprocessor and
MinGW headers for the resource compiler:

```sh
WINDRES_CPP=cpp WINDRES_INCLUDE=/usr/share/mingw-w64/include make msi
```

The build downloads checksum-verified Wintun and split-tunnel driver assets into `.distfiles/`. The MSI is written to `dist/deeps-kaskad-<version>-x64.msi`. No adjacent source checkouts, VM access, signing keys or panel credentials are required. Tool locations can be supplied through `GO`, `WINDRES`, `WIXL` and `RSVG_CONVERT`; `WINDRES_CPP` and `WINDRES_INCLUDE` are available for separately installed MinGW binutils and headers.

See [Kaskad on Windows](docs/kaskad.md) and [Windows app exclusions](docs/app-split-tunnel.md) for details.

**Advanced** expands in the sidebar: the tunnel list and **Log** live under it, while the content area shows only the selected tunnel or the log. The selected tunnel has a details panel and actions; the log is a dark read-only view with copy and save. The manual tunnel editor and file pickers remain native Windows dialogs.

## Upgrading from a preview

Disconnect the VPN and exit the old client from the system tray. Install the new MSI, then open **DEEPS KASKAD** from Start. Version **0.3.0** starts the independent version series; its MSI explicitly upgrades previews **3.1.1–3.1.5**. It installs to `C:\Program Files\DEEPS KASKAD`, removes the preview's manager service and keeps the existing profile store (`C:\Program Files\AmneziaWG\Data`), account session and app-exclusion settings. Do not uninstall the vanilla AmneziaWG client for this migration. Both clients share the `AmneziaWGManager` service and the profile store, so do not run them at the same time.

## Upstream and licenses

- The client retains the [AmneziaWG Windows Client](https://github.com/amnezia-vpn/amneziawg-windows-client) history through `800416d`. This is not an official Amnezia build. The upstream release workflows are not used.
- The modified Windows tunnel module is included as source under [`third_party/amneziawg-windows`](third_party/amneziawg-windows/README.md), based on [AmneziaWG Windows](https://github.com/amnezia-vpn/amneziawg-windows/tree/e90531d15802cb976773f3b63443bc281f738ca3). Its upstream Go import name is retained for compatibility.
- Client license: [COPYING](COPYING). Wintun and the Mullvad driver retain their own licenses, bundled with the MSI. See the [driver source and license](docs/app-split-tunnel.md#driver-sources).
