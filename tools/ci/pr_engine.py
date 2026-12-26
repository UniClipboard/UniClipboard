"""Check the reviewed Engine test inputs and observe the real suite during a full audit."""

import hashlib
import json
import os
from pathlib import Path
import sys
import re
import shutil
import subprocess
from tempfile import TemporaryDirectory

UPSTREAM_CHANGED = "engine inputs changed since full audit"


def review(root, spec):
    # Include test helpers, alternate build tags and new files even if the
    # scanner cannot see their calls. Never turn a new digest into approval.
    sources = (root / "engine").glob("*_test.go")
    files = {p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in sources}
    inputs = {k: spec.get(k, []) for k in ("inputs", "builds")}
    payload = json.dumps([files, inputs], sort_keys=True, separators=(",", ":"))
    return hashlib.sha256(payload.encode()).hexdigest()


def observe(root, file, inputs):
    """Verify repository reads without publishing file names from the private test log."""
    opened = set()
    unexpected = 0
    cwd = root / "engine"
    with file.open(errors="surrogateescape") as stream:
        if stream.readline() != "# test log\n":
            raise ValueError("missing Go file log header")
        for line in stream:
            op, _, name = line.rstrip("\n").partition(" ")
            if op == "getenv":
                continue
            if op not in ("stat", "chdir", "open") or not name:
                raise ValueError("invalid Go file log")
            path = (cwd / name).resolve()
            if op == "chdir":
                cwd = path
            if not path.is_relative_to(root) or path in (root, root / "engine"):
                continue
            relative = path.relative_to(root).as_posix()
            owners = [p for p in inputs if relative == p.rstrip("/") or (p.endswith("/") and relative.startswith(p))]
            if not owners:
                unexpected += 1
            elif op == "open":
                opened.update(owners)
    return dict(opened=sorted(opened), missing=sorted(set(inputs) - opened), unexpected=unexpected)


WORKERS = 3


def observed_workers(root, file, inputs):
    if file.exists():
        return observe(root, file, inputs)
    # A missing worker log is an error even when another worker opened every input.
    reports = [observe(root, file.with_suffix(f".{i}"), inputs) for i in range(WORKERS)]
    opened = set().union(*(r["opened"] for r in reports))
    return dict(opened=sorted(opened), missing=sorted(set(inputs) - opened),
                unexpected=sum(r["unexpected"] for r in reports))


def partition(names):
    # The compiled binary owns membership. Timings affect placement only.
    weights = json.loads(Path(__file__).with_name("pr_engine_timings.json").read_text())["seconds"]
    groups = [[] for _ in range(WORKERS)]
    loads = [0.0] * WORKERS
    for name in sorted(names, key=lambda n: (-weights.get(n, 1), n)):
        index = min(range(WORKERS), key=loads.__getitem__)
        groups[index].append(name)
        loads[index] += weights.get(name, 1)
    return groups


def run_engine(args, log):
    names = subprocess.check_output([args[0], "-test.list=^(Test|Example|Fuzz)"], text=True).splitlines()
    if len(names) < WORKERS or os.getenv("GITHUB_EVENT_NAME") == "schedule":
        if log:
            args.append("-test.testlogfile=" + log)
        os.execv(args[0], args)
    if len(names) != len(set(names)) or not all(re.fullmatch(r"(Test|Example|Fuzz)\w*", n) for n in names):
        raise ValueError("invalid Engine binary test list")
    with TemporaryDirectory() as tmp:
        workers = []
        try:
            for i, group in enumerate(partition(names)):
                cmd = [*args, "-test.run=^(" + "|".join(group) + ")$"]
                if log:
                    cmd.append(f"-test.testlogfile={log}.{i}")
                path = Path(tmp) / str(i)
                with path.open("wb") as output:
                    workers.append((subprocess.Popen(cmd, stdout=output, stderr=subprocess.STDOUT), path))
            failed = False
            # Keep Go's test2json frames intact, including failures and child processes.
            for proc, path in workers:
                if proc.wait() != 0:
                    failed = True
                with path.open("rb") as stream:
                    shutil.copyfileobj(stream, sys.stdout.buffer)
            return int(failed)
        finally:
            for proc, _ in workers:
                if proc.poll() is None:
                    proc.kill()
                    proc.wait()


if __name__ == "__main__":
    args = sys.argv[2:]
    if Path.cwd() == Path(__file__).resolve().parents[2] / "engine":
        sys.exit(run_engine(args, None if sys.argv[1] == "-" else sys.argv[1]))
    os.execv(args[0], args)
