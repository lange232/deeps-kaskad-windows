#!/usr/bin/env bash
set -euo pipefail

revision=48ee0bab6ca6f12ca7ab745cd7af1ac22cabe6fd
case "${1:-}" in
    amd64)
        target=x86_64-pc-windows-msvc
        hashes=(
            c599926a0327d7ae06b534f4cd039db30392e1897bb9d03e4fec3631744a4e6d
            3dd5905e5fb98d61a942a33e8c9a5ba07c3a2de1e4f319e1fec3e54df6591608
            10cf25bbcfe51fd663a1fec88a98e9b858f3a579589bb2ec496b66e4fdd1b201
        )
        ;;
    arm64)
        target=aarch64-pc-windows-msvc
        hashes=(
            c3d27636739ebaa7dde369d113347de83e3e2173b8a512bb8863d11b148de7ce
            0bfdb044e40535dabbeb3620b655c1563714b3a6f3231d3492c972c6e8dea6f1
            6af8b3bfe5aa095d5276187558c7c7d3a3e0c174b34406cd6c4b3f8e6ffa6534
        )
        ;;
    *)
        printf 'Usage: bash %s {amd64|arm64}\n' "$0" >&2
        exit 2
        ;;
esac

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cache="$root/.distfiles/mullvad-split-tunnel/$revision"
out="$cache/$1"
mkdir -p -- "$cache"
tmp=$(mktemp -d "$cache/$1.XXXXXXXX")
trap 'rm -f -- "$tmp"/mullvad-split-tunnel.{cat,inf,sys}; rmdir -- "$tmp"' EXIT

base="https://raw.githubusercontent.com/mullvad/mullvadvpn-app-binaries/$revision/$target/split-tunnel"
files=(mullvad-split-tunnel.cat mullvad-split-tunnel.inf mullvad-split-tunnel.sys)
for i in "${!files[@]}"; do
    file=${files[i]}
    curl -fsSL --retry 2 --proto '=https' -o "$tmp/$file" "$base/$file"
    printf '%s  %s\n' "${hashes[i]}" "$file" | (cd -- "$tmp" && sha256sum -c -)
done

mkdir -p -- "$out"
for file in "${files[@]}"; do
    mv -f -- "$tmp/$file" "$out/$file"
done
printf '%s\n' "$out"
