#!/usr/bin/env python3
"""Collect merge-ordered PR checks evidence, review it and publish one triage report."""
import argparse
from datetime import datetime, timedelta
from itertools import islice
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import urllib.request
import zipfile
import zlib

import ledger
from ledger import REPO

LABEL = "ci:pr-checks"
SIZE = 10
HERE = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(HERE.parents[2] / "tools/ci"))
from unicd_memory_report import read_test_report

REPORT = "Verify PR test evidence"
DOCS = "repository_docs / Repository docs lifecycle check"
MEMORY = "Bench memory (macOS ARM64)"


def fetch(path, method="GET", **payload):
    args = ["gh", "api", "--method", method, f"repos/{REPO}/{path}"]
    if payload:
        args.extend(["--input", "-"])
    return subprocess.check_output(args, input=json.dumps(payload).encode() if payload else None)


def api(path, method="GET", **payload):
    return json.loads(fetch(path, method, **payload))


def pages(path, field=None):
    sep = "&" if "?" in path else "?"
    for page in range(1, 10001):
        data = api(f"{path}{sep}per_page=100&page={page}")
        rows = data[field] if field else data
        yield from rows
        if len(rows) < 100:
            return
    raise RuntimeError("Incomplete GitHub pagination")


def merged(after, limit):
    # Updated order lets us stop only once all unseen merges must be older.
    found = {}
    for pr in pages("pulls?base=main&state=closed&sort=updated&direction=desc"):
        if pr["updated_at"] < after[0]:
            break
        if pr["merged_at"]:
            key = pr["merged_at"], pr["number"]
            if key > after:
                found[key] = pr
    return [found[k] for k in sorted(found)[:limit]]


def seconds(start, end):
    if not start or not end:
        return None
    return int((datetime.fromisoformat(end) - datetime.fromisoformat(start)).total_seconds())


def upstream_only(run, attempt, jobs):
    # Never copy error strings from the contributing workflow into the audit.
    try:
        report = read_test_report(dict(run, run_attempt=attempt), fetch)
        if not report:
            return []
        data, _ = report
        plan, errors = data["plan"], data["errors"]
        if (not isinstance(errors, list) or not 1 <= len(errors) <= 2
                or plan["head"] != run["head_sha"] or not 0 < int(plan["attempt"]) <= attempt
                or any(plan[k] != data[k] for k in ("run", "candidate", "tree"))
                or plan["expected"].keys() != data["results"].keys()
                or data["counts"]["fail"] or data["counts"]["missing"]
                or type(data["missing_packages"]) is not int or data["missing_packages"] != 0):
            return []
        matched = []
        for key, name, outcome, conclusion in (
            ("repository_docs", DOCS, "failure", "failure"),
            ("bench_memory", MEMORY, "abandoned", "cancelled"),
        ):
            records = [j for j in jobs if j["name"] == name]
            if len(records) != 1 or records[0]["result"] != conclusion:
                continue
            # GitHub reports an abandoned, never-assigned job as cancelled.
            if key == "bench_memory" and not records[0].get("unassigned"):
                continue
            scope = plan["jobs"][key]["scope"]
            if data["jobs"][key] == outcome and isinstance(scope, str) and scope not in ("off", ""):
                matched.append((key, outcome))
        expected = [f"{key} expected success, observed {outcome}" for key, outcome in matched]
        if sorted(errors) == sorted(expected):
            return [key for key, _ in matched]
    except (KeyError, TypeError, ValueError, AttributeError, OSError, RuntimeError, EOFError, OverflowError,
            subprocess.CalledProcessError, zipfile.BadZipFile, zlib.error):
        # Keep the original failure visible if this optional report is unusable.
        pass
    return []


