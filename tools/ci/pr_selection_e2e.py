#!/usr/bin/env python3
"""Exercise real Git merge previews, Go discovery and runtime ownership without a remote."""

from datetime import datetime, timezone
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
from tempfile import TemporaryDirectory

from pr_changes import ROOT


def exercise(repo):
    env = dict(os.environ, GIT_AUTHOR_NAME="Fixture", GIT_AUTHOR_EMAIL="fixture@example.invalid",
               GIT_COMMITTER_NAME="Fixture", GIT_COMMITTER_EMAIL="fixture@example.invalid",
               GITHUB_STEP_SUMMARY="", GITHUB_RUN_ID="12", GITHUB_RUN_ATTEMPT="1")
    env.pop("GITHUB_OUTPUT", None)
    env.pop("PR_CHECKS_FULL", None)

    def git(*args):
        return subprocess.check_output(["git", *args], cwd=repo, env=env, text=True, timeout=30).strip()

    git("clone", "-q", "--local", "--shared", str(ROOT), ".")
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    git("checkout", "-q", "--detach", revision)
    # Include pending selector edits for local replay before committing them.
    capture = "tools/bench/cmd/clipboard-memory"
    for path in ("tools/ci", ".github/workflows", capture):
        shutil.copytree(ROOT / path, repo / path, dirs_exist_ok=True)
    latency = "engine/clipboard_latency_darwin_test.go"
    shutil.copyfile(ROOT / latency, repo / latency)
    # Declare new consumers in the base. The feature changes only the input.
    manifest = "tools/ci/pr_owners.json"
    owners = json.loads((repo / manifest).read_text())
    for owner in ("job:desktop-e2e", "job:headless", "job:bench_memory", "app/desktop/internal/desktopui"):
        owners[owner]["inputs"].append("tools/uipreview/plan.mjs")
    parent = "plugins/examples/settingsdemo"
    owners[parent] = {"inputs": [parent + "/cmd/schema/"]}
    # An outside test reads the entire directory even without importing Desktop.
    owners["internal/identity"]["inputs"].append("app/desktop/internal/desktopui/updatewindow/")
    owners["internal/identity"]["inputs"].append("docs/contracts/engine-contract.md")
    (repo / manifest).write_text(json.dumps(owners))
    git("add", "--", "tools/ci", ".github/workflows", latency, capture)
    base = git("commit-tree", git("write-tree"), "-p", revision, "-m", "baseline")
    git("checkout", "--detach", "-q", base)
    plan = repo.parent / "plan.json"
    # Exercise the hosted reader against offline Actions responses.
    gh = repo.parent / "gh"
    gh.write_text('#!/bin/sh\ncase "$2" in\n'
                  '*go-race-audit.yml*) cat ../audit.raw;;\n'
                  '*pr-checks.yml*) echo \'[{"total_count":0,"workflow_runs":[]}]\';;\n'
                  '*) exit 9;;\nesac\n')
    gh.chmod(0o755)
    approval = repo.parent / "audit.raw"
    now = datetime.now(timezone.utc).isoformat()
    audit = dict(id=1, run_attempt=1, event="schedule", head_sha=base, head_branch="main",
                 status="completed", conclusion="success", created_at=now, updated_at=now)
    valid = json.dumps([dict(total_count=1, workflow_runs=[audit])])
    env.update(GH_TOKEN="fixture", GITHUB_HEAD_REF="fixture", DEFAULT_BRANCH="main",
               PR_BASE_REF="main", PR_BASE_SHA=base, GITHUB_REPOSITORY="fixture/project",
               PATH=str(repo.parent) + os.pathsep + env["PATH"])
    results = {}
    schema = "app/mac/Sources/SettingsSchema/Resources/validation-cases.json"
    source = "app/desktop/internal/desktopui/view.go"

    def evaluate(name, path, wanted=(), *, replacement=None, rejected="", level=None, override=False,
                 move=None, companion=None):
        git("checkout", "--detach", "-q", base)
        file = repo / path
        if move is not None:
            if move:
                git("mv", "--", path, move)
            else:
                git("rm", "-q", "--", path)
        else:
            if replacement is None:
                replacement = file.read_text() + "\n"
            file.parent.mkdir(parents=True, exist_ok=True)
            if isinstance(replacement, bytes):
                file.write_bytes(replacement)
            else:
                file.write_text(replacement)
            git("add", "--", path)
        if companion:
            item = repo / companion
            item.write_text(item.read_text() + "\n")
            git("add", "--", companion)
        tree = git("write-tree")
        head = git("commit-tree", tree, "-p", base, "-m", "feature")
        candidate = git("commit-tree", tree, "-p", base, "-p", head, "-m", "preview")
        git("checkout", "-q", "--detach", candidate)
        python = [sys.executable, "-B"]
        build = dict(env, GOOS="linux", GOARCH="amd64", CGO_ENABLED="1", GOFLAGS="", GOENV="off",
                     PR_CHECKS_FULL="true" if override else "")
        run = subprocess.run([*python, "tools/ci/pr_changes.py", "--pull-request", "--base", base,
                              "--pr-head", head, "--head", candidate, "--changed-files", "2" if companion else "1",
                              "--plan", plan, "--discover"], env=build, cwd=repo, timeout=180,
                             capture_output=True, text=True)
        if run.returncode:
            raise AssertionError((name, run.stderr[-600:]))
        data = json.loads(plan.read_text())
        if rejected:
            if (rejected not in str(data["ownership_errors"]) or data["proposal"]["level"] != "L3"
                    or data["jobs"]["test_core"]["scope"] != "root"
                    or len(data["expected"]["core"]) != len(data["inventory"]) - 1):
                raise AssertionError((name, data["ownership_errors"]))
            results[name] = rejected
            return
        if data["ownership_errors"]:
            raise AssertionError((name, data["ownership_errors"]))
        proposed = data["proposal"]
        if name == "new-test" and any(
                data["diff"][side][path] != {"status": "A", "added": 3, "removed": 0}
                for side in ("original", "preview")):
            raise AssertionError("new test absent from the reported diff")
        if name == "new-test" and "TestAdded" not in sum(data["expected"]["core"].values(), []):
            raise AssertionError("new test absent from execution plan")
        if level and proposed["level"] != level:
            raise AssertionError((name, level, proposed["level"], proposed["reason"], data["target"]))
        if level == "L0" and (not set(data["expected"]["core"]) < set(data["baseline"])
                              or sorted(data["expected"]["core"]) != proposed["selected"]):
            raise AssertionError((name, "incremental dispatch mismatch"))
        if level and level != "L0" and sorted(data["expected"]["core"]) != data["baseline"]:
            raise AssertionError((name, "missing fallback"))
        observed = {p.split("/", 3)[-1] for p in proposed["affected"]}
        if not set(wanted) <= observed or data["candidate"] != candidate:
            raise AssertionError((name, set(wanted) - observed, proposed))
        results[name] = dict(candidate=candidate, scope=proposed["level"], affected=sorted(observed))

    evaluate("selector", "tools/ci/pr_impact.py", level="L3")
    approval.write_text(valid)
    paired = json.loads(plan.read_text())
    if not (paired["expected"]["compare"].keys() < paired["expected"]["core"].keys()
            and paired["jobs"]["compare"]["scope"] == "run"):
        raise AssertionError("missing paired run")
    evaluate("new-inventory-source", "tools/ci/testinventory/new_rule.go",
             replacement="package main\n", level="L3")
    extended = json.loads(plan.read_text())
    if not {"audit", "compare"} <= extended["expected"].keys():
        raise AssertionError("a new selector source bypassed the paired audit")
    evaluate("schema", schema, ["plugin/settings"], level="L0")
    approval.write_text(valid.replace("success", "failure"))
    evaluate("prior-failure", schema, level="L2")
    approval.write_text("")
    evaluate("missing-audit", schema, level="L2")
    approval.write_text(valid)
    about = "app/desktop/internal/desktopui/internal/settings/about.go"
    renamed = about.replace("about", "about_dialog")
    evaluate("desktop-move", about, level="L1", move=renamed)
    moved = json.loads(plan.read_text())
    if (moved["jobs"]["test_core"]["scope"] != "desktop" or moved["outputs"]["desktop_e2e"] != "true"
            or moved["jobs"]["desktop_ui_race"]["scope"] == "off"):
        raise AssertionError("incomplete Desktop coverage after source move")
    ui = next(p for p in moved["inventory"] if p.endswith("/app/desktop/internal/desktopui"))
    for shard in ("design-laws-light", "design-laws-dark", "design-other", "design-interactions",
                  "design-hover", "design-contrast-1", "design-contrast-2", "design-contrast-3"):
        tests = moved["expected"][shard]
        if set(tests) != {ui, ui + "/panel"} or not all(tests.values()):
            raise AssertionError(f"{shard} lost one of the two window entries")
    panel = "app/desktop/internal/desktopui/panel"
    evaluate("panel-move", panel + "/keys.go", [panel, "app/desktop/internal/desktopui", "job:desktop-e2e", "job:quick_panel_memory"],
             level="L1", move=panel + "/routed_keys.go")
    if json.loads(plan.read_text())["jobs"]["quick_panel_memory"]["scope"] == "off":
        raise AssertionError("panel runtime change bypassed the Windows memory gate")
    approval.write_text("")
    evaluate("move-no-audit", about, level="L2", move=renamed)
    approval.write_text(valid)
    evaluate("delete", about, level="L2", move="")
    directory = "app/desktop/internal/desktopui/updatewindow/"
    evaluate("move-outside-reader", directory + "view.go", level="L2", move=directory + "main_view.go")
    evaluate("component", "app/desktop/internal/desktopkit/actionbar.go", level="L0")
    if json.loads(plan.read_text())["outputs"]["desktop_e2e"] != "false":
        raise AssertionError("Desktop component contract changed")
    article = "docs-site/content/docs/en/core-features/quick-panel.mdx"
    contract = "docs/contracts/engine-contract.md"
    evaluate("article", article, level="L0", companion=source)
    engine = next(key for key in json.loads(plan.read_text())["inventory"] if key.endswith("/engine"))
    article_plan = json.loads(plan.read_text())
    if article_plan["engine_review"]["matches"] == (engine in article_plan["expected"]["core"]):
        raise AssertionError("Engine dispatch differs from the reviewed runtime boundary")
    # Land a new helper on the base and replay an unrelated article edit.
    # A full audit on the old source cannot certify this new runtime reader.
    previous_base = base
    helper = "internal/identity/identity_test.go"
    git("checkout", "--detach", "-q", base)
    (repo / helper).write_text((repo / helper).read_text() + "\n")
    git("add", "--", helper)
    base = git("commit-tree", git("write-tree"), "-p", base, "-m", "new upstream source")
    env["PR_BASE_SHA"] = base
    evaluate("changed-since-audit", article, ["engine"], level="L0", companion=source)
    if engine not in json.loads(plan.read_text())["expected"]["core"]:
        raise AssertionError("Engine omitted despite a newer unaudited base")
    base = previous_base
    changed = "engine/extra_test.go"
    for label, snippet in (
        ("reader", 'import "os"\nfunc external(p string) { _, _ = os.ReadFile(p) }'),
        ("process", 'import "os/exec"\nfunc external(p string) { _ = exec.Command(p) }'),
    ):
        git("checkout", "--detach", "-q", previous_base)
        (repo / changed).write_text("package engine\n" + snippet + "\n")
        git("add", "--", changed)
        base = git("commit-tree", git("write-tree"), "-p", previous_base, "-m", "new " + label)
        env["PR_BASE_SHA"] = base
        approval.write_text(valid.replace(previous_base, base))
        evaluate("base-" + label, article, ["engine"], level="L0", companion=source)
        if engine not in json.loads(plan.read_text())["expected"]["core"]:
            raise AssertionError("unreviewed Engine " + label + " escaped coverage")
    base = previous_base
    env["PR_BASE_SHA"] = base
    approval.write_text(valid)
    evaluate("article-binary", article, level="L2", replacement="a\0b", companion=source)
    evaluate("article-added", article + ".mdx", level="L2", replacement="new", companion=source)
    evaluate("document-reader", contract, ["internal/identity"], level="L0", companion=source)
    cause = next(v for k, v in json.loads(plan.read_text())["proposal"]["affected"].items()
                 if k.endswith("/internal/identity"))
    if cause != contract:
        raise AssertionError("declared document reader was lost")
    approval.write_text("")
    evaluate("article-no-audit", article, level="L2", companion=source)
    approval.write_text(valid)
    catalog = "app/desktop/e2e/CASES.md"
    evaluate("catalog-alone", catalog, level="L1", companion=source)
    evaluate("catalog-cli", "e2e/cli/CASES.md", level="L2", companion=source)
    evaluate("new-consumers", "tools/uipreview/plan.mjs", ["job:headless", "job:desktop-e2e", "job:bench_memory"])
    changed = json.loads(plan.read_text())
    if (any(changed["outputs"][job] != "true" for job in ("headless", "desktop_e2e", "desktop_ui", "unicd_memory"))
            or not {"ui-A-H", "ui-remaining", "smoke-1", "smoke-2", "smoke-3", "smoke-4"} <= changed["expected"].keys()):
        raise AssertionError("runtime owner did not reach its job or shards")
    evaluate("clipboard-latency", latency, ["job:bench_memory"])
    latency_plan = json.loads(plan.read_text())
    if latency_plan["outputs"]["unicd_memory"] != "true" or any(latency_plan["jobs"][job]["scope"] == "off" for job in ("bench_memory", "memory_platforms")):
        raise AssertionError("clipboard latency edit bypassed the service benchmark gate")
    evaluate("clipboard-with-desktop", "tools/uipreview/plan.mjs", ["job:bench_memory"], companion=source)
    if json.loads(plan.read_text())["outputs"]["unicd_memory"] != "true":
        raise AssertionError("Desktop-only memory selection hid the service benchmark gate")
    evaluate("module", "plugins/examples/texttools/go.mod", level="L3")
    module = json.loads(plan.read_text())
    if any(module["outputs"][job] != "true" for job in
           ("test", "headless", "desktop_e2e", "desktop_ui", "full_designspec", "desktop_idle_memory")):
        raise AssertionError("module change failed to widen the other jobs")
    evaluate("unresolved", "app/desktop/internal/desktopkit/asset.bin", replacement="fixture", level="L1")
    evaluate("build-tags", "app/desktop/internal/desktopkit/added_windows.go", level="L2",
             replacement="//go:build windows\n\npackage desktopkit\n")
    evaluate("override", schema, level="L3", override=True)
    evaluate("unknown", "unexpected/script", replacement="unknown", level="L3")
    evaluate("recorder", source, ["tools/uipreview/cmd/recorder"])
    for label, resource in (
        ("go-build", "plugins/examples/linkpreview/main.go"),
        ("schema-engine", "plugins/examples/linkpreview/settings.schema.json"),
        ("lua", "plugins/examples/lua/emailtag/main.lua"),
        ("image", "engine/testdata/original-image-v2/source.png"),
    ):
        wanted = ["engine", "internal/nativeboard"] if label == "image" else ["engine"]
        evaluate(label, resource, wanted, replacement=(repo / resource).read_bytes() + b"\n")
        selected = json.loads(plan.read_text())
        if (engine not in selected["expected"]["core"]
                or selected["proposal"]["affected"][engine] == "unresolved read or process"):
            raise AssertionError((label, "Engine runtime dependency masked by fallback"))
    evaluate("engine-test", "engine/lua_test.go", ["engine"])
    evaluate("unknown-reader", "engine/extra_test.go", ["engine"], replacement=(
        'package engine\nimport "os"\nfunc readExternal(p string) { _, _ = os.ReadFile(p) }\n'
    ))
    evaluate("unknown-process", "engine/extra_test.go", ["engine"], replacement=(
        'package engine\nimport "os/exec"\nfunc runExternal(p string) { _ = exec.Command(p) }\n'
    ))
    evaluate("smoke-binary", "plugins/examples/loopback/cmd/plugin/main.go", ["job:desktop-e2e"])
    evaluate("service", "app/service/cmd/unic/cli.go", ["job:headless", "job:desktop-e2e", "e2e/cli"])
    evaluate("embed", "app/desktop/internal/i18n/locales.json", ["app/desktop/build", "app/desktop/internal/i18n"])
    evaluate("new-package", "tools/newpkg/public.go", ["tools/newpkg"], replacement="package newpkg\n")
    original = (repo / manifest).read_text()
    for name, key, rejection in (
        ("orphan", "plugin/settings", "missing test owner"),
        ("resource", schema, "missing runtime input"),
        ("binary", "app/service/cmd/unicd", "missing executable"),
        ("job", "job:headless", "missing job"),
    ):
        evaluate(name, manifest, replacement=original.replace('"' + key + '"', '"' + key + '-gone"'),
                 rejected=rejection)
    evaluate("undeclared-read", "plugin/settings/read_test.go", replacement=(
        'package settings_test\nimport ("os"; "testing"; "path/filepath")\n'
        'func TestRead(t *testing.T) { _, _ = os.ReadFile(filepath.Join("..", "..", "go.mod")) }\n'
    ), rejected="read_test.go:3 declare inputs")
    evaluate("undeclared-child-read", parent + "/read_test.go", replacement=(
        'package settingsdemo\nimport ("os"; "testing")\n'
        'func TestRead(t *testing.T) { _, _ = os.ReadFile("cmd/plugin/main.go") }\n'
    ), rejected="read_test.go:3 declare inputs")
    evaluate("declared-child-directory", parent + "/read_test.go", [parent], replacement=(
        'package settingsdemo\nimport ("os"; "testing")\n'
        'func TestRead(t *testing.T) { _, _ = os.ReadDir("cmd/schema") }\n'
    ))
    evaluate("child-source", parent + "/cmd/schema/main.go", [parent], level="L0")
    evaluate("undeclared-command", "plugin/settings/exec_test.go", replacement=(
        'package settings_test\nimport ("os/exec"; "testing")\n'
        'func TestBuild(t *testing.T) { _ = exec.Command("go", "build", "../../tools/i18ncheck") }\n'
    ), rejected="exec_test.go:3 declare builds")
    evaluate("new-test", "plugin/settings/extra_test.go", ["plugin/settings"], replacement=(
        'package settings_test\nimport "testing"\nfunc TestAdded(t *testing.T) {}\n'
    ))
    evaluate("not-a-test", "plugin/settings/forgot.go", replacement=(
        'package settings\nimport "testing"\nfunc TestForgotten(t *testing.T) {}\n'
    ), rejected="use a _test.go file")
    # Break a real cross-language fixture in this checkout only. A comparison
    # that incorrectly omits the Go consumer must fail even if its own tests pass.
    evaluate("broken-schema", schema, ["plugin/settings"], replacement="{}\n")
    data = json.loads(plan.read_text())
    consumer, = [p for p in data["inventory"] if p.endswith("/plugin/settings")]
    other, = [p for p in data["inventory"] if p.endswith("/tools/uipreview/cmd/recorder")]
    # Bind subsequent native execution to this host instead of the cross-list target.
    from pr_inventory import target
    data["target"] = target()
    data["comparison"] = {"selected": [other], "excluded": [consumer]}
    data["expected"] = {"core": {p: data["inventory"][p] for p in (consumer, other)},
                        "compare": {other: data["inventory"][other]}}
    inputs = repo.parent / "receipts"
    inputs.mkdir()
    (inputs / "pr-checks-plan.json").write_text(json.dumps(data))
    evidence = ROOT / ".artifacts/0074" / revision
    output = evidence / "missed-consumer"
    for command, success in (
        (["planned", "compare", inputs, inputs / "compare.json"], True),
        (["go", "core", inputs / "core.json", consumer, other], False),
        (["report", inputs, output], False),
    ):
        run = subprocess.run([sys.executable, "-B", "tools/ci/pr_evidence.py", *command],
                             cwd=repo, env=env, text=True, capture_output=True, timeout=180)
        if (run.returncode == 0) != success:
            raise AssertionError((command, run.stderr[-500:]))
    failed = json.loads((output / "report.json").read_text())
    if (failed["comparison"]["excluded_failures"] != [consumer] or
            failed["results"]["core"]["tests"][consumer]["TestSharedVectors"] != "fail"):
        raise AssertionError("the report lost the failing resource consumer")
    evidence.mkdir(exist_ok=True, parents=True)
    (evidence / "selection-e2e.json").write_text(json.dumps(results, indent=2))
    print(f"Verified {len(results)} ownership previews in {evidence}")


if __name__ == "__main__":
    with TemporaryDirectory() as directory:
        checkout = Path(directory) / "repo"
        checkout.mkdir()
        exercise(checkout)
