"""Temporary paired plans for selector rollout. Only the comparison matrix uses these."""
import argparse
from copy import deepcopy
import json
from pathlib import Path
import sys

from pr_changes import Diff, git, plan_checks, read_diff, revision
import pr_inventory
import pr_impact

# Use exact historical file metadata. Later changes to build constraints must not
# become part of an earlier diff. Discover and run both lists on the CI merge tree.
SAMPLES = {
    "3337": "c4a46a9ae91c78854c78cfd18f116910a96061dd",
    "3321": "52abbd556f96e76858577e3e41dd19609212bcd6",
    "3299": "b4ced3ea1466aea3897c290fad332625dd9ce2b9",
    "3276": "e142331b443bdf08df2b23d562bbb1d7e435d31c",
}


def diff_for(sha):
    base = revision(sha + "^1")
    head = revision("HEAD")
    structural, stats = set(), {}
    paths = read_diff(base, sha, structural, stats)
    count = git("diff", "--find-renames", "--name-only", "-z", base, sha).count(b"\0")
    return Diff(sorted(paths), base=base, head=sha, candidate=head, tree=revision("HEAD^{tree}"),
                merge_base=base, original=len(paths), preview=len(paths), files=count,
                structural=sorted(structural), stats=dict(original=stats, preview=stats),
                desktop_only=all(p.startswith("app/desktop/") or paths[p] for p in paths))


def replay(diff, trial, verified):
    args = argparse.Namespace(pull_request=True, merge_group=False, preflight=False, all=False, plan=None,
                              changed_files=str(diff.files))
    plan = plan_checks(args, diff)
    # The real plan already exists. Only simulate audit history in this isolated
    # process, and also prove a missing history cannot activate a smaller list.
    pr_impact.validation = pr_inventory.validation = lambda *args: "verified" if verified else "missing"
    pr_inventory.inventory(plan, args, diff, "", trial=trial)
    if plan["ownership_errors"]:
        raise ValueError(plan["ownership_errors"])
    return plan


def run(file):
    plan = json.loads(file.read_text())
    if plan["jobs"]["compare"]["scope"] != "run" or plan["proposal"]["level"] != "L3":
        raise ValueError("a rollout requires the broad and independent jobs")
    expected = plan["expected"]
    plan["trials"] = {}
    for label, sha in SAMPLES.items():
        diff = diff_for(sha)
        old = replay(diff, False, True)
        new = replay(diff, True, True)
        guarded = replay(diff, True, False)
        before = old["expected"]["core"]
        engine, = [p for p in before if p.endswith("/engine")]
        retained = label in ("3321", "3299")
        after = new["expected"]["core"]
        if (guarded["expected"]["core"] != expected["core"] or new["tree"] != plan["tree"]
                or after.keys() != before.keys() - (set() if retained else {engine})
                or not new["engine_review"]["matches"]):
            raise ValueError((label, "invalid scope or fallback", new["proposal"]["reason"]))
        for key, omit in (("jobs", "test_core"), ("outputs", "desktop_race_only"), ("expected", "core")):
            left, right = (deepcopy(data[key]) for data in (old, new))
            left.pop(omit)
            right.pop(omit)
            if left != right:
                raise ValueError((label, "changed separate suites", key))
        source = next((name for name, tests in expected.items() if tests == before), "trial-old-" + label)
        expected[source] = before
        shard = "trial-" + label
        expected[shard] = new["expected"]["core"]
        plan["trials"][shard] = dict(source=source, revision=sha, paths=diff.paths, reason=new["proposal"]["reason"],
                                     extra_cases=new["outputs"]["desktop_e2e_extra_cases"])
        print(label, source, len(before), "->", len(expected[shard]), new["proposal"]["reason"])
    extra = {case["extra_cases"] for case in plan["trials"].values() if case["extra_cases"]}
    if not any(p.endswith("/engine/internal/delivery") and "TestAuditTransportPathRecording" in names
               for p, names in expected["trial-3299"].items()):
        raise ValueError("lost delivery consumer")
    if not {"quick-panel"} <= extra:
        raise ValueError("lost changed Desktop cases")
    if not extra <= set(expected["smoke-1"] + expected["smoke-2"]):
        raise ValueError("missing actual smoke dispatch")
    file.write_text(json.dumps(plan, indent=2))


if __name__ == "__main__":
    run(Path(sys.argv[1]))
