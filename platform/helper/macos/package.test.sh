#!/bin/sh
# Verify each mounted installer carries the signed per-user agent and its menu assets.
set -eu
umask 077
packaging=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
tmp=$(mktemp -d)
mount="$tmp/mounted"
mounted=false
cleanup() {
    if [ "$mounted" = true ]; then
        hdiutil detach "$mount" -quiet || return
    fi
    rm -rf "$tmp"
}
trap cleanup EXIT
mkdir "$mount"
origin=https://shiftbox.example.test:8443
export SHIFTBOX_HELPER_RELEASE=v1.4.0-rc.2
export SHIFTBOX_HELPER_SOURCE_REVISION=0123456789abcdef0123456789abcdef01234567

if sh "$packaging/package.sh" http://shiftbox.example.test "$tmp"; then
    echo 'Packaging accepted an insecure origin.' >&2
    exit 1
fi

# The agent restarts failed runs and only enters the signed-in user's graphical session.
check_agent() {
    agent=$1
    test "$(plutil -extract Label raw "$agent")" = com.shiftbox.local-helper
    test "$(plutil -extract BundleProgram raw "$agent")" = Contents/MacOS/shiftbox-helper
    test "$(plutil -extract ProgramArguments.1 raw "$agent")" = --agent
    test "$(plutil -extract LimitLoadToSessionType raw "$agent")" = Aqua
    test "$(plutil -extract RunAtLoad raw "$agent")" = true
    test "$(plutil -extract KeepAlive.SuccessfulExit raw "$agent")" = false
}
# Build and protocol are positive source allocations, independent of release promotion.
build=$(plutil -extract CFBundleVersion raw "$packaging/Info.plist")
protocol=$(plutil -extract ShiftBoxHelperProtocol raw "$packaging/Info.plist")
test "$build" -gt 1
test "$protocol" -gt 0
check_agent "$packaging/com.shiftbox.local-helper.plist"
sh "$packaging/package.sh" "$origin" "$tmp"
mount_installer() {
    image="$1/ShiftBox-Local-Helper.dmg"
    test ! -e "$1/ShiftBox-Local-Helper.zip"
    hdiutil verify "$image" -quiet
    hdiutil attach "$image" -readonly -nobrowse -mountpoint "$mount" -quiet
    mounted=true
    # Finder users can read the installation steps before opening the app.
    guide="$mount/How to Install.txt"
    if [ ! -s "$guide" ]; then
        echo 'The disk image is missing its Finder installation instructions.' >&2
        exit 1
    fi
    cmp "$packaging/How to Install.txt" "$guide"
    grep -Fq '~/Applications' "$guide"
    grep -Fq 'Drag ShiftBox Local Helper' "$guide"
    grep -Fq 'Pair Helper' "$guide"
    # A global Applications alias would install for all users.
    test ! -L "$mount/Applications"
    test -s "$mount/ShiftBox Local Helper.app/Contents/Resources/ShiftBoxMenuMark.png"
    check_agent "$mount/ShiftBox Local Helper.app/Contents/Library/LaunchAgents/com.shiftbox.local-helper.plist"
    # Match the sealed app and final downloadable bytes to the same descriptor.
    info="$mount/ShiftBox Local Helper.app/Contents/Info.plist"
    binary="$mount/ShiftBox Local Helper.app/Contents/MacOS/shiftbox-helper"
    descriptor="$1/macos-helper-release.json"
    test "$(plutil -extract ShiftBoxHelperRelease raw "$info")" = "$SHIFTBOX_HELPER_RELEASE"
    test "$(plutil -extract ShiftBoxSourceRevision raw "$info")" = "$SHIFTBOX_HELPER_SOURCE_REVISION"
    test "$(plutil -extract CFBundleVersion raw "$info")" = "$build"
    test "$(plutil -extract ShiftBoxHelperProtocol raw "$info")" = "$protocol"
    test "$(plutil -extract release raw "$descriptor")" = "$SHIFTBOX_HELPER_RELEASE"
    test "$(plutil -extract sourceRevision raw "$descriptor")" = "$SHIFTBOX_HELPER_SOURCE_REVISION"
    test "$(plutil -extract build raw "$descriptor")" = "$build"
    test "$(plutil -extract protocol raw "$descriptor")" = "$protocol"
    test "$(plutil -extract sizeBytes raw "$descriptor")" = "$(stat -f%z "$image")"
    test "$(plutil -extract sha256 raw "$descriptor")" = "$(shasum -a 256 "$image" | cut -d ' ' -f 1)"
    min=$(plutil -extract LSMinimumSystemVersion raw "$info")
    test "$(plutil -extract minimumMacOS raw "$descriptor")" = "$min"
    index=0
    for slice in $(lipo -archs "$binary"); do
        test "$(xcrun vtool -arch "$slice" -show-build "$binary" | awk '$1=="minos"{print $2}')" = "$min"
        arch=$slice
        if [ "$arch" = x86_64 ]; then arch=amd64; fi
        test "$(plutil -extract architectures.$index raw "$descriptor")" = "$arch"
        index=$((index + 1))
    done
    test "$(plutil -extract architectures raw "$descriptor")" = "$index"
    bless --info "$mount" | grep -Eq '^finderinfo\[2\]: +2 =>'
    codesign --verify --deep --strict "$mount/ShiftBox Local Helper.app"
    # Both distributed disk images must contain an app sealed without a publisher certificate.
    codesign -dvv "$mount/ShiftBox Local Helper.app" 2>&1 | grep -Fq 'Signature=adhoc'
}

mount_installer "$tmp"
app="$mount/ShiftBox Local Helper.app"
plist="$app/Contents/Info.plist"
test "$(plutil -extract CFBundleIdentifier raw "$plist")" = com.shiftbox.local-helper
test "$(plutil -extract CFBundleExecutable raw "$plist")" = shiftbox-helper
test "$(plutil -extract LSUIElement raw "$plist")" = true
test "$(plutil -extract origin raw "$app/Contents/Resources/shiftbox-helper.json")" = "$origin"
test -s "$app/Contents/Resources/ShiftBox.icns"
test -x "$app/Contents/MacOS/shiftbox-helper"
hdiutil detach "$mount" -quiet
mounted=false

# Portable controller images carry a signed app that asks for the installation URL.
sh "$packaging/package.sh" --portable "$tmp/portable"
mount_installer "$tmp/portable"
portable="$mount/ShiftBox Local Helper.app"
test "$(plutil -extract portable raw "$portable/Contents/Resources/shiftbox-helper.json")" = true
