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

# Distribution must fail before compiling if publisher credentials are absent.
unset SHIFTBOX_MAC_TEAM_ID SHIFTBOX_MAC_SIGNING_IDENTITY SHIFTBOX_MAC_NOTARY_PROFILE SHIFTBOX_MAC_INSTALLER_IDENTITY
if GO=/usr/bin/false sh "$packaging/package.sh" "$origin" "$tmp/missing" 2>"$tmp/missing.log"; then
    echo 'Published a package without signing credentials.' >&2
    exit 1
fi
grep -Fq SHIFTBOX_MAC_TEAM_ID "$tmp/missing.log"

# Simulate Apple signing service responses. Real packaging, hashing and DMG
# construction still run locally, with a disposable ad-hoc identity.
mkdir "$tmp/mock-tools"
cat >"$tmp/mock-tools/codesign" <<'MOCK'
#!/bin/sh
case "$1" in
    --force) for target do :; done; exec /usr/bin/codesign --force --sign - "$target" ;;
    --verify) exit 0 ;;
    *) exit 1 ;;
esac
MOCK
cat >"$tmp/mock-tools/xcrun" <<'MOCK'
#!/bin/sh
set -eu
case "$1" in
    notarytool)
        test "$2" = submit
        case "$3" in
            *.zip) artifact=app ;;
            *.dmg) artifact=image ;;
            *.pkg) artifact=installer ;;
            *) exit 1 ;;
        esac
        status=Accepted
        if [ "$artifact" = "$REJECT_ARTIFACT" ]; then status=Invalid; fi
        printf '{"id":"fixture-%s-submission","status":"%s"}\n' "$artifact" "$status"
        ;;
    stapler)
        case "$2:$3" in
            staple:*.dmg|staple:*.pkg) printf 'fixture-notarization-ticket' >> "$3" ;;
            staple:*.app|validate:*.app) ;;
            validate:*.dmg|validate:*.pkg) test "$(tail -c 27 "$3")" = fixture-notarization-ticket ;;
            *) exit 1 ;;
        esac
        ;;
    vtool) exec /usr/bin/xcrun "$@" ;;
    *) exit 1 ;;
esac
MOCK
cat >"$tmp/mock-tools/spctl" <<'MOCK'
#!/bin/sh
test "$1" = --assess
MOCK
cat >"$tmp/mock-tools/productsign" <<'MOCK'
#!/bin/sh
set -eu
test "$1" = --sign && test "$2" = "$SHIFTBOX_MAC_INSTALLER_IDENTITY"
shift 2
if [ "${1:-}" = --timestamp ]; then shift; fi
test "$#" = 2
cp "$1" "$2"
MOCK
cat >"$tmp/mock-tools/pkgutil" <<'MOCK'
#!/bin/sh
if [ "$1" = --check-signature ]; then
    printf '    1. %s\n' "$SHIFTBOX_MAC_INSTALLER_IDENTITY"
else
    exec /usr/sbin/pkgutil "$@"
fi
MOCK
chmod 700 "$tmp/mock-tools/"*
mock_package() {
    REJECT_ARTIFACT="$1" PATH="$tmp/mock-tools:$PATH" SHIFTBOX_MAC_TEAM_ID=A1B2C3D4E5 \
        SHIFTBOX_MAC_SIGNING_IDENTITY='Developer ID Application: Fixture (A1B2C3D4E5)' \
        SHIFTBOX_MAC_INSTALLER_IDENTITY='Developer ID Installer: Fixture (A1B2C3D4E5)' \
    SHIFTBOX_MAC_NOTARY_PROFILE=fixture sh "$packaging/package.sh" "$origin" "$tmp/$1"
}

# A rejected app or outer DMG must leave all public artifacts absent. In the
# second case the app has already been accepted and stapled.
for rejected in app image installer; do
    if mock_package "$rejected" 2>"$tmp/$rejected.log"; then
        echo "Published a rejected $rejected notarization." >&2
        exit 1
    fi
    if ! grep -Fq "fixture-$rejected-submission" "$tmp/$rejected.log"; then
        cat "$tmp/$rejected.log" >&2
        exit 1
    fi
    test ! -e "$tmp/$rejected/ShiftBox Local Helper.app"
    test ! -e "$tmp/$rejected/ShiftBox-Local-Helper.dmg"
    test ! -e "$tmp/$rejected/ShiftBox-Local-Helper.pkg"
    test ! -e "$tmp/$rejected/macos-helper-release.json"
