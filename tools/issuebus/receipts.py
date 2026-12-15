"""Publish immutable gate receipts on the issue's evidence branch."""

import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

from lifecycle import GATES, RESULTS, parse_rfc3339, require, sha, string


def git(*args, cwd=None):
    env = os.environ.copy()
    for key in ("GIT_INDEX_FILE", "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR"):
        env.pop(key, None)
    result = subprocess.run(["git", *args], cwd=cwd, capture_output=True, env=env)
    require(result.returncode == 0, f"git {args[0]} failed")
    return result.stdout.decode().strip()


def observation(number, raw):
    data = json.loads(raw)
    require(
        isinstance(data, dict)
        and type(data.get("issue")) is int
        and data["issue"] == number,
        "wrong receipt issue",
    )
    gate = data.get("gate")
    require(type(gate) is int and gate in GATES.values(), "invalid gate")
    sha(data.get("head"))
    sha(data.get("base"))
    fields = ["environment", "execution", "harness", "time"]
    if data.get("result") == "skipped":
        fields.extend(["policy", "reason"])
    require(
        all(string(data.get(k)) for k in fields) and parse_rfc3339(data["time"]),
        "invalid execution details",
    )
    require(string(data.get("result")) and data["result"] in RESULTS, "invalid result")
    return {k: data[k] for k in [*fields, "head", "base", "result"]}


def publish(repo: str, number: int, files: list[Path]) -> list[dict]:
    require(type(number) is int and number > 0 and files, "missing issue or receipts")
    require(re.fullmatch(r"[\w.-]+/[\w.-]+", repo), "invalid repository")
    observations = []
    batch = {}
    for file in files:
        raw = file.read_bytes()
        obs = observation(number, raw)
        digest = hashlib.sha256(raw).hexdigest()
        blob = hashlib.sha1(b"blob %d\0" % len(raw) + raw).hexdigest()
        observations.append(dict(obs, sha256=digest, blob=blob))
        batch[f"docs/exec/{number}/{digest}.json"] = (raw, blob)

    # Reject a fork or a separate push target before sending any evidence.
    url = git("remote", "get-url", "--all", "origin")
    require(
        url == git("remote", "get-url", "--push", "--all", "origin")
        and "\n" not in url,
        "ambiguous origin",
    )
    target = url.rstrip("/").removesuffix(".git").casefold()
    slug = repo.casefold()
    require(
        target
        in {
            prefix + slug
            for prefix in (
                "https://github.com/",
                "git@github.com:",
                "ssh://git@github.com/",
            )
        }
        or (Path(url).is_absolute() and target.endswith("/" + slug)),
        "origin does not match repository",
    )

    ref = f"refs/heads/evidence/{number}"
    main = "refs/heads/main"
    refs = {
        name: oid
        for oid, name in (
            line.split() for line in git("ls-remote", "origin", ref, main).splitlines()
        )
    }
    parent = refs.get(ref) or refs.get(main)
    require(parent, "missing evidence base")
    git("fetch", "--no-tags", "--no-write-fetch-head", "origin", parent)

    def stored(commit):
        rows = git("ls-tree", "--full-tree", "-r", commit, "--", *batch).splitlines()
        names = set()
        for row in rows:
            meta, name = row.split("\t")
            require(meta == "100644 blob " + batch[name][1], "receipt conflict")
            names.add(name)
        return names

    changed = batch.keys() - stored(parent)
    if not changed and ref in refs:
        return observations
    with tempfile.TemporaryDirectory() as tmp:
        tree = Path(tmp) / "evidence"
        git("worktree", "add", "--detach", tree, parent)
        try:
            for name in changed:
                path = tree / name
                require(path.resolve() == tree.resolve() / name, "unsafe receipt path")
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(batch[name][0])
                # Bind the committed bytes to the supplied receipt, including CRLF.
                blob = git("hash-object", "-w", "--no-filters", name, cwd=tree)
                require(blob == batch[name][1], "changed receipt")
                git(
                    "update-index",
                    "--add",
                    "--cacheinfo",
                    f"100644,{blob},{name}",
                    cwd=tree,
                )
            if changed:
                git(
                    "commit",
                    "-m",
                    f"docs(shared): record gate evidence for issue {number}",
                    "-m",
                    "Docs-Verified: docs/architecture/overview.md",
                    cwd=tree,
                )
                require(
                    stored(git("rev-parse", "HEAD", cwd=tree)) == batch.keys(),
                    "missing receipt",
                )
            git("push", "origin", "HEAD:" + ref, cwd=tree)
        finally:
            git("worktree", "remove", "--force", tree)
    return observations
