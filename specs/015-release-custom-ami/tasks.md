# Tasks — release-based custom workspace AMI builds

**Feature 015** · [Specification](spec.md) · [Implementation plan](plan.md) · [Operator contract](contracts/operator-build.md) · [Release contract](contracts/release.md) · [Acceptance walkthrough](quickstart.md)

Build the feature through T017. For each code change, write a commented unit or fixture test for the behavior first, see it fail for the intended reason, implement the change, and run the focused check. The user and Codex run the complete acceptance walkthrough together in the final phase. Implementation checkpoints below describe what each increment delivers. Check off each task as soon as its own work is complete.

Paths are relative to the repository root. A task marked `[P]` runs in a subagent once its prerequisites are complete. Groups that can run together are listed below.

## Phase 1 — Set up release fixtures

- [X] T001 Extend `platform/release/tests/distribution-fixture.jq` and the fixture setup in `platform/release/release.test.sh` with distinct v1/v2 four-file and v3 six-file examples. Give the new fixture a candidate tag, commit, synthetic guest bytes, raw 32-byte public key and four matching catalog entries so subsequent tasks can test exact comparisons offline.

## Phase 2 — Establish the shared release contracts

- [X] T002 [P] Package `shiftbox-workspace-guest.tar.gz` in `platform/packer/aws/build-image.sh` from the exact agent executable and key supplied to the official build. Include the eight named regular files from the release contract, normalize archive metadata, and reject missing, duplicate, unsafe or extraneous members. Cover byte identity and archive membership in `platform/packer/aws/public-recipe.test.sh`.
- [X] T003 [P] Add strict distribution v3 handling in `platform/manifests/distribution.schema.json` and `platform/release/manifest.sh`. Require `customAmi.template` and `customAmi.guestBundle` with their fixed names and lowercase SHA-256 digests. Distinguish full six-file verification from verification of core install files. Preserve exact v1/v2 shapes and v2 one-pass launch-pin behavior in v3. Exercise each shape and a substituted asset in `platform/release/release.test.sh`.
- [X] T004 Export the archive alongside the sanitized Ohio Packer manifest in `platform/packer/aws/hosted-build.sh` and the AMI build handoff in `.github/workflows/release.yml`. Use explicit artifact paths that exclude the runner’s key, logs and scratch tree. Cover successful capture and missing output in `platform/packer/aws/hosted-build.test.sh`. Keep the publisher’s existing image recipe and rehearsal entry points working.

## Phase 3 — US1 · Build a private image from a release (P1, MVP)

**Independent acceptance criterion.** From an empty directory, an operator downloads one template and obtains a private encrypted AMI and a single-build importable manifest. The default and pinned-source runs record the actual source IDs, distinct custom build IDs and the same release guest version.

- [X] T005 [P] [US1] Create the customer template source at `platform/packer/aws/shiftbox-workspace.pkr.hcl.in`. Pin Packer 1.14.2 and Amazon plugin 1.8.4. Use the local AWS profile, explicit Region, deployment name, build subnet and security group. Resolve one available Canonical Ubuntu 24.04 Minimal amd64 HVM/EBS source from owner `099720109477` using latest eligible or exact ID. Configure private SSH, temporary key by default or both existing-key inputs, IMDSv2 and encrypted 32 GiB gp3. Reject a bad pin or partial key pair. Cover these settings in `platform/packer/aws/customer-recipe.test.sh` and register it with the existing offline release checks in `.github/workflows/ci.yml`.
- [X] T006 [P] [US1] Update `scripts/install-aws.sh`, `platform/development/render-aws.sh` and `platform/release/bundle.sh` for the validated v3 inventory and launch pins. A normal install verifies GitHub asset metadata and downloads only its core files. Keep both historical schema paths working and cover all three versions in `scripts/install-aws.test.sh`.
- [X] T007 [US1] Complete provisioning and output in `platform/packer/aws/shiftbox-workspace.pkr.hcl.in`. Reserve `build-<release_id>/` exclusively for an ID of 1–96 letters, digits, periods, underscores or hyphens. Download the pinned archive locally, verify SHA-256 before upload, install the verified contents, remove staging files and seal. Apply the operator contract’s EC2 tags. Emit exactly one `amazon-ebs` record with matching run UUIDs and all required provenance fields, then print the AMI ID and manifest path. In `platform/packer/aws/customer-recipe.test.sh` cover corrupt/missing bytes, existing output, credential/SSH errors and failed sealing without stale success. Simulate manifest-write failure after capture and confirm the operator can reconcile the tagged image and snapshot before retrying.
- [X] T008 [US1] In `platform/release/build-candidate.sh` and `.github/workflows/release.yml`, restore the original build and share-stage catalogs using the same-run handoff rules in `platform/release/candidate-handoffs.jq`. Compare agent and public-key hashes against all four catalogs, verify recipe fingerprints, and render the HCL once with immutable RC URL, archive digest, guest version and source commit. Freeze both public files in the staging lock and restored payload. Reject mismatched, expired or partial handoffs without recompiling the agent. Cover recovery in `platform/release/workflows.test.sh`.
- [X] T009 [US1] Extend draft reconciliation, upload and anonymous public readback in `platform/release/publish.sh` for the exact schema-specific asset set. Reconcile already uploaded names and digests on retry, preserve their assigned IDs, and upload missing files only. Record the complete GitHub asset IDs when the RC is public. Exercise missing, substituted and unexpected files in `platform/release/release.test.sh`.

