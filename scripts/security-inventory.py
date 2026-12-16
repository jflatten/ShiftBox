#!/usr/bin/env python3
"""Generate descriptors from the guest's pinned source releases, without running a sensor.

Run python3 scripts/security-inventory.py [--write] [--archives DIR]. For an
offline check, supply libs.tar.gz, container.cpp and prempti.tar.gz in DIR.
Default is check.
Source inspection includes table-only fields and hidden providers that CLI
listings can omit. It cannot establish successful extraction on a guest.

Falco 0.45.2 registers libsinsp 0.26.1's syscall check list plus the generic
event fields on each plugin source. See userspace/falco/app/actions/{load_plugins,
init_inspectors}.cpp and cmake/modules/falcosecurity-libs.cmake at
https://github.com/falcosecurity/falco/tree/0.45.2 . Native rules use the container and
Prempti coding_agent plugins. Preserve names, types and flags only.
"""

import argparse
import hashlib
import io
import json
from pathlib import Path
import re
import tarfile
import urllib.request


PREMPTI = "cf0dbb7afa7e65303429c107247fc3bc625e9bac"
CONTAINER = "9064e9d620538aebf32912fa00f6b9ef95d46a37"


def verified(directory, name, url, checksum):
    if directory:
        raw = (directory / name).read_bytes()
    else:
        with urllib.request.urlopen(url, timeout=30) as response:
            raw = response.read()
    if hashlib.sha256(raw).hexdigest() != checksum:
        raise ValueError(f"Unverified {name} source")
    return raw


def archive(directory, name, ref, checksum):
    url = f"https://codeload.github.com/falcosecurity/{name}/tar.gz/{ref}"
    raw = verified(directory, name + ".tar.gz", url, checksum)
    return tarfile.open(fileobj=io.BytesIO(raw), mode="r:gz")


def container_fields(directory):
    # The 0.7.6 plugin bundled with Falco declares fields in C++ registration order.
    url = (f"https://raw.githubusercontent.com/falcosecurity/plugins/{CONTAINER}/"
           "plugins/container/src/caps/extract/extract.cpp")
    source = verified(directory, "container.cpp", url,
                      "1c5db4cfcaec141b09b97680024e92b5a4822ff8668892be12907698886ee75e").decode()
    entries = source.split("{ft::FTYPE_")[1:]
    if len(entries) != 61:
        raise ValueError("Review changes to container registration")
    for entry in entries:
        match = re.match(r'(\w+),\s*"([^"]+)"', entry)
        if not match:
            raise ValueError("Unknown container field registration")
        kind, key = match.groups()
        row = {"source": "falco", "key": key, "type": kind, "plugin": "container"}
        if "req_key_arg" in entry or "req_both_arg" in entry:
            row["argument"] = "required"
        if "[Deprecated]" in entry:
            row["hidden"] = True
        yield row


def runtime_fields(libs):
    def read(name):
        return libs.extractfile(f"libs-0.26.1/userspace/libsinsp/{name}.cpp").read().decode()

    groups = re.findall(r"make_unique<sinsp_filter_check_(\w+)>", read("filter_check_list"))
    if len(groups) != 9:
        raise ValueError("Review changes to libsinsp registration")
    for group in groups:
        source = read("sinsp_filtercheck_" + group)
        fields = re.findall(r'\{PT_(\w+),\s*([^,]+),\s*PF_\w+,\s*"([^"]+)"', source)
        if not fields or len(fields) != source.count("{PT_"):
            raise ValueError(f"Incomplete field definitions in {group}")
        for kind, flags, key in fields:
            row = {"source": "falco", "key": key, "type": kind}
            if "EPF_IS_LIST" in flags:
                row["list"] = True
            if "EPF_ARG_REQUIRED" in flags:
                row["argument"] = "required"
            elif "EPF_ARG_ALLOWED" in flags:
                row["argument"] = "optional"
            if "FL_HIDDEN" in source or "EPF_TABLE_ONLY" in flags or "EPF_DEPRECATED" in flags:
                row["hidden"] = True
            if "EPF_FILTER_ONLY" in flags:
                row["filterOnly"] = True
            yield row
            if group == "gen_event":
                yield dict(row, source="prempti")


def plugin_fields(prempti):
    path = f"prempti-{PREMPTI}/plugins/coding-agents-plugin/src/extract.rs"
    source = prempti.extractfile(path).read().decode()
    extractors = dict(re.findall(r"fn (extract_\w+)\([^)]*\) -> Result<(\w+), Error>", source))
    fields = re.findall(r'field\("([^"]+)", &Self::(extract_\w+)\)', source)
    if len(fields) != 22 or len(fields) != len(extractors):
        raise ValueError("Review changes to coding_agent registration")
    for key, method in fields:
        kind = {"CString": "STRING", "u64": "UINT64"}[extractors[method]]
        yield {"source": "prempti", "key": key, "type": kind, "plugin": "coding_agent"}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--archives", type=Path)
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    with archive(args.archives, "libs", "refs/tags/0.26.1",
                 "4ded90e99fe0ecdd50d63395e8c9a2333cfe1d839dcf4fdbbcc2201cf44628f6") as libs:
        fields = list(runtime_fields(libs))
    fields.extend(container_fields(args.archives))
    with archive(args.archives, "prempti", PREMPTI,
                 "587fadcb0fe952b8f746cc4ee9539439cc4c41e8d65aca83f1ead8d42f4d95c4") as prempti:
        fields.extend(plugin_fields(prempti))
    fields.sort(key=lambda row: (row["source"], row["key"]))
    if len(set((r["source"], r["key"]) for r in fields)) != len(fields):
        raise ValueError("Ambiguous source and key")
    encoded = "[\n  " + ",\n  ".join(map(json.dumps, fields)) + "\n]\n"
    destination = Path(__file__).resolve().parents[1] / "internal/security/fields.json"
    if args.write:
        destination.write_text(encoded)
    elif destination.read_text() != encoded:
        raise SystemExit("Catalog mismatch. Review sensor versions and regenerate with --write.")


if __name__ == "__main__":
    main()
