"""Replay batched evidence publication against a disposable local bare repository."""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile

from receipts import publish


def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()


def main(root):
    repo = "example/project"
    remote = root / (repo + ".git")
    git("init", "-q", "--bare", "-b", "main", remote)
    git("init", "-q", "-b", "main", "source")
    os.chdir("source")
    git("config", "user.name", "Tester")
    git("config", "user.email", "test@example.org")
    git("remote", "add", "origin", remote)
    Path("work").write_text("base")
    Path(".gitattributes").write_text("*.json text eol=lf\n")
    git("add", "work", ".gitattributes")
    git("commit", "-qm", "test(shared): seed fixture")
    git("push", "-q", "origin", "main")
    head = git("rev-parse", "HEAD")
    Path("work").write_text("staged")
    git("add", "work")
    Path("work").write_text("unstaged")
    Path("other").write_text("untracked")

    def snapshot():
        return [
            git(*args)
            for args in (
                ("rev-parse", "HEAD"),
                ("diff",),
                ("diff", "--cached"),
                ("status", "--porcelain"),
                ("worktree", "list", "--porcelain"),
            )
        ]

    before = snapshot()
    log = root / "hooks"
    for hook in ("pre-commit", "pre-push"):
        path = Path(".git/hooks") / hook
        path.write_text(
            f'#!/bin/sh\necho {hook} >> "{log}"\n'
            f'if test -f "{root}/reject-{hook}"; then echo PRIVATE >&2; exit 1; fi\n'
        )
        path.chmod(0o755)

    def receipt(gate):
        path = root / f"gate {gate}.json"
        data = dict(
            issue=7,
            gate=gate,
            base=head,
            head=head,
            result="passed",
            harness="local",
            execution=f"run-{gate}",
            environment="fixture",
            time="2026-12-15T12:00:00Z",
            summary="extra",
        )
        path.write_bytes(
            (json.dumps(data, indent=2) + "\n")
            .replace("\n", "\r\n" if gate == 3 else "\n")
            .encode()
        )
        return path

    files = [receipt(3), receipt(2)]
    ref = "refs/heads/evidence/7"

    def reject(batch, target=repo):
        try:
            publish(target, 7, batch)
        except ValueError as error:
            assert "PRIVATE" not in str(error)
        else:
            raise AssertionError("accepted invalid publication")
        assert snapshot() == before
        assert not git("ls-remote", "origin", ref)

    wrong = root / "wrong"
    wrong.write_text(json.dumps(dict(json.loads(files[0].read_bytes()), issue=8)))
    reject([files[0], wrong])
    reject(files, "another/project")
    assert not log.exists()
    for hook in ("pre-commit", "pre-push"):
        flag = root / f"reject-{hook}"
        flag.touch()
        reject(files)
        flag.unlink()
    log.unlink()
    observations = publish(repo, 7, files)
    assert log.read_text().splitlines() == ["pre-commit", "pre-push"]
    assert publish(repo, 7, files) == observations
    assert log.read_text().splitlines() == ["pre-commit", "pre-push"]
    # Advance the remote after publish has selected its parent.
    peer = root / "peer"
    git("clone", "-q", "-b", "evidence/7", remote, peer)
    git(
        "-C",
        peer,
        "-c",
        "user.name=test",
        "-c",
        "user.email=test@example.org",
        "commit",
        "--allow-empty",
        "-qm",
        "test(shared): advance evidence",
    )
    winner = git("-C", peer, "rev-parse", "HEAD")
    hook = Path(".git/hooks/pre-commit")
    saved = hook.read_text()
    hook.write_text(
        saved
        + f'unset $(git rev-parse --local-env-vars)\ngit -C "{peer}" push -q origin HEAD\n'
    )
    files.append(receipt(4))
    try:
        publish(repo, 7, files[-1:])
    except ValueError as error:
        assert "git push" in str(error)
    else:
        raise AssertionError("overwrote concurrent evidence")
    assert git("ls-remote", "origin", ref).split()[0] == winner
    assert snapshot() == before
    hook.write_text(saved)
    log.write_text("")
    observations += publish(repo, 7, files[-1:])
    assert snapshot() == before
    assert log.read_text().splitlines() == ["pre-commit", "pre-push"]
    git("clone", "-q", remote, root / "fresh")
    os.chdir(root / "fresh")
    tip = "origin/evidence/7"
    assert git("rev-parse", tip + "^") == winner
    assert git("rev-parse", tip + "^^^") == head
    blobs = git("ls-tree", "-r", tip)
    for path, obs in zip(files, observations, strict=True):
        raw = path.read_bytes()
        data = json.loads(raw)
        assert obs == dict(
            {k: v for k, v in data.items() if k not in ("issue", "gate", "summary")},
            sha256=hashlib.sha256(raw).hexdigest(),
            blob=git("hash-object", "--no-filters", path),
        )
        assert obs["blob"] in blobs
        stored = subprocess.check_output(["git", "cat-file", "blob", obs["blob"]])
        assert stored == raw
    print(
        json.dumps(
            dict(
                ref=ref,
                batches=2,
                concurrent_retry=True,
                hooks=log.read_text().splitlines(),
                observations=observations,
            )
        )
    )


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        original = Path.cwd()
        try:
            os.chdir(tmp)
            main(Path.cwd())
        finally:
            os.chdir(original)