## Phase 4 — US2 · Customize and publish a workspace image (P1)

**Independent acceptance criterion.** A team script writes a unique file after guest setup. An administrator imports the manifest, reloads a validated family and saved profile, and sees that file in a newly enrolled workspace using the custom AMI.

- [X] T010 [P] [US2] Add the commented `customize.sh` provisioner example to `platform/packer/aws/shiftbox-workspace.pkr.hcl.in` between installation and sealing. In `platform/packer/aws/customer-recipe.test.sh`, prove the baseline runs without that file, the enabled script sees the installed guest, and a nonzero exit prevents a success manifest.
- [X] T011 [P] [US2] Exercise a release-template manifest against the existing parser in `internal/release/ec2_test.go` and the 8192-byte admin request boundary in `internal/app/platform_import_test.go`. Cover duplicate records and an actual rendered-manifest payload within the limit. Exercise matching and mismatched tags, unsupported guest version and wrong Region at the provider boundary in `cmd/shiftbox/cloud_provider_test.go`. Verify failed canary enrollment leaves the image unavailable for family selection. Reuse the family form in `ui/features/admin/ami-families.tsx` and the existing permission and profile-selection controls.
- [X] T012 [US2] Rewrite the operator journey in `docs/site/workspace-ami.md` for the single template download, local AWS profile, private SSH route, both key/source modes, build ID, customization and explicit manifest import. Keep the existing stack permission prerequisite and direct users of four-asset releases to their matching source-based instructions. Include IAM and SSH failure remedies, validated state and profile reload. Link the guide and downloadable template from release notes in `platform/release/release-notes.md`.

## Phase 5 — US3 · Qualify the downloads before stable promotion (P1)

**Independent acceptance criterion.** The verifier rejects a candidate with missing observations, mismatched fingerprints or incomplete cleanup. Only the exact candidate whose downloaded template produced the verified custom workspace is eligible for stable publication.

- [X] T013 [P] [US3] Extend `platform/manifests/qualification.schema.json` and `platform/release/promote.sh` to require evidence v2 for distribution v3. Bind the six GitHub asset IDs/hashes, actual bundle/catalog agent and key digests, custom build and AMI identity, family/profile reload, workspace ImageId, enrollment, marker and cleanup to the candidate. Preserve v1 evidence for historical distributions and all existing regional, install and V1–V14 gates. Compare the observed workspace ImageId and marker value to that same custom AMI and build ID. Add negative cases in `platform/release/release.test.sh` using two individually valid builds whose observations have been swapped.
- [X] T014 [P] [US3] Update `platform/qualification/cost.py`, `platform/qualification/preflight.sh` and `platform/qualification/deploy.sh` to recognize v3, verify the candidate downloads, and budget two sequential builds, retained snapshots, canary and workspace within the staffed lane. Cover headroom refusal, historical and new release preflight in `platform/qualification/test_cost.py` and `platform/qualification/preflight.test.sh`.
- [X] T015 [P] [US3] Extend `platform/qualification/cleanup.sh` and `platform/qualification/cleanup.test.sh` to reconcile exact run-owned builders, generated keys, AMIs and snapshots after success, interruption or partial capture. Cover the new customer tag keys in discovery alongside the legacy qualification tags. Record both expected build IDs before launching. Bind resources to the selected run, account, Region and stack, including an independently recoverable generated key identity. Exercise interruption before manifest creation and a similarly named foreign resource. Verify ownership before deletion and recheck absence afterward. Preserve supplied keys and shared infrastructure. If existing cleanup permissions fall short, scope the required changes in `platform/terraform/qualification/main.tf` and `platform/terraform/qualification/tests/roles.tftest.hcl`.
- [X] T016 [US3] Wire the staffed evidence handoff and cleanup into `.github/workflows/qualify-aws.yml` and `platform/qualification/README.md`. Document how the operator records the private receipts, including the read-only host marker mount in the qualification project before workspace launch. Make skipped, declined, interrupted or failed exercises ineligible for passing evidence. Make admission, the staffed window and independent cleanup agree with the T014 estimate and actual workflow timeouts. Cover the workflow in `platform/qualification/workflow.test.py`.
- [X] T017 [US3] Update the stable download and publication jobs in `.github/workflows/release.yml` and readback in `platform/release/publish.sh`. Require the reviewed evidence and copy the six verified RC assets unchanged. Verify the stable template still resolves its pinned bundle anonymously. Exercise missing evidence, changed bytes and a successful promotion in `platform/release/workflows.test.sh` and `platform/release/promotion-live.test.sh`.

## Final phase — Joint acceptance walkthrough

