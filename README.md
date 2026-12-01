# DEEPS KASKAD for Windows

An independent Windows x64 client for the DEEPS KASKAD panel, based on AmneziaWG and Wintun. It includes account and device screens, server-managed exits and subnets, manual tunnels, and Windows app exclusions.

## Build an MSI on Linux

Use Go 1.26 or newer, the x64 MinGW GCC/binutils toolchain, `wixl`, `msitools`, `rsvg-convert`, Python 3 with Pillow, `curl` and `unzip`. On Debian/Ubuntu the relevant packages include `gcc-mingw-w64-x86-64`, `wixl`, `librsvg2-bin` and `python3-pil`.

```sh
make test
make msi
```

`make test` runs the panel API client tests and the portable UI packages
(`tunnelfiles`, `provision`, `confedit`, `uiwails/dashboard`,
`uiwails/windowstate`) on Linux. The Wails host itself is Windows-only and is
covered by the Windows build.

On Debian/Ubuntu the packaged binutils need the host preprocessor and
MinGW headers for the resource compiler:

```sh
WINDRES_CPP=cpp WINDRES_INCLUDE=/usr/share/mingw-w64/include make msi
```

The build downloads checksum-verified Wintun and split-tunnel driver assets into `.distfiles/`. The experimental VPN-only driver image is checked in at `installer/app-vpn-driver/mullvad-split-tunnel.sys` and verified by SHA-256 during `make msi`; see [Selected apps through VPN](docs/app-vpn-driver.md). The MSI is written to `dist/deeps-kaskad-<version>-x64.msi`. No adjacent source checkouts, VM access, signing keys or panel credentials are required. Tool locations can be supplied through `GO`, `WINDRES`, `WIXL` and `RSVG_CONVERT`; `WINDRES_CPP` and `WINDRES_INCLUDE` are available for separately installed MinGW binutils and headers.

See [Kaskad on Windows](docs/kaskad.md) and [Windows app exclusions](docs/app-split-tunnel.md) for details.

## Interfaces

Wails is the default interface. The classic native Windows interface remains
available as a fallback for at least one release:

```sh
reg add "HKCU\Software\DEEPS KASKAD" /v UI /t REG_SZ /d walk /f
```

`native` is accepted as another name for `walk`. Remove the value to return to
the Wails interface:

```sh
reg delete "HKCU\Software\DEEPS KASKAD" /v UI /f
```

The Wails dashboard covers the local-tunnel case: panel sign-in, **Set up this
PC**, internet exits, subnets, routes through the VPN, applications, and the
**Advanced** section with the tunnel list, profile editor (kill-switch and
application routing picker included), log viewer and test driver page. Closing
the window hides it to the tray; a second launch raises the existing window.
The frontend is plain HTML/CSS/JS embedded in the executable, so no Node or npm
is needed and the MSI contains no extra web assets.

The Wails interface requires the **Microsoft Edge WebView2 Runtime**
(Evergreen). Windows 10/11 normally ships it with Microsoft Edge. The MSI does
not bundle a bootstrapper. If the runtime is missing, the client automatically
starts the classic interface instead and shows a one-time bilingual notice with
<https://developer.microsoft.com/microsoft-edge/webview2/>. Install the
Evergreen runtime and start the client again to use Wails. The classic
interface has no additional runtime prerequisite.

**Advanced** expands in the sidebar: the tunnel list and **Log** live under it, while the content area shows only the selected tunnel or the log. The selected tunnel has a details panel and actions; the log is a dark read-only view with copy and save. The manual tunnel editor and file pickers remain native Windows dialogs.

## Upgrading from a preview

Disconnect the VPN and exit the old client from the system tray. Install the new MSI, then open **DEEPS KASKAD** from Start. If `%ProgramFiles%\DEEPS KASKAD\Data` does not exist, the client copies legacy profiles and app routing rules into it. If that directory already exists, no profiles are imported, even if it is empty. The account session and language preference are copied to `HKCU\Software\DEEPS KASKAD` only if their new registry values are missing. The original profiles and settings remain in place. Administrator policies are configured separately under `HKLM\Software\DEEPS KASKAD`.

The client does not check for or install updates automatically. New installers are available on [GitHub Releases](https://github.com/lange232/deeps-kaskad-windows/releases).

## Upstream and licenses

- The client retains the [AmneziaWG Windows Client](https://github.com/amnezia-vpn/amneziawg-windows-client) history through `800416d`. This is not an official Amnezia build. The upstream release workflows are not used.
- The modified Windows tunnel module is included as source under [`third_party/amneziawg-windows`](third_party/amneziawg-windows/README.md), based on [AmneziaWG Windows](https://github.com/amnezia-vpn/amneziawg-windows/tree/e90531d15802cb976773f3b63443bc281f738ca3). Its upstream Go import name is retained for compatibility.
- Client license: [COPYING](COPYING). Wintun and the Mullvad driver retain their own licenses, bundled with the MSI. See the [driver source and license](docs/app-split-tunnel.md#driver-sources).
