#!/usr/bin/env python3
"""Run the Issue Bus scanner against reproducible GitHub CLI responses."""

import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path


def fixture_issue(number, pr, label="status:ready-for-test", command=None, association="MEMBER"):
    marker = json.dumps({"v": 1, "state": "pr_opened", "owner": "lody:test", "pr": pr})
    comments = [{"createdAt": "2026-12-08T10:00:00Z", "body": f"<!-- unic-bus: {marker} -->"}]
    if command:
        comments.append({
            "createdAt": "2026-12-08T11:00:00Z",
            "body": command,
            "authorAssociation": association,
        })
    return {"number": number, "labels": [{"name": "bug"}, {"name": label}], "comments": comments}


CASES = {
    "managed": (fixture_issue(11, 111, "devloop"), "skip"),
    "merged_ready_for_test": (fixture_issue(1, 101), "skip"),
    "merged_verified": (fixture_issue(2, 102, "status:verified"), "skip"),
    "closed_unmerged": (fixture_issue(3, 103), "linked_pr_closed_unmerged"),
    "open_outside_list": (fixture_issue(4, 104), "skip"),
    "unavailable_pr": (fixture_issue(5, 105), "skip"),
    "replacement_open": (fixture_issue(6, 106), "skip"),
    "maintainer_resume": (fixture_issue(7, 107, command="/resume"), "requeued_by_command"),
    "maintainer_requeue": (fixture_issue(8, 108, command="/requeue"), "requeued_by_command"),
    "untrusted_requeue": (fixture_issue(9, 109, command="/requeue", association="NONE"), "skip"),
    "open_in_list": (fixture_issue(10, 110), "skip"),
}


def fake_gh(args):
    command = args[:2]
    if command == ["issue", "list"]:
        response = [issue for issue, _ in CASES.values()]
    elif command == ["pr", "list"] and args[2:4] == ["--state", "open"]:
        response = [{"number": 206, "body": "Fixes #6"}, {"number": 110}]
    elif command == ["pr", "view"] and args[3:] == ["--json", "state", "--repo", "test/unic"]:
        with Path(__file__).with_name("lookups").open("a") as log:
            log.write(args[2] + "\n")
        states = {"101": "MERGED", "102": "MERGED", "103": "CLOSED", "104": "OPEN", "109": "MERGED"}
        if args[2] == "105":
            sys.exit("PR unavailable")
        response = {"state": states[args[2]]}
    else:
        sys.exit(f"Unexpected gh command: {args}")
    print(json.dumps(response))


def main():
    scanner = Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else Path(__file__).with_name("issuebus.py")
    with tempfile.TemporaryDirectory() as directory:
        gh = Path(directory) / "gh"
        shutil.copyfile(__file__, gh)
        gh.chmod(0o700)
        result = subprocess.run(
            [sys.executable, str(scanner), "scan", "--repo", "test/unic", "--include-skipped"],
            env={**os.environ, "PATH": f"{directory}{os.pathsep}{os.environ['PATH']}"},
            capture_output=True,
            text=True,
        )
        log = gh.with_name("lookups")
        lookups = log.read_text().splitlines() if log.exists() else []
    if result.returncode:
        sys.exit(result.stderr or result.stdout)

    scan = json.loads(result.stdout)
    by_number = {issue["number"]: issue for issue in scan["claim_ready"] + scan["skipped"]}
    receipt = {}
    for case, (issue, expected) in CASES.items():
        observed = by_number[issue["number"]]
        expected_action = "skip" if expected == "skip" else "claim_ready"
        receipt[case] = {
            "action": observed["action"],
            "reason": observed["reason"],
            "passed": observed["action"] == expected_action
            and (expected_action == "skip" or observed["reason"] == expected),
        }
    receipt["lookups"] = {
        "prs": lookups,
        "passed": lookups == ["101", "103", "104", "105", "109"],
    }
    print(json.dumps(receipt, indent=2))
    return 0 if all(case["passed"] for case in receipt.values()) else 1


if __name__ == "__main__":
    if Path(sys.argv[0]).name == "gh":
        fake_gh(sys.argv[1:])
    else:
        sys.exit(main())
