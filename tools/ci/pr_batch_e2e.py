#!/usr/bin/env python3
"""Exercise the batch CLI with real first-parent history and an offline GitHub transport."""
import json
import os
import subprocess
import sys
from pathlib import Path
from tempfile import TemporaryDirectory

from pr_changes import ROOT, load_yaml, workflow_on

BATCH = ".github/workflows/batch-checks.yml"
SCRIPT = ROOT / "tools/ci/pr_batch.py"
DESKTOP = {"desktop_designspec", "packages", "nix", "vendor"}
MATRICES = {
    "cli": {"cli"}, "desktop": DESKTOP,
    "ios": {"mobile"}, "android": {"mobile"}, "harmonyos": {"harmonyos"},
    "mobile": {"mobile", "harmonyos"},
    "both": DESKTOP | {"cli", "mobile", "harmonyos"},
    "full": DESKTOP | {"cli", "mobile", "harmonyos", "formal", "full"},
}


def checks(intent, source, success=True):
    rows = {job: {"result": "success" if job in MATRICES[intent] else "skipped"} for job in MATRICES["full"]}
    if intent in ("ios", "mobile", "both", "full"):
        rows["mobile"]["outputs"] = {"ios_pixels": source}
    if not success:
        rows[sorted(MATRICES[intent])[0]]["result"] = "failure"
    return rows


GH = r'''#!/usr/bin/env python3
import base64, json, os, subprocess, sys
from pathlib import Path
state = Path("ledger.json")
if sys.argv[2] == "graphql":
    data = json.load(sys.stdin)
    if "mutation" in data["query"]:
        req = data["variables"]["change"]
        assert req["branch"]["branchName"] == "ci-audit-state"
        assert req["expectedHeadOid"] == "current"
        file, = req["fileChanges"]["additions"]
        assert file["path"] == "full-checks.json"
        state.write_bytes(base64.b64decode(file["contents"]))
        print('{"data":{}}')
    else:
        files = [{"name":"full-checks.json","oid":"blob"}] if state.exists() else []
        tip = {"oid":"current","tree":{"entries":files}}
        print(json.dumps({"data":{"repository":{"ref":{"target":tip}}}}))
elif sys.argv[2].endswith("/issues"):
    assert sys.argv[3:] == ["--method", "POST", "--input", "-"]
    issue = json.load(sys.stdin)
    assert set(issue) == {"title", "body", "labels"}
    assert issue["title"].startswith("Repair main verification for the batch through #")
    assert issue["labels"] == ["bug", "status:triage", "ci:batch-repair"]
    issue.update(number=42, user=dict(login="github-actions[bot]"))
    with Path("issue.json").open("x") as f:
        json.dump(issue, f)
    if os.getenv("LOST_RESPONSE"):
        sys.exit(1)
    print(json.dumps(issue))
elif "/issues?" in sys.argv[-1]:
    assert "state=all" in sys.argv[-1] and "--paginate" in sys.argv and "--slurp" in sys.argv
    assert "creator=github-actions%5Bbot%5D" in sys.argv[-1] and "labels=" not in sys.argv[-1]
    previous = Path("issue.json")
    rows = [dict(json.loads(previous.read_text()), state="closed", labels=[])] if previous.exists() else []
    print(json.dumps([[], rows]))
elif "/actions/runs/" in sys.argv[2]:
    run = sys.argv[2].split("/")[-1]
    ledger = json.loads(state.read_text())
    if os.getenv("PENDING_JOINT") and run in ("804", "805", "806"):
        source = os.environ["PENDING_JOINT"]
        scopes = ledger["packages"][source]
        if run in ("804", "805"):
            current, following, next_run = ("ios", "mobile", "805") if run == "804" else ("mobile", "both", "806")
            if following not in scopes:
                scopes[current].update(status="failure", superseded_by=next_run)
                scopes[following] = dict(run=next_run, status="running", intent=following, source=source)
                state.write_text(json.dumps(ledger))
                if "ios" not in scopes or run == "804":
                    print(json.dumps(dict(id=int(run), path=".github/workflows/batch-checks.yml", event="workflow_dispatch",
                                          head_branch="main", status="in_progress",
                                          repository=dict(full_name="UniClipboard/UniClipboard"))))
                    sys.exit(0)
        if run == "806":
            scopes["both"].update(status=os.environ["JOINT_RESULT"], controller=source, attempt=1)
            if os.environ["JOINT_RESULT"] == "success":
                scopes["both"].update(ios_pixels=source, desktop_designspec=True, checks=["cli", "harmonyos"])
            state.write_text(json.dumps(ledger))
    if ledger.get("active", {}).get("run") == run:
        print(json.dumps(dict(id=int(run), path=".github/workflows/batch-checks.yml", event="push",
                              head_branch="main", status=os.getenv("FIXTURE_STATUS", "completed"),
                              repository=dict(full_name="UniClipboard/UniClipboard"))))
    else:
        proofs = list(ledger.get("gates", {}).values())
        for scopes in ledger.get("packages", {}).values():
            proofs.extend(scopes.values())
        proof = next(row for row in proofs if row["run"] == run)
        if os.getenv("MISSING_RUN") == run:
            print(json.dumps(dict(status="404")))
            sys.exit(1)
        print(json.dumps(dict(id=int(run), path=os.getenv("FIXTURE_PATH", ".github/workflows/batch-checks.yml"), event="workflow_dispatch",
                              head_sha=proof.get("controller", "0"*40), head_branch="main", status="completed",
                              conclusion=os.getenv("FIXTURE_RESULT", proof["status"]), html_url="fixture",
                              repository=dict(full_name="UniClipboard/UniClipboard"),
                              run_attempt=int(os.getenv("FIXTURE_ATTEMPT", proof.get("attempt", 1))))))
elif sys.argv[2].endswith("/batch-checks.yml/dispatches"):
    data = json.load(sys.stdin)
    assert data["ref"] == "main" and "--method" in sys.argv
    log = Path("dispatches")
    source = data["inputs"]["release_source"]
    with log.open("a") as stream:
        print(source, file=stream)
    run = 100 + len(log.read_text().splitlines())
    env = dict(os.environ, RELEASE_SOURCE=source, RELEASE_INTENT=data["inputs"]["release_intent"], GITHUB_EVENT_NAME="workflow_dispatch",
               GITHUB_RUN_ID=str(run), SOURCE_SHA=source, SUCCESS=os.getenv("FIXTURE_SUCCESS", "true"))
    def snapshot(intent, ok):
        rows = json.loads(os.environ["FIXTURE_CHECKS"])[intent]
        if ok != "true":
            next(row for row in rows.values() if row["result"] == "success")["result"] = "failure"
        return json.dumps(rows)
    env["CHECK_RESULTS"] = snapshot(env["RELEASE_INTENT"], env["SUCCESS"])
    cmd = [sys.executable, "-B", env["CONTROLLER"]]
    Path(env["GITHUB_OUTPUT"]).write_text("")
    subprocess.run(cmd + ["claim"], env=env, check=True, stdout=sys.stderr)
    outputs = dict(row.split("=", 1) for row in Path(env["GITHUB_OUTPUT"]).read_text().splitlines())
    assert outputs["source"] == source and outputs["intent"] == env["RELEASE_INTENT"]
    required = json.loads(env["CHECK_RESULTS"])
    assert set(json.loads(outputs["checks"])) == {k for k,v in required.items() if v["result"] != "skipped"}
    native = outputs["intent"]
    assert json.loads(outputs["platforms"]) == ([native] if native in ("ios", "android") else
                                               ["ios", "android"] if native in ("mobile", "both") else [])
    subprocess.run(cmd + ["finish"], env=env, check=env["SUCCESS"] == "true", stdout=sys.stderr)
    if os.getenv("JOINT_RACE"):
        joint = dict(env, RELEASE_INTENT="both", GITHUB_RUN_ID="803", SUCCESS="true", CHECK_RESULTS=snapshot("both", "true"))
        subprocess.run(cmd + ["claim"], env=joint, check=True, stdout=sys.stderr)
        subprocess.run(cmd + ["finish"], env=joint, check=True, stdout=sys.stderr)
    print(json.dumps(dict(workflow_run_id=run)))
elif "/git/blobs/blob" in sys.argv[2]:
    print(base64.b64encode(state.read_bytes()).decode())
elif "/compare/" in sys.argv[2]:
    assert sys.argv[2].endswith("/compare/" + os.environ["REMOTE_RANGE"])
    print(json.dumps(dict(status=os.environ["REMOTE_STATUS"], behind_by=0)))
elif "/commits/" in sys.argv[2] and "/pulls" in sys.argv[2]:
    print(json.dumps([json.loads(os.environ.get("RELEASE_PULLS", "[]"))]))
else:
    sha = sys.argv[-1].split("/")[-2]
    number = json.load(open("merges.json")).get(sha)
    row = dict(merged_at="2026-01-01T00:00:00Z", number=number, merge_commit_sha=sha,
               base=dict(ref="main", repo=dict(full_name="UniClipboard/UniClipboard")))
    print(json.dumps([[dict(row, merged_at=None), dict(row, merge_commit_sha="other")], [row] if number else []]))
'''


