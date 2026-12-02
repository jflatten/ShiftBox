"""Reconcile the two private Packer builds from the staffed Ohio qualification plan."""

import json
import re
import subprocess
import sys
import time

REGION = "us-east-2"
RUN = re.compile(r"sbq-[1-9][0-9]{0,15}-[1-9][0-9]{0,3}")
# command, response array, resource ID field, EC2 filter name and ID prefix
KINDS = {
    "instances": ("Reservations", "InstanceId", "instance-id", "i"),
    "volumes": ("Volumes", "VolumeId", "volume-id", "vol"),
    "images": ("Images", "ImageId", "image-id", "ami"),
    "snapshots": ("Snapshots", "SnapshotId", "snapshot-id", "snap"),
    "key-pairs": ("KeyPairs", "KeyPairId", "key-pair-id", "key"),
}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def ec2(action, *args):
    result = subprocess.run(
        ["aws", "--region", REGION, "ec2", action, *args, "--output", "json",
         "--cli-connect-timeout", "8", "--cli-read-timeout", "20"],
        capture_output=True, check=False,
    )
    # Keep resource identifiers in private receipts.
    require(result.returncode == 0, f"EC2 {action} failed in {REGION}")
    return json.loads(result.stdout or b"{}")


def describe(kind, account, filters):
    args = {"images": ["--owners", account], "snapshots": ["--owner-ids", account]}.get(kind, [])
    rows = ec2("describe-" + kind, *args, "--filters", *filters)[KINDS[kind][0]]
    require(isinstance(rows, list), "invalid EC2 inventory")
    if kind == "instances":
        require(all(r["OwnerId"] == account for r in rows), "unexpected builder owner")
        rows = [i for reservation in rows for i in reservation["Instances"] if i["State"]["Name"] != "terminated"]
    if kind == "images":
        rows = [i for i in rows if i["State"] != "deregistered"]
    if kind in {"images", "snapshots"}:
        require(all(r["OwnerId"] == account for r in rows), "unexpected image or snapshot owner")
    return rows


def build_plan(account, stack):
    require(RUN.fullmatch(stack), "invalid qualification stack name")
    baseline = "baseline-" + stack
    return dict(stack=stack, account=account, region=REGION, baselineBuildId=baseline,
                customBuildId="custom-" + stack, generatedKeyName=f"shiftbox-{stack}-{baseline}")


def tag(row, key):
    values = [t["Value"] for t in row.get("Tags", []) if t["Key"] == key]
    require(len(values) == 1, "missing or ambiguous build ownership tag")
    return values[0]


def inventory(account, stack=None):
    """Read EC2 directly, including after a runner disappears before writing its manifest."""
    filters = ["Name=tag:shiftbox-project,Values=shiftbox",
               "Name=tag:shiftbox-cluster-name,Values=" + (stack or "sbq-*"),
               "Name=tag:shiftbox-build-id,Values=baseline-{0},custom-{0}".format(stack or "sbq-*")]
    resources = {}
    for kind, (_, id_field, _, prefix) in KINDS.items():
        query = filters
        if stack and kind == "key-pairs":
            # The supplied key never enters the delete set. A name collision without
            # the generated key's exact ownership tags requires manual reconciliation.
            query = ["Name=key-name,Values=" + build_plan(account, stack)["generatedKeyName"]]
        for row in describe(kind, account, query):
            owner = tag(row, "shiftbox-cluster-name")
            require(tag(row, "shiftbox-project") == "shiftbox" and (stack is None or owner == stack),
                    "resource does not belong to the selected qualification stack")
            build = tag(row, "shiftbox-build-id")
            if stack is None and (not RUN.fullmatch(owner) or build not in ("baseline-" + owner, "custom-" + owner)):
                continue
            plan = build_plan(account, owner)
            require(build in (plan["baselineBuildId"], plan["customBuildId"]), "unexpected qualification build ID")
            if kind == "key-pairs":
                if stack is None and row["KeyName"] != plan["generatedKeyName"]:
                    continue
                require(build == plan["baselineBuildId"] and row["KeyName"] == plan["generatedKeyName"],
                        "unverified generated key identity")
            if kind == "images":
                require(row["Public"] is False and row["Name"] == f"shiftbox-{build}-amd64",
                        "unverified private image identity")
            ident = row[id_field]
            require(re.fullmatch(prefix + "-[a-f0-9]+", ident) and ident not in resources, "invalid EC2 identity")
            resources[ident] = (kind, row, owner, build)
    return resources


def clean(account, stack, budget):
    stop = time.monotonic() + budget
    requested = set()
    while time.monotonic() < stop:
        resources = inventory(account, stack)
        # Check every backing snapshot before deregistering the only AMI that identifies it.
        # During capture EC2 may report a pending image before its snapshot list is ready.
        for kind, row, _, build in resources.values():
            if kind == "images" and row["State"] != "pending":
                for disk in row["BlockDeviceMappings"]:
                    if "Ebs" in disk:
                        snap = resources.get(disk["Ebs"]["SnapshotId"])
                        require(snap and snap[0] == "snapshots" and snap[3] == build,
                                "could not verify the image's backing snapshot")

        for ident, (kind, row, _, _) in resources.items():
            if (kind, ident) in requested:
                continue
            if kind == "instances":
                if row["State"]["Name"] == "shutting-down":
                    continue
                ec2("terminate-instances", "--instance-ids", ident)
            elif kind == "volumes":
                if row["State"] != "available" or row["Attachments"]:
                    continue
                ec2("delete-volume", "--volume-id", ident)
            elif kind == "images":
                if row["State"] == "pending":
                    continue
                ec2("deregister-image", "--image-id", ident)
            elif kind == "snapshots":
                if row["State"] == "pending" or any(obj[0] == "images" for obj in resources.values()):
                    continue
                ec2("delete-snapshot", "--snapshot-id", ident)
            else:
                ec2("delete-key-pair", "--key-pair-id", ident)
            requested.add((kind, ident))

        if not resources:
            # Confirm using the recorded IDs independently of the ownership tag indexes.
            for kind, ident in requested:
                rows = describe(kind, account, [f"Name={KINDS[kind][2]},Values={ident}"])
                require(not rows, "build resource is still present after cleanup")
            return
        time.sleep(3)
    raise ValueError("timed out waiting for custom build teardown")


if __name__ == "__main__":
    try:
        operation, account, *args = sys.argv[1:]
        if operation == "discover":
            for stack in sorted({row[2] for row in inventory(account).values()}):
                print(stack)
        elif operation == "build-plan":
            print(json.dumps(build_plan(account, args[0])))
        elif operation == "clean":
            clean(account, args[0], int(args[1]))
        else:
            raise ValueError("expected a build cleanup operation")
    except (KeyError, ValueError, TypeError, OSError) as error:
        sys.exit(f"ShiftBox qualification cleanup: {error}")
