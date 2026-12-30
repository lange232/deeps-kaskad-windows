# Building DEEPS KASKAD for Windows x64

Run these commands from the repository root on Linux. Use Go 1.26 or newer,
GNU Make, Bash, Git, x64 MinGW GCC and binutils, `wixl`, `msitools`,
`rsvg-convert`, Python 3 with Pillow, `curl`, `sha256sum` and `unzip`.
See the [README](../README.md#build-an-msi-on-linux) for Debian/Ubuntu
package names and tool overrides. The Wails frontend is embedded in the EXE.

## Test and build

```sh
make test
```

The [Makefile](../Makefile) runs ten portable packages, including the panel
client, profile editor, update checks and dashboard logic. It uses `.deps/`
for the Go build cache and GOPATH. To check the Windows build and compile
the tunnel tests, use the same caches in a subshell:

```sh
(
  set -e
  export GOWORK=off GOPATH="$PWD/.deps/gopath" GOCACHE="$PWD/.deps/gocache"
  export GOOS=windows GOARCH=amd64 CGO_ENABLED=0
  go build -mod=readonly -buildvcs=false ./...
  mkdir -p .deps/windows-tests
  go test -mod=readonly -c -o .deps/windows-tests/ \
    ./version github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/...
)
```

The tunnel is a separate Go module. The explicit import path follows the
local `replace` in [go.mod](../go.mod) and includes its subpackages.
`-c` produces test executables without running them. On Windows,
`version.test.exe -test.run '^TestTunnelStartupMessage$' -test.v` checks
the client version in the startup message. Reserve `TestWintunOrdering`
for an isolated Windows host with Wintun and administrator rights: it
creates an adapter, assigns an address and sets a route for `10.82.31.0/24`.

## Package and run

```sh
make msi
```

If MinGW binutils need the system preprocessor and separate headers, use:

```sh
WINDRES_CPP=cpp WINDRES_INCLUDE=/usr/share/mingw-w64/include make msi
```

The [packaging script](../installer/build-kaskad-msi.sh) reads `Number`
from [version/version.go](../version/version.go), verifies downloaded assets
in `.distfiles/` and checks the signed IVPN driver and source archive in
`installer/app-route-driver/`. `Number` is either `X.Y.Z` or `X.Y.Z-dev.N`.
The MSI uses the numeric version `X.Y.(Z*100+99)` for stable builds and
`X.Y.(Z*100+N)` for dev builds (`N` from 1 to 98); the full version is used in
the executable string resources and the file name. `make test` checks this
mapping and its limits with `installer/kaskad-version_test.sh`.

It builds the GUI executable with Windows resources, runs `wixl`, then updates
the MSI file versions and upgrade properties with `msibuild`. The final output
is `dist/deeps-kaskad-<version>-x64.msi` and the script prints its SHA-256
digest. Dev tags such as `v0.8.0-dev.1` are published as GitHub pre-releases
and are not offered to stable clients.

On Windows x64, install the Microsoft Edge WebView2 Evergreen Runtime if
needed, install the MSI and open **DEEPS KASKAD** from Start. Closing the
window hides it in the tray. Use the tray menu to exit.

## Upstream baselines

| Source | Revision | Local changes |
| --- | --- | --- |
| [Windows client](https://github.com/amnezia-vpn/amneziawg-windows-client/tree/800416d673d83ed90ede02ca2ccd3683fe107d12) | `800416d` | Wails dashboard, panel accounts and profiles, tray, manager service and command protocol, updates and MSI packaging. |
| [Windows tunnel](https://github.com/amnezia-vpn/amneziawg-windows/tree/e90531d15802cb976773f3b63443bc281f738ca3) | `e90531d` | Profile migration and storage, service names, application routing, shared subnets, filtering, Wintun recovery and client identification in the startup log. |

The client supplies its startup message to the tunnel. The embedded module
keeps its own version. Its [README](../third_party/amneziawg-windows/README.md)
provides `Tunnel-LICENSE.md` for the MSI. The module's standalone DLL build
is separate from the client build.

To compare committed sources, use a checkout with the client history and
an existing upstream tunnel repository containing the pinned revision.
Only the comparison needs that additional repository. Set `UPSTREAM` to
its path. The temporary directory below contains two exported snapshots.

```sh
git diff --stat 800416d673d83ed90ede02ca2ccd3683fe107d12 HEAD -- . ':!third_party'
(
  set -eo pipefail
  : "${UPSTREAM:?Set UPSTREAM to the upstream amneziawg-windows repository}"
  mkdir -p .deps
  tmp=$(mktemp -d .deps/compare.XXXXXXXX)
  trap 'rm -rf -- "$tmp"' EXIT
  mkdir "$tmp/upstream" "$tmp/local"
  git -C "$UPSTREAM" archive e90531d15802cb976773f3b63443bc281f738ca3 |
    tar -xf - -C "$tmp/upstream"
  git archive HEAD:third_party/amneziawg-windows | tar -xf - -C "$tmp/local"
  git diff --no-index --stat "$tmp/upstream" "$tmp/local" || test "$?" -eq 1
)
```

Remove `--stat` to inspect individual changes. `git diff --no-index` returns
1 when the snapshots differ. Review uncommitted changes separately with
`git status --short` and `git diff HEAD`.
