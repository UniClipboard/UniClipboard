"""Run the rolling lock tool with disposable CLI assets and GitHub records."""

import base64
import hashlib
import json
import shutil
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]


def cases(work):
    lab = work.resolve() / "rolling"
    lab.mkdir()
    (lab / "cat").symlink_to(shutil.which("cat"))
    config = lab / "products.toml"
    result = lab / "outputs"
    shared = lab / "shared.go"
    shared.write_text("active")
    targets = ["linux-amd64", "linux-arm64"]
    # Exercise the actual public download, manifest, target and integrity checks.
    (lab / "sitecustomize.py").write_text("""import os, urllib.request
from pathlib import Path
from urllib.parse import unquote
def download(url,timeout):
    tag,name=unquote(url).split("/")[-2:]
    return (Path(os.environ["LAB"])/tag/name).open("rb")
urllib.request.urlopen=download
""")
    for name, script in (
        ("go", 'echo "$LAB/shared.go"'),
        ("gh", 'cat "$LAB/releases"'),
    ):
        p = lab / name
        p.write_text("#!/bin/sh\n" + script + "\n")
        p.chmod(0o755)

    def build(n, compatible):
        tag = f"2.8.0-build.{n}"
        d = lab / ("v" + tag)
        d.mkdir(exist_ok=True)
        manifests = {}
        packages = []
        for target in targets:
            filename = target + ".tgz"
            data = target.encode()
            (d / filename).write_bytes(data)
            src = (
                shared.read_bytes() if compatible or target == "linux-amd64" else b"old"
            )
            manifests[target] = dict(
                acceptance=dict(native=True, alias_smoke=True, version_smoke=True),
                source_sha256={"shared.go": hashlib.sha256(src).hexdigest()},
                binaries_sha256={},
            )
            packages.append(
                dict(
                    target=target,
                    name="@uniclipboard/cli-" + target.replace("amd64", "x64"),
                    version=tag,
                    file=filename,
                    sha256=hashlib.sha256(data).hexdigest(),
                    integrity="sha512-"
                    + base64.b64encode(hashlib.sha512(data).digest()).decode(),
                    binaries_sha256={},
                )
            )
        packages.append(dict(name="@uniclipboard/cli", version=tag))
        data = json.dumps(
            dict(
                schema=1,
                product="cli",
                version="2.8.0",
                build_number=n,
                npm_version=tag,
                source_clean=True,
                targets=targets,
                target_manifests=manifests,
                packages=packages,
            )
        ).encode()
        (d / "release-manifest.json").write_bytes(data)
        return hashlib.sha256(data).hexdigest()

    old = build(2, False)
    damaged = lab / "v2.8.0-build.2/linux-arm64.tgz"
    new = build(3, True)
    latest = build(4, False)

    def metadata(number, digest):
        return f'''schema = 1
[products.desktop]
version = "2.8.0"
build_number = 5
targets = ["linux-amd64", "linux-arm64"]
cli_version = "2.8.0"
cli_build_number = {number}
cli_manifest_sha256 = "{digest}"
'''

    def run(expected, *args, number=2, digest=old):
        config.write_text(metadata(number, digest))
        result.write_text("")
        p = subprocess.run(
            [
                sys.executable,
                "-B",
                "tools/release/aur_lock.py",
                "--metadata",
                config,
                "--github-output",
                result,
                *args,
            ],
            cwd=ROOT,
            env=dict(
                HOME=str(lab),
                PATH=str(lab),
                LAB=str(lab),
                UNIC_RELEASE_SOURCE_ROOT=str(lab),
                PYTHONPATH=str(lab),
            ),
            capture_output=True,
            text=True,
            timeout=25,
        )
        passed = (
            (p.returncode == 0 and "state=" + expected in result.read_text())
            if expected
            else (p.returncode != 0 and not result.read_text())
        )
        passed &= config.read_text() == (
            metadata(3, new) if expected == "lock" else metadata(number, digest)
        )
        if not passed:
            raise RuntimeError((expected, p.stderr, result.read_text()))

    run("ready", "--discover", number=3, digest=new)
    yield dict(case="compatible Linux lock requires no candidate", passed=True)
    damaged.write_bytes(b"corrupt")
    run(None, "2.8.0-build.3", new)
    build(2, False)
    yield dict(case="source mismatch cannot mask a corrupt locked archive", passed=True)
    run("lock", "2.8.0-build.3", new)
    (lab / "releases").write_text(
        json.dumps(
            [
                [
                    dict(
                        tag_name="cli/v2.8.0-build." + str(n),
                        draft=False,
                        assets=[
                            dict(name="release-manifest.json", digest="sha256:" + sha)
                        ],
                    )
                    for n, sha in [(4, latest), (3, new)]
                ]
            ]
        )
    )
    run("lock", "--discover")
    yield dict(
        case="reuse compatible published CLI after newer ARM64 mismatch", passed=True
    )
    run("prepare", "--discover", number=3, digest=build(3, False))
    yield dict(
        case="incompatible candidates request preparation without changing metadata",
        passed=True,
    )
    build(3, True)
    run(None, "2.8.0-build.3", "a" * 64)
    file = lab / "v2.8.0-build.3/linux-arm64.tgz"
    file.write_bytes(b"corrupt")
    run(None, "--discover")
    file.unlink()
    run(None, "--discover")
    yield dict(
        case="digest, archive and transport failures cannot trigger preparation",
        passed=True,
    )