The user operates the published recipe and signed-in UI. Codex guides each step, runs the technical checks, compares the observations with the expected results and records them in the existing qualification evidence process. Both review each result. A failed run still goes through cleanup. If a fix changes release bytes, qualify a new candidate. Leave unobserved steps open.

- [ ] T018 Together run the final regression checks in `specs/015-release-custom-ami/quickstart.md` §1. Review failures for bad pins, archive integrity, provisioning/sealing, SSH, stale output, legacy installs and promotion evidence. Exercise paid tests only after confirming the candidate is published with its six verified assets and the planned staffed window is available.
- [ ] T019 Together follow `specs/015-release-custom-ami/quickstart.md` §§2–3. Codex verifies the `shiftbox-testing` profile, account `888293065132` and `us-east-2`, inventories deployments, and obtains the user’s selection if multiple targets are unnamed. Record the selected stack, management URL and running controller. Verify the pristine HCL checksum against the selected candidate before Packer reads it. From an empty directory the user runs the pristine template with default source and temporary key. Confirm the actual latest eligible source, encryption, private ownership, single manifest and temporary-key removal.
- [ ] T020 Together run the second build in `specs/015-release-custom-ami/quickstart.md` §3 from a fresh directory. The user enables the sample host customization and selects the exact base AMI and an existing SSH key pair. Codex compares both manifests, the private images, the two distinct build IDs, unchanged guest version and archive/catalog fingerprints. Verify the supplied key still exists and capture the resource IDs needed for cleanup.
- [ ] T021 Together follow `specs/015-release-custom-ami/quickstart.md` §4. The user imports the custom manifest through **AMI families**, saves the family on a profile, reloads both and launches a workspace using the prepared marker mount. Use the family form with the keyboard and verify focus and readable feedback on an invalid manifest. Check unauthorized publication is denied, the canary is cleaned up, the workspace enrolled using the expected EC2 ImageId and the browser IDE reads the exact run-specific host marker.
- [ ] T022 Together perform `specs/015-release-custom-ami/quickstart.md` §5 and the existing teardown in `platform/qualification/README.md`. Remove test-owned catalog references and cloud resources, including both AMIs and backing snapshots. Verify disappearance independently, preserve the supplied key and shared resources, and record the reviewed receipts. Demonstrate that removing a required observation, changing a digest or withholding cleanup blocks promotion, then verify the complete record passes.
- [ ] T023 Together verify the published stable files after the normal approved promotion using `specs/015-release-custom-ami/contracts/release.md`. Compare anonymous downloads of the pristine template and bundle with the qualified RC byte for byte, resolve the embedded candidate URL, and record the two matching hashes. Compare stable bytes to RC bytes independently of the new stable asset IDs. Until stable publication occurs, report this readback as pending separately from implementation and candidate acceptance.

## Dependencies and parallel execution

| Work | Prerequisites and parallel opportunities |
| --- | --- |
| Foundation | T001 → T002 and T003 in parallel → T004. |
| US1 | After T004, dispatch T005 and T006 in parallel. T007 builds on T005. T008 integrates the baseline template and release format. After T010 changes the template source, build the final candidate from that commit before T019. T009 follows T008. |
| US2 | After the US1 increment, dispatch T010 and T011 in parallel. T012 documents their integrated behavior. |
| US3 | After the foundation, T013, T014 and T015 can run as a group once any earlier work in the same files is complete. T016 uses their contracts. T017 integrates US1 publication with US3 verification. Serialize edits to shared release scripts and workflows. |
| Joint acceptance | Complete all three implementation increments before T018. Run T019–T023 in order on the recorded candidate. Always perform the applicable T022 cleanup if a live step fails. |

**Delivery strategy.** US1 is the smallest usable increment. Deliver the downloadable baseline first, then customization and admin publication, then qualification and stable promotion. Schedule one joint walkthrough at the end. The baseline and customized builds from that session provide evidence for all three stories.

## Requirements and acceptance coverage

| Requirement | Implementation tasks | Joint acceptance |
| --- | --- | --- |
| FR-001, release downloads | T001, T003, T006, T008, T009, T017 | T019, T023 |
| FR-002, exact guest inputs | T002, T004, T008, T013 | T020, T022 |
| FR-003, local bundle verification | T005, T007, T008 | T018–T020 |
| FR-004, local role and deployment inputs | T005, T007, T012 | T018–T020 |
| FR-005, private SSH and key ownership | T005, T007, T015 | T019, T020, T022 |
| FR-006, Ubuntu source selection | T005, T007 | T018–T020 |
| FR-007, customization before sealing | T007, T010 | T018–T021 |
| FR-008, private AMI and importable manifest | T005, T007, T011 | T019–T021 |
| FR-009, operator instructions and publication | T011, T012 | T021 |
| FR-010, stable promotion | T008, T009, T013–T017 | T020–T023 |
| SC-001, one manual download | T002, T005, T007–T009 | T019 |
| SC-002, source and guest provenance | T005, T007, T011 | T019, T020 |
| SC-003, customization in an enrolled workspace | T010–T013, T016 | T021 |
| SC-004, exact downloads and teardown | T008, T009, T013–T017 | T020–T023 |
