"""Replay late reviews through the App writer and the public CLI offline."""

import json
import subprocess
import tempfile
from pathlib import Path
from unittest.mock import patch

from followup import collect
from authority import process
from devloop import BOT_ID, APP_ID


def main():
    repo = "test/repo"
    comments = []
    issues = []
    base = "repos/" + repo
    sha = "a" * 40
    after = "2026-12-15T12:00:01Z"
    merged = "2026-12-15T12:00:00Z"
    author = dict(login="coderabbitai", databaseId=136622811)
    review = dict(state="COMMENTED", submittedAt=after)
    root = dict(
        databaseId=100,
        author=author,
        originalCommit=dict(oid=sha),
        pullRequestReview=review,
        body="<!-- coderabbit-ai-generated:v1 -->\n**Major**\n@untrusted",
    )

    def thread(*, resolved=False, outdated=False, **kw):
        return dict(
            isResolved=resolved,
            isOutdated=outdated,
            comments=dict(nodes=[dict(root, **kw)]),
        )

    threads = [
        thread(resolved=True),
        thread(outdated=True),
        thread(author=dict(author, databaseId=42)),
        thread(pullRequestReview=dict(review, state="DISMISSED")),
        thread(body="informational"),
        thread(originalCommit=dict(oid="e" * 40)),
        thread(pullRequestReview=dict(review, submittedAt="2026-12-15T11:00:00Z")),
    ]
    pr = dict(mergedAt=merged, headRefOid=sha, baseRefName="main")

    hidden = [True]

    def api(*args):
        assert args[0] == "api"
        if args[1] == "graphql":
            return json.dumps(
                [
                    dict(
                        data=dict(
                            repository=dict(
                                pullRequest=dict(pr, reviewThreads=dict(nodes=rows))
                            )
                        )
                    )
                    for rows in (threads[:3], threads[3:])
                ]
            )
        if "--paginate" in args:
            endpoint = args[-1]
            if endpoint.startswith(base + "/issues?"):
                if issues and hidden:
                    hidden.pop()
                    return "[[]]"
                return json.dumps([issues])
            assert endpoint.startswith(base + "/issues/1/comments?")
            return json.dumps([comments])
        if args[1] == "-X":
            method, path = args[2:4]
            fields = {}
            for i in range(5, len(args), 2):
                k, v = args[i].split("=", 1)
                fields[k] = v
            assert method == "POST"
            if path == base + "/issues":
                assert (
                    fields["labels[]"] == "devloop"
                    and "@untrusted" not in fields["body"]
                )
                item = dict(
                    number=1,
                    created_at="2026-12-16T01:00:00Z",
                    body=fields["body"],
                    labels=[dict(name="devloop")],
                    state="open",
                    user=dict(id=BOT_ID),
                )
                issues.append(item)
                return json.dumps(item)
            if path.endswith("/comments"):
                if interrupt:
                    raise InterruptedError
                row = dict(
                    body=fields["body"],
                    user=dict(type="Bot", login="uniclipboard-devloop[bot]", id=BOT_ID),
                    performed_via_github_app=dict(id=APP_ID),
                    created_at=after,
                    updated_at=after,
                )
                comments.append(row)
                return json.dumps(row)
            assert path.endswith("/labels")
            if interrupt:
                raise InterruptedError
            issues[0]["labels"].append(dict(name=fields["labels[]"]))
            return "[]"
        assert args[1] == base + "/issues/1"
        return json.dumps(dict(issues[0], comments=len(comments)))

    with (
        patch("time.sleep"),
        patch("devloop.gh", api),
        patch("authority.gh", api),
        patch("followup.gh", api),
    ):
        collect(repo, 7, "main")
        assert not issues
        threads.append(thread())
        interrupt = True
        try:
            collect(repo, 7, "main")
        except InterruptedError:
            pass
        else:
            raise AssertionError("missing interrupted projection")
        try:
            process(
                dict(issues[0], history=[]),
                dict(
                    action="create",
                    v=1,
                    id="other",
                    revision=0,
                    data=dict(required=["other"], channels=[]),
                ),
                "owner",
                lambda *a, **kw: None,
            )
        except ValueError as error:
            assert "reserved" in str(error)
        else:
            raise AssertionError("concurrent enrollment")
        interrupt = False
        assert not hidden, "released the queue before the new issue was visible"
        threads[-1]["isResolved"] = True
        collect(repo, 7, "main")
        collect(repo, 7, "main")
        assert len(issues) == len(comments) == 1
        with tempfile.TemporaryDirectory() as tmp:
            file = Path(tmp) / "state.json"
            file.write_text(json.dumps([dict(issues[0], history=comments)]))
            cli = Path(__file__).resolve().parents[2] / "devloop"
            result = json.loads(
                subprocess.check_output([cli, "--fixture", file, "status", "1"])
            )
            assert result["state"]["phase"] == "triage" and not any(
                result["drift"].values()
            )
        issues[0]["state"] = "closed"
        threads[-1]["isResolved"] = False
        collect(repo, 7, "main")
        assert len(issues) == 1
    print(
        json.dumps(
            dict(
                managed=len(issues),
                events=len(comments),
                ignored=7,
                interruption="recovered",
            )
        )
    )


if __name__ == "__main__":
    main()
