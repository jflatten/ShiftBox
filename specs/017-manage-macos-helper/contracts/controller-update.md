# Controller contract · macOS helper updates

These proposed reads extend the controller’s management HTTPS surface. Register them alongside the existing helper routes, document them in the [canonical OpenAPI contract](../../001-shiftbox-mvp/contracts/openapi.yaml), and regenerate the UI types. The existing browser installer route and the workspace discovery response keep their current behavior.

## Native requests

| Request | Successful response |
| --- | --- |
| `GET /api/v1/ssh/helper/macos/release` | JSON describing the running controller, its supported helper protocols, and an optional macOS package. |
| `GET /api/v1/ssh/helper/macos/package` | The fixed embedded `ShiftBox-Local-Helper.dmg` as `application/x-apple-diskimage`. The server selects the file internally. |

Both reads require a single scoped helper bearer credential, a verified HTTPS connection, and current authorization. Resolve the approving session, membership and permission with the existing helper principal for **each** read, including the second request after a successful metadata fetch. Release the authorization transaction before streaming the file. Browser cookies alone cannot authorize these routes. Use the existing native SSH request boundary to reject a browser Origin header. Keep no-store and nosniff responses and the existing private static-asset exclusions. Authorization to read this metadata is independent of the installed helper’s protocol compatibility so an outdated paired helper can retrieve its remedy. Never forward a credential on redirect.

Example response (illustrative versions and digest):

```json
{
  "controllerVersion": "v1.4.0-rc.2",
  "helperProtocols": { "min": 1, "max": 1 },
  "package": {
    "release": "v1.4.0-rc.2",
    "build": 42,
    "protocol": 1,
    "architectures": ["arm64"],
    "minimumMacOS": "13.0",
    "sizeBytes": 13500123,
    "sha256": "d91235691030a9b7b4e74470382f98fc87298d6d8bafb4003fa77dba3ef384bc"
  }
}
```

- Use nonempty display labels and positive bounded integers for the build and protocol. The inclusive protocol range must be ordered. Validate supported architecture names, OS version, a positive bounded package size and exactly 64 hexadecimal digest characters. Never accept an executable path, filename, or download URL from the descriptor. Set read and size limits before allocating or mounting.
- Compare the installed protocol numerically against the controller range. Display release labels verbatim as text. Select a package only for a strictly newer build, the installed machine’s architecture and OS, and a protocol in the declared range. When a reachable older controller advertises a package but omits its range, allow an otherwise eligible newer package only if its protocol matches the installed, working protocol. Never infer an upgrade from a changed hash alone.
- No suitable package is a normal metadata response with `package: null`. The controller can still report its release and compatibility. If release metadata is malformed, omit the offer, keep working access, and explain that update information could not be verified.
- A 401 requires deliberate pairing. A 403 identifies an authorization or policy restriction. Neither is an offline or compatibility verdict. A missing metadata route on a reachable old controller yields **Compatibility unknown**. An unreachable controller yields **Offline**, with only this origin’s cached controller version labelled **last seen**. A 5xx is a service failure with retry on subsequent refresh. An expired or missing local credential leaves the menu available for pairing.
- On payload 404, transfer failure, size or digest mismatch (including a controller rollout between requests), or invalid bundle, keep the installed helper. **Retry** fetches fresh metadata and repeats authorization. The client refuses redirects, cross-origin transfers and invalid TLS certificates; only use the active approved origin. Bind the click to the current origin, pairing generation, build and digest. Recheck that tuple and current authorization before a deferred install. Wait on temporary unavailability. If the tuple changes, discard the staged package and require a fresh click on the new offer.

## Producer and release handoff

Supply macOS packaging with a human-readable helper release, a positive monotonically increasing helper build number allocated in source for each new update candidate, a protocol number and source revision. Use a numeric Apple-compatible bundle version, and a separate release-label field for full labels such as release candidates. Embed the same identity in the installed binary or sealed bundle. Check the built executable’s actual architecture slices. Use the real minimum deployment target. Hash and size the **final** disk image outside the bundle. Bind the resulting descriptor to SOURCE_REVISION and the existing SHA256SUMS verification. Do not bump or derive the build from a release promotion, a storage object version, a commit hash or the guest compatibility version. Rebuilds with the same build number cannot trigger an automatic upgrade. Release CI must reject publishing a new intended update under a previously shipped build number.

Release, main-test and local development controller builders must stage and verify this descriptor before embedding it with private assets. Preserve the exact qualified release bytes through promotion. Use the controller’s own release stamp, or a development label with its source/build identity. The guest compatibility setting continues to serve guest enrollment. For release candidates fail the build on missing or inconsistent required artifacts. Development controllers without a qualified package may report compatibility with no offer. [Release workflow](../../../.github/workflows/release.yml) · [Asset verifier](../../../platform/container/verify-helper-assets.sh)
