#!/usr/bin/env bash
# Stamps the release version and the launcher hashes into the two installer
# scripts of a dist folder (AGENT-UPDATE-001 AD-013). Used by the release
# workflow and by the end-to-end tests.
#
# Usage: stamp-installers.sh <dist-dir> <version>
#
#   <version>   x.y.z, without a leading "v"
#   <dist-dir>  holds install-macos.sh and/or install-windows.ps1, and the
#               launcher files the stamped script needs:
#                 install-macos.sh     riot-launcher-darwin-amd64, riot-launcher-darwin-arm64
#                 install-windows.ps1  riot-launcher-windows-amd64.exe
#
# Each placeholder must occur exactly once in its script. The script is
# rewritten only after every value is known to be well formed.
set -euo pipefail

die() { echo "stamp-installers: $*" >&2; exit 1; }

[ $# -eq 2 ] || die "usage: stamp-installers.sh <dist-dir> <version>"
DIST="$1"
VERSION="$2"

[ -d "$DIST" ] || die "not a directory: $DIST"
case "$VERSION" in
    [0-9]*.[0-9]*.[0-9]*) ;;
    *) die "version must look like x.y.z: $VERSION" ;;
esac
printf '%s' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || die "version must look like x.y.z: $VERSION"

sha256_of() {
    local out
    if command -v sha256sum >/dev/null 2>&1; then
        out=$(sha256sum "$1")
    else
        out=$(shasum -a 256 "$1")
    fi
    out=${out%% *}
    printf '%s' "$out" | grep -Eq '^[0-9a-f]{64}$' || die "could not hash $1"
    printf '%s' "$out"
}

# stamp_one <script> <placeholder> <value>: exactly one occurrence, then replace.
stamp_one() {
    local file="$1" placeholder="$2" value="$3" count
    count=$(grep -o "$placeholder" "$file" | wc -l | tr -d ' ')
    [ "$count" = "1" ] || die "$file must contain $placeholder exactly once (found $count)"
    sed "s/$placeholder/$value/" "$file" > "$file.stamp.tmp"
    mv -f "$file.stamp.tmp" "$file"
}

stamped=0

MAC="$DIST/install-macos.sh"
if [ -f "$MAC" ]; then
    amd64=$(sha256_of "$DIST/riot-launcher-darwin-amd64")
    arm64=$(sha256_of "$DIST/riot-launcher-darwin-arm64")
    stamp_one "$MAC" '@@RIOT_VERSION@@' "$VERSION"
    stamp_one "$MAC" '@@SHA256_LAUNCHER_DARWIN_AMD64@@' "$amd64"
    stamp_one "$MAC" '@@SHA256_LAUNCHER_DARWIN_ARM64@@' "$arm64"
    grep -q '@@' "$MAC" && die "$MAC still contains a placeholder"
    stamped=$((stamped + 1))
fi

WIN="$DIST/install-windows.ps1"
if [ -f "$WIN" ]; then
    win64=$(sha256_of "$DIST/riot-launcher-windows-amd64.exe")
    stamp_one "$WIN" '@@RIOT_VERSION@@' "$VERSION"
    stamp_one "$WIN" '@@SHA256_LAUNCHER_WINDOWS_AMD64@@' "$win64"
    grep -q '@@' "$WIN" && die "$WIN still contains a placeholder"
    stamped=$((stamped + 1))
fi

[ "$stamped" -gt 0 ] || die "no installer script in $DIST"
echo "stamped $stamped installer script(s) with version $VERSION"
