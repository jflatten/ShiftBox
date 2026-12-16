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

Open **Actions → View progress** to follow the operation. The **Performance** tab shows launch and start timings. Open **Logs** during launch to follow provisioning, Git checkout, image pulls and pushes, Dev Container builds and Features, dotfiles, project hooks, service checks and VS Code extension installation. Only the workspace owner can see this stream. The controller keeps a limited recent history in memory. Avoid printing secrets from setup scripts. Healthy services remain usable during optional setup. [Read the launch timings]({{ '/first-workspace/' | relative_url }}#check-a-launch-or-start)

<a id="claude-code-on-a-paired-mac"></a>

### Installing and pairing the local helper

Download the installer from your own controller. Your organization’s Windows policy may require approval to run the Windows installer.

1. From your ShiftBox user menu, open **Install Local Helper**. Select the download for your computer. **Other downloads** lets you change the platform before downloading. If Windows offers both architectures, check **Settings → System → About → System type**. Choose **x64** for an x64-based processor or **ARM64** for an ARM-based processor.
2. Install the helper for your platform.
   - **macOS** — Open **ShiftBox-Local-Helper.pkg** and follow Installer to install for your account. On first install, open **ShiftBox Local Helper** in your home Applications folder (`~/Applications`). When you install over a running helper, Installer restarts it for you. Open **About ShiftBox Helper** in the menu bar to check the new version. If macOS requests approval for automatic startup, open **System Settings → General → Login Items**.
   - **Windows 11** — Open the installer from the account that will use the helper. Setup starts the helper automatically for both standard users and administrators.
3. On your first open on macOS, choose **Connect**. To defer, choose **Later** and use **Pair Helper…** from the menu bar when ready. On Windows, the installer starts pairing automatically. A helper packaged for your controller already has its address. If you install a portable build, use **Copy URL** on the download page when the helper asks for the controller address.
4. Sign in if prompted. On macOS the helper opens a system-managed sign-in window. On Windows the browser returns to the pairing request. Check the **Controller** and **Account**. Select **Pair helper** only if you started this request on this computer and want the helper to discover and connect to your eligible workspaces. On macOS, approval or **Cancel** closes the sign-in window and returns you to the helper. If the request expires on macOS, open the menu bar icon and choose the pairing action again. On Windows, reopen the helper to start again.

After the helper finishes pairing and syncs, use the command from **Connect with SSH**. In VS Code Desktop, open **Remote-SSH: Connect to Host…** and select the same alias. On Windows, if the helper reports a missing OpenSSH Client, ask a Windows administrator to install it, then reopen the helper.

### Opening the same checkout in Claude Desktop

Your administrator must enable Claude Code and provide a compatible workspace guest. Install Claude Desktop **2.31226.0 or later** and sign in with a Claude Team or Enterprise seat that includes Claude Code. Usage is billed through that seat. On Windows, use the direct-download edition of Claude Desktop and Microsoft OpenSSH **9.4 or later**. Run `ssh -V` in PowerShell to see the client version. If it needs an update, ask a Windows administrator, then reopen Claude Desktop. [Enable Claude Code for your organization]({{ '/configure/' | relative_url }}#enabling-claude-code-for-your-organization)

In **Workspaces**, select **Open in Claude Code** in the row for your workspace. The Claude icon becomes a spinner while ShiftBox prepares the connection. Claude Desktop shows the workspace name in its environment selector. Confirm the SSH target, which uses the full workspace UUID. Renaming a workspace keeps its connection. Deleting it and creating another with the same name gives Claude a new target. Claude opens the project folder in the workspace’s primary devcontainer. An uncommitted edit made there is visible through SSH, VS Code and Claude Desktop.

To cancel before Desktop opens, select **Actions → Cancel Claude launch**. If ShiftBox has already accepted a workspace start, the start continues.

Claude runs shell commands, reads and writes files, and runs workspace-configured Model Context Protocol (MCP) servers as the devcontainer’s developer. Those tools see the workspace filesystem and use its network access rules. You keep control of the devcontainer and its dependencies. Claude Desktop displays results and approval prompts on your computer. Desktop-configured tools and account connectors follow Anthropic’s own connection and approval rules.

### Managing the macOS helper

Open the ShiftBox icon in the menu bar to see your controller address and the separate connection and pairing indicators. Two green circles mean the helper is connected and paired. Choose **About ShiftBox Helper** for versions, compatibility, login status and details about an update. **Change Controller…** lets you enter another controller’s HTTPS address. **Re-pair Helper…** lets you approve the helper again at the current address. Check the proposed controller and account in the sign-in window before approving. Canceling a re-pair keeps your working connection. Each Mac user has their own selection.

When the approval window names your Mac and asks for continued access after browser sign-out, approving it pairs this macOS user with your ShiftBox account. The helper renews access automatically after sleep, a restart, a network interruption or a signed update. A Mac using an older session-bound pairing needs one explicit approval for continued access. Each person who uses a separate macOS login pairs independently.

**Waiting for Keychain** means the helper will retry when your saved credential becomes available. **Sign in to continue…** opens the controller so you can renew your organization’s authorization and resume the existing pairing. If a Mac is lost or retired, open **Paired Helpers** in your ShiftBox user menu and revoke it. Disabling an account revokes all its paired helpers. The Mac must renew within seven days. If it stays offline past that deadline, choose **Re-pair Helper…** to approve it again.

**Starts automatically at login** means the signed-in user’s background service is running the menu. If the About dialog says **Running manually — check Login Items**, open **Login Items Settings…** to check approval. A separate update line says **Helper is up to date** when the controller offers the current build.

If changing the controller or account would close workspace connections, choose **Keep Current Controller** to carry on with your existing session. Choose **Switch and Disconnect** when you are ready to close those connections. After switching, use the aliases from the newly selected controller.

**Compatible** means this helper speaks a protocol the controller accepts. **Helper update required** and **Controller update required** identify the component to update. Older controllers may show **Compatibility unknown**. When offline, the About dialog labels a previously observed controller version **last seen**. Reconnect to check for an update.

When moving from a pre-menu helper or an ad-hoc test build such as build 5 or 6, run the signed PKG once when it becomes available on your controller. Open the installed app from `~/Applications`. If the signed app needs a new pairing, choose **Pair Helper…** and confirm the controller and account. Subsequent signed releases use **Update Helper**.

Choose **Update Helper** to let the helper download and verify the update disk image from the paired controller. An established SSH connection can stay open during an in-place update. A connection that is still opening, a Claude handoff, or a move to a different folder can leave the update pending. Let the handoff finish, or close the affected workspace connections when you are ready. A shared installation that requires administrator access offers **Move Helper** to install in your Applications folder. **Keep Current Location** cancels the move. After the helper returns, open **About ShiftBox Helper** to check the new version. If the update fails, read the message there and choose **Retry Update** from the menu to check the controller’s offer again.

### Updating or removing the Windows helper

Windows starts the helper when you sign in. While it runs, look for **ShiftBox Local Helper** in the taskbar notification area. Select the arrow beside the clock to see hidden icons. You can manage automatic startup under **Settings → Apps → Startup**.

To update, open **Install Local Helper** and run the newer installer for your Windows architecture using the same account. The helper restarts with your saved controller, valid pairing and workspace aliases. It resumes syncing when you next sign in to Windows.

To uninstall, open **Settings → Apps → Installed apps**, find **ShiftBox Local Helper**, and select **Uninstall**. You can do this while disconnected from the controller. Uninstall removes the helper, its saved pairing, its startup entry and its managed SSH entries. Your personal SSH entries stay available. If Windows reports that the helper is busy, close the active connection and retry. Reinstalling starts with controller entry and a fresh pairing request.

### Running a Claude task while your computer is offline

An active task can continue while your computer is offline if the workspace stays running and connected. A task that needs approval, a Desktop tool or renewed Claude sign-in may wait for you to reconnect.

ShiftBox checks Claude task status every 30 seconds while the workspace is running. Observed work renews the timer even if your computer disconnects. When a check sees that all previously working tasks have finished or are waiting for you, the full idle interval begins. **A short turn can start and finish between checks and leave the timer unchanged.** A task starting close to the deadline may also reach its first check too late. The observer requires no Claude hooks or project configuration changes.

## Checking security activity

Open **Workspaces**, select a workspace you own and open **Security**. Check the policy mode and the separate **Runtime** and **Agent** indicators. Use **Refresh activity** to check recent reports or **Older activity** to look further back. You can see your workspace's activity and coverage gaps. Assignments and internal review notes are private to administrators.

| Timeline entry | What it tells you |
| --- | --- |
| Agent request | Claude requested a covered file operation. The request alone cannot establish that the file changed. |
| Would block or Would ask | **Monitor** recorded a prediction. Claude's own permission settings still apply. |
| Deny, Ask or Deferred | **Enforce** can block a request or request native approval. A deferred decision leaves the choice to Claude's permissions. An unknown outcome gives no evidence of approval. |
| Runtime detection | Falco observed a configured system event. A shell, build or setup process can trigger it independently of Claude. |

The agent hook covers native **Edit** and **Write** requests in supported Claude Desktop SSH sessions. It uses your existing Claude sign-in and seat. Other tools and shell commands are outside this coverage. Claude can independently prompt, remember a choice or block an action, even with ShiftBox security **Off**.

**Ready** means the Prempti hook is installed and the broker check passed. It becomes **Healthy** after handling a tool request. **Unverified** means fresh readiness evidence is still missing. If a working hook cannot obtain a verdict, **Enforce** denies the request and **Monitor** leaves native permissions unchanged. A missing hook cannot enforce a rule. If a gap persists, give your administrator the workspace name, time, source and displayed reason. Leave out prompts, credentials and file contents. [Administrator security settings]({{ '/configure/' | relative_url }}#workspace-security)

## Customizing VS Code

Open **Personal settings → VS Code customizations** and paste a JSON object
like this one into **VS Code settings**. Select **Save VS Code settings**.

```json
{
  "editor.fontSize": 16,
  "editor.wordWrap": "on",
  "editor.minimap.enabled": false
}
```

The next time you launch, start, or rebuild a workspace with a supported guest
agent, ShiftBox applies your settings after the Dev Container settings. Each
matching key takes your entire value, including objects and arrays. Other
settings stay in place. **Clear VS Code settings** removes the overrides on
the next startup. Repair mode skips personal settings.

Use standard JSON without comments or trailing commas, up to 32 KiB. Keep
tokens and passwords in **Personal secrets**. Workspace code can read editor
settings.

## Managing your dotfiles

ShiftBox sets up the repository you selected in Personal settings once, on first launch. Inside the primary devcontainer it clones into `~/dotfiles` and runs the first matching file from the repository root, in this order.

1. `install.sh`
2. `install`
3. `bootstrap.sh`
4. `bootstrap`
5. `setup.sh`
6. `setup`

Make the chosen file executable and give it a valid interpreter line, such as `#!/bin/sh`. It runs as your configured developer with the checkout as its working directory and no interactive input. With no matching file, you get a clone-only checkout. If `~/dotfiles` already exists, ShiftBox preserves it and skips the install.

Open the workspace’s **Logs** to see the result. The clone and installer have five minutes together. A personal setup failure or timeout lets you connect once required project setup and the service checks succeed.

To recover, inspect any files the script created. For an access failure, reconnect the repository’s provider in **Personal settings** and check that your account can read the repository. If cloning failed, clone the saved HTTPS URL into an available directory. For a completed checkout, use `git -C ~/dotfiles status` to review local edits, then `git -C ~/dotfiles pull --ff-only` when ready. Run the installer yourself from `~/dotfiles` after reviewing it.

Reconnecting, starting and rebuilding preserve your home directory, checkout and edits. Changing your saved URL affects future workspaces. Rebuilding replaces tools installed outside retained mounts along with the container’s writable layer. Rerun your installer manually to restore those tools.

## Keeping files between sessions

**To keep a workspace stopped**, select **Actions → Stop**. As soon as ShiftBox accepts the stop, it blocks automatic starts, including connection retries already in progress. You can leave Claude Desktop or your SSH client open. The block survives a controller restart. To resume, select **Start** in ShiftBox or select an available SSH, VS Code or Claude Code icon in that workspace’s row.

**After an inactivity shutdown**, Claude Desktop and saved SSH connections leave the workspace stopped. To wake it, open **Workspaces** in ShiftBox and select **Start** or the service you want to open.

Stopping and starting preserves project files, your home directory and named application volumes. **Rebuild** also preserves those locations and replaces the container’s writable layer.

**Delete workspace** removes the VM and its disk. Push changes you want to keep and copy any other needed files elsewhere before confirming deletion. Management backups cover controller and identity data. [Back up and recover ShiftBox]({{ '/upgrade-recovery/' | relative_url }})
