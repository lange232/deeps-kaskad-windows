# DEEPS KASKAD for Windows

An independent Windows x64 client for the DEEPS KASKAD panel, based on AmneziaWG and Wintun. It includes account and device screens, server-managed exits and subnets, manual tunnels, and Windows app exclusions.

## Build an MSI on Linux

Use Go 1.26 or newer, the x64 MinGW GCC/binutils toolchain, `wixl`, `msitools`, `rsvg-convert`, Python 3 with Pillow, `curl` and `unzip`. On Debian/Ubuntu the relevant packages include `gcc-mingw-w64-x86-64`, `wixl`, `librsvg2-bin` and `python3-pil`.

```sh
make test
make msi
```

`make test` runs the panel API client tests, the update check coordination and
the portable UI packages (`tunnelfiles`, `provision`, `confedit`,
`uiwails/dashboard`, `uiwails/windowstate`) on Linux. The Wails host itself is
Windows-only and is covered by the Windows build.

On Debian/Ubuntu the packaged binutils need the host preprocessor and
MinGW headers for the resource compiler:

```sh
WINDRES_CPP=cpp WINDRES_INCLUDE=/usr/share/mingw-w64/include make msi
```

The build downloads checksum-verified Wintun and split-tunnel driver assets into `.distfiles/`. The signed IVPN driver and its corresponding source archive are in `installer/app-route-driver/`; `make msi` verifies and packages both. See [Selected apps through VPN](docs/app-vpn-driver.md). The MSI is written to `dist/deeps-kaskad-<version>-x64.msi`. No adjacent source checkouts, VM access, signing keys or panel credentials are required. Tool locations can be supplied through `GO`, `WINDRES`, `WIXL` and `RSVG_CONVERT`; `WINDRES_CPP` and `WINDRES_INCLUDE` are available for separately installed MinGW binutils and headers.

### Development releases

Development releases use semantic versions with a `-dev.N` suffix, for example
`0.8.0-dev.1` and tag `v0.8.0-dev.1`. Windows Installer compares only three
version fields, so the MSI version encodes the patch and dev number in the
third field: `X.Y.Z-dev.N` becomes `X.Y.(Z*100+N)` and stable `X.Y.Z` becomes
`X.Y.(Z*100+99)`. `N` is limited to `1..98`; major and minor are limited to
`255`, and patch to `654` (Windows Installer fields are `255.255.65535`).
For example, `0.8.0-dev.1` builds as `0.8.1` and `0.8.0` as `0.8.99`, so dev
builds upgrade one another, the matching stable release upgrades them, and
older builds cannot downgrade newer ones. The full version stays in the client,
file name, release title and notes.

Push a matching tag to run the `release` workflow. Dev tags are published as
GitHub pre-releases (`--prerelease --latest=false`) and are ignored by the
stable client update check. A dev client queries the first page of the GitHub
releases list (`per_page=100`, no pagination beyond that page), accepts only
stable releases without the pre-release flag and dev tags with it, and offers
the highest semantic version above its own. This includes newer dev builds,
another dev base version, and the matching stable release; after installing a
stable release the client returns to the stable channel. Manual workflow runs
must use an existing tag and a source ref at that tag's commit. Release notes,
when present, live in `docs/release-notes/<tag>.md`.

See [Kaskad on Windows](docs/kaskad.md), [Windows app exclusions](docs/app-split-tunnel.md) and the [panel HTTP API](https://github.com/lange232/deeps-kaskad/blob/main/docs/API.md) for details.

## Interface

The client has a single interface: the Wails dashboard. It covers the local
tunnel case: panel sign-in, **Set up this PC**, internet exits, subnets, routes
through the VPN, applications, and the **Advanced** section with the tunnel
list, profile editor (kill-switch and application routing picker included), log
viewer and test driver page. Closing the window hides it to the tray; a second
launch raises the existing window. The frontend is plain HTML/CSS/JS embedded in
the executable, so no Node or npm is needed and the MSI contains no extra web
assets.

The interface requires the **Microsoft Edge WebView2 Runtime** (Evergreen).
Windows 10/11 normally ships it with Microsoft Edge. The MSI checks for the
runtime before installing or upgrading and shows the download address when it is
missing; the MSI does not bundle a bootstrapper. A direct launch without the
runtime shows the same address and exits instead of starting an incomplete
window. Install the Evergreen runtime from
<https://developer.microsoft.com/microsoft-edge/webview2/> and start the client
again.

**Advanced** expands in the sidebar: the tunnel list and **Log** live under it, while the content area shows only the selected tunnel or the log. The selected tunnel has a details panel and actions; the log is a dark read-only view with copy and save. The manual tunnel editor opens in its own window with syntax highlighting; file pickers remain native Windows dialogs.

## Upgrading from a preview

Disconnect the VPN and exit the old client from the system tray. Install the new MSI, then open **DEEPS KASKAD** from Start. If `%ProgramFiles%\DEEPS KASKAD\Data` does not exist, the client copies legacy profiles and app routing rules into it. If that directory already exists, no profiles are imported, even if it is empty. The account session and language preference are copied to `HKCU\Software\DEEPS KASKAD` only if their new registry values are missing. The original profiles and settings remain in place. Administrator policies are configured separately under `HKLM\Software\DEEPS KASKAD`.

The client checks [GitHub Releases](https://github.com/lange232/deeps-kaskad-windows/releases)
once at startup. When a newer stable release is available, the title-bar icon
opens **About DEEPS KASKAD** with the release notes and Windows x64 MSI options.
You can also open **About DEEPS KASKAD** from the tray and check again manually.
**Download and install** verifies the MSI against GitHub's SHA-256 digest
before opening Windows Installer. Downloads and installations require user action.

## Upstream and licenses

- The client retains the [AmneziaWG Windows Client](https://github.com/amnezia-vpn/amneziawg-windows-client) history through `800416d`. This is not an official Amnezia build. The upstream release workflows are not used.
- The modified Windows tunnel module is included as source under [`third_party/amneziawg-windows`](third_party/amneziawg-windows/README.md), based on [AmneziaWG Windows](https://github.com/amnezia-vpn/amneziawg-windows/tree/e90531d15802cb976773f3b63443bc281f738ca3). Its upstream Go import name is retained for compatibility.
- Client license: [COPYING](COPYING). Wintun and the Mullvad driver retain their own licenses, bundled with the MSI. See the [driver source and license](docs/app-split-tunnel.md#driver-sources).