def exercise(repo):
    env = dict(os.environ, PATH=str(repo) + os.pathsep + os.environ["PATH"],
               GITHUB_REPOSITORY="UniClipboard/UniClipboard", GITHUB_REF="refs/heads/main",
               GITHUB_EVENT_NAME="push", GITHUB_OUTPUT=str(repo / "output"),
               GIT_AUTHOR_NAME="Fixture", GIT_AUTHOR_EMAIL="ci@example.invalid",
               GIT_COMMITTER_NAME="Fixture", GIT_COMMITTER_EMAIL="ci@example.invalid")
    for k in ("GH_TOKEN", "GITHUB_TOKEN", "CHECK_RESULTS", "GITHUB_STEP_SUMMARY", "RELEASE_SOURCE", "RELEASE_INTENT", "DAILY"):
        env.pop(k, None)
    (repo / "gh").write_text(GH)
    (repo / "gh").chmod(0o700)
    results = {}

    def git(*args):
        return subprocess.check_output(["git", *args], cwd=repo, env=env, text=True).strip()

    def invoke(label, command, run, ok=True, **kwargs):
        (repo / "output").write_text("")
        if command == "finish" and "CHECK_RESULTS" not in kwargs:
            kwargs["CHECK_RESULTS"] = json.dumps(checks(kwargs.get("RELEASE_INTENT", "full"),
                                                       kwargs["SOURCE_SHA"], kwargs["SUCCESS"] == "true"))
        result = subprocess.run([sys.executable, "-B", SCRIPT, command], cwd=repo,
                                env=dict(env, GITHUB_RUN_ID=str(run), **kwargs), capture_output=True,
                                text=True, timeout=45, check=False)
        if (result.returncode == 0) != ok:
            raise AssertionError((label, result.stderr[-700:]))
        outputs = dict(row.split("=", 1) for row in (repo / "output").read_text().splitlines())
        if "intent" in outputs:
            intent = outputs["intent"]
            assert set(json.loads(outputs.pop("checks"))) == MATRICES[intent]
            platforms = json.loads(outputs.pop("platforms"))
            assert platforms == ([intent] if intent in ("android", "ios") else
                                 ["ios", "android"] if "mobile" in MATRICES[intent] else [])
        results[label] = {"accepted": ok, "outputs": outputs}
        return outputs

    def release(label, source, dispatch, ok=True, intent="both", error="", checkout=repo, **overrides):
        log = checkout / "dispatches"
        before = log.read_text() if log.exists() else ""
        request = f"release/{intent}-alpha-v2.0.0-build.1" if overrides.get("GITHUB_EVENT_NAME") == "pull_request" else intent
        result = subprocess.run([sys.executable, "-B", SCRIPT.with_name("release_gate.py"), source, request],
                                cwd=checkout, env=dict(env, CONTROLLER=str(SCRIPT), FIXTURE_CHECKS=json.dumps({k: checks(k, source) for k in MATRICES}), **overrides),
                                capture_output=True, text=True, timeout=45, check=False)
        after = log.read_text() if log.exists() else ""
        if (result.returncode == 0) != ok or after != before + (source + "\n" if dispatch else "") or error not in result.stderr:
            raise AssertionError((label, result.stderr[-700:], result.stdout[-350:]))
        results[label] = {"source": source, "intent": intent, "dispatched": dispatch, "accepted": ok}

    git("init", "-q", "-b", "main")
    products = repo / "release/products.toml"
    products.parent.mkdir()
    products.write_text((ROOT / "release/products.toml").read_text())
    git("add", "release/products.toml")
    git("commit", "-qm", "before activation", "--allow-empty")
    start = git("rev-parse", "HEAD")
    path = repo / BATCH
    path.parent.mkdir(parents=True)
    path.write_text((ROOT / BATCH).read_text())
    git("add", BATCH)
    merges = {}
    for n in range(1, 22):
        if n == 3:
            git("commit", "-qm", "direct push", "--allow-empty")
        if n == 10:
            (repo / "main.go").write_text("package main\n")
            git("add", "main.go")
        git("commit", "-qm", f"merge {n}", "--allow-empty")
        merges[git("rev-parse", "HEAD")] = n
    (repo / "merges.json").write_text(json.dumps(merges))
    tips = list(merges)
    git("checkout", "-q", "--detach", tips[8])
    assert not invoke("nine", "claim", 1)
    release("early-release", tips[8], True)
    release("same-source", tips[8], False)
    receipt = repo / "ledger.json"
    saved = receipt.read_bytes(), (repo / "dispatches").read_bytes()
    for product in ("cli", "ios", "android", "harmonyos"):
        release("joint-covers-" + product, tips[8], False, intent=product)
    state = json.loads(saved[0])
    state["packages"][tips[8]]["both"].pop("checks")
    receipt.write_text(json.dumps(state))
    release("historical-joint-lacks-cli", tips[8], True, intent="cli")
    release("historical-joint-lacks-harmonyos", tips[8], True, intent="harmonyos")
    state["packages"].clear()
    receipt.write_text(json.dumps(state))
    for product in ("cli", "ios", "android", "harmonyos"):
        release("only-" + product, tips[8], True, intent=product)
        release("reuse-" + product, tips[8], False, intent=product)
    release("singles-cannot-authorize-mobile", tips[8], True, intent="mobile")
    for product in ("ios", "android", "harmonyos"):
        release("mobile-covers-" + product, tips[8], False, intent=product)
    receipt.write_bytes(saved[0])
    (repo / "dispatches").write_bytes(saved[1])
    # Each product needs its own pixel evidence, including when reusing a joint run.
    receipt = repo / "ledger.json"
    prior = receipt.read_bytes()
    dispatches = (repo / "dispatches").read_bytes()
    history = json.loads(prior)
    assert history["packages"][tips[8]]["both"].pop("ios_pixels") == tips[8]
    for product in ("desktop", "mobile", "both"):
        receipt.write_text(json.dumps(history))
        release("missing-ios-" + product, tips[8], product != "desktop", intent=product)
    history = json.loads(prior)
    assert history["packages"][tips[8]]["both"].pop("desktop_designspec") is True
    receipt.write_text(json.dumps(history))
    release("legacy-mobile", tips[8], False, intent="mobile")
    for product in ("desktop", "both"):
        receipt.write_text(json.dumps(history))
        release("legacy-" + product, tips[8], True, intent=product)
    receipt.write_bytes(prior)
    (repo / "dispatches").write_bytes(dispatches)
    release("wrong-workflow", tips[8], False, False, FIXTURE_PATH="another.yml")
    release("deleted-result", tips[8], True, MISSING_RUN="101")
    release("both-covers-mobile", tips[8], False, intent="mobile")
    release("both-covers-desktop", tips[8], False, intent="desktop")
    release("invalid-intent", tips[8], False, False, intent="typo")
    daily = {"GITHUB_EVENT_NAME": "schedule", "DAILY": "true"}
    before = (repo / "ledger.json").read_bytes()
    assert not invoke("hourly-nine", "claim", 80, GITHUB_EVENT_NAME="schedule")
    expected = {"base": start, "source": tips[8], "intent": "full"}
    assert invoke("daily-after-packaging", "claim", 81, **daily) == expected
    invoke("daily-wrong-run", "finish", 82, False, SOURCE_SHA=tips[8], SUCCESS="true", **daily)
    invoke("daily-failed", "finish", 81, False, SOURCE_SHA=tips[8], SUCCESS="false", **daily)
    assert json.loads((repo / "ledger.json").read_text())["cursor"] == start
    invoke("daily-no-repair", "repair", 82)
    assert not (repo / "issue.json").exists()
    assert invoke("daily-after-failure", "claim", 83, **daily) == expected
    invoke("daily-passed", "finish", 83, SOURCE_SHA=tips[8], SUCCESS="true", **daily)
    checked = (repo / "ledger.json").read_bytes()
    ledger = json.loads(checked)
    assert ledger["cursor"] == tips[8] and ledger["completed"] == 0 and not ledger.get("active")
    assert ledger["gates"][tips[8]]["formal"] is True
    assert not invoke("daily-same-sha", "claim", 84, **daily)
    for intent in ("desktop", "mobile", "both"):
        release(f"daily-reuse-{intent}", tips[8], False, intent=intent)
    assert (repo / "ledger.json").read_bytes() == checked
    # A verified tip can already have a receipt before the daily schedule runs.
    ledger["cursor"] = start
    assert ledger["gates"][tips[8]].pop("ios_pixels") == tips[8]
    receipt.write_text(json.dumps(ledger))
    assert invoke("daily-missing-ios", "claim", 89, **daily) == expected
    ledger["gates"][tips[8]]["ios_pixels"] = tips[8]
    assert ledger["gates"][tips[8]].pop("desktop_designspec") is True
    receipt.write_text(json.dumps(ledger))
    assert invoke("daily-missing-pixels", "claim", 89, **daily) == expected
    ledger["gates"][tips[8]]["desktop_designspec"] = True
    del ledger["gates"][tips[8]]["formal"]
    (repo / "ledger.json").write_text(json.dumps(ledger))
    assert invoke("daily-missing-formal", "claim", 90, **daily) == expected
    ledger["gates"][tips[8]]["formal"] = True
    (repo / "ledger.json").write_text(json.dumps(ledger))
    assert not invoke("daily-reuse-resets", "claim", 91, **daily)
    assert json.loads((repo / "ledger.json").read_text())["cursor"] == tips[8]
    git("checkout", "-q", "--detach", tips[7])
    assert not invoke("daily-older-tip", "claim", 92, **daily)
    assert json.loads((repo / "ledger.json").read_text())["cursor"] == tips[8]
    git("checkout", "-q", "--detach", tips[17])
    assert not invoke("nine-new-after-daily", "claim", 93)
    git("checkout", "-q", "--detach", tips[20])
    assert invoke("ten-new-after-daily", "claim", 94) == {"base": tips[8], "source": tips[18], "intent": "full"}
    invoke("ten-new-complete", "finish", 94, SOURCE_SHA=tips[18], SUCCESS="true")
    counted = json.loads((repo / "ledger.json").read_text())
    assert counted["completed"] == 1 and [pr["number"] for pr in counted["last"]["prs"]] == list(range(10, 20))
    git("checkout", "-q", "--detach", tips[8])
    invoke("daily-late-finish", "finish", 83, False, SOURCE_SHA=tips[8], SUCCESS="true", **daily)
    assert json.loads((repo / "ledger.json").read_text()) == counted
    (repo / "ledger.json").write_bytes(checked)
    assert invoke("daily-stale-attempt", "claim", 85, FIXTURE_ATTEMPT="2", **daily) == dict(expected, base="")
    (repo / "ledger.json").write_bytes(checked)
    git("commit", "-qm", "same tree, different SHA", "--allow-empty")
    changed = git("rev-parse", "HEAD")
    assert invoke("daily-new-sha", "claim", 86, **daily)["source"] == changed
    git("checkout", "-q", "--detach", tips[8])
    (repo / "ledger.json").write_bytes(before)
    # The tenth PR can itself be a release metadata change. The evidence
    # covers all nine preceding merges and the same range start.
    saved = (repo / "ledger.json").read_bytes()
    git("commit", "-qm", "metadata only", "--allow-empty")
    marker = git("rev-parse", "HEAD")
    (repo / "merges.json").write_text(json.dumps({**merges, marker: 22}))
    assert invoke("ten-after-packaging", "claim", 71)["intent"] == "full"
    assert not invoke("daily-no-recovery", "claim", 87, FIXTURE_STATUS="in_progress", **daily)
    (repo / "ledger.json").write_bytes(saved)
    assert invoke("daily-at-ten", "claim", 88, **daily)["source"] == marker
    invoke("daily-at-ten-pass", "finish", 88, SOURCE_SHA=marker, SUCCESS="true", **daily)
    assert not invoke("ten-after-daily", "claim", 89)
    counted = json.loads((repo / "ledger.json").read_text())
    assert counted["completed"] == 0 and counted["cursor"] == marker and "last" not in counted
    # A receipt from before formal checks joined the batch cannot advance the cursor.
    prior = json.loads(saved)
    proof = prior.pop("packages")[tips[8]]["both"]
    proof.pop("intent")
    proof["base"] = start
    prior["gates"] = {tips[8]: proof}
    (repo / "ledger.json").write_text(json.dumps(prior))
    assert invoke("ten-missing-formal", "claim", 70) == {"base": start, "source": marker, "intent": "full"}
    proof["formal"] = True
    (repo / "ledger.json").write_text(json.dumps(prior))
    assert not invoke("ten-with-early-gate", "claim", 72)
    completed = json.loads((repo / "ledger.json").read_text())
    assert completed["cursor"] == marker and completed["last"]["verified_source"] == tips[8]
    (repo / "ledger.json").write_bytes(saved)
    (repo / "merges.json").write_text(json.dumps(merges))
    assert json.loads((repo / "ledger.json").read_text())["cursor"] == start
    git("checkout", "-q", "--detach", tips[9])
    first = {"source": tips[9], "base": start, "intent": "full"}
    assert invoke("ten", "claim", 2) == first
    assert invoke("same-run", "claim", 2) == first
    running = (repo / "ledger.json").read_bytes()
    # A package run cannot close or bypass the overlapping batch.
    scopes = {"GITHUB_EVENT_NAME": "workflow_dispatch", "RELEASE_SOURCE": tips[7]}
    for n, product in enumerate(("cli", "ios", "android", "harmonyos"), 220):
        args = dict(scopes, RELEASE_INTENT=product)
        invoke("claim-only-" + product, "claim", n, **args)
        for label, key, result in (("unexpected-job", "packages", "success"),
                                   ("missing-job", next(iter(MATRICES[product])), "skipped")):
            snapshot = receipt.read_bytes()
            invalid = checks(product, tips[7])
            invalid[key]["result"] = result
            invoke(label + "-" + product, "finish", n, False, SOURCE_SHA=tips[7],
                   CHECK_RESULTS=json.dumps(invalid), **args)
            assert json.loads(receipt.read_bytes())["packages"][tips[7]][product]["status"] == "failure"
            receipt.write_bytes(snapshot)
    receipt.write_bytes(running)
    for n, product in enumerate(("mobile", "desktop"), 200):
        assert invoke("parallel-" + product, "claim", n, RELEASE_INTENT=product, **scopes)["intent"] == product
    for result in ("skipped", "failure", "cancelled", "missing"):
        snapshot = (repo / "ledger.json").read_bytes()
        evidence = checks("desktop", tips[7])
        if result == "missing":
            del evidence["desktop_designspec"]
        else:
            evidence["desktop_designspec"]["result"] = result
        invoke("reject-pixels-" + result, "finish", 201, False, RELEASE_INTENT="desktop",
               SOURCE_SHA=tips[7], SUCCESS="true", CHECK_RESULTS=json.dumps(evidence), **scopes)
        assert json.loads((repo / "ledger.json").read_bytes())["packages"][tips[7]]["desktop"]["status"] == "failure"
        (repo / "ledger.json").write_bytes(snapshot)
    for result in ("skipped", "failure", "cancelled", "missing", "wrong-source"):
        evidence = checks("mobile", tips[7])
        if result == "missing":
            del evidence["mobile"]["outputs"]["ios_pixels"]
        elif result == "wrong-source":
            evidence["mobile"]["outputs"]["ios_pixels"] = tips[6]
        else:
            evidence["mobile"]["result"] = result
        invoke("reject-ios-" + result, "finish", 200, False, RELEASE_INTENT="mobile",
               SOURCE_SHA=tips[7], SUCCESS="true", CHECK_RESULTS=json.dumps(evidence), **scopes)
        assert json.loads((repo / "ledger.json").read_bytes())["packages"][tips[7]]["mobile"]["status"] == "failure"
        (repo / "ledger.json").write_bytes(snapshot)
    for n, product in ((201, "desktop"), (200, "mobile")):
        invoke("record-" + product, "finish", n, RELEASE_INTENT=product,
               SOURCE_SHA=tips[7], SUCCESS="true", **scopes)
    parallel = json.loads((repo / "ledger.json").read_text())
    assert parallel["active"] == json.loads(running)["active"] and parallel["cursor"] == start
    assert all(parallel["packages"][tips[7]][k]["status"] == "success" for k in ("desktop", "mobile"))
    # A joint request can start while both single-product finalizers are outstanding.
    out = repo / "ledger.json"
    joint_input = dict(scopes, RELEASE_SOURCE=tips[6])
    for n, product in ((210, "desktop"), (211, "mobile"), (212, "both")):
        invoke("overlap-start-" + product, "claim", n, RELEASE_INTENT=product, **joint_input)
    for n, product in ((211, "mobile"), (212, "both"), (210, "desktop")):
        invoke("overlap-end-" + product, "finish", n, product != "both", RELEASE_INTENT=product,
               SOURCE_SHA=tips[6], SUCCESS="false" if product == "both" else "true", **joint_input)
    records = json.loads(out.read_text())["packages"][tips[6]]
    assert all(records[product]["status"] == "success" for product in ("mobile", "desktop"))
    assert records["both"]["status"] == "failure"
    invoke("parallel-failed-full", "finish", 2, False, SOURCE_SHA=tips[9], SUCCESS="false")
    release("unverified-overlap", tips[7], False, False, "mobile", error="Unresolved ten-PR batch")
    invoke("parallel-repaired-full", "finish", 2, SOURCE_SHA=tips[9], SUCCESS="true")
    for product in ("desktop", "mobile"):
        release("parallel-reuse-" + product, tips[7], False, intent=product)
    release("joint-failure-supersedes-old-result", tips[6], True, intent="mobile")
    (repo / "ledger.json").write_bytes(running)
    assert not invoke("running-no-repair", "claim", 3, FIXTURE_STATUS="in_progress")
    assert (repo / "ledger.json").read_bytes() == running
    assert invoke("cancelled-before-record", "claim", 3) == {"repair": "true"}
    assert json.loads((repo / "ledger.json").read_text())["active"]["status"] == "failure"
    release("cancelled-later-batch-keeps-pin", tips[8], False)
    release("cancelled-blocks-unverified", tips[9], False, False, error="Unresolved ten-PR batch")
    invoke("cancelled-create-repair", "repair", 3)
    assert json.loads((repo / "ledger.json").read_text())["active"]["repair_issue"] == 42
    assert "actions/runs/2" in json.loads((repo / "issue.json").read_text())["body"]
    assert not invoke("reported-no-retry", "claim", 4, GITHUB_EVENT_NAME="schedule")
    (repo / "issue.json").rename(repo / "cancelled-issue.json")
    (repo / "ledger.json").write_bytes(running)
    invoke("old-run", "finish", 1, False, SOURCE_SHA=tips[9], SUCCESS="true")
    invoke("wrong-source", "finish", 2, False, SOURCE_SHA=tips[8], SUCCESS="true")
    invoke("failed", "finish", 2, False, SOURCE_SHA=tips[9], SUCCESS="false", GITHUB_RUN_ATTEMPT="3",
           CHECK_RESULTS=json.dumps({"full": {"result": "success"}, "formal": {"result": "failure"}}))
    invoke("untrusted-repair", "repair", 2, False, GITHUB_REF="refs/heads/other")
    invoke("lost-issue-response", "repair", 2, False, LOST_RESPONSE="true")
    issue = json.loads((repo / "issue.json").read_text())
    assert f"<!-- ten-merged-prs:{tips[9]} -->" in issue["body"]
    assert "actions/runs/2/attempts/3" in issue["body"] and "formal (failure)" in issue["body"]
    assert "Ten merged PRs on main with release_source empty" in issue["body"]
    assert all(f"#{n}" in issue["body"] for n in range(1, 11))
    release("failed-batch-blocks-release", tips[9], False, False, error="actions/runs/2")
    for product in ("cli", "ios", "android", "harmonyos"):
        release("failed-batch-blocks-" + product, tips[9], False, False, product, error="actions/runs/2")
    assert invoke("hourly-reconcile", "claim", 3, GITHUB_EVENT_NAME="schedule") == {"repair": "true"}
    invoke("reuse-closed-issue", "repair", 3)
    assert json.loads((repo / "ledger.json").read_text())["active"]["repair_issue"] == 42
    failed_batch = (repo / "ledger.json").read_bytes()
    for intent in ("desktop", "mobile", "both"):
        release(f"verified-before-failed-batch-{intent}", tips[8], False, intent=intent)
        assert not invoke(f"queued-verified-{intent}", "claim", 4, GITHUB_EVENT_NAME="workflow_dispatch",
                          RELEASE_SOURCE=tips[8], RELEASE_INTENT=intent)
    release("unverified-before-failed-batch", tips[7], False, False, error="issues/42")
    release("failed-batch-retains-provenance", tips[8], False, False, FIXTURE_ATTEMPT="2", error="issues/42")
    assert (repo / "ledger.json").read_bytes() == failed_batch
    remote = json.loads(failed_batch)
    remote["active"]["prs"][-1]["sha"] = remote["active"]["source"] = "a" * 40
    (repo / "ledger.json").write_text(json.dumps(remote))
    for status in ("ahead", "identical", "diverged", "behind"):
        release("new-batch-after-checkout-" + status, tips[8], False, status == "ahead",
                REMOTE_RANGE=tips[8] + "..." + "a" * 40, REMOTE_STATUS=status)
    (repo / "ledger.json").write_bytes(failed_batch)
    invoke("direct-release-blocked", "claim", 4, False, GITHUB_EVENT_NAME="workflow_dispatch",
           RELEASE_SOURCE=tips[9], RELEASE_INTENT="both")
    git("checkout", "-q", "--detach", tips[10])
    assert not invoke("no-auto-retry", "claim", 4)
    assert not invoke("daily-cannot-unblock", "claim", 4, **daily)
    manual = {"GITHUB_EVENT_NAME": "workflow_dispatch", "RELEASE_SOURCE": ""}
    recovery = {"base": start, "source": tips[10], "intent": "full"}
    assert invoke("recovery", "claim", 5, **manual) == recovery
    release("pin-survives-recovery", tips[8], False)
    release("original-batch-still-blocked", tips[9], False, False, error="issues/42")
    release("recovering-blocks-release", tips[10], False, False, error="issues/42")
    invoke("failed-recovery", "finish", 5, False, SOURCE_SHA=tips[10], SUCCESS="false", **manual)
    invoke("no-duplicate-repair", "repair", 5)
    active = json.loads((repo / "ledger.json").read_text())["active"]
    first_failure = {"source": tips[9], "run": "2", "attempt": 3, "checks": ["formal (failure)"]}
    assert active["repair_issue"] == 42 and active["first_failure"] == first_failure
    assert active["prs"] == json.loads(running)["active"]["prs"]
    assert invoke("recover-again", "claim", 6, **manual) == recovery
    # GitHub reruns failed jobs and the finalizer without repeating the successful claim.
    # The cancelled iOS job in #3637 reached the finalizer as an abandoned mobile workflow.
    for attempt, result in enumerate(("failure", "abandoned"), 1):
        invoke(f"recovery-mobile-{result}", "finish", 6, False, SOURCE_SHA=tips[10], SUCCESS="false",
               GITHUB_RUN_ATTEMPT=str(attempt), CHECK_RESULTS=json.dumps({"mobile": {"result": result}}), **manual)
        pending = json.loads((repo / "ledger.json").read_text())
        assert pending["cursor"] == start and pending["completed"] == 0
        assert pending["active"] == dict(active, run="6", status="failure")
        proof = pending["gates"][tips[10]]
        assert proof["run"] == "6" and proof["attempt"] == attempt and proof["status"] == "failure"
    release("cancelled-recovery-blocks-release", tips[10], False, False, error="issues/42")
    invoke("pass", "finish", 6, SOURCE_SHA=tips[10], SUCCESS="true", GITHUB_RUN_ATTEMPT="3", **manual)
    recovered = json.loads((repo / "ledger.json").read_text())
    assert "active" not in recovered and recovered["cursor"] == tips[9] and recovered["completed"] == 1
    assert recovered["last"] == dict(active, run="6", status="success")
    proof = recovered["gates"][tips[10]]
    assert proof["run"] == "6" and proof["attempt"] == 3 and proof["formal"] is True
    release("recovered-release", tips[10], False, FIXTURE_ATTEMPT="3")
    assert not invoke("eleven", "claim", 7)
    git("checkout", "-q", "--detach", tips[-1])
    assert invoke("backlog", "claim", 8) == {"base": tips[9], "source": tips[19], "intent": "full"}
    invoke("complete", "finish", 8, SOURCE_SHA=tips[19], SUCCESS="true")
    git("checkout", "-q", "--detach", tips[19])
    assert not invoke("daily-after-ten", "claim", 90, **daily)
    git("checkout", "-q", "--detach", tips[-1])
    assert not invoke("duplicate", "claim", 8)
    assert not invoke("twenty-one", "claim", 9)
    state = json.loads((repo / "ledger.json").read_text())
    assert state["completed"] == 2 and [r["number"] for r in state["last"]["prs"]] == list(range(11, 21))
    release("normal-batch-reuse", tips[20], False)

    def edit(path, content, message="release fixture"):
        target = repo / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content)
        git("add", "--", path)
        git("commit", "-qm", message)
        return git("rev-parse", "HEAD")

    import tomllib
    original = products.read_text()
    android = tomllib.loads(original)["products"]["android"]
    build = android["build_number"] + 1
    start_text, rest = original.split("[products.android]", 1)
    target = start_text + "[products.android]" + rest.replace(
        f"build_number = {build - 1}", f"build_number = {build}", 1)
    edit("release/products.toml", target, f"prepare release\n\nRelease-Base: {tips[-1]}")
    stem = f"release/changelogs/android/v{android['version']}-build.{build}"
    edit(stem + ".md", "release notes")
    edit(stem + ".zh.md", "release notes")
    head = edit(f"fastlane/metadata/android/en-US/changelogs/{build}.txt", "notes")
    release("metadata-only", head, False)
    # Release work may still be in flight when a newer main batch fails.
    prior = (repo / "ledger.json").read_bytes()
    git("checkout", "-q", "-b", "later-main", tips[-1])
    later = edit("engine/core.go", "package later")
    git("merge", "-q", "--no-ff", "-m", "merge reviewed release", head)
    merged = git("rev-parse", "HEAD")
    assert git("rev-parse", "HEAD^2") == head
    assert git("show", merged + ":engine/core.go") == "package later"
    event = dict(GITHUB_EVENT_NAME="pull_request", RELEASE_MERGE=merged)
    release("prepared-merge", head, False, intent="mobile", **event)
    edit("late.go", "package late")
    release("prepared-merge-before-controller", head, False, intent="mobile", **event)
    # Updating the PR branch itself must not silently request a new gate
    # for the extra code, even if that code is already in main.
    git("checkout", "-q", "--detach", head)
    git("merge", "-q", "--no-ff", "-m", "update release branch", later)
    updated = git("rev-parse", "HEAD")
    git("checkout", "-q", "--detach", later)
    git("merge", "-q", "--no-ff", "-m", "merge updated release", updated)
    release("reject-drift-in-prepared-pr", updated, False, False, "mobile",
            GITHUB_EVENT_NAME="pull_request", RELEASE_MERGE=git("rev-parse", "HEAD"), error="release base")
    git("checkout", "-q", "--detach", merged)
    ledger = json.loads(prior)
    ledger["active"] = dict(source=later, status="running", run="910", prs=[dict(sha=later, number=99)])
    (repo / "ledger.json").write_text(json.dumps(ledger))
    release("pinned-during-later-batch", head, False, intent="mobile", FIXTURE_STATUS="in_progress")
    ledger["active"]["status"] = "failure"
    (repo / "ledger.json").write_text(json.dumps(ledger))
    locked = (repo / "ledger.json").read_bytes()
    release("metadata-pin-after-batch-failure", head, False, intent="mobile")
    release("new-code-still-blocked", merged, False, False, "mobile", error="Unresolved ten-PR batch")
    release("revoked-pin-still-blocked", head, False, False, "mobile", FIXTURE_RESULT="failure",
            error="Unresolved ten-PR batch")
    assert (repo / "ledger.json").read_bytes() == locked
    # A squash keeps the accepted product content on the PR head but drops
    # that commit from main's ancestry. Only the exact merged PR qualifies.
    git("checkout", "-q", "--detach", later)
    git("merge", "--squash", head)
    git("commit", "-qm", "squash release")
    squash = git("rev-parse", "HEAD")
    assert git("merge-base", head, squash) != head
    repository = dict(full_name="UniClipboard/UniClipboard")
    pr = dict(number=101, merged_at="2026-01-02T00:00:00Z", merge_commit_sha=squash,
              base=dict(ref="main", repo=repository),
              head=dict(sha=head, ref=f"release/android-alpha-v{android['version']}-build.{build}", repo=repository))
    release("squashed-pin", head, False, intent="mobile", RELEASE_PULLS=json.dumps([pr]))
    git("update-ref", "refs/pull/101/head", head)
    with TemporaryDirectory() as directory:
        # The source resolver starts with a shallow checkout, without PR refs.
        fresh = Path(directory)
        git("init", "-q", "-b", "main", str(fresh))
        git("-C", str(fresh), "remote", "add", "origin", repo.as_uri())
        git("-C", str(fresh), "fetch", "-q", "--no-tags", "--depth=1", "origin", squash)
        git("-C", str(fresh), "checkout", "-q", "--detach", squash)
        assert not git("-C", str(fresh), "rev-parse", "--disambiguate=" + head)
        (fresh / "ledger.json").write_bytes(locked)
        release("squashed-after-branch-deletion", head, False, intent="mobile", checkout=fresh,
                RELEASE_PULLS=json.dumps([pr]))
        assert git("-C", str(fresh), "rev-parse", "FETCH_HEAD") == head
        assert (fresh / "ledger.json").read_bytes() == locked
    amended = edit(stem + ".md", "different release notes")
    accepted = json.loads(locked)
    accepted["packages"].setdefault(head, {})["mobile"] = dict(
        source=head, intent="mobile", run="915", attempt=1, controller=squash, status="success")
    accepted["active"]["source"] = accepted["active"]["prs"][-1]["sha"] = amended
    (repo / "ledger.json").write_text(json.dumps(accepted))
    release("squash-missing-ios-proof", head, False, False, "mobile", error="Unresolved ten-PR batch",
            RELEASE_PULLS=json.dumps([pr]))
    accepted["packages"][head]["mobile"].update(ios_pixels=head, checks=["harmonyos"])
    (repo / "ledger.json").write_text(json.dumps(accepted))
    release("exact-squash-proof-before-new-batch", head, False, intent="mobile", RELEASE_PULLS=json.dumps([pr]))
    (repo / "ledger.json").write_bytes(locked)
    release("squash-reject-different-tree", head, False, False, "mobile",
            RELEASE_PULLS=json.dumps([dict(pr, merge_commit_sha=amended)]))
    git("checkout", "-q", "--detach", squash)
    release("squash-does-not-authorize-later-code", squash, False, False, "mobile", error="Unresolved ten-PR batch")
    for reason, replacement in (
        ("open", dict(merged_at=None)),
        ("unrelated-ref", dict(head=dict(pr["head"], ref="fix/android"))),
        ("fork", dict(head=dict(pr["head"], repo=dict(full_name="someone/fork")))),
        ("changed", dict(head=dict(pr["head"], sha=later))),
        ("other-branch", dict(base=dict(pr["base"], ref="other"))),
        ("unreachable-merge", dict(merge_commit_sha=merged)),
    ):
        release("squash-reject-" + reason, head, False, False, "mobile",
                RELEASE_PULLS=json.dumps([dict(pr, **replacement)]))
    assert (repo / "ledger.json").read_bytes() == locked
    (repo / "ledger.json").write_bytes(prior)
    git("checkout", "-q", "--detach", head)
    bad = edit("engine/core.go", "package engine")
    release("desktop-only", bad, True, intent="desktop")
    release("desktop-reuse", bad, False, intent="desktop")
    release("mobile-after-desktop", bad, True, intent="mobile")
    release("desktop-still-covered", bad, False, intent="desktop")
    release("mobile-reuse", bad, False, intent="mobile")
    release("mixed-change", bad, True)
    protected = edit("release/products.toml", target.replace("cli_manifest_sha256 = \"", "cli_manifest_sha256 = \"0"))
    release("cli-lock", protected, True)
    wrong = edit("release/changelogs/android/v0.0.0-build.1.md", "unrelated")
    release("unrelated-notes", wrong, True)
    key = edit("release/products.toml", products.read_text().replace('update_public_key = "', 'update_public_key = "changed'))
    release("signing-key", key, True)
    # --chmod updates only the index. Match it on disk for filemode-aware Git.
    (repo / (stem + ".md")).chmod(0o755)
    git("add", "--chmod=+x", stem + ".md")
    git("commit", "-qm", "mode change")
    assert git("ls-tree", "HEAD", "--", stem + ".md").startswith("100755 ")
    assert not git("status", "--porcelain", "--", stem + ".md")
    release("executable-changelog", git("rev-parse", "HEAD"), True)
    git("rm", "-q", stem + ".md")
    git("commit", "-qm", "deletion")
    release("deleted-changelog", git("rev-parse", "HEAD"), True)
    failed = edit("source.go", "package main")
    release("failed-verification", failed, True, False, FIXTURE_SUCCESS="false")
    release("failed-both-blocks-desktop-reuse", failed, True, intent="desktop")
    release("failed-both-blocks-mobile-reuse", failed, True, intent="mobile")
    superseded = edit("release-path.go", "package main")
    release("joint-success-after-single-failure", superseded, True, intent="mobile",
            FIXTURE_SUCCESS="false", JOINT_RACE="1")
    pending = edit("pending.go", "package main")
    before_pending = (repo / "ledger.json").read_bytes()
    invoke("pending-single", "claim", 805, GITHUB_EVENT_NAME="workflow_dispatch",
           RELEASE_SOURCE=pending, RELEASE_INTENT="mobile")
    original = (repo / "ledger.json").read_bytes()
    for result in ("failure", "success"):
        (repo / "ledger.json").write_bytes(original)
        release("existing-replaced-" + result, pending, False, result == "success", "mobile",
                PENDING_JOINT=pending, JOINT_RESULT=result)
        assert json.loads((repo / "ledger.json").read_text())["packages"][pending]["both"]["status"] == result
    # Replay the same workflow IDs with an earlier iOS claim.
    (repo / "ledger.json").write_bytes(before_pending)
    chained = edit("chained.go", "package main")
    invoke("pending-ios", "claim", 804, GITHUB_EVENT_NAME="workflow_dispatch",
           RELEASE_SOURCE=chained, RELEASE_INTENT="ios")
    original = (repo / "ledger.json").read_bytes()
    for result in ("failure", "success"):
        (repo / "ledger.json").write_bytes(original)
        release("ios-mobile-both-" + result, chained, False, result == "success", "ios",
                PENDING_JOINT=chained, JOINT_RESULT=result)
        assert json.loads((repo / "ledger.json").read_text())["packages"][chained]["both"]["status"] == result
    release("future-revision", "0"*40, False, False)
    release("historical-candidate", bad, False)
    release("cancelled-evidence", bad, True, False, FIXTURE_RESULT="cancelled")
    state = json.loads((repo / "ledger.json").read_text())
    assert state["completed"] == 2 and state["cursor"] == tips[19]
    return results


