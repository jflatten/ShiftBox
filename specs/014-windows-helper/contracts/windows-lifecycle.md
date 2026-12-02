# Interface contract — Windows helper lifecycle

## Files, identity and process ownership

| Item | Contract |
| --- | --- |
| Installed program | `%LOCALAPPDATA%\Programs\ShiftBox Local Helper\shiftbox-helper.exe` is stable across upgrades. Both native packages use the same fixed per-user application ID and reject a wrong native architecture before changing files. Installer and payload show the expected publisher. |
| Data | Keep controller origin, alias history, locks, provenance and pins under `%LOCALAPPDATA%\ShiftBox\Local Helper`. Use current-user permissions. Store the scoped session in Windows Credential Manager, using a ShiftBox-owned target derived from the canonical controller. Never write the token to configuration, command lines or diagnostics. |
| Startup | Register the quoted stable executable under the current user's sign-in startup mechanism (HKCU Run). Maintain one background runner per user/installation. Retain the existing fixed, origin-checked loopback browser bridge; surface a port conflict without exposing another user's account or granting access. |
| OpenSSH | Maintain only the existing delimited ShiftBox block in `%USERPROFILE%\.ssh\config`. Account for existing aliases and includes. Emit Windows OpenSSH-compatible paths and quoting for `ProxyCommand` and the pin file. Use the same renderer or parser when verifying the active alias for the browser. |
| Launch | Obtain the workspace target through the existing controller-authorized flow. For Claude, resolve the supported installed app and registered handler, check version and client compatibility, then activate the encoded `claude://code/new` SSH link. Let Desktop prompt for the target. Use the selected workspace's Linux project folder verbatim when encoding. |
| Missing prerequisite | Present “ShiftBox requires the Windows OpenSSH Client. Ask a Windows administrator to install it, then reopen ShiftBox Local Helper.” If Claude requires a client update, identify Microsoft OpenSSH 9.4 or later and give recovery guidance specifically for Claude. |

Use native file locks for runner, reconciliation and shared alias reads, ACL-preserving replacement for existing files, and non-overwriting first-pin publication. Recognize CRLF and preserve the user's bytes outside the block, including personal includes and unrelated changes made after installation. Decode the proxy's streams as binary and handle disconnect/cancellation. A native UI launch must not write diagnostic text into SSH standard output.

Windows first launch uses portable origin entry directly. It can prompt and remember the controller without a macOS bundle resource. Keep the Mac controller-specific and portable bundle formats compatible.

Setup registers startup and starts the helper in the installing user's desktop session on both fresh install and upgrade, including when Setup runs as administrator. The single per-user runner owns a branded notification-area icon with the tooltip **ShiftBox Local Helper**. Restore the icon after Explorer restarts and remove it when the runner stops.

## Upgrade, removal and retry

The installer calls its installed, absolute `shiftbox-helper.exe` directly with `maintenance stop` before replacement or `maintenance uninstall` before removal. Both commands run under the installing user, work offline, and return 0 only when their operation is complete (already stopped or already clean counts). On failure, return nonzero with an actionable diagnostic and leave program files and registration available for retry. `stop` leaves runtime state intact. `uninstall` stops the owned runner, prevents it from recreating state during removal, and cleans local state before reporting success. Delete the saved origin only after removing its credential, so a retry can still identify it.

1. Run the newer signed installer under the same standard account. Locate this installation by stable ID, directory and user identity. Coordinate shutdown with the owned runner and wait for in-use files. Report a busy personal session and allow retry if files cannot be safely replaced. Never stop processes by image name across users.
2. During upgrade, retain the pairing, origin, alias history, pins and SSH block. Install the new binary at the stable path, restore startup and resume the runner once. A failed update must preserve user state and allow repair by rerunning the installer.
3. On explicit uninstall, quiesce the runner before it can recreate state. Invoke the installed helper's local cleanup while its executable is still present. Remove the exact managed SSH block and credential targets for this installation, then its pins, settings and owned data. Handle missing entries idempotently. Remove a helper-created empty SSH config only if still exclusively owned. Preserve personal files, their ACLs, other applications' credentials, and other users' installs.
4. The uninstaller removes the fixed program files, owned shortcuts, startup and Installed apps registration. If owned state could not be cleaned safely, report the remaining item and enable retry before removing the cleanup executable. Reboot or sign-in must not resurrect an uninstalled helper. Network connectivity, AWS access and controller credential revocation are unnecessary for local removal.

## Build handoff

The proposed packaging entry point is `platform/helper/windows/package.ps1`, taking the repository build version, native architecture and output directory; the protected signing job supplies publisher configuration and signing access out of band. Build both targets from one revision. Use a pinned and integrity-checked Inno compiler; sign the helper before packaging, then the uninstaller and installer. Verify Windows Authenticode policy, timestamp, expected publisher and payload architecture before staging. Stable package identity and executable path apply to both test versions used for upgrade qualification.

For each architecture, hand the controller build a named artifact, SHA-256 of the final signed bytes, source revision, and immutable artifact ID or private object version. Verify before embedding; keep artifacts out of static routes. A missing signer, invalid signature, different revision, missing installer or digest mismatch fails the candidate. The independent macOS producer continues to provide its existing DMG.
