"""Run the public CLI from two clean exports against the same issue history."""

import json
from pathlib import Path
import subprocess
import tempfile
import sys
from devloop import MARKER


def fixture(events, number=1):
    return dict(
        number=number,
        labels=[dict(name="devloop"), dict(name="bug")],
        state="open",
        history=[
            dict(
                user=dict(login="github-actions[bot]"),
                created_at="t",
                updated_at="t",
                body=MARKER + json.dumps(dict(event, issue=number)) + " -->",
            )
            for event in events
        ],
    )


def main():
    root = Path(__file__).resolve().parents[2]
    events = json.loads(
        subprocess.check_output(
            [sys.executable, "-B", str(root / "tools/issuebus/devloop_e2e.py")]
        )
    )["release"]
    snapshot = json.dumps([fixture(events[:7]), fixture(events[:18], 2)])
    with tempfile.TemporaryDirectory() as folder:
        path = Path(folder) / "issues.json"
        path.write_text(snapshot)
        tree = subprocess.check_output(
            ["git", "write-tree"], cwd=root, text=True
        ).strip()

        def run(name):
            dest = Path(folder) / name
            dest.mkdir()
            subprocess.run(
                ["git", "checkout-index", "--all", "--prefix", str(dest) + "/"],
                cwd=root,
                check=True,
            )

            def cli(*args):
                return json.loads(
                    subprocess.check_output(
                        ["./devloop", "--fixture", str(path), *args], cwd=dest
                    )
                )

            assert cli("next", "1") == ["claim"]
            assert cli("next", "2") == ["publish"]
            assert [i["number"] for i in cli("scan")] == [1]
            assert cli("reconcile", "1") == dict(
                add=["status:ready"], remove=[], closure=False
            )
            assert path.read_text() == snapshot
            return cli("status", "2")

        first = run("a")
        assert first == run("b")
        print(json.dumps(dict(tree=tree, result=first), sort_keys=True))


if __name__ == "__main__":
    main()
