"""Recover only a deferred AUR source job for the currently selected Stable build."""

import re
import sys
from joint_plan import API, GitHub, PREFIX, REPO, PUBLIC, desktop, cli


def main(identity):
    if not cli.NPM_BUILD.fullmatch(identity):
        raise ValueError("invalid Stable identity")
    github = GitHub(API)
    states = []
    for state in ("waiting", "published"):
        result = github.api(
            "GET",
            f"{PREFIX}/actions/artifacts?name=aur-{state}-{identity}&per_page=100",
        )
        for item in result["artifacts"]:
            run = item["workflow_run"]
            if not item["expired"] and run["head_branch"] == "main":
                states.append((item["id"], state, run["id"]))
    for _, state, run_id in sorted(states, reverse=True):
        run = github.api("GET", f"{PREFIX}/actions/runs/{run_id}")
        if (
            run["event"],
            run["head_branch"],
            run["path"],
            run["head_repository"]["full_name"],
        ) != ("workflow_dispatch", "main", ".github/workflows/release-aur.yml", REPO):
            continue
        if state == "published":
            return
        match = re.fullmatch(
            r"AUR source from joint release ([1-9][0-9]*)/([1-9][0-9]*)",
            run["display_title"],
        )
        if not match:
            raise ValueError("unrecognized AUR release binding")
        active = github.api(
            "GET",
            f"{PREFIX}/actions/workflows/release-aur.yml/runs?event=workflow_dispatch&branch=main&per_page=100",
        )
        for other in active["workflow_runs"]:
            if (
                other["status"] == "completed"
                or other["display_title"] != run["display_title"]
            ):
                continue
            jobs = github.api(
                "GET", f"{PREFIX}/actions/runs/{other['id']}/jobs?per_page=100"
            )["jobs"]
            sources = [j for j in jobs if j["name"] == "release (source)"]
            # A workflow queued behind this one may not have jobs yet.
            if any(j["status"] != "completed" for j in sources) or (
                not sources
                and other["status"] in {"pending", "queued", "requested", "waiting"}
            ):
                print("AUR source delivery already queued or running")
                return
        # The normal release action re-verifies the original attempt, Stable
        # receipt, public feed and asset hashes before any AUR write.
        print(
            cli.run(
                [
                    "gh",
                    "workflow",
                    "run",
                    "release-aur.yml",
                    "--ref",
                    "main",
                    "-f",
                    f"release_run_id={match[1]}",
                    "-f",
                    f"release_run_attempt={match[2]}",
                    "-f",
                    "publish=true",
                    "-f",
                    "source_only=true",
                ]
            )
        )
        return


if __name__ == "__main__":
    feed = (
        desktop.request(PUBLIC, "/v1/desktop/stable.json")
        if len(sys.argv) == 1
        else None
    )
    main(
        sys.argv[1]
        if feed is None
        else f"{feed['version']}-build.{feed['buildNumber']}"
    )
