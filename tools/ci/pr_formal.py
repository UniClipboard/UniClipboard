"""Export the same verified GitHub preview diff used by Linux fast checks."""
import argparse
import json
import os
from pathlib import Path

from pr_changes import read_event


if __name__ == "__main__":
    pr = os.environ["GITHUB_EVENT_NAME"] == "pull_request"
    event = argparse.Namespace(paths=[], head=os.environ["GITHUB_SHA"], base=os.environ["BASE_SHA"],
                               pr_head=os.getenv("PR_HEAD"), changed_files=os.getenv("CHANGED_FILES"),
                               all=False, batch=False, pull_request=pr, merge_group=not pr, package_count=None)
    diff = read_event(event)
    data = dict(candidate=diff.candidate, tree=diff.tree, base=diff.base, paths=diff.paths, fallback=diff.fallback)
    Path(os.environ["RUNNER_TEMP"], "formal-event.json").write_text(json.dumps(data), encoding="utf-8")
