"""Verify manual main dispatch and rejection of a moved source tip."""

import hashlib
import os
from pathlib import Path
import subprocess

import pytest
import yaml


ROOT = Path(__file__).resolve().parents[2]
SOURCE = "a" * 40
HELPERS = (
    "ShiftBox-Local-Helper.dmg",
    "ShiftBox-Local-Helper.pkg",
    "macos-helper-release.json",
    "ShiftBox-Local-Helper-windows-x64.exe",
    "ShiftBox-Local-Helper-windows-arm64.exe",
)


def test_workflow_has_only_manual_entry_and_confines_artifacts():
    # Public Actions artifacts and release jobs must be outside this test workflow.
    source = (ROOT / ".github/workflows/deploy-main-aws.yml").read_text()
    workflow = yaml.load(source, Loader=yaml.BaseLoader)
    assert set(workflow["on"]) == {"workflow_dispatch"}
    assert set(workflow["jobs"]["deploy"]["needs"]) == {"helper", "windows-helper"}
    # The protected dispatch can select the provisioned signing Mac and its Installer identity.
    mac = workflow["jobs"]["helper"]
    assert mac["runs-on"] == "${{ vars.SHIFTBOX_MAC_SIGNING_RUNNER || 'macos-15' }}"
    build = next(step for step in mac["steps"] if "package.sh --portable" in step.get("run", ""))
    assert build["env"]["SHIFTBOX_MAC_INSTALLER_IDENTITY"] == "${{ vars.SHIFTBOX_MAC_INSTALLER_IDENTITY }}"
    windows = workflow["jobs"]["windows-helper"]
    # A build without publisher credentials still produces both native installers.
    assert windows["runs-on"] == "windows-2022"
    assert "SHIFTBOX_WINDOWS_SIGNING_RUNNER" not in source
    assert any("-Unsigned" in step.get("run", "") for step in windows["steps"])
    assert {job["environment"] for job in workflow["jobs"].values()} == {"aws-testing"}
    for job in workflow["jobs"].values():
        checkout = next(step for step in job["steps"] if step.get("uses", "").startswith("actions/checkout@"))
        assert checkout["with"] == {"ref": "${{ github.sha }}", "persist-credentials": "false"}
    assert "upload-artifact" not in source and "release.yml" not in source


@pytest.fixture
def dispatch_env(tmp_path):
    git = tmp_path / "git"
    git.write_text("""#!/bin/sh
case "$1" in
  rev-parse) printf '%s\\n' "$GITHUB_SHA" ;;
  status) ;;
  ls-remote) printf '%s\\trefs/heads/main\\n' "$MOCK_MAIN_SHA" ;;
  *) exit 1 ;;
esac
""", newline="\n")
    git.chmod(0o700)
    return {
        **{name: os.environ[name] for name in ("SystemRoot", "TEMP", "TMP") if name in os.environ},
        "PATH": f"{tmp_path}{os.pathsep}{os.environ['PATH']}",
        "GITHUB_REPOSITORY": "jflatten/ShiftBox", "GITHUB_EVENT_NAME": "workflow_dispatch",
        "GITHUB_REF": "refs/heads/main", "GITHUB_ACTOR_ID": "11561330", "GITHUB_TRIGGERING_ACTOR": "jflatten",
        "GITHUB_SHA": SOURCE, "GITHUB_RUN_ID": "1234", "GITHUB_RUN_ATTEMPT": "1", "MOCK_MAIN_SHA": SOURCE,
    }


@pytest.mark.parametrize(("remote_source", "expected"), [(SOURCE, 0), ("b" * 40, 1)])
def test_main_tip_guard(remote_source, expected, dispatch_env):
    # A queued dispatch that no longer matches origin/main must stop before any build.
    env = dispatch_env | {"MOCK_MAIN_SHA": remote_source}
    result = subprocess.run(["bash", ROOT / "platform/development/main-test.sh", "source"],
                            env=env, capture_output=True, text=True, check=False)
    assert result.returncode == expected, result.stderr
    if expected:
        assert "main moved after dispatch" in result.stderr


