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
| A workspace you can open in VS Code | Set **Available service** to **VS Code**. |
| A deleted workspace | Select **Show deleted workspaces** above the table, then choose **Deleted** under **Current state**. |

Select a column heading once for ascending order, again for descending order, and a third time to restore the default order. For **Resources**, choose **CPU**, **Memory** or **Disk**. Filters and sorting apply across pages and survive a reload in the same tab. Remove a chip under **Applied filters** or choose **Clear all** to broaden the list.

## Opening services and checking progress

Find the workspace by **name**, especially if you have several workspaces for the same repository. Under **Services**, select the icon for the tool you want. On a stopped workspace, the available icons stay visible if you have permission to start it and use the service. Selecting an icon starts that workspace and continues opening the tool.

| Service | What opens |
| --- | --- |
| VS Code | The workspace editor opens in a new browser tab. |
| SSH | **Connect with SSH** shows a command to copy into your terminal. It uses the workspace alias from your paired Mac helper. |
| Claude Code | **Open in Claude Code** opens the workspace in Claude Desktop on your paired Mac. |

A spinner replaces the service icons while the workspace starts or stops. Open **Actions → View progress** to follow the operation. Select the workspace name for details. The **Performance** tab shows launch or start timings, and the workspace owner can open **Logs** to investigate a failed step. [Read the launch timings]({{ '/first-workspace/' | relative_url }}#check-a-launch-or-start)

### Claude Code on a paired Mac

Your administrator must enable Claude Code and provide a compatible workspace guest. On your Mac, install Claude Desktop **2.31226.0 or later** and sign in with a Claude Team or Enterprise seat that includes Claude Code. Usage is billed through that seat. ShiftBox does not ask for an Anthropic API key. [Enable Claude Code for your organization]({{ '/configure/' | relative_url }}#enabling-claude-code-for-your-organization)

If you already use the current ShiftBox Local Helper for SSH on this installation, skip to step 4.

1. From your ShiftBox user menu, select **Install Local Helper**, then **Download for macOS**.
2. Open the disk image, drag **ShiftBox Local Helper** to Applications, and open it from there.
3. In the pairing page, check the **Installation** and **Account**, then select **Approve pairing**.
4. In **Workspaces**, select **Open in Claude Code** in the row for the workspace you want. The Claude icon becomes a spinner while ShiftBox prepares the connection.
5. Confirm the SSH target in Claude Desktop. Claude opens the project folder in the workspace’s primary devcontainer. An uncommitted edit you make in VS Code is visible to Claude in that same checkout.

To cancel before Desktop opens, select **Actions → Cancel Claude launch**. If ShiftBox has already accepted a workspace start, the start continues.

Claude runs shell commands, reads and writes files, and runs workspace-configured Model Context Protocol (MCP) servers as the devcontainer’s developer. Those tools see the workspace filesystem and use its network access rules. You keep control of the devcontainer and its dependencies. Claude Desktop displays results and approval prompts on your Mac. Desktop-configured tools and account connectors follow Anthropic’s own connection and approval rules.

### Running a Claude task while your Mac is offline

An active task can continue while your Mac is offline if the workspace stays running and connected. A task that needs approval, a Desktop tool or renewed Claude sign-in may wait for you to reconnect.

ShiftBox checks Claude task status every 30 seconds while the workspace is running. Observed work renews the timer even if your Mac disconnects. When a check sees that all previously working tasks have finished or are waiting for you, the full idle interval begins. **A short turn can start and finish between checks and leave the timer unchanged.** A task starting close to the deadline may also reach its first check too late. The observer requires no Claude hooks or project configuration changes.

## Keeping files between sessions

**To keep a workspace stopped**, select **Actions → Stop**. As soon as ShiftBox accepts the stop, it blocks automatic starts, including connection retries already in progress. You can leave Claude Desktop or your SSH client open. The block survives a controller restart. To resume, select **Start** in ShiftBox or select an available SSH, VS Code or Claude Code icon in that workspace’s row.

**After an inactivity shutdown**, an authorized saved SSH connection can still wake the workspace, including a connection from Claude Desktop. An idle Desktop window alone does not extend the workspace timer.

Stopping and starting preserves project files, your home directory and named application volumes. **Rebuild** also preserves those locations and replaces the container’s writable layer.

**Delete workspace** removes the VM and its disk. Push changes you want to keep and copy any other needed files elsewhere before confirming deletion. Management backups cover controller and identity data. [Back up and recover ShiftBox]({{ '/upgrade-recovery/' | relative_url }})
