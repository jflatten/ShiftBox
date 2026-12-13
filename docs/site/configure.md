---
layout: default
title: Configure ShiftBox for your team
permalink: /configure/
---

# Configure ShiftBox for your team

Sign in as a ShiftBox administrator after activation. To try one repository first, configure the Git provider that hosts it and launch a workspace. The settings below help you decide what to change before inviting the rest of your team. [Launch your first workspace]({{ '/first-workspace/' | relative_url }})

## Workspace sizes and capacity

Open **Administration → Infrastructure → Platform**. The **Provider** section shows what the deployment can run. A *resource profile* sets the size of one machine. The *capacity budget* limits what all workspaces can reserve together.

| Choice | What it controls |
| --- | --- |
| **Resource profiles** | Choose the EC2 instance type for CPU and memory and the EBS disk size for files and builds. More memory helps large builds. A larger disk helps repositories with large images or dependencies. Disabling a profile prevents new launches that use it. |
| **AMI image** | An Amazon Machine Image (AMI) contains the workspace operating system and guest agent. Select a validated release image to pin a profile to it. Select an AMI family if new workspaces should use its latest compatible validated image. |
| **Capacity budget** | Set total vCPU, memory and disk reservations. For example, an 8-vCPU limit admits four 2-vCPU workspaces if enough memory and disk also remain. A confirmed stop releases CPU and memory. Deletion releases disk. Leave a limit blank for unlimited. AWS quotas and charges still apply. |
| **Inactivity shutdown** | The default idle period is 30 minutes. Set the maximum your organization permits, the list of choices developers may select, and the default from that list. **Unlimited** keeps an idle machine running. Fresh installs offer 30 minutes, 1, 2, 4, 8 or 12 hours, and Unlimited. Shorter timeouts reduce idle compute charges. Each workspace can choose an allowed value under **Settings**. |
| **Launch log retention** | Keep completed launch diagnostics for 1–3,650 days. The default is 30 days. Choose longer if you need to investigate older launches. ShiftBox checks for expired diagnostics every four hours. |

On a fresh AWS installation with a starter catalog, ShiftBox checks the regional AMI and creates **Small**, **Medium** and **Large** profiles. Their starting disk sizes are 32, 64 and 96 GiB respectively, or the AMI’s minimum if larger. ShiftBox chooses an available EC2 type for each size and preserves later profile edits across restarts.

