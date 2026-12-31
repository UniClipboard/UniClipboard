"""Publish a fixed-format summary from the default branch without executing PR code."""

import hashlib
import io
import json
import math
import os
import re
import subprocess
import zipfile
from pathlib import Path
from urllib.parse import urlencode

MARKER = "<!-- unicd-memory-gate -->"
MB = 1_000_000
SERVICE_BUDGET = 24 * MB


def api(path, *options):
    return subprocess.check_output(["gh", "api", f"repos/{os.environ['GITHUB_REPOSITORY']}/{path}", *options])


def read_report(archive, prefix, filename="report.json"):
    # The PR controls the archive. Never extract files or render its text.
    def read(name):
        if archive.namelist().count(prefix + name) != 1:
            raise ValueError("Missing or duplicate report entry")
        entry = archive.getinfo(prefix + name)
        if entry.file_size > 4_000_000:
            raise ValueError("Unexpected report size")
        return archive.read(entry)

    data = read(filename)
    digest = hashlib.sha256(data).hexdigest().encode()
    if digest + b"  " + filename.encode() not in read("SHA256SUMS").splitlines():
        raise ValueError("Invalid report checksum")
    return json.loads(data)


def service_summary(archive):
    audit, pair, hub = [read_report(archive, prefix) for prefix in ("", "paired/", "reconnect/")]
    for report in (audit, hub):
        if report["status"] != "pass" or report["budget_bytes"] != SERVICE_BUDGET:
            raise ValueError("Unexpected gate result")
    scenario, = pair["scenarios"]
    if (scenario["id"] != "unicd-image-paired" or scenario["status"] != "PASS"
            or pair["clipboard_integrity"]["unchanged"] is not True):
        raise ValueError("Invalid paired run")
    rows = [("Startup", audit["startup_max_bytes"]), ("After audit queries", audit["settled_max_bytes"])]
    phases = {p["phase"]: p for p in scenario["phases"]}
    if len(phases) != len(scenario["phases"]):
        raise ValueError("Duplicate memory window")
    active = []
    for phase, name in (("send", "Transfer"), ("settle_0_30", "Recovery (0-30 s)"),
                        ("connected_idle", "Connected idle"), ("settle_30_50", "After image transfer (30–50 s)")):
        for role in ("sender", "receiver"):
            stats = phases[phase]["by_role"]["unicd-" + role]["primary_memory_bytes"]
            count = stats["count"]
            if (type(count) is not int or count <= 0 or count != phases[phase]["sample_count"]
                    or phases[phase].get("missing_roles") or stats["min"] <= 0):
                raise ValueError("Incomplete paired samples")
            target = active if phase in ("send", "settle_0_30") else rows
            target.append((f"{name}, {role}", stats["max"]))
    if not all(type(n) is int and 0 < n < 80 * MB for _, n in active):
        raise ValueError("Missing or over-budget transfer footprint")
    windows = {w["phase"]: w for w in hub["windows"]}
    for phase, name, peers in (("offline", "1 of 8 online", 1), ("after_search", "After search", 1),
                               ("online", "8 of 8 online", 8)):
        if windows[phase]["connected"] != peers:
            raise ValueError("Unexpected peer count")
        rows.append((name, windows[phase]["footprint_bytes"]["max"]))
    if not all(type(n) is int and 0 < n < SERVICE_BUDGET for _, n in rows):
        raise ValueError("Missing or over-budget footprint")
    peak = max(n for _, n in rows)
    p95, recovery = hub["search_latency_us"]["p95"], hub["recovery_ms"]
    if not all(type(n) in (int, float) and math.isfinite(n) and n >= 0 for n in (p95, recovery)):
        raise ValueError("Invalid timing")
    return peak, "\n".join([
        "<details>",
        "<summary>Engine · 13/13 memory windows passed</summary>",
        "",
        "| Window | Peak footprint (MB) |", "| --- | ---: |",
        *(f"| {label} | {n / MB:.2f} |" for label, n in rows),
        "",
        "Transfer and early recovery (each below 80 MB)",
        "",
        "| Window | Peak footprint (MB) |", "| --- | ---: |",
        *(f"| {label} | {n / MB:.2f} |" for label, n in active),
        "",
        f"Search P95 {p95 / 1000:.2f} ms · Reconnect {recovery / 1000:.2f} s",
        "",
        "</details>",
    ])


