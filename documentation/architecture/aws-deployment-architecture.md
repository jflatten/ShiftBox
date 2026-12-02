# ShiftBox AWS deployment architecture

The release maintainer builds and publishes a candidate from GitHub Actions using the ShiftBox publisher account. A separate AWS testing account qualifies that exact candidate. Customers then deploy the pinned release into their own AWS accounts using CloudFormation and choose private or public HTTPS.

The release workflow builds immutable candidates. The published rc6 predates local MFA and Bitbucket Cloud. The [December RC7 development record](../../specs/013-claude-code-desktop/quickstart.md#rc7-acceptance-result) covers a compatible Desktop review build. Use the selected release manifest and reviewed qualification evidence for claims about a specific candidate or stable promotion. [Release scope](../../docs/site/index.md) · [Qualification record requirements](../../platform/qualification/README.md)

## Release system

![Components, artifact flow, and account boundaries for the ShiftBox public AWS release](diagrams/aws-release-system.svg)

[Open full-size diagram](diagrams/aws-release-system.svg)

<details>
<summary>Mermaid source</summary>

```mermaid
%% Maintainer actions, release artifacts, and AWS account boundaries
flowchart TB
    accTitle: ShiftBox public AWS release system
    accDescr: Protected tags start a publisher workflow that builds and pins artifacts. Independent testing qualifies an exact candidate and returns evidence for stable promotion.
    Maintainer["Release maintainer"]
    subgraph GitHub["GitHub repository and public services"]
        Checks["Checks<br/>Exact source commit"]
        ReleaseWorkflow["Release workflow<br/>Protected RC or stable job"]
        Release["GitHub Releases<br/>Immutable assets and manifest"]
        Registry["Public GHCR<br/>Controller OCI digest"]
        Pages["GitHub Pages<br/>Docs and regional launch links"]
        Qualification["Qualification workflow<br/>Explicit approval and dispatch"]
        Evidence["Reviewed main<br/>Exact RC qualification record"]
    end

    subgraph Publisher["AWS publisher account"]
        Lease["Ohio build network<br/>Terraform, NAT, expiry cleanup"]
        Endpoint["EC2 Instance Connect Endpoint<br/>IAM-scoped SSH over TCP 22"]
        Guest["Private Packer guest<br/>Builds Ohio AMI"]
        Amis["Publisher-owned workspace AMIs<br/>Four supported regions"]
        Buckets["Regional S3 template buckets<br/>Exact object versions"]
    end

    subgraph Testing["Independent AWS testing account"]
        Tests["Disposable qualification<br/>Four AMI probes and Ohio install"]
    end

    Maintainer -->|"Protected version tag"| ReleaseWorkflow
    Checks -.->|"Required passing result"| ReleaseWorkflow
    ReleaseWorkflow -->|"Provision attempt-scoped lease"| Lease
    Lease -.->|"Provision endpoint"| Endpoint
    ReleaseWorkflow -->|"Hosted Packer via scoped OpenTunnel"| Endpoint
    Endpoint -->|"SSH to private builder"| Guest
    Guest -->|"Verified Ohio artifact"| Amis
    ReleaseWorkflow -->|"Scoped copy and share roles"| Amis
    ReleaseWorkflow -->|"Stage exact template bytes"| Buckets
    ReleaseWorkflow -->|"Build or verify exact digest"| Registry
    ReleaseWorkflow -->|"Publish release assets"| Release
    Pages -->|"Read canonical release and manifest"| Release
    Release -->|"Select exact public RC"| Qualification
    Qualification -->|"Scoped deploy and cleanup roles"| Tests
    Tests -->|"Launch exact regional images"| Amis
    Tests -->|"Fetch pinned Ohio template"| Buckets
    Tests -->|"Evidence review"| Evidence
    Evidence -.->|"Stable promotion gate"| ReleaseWorkflow
```

</details>

| Boundary | Responsibility |
| --- | --- |
| GitHub repository | Normal pushes and pull requests run Checks. A protected version tag starts release preflight, which verifies the maintainer, tag, source commit, and passing Checks before granting write credentials. GitHub Pages publishes documentation from reviewed main through a separate workflow. |
| Publisher build in Ohio (`us-east-2`) | A standard GitHub-hosted job assumes the build role through GitHub OIDC. Packer launches one private EC2 guest. Packer's local SOCKS bridge opens an IAM-scoped EC2 Instance Connect tunnel to that guest on TCP 22. A temporary NAT gateway provides package egress. The workflow retires the build network and key. Attempt-scoped expiry cleanup covers an interrupted build. |
| Publisher artifacts in four regions | Separate scoped roles build, copy, and share the workspace AMIs. A separate template role stages identical CloudFormation bytes in the versioned S3 buckets in `us-east-1`, `us-east-2`, `us-west-1`, and `us-west-2`. The public distribution policy grants read access only to published launch artifacts. The AMI backing snapshots are shareable. Customer-launched storage is encrypted in the customer account. |
| Public distribution | GitHub Releases holds the Bash installer, inspectable CloudFormation YAML, support archive, and distribution manifest. The manifest binds the controller's public GHCR digest, each regional AMI and publisher owner, each exact S3 object version, and the regional console launch links. Pages points readers to the canonical release and its launch links. |
| Independent qualification | A maintainer dispatches the workflow for an exact public RC. Separate deployment and cleanup roles operate on run-owned resources in the testing account. Cross-account launches check all four AMIs. A staffed, fresh Ohio console installation verifies the private browser path through the IDE. Teardown is verified before the evidence is approved on main. A separate cleanup path covers cancelled or lost runs when explicitly enabled. |

The publisher also fences the build by account, region, attempt tags, reviewed subnet, endpoint, and a temporary SSH key. The workflow provisions an attempt-scoped SSH key and retires the temporary credentials and build network after the Ohio build. The guest receives no instance profile and accepts SSH only from the endpoint's security group. [Publisher build plan](../../platform/packer/aws/publisher-runner-plan.md) · [Release workflow](../../.github/workflows/release.yml) · [Qualification runbook](../../platform/qualification/README.md)

## Release sequence

![Tagged release approval, private AMI build, candidate publication, independent testing, and stable promotion](diagrams/aws-release-sequence.svg)

[Open full-size diagram](diagrams/aws-release-sequence.svg)

<details>
<summary>Mermaid source</summary>

```mermaid
%% Protected candidate build, qualification, and stable promotion
sequenceDiagram
    accTitle: Release candidate to stable
    accDescr: The maintainer approves the tag. The workflow scopes each AMI phase to its verified input. An independent testing account qualifies the immutable release candidate before a stable tag can promote the same artifacts.
    actor Maintainer as Release maintainer
    participant Actions as Release Actions
    participant Publisher as AWS publisher
    participant Public as GitHub release and GHCR
    participant Testing as AWS qualification
    participant Main as Reviewed main

    Maintainer->>Actions: Push protected RC tag
    Actions->>Main: Verify peeled commit and passing Checks
    Actions->>Public: Reserve candidate draft
    Maintainer->>Actions: Approve tagged release after preflight
    Actions->>Publisher: Provision Ohio network lease and attempt key
    Actions->>Publisher: Assume build role by OIDC, then tunnel SSH via EICE
    Publisher-->>Actions: Sealed Ohio AMI and verified Packer manifest
    Note over Actions,Publisher: Freeze build handoff. Reconcile and tear down build network.
    Actions->>Publisher: Open copy role for verified Ohio AMI
    Actions->>Publisher: Copy and verify private AMIs in the other three regions
    Publisher-->>Actions: Freeze four AMI IDs and catalogs
    Actions->>Publisher: Open share role for verified regional AMIs
    Actions->>Publisher: DryRun every remaining share, then share and verify
    Actions->>Public: Stage controller at exact GHCR digest
    Actions->>Publisher: Validate and stage identical template bytes in regional S3
    Actions->>Public: Verify anonymous retrieval and publish immutable RC

    Maintainer->>Testing: Dispatch and approve qualification of this exact RC
    Testing->>Public: Verify immutable release assets and digest
    Testing->>Publisher: Consume exact public S3 versions and AMIs
    Testing->>Testing: Four regional boots, staffed Ohio install to browser IDE, cleanup
    Testing-->>Main: Submit exact-RC evidence for review

    Maintainer->>Actions: Push annotated stable tag on the same source commit
    Actions->>Main: Verify named RC and reviewed evidence commit
    Actions->>Publisher: Read back the same AMI IDs and S3 versions
    Actions->>Public: Verify exact RC payload, then publish same bytes as stable
```

</details>

After the Ohio build, the workflow freezes the verified Packer output before regional copy. It then freezes the four regional AMI identities before sharing. The public prerelease becomes the canonical candidate when its complete assets and anonymous downloads pass verification.

The stable tag names the validated RC and the reviewed evidence commit, and resolves to the RC's source commit. Stable publication independently rechecks the evidence, the controller digest, and the four regional AMIs and S3 versions. It copies identical GitHub asset bytes and reuses those existing AWS and GHCR artifacts. A changed payload requires a new RC. Stable is the default installer selection once it exists. [Release publication contract](../../specs/010-public-aws-distribution/contracts/release-publication.md)

## Customer installation

![Private ECS services, two browser access modes and private workspace instances](diagrams/aws-installation-system.svg)

<details>
<summary>Mermaid source</summary>

```mermaid
flowchart TB
    accTitle: AWS installation in an existing VPC
    accDescr: A reviewed stack deploys private controller and database services. Browsers reach the controller via a private route or an optional public network load balancer.
    Stack["One reviewed CloudFormation stack"]
    Browser["Operator or developer"]
    Public["Public mode · fixed IPv4 and NLB"]
    Private["Private mode · routed private DNS"]
    subgraph VPC["Existing customer VPC"]
        subgraph Service["Private service subnet · shared EC2 host"]
            Controller["Controller ECS service<br/>UI, Dex, proxy and EC2 adapter"]
            Database["PostgreSQL ECS service"]
            Data[("Retained installation EBS")]
            Cache[("Image cache EBS")]
        end
        Guest["Private workspace EC2<br/>Primary devcontainer and workspace EBS"]
    end
    Trust["Route 53 and Secrets Manager<br/>DNS validation, database TLS and setup claim"]
    Browser --> Public -->|HTTPS 443| Controller
    Browser --> Private -->|HTTPS 443| Controller
    Stack --> Service
    Stack --> Trust
    Trust --> Controller
    Controller -->|Verified TLS| Database
    Database --> Data
    Controller --> Data
    Controller --> Cache
    Controller -->|EC2 lifecycle| Guest
    Guest -->|Enrollment, mTLS polling and tunnel| Controller
```

</details>

The service and workspace subnets belong to the operator's existing VPC. The stack derives their network identity and provisions the ECS host, controller and PostgreSQL services, private DNS, scoped roles and retained encrypted installation storage. The image cache has its own volume. Each workspace receives its own encrypted EBS disk. Supply the subnet egress needed by AWS APIs, image registries and repository providers. [Canonical CloudFormation template](../../platform/cloudformation/aws/template.yaml)

| Path | Routing and trust |
| --- | --- |
| Private browser access | An approved source reaches the controller over an existing private route and private DNS on HTTPS 443. |
| Public browser access | A source-restricted network load balancer accepts HTTPS on a fixed public IPv4 address and forwards traffic to the private controller. Workspaces and PostgreSQL stay private. |
| Browser certificate | The controller obtains and renews the managed certificate using Certbot and Route 53 DNS validation for either access mode. The initial deployment prepares database TLS separately. |
| PostgreSQL | Scoped application and Dex roles connect to the PostgreSQL service over verified TLS on 5432. |
| Workspace traffic | The guest initiates enrollment, authenticated polling and the reverse tunnel. Authorized IDE, preview and helper traffic returns over that tunnel. |

## Customer installation sequence

![One stack deployment followed by browser claim and activation](diagrams/aws-installation-sequence.svg)

<details>
<summary>Mermaid source</summary>

```mermaid
sequenceDiagram
    accTitle: Fresh installation through first workspace
    accDescr: The operator deploys one reviewed stack, then completes first login at the management origin.
    actor Operator
    participant Stack as CloudFormation
    participant Control as Controller and PostgreSQL
    participant Guest as Workspace EC2
    Operator->>Stack: Select regional release inputs, existing subnets and browser access
    Operator->>Stack: Review and execute one create change set
    Stack->>Control: Provision storage, database TLS, DNS and services
    Control->>Control: Obtain managed browser certificate
    Stack-->>Operator: ManagementOrigin and setup claim secret reference
    Operator->>Control: Open ManagementOrigin, present claim and set administrator password
    Operator->>Control: Sign in, validate database and certificate, save capacity, activate
    Control-->>Operator: Require fresh sign-in at the same origin
    Note over Operator,Control: Installation complete
    Operator->>Control: Connect repository provider and launch an authorized project
    Control->>Guest: Launch pinned regional AMI from resource profile
    Guest->>Control: Enroll and establish tunnel
    Control-->>Operator: Open authorized browser IDE
```

</details>

1. **Deploy the stack.** Select the release’s exact regional template and image inputs, choose the existing subnets and browser access mode, then review and execute the change set. Wait for stack completion.
2. **Activate in the browser.** Retrieve the setup claim referenced by the stack. At **ManagementOrigin**, create the first administrator, validate database and certificate settings, save capacity, activate and sign in again.

A fresh installation with the starter catalog seeds Small, Medium and Large profiles from the regional workspace AMI. After activation, an administrator configures GitHub or Bitbucket Cloud and developers connect their own accounts to use repository-backed projects. Releases whose template asks for **Phase** use the historical staged SSM setup procedure. [Current install guide](../../docs/site/install.md) · [Legacy setup helper](../../docs/site/setup-helper.md) · [First workspace](../../docs/site/first-workspace.md)