done

# The digest and size consumed by the updater must include the final DMG ticket.
mock_package accepted
signed_image="$tmp/accepted/ShiftBox-Local-Helper.dmg"
signed_release="$tmp/accepted/macos-helper-release.json"
test "$(tail -c 27 "$signed_image")" = fixture-notarization-ticket
test "$(plutil -extract sha256 raw "$signed_release")" = "$(shasum -a 256 "$signed_image" | cut -d ' ' -f 1)"
test "$(plutil -extract sizeBytes raw "$signed_release")" = "$(stat -f%z "$signed_image")"

# Check the stapled installer independently from the DMG referenced by the update offer.
test "$(tail -c 27 "$tmp/accepted/ShiftBox-Local-Helper.pkg")" = fixture-notarization-ticket
if GO=/usr/bin/false SHIFTBOX_MAC_TEAM_ID=A1B2C3D4E5 SHIFTBOX_MAC_SIGNING_IDENTITY='Developer ID Application: Fixture (A1B2C3D4E5)' \
    SHIFTBOX_MAC_INSTALLER_IDENTITY='Developer ID Application: Fixture (A1B2C3D4E5)' SHIFTBOX_MAC_NOTARY_PROFILE=fixture \
    sh "$packaging/package.sh" "$origin" "$tmp/wrong-signer" 2>"$tmp/wrong-signer.log"; then
    echo 'Accepted an app signing identity for the installer.' >&2; exit 1
fi
grep -Fq 'Developer ID Installer' "$tmp/wrong-signer.log"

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

# Exercise the installed script without contacting a real login item. Simulate
# launchctl's missing-GUI result and its same-user execution of the maintenance command.
probe_home="$tmp/home with spaces"
probe_apps="$probe_home/Applications"
probe_bin="$probe_apps/ShiftBox Local Helper.app/Contents/MacOS"
mkdir -p "$probe_bin"
cat > "$probe_bin/shiftbox-helper" <<'PROBE'
#!/bin/sh
set -eu
test "$#" = 1 && test "$1" = mac-update-after-pkg
/usr/bin/id -u > "$HOME/called"
exit "${PROBE_EXIT:-0}"
PROBE
cat > "$tmp/launchctl" <<'PROBE'
#!/bin/sh
set -eu
case "$1" in
    print)
        test "$2" = "gui/$(id -u)" || exit 113
        exit "${DOMAIN_STATUS:-0}" ;;
    asuser)
        test "$2" = "$(id -u)"
        shift 2
        exec "$@" ;;
    *) exit 1 ;;
esac
PROBE
chmod 700 "$probe_bin/shiftbox-helper" "$tmp/launchctl"
sed "s|/bin/launchctl|$tmp/launchctl|g" "$packaging/scripts/postinstall" > "$tmp/postinstall"
# A user without a graphical session has no menu process to replace.
HOME="$probe_home" DOMAIN_STATUS=112 sh "$tmp/postinstall" fake.pkg "$probe_apps" / /
test ! -e "$probe_home/called"
# An interrupted upgrade may have removed the original job. Pass control to
# the installed helper even then, and propagate a failed restart to Installer.
HOME="$probe_home" sh "$tmp/postinstall" fake.pkg "$probe_apps" / /
test "$(cat "$probe_home/called")" = "$(id -u)"
if HOME="$probe_home" PROBE_EXIT=17 sh "$tmp/postinstall" fake.pkg "$probe_apps" / /; then
    echo 'Installer accepted a failed upgrade handoff.' >&2; exit 1
else
    test "$?" = 17
fi
# A package invoked with another installation target must never run that home's code.
if HOME="$tmp/other-user" sh "$tmp/postinstall" fake.pkg "$probe_apps" / /; then
    echo 'Installer accepted a mismatched home target.' >&2; exit 1
