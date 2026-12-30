#!/usr/bin/env bash
# Shared version helpers for the Windows package and release workflow.

# Read the single Number constant from a version/version.go file.
kaskad_release_version() {
    local file=$1
    local version
    version=$(sed -n 's/^[[:space:]]*Number[[:space:]]*=[[:space:]]*"\([^"]*\)"$/\1/p' "$file")
    if [[ -z $version || $version == *$'\n'* ]]; then
        printf 'Cannot read a single Number from %s\n' "$file" >&2
        return 1
    fi
    printf '%s\n' "$version"
}

# Map a product version to the numeric MSI ProductVersion.
# Stable X.Y.Z becomes X.Y.(Z*100+99), dev X.Y.Z-dev.N becomes X.Y.(Z*100+N).
# Windows Installer compares only three fields, so dev builds must use the
# patch field to keep 1..98 below the matching stable release (99).
kaskad_msi_version() {
    local version=$1
    local re='^(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})(-dev\.([1-9][0-9]?))?$'
    if [[ ! $version =~ $re ]]; then
        printf 'Invalid version: %s (expected X.Y.Z or X.Y.Z-dev.N)\n' "$version" >&2
        return 1
    fi
    local major=$((10#${BASH_REMATCH[1]}))
    local minor=$((10#${BASH_REMATCH[2]}))
    local base_patch=$((10#${BASH_REMATCH[3]}))
    local suffix=${BASH_REMATCH[4]}
    local dev=${BASH_REMATCH[5]}
    if (( major > 255 || minor > 255 || base_patch > 654 )); then
        printf 'MSI version out of range: %s (major/minor <= 255, patch <= 654)\n' "$version" >&2
        return 1
    fi
    local patch
    if [[ -n $suffix ]]; then
        if (( dev < 1 || dev > 98 )); then
            printf 'Dev build number out of range: %s (1..98)\n' "$version" >&2
            return 1
        fi
        patch=$((base_patch * 100 + dev))
    else
        patch=$((base_patch * 100 + 99))
    fi
    if (( patch > 65535 )); then
        printf 'MSI version out of range: %s\n' "$version" >&2
        return 1
    fi
    printf '%d.%d.%d\n' "$major" "$minor" "$patch"
}
