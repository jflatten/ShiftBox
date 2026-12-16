"""Disposable paired sensor qualification. Never install this in the product."""
import contextlib
import json
import os
from pathlib import Path
import re
import resource
import secrets
import socket
import subprocess
import sys
import tempfile
import threading
import time

WORKFLOW = ".github/workflows/demo.yml"
MARKERS = ("credential_read", "security_write", "container_control")
ACTIONS = ("deny", "ask", "defer", "allow")

# Falco emits totals on exit even with logging disabled. Only the fixed test
# rule names and numeric counts are safe. Any nonzero drop report fails.
SHUTDOWN = re.compile(
    rb"Rule counts by severity:|Triggered rules by rule name:|Syscall event drop monitoring:"
    rb"|- event drop detected: 0 occurrences|- num times actions taken: 0"
    rb"|(?:Events detected|NOTICE|ERROR|CRITICAL|fixture-Edit|fixture-Write|fixture-seen"
    rb"|credential_read|security_write|container_control): [0-9]+"
)


def require(ok):
    if not ok:
        raise ValueError("qualification failed")


def request(address, payload):
    with socket.socket(socket.AF_UNIX) as client:
        client.settimeout(3)
        client.connect(str(address))
        client.sendall(json.dumps(payload).encode() + b"\n")
        return json.loads(client.makefile("rb").readline(8192))


def dispatch(root, mode, address, event):
    if mode == "off":
        return "defer"
    try:
        # Resolve in the calling namespace. Only known fixture paths reach the broker.
        name = event["tool_name"]
        path = Path(event["tool_input"]["file_path"])
        target = (Path(event.get("cwd", root)) / path).resolve().relative_to(root)
        require(name in ("Edit", "Write"))
        require(str(target) in (WORKFLOW, "review.txt", "ordinary.txt"))
        nonce = secrets.token_hex(12)
        clean = {"tool_name": name, "tool_input": {"file_path": str(target)},
                 "hook_event_name": "PreToolUse", "cwd": str(root), "tool_use_id": nonce}
        reply = request(address, {"version": 1, "id": nonce, "agent_name": "claude_code",
                                  "event": clean})
        require(reply["id"] == nonce and reply["decision"] in ACTIONS)
        result = "defer" if reply["decision"] == "allow" else reply["decision"]
    except (OSError, ValueError, KeyError, TypeError):
        result = "error"
    if mode == "monitor":
        return "defer"
    return "deny" if result == "error" and mode == "enforce" else result


def hook(root):
    # One atomic read binds the request to the selected pair for its whole lifetime.
    mode, slot = (root / ".selection").read_text().split()
    require(mode in ("off", "monitor", "enforce") and slot in ("A", "B", "down"))
    if mode == "off":
        return
    try:
        event = json.loads(sys.stdin.buffer.read(262145))
    except ValueError:
        event = {}
    decision = dispatch(root, mode, root / (slot + ".sock"), event)
    if decision != "defer":
        print(json.dumps({"hookSpecificOutput": {"hookEventName": "PreToolUse",
                                                "permissionDecision": decision}}))


def synthetic_broker(listener, action):
    # Exercise the real socket framing locally without claiming plugin coverage.
    while True:
        try:
            conn, _ = listener.accept()
        except OSError:
            return
        with conn:
            msg = json.loads(conn.makefile("rb").readline(8192))
            event = msg["event"]
            key = event["tool_name"], event["tool_input"]["file_path"]
            verdict = {("Edit", WORKFLOW): action, ("Write", "review.txt"): "ask"}
            conn.sendall(json.dumps({"id": msg["id"], "decision": verdict.get(key, "defer")}).encode() + b"\n")


