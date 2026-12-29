#!/usr/bin/env python3
"""Account for selected tests using native Go and Desktop results."""

from collections import Counter, defaultdict, deque
import html
import json
import os
from pathlib import Path
import subprocess
import shlex
import sys
import time

from pr_changes import revision
from pr_comparison import attempts, check_audit, compare
from pr_inventory import target
from pr_owners import declarations


def save(path, value):
    path.parent.mkdir(exist_ok=True, parents=True)
    path.write_text(json.dumps(value, sort_keys=True, indent=2) + "\n")


def identity():
    return dict(candidate=revision("HEAD"), tree=revision("HEAD^{tree}"),
                run=os.getenv("GITHUB_RUN_ID", ""), attempt=os.getenv("GITHUB_RUN_ATTEMPT", ""))


def record_ui(shard, file, skip, run):
    directory = Path("app/desktop/internal/desktopui")
    # Ordinary panel tests still run in core. Only the main window has popup contracts.
    targets = [directory]
    if shard.startswith("design-") and shard != "design-popup":
        targets.append(directory / "panel")
    commands = []
    for cwd in targets:
        binary = Path(os.environ["RUNNER_TEMP"]) / (cwd.name + ".test")
        binary.chmod(0o700)
        package = subprocess.check_output(["go", "list", "-race", "."], cwd=cwd, text=True).strip()
        commands.append((cwd, ["go", "tool", "test2json", "-t", "-p", package, str(binary),
                               "-test.v=test2json", "-test.timeout=15m", "-test.count=1",
                               "-test.skip=" + skip, "-test.run=" + run]))
    return record_events(shard, file, commands)


def record_go(shard, file, *args):
    cmd = ["go", "test", "-race", "-count=1", "-timeout", "15m", "-json", *args]
    if root := os.getenv("UNIC_RACE_BUILD"):
        cmd = [sys.executable, "-B", str(Path(__file__).with_name("pr_test_build.py")), "run", root, *args]
    return record_events(shard, file, [(None, cmd)])


def record_events(shard, file, commands):
    toolchain = target()
    started = time.monotonic()
    packages, tests, details = {}, defaultdict(dict), Counter()
    durations, test_seconds, design_seconds = {}, defaultdict(dict), {}
    design_cases = None
    if shard == "design-interactions" or shard.startswith("design-contrast-"):
        import pr_design
        design_cases = set(pr_design.expected()[shard])
    tails = defaultdict(lambda: deque(maxlen=36))
    errors = []
    exit_code = 0
    for cwd, cmd in commands:
        with subprocess.Popen(cmd, cwd=cwd, stdout=subprocess.PIPE, text=True, errors="replace") as proc:
            for line in proc.stdout:
                event = json.loads(line)
                package, test = event.get("Package"), event.get("Test", "")
                action = event["Action"]
                if action in ("output", "build-output"):
                    tails[package].append(event["Output"])
                    if action == "build-output":
                        print(event["Output"], end="", file=sys.stderr)
                if action not in ("pass", "fail", "skip") or not package:
                    continue
                if "/" in test:
                    # Dynamic subtest names can contain private data. Keep only counts.
                    details[action] += 1
                    parts = test.split("/")
                    # Only DesignSpec registry identifiers are stable timing keys.
                    if design_cases is not None and parts[0] == "TestDesignSpecInteractions" and (
                            (len(parts) == 2 and parts[1] != "contrast") or (len(parts) == 4 and parts[1] == "contrast")):
                        if test not in design_cases or test in design_seconds or action != "pass":
                            errors.append("unexpected, repeated or unsuccessful interaction scenario")
                        else:
                            design_seconds[test] = event.get("Elapsed", 0)
                    if parts[0] == "TestDesignSpecLaws" and len(parts) == 6 and action == "pass":
                        if parts[2] in ("light", "dark"):
                            details[parts[2]] += 1
                    continue
                bucket, name = (tests[package], test) if test else (packages, package)
                if name in bucket:
                    errors.append(f"duplicate result {package} {name}")
                bucket[name] = action
                if test:
                    test_seconds[package][test] = event.get("Elapsed", 0)
                else:
                    durations[package] = event.get("Elapsed", 0)
                if action == "fail":
                    print(f"FAIL {package} {test}", file=sys.stderr)
                    print("".join(tails.pop(package, ())), file=sys.stderr)
                elif not test:
                    print(action, package, flush=True)
        exit_code = exit_code or proc.returncode
    save(Path(file), dict(identity(), shard=shard, target=toolchain, packages=packages, tests=tests,
                          test_seconds=test_seconds, design_seconds=design_seconds,
                          subtests=details, durations=durations, errors=errors, exit=exit_code,
                          seconds=round(time.monotonic() - started, 2)))
    return exit_code or int(bool(errors))


