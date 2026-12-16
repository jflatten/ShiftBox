"""Staffed Small trial only. Keep the Falco sockets and probes private to the host."""
import json
import os
from pathlib import Path
import socket
import sys
import threading

PUBLIC = Path("/run/shiftbox-trial")
FILES = {"workflow": ".github/workflows/demo.yml", "review": "review.txt",
         "ordinary": "ordinary.txt"}
OPS = {"off", "monitor", "enforce", "outage", "restore", "switch", "fail", "status", "probe"}


def marker(root, event):
    try:
        tool = event["tool_name"]
        path = Path(event["cwd"]) / event["tool_input"]["file_path"]
        if tool in ("Edit", "Write"):
            for label, name in FILES.items():
                if path.resolve() == root / name:
                    return tool + " " + label
    except (OSError, RuntimeError, KeyError, TypeError, ValueError):
        pass
    return "invalid"


def response(mode, verdict):
    if mode != "enforce" or verdict == "defer":
        return ""
    return json.dumps({"hookSpecificOutput": {"hookEventName": "PreToolUse",
                       "permissionDecision": "ask" if verdict == "ask" else "deny"}})


def evaluate(root, mode, slot, message, stats):
    if mode == "off":
        return "defer"
    import handoff

    verdict = "error"
    for label, name in FILES.items():
        for tool in ("Edit", "Write"):
            if message == tool + " " + label:
                event = {"tool_name": tool, "tool_input": {"file_path": name}}
                verdict = handoff.dispatch(root, "predict", root / (slot + ".sock"), event)
                break
        else:
            continue
        break
    else:
        message = "invalid"
    key = f"{mode} {slot} {message} {verdict}"
    stats[key] = stats.get(key, 0) + 1
    return verdict


class Trial:
    def __init__(self, root):
        self.root = root
        self.lock = threading.Lock()
        self.control = threading.Lock()
        self.active = None
        self.stats = {}
        self.select("off", "down")

    def select(self, mode, slot):
        tmp = PUBLIC / "next"
        tmp.write_text(mode)
        tmp.chmod(0o644)
        tmp.replace(PUBLIC / "mode")
        self.mode, self.slot = mode, slot

    def stage(self, revision, fail=False):
        import handoff as h

        pair = h.Pair(self.root, revision, False)
        try:
            pair.start(fail)
            h.require(sorted(pair.probe()) == sorted(h.MARKERS) and pair.raw == 0)
            return pair
        except BaseException:
            pair.close()
            raise

    def change(self, op):
        import handoff as h

        old = self.active
        if op == "status":
            pass
        elif op == "off":
            with self.lock:
                self.select("off", "down")
                self.active = None
            if old:
                old.close()
        elif op in ("monitor", "enforce"):
            pair = old or self.stage("A")
            with self.lock:
                self.active = pair
                self.select(op, pair.revision)
        elif old and op == "switch" and old.revision == "A":
            pair = self.stage("B")
            with self.lock:
                self.active = pair
                self.select(self.mode, "B")
            old.close()
        elif old and op == "outage":
            with self.lock:
                self.select(self.mode, "down")
        elif old and op in ("restore", "fail", "probe"):
            if op == "fail":
                h.require(old.revision == "A")
                try:
                    self.stage("B", True).close()
                except h.RejectedSection:
                    pass
                else:
                    raise ValueError()
            h.require(sorted(old.probe()) == sorted(h.MARKERS))
            if op == "restore":
                with self.lock:
                    self.select(self.mode, old.revision)
        else:
            raise ValueError()
        with self.lock:
            pair = self.active
            return json.dumps(dict(mode=self.mode, slot=self.slot, counts=self.stats,
                                   events=len(pair.events) if pair else 0,
                                   alive=bool(pair and all(p.poll() is None for p in pair.workers)),
                                   raw=pair.raw if pair else 0, drops=pair.drops() if pair else 0))

    def handle(self, conn):
        with conn:
            try:
                conn.settimeout(4)
                msg = conn.makefile("rb").readline(64).decode("ascii").strip()
                if msg in OPS:
                    with self.control:
                        result = self.change(msg)
                else:
                    with self.lock:
                        result = evaluate(self.root, self.mode, self.slot, msg, self.stats)
                conn.sendall(result.encode())
            except Exception:
                # Never log socket data or worker output.
                return


def serve():
    root = Path(os.environ["SHIFTBOX_TRIAL"])
    trial = Trial(root)
    address = PUBLIC / "trial.sock"
    address.unlink(missing_ok=True)
    with socket.socket(socket.AF_UNIX) as listener:
        listener.bind(str(address))
        address.chmod(0o666)
        listener.listen(8)
        from concurrent.futures import ThreadPoolExecutor
        with ThreadPoolExecutor(4) as pool:
            while True:
                conn, _ = listener.accept()
                pool.submit(trial.handle, conn)


def send(message, timeout):
    with socket.socket(socket.AF_UNIX) as client:
        client.settimeout(timeout)
        client.connect(str(PUBLIC / "trial.sock"))
        client.sendall(message.encode() + b"\n")
        return client.makefile("rb").read(8192).decode()


def hook(root):
    mode = (PUBLIC / "mode").read_text()
    if mode == "off":
        return
    try:
        msg = marker(root.resolve(strict=True), json.loads(sys.stdin.buffer.read(262145)))
        verdict = send(msg, 5)
    except Exception:
        verdict = "error"
    output = response(mode, verdict)
    if output:
        print(output)


if __name__ == "__main__":
    try:
        if sys.argv[1:] == ["serve"]:
            serve()
        elif sys.argv[1] == "hook":
            hook(Path(sys.argv[2]))
        elif sys.argv[1] in OPS:
            print(json.dumps(json.loads(send(sys.argv[1], 100))))
        else:
            sys.exit(2)
    except Exception:
        sys.exit(1)