def rules(root, revision):
    # The trial root is restricted to a literal path before building conditions.
    conditions = [
        f'evt.type in (open,openat,openat2) and evt.is_open_read=true and fd.name="{root}/.aws/credentials"',
        f'evt.type in (open,openat,openat2) and evt.is_open_write=true and fd.name="{root}/etc/security.conf"',
        f'evt.type=connect and fd.type=unix and fd.name endswith "{root}/docker.sock"',
    ]
    runtime = [{"rule": marker, "desc": marker, "condition": condition, "output": marker,
                "priority": "CRITICAL" if index == 1 or (index == 0 and revision == "B") else "ERROR"}
               for index, (marker, condition) in enumerate(zip(MARKERS, conditions))]
    agent = []
    for tool, path, action in (("Edit", WORKFLOW, "deny" if revision == "A" else "ask"),
                               ("Write", "review.txt", "ask"), (None, None, "seen")):
        condition = f'tool.name={tool} and tool.file_path="{path}"' if tool else "correlation.id > 0"
        agent.append({"rule": "fixture-" + (tool or "seen"), "source": "coding_agent", "desc": "Fixture",
                      "condition": condition, "output": "fixture %correlation.id",
                      "priority": "NOTICE", "tags": ["coding_agent_" + action]})
    return runtime, agent


class RejectedSection(ValueError):
    """Only a section failure is valid evidence of compensation."""


