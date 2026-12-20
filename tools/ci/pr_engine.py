"""Check the reviewed Engine test inputs and observe the real suite during a full audit."""

import hashlib
import json
import os
from pathlib import Path
import sys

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


if __name__ == "__main__":
    # go test -exec launches each binary from its package directory. Leave the
    # original argv and exit status intact for every other package.
    args = sys.argv[2:]
    if Path.cwd() == Path(__file__).resolve().parents[2] / "engine":
        args.append("-test.testlogfile=" + sys.argv[1])
    os.execv(args[0], args)
