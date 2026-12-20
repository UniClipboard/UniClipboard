#!/usr/bin/env python3
"""Exercise the release-to-GitLab submission through an isolated HTTP service."""

import argparse
import base64
import json
import os
from pathlib import Path
import subprocess
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, unquote, urlsplit

from ruamel.yaml import YAML

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/release"))
import fdroid_submit as submission  # noqa: E402


SOURCE = "a" * 40
BASE = "b" * 40
FORK_ID = 42
TARGET_ID = 36528
VERSION = "3.4.0"
RECIPE = (ROOT / submission.TEMPLATE_PATH).read_text(encoding="utf-8")


class Fixture:
    def __init__(self):
        self.build = 228
        self.preview = False
        self.source_mismatch = False
        self.before_mr_failure = False
        self.upstream = None
        self.branches = {}
        self.requests = []
        self.commits = 0
        self.mrs = []

    def respond(self, method, raw_path, body):
        parsed = urlsplit(raw_path)
        path = unquote(parsed.path)
        query = parse_qs(parsed.query)
        self.requests.append((method, path))
        if path.startswith("/github/"):
            return self.github(path)
        if path == "/projects/fdroid/fdroiddata":
            return 200, {"id": TARGET_ID, "default_branch": "master"}
        if path == f"/projects/{FORK_ID}":
            return 200, {"id": FORK_ID, "visibility": "public", "forked_from_project": {"id": TARGET_ID}}
        prefix, route = path.removeprefix("/projects/").split("/", maxsplit=1)
        project = int(prefix)
        if route == "merge_requests":
            if method == "GET":
                assert project == TARGET_ID
                return 200, [
                    mr for mr in self.mrs
                    if (not query.get("source_branch") or mr["source_branch"] in query["source_branch"])
                    and (not query.get("state") or mr["state"] in query["state"])
                ]
            assert project == FORK_ID and body["target_project_id"] == TARGET_ID
            assert body["target_branch"] == "master" and body["source_branch"] in self.branches
            if self.before_mr_failure:
                self.before_mr_failure = False
                return 503, {}
            mr = dict(body, source_project_id=FORK_ID, state="opened",
                      web_url=f"https://gitlab.com/fdroid/fdroiddata/-/merge_requests/{len(self.mrs) + 1}")
            self.mrs.append(mr)
            return 201, mr
        if route == "repository/branches/master":
            assert project == TARGET_ID
            return 200, {"commit": {"id": BASE}}
        if route.startswith("repository/branches/"):
            branch = route.rsplit("/", 1)[1]
            if branch in self.branches:
                return 200, {"commit": {"id": branch}}
            return 404, {}
        if route == f"repository/files/{submission.METADATA_PATH}":
            content = self.upstream if project == TARGET_ID else self.branches.get(query["ref"][0])
            if content is None:
                return 404, {}
            return 200, {"content": base64.b64encode(content.encode()).decode(), "encoding": "base64"}
        if route == "repository/commits":
            assert method == "POST" and project == FORK_ID
            assert (body["start_project"], body["start_sha"]) == (TARGET_ID, BASE)
            branch = body["branch"]
            assert branch not in self.branches and len(body["actions"]) == 1
            action = body["actions"][0]
            assert action["file_path"] == submission.METADATA_PATH
            assert action["action"] == ("create" if self.upstream is None else "update")
            self.branches[branch] = action["content"]
            self.commits += 1
            return 201, {"id": branch}
        if route == "repository/compare":
            assert int(query["from_project_id"][0]) == TARGET_ID and query["from"][0] == BASE
            return 200, {
                "compare_timeout": False, "commits": [{"id": query["to"][0]}],
                "diffs": [{"old_path": submission.METADATA_PATH, "new_path": submission.METADATA_PATH}],
            }
        raise AssertionError((method, path))

    def github(self, path):
        tag = f"android/v{VERSION}-build.{self.build}"
        if path.endswith("/releases/tags/" + tag):
            return 200, {
                "tag_name": tag, "draft": False, "prerelease": self.preview,
                "assets": [{"name": "candidate.json", "id": 1}, {"name": "UniClipboard.apk", "size": 42}],
            }
        if path.endswith("/releases/assets/1"):
            return 200, {
                "schema": 1, "platform": "android", "format": "apk", "version": VERSION,
                "application_id": submission.PACKAGE_ID, "architecture": "arm64-v8a",
                "build_number": self.build, "source_sha": SOURCE, "source_clean": True,
                "artifact": {"name": "UniClipboard.apk", "bytes": 42, "sha256": "c" * 64},
            }
        if path.endswith("/git/ref/tags/" + tag):
            return 200, {"ref": f"refs/tags/{tag}", "object": {
                "type": "commit", "sha": BASE if self.source_mismatch else SOURCE,
            }}
        if path.endswith("/contents/" + submission.TEMPLATE_PATH):
            if self.build == 228:
                # Published tags can place output last, as in build 254.
                lines = RECIPE.splitlines(keepends=True)
                output = next(line for line in lines if line.startswith("    output:"))
                lines.remove(output)
                lines.insert(next(i for i, line in enumerate(lines) if line.startswith("    ndk:")) + 1, output)
                return 200, "".join(lines)
            return 200, RECIPE
        raise AssertionError(path)