def runs(pr):
    head = pr["head"]
    path = f'actions/workflows/pr-checks.yml/runs?event=pull_request&head_sha={head["sha"]}'
    for run in pages(path, "workflow_runs"):
        refs = run["pull_requests"]
        if refs and not any(ref["number"] == pr["number"] for ref in refs):
            continue
        if not refs and (run["head_branch"] != head["ref"] or
                         (run["head_repository"] or {}).get("id") != (head["repo"] or {}).get("id")):
            continue
        if not pr["created_at"] <= run["created_at"] <= pr["merged_at"]:
            continue
        if run["status"] != "completed":
            raise RuntimeError(f'PR checks still running for #{pr["number"]}')
        for attempt in range(1, run["run_attempt"] + 1):
            prefix = f'actions/runs/{run["id"]}/attempts/{attempt}'
            jobs = []
            for job in pages(prefix + "/jobs", "jobs"):
                if job["conclusion"] == "skipped":
                    continue
                jobs.append(dict(name=job["name"], result=job["conclusion"],
                                 start_s=seconds(run["created_at"], job["started_at"]),
                                 duration_s=seconds(job["started_at"], job["completed_at"]),
                                 failed_steps=[s["name"] for s in (job.get("steps") or []) if s["conclusion"] == "failure"]))
                if job.get("runner_id") == 0 and job.get("steps") == []:
                    jobs[-1]["unassigned"] = True
            reports = [j for j in jobs if j["name"] == REPORT]
            if (len(reports) == 1 and reports[0]["result"] == "failure" and run["head_sha"] == head["sha"]
                    and reports[0]["failed_steps"] == ["Check job outcomes, shards and tests"]):
                reports[0]["upstream_only"] = upstream_only(run, attempt, jobs)
            meta = run if attempt == run["run_attempt"] else api(prefix)
            yield dict(id=run["id"], attempt=attempt, result=meta["conclusion"], jobs=jobs)


