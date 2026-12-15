"""Exercise the actual CLI against a recording GitHub transport."""

import json
import os
from pathlib import Path
import subprocess
import tempfile


def main():
    with tempfile.TemporaryDirectory() as work:
        root = Path(work)
        log = root / "posts"
        gh = root / "gh"
        gh.write_text(
            """#!/usr/bin/env python3
import json, os, sys
assert sys.argv[1:] == ['api', '--method', 'POST', 'repos/test/repo/issues', '--input', '-']
data = json.load(sys.stdin)
with open(os.environ['POSTS'], 'a') as f:
    print(json.dumps(data), file=f)
names = data['labels'] if not os.environ.get('DROP') else ['bug']
print(json.dumps(dict(number=42, html_url='https://github.com/test/repo/issues/42',
                      labels=[dict(name=n) for n in names])))
"""
        )
        gh.chmod(0o700)
        path = root / "issue.json"

        def run(*args, ok=True, drop=""):
            result = subprocess.run(
                ["./devloop", *args],
                capture_output=True,
                text=True,
                env=dict(
                    os.environ,
                    PATH=work + os.pathsep + os.environ["PATH"],
                    POSTS=str(log),
                    DROP=drop,
                ),
            )
            assert (result.returncode == 0) == ok, result
            return json.loads(result.stdout)

        template = run("create", "--template")
        assert template == json.loads(
            Path("tools/issuebus/issue-template.json").read_text()
        )
        issue = dict(
            template,
            type="bug",
            title="保留原文",
            context="Observed on macOS",
            reproduction="1. Open\n2. Paste",
            actual="literal $HOME",
            expected="原文",
            acceptance=["Preserve @file", "Keep line breaks"],
        )
        base = ["--repo", "test/repo", "create", str(path)]
        for bad in [
            template,
            dict(issue, type="status:verified"),
            dict(issue, labels=["devloop"]),
            dict(issue, reproduction=""),
            dict(issue, acceptance=[" "]),
        ]:
            path.write_text(json.dumps(bad))
            run(*base, ok=False)
        path.write_text(json.dumps(issue))
        run("--fixture", str(path), "create", str(path), ok=False)
        preview = run("create", str(path), "--dry-run")
        assert not log.exists()
        assert preview["labels"] == ["devloop", "status:triage", "bug"]
        assert (
            "literal $HOME" in preview["body"]
            and "- [ ] Preserve @file" in preview["body"]
        )
        assert run(*base)["number"] == 42
        assert json.loads(log.read_text()) == preview
        missing = run(*base, ok=False, drop="1")
        assert "42" in missing["error"] and len(log.read_text().splitlines()) == 2
        for kind in ["documentation", "enhancement"]:
            path.write_text(
                json.dumps(dict(issue, type=kind, reproduction="", actual=""))
            )
            assert run("create", str(path), "--dry-run")["labels"][-1] == kind
        print(
            json.dumps(
                dict(
                    labels=preview["labels"],
                    rejected=6,
                    posts=2,
                    retries=0,
                    preview_matches=True,
                )
            )
        )


if __name__ == "__main__":
    main()