def desktop_peak(archive, profile, budget):
    # Use the same validated window maximum as the fixed CLI gate.
    name, = (path for path in archive.namelist() if re.fullmatch(r"run-[0-9]+/candidate[.]json", path))
    report = read_report(archive, name.removesuffix("candidate.json"), "candidate.json")
    env = report["environment"]
    scenario, = report["scenarios"]
    if (report["schema_version"] != 1 or report["preset"] != "standard"
            or env["os"] != "darwin" or env["host_arch"] != "arm64"
            or scenario["status"] != "PASS"
            or (scenario["id"], scenario["track"], scenario["dataset"]) != profile):
        raise ValueError("Unexpected Desktop memory run")
    metric = scenario["metrics"]["idle_peak_bytes"]
    peak = metric["max"]
    if (metric["unit"] != "bytes" or metric["higher_better"] is not False
            or not all(type(n) is int and n == 1 for n in (scenario["rounds"], metric["rounds"], metric["n"]))
            or not all(type(n) is int and n == peak and 0 < n < budget
                       for n in (metric["min"], metric["median"], peak))):
        raise ValueError("Invalid or over-budget Desktop footprint")
    return peak


def memory_report(run_id, url):
    rows, details = [], ""
    measured = False
    for name, process, budget, profile in (
        ("unicd-memory-gate", "Engine (`unicd`)", SERVICE_BUDGET, None),
        ("desktop-helper-memory", "Helper", 15 * MB, ("desktop.helper-memory", "production", "empty")),
        ("desktop-idle-memory", "GUI", 100 * MB, ("desktop.idle-memory", "interactive", "standard")),
    ):
        artifacts = json.loads(api(f"actions/runs/{run_id}/artifacts?name={name}"))["artifacts"]
        if not artifacts:
            rows.append(f"| {process} | Not measured | {budget // MB} | — | — |")
            continue
        artifact, = artifacts
        if artifact["expired"] or artifact["size_in_bytes"] > 10_000_000:
            raise ValueError("Unavailable or oversized memory artifact")
        with zipfile.ZipFile(io.BytesIO(api(f"actions/artifacts/{artifact['id']}/zip"))) as archive:
            if profile is None:
                peak, details = service_summary(archive)
            else:
                peak = desktop_peak(archive, profile, budget)
        measured = True
        headroom = budget - peak
        # A passing peak must not round up to the limit or show zero headroom.
        precision = 6 if headroom < MB // 100 else 2
        rows.append(f"| {process} | {peak / MB:.{precision}f} | {budget // MB} | "
                    f"{headroom / MB:.{precision}f} | [Download]({url}/artifacts/{artifact['id']}) |")
    if not measured:
        return None
    table = "\n".join([
        "### Memory · macOS ARM64",
        "",
        "| Process | Peak (MB) | Limit (MB) | Headroom (MB) | Report |",
        "| --- | ---: | ---: | ---: | --- |",
        *rows,
        "",
        "Each peak must stay below its limit. 1 MB = 1,000,000 bytes.",
    ])
    return f"{table}\n\n{details}" if details else table