class Pair:
    def __init__(self, root, revision, synthetic):
        self.root, self.revision, self.synthetic = root, revision, synthetic
        self.address = root / (revision + ".sock")
        self.events = []
        self.raw = 0
        self.workers = []
        self.stack = contextlib.ExitStack()

    def close(self):
        self.stack.close()

    def start(self, fail=False):
        require(not os.path.lexists(self.address))
        self.stack.callback(self.address.unlink, missing_ok=True)
        with socket.socket() as reserve:
            reserve.bind(("127.0.0.1", 0))
            self.port = reserve.getsockname()[1]
        runtime, agent = rules(self.root, self.revision)
        self.directory = Path(self.stack.enter_context(tempfile.TemporaryDirectory()))
        self.metrics = self.directory / "metrics"
        if not self.synthetic:
            self.launch("runtime", runtime, {
                "engine": {"kind": "modern_ebpf"},
                "metrics": {"enabled": True, "interval": "15s", "output_rule": False,
                            "output_file": str(self.metrics), "include_empty_values": True, "kernel_event_counters_enabled": True}})
        if fail:
            # Reject just the agent section after the runtime worker has staged.
            agent[0]["tags"] = ["invalid"]
        if any(rule["tags"][0] not in ("coding_agent_deny", "coding_agent_ask",
                                       "coding_agent_seen") for rule in agent):
            raise RejectedSection()
        if self.synthetic:
            listener = self.stack.enter_context(socket.socket(socket.AF_UNIX))
            listener.bind(str(self.address))
            listener.listen()
            action = agent[0]["tags"][0].removeprefix("coding_agent_")
            threading.Thread(target=synthetic_broker, args=(listener, action), daemon=True).start()
        else:
            plugin = {"name": "coding_agent", "library_path": os.environ["SHIFTBOX_PLUGIN"],
                      "init_config": {"mode": "guardrails",
                                      "socket_path": str(self.address), "http_port": self.port}}
            self.launch("agent", agent, {
                "engine": {"kind": "nodriver"}, "plugins": [plugin], "load_plugins": ["coding_agent"], "rule_matching": "all",
                "http_output": {"enabled": True, "url": f"http://127.0.0.1:{self.port}"}})
            # The metrics file is created before the driver finishes loading.
            self.wait(lambda: self.address.exists() and self.metrics.exists()
                      and '"scap.n_evts"' in self.metrics.read_text())

    def launch(self, name, ruleset, settings):
        rulefile = self.directory / (name + ".yaml")
        rulefile.write_text(json.dumps(ruleset))
        config = self.directory / (name + ".json")
        settings.update(rules_files=[str(rulefile)], json_output=True, buffered_outputs=False,
                        json_include_output_property=False, json_include_message_property=True,
                        stdout_output={"enabled": True}, syslog_output={"enabled": False},
                        webserver={"enabled": False}, log_syslog=False, log_stderr=False)
        config.write_text(json.dumps(settings))
        args = [os.environ["SHIFTBOX_FALCO"], "-c", str(config)]
        if name == "agent":
            args.extend(["--disable-source", "syscall"])
        proc = subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                stderr=subprocess.PIPE)
        self.workers.append(proc)
        readers = [threading.Thread(target=self.read, args=(stream, name), daemon=True)
                   for stream in (proc.stdout, proc.stderr)]
        for reader in readers:
            reader.start()

        def stop():
            proc.terminate()
            try:
                proc.wait(5)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
            for reader in readers:
                reader.join()
        self.stack.callback(stop)

    def read(self, stream, name):
        with stream:
            for line in stream:
                if SHUTDOWN.fullmatch(line.strip()):
                    continue
                try:
                    record = json.loads(line)
                    rule = record["rule"]
                    require(rule in (MARKERS if name == "runtime" else
                                     ("fixture-Edit", "fixture-Write", "fixture-seen")))
                    require("output" not in record)
                    fields = record.get("output_fields", {})
                    require(set(fields) <= {"evt.time", "correlation.id"})
                    require(all(type(value) is int for value in fields.values()))
                    if name == "runtime":
                        require(record["message"] == rule)
                    else:
                        require(re.fullmatch(r"fixture [0-9]+", record["message"]))
                    require(not any(value in line for value in
                                    (b"canary", b"tool_input", b"transcript", str(self.root).encode())))
                    if name == "runtime":
                        self.events.append((rule, record["priority"]))
                except (ValueError, KeyError, TypeError, AttributeError):
                    self.raw += 1

    def wait(self, ready):
        deadline = time.monotonic() + 60
        while not ready():
            require(time.monotonic() < deadline and all(p.poll() is None for p in self.workers))
            time.sleep(.05)

    def probe(self):
        for tool, path, expected in (("Edit", WORKFLOW, "deny" if self.revision == "A" else "ask"),
                                     ("Write", "review.txt", "ask"), ("Edit", "ordinary.txt", "defer")):
            event = {"tool_name": tool, "tool_input": {"file_path": path, "content": "canary"}}
            require(dispatch(self.root, "enforce", self.address, event) == expected)
            require(dispatch(self.root, "monitor", self.address, event) == "defer")
        if self.synthetic:
            return [r["rule"] for r in rules(self.root, self.revision)[0]]
        start = len(self.events)
        with (self.root / ".aws/credentials").open("rb") as f:
            f.read(1)
        with (self.root / "etc/security.conf").open("ab") as f:
            f.write(b"\n")
        address = self.root / "docker.sock"
        with socket.socket(socket.AF_UNIX) as listener, socket.socket(socket.AF_UNIX) as client:
            listener.bind(str(address))
            try:
                listener.listen()
                client.connect(str(address))
                listener.accept()[0].close()
            finally:
                address.unlink()
        self.wait(lambda: len(self.events) >= start + 3)
        observed = self.events[start:]
        require((MARKERS[0], "Critical" if self.revision == "B" else "Error") in observed)
        return [key for key, _ in observed]

    def drops(self):
        if self.synthetic:
            return 0
        samples = [json.loads(line) for line in self.metrics.read_text().splitlines()]
        values = [int(v) for sample in samples for k, v in sample["output_fields"].items()
                  if k.split(".")[-1] == "n_drops"]
        require(values)
        return max(values)


