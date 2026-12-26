"""Run the required machine evidence for the 0078 formal suite."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

from pr_changes import formal_groups, formal_reason, git, read_event, revision

DOMAIN = "lan-invite"


def load(path):
    return json.loads(path.read_bytes())


def blocking(matrix):
    """Only native observations may remain pending in the machine job."""
    errors = list(matrix["gaps"] or [])
    for row in matrix["rows"]:
        pending = {f"{DOMAIN}/{name} NOT_RUN" for name in row["physical"]}
        errors.extend(row["id"] + " " + gap for gap in row["gaps"] or [] if gap not in pending)
    if not matrix["sources_match"] or not matrix["rows"]:
        errors.append("unverified source snapshot or empty matrix")
    return errors


def affected(base):
    if not base:
        return "full suite"
    try:
        start = revision(base + "^{commit}")
        paths = git("diff", "--no-renames", "--name-only", "-z", start, "--")
        paths += git("ls-files", "--others", "--exclude-standard", "-z")
    except subprocess.CalledProcessError:
        return "unreadable base or worktree"
    return formal_reason(os.fsdecode(paths).split("\0"))


def run(out):
    binary = out / ("formalcheck.exe" if os.name == "nt" else "formalcheck")
    subprocess.run(["go", "build", "-o", binary, "./tools/formalcheck"], check=True)

    def formal(*args, matrix=False):
        result = subprocess.run([binary, *args], stdout=subprocess.PIPE, encoding="utf-8")
        print(result.stdout, end="", flush=True)
        if not matrix or result.returncode != 1:
            result.check_returncode()
        return Path(result.stdout.splitlines()[0])

    sources = formal("matrix", DOMAIN, "--snapshot")
    root = formal("all", DOMAIN)
    report = load(root / "report.json")

    def reproduce(case):
        replay = formal("replay", root / case["path"])
        result, = load(replay / "report.json")["results"]
        if result["id"] != case["id"] or result.get("reproduced") is not True:
            raise ValueError("unreproduced " + case["id"])
        return {"id": case["id"], "report": str(replay)}

    traces = [case for case in report["results"] if case["status"] == "TRACE"]
    with (out / "replays.jsonl").open("w", encoding="utf-8") as log, ThreadPoolExecutor(2) as pool:
        for receipt in pool.map(reproduce, traces):
            print(json.dumps(receipt), file=log, flush=True)

    args = ["matrix", DOMAIN, "--sources", sources, "--tlc", root / "report.json"]
    catalog = json.loads(subprocess.check_output([sys.executable, "-B", "e2e/invitations.py"]))
    for suite in ("invite-protocol", "invite-engines"):
        cases = list(catalog[suite])
        if not cases:
            raise ValueError("missing selectors for " + suite)
        command = [sys.executable, "-B", "e2e/run.py", "run", suite, *cases]
        if suite == "invite-engines":
            if os.getenv("UNIC_LAN_E2E") != "1":
                print("NOT_RUN: invite-engines needs authorized LAN access (UNIC_LAN_E2E=1)")
                continue
            command.append("--lab-ready")
        subprocess.run(command, env=dict(os.environ, DEVLOOP_RESOURCE_OUT=str(out.resolve())), check=True)
        receipt, = out.glob(suite + "-*/result.json")
        args.extend(["--e2e", receipt])

    # Draft PR negative control. Keep the original report for comparison.
    valid = load(formal(*args, matrix=True) / "matrix.json")
    if blocking(valid):
        raise ValueError("positive control failed before stale evidence injection")
    stale = root / "stale.json"
    report["revision"] = revision("HEAD^1")
    stale.write_text(json.dumps(report), encoding="utf-8")
    args[args.index("--tlc") + 1] = stale
    final = formal(*args, matrix=True)
    matrix = load(final / "matrix.json")
    errors = blocking(matrix)
    summary = {"revision": matrix["revision"], "counts": matrix["counts"], "matrix": str(final),
               "tlc": str(root), "replayed": len(traces), "blocking": errors, "machine_pass": not errors,
               "complete": matrix["complete"]}
    (out / "gate.json").write_text(json.dumps(summary, indent=2), encoding="utf-8")
    print(json.dumps(summary))
    if errors:
        raise SystemExit(1)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", help="compare a local worktree against this revision")
    parser.add_argument("--plan-only", action="store_true")
    parser.add_argument("--event", action="store_true")
    args = parser.parse_args()
    if args.event:
        if not args.plan_only or args.base:
            parser.error("--event requires --plan-only without --base")
        pr = os.environ["GITHUB_EVENT_NAME"] == "pull_request"
        event = argparse.Namespace(paths=[], head=os.environ["GITHUB_SHA"], base=os.environ["BASE_SHA"],
                                   pr_head=os.getenv("PR_HEAD"), changed_files=os.getenv("CHANGED_FILES"),
                                   all=False, batch=False, pull_request=pr, merge_group=not pr, package_count=None)
        diff = read_event(event)
        reason = formal_reason(diff.paths, diff.fallback)
        plan = dict(candidate=diff.candidate, tree=diff.tree, base=diff.base, domain=DOMAIN,
                    selected=bool(reason), reason=reason,
                    groups=formal_groups(diff.paths, diff.fallback) if reason else "")
        folder = Path(".artifacts/formalcheck")
        folder.mkdir(parents=True, exist_ok=True)
        (folder / "plan.json").write_text(json.dumps(plan, indent=2), encoding="utf-8")
        print(json.dumps(plan))
        with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
            print("selected=" + str(bool(reason)).lower(), file=output)
        sys.exit(0)
    reason = affected(args.base)
    print(json.dumps({"domain": DOMAIN, "selected": bool(reason), "reason": reason}), flush=True)
    if not reason or args.plan_only:
        sys.exit(0)
    base = Path(".artifacts/formalcheck")
    base.mkdir(parents=True, exist_ok=True)
    dest = Path(tempfile.mkdtemp(prefix="gate-", dir=base))
    print(dest, flush=True)
    run(dest)
