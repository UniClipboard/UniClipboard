"""Run the public CLI from two clean exports against the same issue history."""

import json
from pathlib import Path
import subprocess
import tempfile
import sys
from devloop import MARKER
from shared import format_rfc3339, utc_now


def fixture(events, number=1):
    return dict(
        number=number,
        created_at="2026-12-16T01:00:00Z",
        labels=[dict(name="devloop"), dict(name="bug")],
        state="open",
        prs=[],
        history=[
            dict(
                user=dict(login="uniclipboard-devloop[bot]", id=369410763, type="Bot"),
                performed_via_github_app=dict(id=6231015),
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
    incompatible = fixture(events[:7], 3)
    other_os = "linux" if sys.platform != "linux" else "darwin"
    incompatible["history"][0] = fixture(
        [dict(events[0], data=dict(events[0]["data"], capabilities=[other_os]))], 3
    )["history"][0]
    expired = fixture(events[:8], 4)
    expired["history"][-1] = fixture([dict(events[7], at="2020-01-01T00:00:00Z")], 4)[
        "history"
    ][0]
    warned = fixture(
        [
            *events[:7],
            dict(events[7], at="2020-01-01T00:00:00Z"),
            dict(
                events[7],
                action="warn",
                id="warn",
                revision=8,
                at="2020-01-01T00:31:00Z",
                data=dict(generation=1),
            ),
        ],
        5,
    )
    old = [*events[:7], dict(events[7], at="2020-01-01T00:00:00Z")]
    recent = fixture(old, 6)
    recent["prs"] = [
        dict(number=42, body="Refs #6", updatedAt=format_rfc3339(utc_now()))
    ]
    candidate = [*old, dict(events[8], at="2020-01-01T00:01:00Z")]
    quiet = fixture(candidate, 7)
    quiet["prs"] = [
        dict(number=events[8]["data"]["pr"], updatedAt="2020-01-02T00:00:00Z")
    ]
    unknown = fixture(candidate, 8)
    unknown.pop("prs", None)
    snapshot = json.dumps(
        [
            fixture(events[:7]),
            fixture(events[:18], 2),
            incompatible,
            expired,
            warned,
            recent,
            quiet,
            unknown,
        ]
    )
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
            assert cli("next", "3") == []
            assert cli("status", "3")["missing_capabilities"] == [other_os]
            assert "warn" in cli("next", "4")
            assert "takeover" in cli("next", "5")
            assert "warn" not in cli("next", "6")
            assert "warn" in cli("next", "7")
            assert "warn" not in cli("next", "8")
            assert [i["number"] for i in cli("scan")] == [4, 7, 5, 1]
            assert cli("reconcile", "1") == dict(
                add=["status:ready"], remove=[], closure=False
            )
            assert path.read_text() == snapshot
            result = cli("status", "2")
            path.write_text(
                json.dumps(
                    [dict(fixture([], 9), created_at=None), *json.loads(snapshot)]
                )
            )
            mixed = subprocess.run(
                ["./devloop", "--fixture", str(path), "scan"],
                cwd=dest,
                text=True,
                capture_output=True,
                check=True,
            )
            assert [i["number"] for i in json.loads(mixed.stdout)] == [4, 7, 5, 1]
            assert json.loads(mixed.stderr) == {
                "number": 9,
                "error": "invalid creation time",
            }
            for override in (
                dict(performed_via_github_app=None),
                dict(performed_via_github_app=dict(id=99)),
                dict(user=dict(login="uniclipboard-devloop[bot]", id=99, type="Bot")),
                dict(
                    user=dict(
                        login="uniclipboard-devloop[bot]", id=369410763, type="User"
                    )
                ),
                dict(updated_at="edited"),
            ):
                invalid = fixture(events[:7])
                invalid["history"][-1].update(override)
                path.write_text(json.dumps([invalid]))
                denied = subprocess.run(
                    ["./devloop", "--fixture", str(path), "status", "1"],
                    cwd=dest,
                    capture_output=True,
                    text=True,
                )
                assert (
                    denied.returncode
                    and json.loads(denied.stdout)["error"]
                    == "ambiguous control comment"
                ), override
            normal = fixture(events[:7])
            normal["history"].append(dict(user=dict(login="reader"), body=MARKER))
            shared = fixture(events[:8])["history"][-1]
            shared.update(
                user=dict(login="github-actions[bot]", id=41898282, type="Bot"),
                performed_via_github_app=dict(id=15368),
            )
            normal["history"].append(shared)
            path.write_text(json.dumps([normal]))
            assert cli("next", "1") == ["claim"]
            path.write_text(snapshot)
            return result

        first = run("a")
        assert first == run("b")
        print(json.dumps(dict(tree=tree, result=first), sort_keys=True))


if __name__ == "__main__":
    main()