def evidence(pr):
    number = pr["number"]
    files = list(pages(f"pulls/{number}/files"))
    # Bound input and distribute excerpts across files. Never execute PR content.
    files.sort(key=lambda f: (not f["filename"].startswith((".github/", "tools/ci/")),
                              f["filename"].endswith((".md", ".lock")), -f["changes"]))
    diff = []
    for f in files[:60]:
        item = dict(path=f["filename"], status=f["status"], changes=f["changes"])
        if "previous_filename" in f:
            item["from"] = f["previous_filename"]
        if len(diff) < 10 and "patch" in f:
            patch = f["patch"]
            item["excerpt"] = patch[:max(500, 5000 // min(10, len(files)))]
        diff.append(item)
    return dict(pr=number, head=pr["head"]["sha"], merged=pr["merged_at"],
                files_returned=len(files), diff=diff, runs=list(runs(pr)))


def save(path, data):
    path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n")


def collect(out, pending):
    tip, state = ledger.read()
    active = state["active"]
    if active and "review" in active:
        # Resume publication without collecting diffs or calling the model again.
        batch = dict(tip=tip, prs=active["checks"])
        save(out / "review.json", active["review"])
        print("Resuming reviewed batch", batch_id(batch))
    else:
        if active and datetime.fromisoformat(ledger.now()) < datetime.fromisoformat(active["claimed"]) + timedelta(minutes=30):
            print("Batch already claimed", active["numbers"])
            return
        # Early manual scans count toward the next group of ten.
        limit = SIZE - state["count"] % SIZE
        prs = merged(tuple(state["through"]), limit)
        if active:
            prs = prs[:len(active["numbers"])]
            if [p["number"] for p in prs] != active["numbers"]:
                raise RuntimeError("Claimed PRs changed. Inspect the ledger before retrying.")
        elif not prs or (pending and len(prs) < limit):
            print(f"Waiting for merges ({len(prs)}/{limit})")
            return
        numbers = [p["number"] for p in prs]
        state["active"] = dict(numbers=numbers, claimed=ledger.now(), source="automatic" if pending else "manual")
        tip = ledger.commit(tip, state, f"claim PR checks through #{numbers[-1]}")
        print("Collecting", numbers, flush=True)
        batch = dict(tip=tip, prs=[evidence(pr) for pr in prs])
        batch["open_reports"] = [(i["body"] or "")[:3000] for i in islice(reports("state=open"), 30)]
        batch["pending_fixes"] = [p["title"] for p in pages("pulls?base=main&state=open")
                                  if re.search(r"\b(ci|workflow|checks|race|codeql)\b", p["title"], re.I)][:30]
    save(out / "batch.json", batch)
    save(out / "checks.json", checks(batch))


def checks(batch):
    return [{k: pr[k] for k in ("pr", "head", "merged", "runs")} for pr in batch["prs"]]


def batch_id(batch):
    return hashlib.sha256(json.dumps([p["pr"] for p in batch["prs"]]).encode()).hexdigest()[:16]


def reports(query):
    for issue in pages(f"issues?{query}&labels={LABEL}"):
        if "pull_request" not in issue:
            yield issue


def review(out, batch):
    fields = {key: {"type": "integer"} for key in ("pr", "run", "attempt")}
    fields.update({key: {"type": "string"} for key in ("job", "evidence", "change", "verify")})
    fields["kind"] = {"type": "string", "enum": ["repair", "optimization"]}

    def obj(properties):
        return dict(type="object", properties=properties, required=list(properties), additionalProperties=False)

    schema = obj(dict(reviewed=dict(type="array", items={"type": "integer"}),
                      findings=dict(type="array", items=obj(fields))))
    context = dict(batch=batch, classifier=Path("tools/ci/pr_changes.py").read_text(),
                   workflow=Path(".github/workflows/pr-checks.yml").read_text(),
                   called={name: Path(f".github/workflows/{name}.yml").read_text()
                           for name in ("codeql", "desktop-designspec")})
    request = dict(model=os.getenv("CODEX_MODEL") or "gpt-6-luna", store=False,
                   instructions=(HERE / "review.md").read_text(), input=json.dumps(context, ensure_ascii=False),
                   text=dict(format=dict(type="json_schema", name="ci_audit", strict=True, schema=schema)))
    endpoint = os.getenv("CODEX_API_ENDPOINT") or "https://api.openai.com/v1/responses"
    if not endpoint.startswith("https://") or not os.getenv("CODEX_API_KEY"):
        raise RuntimeError("Configure CODEX_API_KEY and an HTTPS Responses endpoint")
    req = urllib.request.Request(endpoint, data=json.dumps(request).encode(), headers={
        "Authorization": "Bearer " + os.environ["CODEX_API_KEY"], "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=240) as response:
        result = json.load(response)
    if result["status"] != "completed":
        raise RuntimeError("Incomplete model review")
    texts = [c["text"] for m in result["output"] if m["type"] == "message"
             for c in m["content"] if c["type"] == "output_text"]
    text, = texts
    save(out / "review.json", json.loads(text))


def draft(batch, result):
    prs = {p["pr"]: p for p in batch["prs"]}
    if sorted(result["reviewed"]) != sorted(prs) or not isinstance(result["findings"], list) or len(result["findings"]) > 5:
        raise ValueError("Invalid review coverage or finding count")
    observations, proposals, checks, retained = [], [], [], []
    for item in result["findings"]:
        pr = prs[item["pr"]]
        run, = [r for r in pr["runs"] if (r["id"], r["attempt"]) == (item["run"], item["attempt"])]
        duplicate = False
        if not run["jobs"] and run["result"] == "failure" and item["job"] == "Workflow without jobs":
            observed = "failure, no job records"
        else:
            job, = [j for j in run["jobs"] if j["name"] == item["job"]]
            duplicate = job["name"] == REPORT and job.get("upstream_only")
            observed = job["result"]
            if job["duration_s"] is not None:
                observed += f', {job["duration_s"]}s'
        if item["kind"] not in ("repair", "optimization"):
            raise ValueError("Unknown finding kind")
        for key in ("job", "evidence", "change", "verify"):
            value = item[key]
            if not isinstance(value, str) or not value.strip() or len(value) > 500 or re.search(
                r"[\x00-\x1f@<>]|https?://|www\.|!\[|\]\(|#\d+", value, re.I
            ):
                raise ValueError("Invalid public report text")
        if item["kind"] == "repair" and duplicate:
            continue
        retained.append(item)
        url = f'https://github.com/{REPO}/actions/runs/{run["id"]}/attempts/{run["attempt"]}'
        observations.append(f'- {item["kind"]} · #{pr["pr"]} (`{pr["head"][:12]}`) · '
                            f'[{item["job"]}]({url}) · {observed} — {item["evidence"]}')
        proposals.append("- " + item["change"])
        checks.append(item["verify"])
    result["findings"] = retained
    if not checks:
        return None
    marker = f"<!-- pr-checks-audit:{batch_id(batch)} -->"
    jobs = ", ".join(dict.fromkeys(item["job"] for item in result["findings"]))
    return dict(type="enhancement", title=f'PR checks audit through #{batch["prs"][-1]["pr"]} — {jobs[:180]}',
                context=f"AI-generated CI triage. {marker}\n\nReviewed " + ", ".join(f"#{n}" for n in prs)
                        + "\n\n" + "\n".join(observations),
                expected="\n".join(proposals), acceptance=checks)


def record(out, batch, result):
    tip, state = ledger.read()
    active = state["active"]
    if tip != batch["tip"] or not active or active["numbers"] != [p["pr"] for p in batch["prs"]]:
        raise RuntimeError("Stale batch. Collect again.")
    if "review" not in active:
        active.update(review=result, reviewed_at=ledger.now(), checks=checks(batch))
        batch["tip"] = ledger.commit(tip, state, "save validated audit " + batch_id(batch))
        save(out / "batch.json", batch)
    elif active["review"] != result or active["checks"] != checks(batch):
        raise RuntimeError("Saved review differs. Collect again.")
    return state


def publish(batch, report, state, confirm_missing):
    active = state["active"]
    tip = batch["tip"]
    issue = None
    if report:
        marker = f"<!-- pr-checks-audit:{batch_id(batch)} -->"
        since = batch["prs"][-1]["merged"]
        issue = next((i for i in reports(f"state=all&since={since}") if marker in (i["body"] or "")), None)
        if not issue:
            if active.get("posting") and not confirm_missing:
                raise RuntimeError("Uncertain issue submission. Verify the batch marker before --confirm-missing.")
            # Use DevLoop for offline rendering. Do not opt into dispatch.
            with tempfile.TemporaryDirectory() as temp:
                path = Path(temp) / "draft.json"
                save(path, report)
                payload = json.loads(subprocess.check_output(["devloop", "create", str(path), "--dry-run"]))
            payload["labels"] = [LABEL, "status:triage", report["type"]]
            active["posting"] = ledger.now()
            tip = ledger.commit(tip, state, "reserve issue submission " + batch_id(batch))
            issue = api("issues", "POST", **payload)
        if not {LABEL, report["type"]}.issubset({x["name"] for x in issue["labels"]}):
            raise RuntimeError(f'Check labels on issue #{issue["number"]}')
        print(issue["html_url"])
    prs = active["checks"]
    for pr in prs:
        pr["runs"] = [{k: run[k] for k in ("id", "attempt", "result")} for run in pr["runs"]]
    receipt = dict(id=batch_id(batch), source=active["source"], reviewed_at=active["reviewed_at"],
                   prs=prs, findings=active["review"]["findings"], issue=issue and issue["html_url"])
    last = prs[-1]
    state.update(through=[last["merged"], last["pr"]], count=state["count"] + len(prs),
                 batches=state["batches"] + 1, active=None)
    ledger.commit(tip, state, f'complete PR checks through #{last["pr"]}', receipt)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["collect", "review", "preview", "record", "publish"])
    parser.add_argument("--confirm-missing", action="store_true", help="Retry a manually confirmed absent issue")
    parser.add_argument("--pending", action="store_true", help="Wait for the next ten-merge boundary")
    parser.add_argument("--out", type=Path, default=Path(".build/pr-audit"))
    args = parser.parse_args()
    out = args.out
    out.mkdir(parents=True, exist_ok=True)
    if args.action == "collect":
        for name in ("batch.json", "review.json", "draft.json", "checks.json"):
            (out / name).unlink(missing_ok=True)
        collect(out, args.pending)
        return
    batch = json.loads((out / "batch.json").read_text())
    if args.action == "review" and not (out / "review.json").exists():
        review(out, batch)
    result = json.loads((out / "review.json").read_text())
    report = draft(batch, result)
    save(out / "draft.json", report)
    print("Review", batch_id(batch), "findings" if report else "clean")
    if args.action in ("record", "publish"):
        state = record(out, batch, result)
        if args.action == "publish":
            publish(batch, report, state, args.confirm_missing)


if __name__ == "__main__":
    main()