def resume_cases(work):
    lab = work / "resume"
    lab.mkdir()
    (lab / "gh").write_text("""#!/bin/sh
case "$1" in
api)
 case "$2" in
 */actions/artifacts*waiting*) echo '{"artifacts":[{"id":35,"expired":false,"workflow_run":{"id":501,"head_branch":"main"}}]}' ;;
 */actions/artifacts*published*) echo "$PUBLISHED" ;;
 */workflows/release-aur.yml/runs*) echo "$ACTIVE" ;;
 */actions/runs/502/jobs*) echo "$JOBS" ;;
 */actions/runs/501) echo "$PRODUCER" ;;
 *) exit 9 ;;
 esac ;;
workflow) echo "$*" >> "$LAB/calls" ;;
*) exit 10 ;;
esac
""")
    (lab / "gh").chmod(0o755)
    producer = dict(
        event="workflow_dispatch",
        head_branch="main",
        path=".github/workflows/release-aur.yml",
        display_title="AUR source from joint release 321/2",
        head_repository={"full_name": "UniClipboard/UniClipboard"},
    )
    for label, changes, done in [
        ("current", {}, False),
        ("binary", {}, False),
        ("mixed", {}, False),
        ("running", {}, False),
        ("superseded", {}, True),
        ("queued", {}, False),
        ("foreign", dict(path="other.yml"), False),
        (
            "invalid",
            dict(display_title="AUR source from joint release 321/2 unexpected"),
            False,
        ),
    ]:
        calls = lab / "calls"
        calls.unlink(missing_ok=True)
        p = subprocess.run(
            [sys.executable, "tools/release/aur_resume.py", "2.8.0-build.5"],
            cwd=ROOT,
            env=dict(
                HOME=str(lab),
                PATH=str(lab),
                LAB=str(lab),
                PRODUCER=json.dumps(producer | changes),
                JOBS=json.dumps(
                    dict(
                        jobs=[]
                        if label == "queued"
                        else [
                            dict(
                                name="release (source)",
                                status="completed"
                                if label == "mixed"
                                else "in_progress",
                            ),
                            dict(name="release (binary)", status="in_progress"),
                        ]
                    )
                ),
                ACTIVE=json.dumps(
                    dict(
                        workflow_runs=[
                            producer
                            | dict(
                                id=502,
                                status="in_progress"
                                if label in ("mixed", "running")
                                else "queued",
                                display_title="AUR other from joint release 321/2"
                                if label == "binary"
                                else producer["display_title"],
                            )
                        ]
                        if label in ("queued", "binary", "mixed", "running")
                        else []
                    )
                ),
                PUBLISHED=json.dumps(
                    dict(
                        artifacts=[
                            dict(
                                id=45,
                                expired=False,
                                workflow_run=dict(id=501, head_branch="main"),
                            )
                        ]
                        if done
                        else []
                    )
                ),
            ),
            capture_output=True,
            text=True,
            timeout=15,
        )
        if label in ("current", "binary", "mixed"):
            assert p.returncode == 0 and calls.read_text().splitlines() == [
                "workflow run release-aur.yml --ref main -f release_run_id=321 -f release_run_attempt=2 -f publish=true -f source_only=true"
            ], p.stderr
        else:
            assert not calls.exists() and (p.returncode != 0) == (label == "invalid"), (
                label,
                p.stderr,
            )
        yield dict(case="AUR resume " + label, passed=True)


