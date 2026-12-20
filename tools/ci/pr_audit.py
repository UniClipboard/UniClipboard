#!/usr/bin/env python3
"""Independently enumerate and run the complete root race suite."""

import json
import os
from pathlib import Path
import shlex
import subprocess
import sys
from tempfile import TemporaryDirectory

from pr_engine import observe
from pr_owners import ROOT, declarations
from pr_evidence import check_shard, record_go, save
from pr_inventory import UI, discover, packages


def full(file):
    # Neither the PR path set nor the proposed list participates in this command.
    listed = subprocess.check_output(["go", "list", "-race", "-mod=readonly", "./..."], text=True).splitlines()
    ui, = [p for p in listed if p.endswith(UI)]
    eligible = [p for p in listed if p != ui]
    if not eligible or len(set(eligible)) != len(eligible):
        raise ValueError("empty or duplicate independent race inventory")
    with TemporaryDirectory() as tmp:
        log = Path(tmp) / "reads"
        wrapper = shlex.join([sys.executable, "-B", str(ROOT / "tools/ci/pr_engine.py"), str(log)])
        code = record_go("audit", file, "-exec", wrapper, *eligible)
        receipt = json.loads(file.read_text())
        if any(p.endswith("/engine") for p in eligible):
            try:
                receipt["engine_reads"] = observe(ROOT, log, declarations()["engine"]["inputs"])
            except (OSError, KeyError, ValueError, RuntimeError):
                receipt["errors"].append("missing or invalid Engine file-access evidence")
    inventory, _ = discover(packages())
    del inventory[ui]
    errors = check_shard("audit", inventory, receipt)
    if "engine_reads" in receipt:
        reads = receipt["engine_reads"]
        if reads["unexpected"] or reads["missing"]:
            errors.append("Engine repository reads differ from the declared runtime inputs")
    receipt["errors"] = errors
    save(file, receipt)
    counts = {s: sum(value == s for tests in receipt["tests"].values() for value in tests.values())
              for s in ("pass", "skip", "fail")}
    summary = (f"## Full Go race audit\n\nCandidate `{receipt['candidate']}` · {len(eligible)} packages · "
               f"{counts['pass']} passed · {counts['skip']} skipped · {counts['fail']} failed · "
               f"{len(errors)} evidence errors\n")
    if "engine_reads" in receipt:
        summary += (f"Engine input groups opened {len(reads['opened'])} · "
                    f"missing {len(reads['missing'])} · undeclared reads {reads['unexpected']}\n")
    print(summary)
    if os.getenv("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as output:
            output.write(summary)
    return code or int(bool(errors))


if __name__ == "__main__":
    sys.exit(full(Path(sys.argv[1])))