def exercise(fixture, base):
    command = (
        f"import sys; sys.path.insert(0, {str(ROOT / 'tools/release')!r}); "
        "import fdroid_submit as s; base = sys.argv.pop(1); "
        "s.GITHUB_API = base + '/github'; s.GITLAB_API = base + '/projects'; "
        "raise SystemExit(s.main())"
    )
    env = dict(os.environ, GH_TOKEN="fixture-github", FDROID_GITLAB_TOKEN="fixture-gitlab",
               FDROID_GITLAB_FORK_ID=str(FORK_ID))
    env.pop("GITHUB_STEP_SUMMARY", None)
    summary = {}

    def run(name, expected, *, success=True):
        result = subprocess.run(
            [sys.executable, "-B", "-c", command, base, f"android/v{VERSION}-build.{fixture.build}"],
            capture_output=True, text=True, env=env, timeout=25,
        )
        output = result.stdout + result.stderr
        assert (result.returncode == 0) == success and expected in output, output
        summary[name] = output.strip()

    fixture.preview = True
    run("prerelease", "requires a published Android stable release", success=False)
    fixture.preview = False
    fixture.source_mismatch = True
    run("source_mismatch", "point to different source commits", success=False)
    assert all(path.startswith("/github/") for _method, path in fixture.requests)
    fixture.source_mismatch = False

    run("initial_submission", "F-Droid merge request submitted")
    assert fixture.commits == len(fixture.mrs) == 1
    assert fixture.mrs[0]["title"] == submission.NEW_APP_TITLE
    run("initial_retry", "F-Droid merge request already exists")
    assert fixture.commits == len(fixture.mrs) == 1
    initial_branch = fixture.mrs[0]["source_branch"]
    initial_recipe = fixture.branches[initial_branch]
    assert initial_recipe.index("    output: ") < initial_recipe.index("    rm:")
    assert all(line == line.rstrip() for line in initial_recipe.splitlines())
    assert "\n\nAutoUpdateMode:" in initial_recipe
    fixture.branches[initial_branch] = initial_recipe.replace(SOURCE, BASE)
    run("existing_request_changed", "Review the existing F-Droid merge request", success=False)
    assert fixture.commits == len(fixture.mrs) == 1
    fixture.branches[initial_branch] = initial_recipe

    fixture.build = 229
    run("earlier_open_request", "earlier F-Droid submission is awaiting review", success=False)
    assert fixture.commits == len(fixture.mrs) == 1
    fixture.mrs[0]["state"] = "merged"
    reviewed = fixture.branches[fixture.mrs[0]["source_branch"]].replace(f"{submission.REPO}.git", submission.REPO)
    fixture.upstream = "# Maintainer comment\n" + reviewed

    fixture.before_mr_failure = True
    run("partial_failure", "HTTP 503", success=False)
    assert fixture.commits == 2 and len(fixture.mrs) == 1
    run("update_retry", "F-Droid merge request submitted")
    assert fixture.commits == len(fixture.mrs) == 2
    updated = fixture.branches[fixture.mrs[1]["source_branch"]]
    metadata = YAML(typ="safe").load(updated)
    assert "\n\n  - versionName:" in updated
    assert "\n\nAutoUpdateMode:" in updated
    assert updated.startswith("# Maintainer comment\n")
    assert metadata["Repo"] == f"https://github.com/{submission.REPO}"
    assert [row["versionCode"] for row in metadata["Builds"]] == [228, 229]
    assert metadata["CurrentVersionCode"] == 229
    assert all(row["commit"] == SOURCE for row in metadata["Builds"])
    assert fixture.mrs[1]["title"] == "Update UniClipboard to 3.4.0 (229)"
    return summary


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--receipt", type=Path, required=True)
    args = parser.parse_args()
    fixture = Fixture()

    class Handler(BaseHTTPRequestHandler):
        def response(self):
            size = int(self.headers.get("Content-Length", 0))
            body = json.loads(self.rfile.read(size)) if size else None
            status, value = fixture.respond(self.command, self.path, body)
            payload = value.encode() if isinstance(value, str) else json.dumps(value).encode()
            self.send_response(status)
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)

        do_GET = do_POST = response

        def log_message(self, *_):
            pass

    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            receipt = exercise(fixture, f"http://127.0.0.1:{server.server_port}")
        finally:
            server.shutdown()
            worker.join()
    args.receipt.parent.mkdir(parents=True, exist_ok=True)
    args.receipt.write_text(json.dumps(receipt, indent=2) + "\n", encoding="utf-8")
    print(f"F-Droid submission E2E passed ({len(receipt)} scenarios)")


if __name__ == "__main__":
    main()