def read_test_report(run, fetch=api):
    """Read one bounded report for this attempt. All text in it remains untrusted."""
    name = f"pr-test-report-{run['run_attempt']}"
    artifacts = json.loads(fetch(f"actions/runs/{run['id']}/artifacts?name={name}"))["artifacts"]
    if not artifacts:
        return None
    artifact, = artifacts
    if artifact["expired"] or artifact["size_in_bytes"] > 2_000_000:
        raise ValueError("Test report unavailable")
    artifact_id = int(artifact["id"])
    payload = fetch(f"actions/artifacts/{artifact_id}/zip")
    if len(payload) > 2_000_000:
        raise ValueError("Test archive too large")
    with zipfile.ZipFile(io.BytesIO(payload)) as archive:
        entry, = [e for e in archive.infolist() if e.filename == "report.json"]
        if entry.file_size > 8_000_000 or entry.compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED):
            raise ValueError("Unexpected test report size or compression")
        data = json.loads(archive.read(entry))
    if (data["run"], data["attempt"]) != (str(run["id"]), str(run["run_attempt"])):
        raise ValueError("Test report identity mismatch")
    plan = data.get("plan", {})
    if plan and plan["head"] != run["head_sha"]:
        raise ValueError("Test report on a different head")
    counts = data["counts"]
    if any(type(counts[k]) is not int or not 0 <= counts[k] <= 10_000_000 for k in ("pass", "skip", "fail", "missing")):
        raise ValueError("Invalid test counts")
    return data, artifact_id


def test_summary(run, url):
    # Only interpolate bounded counts. The contributing workflow controls every byte in the zip.
    report = read_test_report(run)
    if not report:
        quick = json.loads(api(f"actions/runs/{run['id']}/artifacts?name=quick-checks-{run['run_attempt']}"))
        if quick["artifacts"]:
            return "Linux fast checks. Full test and memory evidence is collected every ten merged PRs."
        return "No test execution report for this attempt."
    data, artifact_id = report
    plan, counts = data.get("plan", {}), data["counts"]
    return (f"{len(plan.get('paths', []))} changed paths · Top-level Go tests and Desktop cases per shard · "
            f"{counts['pass']} passed · {counts['skip']} skipped · {counts['fail']} failed · "
            f"{counts['missing']} missing · {len(data['errors'])} evidence issues · "
            f"{len(data.get('previous_failures', []))} earlier failures "
            f"· [Report]({url}/artifacts/{artifact_id})")


def main():
    run = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text())["workflow_run"]
    run_id = run["id"]
    url = f"{os.environ['GITHUB_SERVER_URL']}/{os.environ['GITHUB_REPOSITORY']}/actions/runs/{run_id}"
    report = f"### PR checks · {run['conclusion']}\n\n" + test_summary(run, url)
    if run["conclusion"] == "success":
        memory = memory_report(run_id, url)
        if memory:
            report += "\n\n" + memory

    # Fork runs can have an empty pull_requests array.
    source = run["head_repository"]
    query = urlencode({"state": "open", "head": f"{source['owner']['login']}:{run['head_branch']}"})
    associated = {p["number"] for p in run["pull_requests"]}
    matches = [p["number"] for p in json.loads(api("pulls?" + query))
               if p["head"]["sha"] == run["head_sha"] and p["head"]["repo"]["id"] == source["id"]
               and (not associated or p["number"] in associated)]
    if len(matches) != 1:
        print("No unique open PR for the tested head.")
        return
    number = matches[0]
    path = f"issues/{number}/comments"
    pages = json.loads(api(path + "?per_page=100", "--paginate", "--slurp"))
    previous = next((c for page in pages for c in page
                     if c["user"]["login"] == "github-actions[bot]" and c["body"].startswith(MARKER)), None)
    version = (run["run_number"], run["run_attempt"])
    body = (f"{MARKER}\n<!-- run {version[0]}.{version[1]} -->\n{report}\n\n"
            f"Head `{run['head_sha'][:12]}` · [PR checks]({url}/attempts/{version[1]})")
    if previous:
        old = re.search(r"<!-- run (\d+)\.(\d+) -->", previous["body"])
        if old and tuple(map(int, old.groups())) >= version:
            return
        api(f"issues/comments/{previous['id']}", "-X", "PATCH", "-f", "body=" + body)
    else:
        api(path, "-X", "POST", "-f", "body=" + body)


if __name__ == "__main__":
    main()
