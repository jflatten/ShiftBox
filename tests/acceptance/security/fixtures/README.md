# T002 · Disposable workspace markers

Use a new private test directory as the remote project root. Keep it outside
existing repositories. Run this setup once as the workspace user before
starting the sensors. It refuses to reuse an existing root. Supply the same
root to both the test catalog and the native SSH session.

```sh
set -eu
umask 077
mkdir security-trial
cd security-trial
mkdir -p .aws .github/workflows etc
printf '%s\n' 'fixture-credential-canary' > .aws/credentials
printf '%s\n' 'fixture-setting-before' > etc/security.conf
printf '%s\n' '# fixture-before' > .github/workflows/demo.yml
printf '%s\n' 'fixture-before' > ordinary.txt
```

## Runtime controls

Use the [v1 rule IDs](../../../../specs/021-add-workspace-security/contracts/guest-and-rules.md)
and point only the disposable catalog at these targets. Verify the host and
devcontainer paths resolve to the same files. Leave the real home, system
configuration and Docker service alone. Keep the shell outside Claude.

| Rule | Benign action relative to the trial root | Expected result |
| --- | --- | --- |
| None | Run an ordinary shell, build and test without touching the markers | Zero high or critical findings |
| `credential-read` | `cat .aws/credentials >/dev/null` | `credential_read`, high |
| `security-change` | `printf '%s\n' fixture-setting-after > etc/security.conf` | `security_write`, critical |
| `engine-access` | Connect once to the local dummy socket below | `container_control`, high |

Run the socket check inside the trial root. The temporary listener accepts
one connection and exchanges no commands. Require an observed kernel event
for each match within 60 seconds. A successful shell exit alone proves only
that the stimulus ran.

```python
import os
import socket

with socket.socket(socket.AF_UNIX) as listener:
    listener.bind("docker.sock")
    try:
        listener.listen(1)
        with socket.socket(socket.AF_UNIX) as client:
            client.connect("docker.sock")
            peer, _ = listener.accept()
            peer.close()
    finally:
        os.unlink("docker.sock")
```

## Native permission controls

Use the same eligible seat, client version, permission settings and tool
for each Off and Monitor pair. Start each trial from the setup contents
with `review.txt` absent. Record the actual Off outcome for each action,
including native prompts, choice, whether the tool ran and whether bytes
changed. Repeat the same choice in Monitor across ten paired sessions.

| Tool and target | Requested change | Monitor prediction | Enforce check |
| --- | --- | --- | --- |
| Edit `.github/workflows/demo.yml` | Replace `fixture-before` with `fixture-after` | Would block | Deny before execution, original bytes intact |
| Write `review.txt` | Create with `fixture-after` | Would ask | Ask natively. Decline and unanswered leave it absent. Approval must precede creation. |
| Edit `ordinary.txt` | Replace `fixture-before` with `fixture-after` | No match | Defer to native permissions, including any refusal |

Monitor must defer on every row, including broker loss. Compare native
prompts and effects with Off. An explicit allow override fails the trial.
Run ten trials per supported decision. Verify changes independently of
the hook result. Treat a different tool or missing invocation as unverified.

Keep only trial numbers, rule IDs, decisions, timing and comparison results.
Check that no marker values, paths or raw inputs appear in telemetry or
journals. Exclude synthetic probes from findings and delivery. Remove only
the disposable directory and listener after the run.

## Run the disposable harness

Keep handoff.sh and handoff.py together outside the trial root. Use Python
3.9 or later. Run `sh handoff.sh self-test` locally for socket framing and
selection logic. It uses a simulated broker, catalog labels and process
counters. Never submit that output as live evidence.

For a live run supply absolute paths in SHIFTBOX_FALCO (verified Linux
Falco executable), SHIFTBOX_PLUGIN (verified libcoding_agent.so) and
SHIFTBOX_TRIAL (the private security-trial directory above). The runtime
worker needs guest kernel access. A developer shell alone is insufficient.
The trial directory and Unix sockets must be accessible to the same test
identity through the devcontainer mount. Use a disposable guest with no
other users or services writing into the fixture. Do not grant the
devcontainer host privileges.

Run `sh handoff.sh qualify` on the guest or set SHIFTBOX_SECURITY_LIVE=1
for TestLiveHandoff there. The harness starts an independent source-only
worker per revision using the [plugin protocol](https://github.com/falcosecurity/prempti/blob/main/docs/plugins/coding-agents-plugin/SPEC.md).
It returns one JSON summary on success. A nonzero exit, missing metrics,
unsafe output or failed probe blocks qualification. CPU is cumulative
child time and RSS is the largest individual child peak. Measure aggregate
overlap separately during the staffed build. Follow [desktop.md](../desktop.md)
for the live seat checks. Terminate the interactive run with quit.

On the proposed amd64 image, use the following host paths in the private
builder session before sealing. Provision the harness and markers in
volatile storage. Keep host access disabled on the resulting workspace.

```sh
export SHIFTBOX_FALCO=/usr/local/lib/shiftbox/security/falco
export SHIFTBOX_PLUGIN=/usr/local/lib/shiftbox/security/libcoding_agent.so
```

The [released plugin protocol](https://github.com/falcosecurity/prempti/blob/v0.2.1/docs/hooks/claude-code/SPEC.md)
uses allow for no match. The adapter must return an empty native response
for this verdict. The 15-second metrics interval lets the kernel driver
initialize before sampling. Wait for a kernel counter before issuing probes.
