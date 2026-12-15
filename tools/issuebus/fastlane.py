"""Single-worker delivery using the existing App, gates and receipt store."""

import hashlib
import json
import re
from pathlib import Path
import subprocess
import sys
import tempfile
import time

from delivery import checks_with_requirements, validate_pr, async_review
from devloop import dispatch, events_for, gh, inspect, read_issue, missing_capabilities
from issuebus import evaluate_escalation, format_rfc3339, utc_now
from lifecycle import require
from metrics import budget
from receipts import git, publish


def scope(paths):
    result = evaluate_escalation(paths)
    require(
        paths
        and not result["escalate"]
        and all(
            p
            and not p.startswith(("/", ".github/", "release/", "engine/", "app/"))
            and ".." not in Path(p).parts
            for p in paths
        ),
        "scope needs standard review",
    )
    return sorted(set(paths))


def event(number, revision, action, **data):
    return dict(
        v=1,
        id=f"l1-{number}-{revision}-{action}",
        revision=revision,
        action=action,
        data=data,
    )


def send(repo, n, *items):
    payload = (
        items[0] if len(items) == 1 else dict(action="batch", requests=list(items))
    )
    result = dispatch(repo, n, payload)
    require(
        result["status"] == "confirmed", f"pending request for #{n}, inspect history"
    )
    return result


def wait_ci(repo, pr, head, base):
    # Bind the run to this PR rollup. Never follow the latest workflow on a branch.
    for _ in range(24):
        view = json.loads(
            gh(
                "pr",
                "view",
                str(pr),
                "--repo",
                repo,
                "--json",
                "headRefOid,baseRefOid,statusCheckRollup",
            )
        )
        require(
            view["headRefOid"] == head and view["baseRefOid"] == base,
            "candidate changed",
        )
        runs = {
            row["detailsUrl"].split("/runs/")[1].split("/")[0]
            for row in view["statusCheckRollup"]
            if row.get("workflowName") == "PR checks"
            and row.get("detailsUrl", "").startswith(
                f"https://github.com/{repo}/actions/runs/"
            )
        }
        if runs:
            break
        time.sleep(5)
    require(runs, "missing PR checks")
    run = max(runs, key=int)
    facts = json.loads(gh("api", f"repos/{repo}/actions/runs/{run}"))
    require(
        facts["head_sha"] == head
        and facts["path"] == ".github/workflows/pr-checks.yml"
        and facts["event"] == "pull_request"
        and any(
            link["number"] == pr
            and link["base"]["sha"] == base
            and link["head"]["sha"] == head
            for link in facts.get("pull_requests", [])
        ),
        "wrong CI run",
    )
    if facts["status"] != "completed":
        try:
            code = subprocess.run(
                [
                    "gh",
                    "run",
                    "watch",
                    run,
                    "--repo",
                    repo,
                    "--interval",
                    "10",
                    "--exit-status",
                ],
                stdout=subprocess.DEVNULL,
                timeout=3600,
            ).returncode
        except subprocess.TimeoutExpired:
            raise ValueError(f"inspect CI run {run} before retrying") from None
        require(code == 0, f"CI run {run} did not pass")
    else:
        require(facts["conclusion"] == "success", f"CI run {run} did not pass")
    return run


def language_policy(repo, candidate, checks):
    # GitHub reports a neutral aggregate if main scanned more languages.
    sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ci"))
    try:
        from pr_changes import CODEQL_LANGUAGES, codeql_languages
    finally:
        sys.path.pop(0)
    head = candidate["head"]
    paths = (
        git("diff", "--no-renames", "--name-only", "-z", candidate["base"], head)
        .strip("\0")
        .split("\0")
    )
    selected = set(codeql_languages(paths))
    omitted = set(CODEQL_LANGUAGES) - selected
    passed = {c.get("name") for c in checks if c.get("conclusion") == "SUCCESS"}
    require(
        selected
        and omitted
        and all(f"codeql / Analyze ({lang})" in passed for lang in selected),
        "incomplete language coverage",
    )
    runs = json.loads(
        gh(
            "api",
            f"repos/{repo}/commits/{head}/check-runs?check_name=CodeQL&filter=latest",
        )
    )
    require(runs["total_count"] == 1, "ambiguous CodeQL result")
    run = runs["check_runs"][0]
    output = run["output"]
    require(
        run["app"]["slug"] == "github-advanced-security"
        and run["head_sha"] == head
        and run["conclusion"] == "neutral"
        and output["title"] == f"{len(omitted)} configurations not found"
        and set(re.findall(r"/language:([^`]+)`", output["summary"])) == omitted,
        "unexpected CodeQL summary",
    )
    return dict(
        policy="Affected CodeQL languages",
        reason="Passed "
        + ", ".join(sorted(selected))
        + ". Outside scope: "
        + ", ".join(sorted(omitted)),
    )