def record_smoke(shard, file, directory):
    manifest, = Path(directory).glob("*/manifest.json")
    data = json.loads(manifest.read_text())
    source = identity()
    cases = {name: d["status"] for name, d in data["cases"].items() if d["status"] != "NOT_RUN"}
    observed = {path.parent.name: json.loads(path.read_text())["status"]
                for path in manifest.parent.glob("cases/*/result.json")}
    valid = (data["source_head"] == source["candidate"] and not data["worktree_dirty"]
             and data["snapshot_unchanged"] and data["private_cleanup"] == "PASS"
             and data["status"] == "PASS" and data["suite"] == "smoke"
             and data["race_detector"] and data["shared_build"]
             and data["shard"] == shard.removeprefix("smoke-") + "/" + os.environ["DESKTOP_E2E_SMOKE_SHARDS"]
             and cases == observed)
    save(Path(file), dict(source, shard=shard, cases=cases, exit=int(not valid),
                          shared_build=data["shared_build"], build_ms=data["build_ms"], freeze_ms=data["freeze_ms"],
                          seconds=data["elapsed_ms"] / 1000))
    return int(not valid)


def check_shard(shard, expected, receipt):
    errors = list(receipt.get("errors", []))
    if receipt["exit"] != 0:
        errors.append(f"{shard} exited {receipt['exit']}")
    if shard.startswith("smoke-"):
        cases = receipt["cases"]
        if sorted(cases) != sorted(expected) or set(cases.values()) != {"PASS"}:
            errors.append(f"{shard} incomplete or failing Desktop cases")
        return errors
    if shard == "audit" and any(p.endswith("/engine") for p in expected):
        inputs = declarations().get("engine", {}).get("inputs", [])
        if not inputs or receipt.get("engine_reads") != dict(opened=sorted(inputs), missing=[], unexpected=0):
            errors.append("Missing or inconsistent Engine runtime input evidence")
    packages = receipt["packages"]
    if set(packages) != set(expected) or not receipt["tests"].keys() <= expected.keys():
        errors.append(f"{shard} package mismatch {sorted(packages.keys() ^ expected.keys())}")
    for package, wanted in expected.items():
        tests = receipt["tests"].get(package, {})
        if packages.get(package) not in (("pass",) if wanted else ("skip", "pass")):
            errors.append(f"{shard} incomplete package {package}")
        if sorted(tests) != sorted(wanted):
            errors.append(f"{shard} {package} tests differ {sorted(tests.keys() ^ set(wanted))}")
        if set(tests.values()) - {"pass", "skip"}:
            errors.append(f"{shard} {package} failed tests")
    if shard.startswith("design-laws-") and not receipt["subtests"].get(shard.split("-")[-1]):
        errors.append(f"{shard} missing theme results")
    return errors


