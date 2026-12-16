"""Transfer a checkpoint between two local clones using an isolated bare remote."""

import json
from pathlib import Path
import subprocess
import tempfile
from recovery_e2e import fixture
from lifecycle import transition


def main():
    cli = Path(__file__).resolve().parents[2] / "devloop"
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)

        def git(cwd, *args):
            return subprocess.check_output(["git", *args], cwd=cwd, text=True).strip()

        git(root, "init", "-q", "--bare", "remote")
        git(root, "clone", "-q", "remote", "a")
        a = root / "a"
        (a / "receipt").write_text("synthetic evidence")
        git(a, "add", "receipt")
        git(
            a,
            "-c",
            "user.email=test@example.org",
            "-c",
            "user.name=test",
            "commit",
            "-qm",
            "checkpoint",
        )
        head = git(a, "rev-parse", "HEAD")
        blob = git(a, "rev-parse", "HEAD:receipt")
        git(a, "push", "-q", "origin", "HEAD")
        git(root, "clone", "-q", "remote", "b")
        b = root / "b"
        events = []

        def send(action, actor="a", **data):
            req = dict(
                v=1,
                id=str(len(events)),
                at="2026-12-15T00:00:00Z",
                revision=len(events),
                actor=actor,
                action=action,
                data=data,
            )
            state = transition(events, req)
            events.append(req)
            return state

        send("create", required=["work"], channels=[])
        send("ready")
        send("claim")
        try:
            send("handoff", generation=1, head=head, blob="")
        except ValueError:
            pass
        else:
            raise AssertionError
        send("handoff", generation=1, head=head, blob=blob)
        path = root / "issues.json"

        def read(rows, success=True):
            path.write_text(json.dumps(rows))
            result = subprocess.run(
                [cli, "--fixture", path, "status", "1"],
                cwd=b,
                capture_output=True,
                text=True,
            )
            assert (result.returncode == 0) == success
            return json.loads(result.stdout)

        report = read([fixture(events)])
        assert report["actions"] == ["resume"]
        saved = report["state"]["checkpoint"]
        assert git(b, "rev-parse", saved["head"] + ":receipt") == saved["blob"]
        assert send("resume", "b", head=head)["generation"] == 2
        events[0]["data"]["dependencies"] = [2]
        child = fixture(events[:1], 2)
        assert read([fixture(events[:2]), child], False)["error"] == "dependency cycle"
        events[0]["data"]["dependencies"] = []
        assert (
            read(
                [
                    fixture(events[:2], 2),
                    fixture(
                        [
                            dict(
                                events[0],
                                data=dict(events[0]["data"], dependencies=[2]),
                            ),
                            events[1],
                        ]
                    ),
                ]
            )["actions"]
            == []
        )
        print(json.dumps(saved))


if __name__ == "__main__":
    main()
