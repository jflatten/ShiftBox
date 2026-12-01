---
layout: default
title: ShiftBox on AWS
permalink: /
---

# Run ShiftBox in your AWS account

ShiftBox gives each developer a virtual machine called a *workspace*, with VS Code in the browser. A *project* tells ShiftBox which GitHub or Bitbucket Cloud repository to use, how to set up its tools and how large the machine should be. The *controller* is the web application where you manage these projects, workspaces and users.

Choose the installation files for the release you intend to run. The published rc6 release predates Bitbucket Cloud integration and local authenticator-app sign-in. The Claude Desktop instructions apply to installations that include the Claude Code integration and a compatible workspace guest. [Find release assets]({{ '/install/' | relative_url }}#get-the-installation-files)

## From an existing AWS network to an open editor

1. **Choose how people will reach ShiftBox.** Use a private connection if your team already connects to your Amazon Virtual Private Cloud (VPC). Use public HTTPS to connect over the internet from approved addresses. Both options in the current template use a domain you control for browser certificates. [Compare deployment options]({{ '/install/' | relative_url }}#get-the-installation-files)
2. **Install the controller.** Create one CloudFormation stack, then complete first-login setup in the browser. Start with the installation files for your release. [Install ShiftBox on AWS]({{ '/install/' | relative_url }})
3. **Open the first workspace.** Connect your account for the project’s Git provider, create a project or choose one shared with you, then launch a workspace and select **Open IDE**. [Launch your first workspace]({{ '/first-workspace/' | relative_url }})

Already have a workspace? Open **Workspaces** to resume it in VS Code, connect over SSH, or open the same checkout in Claude Desktop on your Mac. [Find and manage workspaces]({{ '/workspaces/' | relative_url }}) · [Connect Claude Desktop]({{ '/workspaces/' | relative_url }}#claude-code-on-a-paired-mac)

## Before inviting your team

Decide who can create and launch projects, whether local accounts need an authenticator app, how long people stay signed in, and how much compute and disk space the team can use. [Configure ShiftBox for your team]({{ '/configure/' | relative_url }})

If setup stops, start with the symptom on screen. Before an upgrade or teardown, verify a backup and save the workspace files you want to keep. [Troubleshoot an installation]({{ '/troubleshooting/' | relative_url }}) · [Back up and recover ShiftBox]({{ '/upgrade-recovery/' | relative_url }})
