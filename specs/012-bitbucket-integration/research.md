# Research — Bitbucket Cloud

| Decision | Rationale |
| --- | --- |
| Workspace OAuth consumer, authorization-code flow | Supports per-developer delegated HTTPS Git for a self-hosted ShiftBox installation. An operator registers a fixed management callback. A shared project token would act independently of the launching user. |
| Repository write scope | Includes read/clone and push subject to the developer's rights. Consumer scopes are fixed. Reject unexpectedly broad capabilities before storing tokens. No pull-request or Pipelines scope is necessary. |
| Rotate on demand | Use the response expiry, persist both replacement tokens together, serialize renewal, and let disconnect win over concurrent work. Atlassian expires unused refresh tokens after three months. |
| Separate Git and API transports | Git uses x-token-auth over HTTPS at bitbucket.org. REST uses a bearer header at api.bitbucket.org. Keep credentials out of remote URLs and redirect targets. |
| Verify cache from source | Use repository metadata, branch/tag refs and immutable commit source contents. Verify file type/path as well as bytes, decline uncertain evidence, and preserve the normal local build. |

[Atlassian OAuth](https://support.atlassian.com/bitbucket-cloud/docs/use-oauth-on-bitbucket-cloud/) · [Scope definitions](https://developer.atlassian.com/cloud/bitbucket/bitbucket-cloud-rest-api-scopes/) · [Token rotation](https://community.developer.atlassian.com/t/oauth-2-0-and-api-authentication-changes-for-bitbucket-cloud/99003) · [Refs](https://developer.atlassian.com/cloud/bitbucket/rest/api-group-refs/) · [Source](https://developer.atlassian.com/cloud/bitbucket/rest/api-group-source/)

Current code has GitHub-specific admission UI, token formatting, repository validation and origin checks. The test in `ui/tests/e2e/template-sharing.spec.ts` explicitly supplies a helper. A Bitbucket workspace must pass the equivalent Git operation using only its installed configuration.