def ios_pixel_receipt(steps, source):
    run, = [step for step in steps if "--suite pixels" in step.get("run", "")]
    check, = [step for step in steps if step.get("id") == "pixels"]
    assert run["if"] == check["if"] == "inputs.platform == 'ios'"
    assert run["run"].index("--suite pixels") < run["run"].index("--suite native")
    assert "--output e2e/results/ios-pixels" in run["run"]
    assert check["working-directory"] == "app/mobile/e2e/results/ios-pixels"
    assert check["env"]["SOURCE_SHA"] == "${{ inputs.source_sha }}"
    identity = {"commit": source, "worktreeSha256": None}
    report = {theme: {"native": {"routes": {"fixture": {}}}} for theme in ("light", "dark")}
    receipt = dict(status="passed", platform="ios", suite="pixels", completed=["pixels"],
                   testSource=identity, buildSource=identity, pixels=report)
    with TemporaryDirectory() as tmp:
        output = Path(tmp) / "outputs"
        env = dict(os.environ, SOURCE_SHA=source, GITHUB_OUTPUT=str(output))
        for changes in ({}, {"empty": True}, {"status": "failed"}, {"completed": []}, {"buildSource": {"commit": "old"}},
                        {"testSource": dict(identity, worktreeSha256="dirty")}, {"pixels": {"light": report["light"]}}):
            output.write_text("")
            data = dict(receipt, **changes)
            (Path(tmp) / "receipt.json").write_text("" if changes.get("empty") else json.dumps(data))
            (Path(tmp) / "pixels.json").write_text(json.dumps(data["pixels"]))
            result = subprocess.run(["bash", "-eo", "pipefail", "-c", check["run"]], env=env, cwd=tmp)
            assert (result.returncode == 0) == (not changes)
            assert output.read_text().strip() == ("" if changes else "ios_pixels=" + source)


