#!/usr/bin/env bash
# Release gate (AGENT-UPDATE-001 SEC-009). Run by the release workflow after the
# checksums are made and BEFORE they are signed.
#
# Usage: assert-release-build.sh <dist-dir> <version>
#
# It reads the build information of every binary (`go version -m`) and fails
# when
#   - an -ldflags setting mentions the release key package (a build with a test
#     key must never reach a release; a text search for the committed key is not
#     enough, because the committed key stays in the file),
#   - an agent or launcher for macOS or Windows does not contain exactly one
#     "-X main.version=<version>" (the launcher reads it without running the file),
#   - a stamped installer script does not carry the version and the final
#     launcher hashes,
#   - the new assets are not the last lines of checksums.txt, in order.
set -euo pipefail

fail() { echo "::error::release gate: $*" >&2; exit 1; }

[ $# -eq 2 ] || fail "usage: assert-release-build.sh <dist-dir> <version>"
DIST="$1"
VERSION="$2"
[ -d "$DIST" ] || fail "not a directory: $DIST"
printf '%s' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || fail "version must look like x.y.z: $VERSION"
command -v go >/dev/null 2>&1 || fail "go is needed to read build information"

hash_of() {
    if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi
}

checked=0
for f in "$DIST"/riot-agent-* "$DIST"/riot-launcher-* "$DIST"/riot-maintenance-*; do
    [ -f "$f" ] || continue
    name=$(basename "$f")
    info=$(go version -m "$f") || fail "$name has no readable build information"
    if printf '%s\n' "$info" | grep -q 'releasekey'; then
        fail "$name was built with a release key override in -ldflags"
    fi
    case "$name" in
        riot-agent-darwin-*|riot-agent-windows-*|riot-launcher-*)
            count=$({ printf '%s\n' "$info" | grep -o -- '-X main\.version=[^" ]*' || true; } | wc -l | tr -d ' ')
            [ "$count" = "1" ] || fail "$name must contain exactly one -X main.version= (found $count)"
            printf '%s\n' "$info" | grep -q -- "-X main\.version=$VERSION\([\" ]\|\$\)" \
                || fail "$name does not carry version $VERSION"
            ;;
    esac
    checked=$((checked + 1))
done
[ "$checked" -gt 0 ] || fail "no binary found in $DIST"

# The stamps must match the final files (build, stamp, checksum, sign, verify).
mac="$DIST/install-macos.sh"
win="$DIST/install-windows.ps1"
[ -f "$mac" ] && [ -f "$win" ] || fail "both installer scripts must be in $DIST"
grep -Fq "STAMP_VERSION='$VERSION'" "$mac" || fail "install-macos.sh is not stamped with $VERSION"
grep -Fq "'$VERSION'" "$win" || fail "install-windows.ps1 is not stamped with $VERSION"
grep -Fq "STAMP_SHA256_AMD64='$(hash_of "$DIST/riot-launcher-darwin-amd64")'" "$mac" || fail "install-macos.sh carries a wrong amd64 launcher hash"
grep -Fq "STAMP_SHA256_ARM64='$(hash_of "$DIST/riot-launcher-darwin-arm64")'" "$mac" || fail "install-macos.sh carries a wrong arm64 launcher hash"
grep -Fq "'$(hash_of "$DIST/riot-launcher-windows-amd64.exe")'" "$win" || fail "install-windows.ps1 carries a wrong launcher hash"
if grep -q '@@' "$mac" "$win"; then fail "an installer script still contains a placeholder"; fi

# The new assets are last in checksums.txt, in this order, with the real hashes.
list="$DIST/checksums.txt"
[ -f "$list" ] || fail "checksums.txt is missing"
want="riot-launcher-darwin-amd64 riot-launcher-darwin-arm64 riot-launcher-windows-amd64.exe install-macos.sh install-windows.ps1"
got=$(tail -n 5 "$list" | awk '{sub(/^\*/, "", $2); print $2}' | tr '\n' ' ' | sed 's/ $//')
[ "$got" = "$want" ] || fail "the last five entries of checksums.txt are '$got'; want '$want'"
for name in $want; do
    listed=$(awk -v n="$name" '$2 == n || $2 == "*" n {print $1}' "$list")
    [ "$listed" = "$(hash_of "$DIST/$name")" ] || fail "checksums.txt does not hold the final hash of $name"
done

echo "release gate: $checked binaries, stamps and checksum order verified for $VERSION"
