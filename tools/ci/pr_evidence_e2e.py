#!/usr/bin/env python3
"""Run real race tests and exercise the report boundary with damaged receipts."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]


def main():
    env = dict(os.environ, GITHUB_RUN_ID="42", GITHUB_RUN_ATTEMPT="1", GITHUB_STEP_SUMMARY="",
               GITHUB_SHA="", PYTHONDONTWRITEBYTECODE="1")
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        output = root / "report"
        plan = root / "pr-checks-plan.json"

        def run(*args, accept=True):
            result = subprocess.run([sys.executable, "-B", "tools/ci/pr_evidence.py", *args],
                                    cwd=ROOT, env=env, capture_output=True, text=True, timeout=300)
            if (result.returncode == 0) != accept:
                raise AssertionError((args, result.stderr[-1000:], result.stdout[-600:]))
            if args[0] == "report":
                data = json.loads((output / "report.json").read_text())
                assert bool(data["errors"]) != accept
                return data

        subprocess.run([sys.executable, "-B", "tools/ci/pr_changes.py", "--all", "--discover", "--plan", plan],
                       cwd=ROOT, env=env, check=True, stdout=subprocess.DEVNULL)
        data = json.loads(plan.read_text())
        popup = "TestDesignSpecPopupStability"
        assert [shard for shard, packages in data["expected"].items()
                if shard.startswith("design-") and any(popup in tests for tests in packages.values())] == ["design-popup"]
        assert len(data["expected"]["smoke-1"]) + len(data["expected"]["smoke-2"]) >= 11
        packages = ["plugin/settings", "tools/uipreview/cmd/recorder"]
        tests = {p: names for p, names in data["expected"]["core"].items()
                 if p.split("/", 3)[-1] in packages}
        assert len(tests) == 2 and all(tests.values())
        data["expected"] = {"core": tests}
        plan.write_text(json.dumps(data))
        target = root / "core.json"
        run("go", "core", target, *tests)
        good = run("report", root, output)
        assert good["counts"]["missing"] == 0
        assert "0 missing" in (output / "summary.md").read_text()
        # A complete shard cannot compensate for another required job.
        data["jobs"]["repository_docs"]["scope"] = "run"
        plan.write_text(json.dumps(data))
        needs = {key: {"result": "skipped" if job["scope"] == "off" else "success"}
                 for key, job in data["jobs"].items() if key != "report"}
        for job, outcome in (("repository_docs", "failure"), ("bench_memory", "abandoned")):
            assert needs[job]["result"] == "success"
            env["NEEDS_JSON"] = json.dumps({**needs, job: {"result": outcome}})
            failed = run("report", root, output, accept=False)
            assert failed["errors"] == [f"{job} expected success, observed {outcome}"]
            assert failed["counts"] == good["counts"] and failed["missing_packages"] == 0
        env["NEEDS_JSON"] = json.dumps(needs)
        assert not run("report", root, output)["errors"]
        # The Actions API includes skipped jobs that GitHub omits from `needs`.
        skipped = "lint_runner"
        omitted = dict(needs)
        del omitted[skipped]
        env["NEEDS_JSON"] = json.dumps(omitted)
        missing = run("report", root, output, accept=False)
        assert missing["errors"] == [f"{skipped} expected skipped, observed missing"]
        skipped_jobs = root / "skipped-jobs.raw"
        env["JOBS_JSON"] = str(skipped_jobs)
        times = dict(created_at="2026-12-20T01:00:01Z", started_at="2026-12-20T01:00:05Z",
                     completed_at="2026-12-20T01:00:15Z", run_attempt=1)
        completed = [dict(times, name=name, conclusion="success")
                     for name in ("Detect affected checks", "Go race tests")]
        skipped_row = dict(times, name=skipped, conclusion="skipped")
        skipped_jobs.write_text(json.dumps(completed + [skipped_row]))
        recovered = run("report", root, output)
        assert recovered["jobs"][skipped] == "skipped"
        skipped_evidence = {"job": skipped, "omitted_needs_error": missing["errors"],
                            "recovered_job": recovered["jobs"][skipped], "rejected": {}}
        for value in ("failure", "success"):
            skipped_jobs.write_text(json.dumps(completed + [dict(skipped_row, conclusion=value)]))
            errors = run("report", root, output, accept=False)["errors"]
            assert errors == [
                f"{skipped} expected skipped, observed missing"]
            skipped_evidence["rejected"][value] = errors
        skipped_jobs.write_text(json.dumps(completed + [dict(skipped_row, run_attempt=2)]))
        errors = run("report", root, output, accept=False)["errors"]
        assert errors == [
            f"{skipped} expected skipped, observed missing"]
        skipped_evidence["rejected"]["wrong_attempt"] = errors
        del env["JOBS_JSON"]
        del env["NEEDS_JSON"]
        # A partial rerun can only carry a receipt from the most recent completed dependency.
        jobs = root / "job-attempts.raw"
        env.update(JOBS_JSON=str(jobs), GITHUB_RUN_ATTEMPT="2")
        info = dict(created_at="2026-12-20T01:00:01Z", started_at="2026-12-20T01:00:05Z",
                    completed_at="2026-12-20T01:00:15Z", conclusion="success", run_attempt=1)
        rows = [dict(info, name="Detect affected checks"), dict(info, name="Go race tests"),
                dict(info, name="Lint", run_attempt=2)]
        jobs.write_text(json.dumps(rows))
        assert run("report", root, output)["timing"] == {"elapsed": 14, "runner": 10, "queue": 4}
        # GitHub lists reused jobs again with a fresh creation time but their original execution window.
        reused = [dict(row, run_attempt=2, created_at="2026-12-20T02:00:00Z") for row in rows[:2]]
        jobs.write_text(json.dumps(reused + rows))
        carried = run("report", root, output)
        assert carried["timing"] == {"elapsed": 14, "runner": 10, "queue": 4}
        assert carried["results"]["core"]["attempt"] == "1"
        for change in ({"started_at": "2026-12-20T01:00:06Z"}, {"conclusion": "cancelled"}):
            jobs.write_text(json.dumps(rows + [dict(reused[1], **change)]))
            assert run("report", root, output, accept=False)["errors"] == [
                "core: receipt does not match last successful job attempt"]
        rows.append(dict(info, name="Go race tests", run_attempt=2))
        jobs.write_text(json.dumps(rows))
        assert "last successful job attempt" in str(run("report", root, output, accept=False)["errors"])
        rows[-1]["conclusion"] = "cancelled"
        jobs.write_text(json.dumps(rows))
        run("report", root, output, accept=False)
        del env["JOBS_JSON"]
        env["GITHUB_RUN_ATTEMPT"] = "1"
        # Replay the workflow's original list guard with two real packages.
        scope = root / "packages.txt"
        scope.write_text("\n".join(sorted(tests)) + "\n")
        first, second = sorted(tests)
        data["baseline"] = sorted(tests)
        data["proposal"].update(level="L0", selected=[first], excluded=[second])
        data["jobs"]["test_core"]["scope"] = "affected"
        data["expected"]["core"] = {first: tests[first]}
        plan.write_text(json.dumps(data))
        run("planned", "core", root, target, scope)
        assert set(run("report", root, output)["results"]["core"]["packages"]) == {first}
        data["proposal"]["selected"] = []
        plan.write_text(json.dumps(data))
        run("planned", "core", root, target, scope, accept=False)
        assert set(json.loads(target.read_text())["packages"]) == tests.keys()
        data["expected"]["core"] = tests
        data["ownership_errors"] = ["undeclared process"]
        plan.write_text(json.dumps(data))
        assert "undeclared process" in run("report", root, output, accept=False)["errors"]
        data["ownership_errors"] = []
        plan.write_text(json.dumps(data))
        first, second = tests
        data["comparison"] = {"selected": [first], "excluded": [second]}
        data["expected"]["compare"] = {first: tests[first]}
        plan.write_text(json.dumps(data))
        sample = root / "paired.json"
        run("planned", "compare", root, sample)
        pair = run("report", root, output)
        assert pair["counts"] == good["counts"] and not pair["comparison"]["changed"]
        mismatch = json.loads(sample.read_text())
        mismatch["tests"][first][tests[first][0]] = "skip"
        sample.write_text(json.dumps(mismatch))
        assert first in run("report", root, output, accept=False)["comparison"]["changed"]
        sample.unlink()
        del data["comparison"], data["expected"]["compare"]
        plan.write_text(json.dumps(data))
        original = json.loads(target.read_text())
        checks = ["docs-failure", "memory-abandoned", "mismatched-window", "cancelled-copy",
                  "corrupt-selection", "undeclared-process",
                  "paired-outcome", "rerun-no-receipt", "rerun-cancelled"]
        for name in ("missing-package", "missing-test", "wrong-revision", "wrong-attempt",
                     "cancelled", "duplicate", "missing-shard"):
            receipt = json.loads(json.dumps(original))
            package = next(iter(tests))
            if name == "missing-package":
                del receipt["packages"][package]
            elif name == "missing-test":
                receipt["tests"][package].pop(next(iter(tests[package])))
            elif name == "wrong-revision":
                receipt["candidate"] = "0" * 40
            elif name == "wrong-attempt":
                receipt["attempt"] = "2"
            elif name == "cancelled":
                receipt["exit"] = 130
            elif name == "duplicate":
                (root / "copy.json").write_text(json.dumps(receipt))
            target.write_text(json.dumps(receipt))
            if name == "missing-shard":
                target.unlink()
            damaged = run("report", root, output, accept=False)
            if name == "missing-package":
                assert damaged["missing_packages"] == 1
            if name in ("missing-test", "missing-shard"):
                assert damaged["counts"]["missing"] > 0
            (root / "copy.json").unlink(missing_ok=True)
            checks.append(name)
        evidence = ROOT / ".artifacts/0074" / data["candidate"]
        evidence.mkdir(exist_ok=True, parents=True)
        (evidence / "evidence-e2e.json").write_text(json.dumps(
            {"control": good, "skipped_dependency": skipped_evidence,
             "carried_timing": carried["timing"], "rejected": checks}, indent=2))
        print(f"Verified two real packages and rejected {len(checks)} incomplete executions in {evidence}")


if __name__ == "__main__":
    main()