def mobile_archives(jobs):
    pack, = [step["run"] for step in jobs["build"]["steps"] if step.get("id") == "pack"]
    verify, = [step["run"] for step in jobs["test"]["steps"] if "DIGEST" in step.get("env", {})]
    source = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    ios_pixel_receipt(jobs["test"]["steps"], source)
    for platform in ("android", "ios"):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            env = {**os.environ, "UNIC_MOBILE_RELEASE_PLATFORM": platform, "GITHUB_RUN_ATTEMPT": "1",
                   "GITHUB_OUTPUT": str(root / "outputs"), "RUNNER_TEMP": tmp}
            names = ["android-native"] if platform == "android" else ["ios-build"]
            for name in names:
                (root / (name + "-source.json")).write_text(json.dumps({"commit": source}))
            app = "unic-ios/Build/Products/Release-iphonesimulator/Unic.app/Simulator"
            files = ["unic-native.apk", "unic-debug.apk", "unic-tests.apk"] if platform == "android" else [app]
            for name in files:
                (root / name).parent.mkdir(parents=True, exist_ok=True)
                (root / name).write_text(name)
                (root / name).chmod(0o755)
            subprocess.run(["bash", "-eo", "pipefail", "-c", pack], cwd=ROOT, env=env, check=True)
            outputs = dict(line.split("=", 1) for line in (root / "outputs").read_text().splitlines())
            assert outputs["artifact"] == f"mobile-build-{platform}-{source}-1"
            for attempt in ("1", "2"):
                dest = root / attempt
                dest.mkdir()
                (dest / "mobile.tar.gz").write_bytes((root / "mobile.tar.gz").read_bytes())
                env.update(RUNNER_TEMP=str(dest), GITHUB_RUN_ATTEMPT=attempt, DIGEST=outputs["digest"])
                subprocess.run(["bash", "-eo", "pipefail", "-c", verify], cwd=ROOT, env=env, check=True)
                for name in files:
                    assert (dest / name).read_text() == name and os.access(dest / name, os.X_OK)
            env["DIGEST"] = "0" * 64
            bad = subprocess.run(["bash", "-eo", "pipefail", "-c", verify], cwd=ROOT, env=env,
                                 capture_output=True, check=False)
            assert bad.returncode and b"FAILED" in bad.stdout


