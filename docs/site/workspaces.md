---
layout: default
title: Finding and managing workspaces
permalink: /workspaces/
---

# Finding and managing workspaces

Open **Workspaces** to return to your editor, check a deployment or start a stopped machine. Members see their own workspaces. Administrators can also see other owners’ workspaces and can select **Only my workspaces** to narrow the list.

## Finding a workspace

**Current state** filters the list immediately. For example, to find machines you can start, choose **Stopped**, open **Column filters**, set **Available action** to **Start**, then select **Apply filters**. Open the matching workspace’s **Actions** menu to start it.

| To find | Use |
| --- | --- |
| A particular workspace | Enter part of its name in **Workspace name**. Administrators can also filter by **Owner name**. |
| A deployment that needs attention | Set **Lifecycle mode** to **Timed out** or **Failed**. Use **Next state** to narrow the results to a particular transition. |
| Workspaces of a given size | Enter a minimum or maximum for vCPU, memory or disk. Memory and disk are in MiB (1 GiB = 1,024 MiB). |
| Workspaces by last activity | Choose **Activity from** or **Activity through** using local dates. Select **No recorded activity** to find workspaces without a timestamp. |
| A workspace you can open in a particular tool | Set **Available service** to **VS Code**, **SSH** or **Claude Code**. Running workspaces enter or leave the results as their service checks change. |
| A deleted workspace | Select **Show deleted workspaces** above the table, then choose **Deleted** under **Current state**. |

Select a column heading once for ascending order, again for descending order, and a third time to restore the default order. For **Resources**, choose **CPU**, **Memory** or **Disk**. Filters and sorting apply across pages and survive a reload in the same tab. Remove a chip under **Applied filters** or choose **Clear all** to broaden the list.

## Opening services and checking progress

Find the workspace by **name**, especially if you have several workspaces for the same repository. Start a stopped workspace with **Start workspace**. The inventory and workspace detail show icons for Claude Code, VS Code, and SSH. Select an available icon to open the service.

| Service | What opens |
| --- | --- |
| VS Code | The workspace editor opens in a new browser tab. |
| SSH | **Connect with SSH** shows a command to copy into PowerShell or your Mac terminal. It uses the workspace alias maintained by your paired helper. |
| Claude Code | **Open in Claude Code** asks the paired local helper to prepare the workspace. Confirm the SSH target in Claude Desktop to open the project folder. |

A muted icon with a minus indicates that the service is unavailable. A red X indicates a failed probe. Open the workspace detail and look under **Probes** for each reported status and failure reason. **Starting** means ShiftBox is waiting for required project setup or checking that service. **Available** means the check passed. SSH and Claude can become available while VS Code is still starting. The workspace **Ready** milestone means ShiftBox verified the browser workbench and its connection.

**Failed** shows the service’s reason. **Timed out** means the twelve-minute startup deadline passed. **Status unknown** means ShiftBox needs fresh evidence. Both views update as checks complete. If a service recovers after a failed or timed-out open, select it again. Helper pairing or Desktop setup guidance applies to the computer that initiated the request.

