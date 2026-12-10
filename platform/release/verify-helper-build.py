"""Compare a proposed helper update with a published controller's descriptor."""
import json
import sys
from pathlib import Path


def read_descriptor(path):
    descriptor = json.loads(Path(path).read_bytes())
    build = descriptor["build"]
    if type(build) is not int or not 1 <= build <= 2147483647:
        raise ValueError("invalid macOS helper build number")
    return descriptor


previous, candidate = map(read_descriptor, sys.argv[1:])
if candidate != previous and candidate["build"] <= previous["build"]:
    sys.exit("A new macOS helper package must advance the published build number.")
