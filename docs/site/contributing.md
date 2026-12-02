---
layout: default
title: Build and contribute
permalink: /contributing/
---

# Build ShiftBox from source

Clone the public repository and work from reviewed `main`.

```sh
git clone https://github.com/jflatten/ShiftBox.git
cd ShiftBox
git switch main
npm --prefix ui ci
make fmt-check vet test race
make ui-test build
```

Use the Go version in `go.mod` and the Node version in `ui/package.json`. The build exports and embeds the UI in the Go controller. See the repository's Makefile and fixture setup for integration and browser checks.

## Testing the current source on AWS

For maintainers with access to the repository’s **aws-testing** environment, the **Deploy private AWS test from main** GitHub Actions workflow builds private artifacts from the selected commit on `main` and deploys a test stack in Ohio. Use the stack outputs for first login, verify the starter profiles and launch a workspace. Record the tested commit and clean up the test resources. [Private AWS test prerequisites, verification and cleanup](https://github.com/jflatten/ShiftBox/tree/main/platform/development#deploy-the-tip-of-main-from-github-actions)

To test a published release, use its regional CloudFormation link. The same template supports private and public HTTPS. [Install a published ShiftBox release]({{ '/install/' | relative_url }})

For a public release candidate, the protected tag identifies a reviewed commit on `main`. Packer verifies that exact checkout before building the standard workspace guest. Qualify both Git providers using the published candidate image and its seeded profiles. [Public AWS release procedure](https://github.com/jflatten/ShiftBox/blob/main/platform/release/README.md#run-a-protected-release)

Branches and pull requests use normal CI. [ShiftBox architecture on main](https://github.com/jflatten/ShiftBox/blob/main/documentation/architecture/design-readback.md)

Windows helper pilot participants can record their installation, pairing and uninstall results in the [acceptance guide](https://github.com/jflatten/ShiftBox/blob/main/specs/014-windows-helper/quickstart.md).
