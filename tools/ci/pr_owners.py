"""Attach non-import dependencies to the packages and jobs that execute them."""

import json
from pathlib import PurePosixPath
import subprocess

from pr_changes import ROOT


def unique(items):
    if len(dict(items)) != len(items):
        raise ValueError("duplicate runtime owner or key")
    return dict(items)


def declarations():
    return json.loads((ROOT / "tools/ci/pr_owners.json").read_text(), object_pairs_hook=unique)


def bind(graph, entries, jobs, root=ROOT):
    by_dir = {d["dir"]: p for p, d in entries.items()}
    tracked = set(subprocess.check_output(["git", "ls-files", "-z"], cwd=root, text=True).split("\0"))
    edges = declarations()
    if not isinstance(edges, dict) or not edges:
        raise ValueError("empty runtime dependency manifest")
    for key, spec in edges.items():
        if key.startswith("job:"):
            if key[4:] not in jobs or key[4:] not in {"desktop-e2e", "headless", "bench_memory", "quick_panel_memory"}:
                raise ValueError(f"missing job {key}")
            owner = key
        else:
            if key not in by_dir or not list((root / key).glob("*_test.go")):
                raise ValueError(f"missing test owner {key}")
            owner = by_dir[key]
        if key == "engine" and isinstance(spec, dict) and "reviewed_readers" in spec:
            if not isinstance(spec["reviewed_readers"], str):
                raise ValueError("invalid Engine review")
            spec = {k: v for k, v in spec.items() if k != "reviewed_readers"}
        if not isinstance(spec, dict) or not spec or spec.keys() - {"inputs", "builds"}:
            raise ValueError(f"invalid runtime declaration for {key}")
        for kind, paths in spec.items():
            if not isinstance(paths, list) or not paths or len(paths) != len(set(paths)):
                raise ValueError(f"empty or duplicate {kind} for {key}")
            for path in paths:
                if not path or path.startswith("/") or ".." in PurePosixPath(path).parts:
                    raise ValueError(f"invalid path for {key}")
                if kind == "builds":
                    if path not in by_dir or entries[by_dir[path]]["Name"] != "main":
                        raise ValueError(f"{key}: missing executable {path}")
                    graph.tests[by_dir[path]].add(owner)
                else:
                    files = {f for f in tracked if f.startswith(path)} if path.endswith("/") else {path}
                    if not files or not files <= tracked or not all((root / f).is_file() for f in files):
                        raise ValueError(f"{key}: missing runtime input {path}")
                    for file in files:
                        graph.files[file][1].add(owner)
    return edges


def audit(inputs, edges, entries):
    """Check resolvable reads. Keep opaque consumers even on an unrelated diff."""
    import posixpath

    owners = {d["dir"]: p for p, d in entries.items()}
    opaque, errors = {}, []
    for item in sorted(inputs, key=lambda i: (i["Source"], i["Line"])):
        source, kind, raw = item["Source"], item["Kind"], item["Target"]
        location = f"{source}:{item['Line']}"
        directory = posixpath.dirname(source) or "."
        target = posixpath.normpath(posixpath.join(directory, raw))
        if kind == "builds" and raw.startswith("./") and not (ROOT / target).exists():
            target = raw[2:]
        if not raw or target.startswith(("/", "../")) or (kind == "builds" and not (ROOT / target).exists()):
            # Includes commands with an external working directory or a generated program.
            opaque.setdefault(owners[directory], []).append(location)
            continue
        if target.startswith(directory + "/"):
            # A nested Go package owns its files even when its parent reads them.
            enclosing = target
            while enclosing and enclosing not in owners:
                enclosing = posixpath.dirname(enclosing)
            if enclosing == directory:
                continue
        paths = edges.get(directory, {}).get(kind, [])
        if not any(target == p.rstrip("/") or (p.endswith("/") and target.startswith(p)) for p in paths):
            errors.append(f"{location} declare {kind} for {directory} in tools/ci/pr_owners.json ({target})")
    return opaque, errors
