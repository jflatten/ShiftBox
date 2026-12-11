---
layout: default
title: Launch your first workspace
permalink: /first-workspace/
---

# Launch your first workspace

Each launch gives you a workspace with its own files and editor. If a teammate has shared a project with you, connect your [GitHub](#connect-your-github-account) or [Bitbucket Cloud](#connect-your-bitbucket-account) account for its repository, then [launch the shared project](#launch-a-workspace).

## Before you begin

* Sign in at the ShiftBox address your administrator provided (the stack’s **ManagementOrigin**). If local MFA is required, enter your password and follow the authenticator prompt. Scan the QR code on first enrollment and use the same app for subsequent six-digit codes. **Projects** is the home page.
* For a shared project, you need launch access in ShiftBox and read access to its repository on the source provider.
* To create a project, you need project creation permission and read access to its repository. If the repository supplies a Dev Container configuration, use one compatible with your workspace image (x86-64 for the official release).

## Choose a workspace size

When creating a project, choose a resource profile for its CPU, memory and disk. Fresh AWS installations that include the starter catalog provide **Small**, **Medium** and **Large** after activation. If you are launching an existing project, its owner has already selected a profile.

An administrator can check the available sizes under **Administration → Infrastructure → Platform → Resource profiles**. If the list is empty, check the regional image and create a profile. [Set up workspace sizes and capacity]({{ '/configure/' | relative_url }}#workspace-sizes-and-capacity)

## Configure the GitHub App

A ShiftBox administrator completes this step once per installation. You need permission to register and install the app on the GitHub account that owns the repository.

1. Open **Administration → Integrations** and find **GitHub Integration**. Enter the GitHub organization that owns the repositories, or leave the field blank for a personal account.
2. Select **Set up GitHub App** and confirm the prefilled registration on GitHub. During installation, grant the app access to the intended repositories.
3. Return to ShiftBox in the same browser. If an organization administrator approves the installation later, return to ShiftBox and select **Check installation**.

## Connect your GitHub account

1. Open your avatar’s **User menu → Personal settings**. Under **GitHub**, select **Connect GitHub**, or **Reconnect GitHub** if prompted.
2. Select **Continue to GitHub** and authorize the app with a GitHub account that can access the project's repository.
3. After the redirect, check that **Personal settings** shows **GitHub is connected**.

## Configure Bitbucket Cloud

After installation activation, a ShiftBox administrator and a Bitbucket workspace administrator can enable the connection. One person can hold both roles. A team can enable Bitbucket independently of GitHub.

1. Open **Administration → Integrations → Bitbucket Cloud** in ShiftBox and copy the **Callback URL**.
2. In Bitbucket, open **Workspace settings → Apps and features → OAuth clients → Create OAuth client** and name the client. Under **Authorization**, select **Authorization code**, keep **Refresh token** selected, leave **Client credentials** unchecked, and paste the callback URL. Under **Scopes**, select only **Repositories → Write**, then save the client. [Atlassian's OAuth guide](https://support.atlassian.com/bitbucket-cloud/docs/use-oauth-on-bitbucket-cloud/)
3. Enter Bitbucket’s **Client ID** in ShiftBox’s **Consumer key** field and its **Client secret** in **Consumer secret**. Select **Save Bitbucket connection**, reload Integrations, and check for **Configured**. Each developer can now connect their own account.

To stop credential delivery to every developer, select **Disable Bitbucket** and confirm. To restore access, configure the integration again and ask developers to reconnect. Existing workspace files and unpushed changes remain available.

## Connect your Bitbucket account

1. Open **User menu → Personal settings → Bitbucket**. Review the scope before you connect. Code running in your Bitbucket workspace can use your token to access other repositories your account can read or write.
2. Select **Connect Bitbucket**, then **Continue to Bitbucket**. Authorize the consumer using your own Bitbucket account. Return to Personal settings and check for **Bitbucket is connected**. Both public and private projects require this step.
3. Pull from the project or push an allowed branch using the IDE or its terminal. The workspace provides the credential automatically. Bitbucket applies your repository permissions and branch rules. Use Bitbucket for pull requests and Pipelines.

If ShiftBox asks you to reconnect, select **Reconnect Bitbucket** in Personal settings, authorize again, then retry Git in the same checkout. If it cannot read the repository, check the project URL and your Bitbucket access with the repository owner. To stop new credential delivery to your workspaces, select **Disconnect Bitbucket**. A previously copied token may remain usable until Bitbucket expires or revokes it.

## Add personal dotfiles

To bring your shell configuration into new workspaces, open **User menu → Personal settings → Workspace dotfiles**. Connect the GitHub or Bitbucket account that can read your dotfiles repository, including for a public repository. If your project and dotfiles use different providers, connect both accounts.

Enter the repository’s HTTPS clone URL without a username, password or token, then select **Save dotfiles**. ShiftBox checks access before saving. Each new workspace takes a copy of this choice at launch. Select **Clear dotfiles** to turn off personal setup for future launches.

On first launch, ShiftBox clones the default branch into `~/dotfiles` and runs your installer alongside required project setup. IDE and SSH connections can open once required setup is ready, dotfiles have finished, failed or timed out, and the connection’s service check passes. The clone and installer share a five-minute budget. [Installer names and recovery]({{ '/workspaces/' | relative_url }}#managing-your-dotfiles)

## Create a project
{: #create-a-project-and-open-the-ide }

If the project already appears in **Projects**, skip to [launching a workspace](#launch-a-workspace).

Bitbucket’s **Clone** dialog can include your username in its HTTPS URL. Remove the username and the following `@` before pasting the URL into ShiftBox. For example, use `https://bitbucket.org/acme/payments.git`. Each developer’s personal Bitbucket connection supplies their Git credentials.

1. Go to **Projects → New project**. Enter a name and the HTTPS **Repository URL** from GitHub or Bitbucket Cloud, such as `https://bitbucket.org/acme/payments.git`. Use **Repository ref** to choose a specific branch or tag, or leave it blank to use the repository’s default branch. With the default **Dev Container configuration** path, ShiftBox checks `.devcontainer/devcontainer.json` and then `.devcontainer.json`. If neither exists, ShiftBox adds an uncommitted `.devcontainer/devcontainer.json` to the checkout and launches the workspace with the Ubuntu 24.04 template. You can edit or commit the generated file from the workspace. For a configuration elsewhere in the repository, enter its path from the repository root.
2. Choose a **Resource profile**. For a first project, leave **Network policy ID** and **Secret names** blank. The workspace uses the default shared network. If your administrator supplied a compatible network policy, enter its ID here. If the project references credentials, enter their names separated by commas and store the values in the appropriate scope. [Manage secrets]({{ '/configure/' | relative_url }}#secrets-and-browser-certificates)
3. Select **Create project**. The project now appears under **Projects**.

## Launch a workspace

1. Open **Projects** and find the project by name or repository using **Search projects**. If a shared project is missing, ask its owner to check your launch access. [Share a project]({{ '/configure/' | relative_url }}#sharing-project-launch-access)
2. Select the project card, or select **Launch workspace** in the table. In **Review launch**, check the revision, repository and resource profile.
3. Enter a **Workspace name** and select **Launch workspace**. ShiftBox opens the workspace and displays its progress.
4. Select **Open IDE** when it becomes available. VS Code opens with your repository files and a terminal in the project’s devcontainer.

## Make your first Git commit

ShiftBox supplies the Git credential for the project’s provider. Git also needs the author name and email you want recorded in commits. If Git asks who you are, run these commands in the IDE terminal inside the project checkout, replacing both values with your own:

```sh
git config --local user.name "YOUR NAME"
git config --local user.email "YOUR_COMMIT_EMAIL"
```

Retry the commit and push to a branch you can write to. The settings apply to this checkout and persist when you stop and start the workspace.

## Check a launch or start

Open **Workspaces**, select the workspace and open **Performance**. A new launch or an accepted start clears the previous measurements. **Time to IDE ready** measures when you can open the editor. **Time to setup complete** includes the remaining setup work. **VM running to guest contact** measures the delay between EC2 reporting the machine running and its agent contacting ShiftBox. Details appear as they are reported. Older guest agents can leave some rows unavailable.

Use **Logs** to investigate a failed step. For a repeat test, stop the workspace, wait for **Stopped**, then select **Start workspace** and watch **Performance** for the new run.

To return to the editor later, find your machine under **Workspaces**. [Find, stop or restart a workspace]({{ '/workspaces/' | relative_url }})
