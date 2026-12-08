#!/bin/sh
set -eu
umask 022

if [ "$#" -ne 2 ] || [ "$(uname -s)" != Darwin ]; then
    echo 'Usage on macOS: package.sh <management HTTPS origin | --portable> <output directory>' >&2
    exit 2
fi
origin=$1
case "$origin" in
    *[!A-Za-z0-9.:/-]*) echo 'Provide a ShiftBox HTTPS origin without a path or credentials.' >&2; exit 2 ;;
esac
if [ "$origin" != --portable ] && ! printf '%s\n' "$origin" | grep -Eq '^https://[A-Za-z0-9.-]+(:[1-9][0-9]{0,4})?$'; then
    echo 'Provide a ShiftBox HTTPS origin without a path or credentials.' >&2
    exit 2
fi

mkdir -p "$2"
output=$(CDPATH='' cd -- "$2" && pwd)
bundle_name='ShiftBox Local Helper.app'
image_name='ShiftBox-Local-Helper.dmg'
descriptor_name=macos-helper-release.json
if [ -e "$output/$bundle_name" ] || [ -e "$output/$image_name" ] || [ -e "$output/$descriptor_name" ]; then
    echo 'Choose an output directory without an existing ShiftBox helper build.' >&2
    exit 2
fi
packaging=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
repo=$(CDPATH='' cd -- "$packaging/../../.." && pwd)
revision=${SHIFTBOX_HELPER_SOURCE_REVISION:-$(git -C "$repo" rev-parse HEAD)}
if ! printf '%s\n' "$revision" | grep -Eq '^[0-9a-f]{40}$'; then
    echo 'Supply the 40-character source commit for this macOS helper.' >&2
    exit 2
fi
release=${SHIFTBOX_HELPER_RELEASE:-development-$(printf '%.12s' "$revision")}
if [ "$(printf '%s' "$release" | wc -c)" -gt 96 ] ||
   printf '%s' "$release" | LC_ALL=C grep -Eq '(^[[:space:]]|[[:space:]]$|[[:cntrl:]])'; then
    echo 'Provide a human-readable macOS helper release label of at most 96 bytes.' >&2
    exit 2
fi
stage=$(mktemp -d "$output/.helper.XXXXXXXX")
mount="$stage/mounted"
mounted=false
cleanup() {
    if [ "$mounted" = true ]; then
        hdiutil detach "$mount" -quiet || return
    fi
    rm -rf "$stage"
}
trap cleanup EXIT
volume="$stage/volume"
app="$volume/$bundle_name"
contents="$app/Contents"
mkdir -p "$contents/MacOS" "$contents/Resources" "$contents/Library/LaunchAgents"
cp "$packaging/How to Install.txt" "$volume/"
cp "$packaging/com.shiftbox.local-helper.plist" "$contents/Library/LaunchAgents/"
cp "$repo/branding/png/shiftbox-mark-black-512.png" "$contents/Resources/ShiftBoxMenuMark.png"
cp "$packaging/Info.plist" "$contents/Info.plist"
info="$contents/Info.plist"
build=$(plutil -extract CFBundleVersion raw "$info")
protocol=$(plutil -extract ShiftBoxHelperProtocol raw "$info")
if [ "$build" -le 0 ] || [ "$protocol" -le 0 ]; then
    echo 'The macOS helper requires a positive source build and protocol.' >&2
    exit 2
fi
plutil -insert ShiftBoxHelperRelease -string "$release" "$info"
plutil -insert ShiftBoxSourceRevision -string "$revision" "$info"
config="$contents/Resources/shiftbox-helper.json"
plutil -create xml1 "$stage/config.plist"
if [ "$origin" = --portable ]; then
    plutil -insert portable -bool true "$stage/config.plist"
else
    plutil -insert origin -string "$origin" "$stage/config.plist"
fi
plutil -convert json -o "$config" "$stage/config.plist"

cd "$repo"
CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=13.0 "${GO:-go}" build -trimpath \
    -o "$contents/MacOS/shiftbox-helper" ./cmd/shiftbox-helper

# Collect architecture and deployment requirements from the emitted Mach-O slices.
descriptor="$stage/release.plist"
plutil -create xml1 "$descriptor"
plutil -insert release -string "$release" "$descriptor"
plutil -insert build -integer "$build" "$descriptor"
plutil -insert protocol -integer "$protocol" "$descriptor"
plutil -insert sourceRevision -string "$revision" "$descriptor"
plutil -insert architectures -json '[]' "$descriptor"
index=0
minimum=
for slice in $(lipo -archs "$contents/MacOS/shiftbox-helper"); do
    case "$slice" in
        arm64) arch=arm64 ;;
        x86_64) arch=amd64 ;;
        *) echo 'Unsupported macOS helper architecture.' >&2; exit 1 ;;
    esac
    target=$(xcrun vtool -arch "$slice" -show-build "$contents/MacOS/shiftbox-helper" | awk '$1=="minos" {print $2}')
    if [ -z "$target" ] || { [ -n "$minimum" ] && [ "$minimum" != "$target" ]; }; then
        echo 'The helper slices must declare a common minimum macOS version.' >&2
        exit 1
    fi
    minimum=$target
    plutil -insert "architectures.$index" -string "$arch" "$descriptor"
    index=$((index + 1))
done
test "$index" -gt 0
plutil -replace LSMinimumSystemVersion -string "$minimum" "$info"
plutil -insert minimumMacOS -string "$minimum" "$descriptor"

# Use ShiftBox's existing mark at native macOS icon sizes.
source_icon="$repo/branding/repository/shiftbox-avatar-dark-1024.png"
iconset="$stage/ShiftBox.iconset"
mkdir "$iconset"
for size in 16 32 128 256 512; do
    sips -z "$size" "$size" "$source_icon" --out "$iconset/icon_${size}x${size}.png" >/dev/null
    doubled=$((size * 2))
    sips -z "$doubled" "$doubled" "$source_icon" --out "$iconset/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns -o "$contents/Resources/ShiftBox.icns" "$iconset"

# Seal the bundle locally for Apple Silicon without a publisher identity.
codesign --force --sign - "$app"
codesign --verify --deep --strict "$app"

# Set the Finder open folder without requiring a running Finder during CI.
hdiutil makehybrid -quiet -hfs -hfs-openfolder "$volume" -hfs-volume-name 'ShiftBox Local Helper' \
    -o "$stage/volume.dmg" "$volume"

# Hybrid authoring adds FinderInfo attributes that strict app verification rejects.
hdiutil convert -quiet "$stage/volume.dmg" -format UDRW -o "$stage/editable.dmg"
mkdir "$mount"
hdiutil attach -readwrite -nobrowse -mountpoint "$mount" -quiet "$stage/editable.dmg"
mounted=true
xattr -dr com.apple.FinderInfo "$mount/$bundle_name"
codesign --verify --deep --strict "$mount/$bundle_name"
hdiutil detach "$mount" -quiet
mounted=false
hdiutil convert -quiet "$stage/editable.dmg" -format UDZO -o "$stage/$image_name"

digest=$(shasum -a 256 "$stage/$image_name" | cut -d ' ' -f 1)
plutil -insert sizeBytes -integer "$(stat -f%z "$stage/$image_name")" "$descriptor"
plutil -insert sha256 -string "$digest" "$descriptor"
plutil -convert json -o "$stage/$descriptor_name" "$descriptor"

mv "$app" "$output/$bundle_name"
mv "$stage/$image_name" "$output/$image_name"
mv "$stage/$descriptor_name" "$output/$descriptor_name"
printf '%s  %s\n' "$digest" "$output/$image_name"