def policies(repo, candidate):
    checks = checks_with_requirements(repo, candidate, gh)
    skips = {
        row["name"]: dict(
            policy="Conditional GitHub Actions jobs",
            reason="Job condition excluded this change or event",
        )
        for row in checks
        if row.get("conclusion") == "SKIPPED"
        and row.get("isRequired") is False
        and not async_review(row)
        and ((row.get("checkSuite") or {}).get("app") or {}).get("slug")
        == "github-actions"
    }
    if any(
        row.get("name") == "CodeQL"
        and row.get("isRequired") is False
        and row.get("conclusion") == "NEUTRAL"
        for row in checks
    ):
        skips["CodeQL"] = language_policy(repo, candidate, checks)
    return skips


def receipts(repo, n, c, test, run, failed=False):
    now = format_rfc3339(utc_now())
    with tempfile.TemporaryDirectory() as tmp:
        files = []
        for gate, harness in ((2, "local E2E"), (3, "PR checks"), (4, "delivery")):
            if failed and gate != 2:
                break
            row = dict(
                issue=n,
                gate=gate,
                head=c["head"],
                base=c["base"],
                pr=c["pr"],
                time=now,
                result="failed" if failed else "passed",
                environment=sys.platform if gate == 2 else "GitHub",
                harness=harness,
                execution=f"l1-{run}-{gate}",
                ci_run=run,
                test_sha256=hashlib.sha256(json.dumps(test).encode()).hexdigest(),
            )
            path = Path(tmp) / f"{gate}.json"
            path.write_text(json.dumps(row, sort_keys=True))
            files.append(path)
        return publish(repo, n, files)


