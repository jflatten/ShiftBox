---
layout: default
title: Troubleshoot an AWS installation
permalink: /troubleshooting/
---

# Troubleshoot ShiftBox on AWS

Start at the first step that failed. For a stack failure, open **CloudFormation → Stacks → Events** and read the first failed resource’s reason. Later rollback messages usually describe cleanup.

## Stack and setup problems

| What you see | What to check |
| --- | --- |
| CloudFormation asks for **Release inputs** | Open the release’s link for the intended Region. If uploading the YAML manually, copy its prefilled value from the link for the same release and Region. [Identify your installation files]({{ '/install/' | relative_url }}#get-the-installation-files) |
| CloudFormation rejects the stack name or subnets | Use 2–32 lowercase letters, digits or hyphens for the name, starting with a letter and ending with a letter or digit. Select service and workspace subnets from the same VPC. Check the account and Region. |
| Public subnet discovery fails | Choose a service subnet in a zone with exactly one eligible public subnet in the same VPC. The public subnet needs an active default IPv4 route to an internet gateway and at least eight free IPv4 addresses. |
| The certificate cannot be issued | Check the selected **public** hosted zone, its delegation at the registrar or parent, and the controller’s outbound HTTPS. A DNS-validated certificate needs publicly resolvable challenge records even if browser access is private. Check controller startup logs in CloudWatch for the failed challenge or Route 53 permission. |
| Secrets Manager denies access or a setup secret is empty | Wait for **CREATE_COMPLETE**. Check the account and Region against the stack and ask for read access to the specific secret identified in **Outputs**. If empty after completion, check the service host and controller events. |
| ShiftBox rejects the setup claim | Retrieve the complete value from **SetupClaimSecretArn**. If account creation was interrupted, retry with the same email and password. If the administrator already exists, sign in with those credentials. |
| **Validate database** fails | Record the request reference on screen. Check that PostgreSQL is healthy in Amazon ECS, then look up that request in the controller logs. Validation checks the database hostname and TLS trust as well as the separate ShiftBox and Dex schema logins. Use the matching current template and controller build for a fresh installation. |
| Activation appears to stall | Keep the setup tab open. Check controller service events and logs in ECS or CloudWatch. When **ShiftBox is online** appears, sign in again at **ManagementOrigin**. |

## Browser and workspace problems

| What you see | What to check |
| --- | --- |
| The browser cannot find ShiftBox | Open the exact **ManagementOrigin**. For public access check public DNS from an external client. For private access check VPN connectivity and DNS forwarding for the browser domain. Check a workspace hostname too if only the IDE fails. [Network access and browser trust]({{ '/private-access/' | relative_url }}) |
| The browser finds the address but times out | For public HTTPS, check the load balancer’s target health, port 443 and your current public exit IP against the allowed range. For private access, check the route and private source range. Use port 443 with Let’s Encrypt or 8443 with the installation CA. |
| The browser reports an untrusted certificate | Use the hostname, including the port shown in **ManagementOrigin**. For an installation CA, import the certificate for this stack on the affected device. For Let’s Encrypt, check the served hostname, certificate expiry and last renewal result under **Settings → Certificates**. [Trust the browser certificate]({{ '/private-access/' | relative_url }}#trust-the-browser-certificate) |
| The project form offers no resource profiles | An administrator can validate the release image for the installation’s Region and enable a profile for it. [Create the first resource profile]({{ '/configure/' | relative_url }}#when-the-resource-profile-list-is-empty) |
| A shared project is missing from **Projects** | Ask the owner to check **Share launch access** for your account or a group you belong to. An administrator can confirm current group membership and whether the project has been archived. [Check project launch access]({{ '/configure/' | relative_url }}#sharing-project-launch-access) |
| An administrator sees only **User ID** under **Share launch access** | This installation has the earlier, individual-only sharing form. To share with groups, use a release that includes user groups and its database migration. [Review the upgrade procedure]({{ '/upgrade-recovery/' | relative_url }}#review-the-upgrade-change-set) |
| A local account can no longer sign in after losing its authenticator | Ask another administrator to reset the authenticator for your account. A password reset preserves the old enrollment. [Recover a local user]({{ '/configure/' | relative_url }}#reset-a-lost-authenticator) |
| Creating a Bitbucket project returns **Check the project settings** | Paste the HTTPS URL in the form `https://bitbucket.org/WORKSPACE/REPOSITORY.git`. Remove the username and the following `@` if you copied Bitbucket’s personalized clone URL. |
| The project is visible but its repository is unavailable | Confirm your connected Git account can read the repository. For GitHub, also check the app installation’s selected repositories. For Bitbucket, ShiftBox checks read access before provisioning. If checkout fails later, verify the project ref and Dev Container configuration path. |
| Bitbucket requests reconnection or reports an integration permission error | Open **Personal settings → Bitbucket** and reconnect. For a scope error, ask the Bitbucket workspace administrator to grant the OAuth client only **Repositories → Write**, then reconnect. [Connect your Bitbucket account]({{ '/first-workspace/' | relative_url }}#connect-your-bitbucket-account) |
| A Bitbucket VM enrolls but fails while preparing the repository | Check **Overview → Configuration → Platform image**. If it is the older rc6 guest, select a profile using the Bitbucket-capable release AMI, then launch a new workspace from the corrected project revision. [Check workspace images after upgrade]({{ '/upgrade-recovery/' | relative_url }}#review-the-upgrade-change-set) |
| Git asks who you are when committing | Set the author name and email inside the project checkout. Both Git providers use these local settings for commits. [Set your Git commit identity]({{ '/first-workspace/' | relative_url }}#make-your-first-git-commit) |
| Launch asks you to reconnect GitHub | Follow **Reconnect GitHub** from the launch review. In **Personal settings**, select **Reconnect GitHub**, then **Continue to GitHub**. After authorization, reopen the project and launch it. If the app installation was revoked, an administrator must first reinstall and verify it. [Connect your GitHub account]({{ '/first-workspace/' | relative_url }}#connect-your-github-account) |
| A workspace is missing from **Workspaces** | Check **Applied filters** and select **Clear all** if needed. Select **Show deleted workspaces** to include history. Administrators can also check whether **Only my workspaces** is selected. [Find a workspace]({{ '/workspaces/' | relative_url }}#finding-a-workspace) |
| The IDE is slow to open or a workspace fails to start | Open the workspace’s **Performance** tab to see which step took time on this launch or start. Use **Logs** for the error and verify that the workspace subnet can reach its source, image and package registries. Missing guest samples can indicate an older guest agent. |
| Public images appear in the cache but a built image is missing | In **Infrastructure → Cache**, check **Built devcontainer images** is on and available, and that the disk and cache budget have space. A fresh launch or an explicit rebuild can publish a finished image after the IDE becomes ready. Check that the Dev Container configuration still matches the project’s configured Git source. An ordinary stop/start reuses the existing workspace. [Understand the two cache settings]({{ '/configure/' | relative_url }}#image-caching) |

If a management action fails with a **Request reference**, search the controller’s CloudWatch logs for that value as `requestId`. The `management request` entry records the HTTP method, route pattern, response status and duration.

## Claude Desktop and SSH connections

| What you see | What to do |
| --- | --- |
| The Claude icon is missing | If **Services** shows a spinner, wait for the workspace transition to finish. Otherwise ask an administrator to check that **Claude Code** is saved as **On** and that you can connect to this workspace. A stopped workspace also requires start permission. [Check the integration setting]({{ '/configure/' | relative_url }}#enabling-claude-code-for-your-organization) |
| ShiftBox asks you to install, update or pair the helper | Open **Install Local Helper** from the user menu on the ShiftBox installation you want to use. Install the current helper and pair it with the same installation and account shown in your browser. Then retry from the intended workspace’s row. [Pair your Mac]({{ '/workspaces/' | relative_url }}#claude-code-on-a-paired-mac) |
| ShiftBox asks you to update Claude Desktop or the workspace guest | For a Desktop update, install the version requested on your Mac. For a guest update, ask your ShiftBox administrator for a compatible signed guest update for that workspace. Ordinary SSH can still work with an older guest. [Manage guest updates]({{ '/configure/' | relative_url }}#maintenance-and-backups) |
| A saved connection reports that the workspace was manually stopped | Open **Workspaces** in ShiftBox and select the service icon for that workspace. Retrying the saved connection in Desktop or your terminal leaves the workspace stopped. [How stop and restart work]({{ '/workspaces/' | relative_url }}#keeping-files-between-sessions) |
| A launch times out before Desktop opens | Open **Actions → View progress**. An accepted start can finish after the launch attempt ends. Once the workspace is ready, select **Open in Claude Code** again. |

When reporting a problem, include the ShiftBox version, AWS Region, failed step, request reference if displayed and the error message. Remove credentials, private URLs and account or resource identifiers from public reports. [ShiftBox issues](https://github.com/jflatten/ShiftBox/issues)
