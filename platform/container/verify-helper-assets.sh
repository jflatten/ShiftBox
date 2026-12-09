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
    '') set -- macos-helper-release.json ShiftBox-Local-Helper.dmg ShiftBox-Local-Helper.pkg ShiftBox-Local-Helper-windows-x64.exe ShiftBox-Local-Helper-windows-arm64.exe ;;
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

# A test deployment can retain a verified Windows producer while iterating
# on macOS. Independently compare its original source stamp and both hashes.
if [ -d windows-source ] || [ -n "${SHIFTBOX_DEVELOPMENT_WINDOWS_REVISION:-}" ]; then
    old=${SHIFTBOX_DEVELOPMENT_WINDOWS_REVISION:-}
    case "$old" in ''|*[!0-9a-f]*) echo 'Missing development Windows source pin.' >&2; exit 1 ;; esac
    [ "${#old}" -eq 40 ] && [ ! -L windows-source ] &&
        [ -f windows-source/SOURCE_REVISION ] && [ ! -L windows-source/SOURCE_REVISION ] &&
        [ -f windows-source/SHA256SUMS ] && [ ! -L windows-source/SHA256SUMS ] &&
        [ "$(sed "s/$cr$//" windows-source/SOURCE_REVISION)" = "$old" ] || exit 1
    windows_sums=$(printf '%s\n' "$computed" | awk '$2=="ShiftBox-Local-Helper-windows-x64.exe" || $2=="ShiftBox-Local-Helper-windows-arm64.exe"' | sort)
    [ "$windows_sums" = "$(sed "s/$cr$//" windows-source/SHA256SUMS | sort)" ] || exit 1
fi

# The checksum manifest binds both Mac artifacts, the descriptor and both Windows installers. The descriptor must also
# identify the exact disk image and producer revision the native endpoint serves.
if [ "$1" = macos-helper-release.json ]; then
    digest=$(printf '%s\n' "$computed" | awk '$2=="ShiftBox-Local-Helper.dmg" {print $1}')
    # Catch a producer mixing up the browser installer and updater even if it
    # calculated its checksums after naming the wrong files. A flat PKG is XAR.
    pkg_magic=$(od -An -N4 -tx1 ShiftBox-Local-Helper.pkg | tr -d '[:space:]')
    pkg_digest=$(printf '%s\n' "$computed" | awk '$2=="ShiftBox-Local-Helper.pkg" {print $1}')
    if [ "$pkg_magic" != 78617221 ] || [ "$pkg_digest" = "$digest" ]; then
        echo 'Expected a flat macOS installer and a separate update disk image.' >&2
        exit 1
    fi
    size=$(wc -c < ShiftBox-Local-Helper.dmg)
    jq -es --arg revision "$revision" --arg digest "$digest" --argjson size "$size" '
      length == 1 and (.[0] |
        .sourceRevision == $revision and .sha256 == $digest and .sizeBytes == $size and
        (.sizeBytes > 0 and .sizeBytes <= 268435456) and
        (.build,.protocol | type == "number" and floor == . and . >= 1 and . <= 2147483647) and
        (.release | type == "string" and length > 0 and length <= 96) and
        (.architectures | type == "array" and length > 0 and length == (unique|length) and all(.[]; . == "arm64" or . == "amd64")) and
        (.minimumMacOS | test("^[1-9][0-9]*([.][0-9]+){0,2}$")))' macos-helper-release.json >/dev/null
fi
