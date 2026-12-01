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

* Select the VS Code icon under **Services** to open the editor in a new tab. On a stopped workspace, selecting a service starts the workspace if you have permission to start it and open that service. A spinner appears while a power transition makes services unavailable.
* If your installation provides the macOS Local Helper, open your user menu and select **Install Local Helper** for pairing instructions. Select **Connect with SSH** to start a stopped workspace and obtain the command to copy into your terminal. The command uses the alias from your paired helper.
* Open **Actions → View progress** to follow a current operation. Select the workspace name for details. The **Performance** tab shows launch or start timings, and the workspace owner can open **Logs** to investigate a failed step. [Read the launch timings]({{ '/first-workspace/' | relative_url }}#check-a-launch-or-start)

### Claude Code on a paired Mac

When an administrator enables **Claude Code** under **Administration → Integrations**, select **Open in Claude Code** in workspace Services and confirm the SSH target in Claude Desktop. A stopped workspace starts automatically if you have access. Desktop uses your Claude Team or Enterprise sign-in and opens the project folder in the primary devcontainer.

ShiftBox checks Claude task status every 30 seconds while the workspace is running. Observed work renews the timer even if your Mac disconnects. When a check sees that all previously working tasks have finished or are waiting for you, the full idle interval begins. **A short turn can start and finish between checks and leave the timer unchanged.** A task starting close to the deadline may also reach its first check too late. The observer requires no Claude hooks or project configuration changes.

## Keeping files between sessions

Use **Actions → Stop** to keep a workspace stopped, even with Claude Desktop open or an SSH client retrying. To resume, select **Start** in ShiftBox or select an available SSH, VS Code, or Claude service icon. A workspace stopped by the inactivity timer can still wake on an authorized SSH connection, including one from Claude Desktop. Stopping and starting preserves project files, your home directory and named application volumes. **Rebuild** also preserves those locations and replaces the container’s writable layer.

**Delete workspace** removes the VM and its disk. Push changes you want to keep and copy any other needed files elsewhere before confirming deletion. Management backups cover controller and identity data. [Back up and recover ShiftBox]({{ '/upgrade-recovery/' | relative_url }})