@pytest.fixture
def private_s3(tmp_path, dispatch_env):
    # Only the private, versioned test bucket is reachable through this fixture.
    aws = tmp_path / "aws"
    aws.write_text("""#!/bin/sh
case " $* " in *' + '*) exit 2 ;; esac
case "$4 $5" in
  "sts get-caller-identity") echo 888293065132 ;;
  "s3api get-bucket-location") echo us-east-2 ;;
  "s3api get-public-access-block")
    echo '{"PublicAccessBlockConfiguration":{"BlockPublicAcls":true,"BlockPublicPolicy":true,"IgnorePublicAcls":true,"RestrictPublicBuckets":true}}'
    ;;
  "s3api get-bucket-versioning") echo Enabled ;;
  "s3api put-object")
    case " $* " in
      *" --key main-test/1234/1/$EXPECTED_NAME "*" --server-side-encryption AES256 "*"source-revision=$GITHUB_SHA"*)
        echo '{"VersionId":"helper-v1"}' ;;
      *) exit 2 ;;
    esac
    ;;
  "s3api get-object")
    shift 5
    while [ "$#" -gt 1 ]; do
      case "$1" in
        --key) name=${2##*/}; [ "$2" = "main-test/1234/1/$name" ] || exit 2 ;;
        --version-id) version=$2 ;;
      esac
      shift 2
    done
    [ "$version" = "version-$name" ] || exit 3
    printf '%s' "$name" > "$1"
    printf '{"VersionId":"%s","Metadata":{"source-revision":"%s"}}\\n' "$version" "$MOCK_OBJECT_SHA"
    ;;
  *) exit 2 ;;
esac
""", newline="\n")
    aws.chmod(0o700)
    return dispatch_env | {"TEST_BUCKET": "shiftbox-test-fixture", "GITHUB_OUTPUT": (tmp_path / "output").as_posix(),
                           "MOCK_OBJECT_SHA": SOURCE}


@pytest.mark.parametrize("filename", [*HELPERS, "wrong.exe"])
def test_helper_staging_calls_private_s3_with_valid_arguments(tmp_path, private_s3, filename):
    # Only the five exact helper attachment names may acquire an immutable private object version.
    helper = tmp_path / filename
    helper.write_bytes(b"test helper bytes")
    result = subprocess.run(["bash", ROOT / "platform/development/main-test.sh", "stage-helper", helper.as_posix()],
                            env=private_s3 | {"EXPECTED_NAME": filename}, capture_output=True, text=True)
    if filename not in HELPERS:
        assert result.returncode != 0 and not (tmp_path / "output").exists()
    else:
        assert result.returncode == 0, result.stderr
        assert (tmp_path / "output").read_text().splitlines() == [
            "version=helper-v1", "sha256=" + hashlib.sha256(helper.read_bytes()).hexdigest(),
        ]


@pytest.mark.parametrize("failure", ["", "different source", "missing version", "wrong digest"])
def test_private_helper_build_context(tmp_path, private_s3, failure):
    # Build input must contain the five exact version-pinned files from the selected revision.
    env = private_s3.copy()
    hashes = []
    for platform, name in zip(("MACOS", "MACOS_INSTALLER", "DESCRIPTOR", "WINDOWS_X64", "WINDOWS_ARM64"), HELPERS):
        digest = hashlib.sha256(name.encode()).hexdigest()
        hashes.append(f"{digest}  {name}")
        env[f"TEST_{platform}_VERSION"] = "version-" + name
        env[f"TEST_{platform}_SHA256"] = digest
    if failure == "different source":
        env["MOCK_OBJECT_SHA"] = "b" * 40
    elif failure == "missing version":
        env["TEST_WINDOWS_X64_VERSION"] = "null"
    elif failure == "wrong digest":
        env["TEST_WINDOWS_ARM64_SHA256"] = "0" * 64
    target = tmp_path / "helper"
    result = subprocess.run(["bash", ROOT / "platform/development/main-test.sh", "fetch-helpers", target.as_posix()],
                            env=env, capture_output=True, text=True)
    if failure:
        assert result.returncode != 0 and not (target / "SOURCE_REVISION").exists(), result.stderr
        expected_error = {"different source": "source revision mismatch", "missing version": "missing private object version",
                          "wrong digest": "checksum mismatch"}[failure]
        assert expected_error in result.stderr
    else:
        assert result.returncode == 0, result.stderr
        assert (target / "SOURCE_REVISION").read_text().splitlines() == [SOURCE]
        assert (target / "SHA256SUMS").read_text().splitlines() == hashes