def preparation_cases(work):
    lab = work / "preparation"
    lab.mkdir()
    (lab / "jq").symlink_to(shutil.which("jq"))
    gh = lab / "gh"
    gh.write_text("""#!/bin/sh
case "$1 $2" in
 'api '*/jobs*) printf '%s' "$JOBS" ;;
 'api '*) printf '%s' "$BUILDING" ;;
 'pr list') printf '%s' "$OPEN" ;;
 'run list') printf '%s' "$RUNNING" ;;
 'workflow run') echo "$*" >> "$LAB/calls" ;;
 *) exit 9 ;;
esac
""")
    gh.chmod(0o755)
    for label, opened, running in [
        ("new", "", ""),
        ("building", "", ""),
        ("finished", "", ""),
        ("already open", "https://example.test/pr", ""),
        ("already preparing", "", "https://example.test/run"),
    ]:
        calls = lab / "calls"
        calls.unlink(missing_ok=True)
        subprocess.run(
            ["/bin/bash", "tools/release/prepare-aur-cli.sh"],
            cwd=ROOT,
            check=True,
            timeout=10,
            env=dict(
                HOME=str(lab),
                PATH=str(lab),
                LAB=str(lab),
                JOBS=json.dumps(
                    dict(
                        jobs=[
                            dict(
                                name="Check rolling AUR lock",
                                status="completed"
                                if label == "finished"
                                else "in_progress",
                            )
                        ]
                    )
                ),
                BUILDING=json.dumps(
                    dict(
                        workflow_runs=[
                            dict(
                                status="queued",
                                head_commit=dict(
                                    message="release(cli): v2.8.0-build.4 (alpha)"
                                ),
                                id=456,
                            )
                        ]
                        if label in ("building", "finished")
                        else []
                    )
                ),
                OPEN=json.dumps(
                    [
                        dict(
                            isCrossRepository=False,
                            headRefName="release/cli-alpha-v2.8.0-build.4"
                            if opened
                            else "release/cli-alpha-v2.7.0-build.3",
                            url="open",
                        )
                    ]
                ),
                RUNNING=json.dumps(
                    [
                        dict(
                            displayTitle="prepare-release-cli-alpha-2.8.0"
                            if running
                            else "prepare-release-desktop-alpha-next",
                            status="in_progress",
                            url="run",
                        )
                    ]
                ),
                VERSION="2.8.0",
            ),
        )
        if label in ("new", "finished"):
            assert calls.read_text().splitlines() == [
                "workflow run prepare-release.yml --ref main -f platform=cli -f channel=alpha -f version=2.8.0 -f base_branch=main"
            ]
        else:
            assert not calls.exists()
        yield dict(case="AUR CLI preparation " + label, passed=True)


def proposal_cases(work):
    # The real branch and merge-tree operations run against a local bare remote.
    lab = work.resolve() / "proposal"
    lab.mkdir()
    bins = lab / "bin"
    bins.mkdir()
    for name in ("git", "jq", "make"):
        (bins / name).symlink_to(shutil.which(name))
    gh = bins / "gh"
    gh.write_text("""#!/bin/bash
set -eu
case "$1 $2" in
 'auth setup-git') ;;
 'pr list')
   if [[ -f pr ]]; then
     printf '[{"headRefOid":"%s","isCrossRepository":false,"state":"OPEN","url":"https://example.test/1"}]' "$(<pr)"
   else echo '[]'; fi ;;
 'pr create') [[ ! -f pr ]]; git rev-parse HEAD >pr ;;
 *) exit 1 ;;
esac
""")
    gh.chmod(0o755)
    env = dict(
        HOME=str(lab),
        PATH=str(bins),
        GIT_CONFIG_NOSYSTEM="1",
        GIT_ALLOW_PROTOCOL="file",
        IDENTITY="2.8.0-build.4",
        GITHUB_SERVER_URL="https://example.test",
        GITHUB_REPOSITORY="fixture/project",
        GITHUB_RUN_ID="321",
    )

    def git(*args):
        return subprocess.check_output(
            ["git", *args], cwd=lab, env=env, text=True, timeout=15
        ).strip()

    git("init", "-q", "-b", "main")
    git("init", "-q", "--bare", "origin.git")
    git("remote", "add", "origin", str(lab / "origin.git"))
    (lab / "Makefile").write_text("docs-check:\n\t@:\n")
    config = lab / "release/products.toml"
    config.parent.mkdir()
    config.write_text("old\n")
    git("add", "release/products.toml", "Makefile")
    git(
        "-c",
        "user.name=fixture",
        "-c",
        "user.email=test@example.com",
        "commit",
        "-qm",
        "initial",
    )
    base = git("rev-parse", "HEAD")
    for content, ok in [("verified", True), ("verified", True), ("conflict", False)]:
        git("switch", "-q", "--detach", base)
        config.write_text(content + "\n")
        process = subprocess.run(
            ["/bin/bash", ROOT / "tools/release/propose-aur-lock.sh"],
            env=env,
            cwd=lab,
            capture_output=True,
            text=True,
            timeout=25,
        )
        assert (process.returncode == 0) == ok, process.stderr
        assert (
            git("rev-parse", "refs/remotes/origin/automation/aur-cli-2.8.0-build.4")
            == (lab / "pr").read_text().strip()
        )
        assert git("rev-parse", "main") == base
    yield dict(
        case="AUR proposal reuses exact branch and rejects different tree", passed=True
    )
