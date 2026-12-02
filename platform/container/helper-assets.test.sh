#!/bin/sh
# Check the controller's attachment gate with small local files, without signing or Docker.
set -eu
here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
cd "$stage"
revision=1234567890123456789012345678901234567890
printf '%s\n' "$revision" > SOURCE_REVISION
mac=ShiftBox-Local-Helper.dmg
x64=ShiftBox-Local-Helper-windows-x64.exe
arm=ShiftBox-Local-Helper-windows-arm64.exe
for name in "$mac" "$x64" "$arm"; do printf '%s\n' "$name" > "$name"; done
hash() {
    if command -v sha256sum >/dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi
}
verify() { sh "$here/verify-helper-assets.sh" . "$@"; }
reject() {
    if verify "$@" >/dev/null 2>&1; then echo "accepted invalid helper bundle ($reason)" >&2; exit 1; fi
}

# Both the protected Windows handoff and the final combined bundle bind exact files.
hash "$x64" "$arm" > SHA256SUMS
verify "$revision" windows
hash "$mac" "$arm" "$x64" > SHA256SUMS
verify "$revision"
reason='another revision'; reject 0234567890123456789012345678901234567890
reason='digest mismatch'; printf x >> "$x64"; reject "$revision"
hash "$mac" "$arm" "$x64" > SHA256SUMS
reason='duplicate manifest entry'; hash "$x64" >> SHA256SUMS; reject "$revision"
reason='missing installer and manifest entry'; rm "$arm"; hash "$mac" "$x64" > SHA256SUMS; reject "$revision"
