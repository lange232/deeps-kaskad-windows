#!/usr/bin/env bash
# Copy a local EXE to the Windows test VM, launch it on the interactive
# desktop, capture its window and remove every remote trace afterwards.
#
#   tools/vm-run.sh <local-file> [output.png] [--process <name>]
#
# The file runs from a fresh temporary directory, so a build that loads
# companion DLLs from its own folder (wintun.dll and friends) must be tested
# from the installed directory instead: pass a remote path that already sits
# next to those DLLs with --launch-only, or install the MSI explicitly.
#
# Environment overrides: WINVM_HOST, WINVM_USER, WINVM_KEY (defaults follow
# docs/test-vm.md).
set -euo pipefail

host=${WINVM_HOST:-10.10.2.40}
user=${WINVM_USER:-user}
key=${WINVM_KEY:-$HOME/.ssh/appsplit-vm-ssh}
opts=(-i "$key" -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=10)

usage() {
    printf 'usage: %s <local-file> [output.png] [--process <name>] [--launch-only <vm-path>]\n' "$0" >&2
    exit 2
}

local_file=""
output="vm-run.png"
process=""
launch_only=""
positionals=()
while [[ $# -gt 0 ]]; do
    case $1 in
        --process) process=${2:?missing value}; shift 2 ;;
        --launch-only) launch_only=${2:?missing value}; shift 2 ;;
        --*) usage ;;
        *) positionals+=("$1"); shift ;;
    esac
done
if [[ -n $launch_only ]]; then
    [[ ${#positionals[@]} -le 1 ]] || usage
    [[ ${#positionals[@]} -eq 1 ]] && output=${positionals[0]}
else
    [[ ${#positionals[@]} -ge 1 && ${#positionals[@]} -le 2 ]] || usage
    local_file=${positionals[0]}
    [[ ${#positionals[@]} -eq 2 ]] && output=${positionals[1]}
fi
[[ -n $launch_only || -f ${local_file:-} ]] || { printf 'no such file: %s\n' "$local_file" >&2; exit 1; }

remote() {
    ssh "${opts[@]}" "$user@$host" 'powershell -NoProfile -NonInteractive -Command "Invoke-Expression ([Console]::In.ReadToEnd())"'
}

tag="DEEPS-KASKAD-Run-$(date +%s)-$$"
task="KaskadRun-$tag"
work=$(mktemp -d)
cleanup() {
    if [[ -z $launch_only ]]; then
        printf '%s\n' \
            "Unregister-ScheduledTask -TaskName '$task' -Confirm:\$false -ErrorAction SilentlyContinue" \
            "Stop-Process -Name '$process' -Force -ErrorAction SilentlyContinue" \
            "Remove-Item -LiteralPath 'C:/Users/$user/$tag' -Recurse -Force -ErrorAction SilentlyContinue" | remote >/dev/null || true
    fi
    rm -rf "$work"
}
trap cleanup EXIT

if [[ -n $launch_only ]]; then
    # A file that is already on the VM (for example next to wintun.dll in the
    # install directory). Nothing is copied and nothing is removed afterwards,
    # so pass a copy, never the installed executable itself.
    tools/winshot.sh "${process:-$(basename "$launch_only" .exe)}" "$output" --launch "$launch_only"
    exit 0
fi

base=$(basename "$local_file")
[[ -z $process ]] && process=${base%.exe}
printf '%s\n' "\$d='C:/Users/$user/$tag'" 'New-Item $d -ItemType Directory -Force | Out-Null' | remote >/dev/null
scp -q "${opts[@]}" "$local_file" "$user@$host:$tag/$base"

cat > "$work/launch.ps1" <<EOF
\$ErrorActionPreference = 'Stop'
\$action = New-ScheduledTaskAction -Execute 'C:/Users/$user/$tag/$base'
\$principal = New-ScheduledTaskPrincipal -UserId ([Security.Principal.WindowsIdentity]::GetCurrent().Name) -LogonType Interactive -RunLevel Highest
Register-ScheduledTask -TaskName '$task' -Action \$action -Principal \$principal -Force | Out-Null
Start-ScheduledTask -TaskName '$task'
EOF
scp -q "${opts[@]}" "$work/launch.ps1" "$user@$host:$tag/launch.ps1"
ssh "${opts[@]}" "$user@$host" "powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File \"C:/Users/$user/$tag/launch.ps1\"" >/dev/null

tools/winshot.sh "$process" "$output"
