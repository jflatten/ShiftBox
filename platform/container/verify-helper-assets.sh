#!/bin/sh
# Verify the producer's manifest against the fixed files this build consumes.
set -eu
export LC_ALL=C
if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
    echo 'Usage: verify-helper-assets.sh DIRECTORY SOURCE_REVISION [windows]' >&2
    exit 2
fi
cd "$1"
revision=$2
cr=$(printf '\r')
case "$revision" in *[!0-9a-f]*) echo 'Invalid helper source revision.' >&2; exit 1 ;; esac
if [ "${#revision}" -ne 40 ] || [ ! -f SOURCE_REVISION ] || [ -L SOURCE_REVISION ] ||
    [ "$(sed "s/$cr$//" SOURCE_REVISION)" != "$revision" ]; then
    echo 'Helper source revision does not match this build.' >&2
    exit 1
fi
case "${3:-}" in
    '') set -- ShiftBox-Local-Helper.dmg ShiftBox-Local-Helper-windows-x64.exe ShiftBox-Local-Helper-windows-arm64.exe ;;
    windows) set -- ShiftBox-Local-Helper-windows-x64.exe ShiftBox-Local-Helper-windows-arm64.exe ;;
    *) echo 'Unknown helper asset set.' >&2; exit 2 ;;
esac
for name do
    if [ ! -s "$name" ] || [ ! -f "$name" ] || [ -L "$name" ]; then
        echo "Missing native helper attachment: $name" >&2
        exit 1
    fi
done
if [ ! -f SHA256SUMS ] || [ -L SHA256SUMS ]; then echo 'Missing helper checksum manifest.' >&2; exit 1; fi
if command -v sha256sum >/dev/null; then computed=$(sha256sum "$@"); else computed=$(shasum -a 256 "$@"); fi
# Compare the complete manifest to freshly computed checksums, independent of
# row order. Duplicate, omitted, and unexpected filenames cannot be accepted.
if [ "$(printf '%s\n' "$computed" | sort)" != "$(sed "s/$cr$//" SHA256SUMS | sort)" ]; then
    echo 'Helper SHA256SUMS does not match the required attachments.' >&2
    exit 1
fi