The standard guest built for RC7 supports both GitHub and Bitbucket Cloud on all three sizes. Choose a profile for the resources your project needs. On an upgraded installation, check the profile’s **AMI image** before launching a Bitbucket project. [Update existing profiles]({{ '/upgrade-recovery/' | relative_url }}#review-the-upgrade-change-set)

To use an image you build in your own AWS account, publish its Packer manifest under **AMI families**. [Build and publish a private workspace AMI]({{ '/configure/workspace-ami/' | relative_url }})

### When the resource profile list is empty

If the default image is already available, go directly to **New resource profile**. If you also need an image, use the catalog from your installed release.

1. Under **Platform → Official AWS release**, choose **Official AMI catalog manifest** and select the file for your Region in the matching release archive, for example `catalog/us-east-2.json`.
2. Select **Validate official AMI**. Wait for the check to finish and clean up its temporary EC2 instance. Look for **Validated**.
3. Under **Resource profiles**, select **New resource profile**. Give it a name developers will recognize, select the validated **AMI image**, choose an available **EC2 instance type**, and enter an **EBS disk (GiB)** size within the displayed range. Save the profile. It should now appear in the project’s **Resource profile** menu.

## Image caching

Open **Administration → Infrastructure → Cache**. Caching helps when people repeatedly download the same public images or launch the same project. Both switches default to on in a fresh installation using the revised controller. Existing installations retain their saved choices.

| Setting | What happens when you use it |
| --- | --- |
| **Retain cached image content** | Saves image layers fetched through the controller from public registries. Later requests for those layers can use the saved copy. |
| **Built devcontainer images** | Saves a finished image for eligible future launches of the same project. ShiftBox verifies the source and the launching user’s repository access before reuse. A cache-only failure falls back to a local build. The workspace still checks out its own files and runs its setup. Turning this off stops reuse and removes stored built images in the background. |
| **Cache size (MiB)** | A fresh installation starts with a 14 GiB budget (14,336 MiB). Set how much content the cache may keep. The two kinds of images share this budget and the underlying disk. Increasing the disk size in CloudFormation and increasing this budget are separate decisions. |
| **High watermark (%)** and **Low watermark (%)** | The defaults are 80% high and 70% low. When disk usage reaches the high threshold, ShiftBox removes eligible cached content to bring usage down toward the low threshold. Leave headroom for active transfers. |
| **Cache storage location** | Keep the installation’s cache path to use its provisioned disk. Changing the path lets active pulls finish and starts a new cache at the new location. Old files continue to occupy the previous disk until reclaimed. |

Select **Save cache settings** for the public cache controls or **Save built image settings** for finished images. Check the effective budget and status, then refresh. Under **Cached images**, **Public registry** identifies downloaded layers and **Devcontainer build** identifies a completed project image. A successful workspace can become ready before its image upload finishes. [Troubleshoot a missing built image]({{ '/troubleshooting/' | relative_url }}#browser-and-workspace-problems)

## Enabling Claude Code for your organization

Claude Code starts **Off**. Enable it to let developers open eligible ShiftBox workspaces in Claude Desktop on a paired Mac. Developers use their own Claude Team or Enterprise seats and their existing ShiftBox permissions.

1. Open **Administration → Integrations** and find **Claude Code**.
2. Turn on **Let developers open workspaces in Claude Desktop** and select **Save**.
3. Reload **Integrations** and check that **Claude Code** shows **On**. Developers with access can now find **Open in Claude Code** under **Workspaces → Services**, including for existing workspaces. A stopped workspace also requires permission to start it. [Open Claude Code on a paired Mac]({{ '/workspaces/' | relative_url }}#claude-code-on-a-paired-mac)

To withdraw the launch option, turn the switch off and select **Save**. Running tasks continue under the workspace’s inactivity policy. Existing SSH permissions and saved connections still apply. To keep an individual workspace offline, stop it in ShiftBox. [Stop or resume a workspace]({{ '/workspaces/' | relative_url }}#keeping-files-between-sessions)

## Sign-in and user access

- **Regular sessions.** In **Administration → Settings → Sessions**, set **Session timeout** in whole minutes, hours or days, up to 400 days, then select **Save session timeout**. A fresh installation defaults to eight hours for normal sign-ins. First-login setup uses 30 minutes. Changes apply at the next sign-in. This controls how long the browser session lasts. **Inactivity shutdown** controls the running machine.
- **Accounts.** Under **Administration → Users**, select **Add local account** and enter the person’s email. Choose **Member** for a developer or **Administrator** for someone who manages the installation. Save the one-time temporary password and deliver it privately. The user changes it at first sign-in.
- **GitHub access.** Under **Administration → Integrations**, use **Manage repository access on GitHub** to change the selected repositories. **Revoke access** removes the app installation for the whole team. To restore access after revocation, reinstall and verify the app, then have each workspace owner reconnect their own GitHub account. [Configure the GitHub App]({{ '/first-workspace/' | relative_url }}#configure-the-github-app)
- **Bitbucket access.** An administrator registers the workspace OAuth client once. Each developer connects their own Bitbucket account in Personal settings. Both integrations can be enabled on the same installation. [Configure Bitbucket Cloud]({{ '/first-workspace/' | relative_url }}#configure-bitbucket-cloud)

### Add an external sign-in provider

After installation, you can offer one external provider alongside all active local accounts. On the same sign-in page, enter a local email and password or select **Continue with** followed by your provider’s name. Local administrator verification shows only the local form. Sign in as a **local administrator** and open **Administration → Settings → External sign-in**. Select **Copy callback URL**. The URL ends in `/dex/callback`. Register that exact HTTPS address with your provider, including its path and port. Your browser must be able to reach it, including through the organization's private network when applicable.

| Provider type | Register the application | Eligibility |
| --- | --- | --- |
| **Google Workspace** | In Google Cloud, configure the OAuth consent screen and create a **Web application** OAuth client. Add the callback under **Authorized redirect URIs**. Enter one **Workspace domain** in ShiftBox. For a private installation, use a browser-reachable hostname with a public-suffix-listed top-level domain. Google restricts raw IP addresses and private domain suffixes. [Google redirect rules](https://developers.google.com/identity/protocols/oauth2/web-server#uri-validation) | The Google identity token must identify the configured hosted domain and a verified email. Personal Gmail accounts and accounts from other Workspace domains cannot request membership. [Google identity claims](https://developers.google.com/identity/openid-connect/openid-connect#an-id-tokens-payload) |
| **Microsoft Entra** | In your public-cloud resource tenant, register an application for **Accounts in this organizational directory only**, select the **Web** platform and add the callback. Use the **Directory (tenant) ID**, **Application (client) ID**, and the client secret **value**. [Microsoft app registration](https://learn.microsoft.com/en-us/entra/identity-platform/quickstart-register-app) · [Web redirect URIs](https://learn.microsoft.com/en-us/entra/identity-platform/reply-url) | The configured tenant must issue the sign-in. Members and invited guests who have redeemed their invitations can request access. The profile can have a name without a contact email. [Microsoft identity claims](https://learn.microsoft.com/en-us/entra/identity-platform/id-token-claims-reference) |
| **Generic OpenID Connect** | Register a confidential web client with the callback. Enter a recognizable **Provider name** and the provider’s exact HTTPS **Issuer URL**, including any issuer path. The provider must publish discovery metadata and support authorization code with S256 PKCE. [OpenID Connect Discovery](https://openid.net/specs/openid-connect-discovery-1_0.html#ProviderConfigurationValidation) | The signed ID token must provide a stable subject (`sub`), an email address, and `email_verified: true`. ShiftBox can display the verified address when the user has no separate display name. [OpenID Connect claims](https://openid.net/specs/openid-connect-core-1_0.html#StandardClaims) |

1. Choose the provider type and enter the requested settings, **Client ID** and **Client secret**.
2. Select **Save and test sign-in** to open the provider. To finish later, select **Save draft**. Return to the saved draft and select **Test sign-in** when ready. A blank secret field retains the saved credential only when the form tells you it can.
3. Sign in with an eligible test account. ShiftBox shows the result and tested account in your original local administrator session. Testing grants no membership. If the test fails, check the callback registration, credentials and account eligibility.
4. Select **Verify local sign-in** and enter your local credentials, including your authenticator code when required. On return, select **Activate provider**. Reload Settings and check **Active**. In a separate signed-out browser, confirm that both the local and named provider choices appear.

Local and external sign-ins use the **Session timeout** under **Administration → Settings → Sessions**. At expiry, access ends. A visible management tab tries to sign in again through embedded Dex without prompting. If the provider accepts the same account, ShiftBox opens a new session and returns to the page. A redirect can interrupt unsaved work. ShiftBox does not retain form data or query parameters.

If your provider needs interaction, the sign-in page explains why. Choose **Continue with** your provider to proceed. If access is denied, contact your administrator. An upstream account change may take until session expiry to be detected. Disable ShiftBox membership for immediate revocation.

Expiry closes affected access, including IDE and preview connections, while the workspace continues running. To offboard a user immediately, disable their ShiftBox membership.

### Review a sign-in request or link an existing account

A first external sign-in creates a pending membership request. In **Administration → Users**, filter by **Pending**, open the account’s **Actions** menu, and select **Approve account**. Check the incoming identity and its provider before granting access.

- **New account.** Select **Member** or **Administrator** and choose **Approve**.
- **Existing account.** Select **Link to existing account** and choose the **Existing account** explicitly. Compare the incoming identity, selected account, and target role. **Confirm link** grants this identity the selected account’s permissions and workspaces. For an administrator target, first complete **Verify local sign-in** with your own local administrator credentials, then return to confirm.

Matching email addresses alone never approve a link. After a provider migration, approved linking lets a developer return to their existing workspaces. Reload Users to verify that the pending request has cleared.

### Replace or disable the active provider

To rotate a secret or switch providers, open **External sign-in**, select **Edit provider** if no draft exists, and enter the updated configuration. Select **Save and test sign-in**. Supply a new secret when changing the provider kind, issuer or client registration, or when Settings requires it. Each saved edit requires a new test. The active provider serves users while the draft is being tested. Verify your local sign-in, review the impact, and choose **Replace provider**.

To disable a provider during an outage, sign in locally, select **Disable provider** and verify your local sign-in. Review the impact and confirm **Disable external sign-in**. This works while the provider is unavailable. Replacing or disabling it ends affected external sessions and workspace connections. ShiftBox preserves memberships, grants, and workspace files. Active local accounts can still sign in. ShiftBox protects the last usable local administrator.

### Require an authenticator app for local sign-in

Local multi-factor authentication (MFA) starts **Off**. A local administrator can enable it after activation. People who sign in through an external identity provider follow that provider’s policy.

1. Sign in with a local administrator account. Open **Administration → Settings → Local sign-in** and select **Require MFA**.
2. Verify your identity. On first enrollment, scan the QR code in an authenticator app and enter its current six-digit code. If already enrolled, use your existing app.
3. Back in **Local sign-in**, select **Require MFA** again to confirm. Sign in again if prompted, reload Settings, and check that **Local MFA** shows **Required**.

Enabling the policy signs out local users whose sessions used only a password and closes their IDE and preview connections. Their workspaces keep running. At the next sign-in, each user enrolls their own app and can reopen the same workspace. Later sign-ins use a fresh code from that app.

To return to password-only local sign-in, select **Turn off MFA**, verify with a fresh code, and confirm. Enrollments are retained if you enable MFA again.

### Reset a lost authenticator

Under **Administration → Users**, open the affected active local account’s actions, select **Reset authenticator**, and confirm. This signs that person out and closes their workspace connections. With MFA required, their next sign-in prompts them to scan a replacement QR code. **Reset password** preserves their existing authenticator. You can review the reset in **Administration → Audit**.

Ask another administrator to reset your own authenticator. If the last local administrator is locked out, use the [offline administrator recovery procedure]({{ '/upgrade-recovery/' | relative_url }}#recover-a-local-administrator).

## Sharing project launch access

A project owner or administrator can share an active project with individual users or groups. Each recipient launches a separate workspace using their own authorization for the project’s Git provider. Grant each recipient repository read access in GitHub or Bitbucket as well as launch access in ShiftBox. Workspace code running for that recipient can retrieve the project’s secrets.

1. For a new group, an administrator opens **Administration → Groups → New group**, enters a unique **Group name**, selects at least one active account under **Members**, and selects **Create group**. Skip this step for an existing group or an individual.
2. In **Projects**, open the project’s **Actions → Share launch access**. Select recipients under **Users**, **Groups**, or both.
3. Review who will gain access to the project’s secrets. Select **I acknowledge project secret access**, then **Save changes**.
4. Reopen **Share launch access** to verify the saved recipients. Members can now find the project on their **Projects** page. [Launch a shared project]({{ '/first-workspace/' | relative_url }}#launch-a-workspace)

To change membership, open **Administration → Groups**, select **Edit** beside the group, update **Members** and select **Save changes**. Adding someone grants access to every project shared with the group. Removing a member or deleting the group leaves direct grants and grants through other groups in effect. When the last grant is removed, future launches and project-secret retrieval are blocked. The developer keeps their existing workspaces and files.

To remove a direct or group grant, remove the recipient from the project’s sharing dialog and select **Save changes**. For an archived project, use **Actions → Manage launch grants** to remove recipients.

## Secrets and browser certificates

A *secret* is a credential such as a package registry token. Use **Administration → Settings → Secrets** for organization values, **Projects → Actions → Project secrets** for one project, and **User menu → Personal settings → Personal secrets** for individual credentials. If the same name exists in several places, the personal value wins, then the project value, then the organization value. The UI hides saved values. Code running in a workspace can access the secrets its owner is authorized to use there.

Under **Administration → Settings → Certificates**, check the active certificate’s names, issuer and expiry. For Let’s Encrypt, check the last renewal result. For operator-managed certificates, use **Replace certificate** with the PEM certificate chain and its matching private key. Cover the management name and the IDE, preview and repair wildcards. Distribute the issuing CA to clients if needed. [Browser trust and network access]({{ '/private-access/' | relative_url }})

## Maintenance and backups

Use **Administration → Infrastructure → Maintenance** to review affected workspaces and schedule a guest agent update. Supply the release ID and a deadline in your browser’s local time. The guest agent runs inside each workspace, so an existing workspace may need a compatible signed guest update to report detailed timings.

To announce a maintenance window, use **Administration → Notices**. Choose a severity, title and message. Set a local start and expiry time to limit when users see it. **Administration → Audit** lets you review recorded administrative actions.

Before upgrading the controller or making a destructive change, open **Administration → Backup & Recovery** and verify a management backup. It covers installation settings, identities and trust material. Save project work to Git and protect workspace disks separately. [Upgrade and recovery procedure]({{ '/upgrade-recovery/' | relative_url }})
