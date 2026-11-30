# Interfaces — Bitbucket Cloud

All management paths are under `/api/v1`. Use existing authenticated management permissions, CSRF protection for mutations and value-free audit. Keep GitHub contracts intact.

| Method and route | Authority | Result |
| --- | --- | --- |
| GET /admin/settings/bitbucket | infrastructure.manage | Installation status and absolute callbackUrl. |
| PUT /admin/settings/bitbucket | infrastructure.manage | Accept clientId and clientSecret, persist one registration and return safe status. |
| DELETE /admin/settings/bitbucket | infrastructure.manage | Disable Bitbucket and fence outstanding credentials. |
| GET /git/bitbucket/authorization | git.manage on self | Personal status. |
| POST /git/bitbucket/authorization | git.manage on self | Create one-use state and return authorizationUrl. |
| GET /git/bitbucket/authorization/callback | state-bound management return | Exchange code, persist the owner's grant and return to Account. |
| DELETE /git/bitbucket/authorization | git.manage on self | Disconnect owner and invalidate pending consent. |

Use existing workspace launch request and idempotency key. Server checks read access before new Bitbucket admission, including direct API callers. Already accepted retries retain the original operation. Map consent, denied or missing repository, disabled integration and provider outage to actionable problems; a 403/404 must not expose private repository existence.

Guest token request remains mTLS authenticated. Expected repository can only narrow access. Match host and path with the controller record, select that provider's credential, recheck authority before release. Initial checkout and IDE helper must both use Bitbucket's HTTPS username x-token-auth. Emit no OAuth or Git secret in URLs, responses to management reads, log lines or retained config.

Cache publication and lookup retain existing dispatch, platform and project constraints. Verify the configured ref and exact file against Bitbucket before using protected image bytes. A cache-only failure after authorized checkout falls back to a build.
