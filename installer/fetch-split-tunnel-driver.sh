#!/usr/bin/env bash
set -euo pipefail

revision=ff0e3746c89a04314377cffeb52faaa976413a69
case "${1:-}" in
    amd64)
        target=x86_64-pc-windows-msvc
        hashes=(
            9bbd10b95a2cf2226b266a52077300c280f7782def69ebbeb892bb60505d9a5f
            4ec3c2bdefc2a1df9e4e19cd4301b5774624ea07e61add588067b16f8925f5d7
            4056b22d08115c1a83bc2cafa17de0bb17db3705eac382de77fd7935eeff7edb
        )
        ;;
    arm64)
        target=aarch64-pc-windows-msvc
        hashes=(
            d6c27e43b6aaca989d59ca63c5b53f1876d3dbe9a189d654ee0f49c5b37b8a44
            acd2e65ea51ad2c76725c3a8f3afd65f0e5b2a7e1c5410371db67a3fb0f3cb72
            dd5befd1537e6f1e90fe2a0139c8d91deda41faaef84a234b780ffc49037b9be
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
