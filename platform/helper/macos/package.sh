#!/bin/sh
set -eu
umask 022

fixture=false
if [ "${1:-}" = --adhoc-fixture ]; then
    fixture=true
    shift
fi
if [ "$#" -ne 2 ] || [ "$(uname -s)" != Darwin ]; then
    echo 'Usage on macOS: package.sh [--adhoc-fixture] <management HTTPS origin | --portable> <output directory>' >&2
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

team=
if [ "$fixture" = false ]; then
    team=${SHIFTBOX_MAC_TEAM_ID:?Set SHIFTBOX_MAC_TEAM_ID to the publisher Apple Developer Team ID}
    case "$team" in
        *[!A-Z0-9]*) echo 'The Apple Team ID must contain ten uppercase letters or digits.' >&2; exit 2 ;;
    esac
    test "${#team}" -eq 10 || { echo 'The Apple Team ID must be ten characters.' >&2; exit 2; }
    identity=${SHIFTBOX_MAC_SIGNING_IDENTITY:?Set SHIFTBOX_MAC_SIGNING_IDENTITY to the Developer ID Application identity}
    installer_identity=${SHIFTBOX_MAC_INSTALLER_IDENTITY:?Set SHIFTBOX_MAC_INSTALLER_IDENTITY to the full Developer ID Installer certificate name}
    case "$installer_identity" in
        "Developer ID Installer: "*" ($team)") ;;
        *) echo 'Select a Developer ID Installer certificate from the application signing team.' >&2; exit 2 ;;
    esac
    profile=${SHIFTBOX_MAC_NOTARY_PROFILE:?Set SHIFTBOX_MAC_NOTARY_PROFILE to the local notarytool Keychain profile name}
    if [ "$identity" = - ]; then
        echo 'Distribution requires a Developer ID Application identity.' >&2
        exit 2
    fi
    # The intermediate and leaf certificate extensions identify Developer ID Application.
    publisher="anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = \"$team\""
fi

mkdir -p "$2"
output=$(CDPATH='' cd -- "$2" && pwd)
bundle_name='ShiftBox Local Helper.app'
image_name='ShiftBox-Local-Helper.dmg'
pkg_name='ShiftBox-Local-Helper.pkg'
descriptor_name=macos-helper-release.json
if [ -e "$output/$bundle_name" ] || [ -e "$output/$image_name" ] || [ -e "$output/$descriptor_name" ] || [ -e "$output/$pkg_name" ]; then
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
CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=13.0 "${GO:-go}" build -trimpath -ldflags "-X main.macPublisherTeamID=$team" \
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

# Check Apple's final response before stapling. Keep the submission ID available
# so the operator can retrieve the detailed notary log for a rejected artifact.
notarize() {
    submission="$stage/notary.json"
    if ! xcrun notarytool submit "$1" --keychain-profile "$profile" --wait --output-format json > "$submission"; then
        cat "$submission" >&2
        return 1
    fi
    status=$(plutil -extract status raw "$submission") || return 1
    if [ "$status" != Accepted ]; then
        cat "$submission" >&2
        return 1
    fi
    xcrun stapler staple "$2"
    xcrun stapler validate "$2"
}

if [ "$fixture" = true ]; then
    codesign --force --sign - "$app"
else
    codesign --force --timestamp --options runtime --sign "$identity" "$app"
    codesign --verify --all-architectures --strict -R "=identifier \"com.shiftbox.local-helper\" and $publisher" "$app"
    # Staple the app itself so that Finder copies and the updater's extracted
    # bundle can be assessed even when Apple's ticket service is unreachable.
    ditto -c -k --keepParent --sequesterRsrc "$app" "$stage/notary-app.zip"
    notarize "$stage/notary-app.zip" "$app"
    spctl --assess --type execute "$app"
fi
codesign --verify --all-architectures --deep --strict "$app"

# The component's /Applications destination is relative to the user's home in
# this installation domain. Disable relocation to keep an existing copy in
# /Applications or another user's home outside this installer's scope.
component=ShiftBoxHelper.pkg
pkgbuild --analyze --root "$volume" "$stage/components.plist"
plutil -replace 0.BundleIsRelocatable -bool false "$stage/components.plist"
pkgbuild --root "$volume" --scripts "$packaging/scripts" --component-plist "$stage/components.plist" --install-location /Applications \
    --identifier com.shiftbox.local-helper.pkg --version "$build" "$stage/$component" >&2
host_archs=$(lipo -archs "$contents/MacOS/shiftbox-helper" | tr ' ' ',')
cat > "$stage/Distribution.xml" <<XML
<installer-gui-script minSpecVersion="2">
    <title>ShiftBox Local Helper</title>
    <options customize="never" require-scripts="false" hostArchitectures="$host_archs"/>
    <domains enable_anywhere="false" enable_currentUserHome="true" enable_localSystem="false"/>
    <volume-check script="true">
        <allowed-os-versions><os-version min="$minimum"/></allowed-os-versions>
    </volume-check>
    <choices-outline><line choice="helper"/></choices-outline>
    <choice id="helper" visible="false"><pkg-ref id="com.shiftbox.local-helper.pkg"/></choice>
    <pkg-ref id="com.shiftbox.local-helper.pkg">$component</pkg-ref>
</installer-gui-script>
XML
productbuild --distribution "$stage/Distribution.xml" --package-path "$stage" "$stage/unsigned.pkg" >&2
if [ "$fixture" = true ]; then
    mv "$stage/unsigned.pkg" "$stage/$pkg_name"
else
    productsign --sign "$installer_identity" --timestamp "$stage/unsigned.pkg" "$stage/$pkg_name" >&2
    pkgutil --check-signature "$stage/$pkg_name" > "$stage/installer-signature"
    # Match the leaf on the actual signed artifact. Gatekeeper verifies the
    # trust chain and notarization after the ticket is stapled.
    sed -n 's/^[[:space:]]*1\. //p' "$stage/installer-signature" | grep -Fxq "$installer_identity"
    notarize "$stage/$pkg_name" "$stage/$pkg_name"
    spctl --assess --type install "$stage/$pkg_name"
fi

cp "$packaging/How to Install.txt" "$volume/"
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
if [ "$fixture" = false ]; then
    xcrun stapler validate "$mount/$bundle_name"
fi
hdiutil detach "$mount" -quiet
mounted=false
hdiutil convert -quiet "$stage/editable.dmg" -format UDZO -o "$stage/$image_name"

if [ "$fixture" = false ]; then
    image="$stage/$image_name"
    codesign --force --timestamp --identifier com.shiftbox.local-helper.dmg --sign "$identity" "$image"
    codesign --verify --strict -R "=identifier \"com.shiftbox.local-helper.dmg\" and $publisher" "$image"
    notarize "$image" "$image"
    spctl --assess --type open --context context:primary-signature "$image"
fi

digest=$(shasum -a 256 "$stage/$image_name" | cut -d ' ' -f 1)
plutil -insert sizeBytes -integer "$(stat -f%z "$stage/$image_name")" "$descriptor"
plutil -insert sha256 -string "$digest" "$descriptor"
plutil -convert json -o "$stage/$descriptor_name" "$descriptor"

mv "$app" "$output/$bundle_name"
mv "$stage/$image_name" "$output/$image_name"
mv "$stage/$pkg_name" "$output/$pkg_name"
mv "$stage/$descriptor_name" "$output/$descriptor_name"
printf '%s  %s\n' "$digest" "$output/$image_name"
