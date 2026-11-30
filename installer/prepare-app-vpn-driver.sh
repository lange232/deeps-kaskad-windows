#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
revision=0a0eb97f67d1dbcb3d08bda66d3b24f465d95475
sha256=316d4854251e6aa1cfe3bf2300e9a8e4bb60b58a4702480eb37aea5fb1db31b2

mkdir -p -- "$root/.deps"
source=$(mktemp -d "$root/.deps/app-vpn-driver.XXXXXXXX")
archive="$source/upstream.tar.gz"

curl -fsSL --proto '=https' --retry 2 --max-time 120 \
    "https://codeload.github.com/mullvad/win-split-tunnel/tar.gz/$revision" -o "$archive"
printf '%s  %s\n' "$sha256" "$archive" | sha256sum -c --status
tar -xzf "$archive" --strip-components=1 -C "$source"
rm -- "$archive"
patch --batch --fuzz=0 -d "$source" -p1 < "$root/installer/app-vpn-driver.patch" >&2
patch --batch --fuzz=0 -d "$source" -p1 < "$root/installer/app-vpn-subnets.patch" >&2
printf '%s\n' "$source"