def run(root, command):
    synthetic = command == "self-test"
    selection = root / ".selection"
    require(not os.path.lexists(selection))
    if not synthetic:
        require(sys.platform == "linux" and root.name == "security-trial")
        require(re.fullmatch(r"/[a-zA-Z0-9_./-]+", str(root)))
        for name in (".aws/credentials", "etc/security.conf", WORKFLOW, "ordinary.txt"):
            target = root / name
            require(target.resolve() == target and target.is_file())
        require((root / ".aws/credentials").read_bytes() == b"fixture-credential-canary\n")

    def select(mode, slot):
        with tempfile.NamedTemporaryFile(dir=root, delete=False, mode="w") as f:
            f.write(f"{mode} {slot}\n")
        os.replace(f.name, selection)

    def current():
        return selection.read_text().split()[1]

    def stage(revision, fail=False):
        candidate = Pair(root, revision, synthetic)
        try:
            candidate.start(fail)
            matches = candidate.probe()
            require(sorted(matches) == sorted(MARKERS) and candidate.raw == 0)
            return candidate, matches
        except BaseException:
            candidate.close()
            raise

    def compensate(active):
        try:
            candidate, _ = stage("B", fail=True)
        except RejectedSection:
            require(current() == active.revision and not (root / "B.sock").exists())
            require(sorted(active.probe()) == sorted(MARKERS))
            return current()
        candidate.close()
        raise ValueError("invalid candidate accepted")

    with contextlib.ExitStack() as cleanup:
        cleanup.callback(selection.unlink, missing_ok=True)
        if command == "serve":
            select("off", "down")
            active = None
            mode = "off"
            for line in sys.stdin:
                op = line.strip()
                if op == "quit":
                    return
                if op == "off":
                    select("off", "down")
                    if active:
                        active.close()
                    active = None
                    mode = "off"
                elif op in ("monitor", "enforce"):
                    if not active:
                        active, _ = stage("A")
                        cleanup.callback(active.close)
                    mode = op
                    select(mode, active.revision)
                elif active and op == "fail":
                    compensate(active)
                elif active and op == "switch" and active.revision == "A":
                    candidate, _ = stage("B")
                    cleanup.callback(candidate.close)
                    require(active.port != candidate.port)
                    select(mode, "B")
                    active.close()
                    active = candidate
                elif active and op == "outage":
                    select(mode, "down")
                elif active and op == "restore":
                    require(sorted(active.probe()) == sorted(MARKERS))
                    select(mode, active.revision)
                else:
                    print("invalid transition", flush=True)
                    continue
                print(mode, current(), flush=True)
            return

        active, kernel = stage("A")
        cleanup.callback(active.close)
        select("monitor", "A")
        event = {"tool_name": "Edit", "tool_input": {"file_path": WORKFLOW}}
        monitor = dispatch(root, "monitor", root / "down.sock", event)
        failed = compensate(active)
        candidate, matches = stage("B")
        cleanup.callback(candidate.close)
        require(sorted(matches) == sorted(MARKERS) and active.port != candidate.port)
        staged = current()
        select("enforce", "B")
        require(sorted(candidate.probe()) == sorted(MARKERS))
        if not synthetic:
            # Wait for a fresh kernel sample covering the completed switch.
            before = candidate.metrics.stat().st_size
            candidate.wait(lambda: candidate.metrics.stat().st_size > before)
        drops = active.drops() + candidate.drops()
        final = current()
    usage = resource.getrusage(resource.RUSAGE_SELF if synthetic else resource.RUSAGE_CHILDREN)
    print(json.dumps(dict(kernel=kernel, monitor=monitor, staged=staged, failed=failed,
                          active=final, rss_kib=usage.ru_maxrss // (1024 if sys.platform == "darwin" else 1),
                          cpu_ms=int(1000 * (usage.ru_utime + usage.ru_stime)),
                          drops=drops, raw=active.raw + candidate.raw)))


if __name__ == "__main__":
    try:
        command, = sys.argv[1:]
        if command == "self-test":
            with tempfile.TemporaryDirectory(dir="/tmp") as directory:
                run(Path(directory).resolve(), command)
        else:
            root = Path(os.environ["SHIFTBOX_TRIAL"]).resolve(strict=True)
            if command == "hook":
                hook(root)
            elif command in ("qualify", "serve"):
                run(root, command)
            else:
                sys.exit(2)
    except Exception:
        # Never print a traceback containing input, worker output or local paths.
        sys.exit(1)
