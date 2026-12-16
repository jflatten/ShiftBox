# Phase 0 · Security design decisions

These are engineering proposals for [021](spec.md). Source review establishes feasibility constraints. Only the [qualification runs](quickstart.md) can establish supported combinations.

## Collect runtime and tool evidence separately

**Decision** — Bake pinned, checksum-verified Linux artifacts into the workspace image. Run a supervised host Falco sensor with modern eBPF and a separate Prempti source-only Falco worker. Load only release-approved binaries and plugins. Record licenses, versions, kernel, driver and rules compatibility in the image evidence. Measure normal builds on Small, including memory, CPU and kernel drops.

**Rationale** — The [Falco driver](https://falco.org/docs/event-sources/drivers/) sees kernel activity. The [Prempti plugin](https://github.com/falcosecurity/prempti/tree/main/plugins/coding-agents-plugin) requires syscall input disabled, all matching rules and a private HTTP verdict loop. Its alerts describe requests. Neither guest source can prove identity or data theft. Track [dropped events](https://falco.org/docs/troubleshooting/dropping/) separately from transport loss.

**Alternatives** — One process conflicts with the documented configuration. A controller-host probe misses VM activity. Unfiltered default rules generate routine shell noise and can output commands. Use fixed safe output fields, including in local logs and errors.

## Native decisions and uninterrupted updates

**Decision** — Install a stable remote command hook before the first supported session, even for an initially inactive policy. Run its adapter in the devcontainer path context. Stage replacement workers separately and switch the active pair through a single local selection. Qualify the interface in [guest and rules](contracts/guest-and-rules.md) before relying on it.

**Rationale** — [Desktop SSH](https://code.claude.com/docs/en/desktop) can omit copied plugin hooks. [Prempti configuration](https://github.com/falcosecurity/prempti/blob/main/docs/plugins/coding-agents-plugin/SPEC.md) can restart workers. [Interceptor error handling](https://github.com/falcosecurity/prempti/blob/main/docs/hooks/claude-code/SPEC.md) can deny on outage or explicitly allow. Monitor requires a neutral response even then. Exercise the existing paired helper with an eligible seat and ten baseline comparisons. Prove local path resolution, no duplicate invocation, policy continuity, native approval and no retained raw input. A missing hook is a visible gap.

**Alternatives** — Copying desktop configuration on demand, changing settings mid-session, generic fail-open, or independently reloading two processes cannot establish the required behavior. No additional inference, helper install or Codex support claim. If the paired client cannot honor decisions or the VM cannot stage the pair, block that release claim and return for design review.

## Immutable policy source

**Decision** — Use one administrator-specified HTTPS Git remote, optional dedicated read-only credentials sealed in the controller, and a reviewed, bounded rules manifest. Add distro Git to the controller runtime image for [ref discovery](https://git-scm.com/docs/git-ls-remote) and [object inspection](https://git-scm.com/docs/git-cat-file). Fetch into a disposable bare repository with no checkout, inherited configuration, hooks, submodules or redirects. Read the fixed file at the verified commit. Constrain execution time, output, disk, network destinations and credentials. Keep a verified snapshot for unavailable remotes.

**Rationale** — The current runtime image lacks Git. The workspace checkout uses the developer's provider grant. Installation security policy must remain independent of that grant and its lifecycle. A constrained set of [rule elements](https://falco.org/docs/concepts/rules/basic-elements/) allows both sections to be validated before activation without granting arbitrary logging or plugin configuration.

**Alternatives** — Provider-specific APIs duplicate integrations. Tag strings move. Passing repository configuration to privileged engines would make arbitrary output and executable extension choices part of the trust boundary.

## Delivery, identity and UI

**Decision** — Persist desired state first. A guest-initiated authenticated long poll returns on a committed policy change. Reconnect by revision. Keep ordinary lifecycle polling independent. Use the existing revocable management event-stream pattern for UI invalidation and authorized, cursor-based reads. Store findings, history, notice eligibility and the export queue in the installation database.

**Rationale** — [Polling defaults](../../documentation/architecture/validation-and-engineering-defaults.md) cannot signal a change immediately. Existing [communication boundaries](../../documentation/architecture/architecture-and-communication.md) exclude inbound guest listeners. The current notice handlers scope receipts per user but publish globally. Extend eligibility on read and receipt with a system origin. Reuse Mantine core tables and buttons for accessible trends and TanStack Query for refresh.

**Alternatives** — A separate broker, dedicated search service and external notification product expand deployment and backup responsibilities. Browser-only access checks leave history exposed. Timestamp joins cannot reliably attribute agent actions.

## Portable export

**Decision** — Use generated OTLP Logs protobuf messages already in the Go module graph and a bounded HTTPS client. Send one occurrence per request initially. Use one durable retry owner and a stable identifier. See [export contract](contracts/export.md).

**Rationale** — [OTLP](https://opentelemetry.io/docs/specs/otlp/) defines partial rejection counts without per-record identities. Single-record requests make losses attributable. A receiver acknowledgement ends ShiftBox delivery. Organization-managed collectors can handle [Splunk HEC](https://help.splunk.com/en/splunk-observability-cloud/manage-data/splunk-distribution-of-the-opentelemetry-collector/get-started-with-the-splunk-distribution-of-the-opentelemetry-collector/collector-components/exporters/splunk-hec-exporter) and [CloudWatch authentication and headers](https://docs.aws.amazon.com/AmazonCloudWatch/latest/monitoring/CloudWatch-OTLPEndpoint.html).

**Alternatives** — Memory-only retries lose events across restarts. Layering autonomous SDK retries over a database queue obscures endpoint changes and loss counts. Vendor clients and multiple destinations exceed the agreed scope. Measure oldest pending age during normal qualification and revisit batching only with evidence.
