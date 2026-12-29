"""Compile Linux race tests once. Replay the requested packages with fresh processes."""
import hashlib
import json
import os
import shlex
import subprocess
import sys
import threading
from collections import defaultdict
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from pr_inventory import target


def identity():
    return {"source": subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip(),
                "run": os.environ["GITHUB_RUN_ID"], "target": target()}


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def inventory(patterns):
    fields = "{{.ImportPath}}\t{{.Dir}}\t{{if or .TestGoFiles .XTestGoFiles}}test{{else}}empty{{end}}"
    listing = subprocess.check_output(["go", "list", "-race", "-mod=readonly", "-f", fields, *patterns], text=True)
    entries = {}
    for row in listing.splitlines():
        package, directory, kind = row.split("\t")
        entries[package] = (Path(directory).relative_to(Path.cwd()), kind)
    if not entries:
        raise ValueError("empty package list")
    return entries


def build(root, patterns):
    root.mkdir(parents=True)
    entries = inventory(patterns)
    # go test -c names executables after the last path component, including
    # packages with the same basename in different subtrees.
    groups = defaultdict(list)
    seen = defaultdict(int)
    binaries = {}
    for package, (_, kind) in entries.items():
        if kind == "test":
            name = package.rsplit("/", 1)[-1]
            group = str(seen[name])
            seen[name] += 1
            groups[group].append(package)
            binaries[package] = f"{group}/{name}.test"
    for group, packages in groups.items():
        out = root / group
        out.mkdir()
        subprocess.run(["go", "test", "-race", "-c", "-o", str(out) + os.sep, *packages], check=True)
    manifest = {p: [name, digest(root / name)] for p, name in binaries.items()}
    (root / "manifest.json").write_text(json.dumps(dict(identity(), binaries=manifest)))


def execute(root, args):
    wrapper = []
    if args[0] == "-exec":
        wrapper = shlex.split(args[1])
        args = args[2:]
    manifest = json.loads((root / "manifest.json").read_text())
    binaries = manifest.pop("binaries")
    if manifest != identity():
        raise ValueError("race build source, run or toolchain mismatch")
    entries = inventory(args)
    commands = []
    empty = []
    for package, (directory, kind) in entries.items():
        if kind == "empty":
            empty.append(package)
            continue
        name, sha = binaries[package]
        binary = (root / name).resolve()
        if not binary.is_relative_to(root) or digest(binary) != sha:
            raise ValueError(f"invalid race binary for {package}")
        binary.chmod(0o700)
        commands.append((directory, ["go", "tool", "test2json", "-t", "-p", package, *wrapper, str(binary),
                                     "-test.paniconexit0", "-test.v=test2json", "-test.timeout=15m", "-test.count=1"]))
    if empty:
        # Go owns [no test files] outcomes, including compilation and vet failures.
        commands.append((None, ["go", "test", "-race", "-count=1", "-json", *empty]))
    lock = threading.Lock()

    def run(item):
        cwd, cmd = item
        with subprocess.Popen(cmd, cwd=cwd, stdout=subprocess.PIPE) as process:
            for line in process.stdout:
                with lock:
                    sys.stdout.buffer.write(line)
            return process.wait()

    with ThreadPoolExecutor(max_workers=min(8, os.cpu_count() or 1)) as pool:
        statuses = list(pool.map(run, commands))
    return int(any(statuses))


if __name__ == "__main__":
    action, path, *args = sys.argv[1:]
    directory = Path(path).resolve()
    if action == "build":
        build(directory, args)
    elif action == "planned":
        from pr_evidence import identity as receipt_identity
        from pr_evidence import latest

        plans = [json.loads(p.read_text()) for p in Path(args[0]).rglob("pr-checks-plan.json")]
        plan = latest(plans, "plan", receipt_identity())
        packages = sorted(plan["expected"]["core"])
        if (not packages or plan["target"] != target()
                or not set(plan["expected"].get("compare", {})) <= set(packages)
                or any(p.startswith("-") or "..." in p or p not in plan["inventory"] for p in packages)):
            raise ValueError("invalid race build plan")
        build(directory, packages)
    elif action == "run":
        sys.exit(execute(directory, args))
    else:
        raise ValueError(action)