def latest(rows, label, source):
    matching = [r for r in rows if all(r[k] == source[k] for k in ("run", "candidate", "tree"))
                and 0 < int(r["attempt"] or 1) <= int(source["attempt"] or 1)]
    if not matching:
        raise ValueError(f"missing or stale evidence for {label}")
    attempt = max(int(r["attempt"] or 1) for r in matching)
    current = [r for r in matching if int(r["attempt"] or 1) == attempt]
    if len(current) != 1:
        raise ValueError(f"duplicate evidence for {label}")
    return current[0]


def planned(shard, directory, destination, baseline=None):
    broad = Path(baseline).read_text().splitlines() if baseline else []
    try:
        plans = [json.loads(p.read_text()) for p in Path(directory).rglob("pr-checks-plan.json")]
        plan = latest(plans, "plan", identity())
        packages = sorted(plan["expected"][shard])
        if (not packages or plan["target"] != target() or any(
                name.startswith("-") or "..." in name or name not in plan["inventory"] for name in packages)):
            raise ValueError("unverified package selection or target")
        if baseline:
            candidate = plan["proposal"]
            if (sorted(broad) != plan["baseline"] or not set(packages) <= set(broad)
                    or packages != candidate["selected"] or
                    (packages != sorted(broad) and (candidate["level"] != "L0"
                     or plan["jobs"]["test_core"]["scope"] != "affected"
                     or candidate["excluded"] != sorted(set(broad) - set(packages))))):
                raise ValueError("package selection does not reconcile with the original scope")
    except (OSError, KeyError, ValueError, TypeError) as exc:
        if not broad:
            raise
        print(f"Invalid plan, retaining the original suite: {exc}", file=sys.stderr)
        record_go(shard, destination, *broad)
        return 1
    if any(p.endswith("/engine") for p in packages):
        wrapper = shlex.join([sys.executable, "-B", str(Path(__file__).with_name("pr_engine.py").resolve()), "-"])
        return record_go(shard, destination, "-exec", wrapper, *packages)
    return record_go(shard, destination, *packages)


def collect(directory, report):
    plans, receipts = [], defaultdict(list)
    for file in directory.rglob("*.json"):
        if file.name == "report.json":
            continue
        data = json.loads(file.read_text())
        if file.name == "pr-checks-plan.json":
            plans.append(data)
        else:
            receipts[data["shard"]].append(data)
    errors = report["errors"]
    plan = latest(plans, "plan", report)
    report["plan"] = plan
    errors.extend(plan.get("ownership_errors", []))
    statuses = json.loads(os.getenv("NEEDS_JSON", "{}"))
    report["jobs"] = {name: data["result"] for name, data in statuses.items()}
    if statuses:
        for name, job in plan["jobs"].items():
            if name == "report":
                continue
            wanted = "skipped" if job["scope"] == "off" else "success"
            actual = report["jobs"].get(name, "missing")
            if actual != wanted:
                errors.append(f"{name} expected {wanted}, observed {actual}")
    for shard, wanted in plan["expected"].items():
        try:
            result = latest(receipts[shard], shard, report)
            report["results"][shard] = result
            errors.extend(check_shard(shard, wanted, result))
            if shard in plan.get("design_cases", {}) and sorted(result.get("design_seconds", {})) != plan["design_cases"][shard]:
                errors.append(f"{shard} missing or unexpected DesignSpec scenarios")
            if not shard.startswith("smoke-") and result.get("target") != plan["target"]:
                errors.append(f"{shard} build target differs from detection")
        except ValueError as exc:
            errors.append(str(exc))
    builds = {r.get("shared_build") for k, r in report["results"].items() if k.startswith("smoke-")}
    if None in builds or len(builds) > 1:
        errors.append("smoke shards did not use the same verified build")
    for extra in receipts.keys() - plan["expected"].keys():
        errors.append(f"unexpected shard {extra}")
    compare(report)
    check_audit(report)
    attempts(report)
    report["previous_failures"] = [
        {"shard": shard, "attempt": r["attempt"], "exit": r["exit"]}
        for shard, rows in receipts.items() for r in rows if r["exit"] and r["attempt"] != report["attempt"]
    ]


