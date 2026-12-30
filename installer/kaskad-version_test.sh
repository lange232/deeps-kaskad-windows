#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
# shellcheck source=installer/kaskad-version.sh
source "$root/installer/kaskad-version.sh"

fail=0
expect_version() {
    local input=$1 want=$2 got
    if ! got=$(kaskad_msi_version "$input"); then
        printf 'FAIL: %s was rejected, want %s\n' "$input" "$want" >&2
        fail=1
    elif [[ $got != "$want" ]]; then
        printf 'FAIL: %s -> %s, want %s\n' "$input" "$got" "$want" >&2
        fail=1
    fi
}

reject_version() {
    local input=$1
    if got=$(kaskad_msi_version "$input" 2>/dev/null); then
        printf 'FAIL: %s was accepted as %s\n' "$input" "$got" >&2
        fail=1
    fi
}

expect_version 0.8.0 0.8.99
expect_version 0.0.0 0.0.99
expect_version 255.255.654 255.255.65499
expect_version 0.8.0-dev.1 0.8.1
expect_version 0.8.0-dev.98 0.8.98
expect_version 1.2.3-dev.10 1.2.310

for bad in "" "0.8" "v0.8.0" "0.8.0-rc.1" "0.8.0-dev.0" "0.8.0-dev.99" \
    "0.8.0-dev.001" "0.8.0-dev.100" "00.8.0" "0.08.0" "0.8.00" \
    "256.0.0" "0.256.0" "0.0.655" "999.0.0" "0.999.0" "0.0.999" \
    "18446744073709551616.8.0" "0.18446744073709551616.0" \
    "0.8.18446744073709551616" "0.8.0-dev.18446744073709551616" \
    "0.8.0-dev" "0.8.0-dev.x"; do
    reject_version "$bad"
done

# Numeric order must keep dev builds below their matching stable release and
# each later stable release above every dev build of the previous patch.
msi_compare() {
    local a=$1 b=$2 a1 a2 a3 b1 b2 b3
    IFS=. read -r a1 a2 a3 <<<"$a"
    IFS=. read -r b1 b2 b3 <<<"$b"
    if (( 10#$a1 != 10#$b1 )); then
        (( 10#$a1 < 10#$b1 )) && printf '<\n' || printf '>\n'
    elif (( 10#$a2 != 10#$b2 )); then
        (( 10#$a2 < 10#$b2 )) && printf '<\n' || printf '>\n'
    elif (( 10#$a3 != 10#$b3 )); then
        (( 10#$a3 < 10#$b3 )) && printf '<\n' || printf '>\n'
    else
        printf '=\n'
    fi
}
expect_order() {
    local left=$1 right=$2 want=$3 got
    got=$(msi_compare "$(kaskad_msi_version "$left")" "$(kaskad_msi_version "$right")")
    if [[ $got != "$want" ]]; then
        printf 'FAIL: MSI order %s %s %s, got %s\n' "$left" "$want" "$right" "$got" >&2
        fail=1
    fi
}
expect_order 0.8.0 0.7.1 '>'
expect_order 0.8.0-dev.1 0.7.1 '>'
expect_order 0.8.0-dev.2 0.8.0-dev.1 '>'
expect_order 0.8.0 0.8.0-dev.98 '>'
expect_order 0.8.1-dev.1 0.8.0 '>'

tmp=$(mktemp)
trap 'rm -f -- "$tmp"' EXIT
cat >"$tmp" <<'EOF'
package version
const (
    Number = "0.8.0-dev.12"
)
EOF
got=$(kaskad_release_version "$tmp")
if [[ $got != "0.8.0-dev.12" ]]; then
    printf 'FAIL: release version %q\n' "$got" >&2
    fail=1
fi
printf 'Number = "0.8.0"\nNumber = "0.8.1"\n' >"$tmp"
if kaskad_release_version "$tmp" >/dev/null 2>&1; then
    printf 'FAIL: duplicate Number was accepted\n' >&2
    fail=1
fi

exit "$fail"
