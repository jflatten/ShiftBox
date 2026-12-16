# OTLP Logs export contract

One optional administrator-managed endpoint per installation. Off by default. A successful synthetic test acknowledges the receiver only. The operator owns subsequent collector routing. Delivery is independent of dashboard state, notices and the agent verdict path.

## Wire and privacy

POST an OTLP/HTTP binary protobuf ExportLogsServiceRequest to the configured full HTTPS URL (suggest `/v1/logs`), content type `application/x-protobuf`. One LogRecord per request. Resource service.name is shiftbox. Use observed event time when valid and controller receipt as observed time. Body is a fixed safe summary. Map low, medium, high and critical to severity numbers 9, 13, 17 and 21 and retain original labels.

| Attribute under shiftbox.* | Value |
| --- | --- |
| schema.version, occurrence.id, finding.id | Version 1 and stable opaque references |
| project.id, workspace.id | Controller-derived references usable for correlation |
| source, rule.id, decision, mode | Validated categories and applied policy mode |
| ruleset.commit, phase, reason, resource.class | Pinned identity and approved categories |

Do not export raw sensor records, names of users, arbitrary guest strings, review changes or notes. Test events are explicitly synthetic and contain no production identifiers. Apply filters on admission using the occurrence's recorded decision. OR within category, AND across categories. Existing backlog retains its admitted selection.

## Endpoint controls

- Validate HTTPS destination syntax, reject embedded credentials, fragments, redirects and secret-bearing query parameters. Restrict requests and DNS resolution to the approved destination, including on retry. Block local management, loopback, link-local and metadata targets while supporting private collectors. Bound connect, response size and total request time. Keep network work outside database transactions.
- Offer bearer, secret custom headers or mutual TLS. Reject invalid or reserved routing and framing headers. Validate certificate/key pairing, expiration, hostname and trust chain, including optional private CA. Use identical validation on tests and deliveries. Display expiry and configured indicators only. Never send prior credentials to a changed URL. Re-enter authentication for the new target.
- Use an installation-scoped encryption purpose per secret and destination. Do not use developer secret scopes. Disabling stops dispatch and new admission. Retain pending records under normal expiry until resumed or explicitly handled.
- Serialize target changes with dispatch. Complete or bound outstanding requests before committing. Bind a short-lived review token to the administrator, current and proposed endpoints, configuration revision and queue membership revision. Increment membership revision on admission, removal or retargeting. In the commit transaction recheck authority and these bindings. A stale set, even at equal count, returns a conflict with no routing change. Require fresh confirmation. Credential-only changes never need this token. Show safe old and new targets, affected count and irreversible consequence. Neither Transfer nor Discard is preselected. Commit revision, retargeting or removal and audit together. Cancel or failure leaves old routing intact. Same-target credential rotation changes no queue identity and requires no queue choice.

## Delivery outcomes

| Endpoint result | Queue behavior |
| --- | --- |
| 200 with valid full success, including empty protobuf | Acknowledge and remove only the claimed ID |
| 200 partial success | Never replay. Zero rejected records means accepted with warning. One rejected record is permanent loss. |
| Timeout, interrupted connection, HTTP 429, 502, 503 or 504 | Retry same ID using Retry-After when provided or bounded exponential backoff with jitter |
| Other permanent rejection | Record terminal failure, remove from pending and increment visible rejection count |
| Invalid response or TLS configuration failure | Never mark successful. Surface safe error and hold for retry within age limit. Never weaken trust. |

Use a single controller worker with bounded claims. Recover expired claims after restart. Uncertain delivery may duplicate an ID. Apply age expiry before admission and dispatch. At capacity, count and drop the new export only, preserving already accepted entries. Require positive limits and maximum age no greater than evidence retention on either settings write. Reject a reduced capacity below current occupancy. Show affected expiry before reducing maximum age. Record losses by cause independently of current connectivity. Manual retry advances pending attempts subject to receiver backoff. A successful response cannot erase historical losses. See the [OTLP response contract](https://opentelemetry.io/docs/specs/otlp/).
