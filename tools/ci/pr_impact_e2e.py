#!/usr/bin/env python3
"""Compare every Go input with the Go toolchain's compiled test dependency lists."""

import json
import subprocess

from pr_inventory import ROOT, packages


def main():
    from pr_impact import Graph

    entries = packages()
    graph = Graph(entries)
    # Test binaries include direct and transitive production, internal and external test imports.
    rows = subprocess.check_output([
        "go", "list", "-race", "-mod=readonly", "-test", "-deps", "-f",
        '{{if and (eq .Name "main") (not .ForTest)}}{{.ImportPath}} {{join .Deps " "}}{{end}}', "./...",
    ], text=True)
    binaries = {key.removesuffix(".test"): {s for s in deps if s in entries}
                for line in rows.splitlines() if line.strip() for key, *deps in [line.split()]
                if key.endswith(".test") and key.removesuffix(".test") in entries}
    if not binaries or set(binaries) != {p for p, d in entries.items()
                                        if d.get("TestGoFiles") or d.get("XTestGoFiles")}:
        raise AssertionError("test binary inventory differs from source discovery")
    counts = {}
    for path in sorted(graph.files):
        owners, test_owners = graph.files[path]
        actual = graph.affected([path])
        wanted = {pkg for pkg, deps in binaries.items() if pkg in owners | test_owners or deps & owners}
        if wanted != actual.keys() & binaries.keys():
            raise AssertionError((path, sorted(wanted ^ (actual.keys() & binaries.keys()))))
        counts[path] = len(wanted)
    for name in ("engine/options.go", "app/desktop/internal/i18n/locales.json",
                 "tools/uipreview/cmd/recorder/contract_test.go"):
        if not counts.get(name):
            raise AssertionError(f"missing representative source {name}")
    if counts["tools/uipreview/cmd/recorder/contract_test.go"] != 1:
        raise AssertionError("test-only edit propagated")
    commit = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    target = subprocess.check_output(["go", "env", "GOOS", "GOARCH"], text=True).split()
    path = ROOT / ".artifacts/0074" / commit / ("go-graph-" + "-".join(target) + ".json")
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(dict(commit=commit, packages=len(entries), binaries=len(binaries),
                                    sources=counts), indent=2))
    print(f"Compared {len(counts)} inputs against {len(binaries)} test binaries. Evidence in {path}")


if __name__ == "__main__":
    main()
