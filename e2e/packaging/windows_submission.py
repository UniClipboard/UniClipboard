"""Replay Windows package submission against disposable GitHub repositories."""

import base64
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
from urllib.parse import urlsplit

root = Path(os.environ["FIXTURE_DIR"])
fork = root / "fork.git"
upstream = root / "upstream"
state = root / "open-pr"
branch = "uniclipboard-2.5.0-build.8"


def git(repo, *args, data=None):
    return (
        subprocess.check_output(["git", "-C", repo, *args], input=data, timeout=10)
        .decode()
        .strip()
    )


def api():
    args = sys.argv
    url = urlsplit(args[2])
    method = args[args.index("--method") + 1]
    body = (
        json.loads(Path(args[args.index("--input") + 1]).read_text())
        if "--input" in args
        else {}
    )
    _, _, owner, name, *parts = (
        url.path.split("/") if url.path.startswith("/repos/") else ["", "", "", ""]
    )
    if url.path == "/user":
        return {"login": "release"}
    repo = fork if owner == "release" else upstream
    parent = "ScoopInstaller/Extras" if name == "Extras" else "microsoft/winget-pkgs"
    path = "/".join(parts)
    if not path:
        return {
            "parent": {"full_name": parent},
            "default_branch": "master",
            "full_name": f"{owner}/{name}",
        }
    if path == "pulls":
        if method == "GET":
            return [json.loads(state.read_text())] if state.exists() else []
        assert (
            not state.exists()
            and body["head"] == "release:" + branch
            and body["base"] == "master"
        )
        if os.getenv("STOP_BEFORE_PR"):
            sys.exit("HTTP 403: PR refused")
        pr = {
            "html_url": "https://example.test/pull/1",
            "state": "open",
            "head": {
                "sha": git(fork, "rev-parse", branch),
                "ref": branch,
                "repo": {"full_name": "release/" + name},
            },
            "base": {"ref": "master"},
        }
        state.write_text(json.dumps(pr))
        return pr
    if path.startswith("contents/"):
        ref = url.query.removeprefix("ref=")
        f = path.removeprefix("contents/")
        if subprocess.run(
            ["git", "-C", repo, "cat-file", "-e", f"{ref}:{f}"],
            stderr=subprocess.DEVNULL,
        ).returncode:
            sys.exit("HTTP 404: missing")
        return {
            "content": base64.b64encode(
                subprocess.check_output(["git", "-C", repo, "show", f"{ref}:{f}"])
            ).decode()
        }
    if path.startswith("commits/"):
        sha = git(repo, "rev-parse", parts[1])
        return {
            "sha": sha,
            "commit": {"tree": {"sha": git(repo, "rev-parse", sha + "^{tree}")}},
            "parents": [
                {"sha": p} for p in git(repo, "show", "-s", "--format=%P", sha).split()
            ],
            "files": [
                {"filename": f}
                for f in git(
                    repo, "diff-tree", "--no-commit-id", "--name-only", "-r", sha
                ).splitlines()
            ],
        }
    if path == "git/ref/heads/" + branch:
        result = subprocess.run(
            ["git", "-C", fork, "rev-parse", "--verify", "refs/heads/" + branch],
            capture_output=True,
            text=True,
        )
        if result.returncode:
            sys.exit("HTTP 404: missing")
        return {"object": {"sha": result.stdout.strip()}}
    if path.startswith("compare/"):
        old, new = parts[-1].split("...")
        status = subprocess.run(
            ["git", "-C", upstream, "merge-base", "--is-ancestor", old, new]
        ).returncode
        return {"status": "diverged" if status else "ahead"}
    assert repo == fork and method == "POST", (path, method)
    if path == "git/trees":
        os.environ["GIT_INDEX_FILE"] = str(root / "index")
        git(fork, "read-tree", body["base_tree"])
        for item in body["tree"]:
            blob = git(
                fork, "hash-object", "-w", "--stdin", data=item["content"].encode()
            )
            git(
                fork,
                "update-index",
                "--add",
                "--cacheinfo",
                item["mode"],
                blob,
                item["path"],
            )
        return {"sha": git(fork, "write-tree")}
    if path == "git/commits":
        return {
            "sha": git(
                fork,
                "commit-tree",
                body["tree"],
                "-p",
                body["parents"][0],
                "-m",
                body["message"],
            )
        }
    assert path == "git/refs" and body["ref"] == "refs/heads/" + branch
    git(fork, "update-ref", body["ref"], body["sha"], "0" * 40)
    return {"object": {"sha": body["sha"]}}


