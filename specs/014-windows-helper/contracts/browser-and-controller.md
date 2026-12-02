# Interface contract — Downloads and browser pairing

## Authenticated downloads

Use the existing `GET /api/v1/ssh/helper/download`. Introduce one optional query parameter, `target`, in the canonical OpenAPI operation and regenerate the UI types. The server selects only these built-in names:

| Target | Attachment name | Content-Type |
| --- | --- | --- |
| omitted or `macos` | `ShiftBox-Local-Helper.dmg` | `application/x-apple-diskimage` |
| `windows-x64` | `ShiftBox-Local-Helper-windows-x64.exe` | `application/octet-stream` |
| `windows-arm64` | `ShiftBox-Local-Helper-windows-arm64.exe` | `application/octet-stream` |

Keep TLS, current browser session, active installation, normal account mode and workspace-list permission checks. A helper bearer credential cannot authorize a download. Preserve the existing unauthorized/forbidden responses, attachment disposition, no-store and nosniff headers. After authorization, return a 400 problem for an invalid, empty or repeated target and a 404 problem naming the unavailable platform for a known target missing from a development build. Returning the Mac image for an unknown target is an error. Direct requests into the private static asset subtree return 404. Candidate builds require all three assets.

## Download page

The existing personal-menu link opens `/account/helper/`. Start with a safe unselected static render, then determine the OS client-side. Classify mobile first, use platform hints or conservative desktop OS fallback, and use `architecture=x86,bitness=64` or `architecture=arm,bitness=64` only when reliable. An explicit selection always wins over late detection. Inconclusive Windows detection shows labeled x64 and ARM64 choices with **Settings → System → About → System type** guidance. Unrecognized systems show all choices. Updating a selection changes instructions only.

Give the suggested download highest emphasis. **Other downloads** expands the selector in place and exposes its expanded state to keyboard and screen-reader users. **Copy URL** copies the management origin and gives inline feedback; leave the address visible for manual copy. Reuse the branded Mantine page and the project's Carbon action hierarchy. Show loading, unavailable and failed states accessibly.

## Shared confirmation and return

1. Both helpers open `/account/helper/?state=…&challenge=…&redirectUri=…`. Validate exact cardinality, bounded opaque state and challenge, and a literal `http://127.0.0.1:<port>/callback` with valid port, exact path and no extra URI components. Updated helpers append `pairingVersion=2` and `expiresAt=<Unix seconds UTC>` together. Set the deadline from the native five-minute attempt timer. Treat absence of both fields as the legacy macOS format. Reject a partial pair, duplicate field, unknown version or invalid deadline with restart guidance. The browser bounds the lifetime locally and rechecks it at submit. Only `state`, `challenge` and `redirectUri` enter the approval body. The native timer and proof-bound exchange remain authoritative.
2. If sign-in is needed, save the validated public tuple in this tab before login navigation, including automatic session-loss navigation. Set an upper bound of five minutes, shortened by any earlier helper deadline; reload cannot extend it. Use the existing local or organization sign-in entry with fixed `return=helper`. Bind that intent to the local attempt or authenticated external attempt. Only an eligible normal-session completion may route to the fixed management path `/account/helper/?resume=1`. Preserve required MFA, password-change and recovery handling. If a mandatory password-change flow requires fresh login, retain the tab intent only while valid. Ordinary login and external reauthorization keep their existing destinations.
3. On resume, recover the tuple only from the same tab, revalidate it and re-read the active session. Missing/expired state or unavailable tab storage displays restart guidance; a stale request must not resume another tab's pairing. Never accept a free-form return destination. The identity provider receives no native verifier, token or callback details.
4. Show the controller origin, signed-in identity, access scope, **Cancel** and **Pair helper**. Use one focused confirmation with inline feedback. Only the primary action can send the existing same-origin CSRF-protected `POST /api/v1/ssh/helper/approve`. Suppress duplicate submits while pending. Verify the returned loopback URL against the exact requested URI and state and the one-use code shape before automatic navigation. The helper exchanges the code and verifier at the existing exchange endpoint.
5. Cancel clears this tab's pending request and never calls approval or exchange. For a validated `pairingVersion=2` request, send only a state-bound cancellation result to the exact listener so it stops waiting immediately. Define it as `?state=<state>&error=access_denied`; accept exactly those two single fields, once, on the original callback. For a legacy Mac helper, dismiss locally and allow its bounded listener to expire. On failed or timed-out exchange, show recovery in the helper. Browser wording distinguishes approval received from completed pairing.

**Verification.** Cover local and organization login, session expiry, required local MFA/password change, explicit cancel, refreshed or late return, malformed request, changed callback, one-use exchange and account mismatch. Ensure the legacy Mac link and ordinary logins remain usable. See [qualification](../quickstart.md).
