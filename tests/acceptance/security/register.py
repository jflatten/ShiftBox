"""Run via stdin as the remote developer in the disposable project only."""
import json
import os
from pathlib import Path
import shlex
import sys
import tempfile


def configure(project, enable):
    directory = project / ".claude"
    settings = directory / "settings.local.json"
    if directory.is_symlink() or settings.is_symlink():
        raise ValueError("unsafe settings location")
    directory.mkdir(mode=0o700, exist_ok=True)
    data = json.loads(settings.read_text()) if settings.exists() else {}
    hooks = data.setdefault("hooks", {})
    entries = hooks.setdefault("PreToolUse", [])
    command = shlex.join([sys.executable, "-I", "/run/shiftbox-trial/native.py",
                          "hook", str(project / "security-trial")])
    entry = {"matcher": "^(Edit|Write)$",
             "hooks": [{"type": "command", "command": command, "timeout": 10}]}
    if enable and entry not in entries:
        entries.append(entry)
    elif not enable and entry in entries:
        entries.remove(entry)
        if not entries:
            del hooks["PreToolUse"]
        if not hooks:
            del data["hooks"]
    else:
        return
    with tempfile.NamedTemporaryFile(mode="w", dir=directory, delete=False) as tmp:
        json.dump(data, tmp, indent=2)
        tmp.write("\n")
    os.replace(tmp.name, settings)


if __name__ == "__main__":
    project = Path.cwd()
    if (project != Path("/workspaces/project") or not Path("/run/shiftbox-trial/trial.sock").is_socket()
            or sys.argv[1:] not in (["install"], ["remove"])):
        sys.exit(2)
    configure(project, sys.argv[1] == "install")
