#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"
go=${GO:-go}
windres=${WINDRES:-x86_64-w64-mingw32-windres}
wixl=${WIXL:-wixl}
rsvg=${RSVG_CONVERT:-rsvg-convert}
msiinfo=${MSIINFO:-msiinfo}
msibuild=${MSIBUILD:-msibuild}
for tool in "$go" "$windres" "$wixl" "$rsvg" "$msiinfo" "$msibuild" python3 curl sha256sum unzip; do
    command -v -- "$tool" >/dev/null || { printf 'Missing tool: %s\n' "$tool" >&2; exit 1; }
done
python3 -c 'from PIL import Image'

# The VPN-only application mode uses the signed IVPN split-tunnel driver.
approute_driver=${APP_ROUTE_DRIVER:-$root/installer/app-route-driver/ivpn-split-tunnel.sys}
approute_hash=2ba259683e68bd8387f2704dd0bc52dc6bcf7008e94a616336ed9e15ea5187b8
if [[ ! -f $approute_driver ]] || ! printf '%s  %s\n' "$approute_hash" "$approute_driver" | sha256sum -c --status; then
    printf 'Missing or changed application routing driver: %s\n' "$approute_driver" >&2
    printf 'Restore the unmodified IVPN driver (see installer/app-route-driver/NOTICE.txt) or set APP_ROUTE_DRIVER.\n' >&2
    exit 1
fi
approute_source=installer/app-route-driver/IVPN-3.15.15-driver-source.zip
approute_source_hash=d70d6b96788ce44e12c7851a8293bea659c26dd36abf1e2e15a108a5688d6b4d
if [[ ! -f $approute_source ]] || ! printf '%s  %s\n' "$approute_source_hash" "$approute_source" | sha256sum -c --status; then
    printf 'Missing or changed corresponding IVPN source archive: %s\n' "$approute_source" >&2
    exit 1
fi

