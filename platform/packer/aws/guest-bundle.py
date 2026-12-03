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


def package(path):
    recipe = Path(__file__).parent
    with path.open("xb") as output, gzip.GzipFile(filename="", mode="wb", fileobj=output, mtime=0) as zipped:
        with tarfile.open(fileobj=zipped, mode="w|", format=tarfile.USTAR_FORMAT) as archive:
            for name, (relative, mode) in sorted(INPUTS.items()):
                source = recipe / relative if relative else path.parent / name
                if source.is_symlink() or not source.is_file():
                    raise ValueError(f"Expected regular guest input {name}")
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
