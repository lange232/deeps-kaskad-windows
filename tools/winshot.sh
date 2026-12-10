#!/usr/bin/env bash
# Capture the visible window of a process on the Windows test VM.
#
#   tools/winshot <process-name> [output.png] [--launch <path-on-vm>]
#
# The helper runs in the interactive session through a scheduled task, so it
# sees the desktop; it raises the target window before capturing. The VM
# address, user and key follow docs/test-vm.md.
set -euo pipefail

if [[ $# -lt 1 ]]; then
    printf 'usage: %s <process-name> [output.png] [--launch <path-on-vm>]\n' "$0" >&2
    exit 2
fi

process=$1
shift
output=${1:-winshot.png}
if [[ $# -gt 0 ]]; then shift; fi
launch=""
if [[ ${1:-} == --launch ]]; then
    launch=${2:?missing path after --launch}
fi

host=${WINVM_HOST:-10.10.2.40}
user=${WINVM_USER:-user}
key=${WINVM_KEY:-$HOME/.ssh/appsplit-vm-ssh}
opts=(-i "$key" -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=10)

remote() {
    ssh "${opts[@]}" "$user@$host" 'powershell -NoProfile -NonInteractive -Command "Invoke-Expression ([Console]::In.ReadToEnd())"'
}

tag="DEEPS-KASKAD-Shot-$(date +%s)-$$"
dir="C:/Users/$user/$tag"
win="$dir/shot.png"
log="$dir/log.txt"
task="KaskadShot-$tag"
work=$(mktemp -d)

printf '%s\n' "\$d='$dir'" 'New-Item $d -ItemType Directory -Force | Out-Null' | remote >/dev/null

cleanup() {
    printf '%s\n' \
        "Unregister-ScheduledTask -TaskName '$task' -Confirm:\$false -ErrorAction SilentlyContinue" \
        "\$d='$dir'" \
        'if (Test-Path -LiteralPath $d) { Remove-Item -LiteralPath $d -Recurse -Force -ErrorAction SilentlyContinue }' | remote >/dev/null || true
    rm -rf "$work"
}
trap cleanup EXIT

scp -q "${opts[@]}" tools/winshot.ps1 "$user@$host:$tag/winshot.ps1"

launchArg=""
if [[ -n $launch ]]; then
    launchArg=" -Launch '$launch'"
fi

cat > "$work/register.ps1" <<EOF
\$ErrorActionPreference = 'Stop'
\$action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument "-NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -Command \`"&\`'$dir/winshot.ps1\`' -ProcessName $process -Out \`'$win\`' -Log \`'$log\`'$launchArg\`""
\$principal = New-ScheduledTaskPrincipal -UserId ([Security.Principal.WindowsIdentity]::GetCurrent().Name) -LogonType Interactive -RunLevel Highest
Register-ScheduledTask -TaskName '$task' -Action \$action -Principal \$principal -Force | Out-Null
Start-ScheduledTask -TaskName '$task'
EOF
scp -q "${opts[@]}" "$work/register.ps1" "$user@$host:$tag/register.ps1"
ssh "${opts[@]}" "$user@$host" "powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File \"$dir/register.ps1\"" >/dev/null

rm -f "$output"
for _ in $(seq 1 40); do
    if scp -q "${opts[@]}" "$user@$host:$win" "$output" 2>/dev/null; then
        printf 'captured %s\n' "$output"
        exit 0
    fi
    sleep 1
done

printf 'capture failed\n' >&2
printf '%s\n' "Get-Content -Raw '$log' -ErrorAction SilentlyContinue; (Get-ScheduledTaskInfo -TaskName '$task').LastTaskResult" | remote >&2 || true
exit 1
