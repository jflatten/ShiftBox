"""Package and verify the public guest files shared with the official EC2 image."""

import gzip
import hashlib
import json
from pathlib import Path
import sys
import tarfile


# Paths are relative to either the build output (agent and key) or this recipe.
INPUTS = {
    "shiftbox-agent": (None, 0o755),
    "guest-update.pub": (None, 0o644),
    "shiftbox-agent.service": ("../../guest/shiftbox-agent.service", 0o644),
    "shiftbox-start-agent": ("../../guest/shiftbox-start-agent", 0o755),
    "install-toolchain.sh": ("../install-toolchain.sh", 0o755),
    "extend-devcontainer-cli.cjs": ("../extend-devcontainer-cli.cjs", 0o644),
    "code-server.env": ("../code-server.env", 0o644),
    "seal-image.sh": ("seal-image.sh", 0o755),
}


# Check new builds against the reviewed amd64 inputs. Historical bundles
# remain verifiable against their own signed toolchain recipe fingerprints.
SENSOR_PINS = {
    "falco.tgz": "b2e9961e51601095765c6c644329673e6af2f06c02357d0e77da0f680e4910da",
    "prempti.tgz": "587fadcb0fe952b8f746cc4ee9539439cc4c41e8d65aca83f1ead8d42f4d95c4",
    "falco.LICENSE": "908a8e97d551fac9b859f653b53ac905d9de0e22d2f3099ca3120cc2525e7159",
    "prempti.LICENSE": "c71d239df91726fc519c6eb72d318ec65820627232b2f796219e87dcf35d0ab4",
}


def check_sensor_pins(installer):
    remaining = SENSOR_PINS.copy()
    for line in installer.replace("\\\n", " ").splitlines():
        fields = line.split()
        if len(fields) < 2 or fields[0] != "download" or fields[1] not in SENSOR_PINS:
            continue
        if len(fields) != 4 or fields[3] != remaining.pop(fields[1], None):
            raise ValueError(f"Unexpected sensor pin for {fields[1]}")
    if remaining:
        raise ValueError("Missing sensor pin")


def package(path):
    recipe = Path(__file__).parent
    with path.open("xb") as output, gzip.GzipFile(filename="", mode="wb", fileobj=output, mtime=0) as zipped:
        with tarfile.open(fileobj=zipped, mode="w|", format=tarfile.USTAR_FORMAT) as archive:
            for name, (relative, mode) in sorted(INPUTS.items()):
                source = recipe / relative if relative else path.parent / name
                if source.is_symlink() or not source.is_file():
                    raise ValueError(f"Expected regular guest input {name}")
                if name == "install-toolchain.sh":
                    check_sensor_pins(source.read_text(encoding="utf-8"))
                entry = tarfile.TarInfo(name)
                entry.mode = mode
                entry.size = source.stat().st_size
                with source.open("rb") as data:
                    archive.addfile(entry, data)


def fingerprints(path):
    digests = {}
    with tarfile.open(path, "r|gz") as archive:
        for entry in archive:
            if entry.name not in INPUTS or entry.name in digests or entry.type != tarfile.REGTYPE:
                raise ValueError(f"Unexpected or unsafe guest member {entry.name!r}")
            if entry.mode != INPUTS[entry.name][1] or entry.size == 0:
                raise ValueError(f"Invalid guest member mode or size for {entry.name}")
            if entry.name == "guest-update.pub" and entry.size != 32:
                raise ValueError("Expected a raw 32-byte guest update key")
            with archive.extractfile(entry) as data:
                checksum = hashlib.sha256()
                for chunk in iter(lambda: data.read(1024 * 1024), b""):
                    checksum.update(chunk)
                digests[entry.name] = checksum.hexdigest()
    if digests.keys() != INPUTS.keys():
        raise ValueError("Guest archive is missing required files")
    # Match sha256(join(":", ...)) in the official Packer manifest.
    toolchain = digests["install-toolchain.sh"] + ":" + digests["extend-devcontainer-cli.cjs"]
    return {
        "guestAgentSHA256": digests["shiftbox-agent"],
        "guestUpdateKeySHA256": digests["guest-update.pub"],
        "toolchainRecipeSHA256": hashlib.sha256(toolchain.encode("ascii")).hexdigest(),
        "codeServerRecipeSHA256": digests["code-server.env"],
    }


if __name__ == "__main__":
    if len(sys.argv) != 3 or sys.argv[1] not in {"package", "verify"}:
        sys.exit("Usage: guest-bundle.py package|verify ARCHIVE")
    path = Path(sys.argv[2])
    try:
        if sys.argv[1] == "package":
            package(path)
        print(json.dumps(fingerprints(path)))
    except (OSError, EOFError, tarfile.TarError, ValueError) as error:
        sys.exit(f"Invalid guest archive: {error}")