# shellcheck source=installer/kaskad-version.sh
source "$root/installer/kaskad-version.sh"
version=$(kaskad_release_version "$root/version/version.go") || exit 1
msi_version=$(kaskad_msi_version "$version") || exit 1
version_rc=${msi_version//./,},0

mkdir -p .deps .distfiles dist
stage=$(mktemp -d "$root/.deps/build-msi.XXXXXXXX")
resource=resources_kaskad_amd64.syso
if [[ -e resources_amd64.syso || -e "$resource" || -L "$resource" ]]; then
    rmdir -- "$stage"
    printf 'Another build has a resource object in the project root. Move it aside before building.\n' >&2
    exit 1
fi
trap 'rm -f -- "$root/$resource"; rm -rf -- "$stage"' EXIT

fetch_checked() {
    local destination=$1 url=$2 hash=$3
    if [[ -f $destination ]] && printf '%s  %s\n' "$hash" "$destination" | sha256sum -c --status; then
        return
    fi
    curl --proto '=https' --fail --silent --show-error --location --retry 2 --max-time 120 -o "$stage/download" "$url"
    printf '%s  %s\n' "$hash" "$stage/download" | sha256sum -c --status
    mv -f -- "$stage/download" "$destination"
}

fetch_checked "$root/.distfiles/wintun-0.14.1.zip" 'https://www.wintun.net/builds/wintun-0.14.1.zip' \
    07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51
fetch_checked "$root/.distfiles/Mullvad-LICENSE-MPL.txt" \
    'https://raw.githubusercontent.com/mullvad/win-split-tunnel/0a0eb97f67d1dbcb3d08bda66d3b24f465d95475/LICENSE-MPL.txt' \
    66a3107d5ad6a058aab753eaac2047ccb2ed0e39465dd0fe5844da3e300d5172
driver=$(bash installer/fetch-split-tunnel-driver.sh amd64 | tail -n 1)
unzip -p .distfiles/wintun-0.14.1.zip wintun/bin/amd64/wintun.dll > "$stage/wintun.dll"
unzip -p .distfiles/wintun-0.14.1.zip wintun/LICENSE.txt > "$stage/Wintun-LICENSE.txt"
cp -- "$driver/mullvad-split-tunnel.sys" .distfiles/Mullvad-LICENSE-MPL.txt "$stage/"
cp -- "$approute_driver" "$stage/app-route-driver.sys"
cp -- installer/app-route-driver/NOTICE.txt "$stage/AppRoute-NOTICE.txt"
cp -- installer/app-route-driver/LICENSE-GPL-3.0.txt "$stage/AppRoute-LICENSE-GPL-3.0.txt"
cp -- "$approute_source" "$stage/"

mkdir -p "$stage/ui/icon"
cp -- resources.rc manifest.xml "$stage/"
cp -- icon/deeps-kaskad.ico "$stage/ui/icon/"
"$rsvg" -w 256 -h 256 -o "$stage/dot.png" icon/dot.svg
python3 - "$stage/dot.png" "$stage/ui/icon/dot.ico" <<'PY'
from PIL import Image
import sys
with Image.open(sys.argv[1]) as image:
    image.save(sys.argv[2], sizes=[(n, n) for n in (16, 20, 24, 32, 48, 64, 96, 128, 256)])
PY

resolve_tool() {
    local path
    path=$(command -v -- "$1")
    realpath -- "$path"
}
windres=$(resolve_tool "$windres")
wixl=$(resolve_tool "$wixl")
msiinfo=$(resolve_tool "$msiinfo")
msibuild=$(resolve_tool "$msibuild")
resource_flags=()
if [[ -n ${WINDRES_CPP:-} ]]; then
    resource_flags+=(--preprocessor="$(resolve_tool "$WINDRES_CPP")" --preprocessor-arg=-DRC_INVOKED --preprocessor-arg=-D_WIN32)
fi
if [[ -n ${WINDRES_INCLUDE:-} ]]; then
    resource_flags+=(-I "$(realpath -- "$WINDRES_INCLUDE")")
fi
(
    cd "$stage"
    "$windres" "${resource_flags[@]}" -O coff -c 65001 \
        "-DWIREGUARD_VERSION_ARRAY=$version_rc" "-DWIREGUARD_VERSION_STR=$version" \
        -i resources.rc -o "$root/$resource"
)
export GOWORK=off
export GOPATH=${GOPATH:-$root/.deps/gopath}
export GOCACHE=${GOCACHE:-$root/.deps/gocache}
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 "$go" build -mod=readonly -trimpath -buildvcs=false -ldflags='-H windowsgui -s -w' -o "$stage/deeps-kaskad.exe" .

cp -- installer/appsplit-preview.wxs COPYING docs/{app-split-tunnel,kaskad}.md icon/deeps-kaskad.ico "$stage/"
cp -- uiwails/assets/fonts/OFL.txt "$stage/fonts-OFL.txt"
cp -- third_party/amneziawg-windows/README.md "$stage/Tunnel-LICENSE.md"
msi="deeps-kaskad-$version-x64.msi"
(
    cd "$stage"
    "$wixl" -a x64 -D "KASKAD_VERSION=$msi_version" -o "$msi" appsplit-preview.wxs
)
# wixl 0.106 ignores WiX's File/@Version. Windows Installer needs versioned
# keyfiles to replace them during a major upgrade, so fill the File table
# directly and import it back into the finished database.
"$msiinfo" export "$stage/$msi" File > "$stage/File.idt"
python3 - "$stage/File.idt" "$msi_version" <<'PY'
import sys
path, version = sys.argv[1], sys.argv[2]
with open(path, 'r', encoding='utf-8', newline='') as source:
    rows = source.readlines()
for i, line in enumerate(rows):
    fields = line.rstrip('\r\n').split('\t')
    if fields and fields[0] == 'ClientExe':
        fields[4] = version + '.0'
        rows[i] = '\t'.join(fields) + '\r\n'
    elif fields and fields[0] == 'DriverSys':
        fields[4] = '1.3.0.0'
        rows[i] = '\t'.join(fields) + '\r\n'
    elif fields and fields[0] == 'AppRouteDriverSys':
        # The signed image carries no version resource; give the file table a
        # version so Windows Installer replaces the file during an upgrade.
        fields[4] = '1.0.0.0'
        rows[i] = '\t'.join(fields) + '\r\n'
with open(path, 'w', encoding='utf-8', newline='') as target:
    target.writelines(rows)
PY
"$msibuild" "$stage/$msi" -i "$stage/File.idt"
# wixl writes the Upgrade properties here, but ignores Secure on properties
# populated by RegistrySearch. Carry the legacy-service checks into the
# elevated execute sequence even when AppSearch already ran in the UI.
"$msiinfo" export "$stage/$msi" Property > "$stage/Property.idt"
python3 - "$stage/Property.idt" <<'PY'
import sys

path = sys.argv[1]
with open(path, encoding='utf-8', newline='') as source:
    rows = source.readlines()
for i, line in enumerate(rows):
    key, _, value = line.rstrip('\r\n').partition('\t')
    if key == 'SecureCustomProperties':
        properties = list(dict.fromkeys(value.split(';') + ['LEGACY_MANAGER_IMAGE', 'LEGACY_DRIVER_IMAGE']))
        rows[i] = key + '\t' + ';'.join(properties) + '\r\n'
        break
else:
    raise SystemExit('MSI is missing SecureCustomProperties')
with open(path, 'w', encoding='utf-8', newline='') as target:
    target.writelines(rows)
PY
"$msibuild" "$stage/$msi" -i "$stage/Property.idt"
# wixl 0.106 cannot author an inline JScript custom action (type 37). The
# pre-install check records whether DEEPSKASKADManager was actually running;
# RestoreManager only restores a service that was running before the upgrade.
"$msiinfo" export "$stage/$msi" CustomAction > "$stage/CustomAction.idt"
"$msiinfo" export "$stage/$msi" InstallExecuteSequence > "$stage/InstallExecuteSequence.idt"
python3 - "$stage/CustomAction.idt" "$stage/InstallExecuteSequence.idt" <<'PY'
import sys

custom_path, sequence_path = sys.argv[1], sys.argv[2]
script = (
    'Session.Property("Kmr")="0";try{var q=GetObject("winmgmts:root\\\\cimv2")'
    '.ExecQuery("select Name from Win32_Service where Name=\'DEEPSKASKADManager\' '
    'and State=\'Running\'");if(q.Count>0)Session.Property("Kmr")="1"}catch(e){}'
)
if len(script) > 255:
    raise SystemExit('script length changed')
with open(custom_path, 'a', encoding='utf-8', newline='') as target:
    target.write(f'KaskadCheckManager\t4197\t\t{script}\t\r\n')
with open(sequence_path, encoding='utf-8', newline='') as source:
    rows = source.readlines()
for line in rows[2:]:
    fields = line.rstrip('\r\n').split('\t')
    if fields[0] == 'CostFinalize':
        cost_sequence = int(fields[2])
        break
else:
    raise SystemExit('MSI is missing CostFinalize')
check_sequence = cost_sequence + 1
if any(line.split('\t')[0] == 'KaskadCheckManager' for line in rows):
    raise SystemExit('MSI already has KaskadCheckManager')
with open(sequence_path, 'a', encoding='utf-8', newline='') as target:
    target.write(f'KaskadCheckManager\t\t{check_sequence}\r\n')
PY
"$msibuild" "$stage/$msi" -i "$stage/CustomAction.idt"
"$msibuild" "$stage/$msi" -i "$stage/InstallExecuteSequence.idt"
mv -f -- "$stage/$msi" "$root/dist/$msi"
sha256sum "$root/dist/$msi"