Open **Actions → View progress** to follow the operation. The **Performance** tab shows launch and start timings. Workspace owners can open **Logs** for remaining setup hooks and requested VS Code extensions, including installation failures. Healthy services remain usable during optional setup. [Read the launch timings]({{ '/first-workspace/' | relative_url }}#check-a-launch-or-start)

<a id="claude-code-on-a-paired-mac"></a>

### Installing and pairing the local helper

Current Windows and macOS helpers ship without a verified publisher. Windows or macOS may block installation under your organization’s policy. Obtain the installer from your own controller.

1. From your ShiftBox user menu, open **Install Local Helper**. Select the download for your computer. **Other downloads** lets you change the platform before downloading. If Windows offers both architectures, check **Settings → System → About → System type**. Choose **x64** for an x64-based processor or **ARM64** for an ARM-based processor.
2. On Windows 11, open the installer from the account that will use the helper. Setup starts the helper automatically for both standard users and administrators. On macOS, open the disk image, drag **ShiftBox Local Helper** to **Applications**, and open it there.
3. A helper packaged for your controller already has its address and opens the browser for pairing. If you install a portable build, use **Copy URL** on the download page when the helper asks for the controller address.
4. Sign in if prompted. The same browser tab returns to the pairing request. Check the **Controller** and **Account**. Select **Pair helper** only if you started this request on this computer and want the helper to discover and connect to your eligible workspaces. **Cancel** ends the request. If it expires, reopen the helper to start again.

After the helper finishes pairing and syncs, use the command from **Connect with SSH**. In VS Code Desktop, open **Remote-SSH: Connect to Host…** and select the same alias. On Windows, if the helper reports a missing OpenSSH Client, ask a Windows administrator to install it, then reopen the helper.

### Opening the same checkout in Claude Desktop

Your administrator must enable Claude Code and provide a compatible workspace guest. Install Claude Desktop **2.31226.0 or later** and sign in with a Claude Team or Enterprise seat that includes Claude Code. Usage is billed through that seat. On Windows, use the direct-download edition of Claude Desktop and Microsoft OpenSSH **9.4 or later**. Run `ssh -V` in PowerShell to see the client version. If it needs an update, ask a Windows administrator, then reopen Claude Desktop. [Enable Claude Code for your organization]({{ '/configure/' | relative_url }}#enabling-claude-code-for-your-organization)

In **Workspaces**, select **Open in Claude Code** in the row for your workspace. The Claude icon becomes a spinner while ShiftBox prepares the connection. Confirm the SSH target in Claude Desktop. Claude opens the project folder in the workspace’s primary devcontainer. An uncommitted edit made there is visible through SSH, VS Code and Claude Desktop.

To cancel before Desktop opens, select **Actions → Cancel Claude launch**. If ShiftBox has already accepted a workspace start, the start continues.

Claude runs shell commands, reads and writes files, and runs workspace-configured Model Context Protocol (MCP) servers as the devcontainer’s developer. Those tools see the workspace filesystem and use its network access rules. You keep control of the devcontainer and its dependencies. Claude Desktop displays results and approval prompts on your computer. Desktop-configured tools and account connectors follow Anthropic’s own connection and approval rules.

### Updating or removing the Windows helper

Windows starts the helper when you sign in. While it runs, look for **ShiftBox Local Helper** in the taskbar notification area. Select the arrow beside the clock to see hidden icons. You can manage automatic startup under **Settings → Apps → Startup**.

To update, open **Install Local Helper** and run the newer installer for your Windows architecture using the same account. The helper restarts with your saved controller, valid pairing and workspace aliases. It resumes syncing when you next sign in to Windows.

To uninstall, open **Settings → Apps → Installed apps**, find **ShiftBox Local Helper**, and select **Uninstall**. You can do this while disconnected from the controller. Uninstall removes the helper, its saved pairing, its startup entry and its managed SSH entries. Your personal SSH entries stay available. If Windows reports that the helper is busy, close the active connection and retry. Reinstalling starts with controller entry and a fresh pairing request.

### Running a Claude task while your computer is offline

An active task can continue while your computer is offline if the workspace stays running and connected. A task that needs approval, a Desktop tool or renewed Claude sign-in may wait for you to reconnect.

ShiftBox checks Claude task status every 30 seconds while the workspace is running. Observed work renews the timer even if your computer disconnects. When a check sees that all previously working tasks have finished or are waiting for you, the full idle interval begins. **A short turn can start and finish between checks and leave the timer unchanged.** A task starting close to the deadline may also reach its first check too late. The observer requires no Claude hooks or project configuration changes.

## Keeping files between sessions

**To keep a workspace stopped**, select **Actions → Stop**. As soon as ShiftBox accepts the stop, it blocks automatic starts, including connection retries already in progress. You can leave Claude Desktop or your SSH client open. The block survives a controller restart. To resume, select **Start** in ShiftBox or select an available SSH, VS Code or Claude Code icon in that workspace’s row.

**After an inactivity shutdown**, an authorized saved SSH connection can still wake the workspace, including a connection from Claude Desktop. An idle Desktop window alone does not extend the workspace timer.

Stopping and starting preserves project files, your home directory and named application volumes. **Rebuild** also preserves those locations and replaces the container’s writable layer.

**Delete workspace** removes the VM and its disk. Push changes you want to keep and copy any other needed files elsewhere before confirming deletion. Management backups cover controller and identity data. [Back up and recover ShiftBox]({{ '/upgrade-recovery/' | relative_url }})
