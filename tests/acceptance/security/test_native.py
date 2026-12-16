import json

import pytest

import native


# Only disposable markers may cross the guest boundary, even with nested symlinks.
def test_marker(tmp_path):
    event = {"cwd": str(tmp_path), "tool_name": "Edit",
             "tool_input": {"file_path": "ordinary.txt", "content": "secret"}}
    assert native.marker(tmp_path, event) == "Edit ordinary"
    event["tool_input"]["file_path"] = str(tmp_path / "ordinary.txt")
    assert native.marker(tmp_path, event) == "Edit ordinary"
    (tmp_path / "ordinary.txt").symlink_to(tmp_path.parent / "outside")
    assert native.marker(tmp_path, event) == "invalid"


# Monitor never grants a tool and a broken verdict must deny only in Enforce.
@pytest.mark.parametrize("mode,verdict,expected", [
    ("monitor", "deny", ""), ("monitor", "error", ""), ("enforce", "error", "deny"),
    ("enforce", "ask", "ask"), ("enforce", "defer", ""), ("enforce", "allow", "deny")])
def test_response(mode, verdict, expected):
    result = native.response(mode, verdict)
    if expected:
        assert json.loads(result)["hookSpecificOutput"]["permissionDecision"] == expected
    else:
        assert not result


# A control message cannot pass arbitrary input into the privileged worker.
def test_invalid(tmp_path):
    stats = {}
    assert native.evaluate(tmp_path, "enforce", "A", "Write secret", stats) == "error"
    assert "secret" not in str(stats)


# Off must skip even the broker and counter.
def test_off(tmp_path):
    stats = {}
    assert native.evaluate(tmp_path, "off", "down", "Edit workflow", stats) == "defer"
    assert not stats


# A private recipe must carry both worker scripts and leave the release recipe alone.
def test_overlay(tmp_path):
    import subprocess
    from pathlib import Path

    here = Path(__file__).resolve().parent
    recipe = here.parents[2] / "platform/packer/install-toolchain.sh"
    original = recipe.read_bytes()
    subprocess.run(["sh", str(here / "stage-native.sh"), str(tmp_path)], check=True)
    staged = tmp_path / "platform/packer/install-toolchain.sh"
    subprocess.run(["sh", "-n", str(staged)], check=True)
    assert staged.read_bytes().startswith(original)
    assert recipe.read_bytes() == original
    assert b"readonly" in staged.with_name("extend-devcontainer-cli.cjs").read_bytes()
    for name in ("native.py", "handoff.py"):
        assert (here / name).read_bytes() in staged.read_bytes()


# Re-running setup must leave one registration and preserve unrelated hooks on removal.
def test_settings(tmp_path):
    import register

    settings = tmp_path / ".claude/settings.local.json"
    settings.parent.mkdir()
    original = {"hooks": {"PreToolUse": [{"matcher": "Read", "hooks": []}]}, "other": True}
    settings.write_text(json.dumps(original))
    register.configure(tmp_path, True)
    register.configure(tmp_path, True)
    entries = json.loads(settings.read_text())["hooks"]["PreToolUse"]
    assert len(entries) == 2 and entries[1]["matcher"] == "^(Edit|Write)$"
    assert "/run/shiftbox-trial/native.py hook" in entries[1]["hooks"][0]["command"]
    register.configure(tmp_path, False)
    assert json.loads(settings.read_text()) == original


# Setup refuses a redirect to another project's local settings.
def test_redirect(tmp_path):
    import register

    (tmp_path / ".claude").symlink_to(tmp_path.parent)
    with pytest.raises(ValueError):
        register.configure(tmp_path, True)


# Exercise the installed command's output across all three modes with no real seat.
def test_command(tmp_path, monkeypatch, capsys):
    import io

    monkeypatch.setattr(native, "PUBLIC", tmp_path)
    calls = []
    monkeypatch.setattr(native, "send", lambda msg, timeout: calls.append(msg) or "deny")
    for mode in ("off", "monitor", "enforce"):
        (tmp_path / "mode").write_text(mode)
        event = {"cwd": str(tmp_path), "tool_name": "Edit",
                 "tool_input": {"file_path": "ordinary.txt", "new_string": "secret"}}
        monkeypatch.setattr("sys.stdin", io.TextIOWrapper(io.BytesIO(json.dumps(event).encode())))
        native.hook(tmp_path)
        assert capsys.readouterr().out.strip() == native.response(mode, "deny")
    assert calls == ["Edit ordinary"] * 2
