#!/usr/bin/env python3
"""Collect merge-ordered PR checks evidence, review it and publish one triage report."""
import argparse
from datetime import datetime
from itertools import islice
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import urllib.request

REPO = "UniClipboard/UniClipboard"
LABEL = "ci:pr-checks"
# Last main merge before the automation was introduced (#3292).
START = ("2026-12-16T13:50:25Z", 3292)
SIZE = 10
HERE = Path(__file__).resolve().parents[1]


def api(path, method="GET", **payload):
    args = ["gh", "api", "--method", method, f"repos/{REPO}/{path}"]
    if payload:
        args.extend(["--input", "-"])
    return json.loads(subprocess.check_output(args, input=json.dumps(payload).encode() if payload else None))


def pages(path, field=None):
    sep = "&" if "?" in path else "?"
    for page in range(1, 10001):
        data = api(f"{path}{sep}per_page=100&page={page}")
        rows = data[field] if field else data
        yield from rows
        if len(rows) < 100:
            return
    raise RuntimeError("Incomplete GitHub pagination")


def cursor():
    for label in pages("labels"):
        if label["name"] == LABEL:
            match = re.fullmatch(r"PR checks audit through ([0-9T:Z-]+) #([0-9]+)", label["description"] or "")
            if not match:
                raise ValueError("Unexpected audit label description. Restore the last confirmed checkpoint.")
            datetime.strptime(match[1], "%Y-%m-%dT%H:%M:%SZ")
            return match[1], int(match[2])
    return None


def merged(after):
    # Updated order lets us stop only once all unseen merges must be older.
    found = {}
    for pr in pages("pulls?base=main&state=closed&sort=updated&direction=desc"):
        if after and pr["updated_at"] < after[0]:
            break
        if pr["merged_at"]:
            key = pr["merged_at"], pr["number"]
            if not after or key > after:
                found[key] = pr
        if not after and len(found) >= SIZE and pr["updated_at"] < sorted(found)[-SIZE][0]:
            break
    keys = sorted(found)
    return [found[k] for k in (keys[:SIZE] if after else keys[-SIZE:])]


def seconds(start, end):
    if not start or not end:
        return None
    return int((datetime.fromisoformat(end) - datetime.fromisoformat(start)).total_seconds())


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
    checkpoint = cursor() if pending else None
    prs = merged((checkpoint or START) if pending else None)
    if pending and len(prs) < SIZE:
        print(f"Waiting for a full batch ({len(prs)}/{SIZE})")
        return
    if not prs:
        raise RuntimeError("No merged PRs found")
    print("Collecting", [pr["number"] for pr in prs], flush=True)
    batch = dict(pending=pending, checkpoint=checkpoint, prs=[evidence(pr) for pr in prs])
    batch["open_reports"] = [(i["body"] or "")[:3000] for i in islice(reports("state=open"), 30)]
    batch["pending_fixes"] = [p["title"] for p in pages("pulls?base=main&state=open")
                              if re.search(r"\b(ci|workflow|checks|race|codeql)\b", p["title"], re.I)][:30]
    save(out / "batch.json", batch)
    # Archive run identities and timing evidence without patches or issue bodies.
    save(out / "checks.json", [{k: pr[k] for k in ("pr", "head", "merged", "runs")} for pr in batch["prs"]])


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
    observations, proposals, checks = [], [], []
    for item in result["findings"]:
        pr = prs[item["pr"]]
        run, = [r for r in pr["runs"] if (r["id"], r["attempt"]) == (item["run"], item["attempt"])]
        if not run["jobs"] and run["result"] == "failure" and item["job"] == "Workflow without jobs":
            observed = "failure, no job records"
        else:
            job, = [j for j in run["jobs"] if j["name"] == item["job"]]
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
        url = f'https://github.com/{REPO}/actions/runs/{run["id"]}/attempts/{run["attempt"]}'
        observations.append(f'- {item["kind"]} · #{pr["pr"]} (`{pr["head"][:12]}`) · '
                            f'[{item["job"]}]({url}) · {observed} — {item["evidence"]}')
        proposals.append("- " + item["change"])
        checks.append(item["verify"])
    if not checks:
        return None
    marker = f"<!-- pr-checks-audit:{batch_id(batch)} -->"
    jobs = ", ".join(dict.fromkeys(item["job"] for item in result["findings"]))
    return dict(type="enhancement", title=f'PR checks audit through #{batch["prs"][-1]["pr"]} — {jobs[:180]}',
                context=f"AI-generated CI triage. {marker}\n\nReviewed " + ", ".join(f"#{n}" for n in prs)
                        + "\n\n" + "\n".join(observations),
                expected="\n".join(proposals), acceptance=checks)


def publish(batch, report):
    checkpoint = cursor()
    if batch["pending"] and (list(checkpoint or ()) != (batch["checkpoint"] or []) or len(batch["prs"]) != SIZE):
        raise RuntimeError("Batch changed or incomplete. Collect again.")
    if report:
        # Preview via DevLoop, then submit once with triage labels only. The
        # default devloop label opts into dispatch and is inappropriate here.
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "draft.json"
            save(path, report)
            payload = json.loads(subprocess.check_output(["devloop", "create", str(path), "--dry-run"]))
        payload["labels"] = [LABEL, "status:triage", report["type"]]
        if not checkpoint:
            initialize()
        marker = f"<!-- pr-checks-audit:{batch_id(batch)} -->"
        since = batch["prs"][-1]["merged"]
        issue = next((i for i in reports(f"state=all&since={since}") if marker in (i["body"] or "")), None)
        if not issue:
            issue = api("issues", "POST", **payload)
        if not set(payload["labels"]).issubset({x["name"] for x in issue["labels"]}):
            raise RuntimeError(f'Check labels on issue #{issue["number"]}')
        print(issue["html_url"])
    if batch["pending"]:
        if not checkpoint and not report:
            initialize()
        last = batch["prs"][-1]
        updated = api(f"labels/{LABEL}", "PATCH", description=description(last["merged"], last["pr"]))
        if updated["description"] != description(last["merged"], last["pr"]):
            raise RuntimeError("Failed to confirm checkpoint")
        print(updated["description"])


def description(stamp, number):
    return f"PR checks audit through {stamp} #{number}"


def initialize():
    api("labels", "POST", name=LABEL, color="1D76DB", description=description(*START))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["collect", "review", "preview", "publish"])
    parser.add_argument("--pending", action="store_true", help="Oldest full automated batch")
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
    if args.action == "review":
        review(out, batch)
    report = draft(batch, json.loads((out / "review.json").read_text()))
    save(out / "draft.json", report)
    print("Review", batch_id(batch), "findings" if report else "clean")
    if args.action == "publish":
        publish(batch, report)


if __name__ == "__main__":
    main()
