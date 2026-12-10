#!/usr/bin/env bash
# Pull the client logs off the Windows test VM into a local directory:
# the interface run logs (including leftovers in the old LocalAppData root)
# and, on request, the Kernel-PnP events for a recent interval.
#
#   tools/vm-logs.sh [outdir] [--pnp-minutes <n>] [--max-logs <n>]
#
# Nothing is changed on the VM; the remote archive is removed afterwards.
# Only the newest --max-logs (default 30) interface logs are pulled: machines
# without log rotation accumulate thousands of stale run logs.
#
# Environment overrides: WINVM_HOST, WINVM_USER, WINVM_KEY (defaults follow
# docs/test-vm.md).
set -euo pipefail

host=${WINVM_HOST:-10.10.2.40}
user=${WINVM_USER:-user}
key=${WINVM_KEY:-$HOME/.ssh/appsplit-vm-ssh}
opts=(-i "$key" -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=10)

outdir="vm-logs-$(date +%Y%m%d-%H%M%S)"
pnp_minutes=0
max_logs=30
if [[ ${1:-} != "" && ${1:-} != --* ]]; then
    outdir=$1
    shift
fi
while [[ $# -gt 0 ]]; do
    case $1 in
        --pnp-minutes) pnp_minutes=${2:?missing value}; shift 2 ;;
        --max-logs) max_logs=${2:?missing value}; shift 2 ;;
        *) printf 'usage: %s [outdir] [--pnp-minutes <n>] [--max-logs <n>]\n' "$0" >&2; exit 2 ;;
    esac
done

remote() {
    ssh "${opts[@]}" "$user@$host" 'powershell -NoProfile -NonInteractive -Command "Invoke-Expression ([Console]::In.ReadToEnd())"'
}

mkdir -p "$outdir"
tag="DEEPS-KASKAD-Logs-$(date +%s)-$$"
zip="C:/Users/$user/$tag/logs.zip"
evt="C:/Users/$user/$tag/pnp.evtx"

cleanup() {
    printf '%s\n' "Remove-Item -LiteralPath 'C:/Users/$user/$tag' -Recurse -Force -ErrorAction SilentlyContinue" | remote >/dev/null || true
}
trap cleanup EXIT

collect=$(cat <<EOF
\$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new()
\$d = 'C:/Users/$user/$tag'
New-Item \$d -ItemType Directory -Force | Out-Null
\$files = @()
\$logs = Join-Path \$env:LOCALAPPDATA 'DEEPS KASKAD/Logs/*.log'
\$files += Get-Item \$logs -ErrorAction SilentlyContinue
\$files += Get-Item (Join-Path \$env:LOCALAPPDATA 'deeps-kaskad-wails-*.log') -ErrorAction SilentlyContinue
\$files = @(\$files | Sort-Object LastWriteTime -Descending | Select-Object -First $max_logs)
if (-not \$files.Count) { throw 'no interface logs found' }
# The running UI keeps its current log locked, so stage readable copies and
# skip the files that are in use instead of failing the whole archive.
\$staged = Join-Path \$d 'stage'
New-Item \$staged -ItemType Directory -Force | Out-Null
\$ok = @()
foreach (\$f in \$files) {
    try { Copy-Item -LiteralPath \$f.FullName -Destination \$staged -Force -ErrorAction Stop; \$ok += \$f } catch { }
}
if (-not \$ok.Count) { throw 'no readable interface logs found' }
Compress-Archive -Path (Join-Path \$staged '*') -DestinationPath '$zip' -Force
\$ok | ForEach-Object { "{0}  {1}" -f \$_.Length, \$_.Name }
EOF
)
if [[ $pnp_minutes -gt 0 ]]; then
    pnp_ms=$((pnp_minutes * 60000))
    collect+=$(cat <<EOF

wevtutil epl Microsoft-Windows-Kernel-PnP/Configuration '$evt' "/q:*[System[TimeCreated[timediff(@SystemTime) <= $pnp_ms]]]"
EOF
)
fi
printf '%s\n' "$collect" | remote | tee "$outdir/manifest.txt"
scp -q "${opts[@]}" "$user@$host:$zip" "$outdir/logs.zip"
if [[ $pnp_minutes -gt 0 ]]; then
    scp -q "${opts[@]}" "$user@$host:$evt" "$outdir/kernel-pnp.evtx"
fi
printf 'saved to %s/\n' "$outdir"
