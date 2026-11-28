---
layout: default
title: Launch your first workspace
permalink: /first-workspace/
---

# Launch your first workspace

Each launch gives you a workspace with its own files and editor. If a teammate has shared a project with you, [connect your GitHub account](#connect-your-github-account), then [launch the shared project](#launch-a-workspace).

## Before you begin

* Sign in at the ShiftBox address your administrator provided (the stack’s **ManagementOrigin**). **Projects** is the home page.
* For a shared project, you need launch access in ShiftBox and access to its repository on GitHub.
* To create a project, you need project creation permission and a repository with a Dev Container configuration compatible with the workspace image (x86-64 for the official release). The configuration usually lives at `.devcontainer/devcontainer.json` and tells ShiftBox which tools to install.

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

## Create a project
{: #create-a-project-and-open-the-ide }

If the project already appears in **Projects**, skip to [launching a workspace](#launch-a-workspace).

1. Go to **Projects → New project**. Enter a name and the GitHub **Repository URL**. Use **Repository ref** to choose a specific branch or tag, or leave it blank to use the repository’s default branch. Keep **Dev Container configuration** at `.devcontainer/devcontainer.json` if that is where the file lives, or enter its path from the repository root.
2. Choose a **Resource profile**. For a first project, leave **Network policy ID** and **Secret names** blank. The workspace uses the default shared network. If your administrator supplied a compatible network policy, enter its ID here. If the project references credentials, enter their names separated by commas and store the values in the appropriate scope. [Manage secrets]({{ '/configure/' | relative_url }}#secrets-and-browser-certificates)
3. Select **Create project**. The project now appears under **Projects**.

## Launch a workspace

1. Open **Projects** and find the project by name or repository using **Search projects**. If a shared project is missing, ask its owner to check your launch access. [Share a project]({{ '/configure/' | relative_url }}#sharing-project-launch-access)
2. Select the project card, or select **Launch workspace** in the table. In **Review launch**, check the revision, repository and resource profile.
3. Enter a **Workspace name** and select **Launch workspace**. ShiftBox opens the workspace and displays its progress.
4. Select **Open IDE** when it becomes available. VS Code opens with your repository files and a terminal in the project’s devcontainer.

## Check a launch or start

Open **Workspaces**, select the workspace and open **Performance**. A new launch or an accepted start clears the previous measurements. **Time to IDE ready** measures when you can open the editor. **Time to setup complete** includes the remaining setup work. **VM running to guest contact** measures the delay between EC2 reporting the machine running and its agent contacting ShiftBox. Details appear as they are reported. Older guest agents can leave some rows unavailable.

Use **Logs** to investigate a failed step. For a repeat test, stop the workspace, wait for **Stopped**, then select **Start workspace** and watch **Performance** for the new run.

To return to the editor later, find your machine under **Workspaces**. [Find, stop or restart a workspace]({{ '/workspaces/' | relative_url }})