def exercise():
    repo = Path(__file__).resolve().parents[2]
    shutil.copy(repo / "tools/release/windows_submission.py", root)
    (root / "package_channel.py").write_text(
        "def check_current(track, manifest):\n    assert track=='stable' and manifest['build_number']==8\n"
    )
    (root / "bin/gh").write_text(
        f'#!/bin/sh\nexec "{sys.executable}" "{Path(__file__).resolve()}" "$@"\n'
    )
    os.environ.update(
        PYTHONPATH=str(repo / "tools/release"),
        GIT_AUTHOR_NAME="test",
        GIT_COMMITTER_NAME="test",
        GIT_AUTHOR_EMAIL="test@example.test",
        GIT_COMMITTER_EMAIL="test@example.test",
    )
    (root / "bin/git").symlink_to(shutil.which("git"))
    git(fork, "fetch", str(upstream), "master")
    original = git(fork, "rev-parse", "master")
    out = root / "dist/channel"
    out.mkdir(parents=True)
    (out / "release-manifest.json").write_text('{"version":"2.5.0","build_number":8}')
    for channel in ("scoop", "winget"):
        git(fork, "update-ref", "-d", "refs/heads/" + branch)
        state.unlink(missing_ok=True)
        directory = out / channel
        directory.mkdir()
        if channel == "scoop":
            (directory / "uniclipboard.json").write_text(
                '{"version":"2.5.0.8","architecture":{}}'
            )
        else:
            for suffix in (".yaml", ".installer.yaml", ".locale.en-US.yaml"):
                (directory / ("UniClipboard.UniClipboard" + suffix)).write_text(
                    '{"PackageVersion":"2.5.0.8"}'
                )

        def submit(**env):
            return subprocess.run(
                [sys.executable, "windows_submission.py", channel],
                cwd=root,
                env=dict(
                    {
                        key: os.environ[key]
                        for key in (
                            "FIXTURE_DIR",
                            "PACKAGE_FORK",
                            "PYTHONPATH",
                            "GIT_AUTHOR_NAME",
                            "GIT_AUTHOR_EMAIL",
                            "GIT_COMMITTER_NAME",
                            "GIT_COMMITTER_EMAIL",
                        )
                    },
                    PATH=str(root / "bin"),
                    HOME=str(root),
                    **env,
                ),
                timeout=30,
                capture_output=True,
                text=True,
            )

        stopped = submit(STOP_BEFORE_PR="1")
        assert stopped.returncode and "403" in stopped.stderr, stopped.stderr
        head = git(fork, "rev-parse", branch)
        assert git(fork, "rev-parse", branch + "^") == git(
            upstream, "rev-parse", "HEAD"
        )
        assert git(fork, "rev-parse", "master") == original
        diff = git(
            fork, "diff-tree", "--no-commit-id", "--name-only", "-r", branch
        ).splitlines()
        expected = (
            ["bucket/uniclipboard.json"]
            if channel == "scoop"
            else sorted(
                "manifests/u/UniClipboard/UniClipboard/2.5.0.8/" + p.name
                for p in directory.iterdir()
            )
        )
        assert diff == expected, diff
        for _ in range(2):
            result = submit()
            assert result.returncode == 0, result.stderr
            assert git(fork, "rev-parse", branch) == head and state.exists()
        file = next(directory.iterdir())
        file.write_text(file.read_text().replace("}", ', "conflict":true}', 1))
        assert submit().returncode and git(fork, "rev-parse", branch) == head
        print(
            channel,
            "diverged fork, workflow drift, interrupted PR, replay and conflict passed",
        )


if __name__ == "__main__":
    if len(sys.argv) > 1:
        print(json.dumps(api()))
    else:
        exercise()
