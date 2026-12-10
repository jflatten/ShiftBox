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
pkg=ShiftBox-Local-Helper.pkg
printf 'xar!test installer\n' > "$pkg"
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
descriptor=macos-helper-release.json
write_descriptor() {
    printf '{"release":"v1","build":2,"protocol":1,"architectures":["arm64"],"minimumMacOS":"13.0","sha256":"%s","sizeBytes":%s,"sourceRevision":"%s"}\n' "$1" "$2" "$3" > "$descriptor"
}
digest=$(hash "$mac" | cut -d' ' -f1)
size=$(wc -c < "$mac" | tr -d ' ')
write_descriptor "$digest" "$size" "$revision"
manifest() { hash "$pkg" "$mac" "$arm" "$x64" "$descriptor" > SHA256SUMS; }
manifest
verify "$revision"

# A release needs a browser installer and an independent native update payload.
mv "$pkg" held.pkg
reason='missing browser PKG'; reject "$revision"
mv held.pkg "$pkg"
mv "$mac" swapped; mv "$pkg" "$mac"; mv swapped "$pkg"
manifest
reason='swapped PKG/DMG even with fresh checksums'; reject "$revision"
# Detect a producer that computed its descriptor after reversing both filenames.
write_descriptor "$(hash "$mac" | cut -d' ' -f1)" "$(wc -c < "$mac" | tr -d ' ')" "$revision"
manifest
reason='swapped payloads before generating a fresh descriptor'; reject "$revision"
mv "$mac" swapped; mv "$pkg" "$mac"; mv swapped "$pkg"
write_descriptor "$(hash "$pkg" | cut -d' ' -f1)" "$(wc -c < "$pkg" | tr -d ' ')" "$revision"
manifest
reason='descriptor refers to the PKG'; reject "$revision"
# Even an otherwise valid installer cannot serve as its own disk-image update.
mv "$mac" held.dmg
cp "$pkg" "$mac"
manifest
reason='same installer published as both artifacts'; reject "$revision"
mv held.dmg "$mac"
write_descriptor "$digest" "$size" "$revision"
manifest

# A development stack may explicitly carry forward both verified Windows
# installers. Its separate producer record cannot be consumed by a release.
old_revision=0234567890123456789012345678901234567890
mkdir windows-source
printf '%s\n' "$old_revision" > windows-source/SOURCE_REVISION
hash "$x64" "$arm" > windows-source/SHA256SUMS
reason='mixed producer without development pin'; reject "$revision"
SHIFTBOX_DEVELOPMENT_WINDOWS_REVISION="$old_revision" verify "$revision"
reason='mismatched original Windows manifest'; hash "$x64" > windows-source/SHA256SUMS
SHIFTBOX_DEVELOPMENT_WINDOWS_REVISION="$old_revision" reject "$revision"
rm windows-source/SHA256SUMS windows-source/SOURCE_REVISION
rmdir windows-source

# A valid manifest alone cannot bless a descriptor for a different DMG or commit.
for reason in digest size revision; do
    case "$reason" in
        digest) write_descriptor "$(hash "$arm" | cut -d' ' -f1)" "$size" "$revision" ;;
        size) write_descriptor "$digest" "$((size + 1))" "$revision" ;;
        revision) write_descriptor "$digest" "$size" 0234567890123456789012345678901234567890 ;;
    esac
    manifest
    reject "$revision"
done

# A release without a descriptor is incomplete even if its three binaries match.
rm "$descriptor"
hash "$mac" "$arm" "$x64" > SHA256SUMS
reason='missing descriptor'; reject "$revision"
write_descriptor "$digest" "$size" "$revision"
manifest
reason='another revision'; reject 0234567890123456789012345678901234567890
reason='digest mismatch'; printf x >> "$x64"; reject "$revision"
manifest
reason='duplicate manifest entry'; hash "$x64" >> SHA256SUMS; reject "$revision"
reason='missing installer and manifest entry'; rm "$arm"; hash "$mac" "$x64" > SHA256SUMS; reject "$revision"