def main():
    workflows = ROOT / ".github/workflows"
    for path in workflows.glob("*.yml"):
        data = load_yaml(path)
        trigger = workflow_on(data)
        if "pull_request" in trigger and (trigger["pull_request"] or {}).get("types") != ["closed"]:
            assert path.name in ("pr-checks.yml", "release-checks.yml"), path
            if path.name == "release-checks.yml":
                for key, job in data["jobs"].items():
                    if key == "release-preview":
                        assert job["runs-on"].startswith("ubuntu-") and job["if"] == "github.event_name == 'pull_request'"
                    else:
                        assert "github.event_name != 'pull_request'" in job["if"]
    pr_checks = load_yaml(workflows / "pr-checks.yml")
    assert "merge_group" in workflow_on(pr_checks)
    assert not {"labeled", "unlabeled"}.intersection(workflow_on(pr_checks)["pull_request"]["types"])
    quick = pr_checks["jobs"]
    assert "pr_batch.py" not in json.dumps(quick) and "ci:batch-repair" not in json.dumps(quick)
    assert any("pr_quick.py" in step.get("run", "") for step in quick["quick"]["steps"])
    assert "formalcheck" not in json.dumps(quick)
    calls = {"repository_docs": "repo-docs-check", "react": "react-doctor", "docs_site": "docs-check"}
    assert set(quick) == {"quick", "lint", "schema_check", *calls}
    for key, job in quick.items():
        assert "needs" not in job and "if" not in job, key
        if key in calls:
            name = calls[key] + ".yml"
            assert job["uses"] == "./.github/workflows/" + name
            children = load_yaml(workflows / name)["jobs"].values()
            assert children and all(j["runs-on"].startswith("ubuntu-") for j in children)
        else:
            assert job["runs-on"].startswith("ubuntu-")
    lint = quick["lint"]["steps"]
    assert any(step.get("with", {}).get("args") == "--fast-only" for step in lint)
    assert any("golangci-lint fmt --diff" in step.get("run", "") for step in lint)
    assert any("TestReleasedSchemaSteps" in step.get("run", "") for step in quick["schema_check"]["steps"])
    workflow = load_yaml(ROOT / BATCH)
    schedules = {entry["cron"] for entry in workflow_on(workflow)["schedule"]}
    assert schedules == {"17 * * * *", "0 16 * * *"}
    assert workflow["env"]["DAILY"] == "${{ github.event_name == 'schedule' && github.event.schedule == '0 16 * * *' }}"
    alpha = load_yaml(workflows / "daily-alpha.yml")
    assert workflow_on(alpha)["schedule"] == [{"cron": "0 17 * * *"}]
    jobs = workflow["jobs"]
    lane = workflow["concurrency"]
    assert lane["queue"] == "max" and "inputs.release_source" in lane["group"]
    assert "inputs.release_intent" in lane["group"] and "ten-merged-prs" in lane["group"]
    for key in ("claim", "record", "repair"):
        assert jobs[key]["concurrency"] == {"group": "full-checks-ledger", "queue": "max"}
    for key in ("packages", "mobile", "nix", "vendor"):
        child = load_yaml(ROOT / jobs[key]["uses"])
        assert child["concurrency"]["queue"] == "max"
    repair = jobs["repair"]
    assert set(repair["needs"]) == {"claim", "record"} and "always()" in repair["if"]
    assert "needs.claim.outputs.repair == 'true'" in repair["if"] and "needs.record.result == 'failure'" in repair["if"]
    assert "github.ref == 'refs/heads/main'" in repair["if"] and "needs.claim.outputs.intent == 'full'" in repair["if"]
    assert repair["steps"][-1]["run"].endswith("pr_batch.py repair")
    assert [name for name, job in jobs.items() if job.get("permissions", {}).get("issues") == "write"] == ["repair"]
    assert set(jobs["record"]["needs"]) == set(jobs) - {"record", "repair"}
    for key in set(jobs) - {"claim", "record", "repair"}:
        if key in ("cli", "harmonyos"):
            assert jobs[key]["steps"][0]["with"]["ref"] == "${{ needs.claim.outputs.source }}"
            continue
        assert jobs[key]["with"]["source_sha"] == "${{ needs.claim.outputs.source }}"
    assert set(jobs["record"]["needs"]) - {"claim"} == MATRICES["full"]
    for key in MATRICES["full"]:
        assert jobs[key]["if"] == f"needs.claim.outputs.source != '' && contains(fromJSON(needs.claim.outputs.checks), '{key}')"
    assert jobs["formal"]["uses"] == "./.github/workflows/formal-checks.yml"
    assert jobs["full"]["with"]["acceptance"] is True
    assert jobs["record"]["steps"][-1]["env"]["CHECK_RESULTS"] == "${{ toJSON(needs) }}"
    assert jobs["mobile"]["with"]["platforms"] == "${{ needs.claim.outputs.platforms }}"
    pixels = jobs["desktop_designspec"]
    assert pixels["uses"] == "./.github/workflows/desktop-designspec.yml"
    assert pixels["with"]["full"] is True and not pixels["with"].get("receipts")
    design = load_yaml(workflows / "desktop-designspec.yml")["jobs"]
    assert design["build"]["steps"][-1]["with"]["name"] == "designspec-race-${{ inputs.source_sha }}"
    download = next(step for step in design["matrix"]["steps"]
                    if step.get("uses", "").startswith("actions/download-artifact@"))
    assert download["with"]["name"] == "${{ inputs.receipts && 'desktopui-race' || 'designspec-race' }}-${{ inputs.source_sha }}"
    formal = load_yaml(workflows / "formal-checks.yml")
    assert set(workflow_on(formal)) == {"workflow_call", "workflow_dispatch"}
    steps = formal["jobs"]["verify"]["steps"]
    checkout, = (s for s in steps if s.get("uses", "").startswith("actions/checkout@"))
    assert checkout["with"]["ref"] == "${{ inputs.source_sha || github.sha }}"
    verify, = (s for s in steps if "go run ./tools/formalcheck" in s.get("run", ""))
    # No diff filter: every registered domain must run on the claimed revision.
    assert verify["run"].strip() == "go run ./tools/formalcheck verify --affected --jobs 4"
    upload, = (s for s in steps if s.get("uses", "").startswith("actions/upload-artifact@"))
    assert upload["if"] == "always()" and upload["with"]["include-hidden-files"] is True
    assert jobs["mobile"]["with"]["packages_only"] == "${{ needs.claim.outputs.intent != 'full' }}"
    assert load_yaml(workflows / "check-mobile.yml")["jobs"]["engine"]["if"] == "${{ !inputs.packages_only }}"
    # Successful producers must survive a failed device job. No sibling platform dependency.
    mobile = load_yaml(workflows / "check-mobile.yml")["jobs"]
    assert mobile["engine"]["needs"] == "build-engine"
    assert mobile["native"]["uses"] == "./.github/workflows/mobile-native.yml"
    assert "fromJSON(inputs.platforms" in mobile["native"]["strategy"]["matrix"]["platform"]
    native = load_yaml(workflows / "mobile-native.yml")
    for workflow, job in ((native, "test"), (load_yaml(workflows / "check-mobile.yml"), "native")):
        output = workflow_on(workflow)["workflow_call"]["outputs"]["ios_pixels"]
        assert output["value"] == "${{ jobs." + job + ".outputs.ios_pixels }}"
    assert native["jobs"]["test"]["outputs"]["ios_pixels"] == "${{ steps.pixels.outputs.ios_pixels }}"
    mobile_archives(native["jobs"])
    for file in ("mobile-native", "native-desktop-target"):
        pair = load_yaml(workflows / (file + ".yml"))["jobs"]
        assert pair["test"]["needs"] == "build"
        for key, action in (("build", "upload"), ("test", "download")):
            assert any(step.get("uses", "").startswith("actions/" + action + "-artifact@")
                       for step in pair[key]["steps"])
        assert not any("xcodebuild " in step.get("run", "").replace("xcodebuild -version", "")
                       or "gradlew " in step.get("run", "")
                       for step in pair["test"]["steps"])
    full = load_yaml(workflows / "full-checks.yml")["jobs"]
    for test, build in (("test_core", "build_go"), ("compare", "build_go"), ("headless", "build_headless"),
                        ("desktop_ui_race", "build_ui"), ("desktop-e2e", "build_smoke")):
        assert build in full[test]["needs"] and build in full["report"]["needs"]
    # Check every writer, including the alternate trigger and candidate paths.
    for filename, consumers in {
        "prepare-release": ["changelog", "publish"],
        "release-on-merge": ["dispatch"],
        "release-cli": ["stage_cli", "publish"],
        "release-desktop": ["deliver"],
        "prepare-legacy-desktop-alpha": ["sign", "stage"],
        "promote": ["promote"],
        "promote-ios-stable": ["promote"],
        "release-ios": ["build", "upload"],
        "release-android": ["build"],
        "submit-ios-appstore": ["submit"],
        "submit-fdroid": ["submit"],
    }.items():
        graph = load_yaml(workflows / (filename + ".yml"))["jobs"]
        gate, = [key for key, job in graph.items() if job.get("uses") == "./.github/workflows/release-gate.yml"]
        assert graph[gate]["permissions"] == {"contents": "read", "actions": "write", "pull-requests": "read"}
        intent = graph[gate]["with"]["intent"]
        if filename == "prepare-release":
            assert intent == "${{ needs.prepare.outputs.platform }}"
        elif filename == "release-on-merge":
            assert "github.event.pull_request.head.ref" in intent
        else:
            expected = "android" if "fdroid" in filename else "cli" if filename == "promote" else next(
                p for p in ("ios", "android", "cli", "desktop") if p in filename)
            assert intent == expected
        for key in consumers:
            job = graph[key]
            assert gate in job["needs"], (filename, key)
            if "cancelled()" in job.get("if", ""):
                assert f"needs.{gate}.result == 'success'" in job["if"], (filename, key)
    with TemporaryDirectory() as temp:
        results = exercise(Path(temp))
    out = ROOT / ".build/pr-batch-e2e.json"
    out.parent.mkdir(exist_ok=True)
    out.write_text(json.dumps(results, indent=2) + "\n")
    print(f"Verified {len(results)} transitions and Linux-only PR dispatch. Evidence in {out}")


if __name__ == "__main__":
    main()
