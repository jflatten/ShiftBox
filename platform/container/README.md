# ShiftBox controller image

Build and check the Linux amd64 image from the repository root with the verified
helper handoff for the checked-out commit.

```sh
platform/container/smoke.sh shiftbox-controller:development /path/to/verified-helper-assets
```

The private handoff contains `ShiftBox-Local-Helper.pkg`, `ShiftBox-Local-Helper.dmg`, `macos-helper-release.json`,
`ShiftBox-Local-Helper-windows-x64.exe`, `ShiftBox-Local-Helper-windows-arm64.exe`,
`SOURCE_REVISION` with the full commit SHA, and `SHA256SUMS` with a SHA-256
entry for each filename. Direct Buildx invocations use
`--build-context helper-assets=<directory>` and
`--build-arg HELPER_SOURCE_REVISION=<full-commit-sha>`. The build verifies all
five digests and checks the descriptor against the final update DMG. The browser download serves the PKG to a signed-in Mac user. The native update route serves the DMG to an authorized helper.
The portable Mac helper asks for the controller HTTPS URL when the user chooses to connect.
The runtime also includes Dex and PostgreSQL 17 client tools and
runs as UID and GID `10001`. Provide a persistent directory owned by this identity
at `/var/lib/shiftbox`.

The default command is `shiftbox serve --config /var/lib/shiftbox/config.json`. To run another ShiftBox command in the image, supply its arguments as the container command. Supply the controller configuration and installation state at runtime.

Tag each release build with its release identifier. Publish the image through the release operator's registry session and use the registry digest when deploying it.