fi
sh "$packaging/package.sh" --adhoc-fixture "$origin" "$tmp"
mount_installer() {
    image="$1/ShiftBox-Local-Helper.dmg"
    test ! -e "$1/ShiftBox-Local-Helper.zip"
    hdiutil verify "$image" -quiet
    hdiutil attach "$image" -readonly -nobrowse -mountpoint "$mount" -quiet
    mounted=true
    # A user who opens the updater image can find the supported manual installer.
    grep -Fq 'ShiftBox-Local-Helper.pkg' "$mount/How to Install.txt"
    if grep -iq 'drag' "$mount/How to Install.txt"; then
        echo 'updater disk image still offers drag installation' >&2
        exit 1
    fi
    # Expand the flat package without executing Installer or touching the tester's
    # installed helper. Both origin variants must install exactly the sealed DMG app.
    pkg="$1/ShiftBox-Local-Helper.pkg"
    test "$(installer -dominfo -pkg "$pkg")" = CurrentUserHomeDirectory
    expanded="$1/expanded"
    pkgutil --expand-full "$pkg" "$expanded"
    test "$(xmllint --xpath 'string(/installer-gui-script/domains/@enable_currentUserHome)' "$expanded/Distribution")" = true
    for domain in enable_localSystem enable_anywhere; do
        test "$(xmllint --xpath "string(/installer-gui-script/domains/@$domain)" "$expanded/Distribution")" = false
    done
    component="$expanded/ShiftBoxHelper.pkg"
    test "$(xmllint --xpath 'string(/pkg-info/@install-location)' "$component/PackageInfo")" = /Applications
    test "$(xmllint --xpath 'string(/pkg-info/@relocatable)' "$component/PackageInfo")" = false
    test "$(xmllint --xpath 'string(/pkg-info/upgrade-bundle/bundle/@id)' "$component/PackageInfo")" = com.shiftbox.local-helper
    # Both PKGs must carry the executable handoff that Installer runs after copying the new app.
    test "$(xmllint --xpath 'string(/pkg-info/scripts/postinstall/@file)' "$component/PackageInfo")" = ./postinstall
    test -x "$component/Scripts/postinstall"
    cmp "$packaging/scripts/postinstall" "$component/Scripts/postinstall"
    test "$(ls -A "$component/Payload")" = 'ShiftBox Local Helper.app'
    diff -qr "$component/Payload/ShiftBox Local Helper.app" "$mount/ShiftBox Local Helper.app"
    codesign --verify --all-architectures --deep --strict "$component/Payload/ShiftBox Local Helper.app"
    # Apply the real payload twice to a disposable home. Installer restricts the
    # component to /Applications within this domain; login registration and the
    # user's selection, SSH aliases and credential store belong to the runner.
    test_home="$1/reinstall-home"
    helper_data="$test_home/Library/Application Support/ShiftBox/Local Helper"
    mkdir -p "$test_home/Applications" "$test_home/.ssh" "$helper_data"
    printf 'Host personal\n' > "$test_home/.ssh/config"
    printf 'existing selection\n' > "$helper_data/selection.json"
    for attempt in 1 2; do
        ditto "$component/Payload" "$test_home/Applications"
        test "$(ls -A "$test_home/Applications")" = 'ShiftBox Local Helper.app'
        test "$(cat "$test_home/.ssh/config")" = 'Host personal'
        test "$(cat "$helper_data/selection.json")" = 'existing selection'
        check_agent "$test_home/Applications/ShiftBox Local Helper.app/Contents/Library/LaunchAgents/com.shiftbox.local-helper.plist"
    done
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
    # Installer reads its deployment requirement from the target volume check.
    test "$(xmllint --xpath 'string(/installer-gui-script/volume-check/allowed-os-versions/os-version/@min)' "$expanded/Distribution")" = "$min"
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
    # Local fixture images can be built on CI runners without a signing identity.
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
sh "$packaging/package.sh" --adhoc-fixture --portable "$tmp/portable"
mount_installer "$tmp/portable"
portable="$mount/ShiftBox Local Helper.app"
test "$(plutil -extract portable raw "$portable/Contents/Resources/shiftbox-helper.json")" = true