def execute(repo, args):
    n = args.number
    require(n > 0, "invalid issue")
    issue = read_issue(repo, n)
    history = events_for(issue)
    usage = budget(issue["created_at"], end=issue.get("closed_at"))
    if args.stage == "start":
        paths = scope(args.paths)
        require(
            0 < len(args.plan.strip()) <= 500
            and not missing_capabilities(["git", "gh"]),
            "invalid plan or tools",
        )
        base = git("rev-parse", "HEAD")
        require(
            base == gh("api", f"repos/{repo}/commits/main", "--jq", ".sha").strip()
            and not git("status", "--porcelain"),
            "start on clean main revision",
        )
        require(len(history) <= 3, "inspect existing work")
        result = send(
            repo,
            n,
            event(
                n, 0, "create", required=["l1"], channels=[], capabilities=["git", "gh"]
            ),
            event(n, 1, "ready", plan=args.plan, paths=paths, base=base),
            event(n, 2, "claim", capabilities=["git", "gh"]),
        )
        return dict(
            number=n,
            revision=result["revision"],
            owner=result["owner"],
            base=base,
            paths=paths,
            plan=args.plan,
            budget=usage,
        )
    report = inspect(issue)
    state = report["state"]
    require(
        len(history) >= 3
        and history[0]["id"] == f"l1-{n}-0-create"
        and history[1]["action"] == "ready"
        and state["required"] == ["l1"],
        "not an L1 task",
    )
    require(
        not any(report["drift"].values())
        and not report["holds"]
        and not state["blockers"],
        "resolve holds or drift",
    )
    base = history[1]["data"]["base"]
    head = git("rev-parse", "HEAD")
    c = dict(pr=args.pr, base=base, head=head)
    if state["phase"] == "merged":
        require(state["prs"]["l1"]["pr"] == args.pr, "wrong PR")
        return dict(number=n, phase="merged", budget=usage)
    require(
        state["owner"] == gh("api", "user", "--jq", ".login").strip(), "wrong owner"
    )
    generation = state["generation"]
    rev = state["revision"]
    if state["phase"] == "in-progress":
        require(
            args.test and not git("status", "--porcelain"),
            "provide an E2E command on a clean checkout",
        )
        paths = scope(
            git("diff", "--no-renames", "--name-only", "-z", base, head)
            .strip("\0")
            .split("\0")
        )
        require(
            set(paths) <= set(history[1]["data"]["paths"])
            and git("merge-base", base, head) == base,
            "scope changed, reassess",
        )
        pr = validate_pr(repo, n, c, "check", {})
        require(
            not pr["isDraft"] and not pr["closingIssuesReferences"],
            "use a ready PR with Refs only",
        )
        if subprocess.run(args.test, stdout=sys.stderr).returncode:
            if "2" not in state["first_failure"]:
                (failed,) = receipts(
                    repo, n, c, args.test, f"local-{head[:12]}", failed=True
                )
                send(
                    repo,
                    n,
                    event(
                        n,
                        rev,
                        "evidence",
                        generation=generation,
                        gate=2,
                        evidence=failed,
                    ),
                )
            raise ValueError("local verification failed")
        require(
            git("rev-parse", "HEAD") == head and not git("status", "--porcelain"),
            "checkout changed",
        )
        run = wait_ci(repo, args.pr, head, base)
        c["skips"] = policies(repo, c)
        validate_pr(repo, n, c, "approve", {})
        g2, g3, g4 = receipts(repo, n, c, args.test, run)
        send(
            repo,
            n,
            event(
                n,
                rev,
                "check",
                generation=generation,
                pr=args.pr,
                head=head,
                base=base,
                outcome="l1",
                evidence=g2,
            ),
            event(n, rev + 1, "verify", generation=generation, evidence=g3),
            event(
                n,
                rev + 2,
                "approve",
                generation=generation,
                evidence=g4,
                skips=c["skips"],
            ),
        )
        state = inspect(read_issue(repo, n))["state"]
    require(
        state["phase"] == "verified"
        and all(state["candidate"][k] == c[k] for k in ("pr", "head", "base")),
        "inspect confirmed gate history",
    )
    if not args.merge:
        return dict(number=n, phase="verified", budget=usage)
    c = state["candidate"]

    def current():
        return json.loads(
            gh(
                "pr",
                "view",
                str(args.pr),
                "--repo",
                repo,
                "--json",
                "state,mergeCommit",
            )
        )

    if current()["state"] == "OPEN":
        fresh = inspect(read_issue(repo, n))
        require(
            fresh["state"] == state
            and not fresh["holds"]
            and not any(fresh["drift"].values()),
            "issue changed",
        )
        validate_pr(repo, n, c, "approve", {})
        gh(
            "pr",
            "merge",
            str(args.pr),
            "--repo",
            repo,
            "--squash",
            "--match-head-commit",
            head,
        )
    merged = current()
    require(merged["state"] == "MERGED", "integration pending")
    # PR closure starts conditional jobs after GitHub reports MERGED.
    # Wait for the repository lifecycle run and re-read the optional skips.
    for _ in range(30):
        checks = checks_with_requirements(repo, c, gh)
        if any(
            row.get("name") == "sync-on-pr-closed" and row.get("status") == "COMPLETED"
            for row in checks
        ):
            break
        time.sleep(5)
    extra = {k: v for k, v in policies(repo, c).items() if k not in c["skips"]}
    data = dict(commit=merged["mergeCommit"]["oid"], generation=generation, skips=extra)
    validate_pr(repo, n, c, "merge", data)
    result = send(repo, n, event(n, state["revision"], "merge", **data))
    return dict(result, budget=usage)
