"""Replay the repository policy through the installed CLI and DevLoop's offline GitHub driver."""

import hashlib
import json
import os
from pathlib import Path
import runpy
import shutil
import subprocess
import sys
import tempfile

if not __debug__:
    raise RuntimeError("Assertions required")

ROOT = Path(__file__).resolve().parents[2]
source = Path(sys.argv[1]).resolve()
REV = subprocess.check_output(
    ["git", "rev-parse", "HEAD"], cwd=source, text=True
).strip()
git_status = subprocess.check_output(["git", "status", "--porcelain"], cwd=source)
assert not git_status
driver = runpy.run_path(str(source / "e2e/statelog.py"))
sys.path.insert(0, str(ROOT / "tools/ci"))
from pr_changes import load_yaml  # noqa: E402

cli = shutil.which("devloop")
build = subprocess.check_output(["go", "version", "-m", cli], text=True)
assert f"vcs.revision={REV}" in build and "vcs.modified=false" in build
policy = (ROOT / ".github/devloop.yml").read_text()
legacy = policy.replace(
    "  state_log:\n    store: single_comment\n    notifications: human_only\n", ""
)
repo = "example/project"


def exercise(home, old):
    driver["write_fake_gh"](home / "gh")
    private, public = driver["gen_ed25519"](home, "state")
    _, wrong = driver["gen_ed25519"](home, "other")
    for workflow, operations in [
        ("devloop", ["transition", "integrate"]),
        ("devloop-review", ["review"]),
    ]:
        config = load_yaml(ROOT / f".github/workflows/{workflow}.yml")
        (job,) = config["jobs"].values()
        assert job["environment"] == "devloop-state"
        assert (
            job["env"]["DEVLOOP_STATE_PUBLIC_KEY"]
            == "${{ vars.DEVLOOP_STATE_PUBLIC_KEY }}"
        )
        steps = job["steps"]
        assert steps[0]["with"]["repository"] == "UniClipboard/devloop"
        assert steps[0]["with"]["ref"] == "main"
        signing = [
            step for step in steps if "DEVLOOP_STATE_PRIVATE_KEY" in step.get("env", {})
        ]
        for step in signing:
            assert (
                step["env"]["DEVLOOP_STATE_PRIVATE_KEY"]
                == "${{ secrets.DEVLOOP_STATE_PRIVATE_KEY }}"
            )
        check, *writers = signing
        assert [w["run"] for w in writers] == [
            f'"$RUNNER_TEMP/devloop" action {op}' for op in operations
        ]
        for key in (public, wrong, ""):
            result = subprocess.run(
                ["bash", "-e", "-c", check["run"]],
                cwd=home,
                timeout=5,
                env=dict(
                    PATH=os.environ["PATH"],
                    DEVLOOP_STATE_PRIVATE_KEY=private,
                    DEVLOOP_STATE_PUBLIC_KEY=key,
                ),
            )
            assert (result.returncode == 0) == (key == public)
    db = home / "state.json"
    db.write_text(
        json.dumps(
            dict(
                policy_yaml=legacy if old else policy,
                issue_artifacts={},
                issues={
                    "10": dict(
                        number=10,
                        state="open",
                        created_at="2026-12-16T08:00:00Z",
                        user=dict(login="admin", id=100),
                        labels=[dict(name="devloop")],
                        history=[],
                    )
                },
            )
        )
    )
    env = dict(
        HOME=str(home),
        PATH=f"{home}:/usr/bin:/bin",
        SL_STATE_FILE=str(db),
        REPO_NAME=repo,
        GITHUB_REPOSITORY=repo,
        DEFAULT_BRANCH="main",
        DEVLOOP_BOT_LOGIN="example-devloop[bot]",
        DEVLOOP_BOT_ID="9001",
        DEVLOOP_APP_ID="8001",
        GITHUB_ACTOR="worker",
        ISSUE="10",
    )

    def invoke(*args, key=public, request=None):
        run_env = dict(env, DEVLOOP_STATE_PUBLIC_KEY=key)
        if request:
            run_env.update(
                REQUEST=json.dumps(request), DEVLOOP_STATE_PRIVATE_KEY=private
            )
        result = subprocess.run(
            [cli, *args],
            cwd=home,
            env=run_env,
            timeout=30,
            capture_output=True,
            text=True,
        )
        assert (result.returncode == 0) == (key == public), (
            result.stdout,
            result.stderr,
        )
        return json.loads(result.stdout)

    def history():
        return json.loads(db.read_text())["issues"]["10"]["history"]

    preserved = []
    ids = []
    for revision, (action, data) in enumerate(
        [
            ("create", dict(level="L1", required=["l1"], channels=[], capabilities=[])),
            ("ready", {}),
            ("claim", dict(capabilities=[])),
            ("renew", dict(generation=1)),
            ("block", dict(reason="visual")),
        ]
    ):
        if old and revision == 2:
            preserved = history()
            assert len(preserved) == 2
            db.write_text(
                json.dumps(dict(json.loads(db.read_text()), policy_yaml=policy))
            )
        request = dict(
            v=1, id=f"event-{revision}", revision=revision, action=action, data=data
        )
        invoke("action", "transition", request=request)
        comments = history()
        ids.append([c["id"] for c in comments])
        print(action, ids[-1], flush=True)
        assert comments[: len(preserved)] == preserved
        if revision == 3:
            assert len(comments) == len(preserved) + 1 and ids[-1] == ids[-2], ids
            assert "<!-- unic-devloop-log-v1:" in comments[-1]["body"]
            if not old:
                assert ids[0] == ids[1] == ids[2]
            state = invoke("--repo", repo, "status", "10")["state"]
            assert state["revision"] == 4 and state["phase"] == "in-progress"
        if revision >= 3:
            invoke("action", "transition", request=request)
            assert history() == comments
    assert ids[-1][:-1] == ids[-2] and "blocked:visual" in comments[-1]["body"]
    assert json.loads(db.read_text())["comment_patch_count"] == 4 - len(preserved)
    state = invoke("--repo", repo, "status", "10")["state"]
    assert state["revision"] == 5 and state["blockers"] == ["visual"]
    for key, error in [
        (wrong, "invalid state log signature"),
        ("", "missing DEVLOOP_STATE_PUBLIC_KEY"),
    ]:
        assert error in invoke("--repo", repo, "status", "10", key=key)["error"]
    print(
        "PASS",
        "legacy" if old else "fresh",
        "revision=5 retry human_only wrong-key missing-key",
    )


print(REV, hashlib.sha256(policy.encode()).hexdigest(), flush=True)
for old in (False, True):
    with tempfile.TemporaryDirectory() as tmp:
        exercise(Path(tmp), old)