def diff_summary(plan):
    rows = []
    for side, paths in plan.get("diff", {}).items():
        added = sum(r["added"] or 0 for r in paths.values())
        removed = sum(r["removed"] or 0 for r in paths.values())
        binary = sum(r["added"] is None for r in paths.values())
        rows.append(f"{side} {len(paths)} paths (+{added} −{removed}, {binary} binary)")
    return " · ".join(rows)


def render(data):
    plan, results = data.get("plan", {}), data["results"]
    status = "INCOMPLETE / FAILED" if data["errors"] else "PASS"
    lines = [f"## PR checks · {status}", "",
             f"Candidate `{data['candidate'][:12]}` · Run {data['run']} · Attempt {data['attempt']}",
             f"Changed paths {len(plan.get('paths', []))} · Inventory {len(plan.get('inventory', {}))} packages"
             f" · Earlier failed receipts {len(data.get('previous_failures', []))}", "",
             "| Shard | Planned | Passed | Skipped | Failed | Missing | Seconds | Attempt |",
             "|---|---:|---:|---:|---:|---:|---:|---:|"]
    if "proposal" in plan:
        proposal = plan["proposal"]
        lines[3:3] = [f"Effective race scope · {proposal['level']} · {len(proposal['selected'])} packages "
                      f"· {len(proposal['excluded'])} proposed exclusions · {proposal['reason']}"]
    if "audit" in data:
        audit = data["audit"]
        lines[3:3] = [f"Independent run · {audit['additional']} additional packages · "
                      f"{len(audit['outside_failures'])} possible omissions · {len(audit['changed'])} differences"]
    review = plan.get("engine_review")
    if review and not review["matches"]:
        lines[3:3] = ["Engine test sources or runtime declarations changed. Retain the original Engine coverage."]
    elif plan.get("proposal", {}).get("reviewed_engine"):
        lines[3:3] = ["Engine excluded for verified Desktop inputs. The reviewed test sources still match."]
    reads = results.get("audit", {}).get("engine_reads")
    if reads:
        lines[3:3] = [f"Engine runtime inputs · {len(reads['opened'])} groups opened · "
                      f"{len(reads['missing'])} missing · {reads['unexpected']} undeclared reads"]
    if "comparison" in data:
        pair = data["comparison"]
        lines[3:3] = [f"Paired run · {pair['retained']} packages · {pair['tests']} tests · "
                      f"{pair['excluded']} excluded · {len(pair['changed'])} differences · "
                      f"{len(pair['excluded_failures'])} excluded failures"]
    if "timing" in data:
        timing = data["timing"]
        lines[3:3] = [f"Completed jobs · elapsed {timing['elapsed']:.0f}s · runner sum {timing['runner']:.0f}s "
                      f"· queue sum {timing['queue']:.0f}s"]
    lines[3:3] = [f"Base `{plan.get('base','')[:12]}` · Head `{plan.get('head','')[:12]}` · "
                  f"Tree `{data['tree'][:12]}` · {len(plan.get('opaque', {}))} opaque consumers"]
    counts = Counter()
    missing_packages = 0
    exceptions = []
    for name, wanted in sorted(plan.get("expected", {}).items()):
        record = results.get(name, {})
        if name.startswith("smoke-"):
            n = len(wanted)
            actual = {case: s.lower() for case, s in record.get("cases", {}).items()}
            expected = set(wanted)
        else:
            n = sum(map(len, wanted.values()))
            expected = {f"{p} {t}" for p, tests in wanted.items() for t in tests}
            actual = {f"{p} {t}": s for p, tests in record.get("tests", {}).items() for t, s in tests.items()}
            missing_packages += len(wanted.keys() - record.get("packages", {}).keys())
        seen = Counter(actual.values())
        seen["missing"] = len(expected - actual.keys())
        for test in sorted(expected | actual.keys()):
            outcome = actual.get(test, "missing")
            if outcome != "pass" and (name not in ("compare", "audit") or outcome != "skip"):
                exceptions.append(f"{outcome}  {name}  {test}")
        if name not in ("compare", "audit"):
            counts.update(seen)
        lines.append(f"| {name} | {n} | {seen['pass']} | {seen['skip']} | {seen['fail']} | "
                     f"{seen['missing']} | {record.get('seconds', '—')} | {record.get('attempt', '—')} |")
    data["counts"] = {k: counts[k] for k in ("pass", "skip", "fail", "missing")}
    data["missing_packages"] = missing_packages
    lines[2:2] = [f"**{counts['pass']} passed · {counts['skip']} skipped · {counts['fail']} failed · "
                  f"{counts['missing']} missing** · {missing_packages} missing package results across all shards",
                  diff_summary(plan), ""]
    if exceptions:
        lines += ["", "<details><summary>Failed, missing and skipped tests</summary>", "<pre>"]
        lines.extend(html.escape(row[:300]) for row in sorted(exceptions)[:300])
        lines += ["</pre>", "</details>"]
    for name in ("core", "compare"):
        durations = results.get(name, {}).get("durations", {})
        if durations:
            top = sorted(durations, key=durations.get, reverse=True)[:3]
            lines += ["", f"Longest Go packages ({name}, excluding compilation)", "<pre>"]
            lines += [f"{html.escape(pkg)}  {durations[pkg]:.2f}s" for pkg in top]
            lines.append("</pre>")
    lines += ["", "Counts cover top-level Go tests per shard and Desktop cases. Comparison and audit rows are separate. Other jobs have job-level evidence.",
              "Device coverage and assertion adequacy require separate review.", "", "<pre>"]
    rows = data["errors"] + [f"{name}  {job['scope']}  {data.get('jobs', {}).get(name, '—')}  {job['reason']}"
                             for name, job in plan.get("jobs", {}).items()]
    lines.extend(html.escape(str(item)[:350]) for item in rows[:80])
    lines += ["</pre>", "", "<details><summary>Changed paths</summary>", "<pre>"]
    for path in plan.get("paths", [])[:100]:
        change = plan.get("diff", {}).get("preview", {}).get(path)
        label = "original only"
        if change:
            size = f"+{change['added']} -{change['removed']}" if change["added"] is not None else "binary"
            label = f"{change['status']} {size}"
        lines.append(f"{label:>18}  " + html.escape(json.dumps(path)[1:-1][:320]))
    if len(plan.get("paths", [])) > 100:
        lines.append("See report.json for all changed paths.")
    lines += ["</pre>", "</details>", ""]
    for key in ("proposal", "comparison"):
        scope = plan.get(key, {})
        if not scope.get("excluded"):
            continue
        lines += [f"<details><summary>{key.title()} · {len(scope['excluded'])} excluded packages</summary>",
                  "Outside the Go dependency closure, declared runtime inputs and unresolved consumers.", "<pre>"]
        lines += [html.escape(pkg) for pkg in scope["excluded"][:250]]
        lines += ["</pre>", "</details>", ""]
    return "\n".join(lines)


def report(directory, output):
    data = dict(identity(), errors=[], results={})
    try:
        collect(Path(directory), data)
    except (KeyError, ValueError, TypeError, OSError) as exc:
        data["errors"].append(f"Incomplete evidence: {exc}")
    summary = render(data)
    save(Path(output) / "report.json", data)
    (Path(output) / "summary.md").write_text(summary)
    if os.getenv("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as fh:
            fh.write(summary)
    print(summary)
    return int(bool(data["errors"]))


def main(command, *args):
    return {"planned": planned, "ui": record_ui, "go": record_go, "smoke": record_smoke, "report": report}[command](*args)


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:]))
