# Proposal for extensible security evidence

**Status** Design approved December 15, 2026. Applies to [feature 021](spec.md), especially FR-005, FR-010 and FR-011. Collection capabilities require separate qualification before activation.

## Approved direction

Adopt a **versioned field catalog and a generic viewer for each occurrence**. Give reviewers a short summary followed by every field the event can safely disclose. Give rule authors a separate way to inspect the full field inventory, including restricted fields and missing capabilities. Adding a rule that uses already approved fields should require no controller schema change, UI code or new guest image.

Keep the ban on raw credentials, environment values, argument strings, prompts and file contents. Amend FR-011 narrowly to allow exact paths and names reconstructed from independently reviewed identifiers. An arbitrary guest-supplied filename, process title, username or variable name can itself contain a credential. Showing every arbitrary string verbatim is incompatible with the confidentiality requirement.

## What the sources establish

[ShiftBox's tested image](evidence.md) pins Falco 0.45.2 with libs 0.26.1 and Prempti's coding-agent plugin 0.2.1. The recommendations below use the upstream interfaces and the current adapters. Additional fields still need qualification on that image.

| Question | Evidence available | Boundary |
| --- | --- | --- |
| Which fields exist? | Falco's [field reference](https://falco.org/docs/reference/rules/supported-fields/) and [CLI](https://falco.org/docs/reference/daemon/cli-arguments/) describe source-specific fields. The [plugin API](https://falco.org/docs/reference/plugins/plugin-api-reference/) declares types, lists, arguments and compatible event sources. | A global documentation page cannot establish which plugins, arguments or fields a particular release supports. |
| Which fields reach an alert? | A rule's output and [additional JSON fields](https://falco.org/docs/concepts/outputs/formatting/) populate `output_fields`. Extra fields can be scoped by rule, source and tags. | Conditions do not automatically emit their operands. Appending fields leaves prior output intact. [Some values can be missing](https://falco.org/docs/troubleshooting/missing-fields/) even for supported fields. |
| What reaches ShiftBox today? | The [Falco adapter](../../internal/guest/security_runtime.go) checks cgroup scope and reduces process and parent names to categories. The [hook](../../internal/guest/security_hook.go) checks Edit and Write targets. The [broker](../../internal/guest/security_prempti.go) sends Prempti a digest, synthetic working directory and generated call ID. | The [pinned plugin](https://github.com/falcosecurity/prempti/blob/v0.2.1/CLAUDE.md) exposes more fields than this integration supplies. Its synthetic values cannot identify a real path, original tool call or developer. |
| Who was involved? | The [access model](../../documentation/architecture/identity-access-and-browser-security.md) distinguishes the owner from an authorized administrator. [SSH](../006-workspace-ssh/contracts/ssh.md) uses the devcontainer developer account. | A UID, login name, session label or concurrent connection alone cannot identify a person. A compromised guest can falsify reported observations. |

## How the catalog works

1. **Discover at build time.** With the exact pinned configuration and plugins for each worker, inventory event sources, plugin versions, field definitions and supported events. Use `falco --list=syscall --format json` and `falco --list=coding_agent --format json` with the respective configuration. Check the [pinned CLI implementation](https://github.com/falcosecurity/falco/blob/0.45.2/userspace/falco/app/options.cpp). Supplement CLI output with trusted plugin descriptors for field families, hidden fields and required key or index arguments. Keep internal and filter-only fields marked as such. Validate extraction using synthetic events. Record unavailable or untested combinations explicitly.
2. **Version the inventory.** Bind its digest to the engine, driver, plugin versions, source configuration, sanitizer version and release. Distribute approved descriptors with the release. A guest advertises supported digests. Only controller-approved descriptors define labels, types and disclosure policy. Retain historical descriptors for as long as corresponding evidence exists.
3. **Describe each field once.** Key by source, provider, field name and approved argument or transform. Keep its native type, cardinality, units, valid event kinds, provenance, display group, order, sensitivity, transformation, audience and limits. Represent open-ended arguments as families, such as `evt.arg[index]`. Never enumerate arbitrary guest-provided keys or use an alias as proof of safety.
4. **Compile a per-rule capture plan.** At validation, resolve the rule's source, metadata, output references, transformations and extra fields against the inventory. Include source-specific defaults and all eligible declared fields. Resolve aliases back to their inputs. For composite outputs, retain eligible typed components separately. Validate required fields, optional fields and costs. Reject unsupported mandatory fields before activation. Show optional gaps in the existing Rulesets validation step. Pin the plan digest to the deployment revision.
5. **Constrain output at its origin.** Generate a safe constant message and explicit structured fields. Replace any untrusted output template before enabling a rule. Never globally enable suggested plugin fields or forward opaque JSON. Restrict local extraction to the approved plan. Never select secret-bearing fields for output. Keep private intermediate values inside the existing trusted guest boundary with no logging, spooling or error echo.
6. **Validate each report independently.** The controller binds source event ID, workspace, generation, revision, rule and plan. Check exact field IDs, cardinality, type, range, reference membership and disclosure class. Reject foreign plans, unknown wire IDs, duplicate fields and invalid values with safe counters. Suppress unknown source values locally and report an inventory mismatch without losing the underlying detection. Apply ordinary idempotency to the complete canonical event. Preserve the original on conflicting retries.

The [current rule compiler](../../internal/security/rules.go) accepts a narrow manifest. This proposal extends evidence for supported rules. Supporting arbitrary native Falco YAML, installing plugins or extending enforcement to additional tools would require separate review. The viewer has no dependency on the current predicate names.

### Coverage across rule families

Include the alert envelope as well as extracted fields. Preserve event time, source, approved rule identity, priority, reviewed tags and rule metadata, including the distinction between source priority and ShiftBox severity. Take static metadata from the issued snapshot. Keep runtime values on their own occurrence. Suppress formatted messages and opaque exception text. Never deserialize arbitrary JSON embedded inside a string as a second event.

| Example outside today's rules | What a reviewer can inspect | What stays private |
| --- | --- | --- |
| Rename across directories | Source and destination as separate path references, operation, UID and result | Unapproved path segments |
| Outbound network connection | Address family, reviewed endpoint or zone, port, protocol and process instance | Payloads, headers and arbitrary URLs |
| Process launch | Executable reference, parent, PID, start time, login UID and recorded process attributes | Argument vector and environment |
| Plugin with a keyed attribute and list | Approved key, typed values, units, original ordering and explicit omission status | Unreviewed keys, values and opaque nested payloads |

Model disclosure independently of the rule. For example, a reviewed port may use a bounded integer, an account name may require a trusted lookup, and an arbitrary string defaults to withheld. A transformed field inherits the most restrictive input classification unless the release explicitly approves that transformation. Filter-only fields remain discoverable in the authoring catalog. Hidden internal fields stay in the qualification inventory. The reviewer sees the occurrence's applicable plan, with an optional catalog view for fields outside it.

## Attribution and disclosure

| Evidence | Candidate fields or authority | Proposed reviewer presentation |
| --- | --- | --- |
| Owner and connection | Controller-owned user, project, workspace, generation and authenticated access records | Show owner and connected account separately. Resolve stable account references to authorized display names. Mark renamed or unavailable accounts. |
| Operating-system user | `user.uid`, `group.gid`, `user.loginuid`, `user.name`, `user.loginname` | Show numeric IDs with their namespace and source. Keep root UID 0 valid. Treat unset audit IDs as unavailable. Resolve names only from trusted account mappings. |
| Process and parent | `proc.pid`, `proc.vpid`, `proc.pid.ts`, `proc.ppid`, `proc.ppid.ts`, `proc.name`, `proc.pname`, `proc.exepath`, `proc.exe_ino` | Show host and container PIDs separately, start time and recognized executable. Preserve unknown executable plus observed PID. Truncated or mutable process names alone cannot verify binary identity. |
| Operation and result | `evt.type`, `evt.failed`, `evt.rawres`, event-specific flags | Show the operation, result and safe error category when available. Distinguish attempted, opened, data transferred and unknown. A file open does not prove a read. Existing successful-open rules miss failed attempts. |
| Files, renames and sockets | `fd.type`, `fd.name`, `fs.path.name`, `fs.path.source`, `fs.path.target`, `fd.dev`, `fd.ino` | Interpret by event and descriptor type. Keep both rename endpoints. Distinguish an observed exact match from a suffix, policy target or unresolved alias. A socket tuple is not a file path. |
| Network, workload and future plugins | For example `fd.lip`, `fd.rip`, `fd.rport`, `container.id`, plugin-defined scalar and list fields | Render through the same descriptors. Qualify collection and disclosure separately for internal addresses, container metadata and externally supplied labels. |
| Agent activity | `agent.name`, `agent.hook_event_name`, `agent.permission_mode`, `tool.name`, `tool.use_id`, `agent.session_id`, `tool.file_path` | Capture approved enums and workspace-scoped opaque call and session references at the original hook. Keep policy action, request, observed permission outcome and execution distinct. Unsupported stages remain unknown. |

### Linking a connection to a process

Issue a short-lived opaque connection reference at authenticated access. Bind it to the workspace, generation, account and channel on the controller. The trusted guest supervisor records which isolated launch scope belongs to that reference. Join only through that scope and a process identity that includes boot, PID namespace, PID and start time. Require explicit qualified lineage across forks. End attribution on reuse, ambiguous ancestry, shared IDE servers, lost tracking or a generation change.

For Prempti, [Unix peer credentials](https://man7.org/linux/man-pages/man7/unix.7.html) can identify the process connecting to the local broker. Label it **Hook caller**. It may be the adapter, not Claude or the process performing a file operation. A verified connection and a guest-reported link have different trust levels. Show **Actor unknown** without an unambiguous binding. Never join a runtime event to a tool call solely by timestamp, path or owner.

### Paths and environment names

- Compare path observations locally against a separately approved target dictionary. Send a target reference and match type. Resolve a complete path only for an exact reviewed match in the correct filesystem namespace. A trusted root plus reviewed relative target can also supply a display path when the root mapping is verified. Retain a suffix or resource class otherwise. Never reconstruct a home directory from an email or assume an alias points to a particular file.
- Falco's [process environment field](https://falco.org/docs/reference/rules/supported-fields/) contains values. Exclude `proc.env`, indexed lookups, ancestor environments and derived dumps from output. Presence in a process environment does not establish access. [Linux getenv](https://man7.org/linux/man-pages/man3/getenv.3.html) can search process memory without a syscall. Neither current sensor provides universal variable-read evidence.
- For managed bindings, instrument the trusted delivery point to emit **Variable injected** with a preapproved name ID, only upon actual injection. If a supported runtime provides a name-only lookup callback, separately qualify **Variable lookup observed**. Do not enable general process-memory inspection. Without a suitable source, display **Lookup visibility unavailable**.
- The [secret resolver](../../internal/guest/secret.go) can separately attest to **Secret resolved** under authenticated VM authority. A secret key need not be an environment name. Do not infer injection, delivery to a process or use. Keep personal key names private unless specifically authorized. The evidence builder takes only an approved ID and outcome, never the returned bytes.

## Event contract and reviewer experience

Extend the [guest contract](contracts/guest-and-rules.md) with an optional negotiated evidence version. Keep existing event fields and detection semantics. Store a bounded collection of typed entries on each occurrence, bound to its original plan. Keep source event time distinct from hook receipt, broker decision and controller receipt times. Label the actual clock source and precision. A finding may group events across revisions. Never copy the newest event's metadata onto older occurrences.

Illustrative extension for a synthetic file-open event, with readable catalog keys standing in for immutable descriptor IDs:

```json
{
  "evidenceVersion": 2,
  "planRef": "example-runtime-v2",
  "fields": [
    {"id": "user.uid", "value": 1000},
    {"id": "proc.pid", "value": 4821},
    {"id": "proc.pid.ts", "value": "1797368169438311422"},
    {"id": "evt.type", "value": "openat"},
    {"id": "evt.failed", "value": false},
    {"id": "fd.name", "targetRef": "aws-default-file", "match": "exact"},
    {"id": "user.loginuid", "state": "unavailable"}
  ]
}
```

Use booleans, bounded numbers, lossless decimal strings for 64-bit integers and nanoseconds, normalized addresses, approved enums, references and bounded typed lists. Preserve zero, false and empty lists. New native types require a reviewed mapping. Keep the existing 100-event and 256 KiB report limits. Split batches as needed. Reject oversized plans before activation. Report partial evidence explicitly if a list exceeds its bound. Never truncate a sensitive string into a supposedly safe one.

In **Rulesets → Validate**, display the source inventory, selected fields, unsupported capabilities, transformations and withheld categories. In **Alerts → Finding details**, use the existing [Carbon structured list](https://www.carbondesignsystem.com/building-blocks/core/components/structured-list/guidelines) for owner, actor, process, action, target, location and precise UTC times. Keep critical evidence visible. Add **All metadata** per occurrence using a searchable [Carbon data table](https://www.carbondesignsystem.com/building-blocks/core/components/data-table/guidelines) with Mantine Table, TextInput and labeled state chips. Show field label, native key, value, origin and status. Expand lists inline and stack rows on phones. Render values as escaped text. Never turn paths or addresses into automatic links.

Return catalog descriptors once per plan in the administrator detail response. Group entries by occurrence and resolve stable IDs against that plan. Render an unfamiliar approved scalar or list with its declared type even when there is no specialized display. If its historical descriptor is missing, show an evidence gap and suppress its value.

Use the plan to distinguish **Observed**, **Policy-derived**, **Withheld**, **Unavailable**, **Unsupported** and **Not collected**. A withheld row contains no underlying value in the API, DOM, accessibility tree or clipboard. Show counts and reasons for partial data. Preserve selection, keyboard focus, live pause and review drafts. Legacy events retain their original evidence with a version label. Do not backfill facts that were never captured.

### Security boundary

Restrict extended fields to authorized administrator investigations. Keep the [owner projection](contracts/management.md), [OTLP allowlist](contracts/export.md), notices, audit summaries and ordinary list responses unchanged. Apply existing retention and deletion to evidence and its mappings. Recheck permissions on every read and clear cached details when access changes. Exclude raw strings, buffers, command lines, transcripts, environment blocks, arbitrary annotations and hashes of secret values from storage, diagnostics, replay queues, backups and exports. Static rule names, tags, output aliases, variable names and catalog text also require review. A rule cannot grant itself new disclosure rights.

## Acceptance gates before enabling collection

1. Generate and diff both source inventories on the pinned guest. Demonstrate a file open, two-path rename, network connection, process event, agent decision and a synthetic plugin with a list and keyed field. A newly approved field must render without a rule-specific UI branch.
2. Test owner versus administrator, shared developer UID, root, unset login UID, PID reuse, concurrent sessions, restart, rebuild and delayed reports. Ambiguous activity must remain unattributed.
3. Exercise exact and suffix matches, symlinks, differing mount roots, failed opens, unknown executables and different rule targets across revisions. Verify historical rendering after rollback.
4. Use only synthetic canaries in paths, names, nested fields, field arguments, arguments to tools, environment values and errors. Require zero canaries beyond the sanitizer, including logs, live streams, browser payloads, exports and restored backups. Verify injection, lookup and resolution cannot substitute for one another.
5. Verify incompatible guests, unknown field IDs, malformed types, missing fields, large lists, duplicate delivery, access revocation, save and reload, keyboard navigation and phone layouts. Measure CPU, memory, event loss and verdict latency on Small against the existing qualification gates.

## Recommended sequence

Approve the catalog, safe projections and generic viewer first. Qualify identity linkage and exact-path references independently. Introduce managed-name events only where the delivery or lookup mechanism can attest to them. Leave broader rule execution and credential-bearing payloads outside this revision.
