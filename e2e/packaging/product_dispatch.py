#!/usr/bin/env python3
"""Exercise independent package dispatch through package_channel and a disposable gh."""

import hashlib
import json
import os
import shutil
import subprocess
import sys
from dataclasses import replace
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch
from urllib.parse import unquote

ROOT = Path(__file__).resolve().parents[2]
REPO = "UniClipboard/UniClipboard"
PREFIX = "repos/" + REPO
RUN_ID = "321"
SOURCE = "a" * 40
DESKTOP = "Advance and verify Desktop channel / deliver"
CLI = "Publish CLI to npm"


def copr_cases(work):
    sys.path[:0] = [str(ROOT / "tools/release"), str(ROOT / "tools/ci")]
    import package_channel as channel
    import pr_batch
    from pr_changes import load_yaml

    jobs = load_yaml(ROOT / ".github/workflows/release-copr.yml")["jobs"]
    hotfix = channel.COPR_HOTFIXES["52071877294"]
    checks = {
        "packages": "package-acceptance",
        "nix": "check-nix",
        "vendor": "check-nix-vendor",
    }
    release = jobs["release"]
    assert set(release["needs"]) == set(checks)
    for key, workflow in checks.items():
        assert jobs[key]["uses"] == f"./.github/workflows/{workflow}.yml"
        assert jobs[key]["with"] == {"source_sha": hotfix.source}
        assert jobs[key]["if"] == (
            "inputs.publish && inputs.release_run_id == '52071877294' && "
            "inputs.release_run_attempt == '1' && github.repository == "
            "'UniClipboard/UniClipboard' && github.ref == 'refs/heads/main'"
        )
    assert release["env"]["COPR_CHECK_SOURCE"] == hotfix.source
    assert release["env"]["COPR_CHECK_RESULTS"] == " ".join(
        "${{ needs." + key + ".result }}" for key in checks
    )
    steps = release["steps"]
    [submit] = [
        i for i, step in enumerate(steps) if "copr-cli build" in step.get("run", "")
    ]
    before = steps[submit - 1]
    assert (
        before["if"] == steps[submit]["if"] == "steps.release.outputs.publish == 'true'"
    )
    assert 'check-current --track "$RELEASE_TRACK"' in before["run"]
    assert '--channel copr --run-id "$RELEASE_RUN"' in before["run"]
    assert before["env"]["RELEASE_RUN"] == "${{ inputs.release_run_id }}"
    yield {
        "case": "COPR checks bind source and recheck before submission",
        "passed": True,
    }

    # Use the disposable catalogue and ledger. No workflow or registry writes.
    manifest = work / "desktop-delivery-promote-1/catalogue/release-manifest.json"
    fixture = replace(hotfix, manifest=channel.cli.digest(manifest))
    env = {
        "GITHUB_EVENT_NAME": "workflow_dispatch",
        "GITHUB_REPOSITORY": REPO,
        "GITHUB_REF": "refs/heads/main",
        "GITHUB_WORKFLOW_REF": f"{REPO}/.github/workflows/release-copr.yml@refs/heads/main",
        "COPR_CHECK_SOURCE": hotfix.source,
        "COPR_CHECK_RESULTS": "success success success",
    }
    clear = {"completed": 1}
    recheck = [
        "package_channel.py",
        "check-current",
        "--channel",
        "copr",
        "--run-id",
        "52071877294",
        "--track",
        "stable",
        "--manifest",
        str(manifest),
    ]
    with (
        patch.dict(os.environ, env),
        patch.object(sys, "argv", recheck),
        patch.object(pr_batch, "read", return_value=(None, clear)),
        patch.object(channel, "check_current") as feed,
    ):
        try:
            channel.main()
        except ValueError as exc:
            assert "missing verified 2.8.1" in str(exc)
        else:
            raise AssertionError("unreviewed COPR catalogue reached submission")
        feed.assert_not_called()
    yield {"case": "COPR pre-submit rejects a different catalogue", "passed": True}

    for case, change, state, expected in (
        ("all three passed", {}, clear, True),
        ("missing ledger", {}, {}, False),
        ("unresolved batch", {}, {"active": {"status": "failure"}}, False),
        ("wrong source", {"COPR_CHECK_SOURCE": SOURCE}, clear, False),
        ("wrong workflow", {"GITHUB_WORKFLOW_REF": "other"}, clear, False),
        ("wrong branch", {"GITHUB_REF": "refs/heads/topic"}, clear, False),
        (
            "package skipped",
            {"COPR_CHECK_RESULTS": "skipped success success"},
            clear,
            False,
        ),
        ("Nix failed", {"COPR_CHECK_RESULTS": "success failure success"}, clear, False),
        (
            "vendor cancelled",
            {"COPR_CHECK_RESULTS": "success success cancelled"},
            clear,
            False,
        ),
    ):
        with (
            patch.dict(os.environ, env | change),
            patch.dict(channel.COPR_HOTFIXES, {"52071877294": fixture}),
            patch.object(pr_batch, "read", return_value=(None, state)),
        ):
            try:
                channel.require_copr_281_gate("stable", manifest)
                accepted = True
            except ValueError:
                accepted = False
        yield {"case": "COPR maintenance gate " + case, "passed": accepted == expected}


def aur_cases(work):
    from pr_changes import load_yaml

    workflow = load_yaml(ROOT / ".github/workflows/release-aur.yml")
    job = workflow["jobs"]["release"]
    strategy = job["strategy"]
    if strategy["fail-fast"] or strategy["matrix"]["package"] != (
        """${{ fromJSON(inputs.binary_only && '["binary"]' || inputs.source_only && '["source"]' || '["binary","source"]') }}"""
    ):
        raise ValueError("AUR jobs must run independently with binary-only recovery")
    steps = job["steps"]
    lab = work / "aur"
    lab.mkdir()
    # Run the actual build commands. Only the container boundary is replaced.
    helper = Path("tools/release/build-aur-source.sh")
    (lab / helper).parent.mkdir(parents=True)
    (lab / helper).symlink_to(ROOT / helper)
    for command in ("cp", "mkdir", "bash", "grep", "sed", "mv"):
        (lab / command).symlink_to(shutil.which(command))
    docker = lab / "docker"
    docker.write_text("""#!/bin/sh
case "$*" in
  *aur-build:/work*)
    cp dist/aur-build/PKGBUILD observed
    cp observed dist/aur-build/.SRCINFO
    exit "${SOURCE_RESULT:-4}" ;;
  *aur-binary:/work*) exit 0 ;;
  *) exit 2 ;;
esac
""")
    docker.chmod(0o755)
    for package, recipe, code in (
        ("source", "uniclipboard-git", 4),
        ("binary", "uniclipboard-official-bin", 0),
    ):
        folder = lab / "dist/channel/aur" / recipe
        folder.mkdir(parents=True)
        (folder / "PKGBUILD").write_text("source=('git+fixture#branch=main')\n")
        guard = f"matrix.package == '{package}'"
        [build] = [s for s in steps if s.get("if") == guard and "run" in s]
        [publish] = [
            s
            for s in steps
            if s.get("run") == f"bash tools/release/package-aur.sh {recipe}"
        ]
        flags = "inputs.publish && "
        if package == "binary":
            flags += "inputs.publish_binary && "
        if (
            publish["if"]
            != guard + " && " + flags + "steps.release.outputs.publish == 'true'"
        ):
            raise ValueError(
                "AUR publication must require verified Stable and explicit opt-in"
            )
        result = subprocess.run(
            ["/bin/bash", "-eo", "pipefail", "-c", build["run"]],
            cwd=lab,
            env=dict(PATH=str(lab), BUILD_SOURCE=SOURCE),
            timeout=10,
        )
        yield dict(
            case=f"AUR {package} with source failure", passed=result.returncode == code
        )

        if package == "source":
            for rolling, valid in [(False, True), (True, True), (False, False)]:
                observed = lab / "observed"
                observed.unlink(missing_ok=True)
                if not valid:
                    (folder / "PKGBUILD").write_text(
                        "source=('git+fixture#branch=other')\n"
                    )
                preview = subprocess.run(
                    ["/bin/bash", "-eo", "pipefail", "-c", build["run"]],
                    cwd=lab,
                    env=dict(
                        PATH=str(lab),
                        BUILD_SOURCE=SOURCE,
                        ROLLING=str(rolling).lower(),
                        SOURCE_RESULT="0",
                    ),
                    timeout=10,
                )
                if valid:
                    assert (
                        preview.returncode == 0
                        and "#commit=" + SOURCE in observed.read_text()
                    )
                    expected = "#branch=main" if rolling else "#commit=" + SOURCE
                    for name in ["PKGBUILD", ".SRCINFO"]:
                        assert expected in (lab / "dist/aur-build" / name).read_text()
                else:
                    assert preview.returncode != 0 and not observed.exists()
                yield dict(
                    case=f"AUR pinned build rolling={rolling} valid={valid}",
                    passed=True,
                )


def dispatch_cases(work):
    sys.path.insert(0, str(ROOT / "tools/ci"))
    from pr_changes import load_yaml

    workflow = load_yaml(ROOT / ".github/workflows/dispatch-package-releases.yml")
    dispatch = workflow["jobs"]["dispatch"]
    channels = dispatch["strategy"]["matrix"]["channel"]
    expected = "homebrew-tap homebrew-cask scoop chocolatey winget aur pacman copr snap nix flatpak"
    if sorted(channels) != sorted(expected.split()):
        raise ValueError("unexpected dispatch channels")
    [step] = dispatch["steps"]
    bindings = {
        "DEFAULT_BRANCH": "${{ github.event.repository.default_branch }}",
        "RELEASE_RUN": "${{ inputs.release_run_id }}",
        "RELEASE_ATTEMPT": "${{ inputs.release_run_attempt }}",
        "PACKAGE_CHANNEL": "${{ matrix.channel }}",
        "GH_TOKEN": "${{ github.token }}",
    }
    if step["env"] != bindings:
        raise ValueError("unexpected dispatch input bindings")

    # Only the fixture gh and its interpreter are on PATH. Inherit no credentials.
    bin_dir = work / "dispatch-bin"
    bin_dir.mkdir()
    (bin_dir / "gh").symlink_to(work / "gh")
    (bin_dir / "python3").symlink_to(sys.executable)
    log = work / "dispatch.jsonl"
    for index, channel in enumerate(channels + ["aur"]):
        log.write_text("")
        reject = index == len(channels)
        env = dict(
            PATH=str(bin_dir),
            HOME=str(work),
            GH_TOKEN="fixture-only",
            GITHUB_REPOSITORY="fixture/project",
            DEFAULT_BRANCH="fixture-branch",
            RELEASE_RUN=RUN_ID,
            RELEASE_ATTEMPT="2",
            PACKAGE_CHANNEL=channel,
            PRODUCT_DISPATCH_FIXTURE=str(work),
            REJECT_DISPATCH=str(int(reject)),
        )
        result = subprocess.run(
            ["/bin/bash", "-eo", "pipefail", "-c", step["run"]],
            cwd=work,
            env=env,
            capture_output=True,
            text=True,
            timeout=10,
        )
        if reject:
            yield dict(case="propagate gh failure", passed=result.returncode == 42)
            continue
        args = [
            "workflow",
            "run",
            f"release-{channel}.yml",
            "--repo",
            "fixture/project",
            "--ref",
            "fixture-branch",
            "-f",
            f"release_run_id={RUN_ID}",
            "-f",
            "release_run_attempt=2",
            "-f",
            "publish=true",
        ]
        if channel == "aur":
            args.extend(["-f", "publish_binary=true"])
        calls = [json.loads(line) for line in log.read_text().splitlines()]
        yield dict(
            case=f"dispatch {channel}",
            passed=result.returncode == 0 and calls == [args],
            output=calls,
            stderr=result.stderr,
        )


def save(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, indent=2) + "\n")
    return hashlib.sha256(path.read_bytes()).hexdigest()


def gh(args):
    work = Path(os.environ["PRODUCT_DISPATCH_FIXTURE"])
    if args[:2] == ["workflow", "run"]:
        if os.environ["REJECT_DISPATCH"] == "1":
            raise SystemExit(42)
        with (work / "dispatch.jsonl").open("a") as output:
            print(json.dumps(args), file=output)
        return
    scenario = json.loads((work / "scenario.json").read_text())
    if args[0] == "api":
        paginated = args[1:3] == ["--paginate", "--slurp"]
        route = args[-1] if paginated else args[1]
        route = route.removeprefix("https://api.github.com/").removeprefix("/")
        attempts = f"{PREFIX}/actions/runs/{scenario.get('run_id', RUN_ID)}/attempts/"
        if route.startswith(attempts):
            attempt, separator, resource = route.removeprefix(attempts).partition("/")
            if attempt not in {"1", "2"}:
                raise ValueError("unexpected fixture API attempt: " + route)
            if paginated and resource == "jobs?per_page=100":
                jobs = [
                    job
                    for job in scenario["jobs"]
                    if job["run_attempt"] == int(attempt)
                ]
                result = [{"total_count": len(jobs), "jobs": jobs}]
            elif not separator and args[2:] == ["--method", "GET"]:
                result = {
                    "id": int(scenario.get("run_id", RUN_ID)),
                    "run_attempt": int(attempt),
                    "repository": {"full_name": REPO},
                    "path": ".github/workflows/" + scenario.get("workflow", "publish-desktop.yml") + "@main",
                    "event": "workflow_dispatch",
                    "head_repository": {"full_name": REPO},
                    "head_branch": scenario["branch"],
                    "status": "in_progress",
                    "conclusion": None,
                }
            else:
                raise ValueError("unexpected fixture API route: " + route)
        elif "/git/ref/tags/" in route:
            result = {"object": {"type": "commit", "sha": SOURCE}}
        elif "/releases/tags/" in route:
            tag = unquote(route.split("/releases/tags/", 1)[1])
            [result] = [
                release
                for release in json.loads((work / "releases.json").read_text())
                if release["tag_name"] == tag
            ]
        elif route == PREFIX:
            result = {"default_branch": "main"}
        else:
            raise ValueError("unexpected fixture API route: " + route)
        print(json.dumps(result))
        return
    destination = Path(args[args.index("--dir") + 1])
    destination.mkdir(parents=True, exist_ok=True)
    if args[:2] == ["run", "download"]:
        name = args[args.index("--name") + 1]
        shutil.copytree(work / name, destination, dirs_exist_ok=True)
    elif args[:2] == ["release", "download"]:
        name = args[args.index("--pattern") + 1]
        tag = args[2]
        source = (
            work / "desktop-delivery-promote-1/catalogue"
            if tag.startswith("desktop/")
            else work / "cli"
        )
        shutil.copyfile(source / name, destination / name)
    else:
        raise ValueError("unexpected fixture command: " + str(args))


def job(name, attempt, conclusion, execution):
    return {
        "name": name,
        "run_attempt": attempt,
        "conclusion": conclusion,
        "started_at": f"2026-01-01T00:{execution:02d}:00Z",
        "completed_at": f"2026-01-01T00:{execution:02d}:30Z",
    }


def assets(work):
    target_dir = work / "desktop-delivery-promote-1/catalogue"
    target_dir.mkdir(parents=True)
    windows = []
    for arch in ("amd64", "arm64"):
        executable = target_dir / f"fixture-windows-{arch}-setup.exe"
        executable.write_bytes(arch.encode())
        windows.append(
            dict(
                target=f"windows-{arch}",
                format="setup.exe",
                file=executable.name,
                size=executable.stat().st_size,
                sha256=hashlib.sha256(executable.read_bytes()).hexdigest(),
            )
        )
    digest = save(
        target_dir / "release-manifest.json",
        dict(
            product="desktop",
            version="2.0.0",
            build_number=6,
            source_sha=SOURCE,
            development=False,
            source_clean=True,
            cli_manifest_sha256="b" * 64,
            artifacts=windows,
        ),
    )
    save(
        target_dir.parent / "promotion.json",
        dict(
            channel="desktop/alpha",
            status="promoted",
            fixture=False,
            manifest_sha256=digest,
        ),
    )
    cli_dir = work / "cli"
    cli_dir.mkdir()
    targets = ["darwin-arm64", "darwin-amd64"]
    packages = []
    for target, suffix in zip(targets, ("darwin-arm64", "darwin-x64"), strict=True):
        file = cli_dir / f"cli-{suffix}.tgz"
        file.write_bytes(target.encode())
        packages.append(
            dict(
                name="@uniclipboard/cli-" + suffix,
                target=target,
                file=file.name,
                sha256=hashlib.sha256(file.read_bytes()).hexdigest(),
                version="2.0.0-build.5",
            )
        )
    packages.append(dict(name="@uniclipboard/cli", version="2.0.0-build.5"))
    cli_digest = save(
        cli_dir / "release-manifest.json",
        dict(
            schema=1,
            product="cli",
            version="2.0.0",
            build_number=5,
            npm_version="2.0.0-build.5",
            source_sha=SOURCE,
            source_clean=True,
            targets=targets,
            packages=packages,
        ),
    )
    save(
        work / "cli-publication-receipt-1/publication.json",
        dict(
            product="cli",
            version="2.0.0",
            build_number=5,
            channel="alpha",
            status="available",
            manifest_sha256=cli_digest,
            fixture=False,
        ),
    )
    save(
        work / "releases.json",
        [
            {
                "tag_name": tag,
                "draft": False,
                "prerelease": True,
                "published_at": "2026-01-01T00:00:00Z",
                "assets": [
                    dict(
                        name=file.name,
                        size=file.stat().st_size,
                        digest="sha256:"
                        + hashlib.sha256(file.read_bytes()).hexdigest(),
                    )
                    for file in directory.iterdir()
                ],
            }
            for tag, directory in (
                ("desktop/v2.0.0-build.6", target_dir),
                ("cli/v2.0.0-build.5", cli_dir),
            )
        ],
    )


def main():
    output = ROOT / ".cache/product-dispatch-e2e"
    output.mkdir(parents=True, exist_ok=True)
    results = []
    with TemporaryDirectory(prefix="unic-product-dispatch-") as temp:
        work = Path(temp)
        fake_gh = work / "gh"
        shutil.copyfile(__file__, fake_gh)
        fake_gh.chmod(0o755)
        assets(work)
        env = dict(
            os.environ,
            PRODUCT_DISPATCH_FIXTURE=temp,
            GH_TOKEN="fixture-only",
            PATH=temp + os.pathsep + os.environ["PATH"],
        )
        desktop = job(DESKTOP, 1, "success", 1)
        cli = job(CLI, 1, "success", 2)
        for name, operation, workflow, branch, jobs, expected in (
            (
                "independent Desktop release",
                "select",
                "publish-desktop.yml",
                "main",
                [desktop],
                "tag=desktop/v2.0.0-build.6",
            ),
            (
                "historical Desktop retry after npm failed with copied rerun job",
                "select",
                "release-cli.yml",
                "main",
                [desktop, dict(desktop, run_attempt=2), job(CLI, 2, "failure", 4)],
                "tag=desktop/v2.0.0-build.6",
            ),
            (
                "formula while desktop failed with copied rerun job",
                "prepare-formula",
                "release-cli.yml",
                "main",
                [cli, dict(cli, run_attempt=2), job(DESKTOP, 2, "failure", 4)],
                "tag=cli/v2.0.0-build.5",
            ),
            (
                "reject a failed newer desktop attempt",
                "select",
                "publish-desktop.yml",
                "main",
                [desktop, job(DESKTOP, 2, "failure", 4)],
                "joint=false",
            ),
            ("CLI alone cannot authorize Desktop", "select", "release-cli.yml", "main", [cli], "joint=false"),
            ("reject Desktop as CLI source", "prepare-formula", "publish-desktop.yml", "main", [cli], None),
            ("reject unexpected source branch", "select", "publish-desktop.yml", "topic", [desktop], None),
        ):
            save(work / "scenario.json", dict(branch=branch, jobs=jobs, workflow=workflow))
            result_path = work / "result.env"
            result_path.unlink(missing_ok=True)
            result = subprocess.run(
                [
                    sys.executable,
                    str(ROOT / "tools/release/package_channel.py"),
                    operation,
                    "--run-id",
                    RUN_ID,
                    "--attempt",
                    "2",
                    "--github-output",
                    str(result_path),
                    "--output",
                    str(work / "formula"),
                ],
                env=env,
                cwd=ROOT,
                capture_output=True,
                text=True,
                timeout=20,
            )
            value = result_path.read_text() if result_path.exists() else ""
            passed = (
                result.returncode != 0 and "default branch" in result.stderr
                if expected is None
                else result.returncode == 0 and expected in value
            )
            results.append(
                dict(case=name, passed=passed, output=value, stderr=result.stderr)
            )
        # A reviewed run ID alone must never grant publication authority.
        hotfix = "49728111263"
        for operation, channel, run_id, attempt, error in (
            ("prepare", "copr", RUN_ID, "1", "default branch"),
            ("prepare", "copr", hotfix, "2", "unreviewed COPR hotfix attempt"),
            ("prepare", "copr", hotfix, "1", "untrusted COPR hotfix run"),
            ("prepare", "snap", hotfix, "1", "default branch"),
            ("select", "copr", hotfix, "1", "default branch"),
            ("prepare", "copr", "52071877294", "2", "unreviewed COPR hotfix attempt"),
            ("prepare", "copr", "52071877294", "1", "untrusted COPR hotfix run"),
            ("prepare", "snap", "52071877294", "1", "default branch"),
            ("select", "copr", "52071877294", "1", "default branch"),
        ):
            save(
                work / "scenario.json",
                dict(run_id=run_id, branch="topic", jobs=[desktop]),
            )
            rejected = work / "rejected.env"
            result = subprocess.run(
                [
                    sys.executable,
                    str(ROOT / "tools/release/package_channel.py"),
                    operation,
                    "--run-id",
                    run_id,
                    "--attempt",
                    attempt,
                    "--channel",
                    channel,
                    "--github-output",
                    str(rejected),
                ],
                env=env,
                cwd=ROOT,
                capture_output=True,
                text=True,
                timeout=20,
            )
            results.append(
                dict(
                    case=f"reject {operation} {channel} {run_id}/{attempt} on topic",
                    passed=result.returncode != 0
                    and error in result.stderr
                    and not rejected.exists(),
                    stderr=result.stderr,
                )
            )
        # A publish request on a verified Alpha promotion may render a Windows
        # package, but must not authorize a Community Repository push.
        save(work / "scenario.json", dict(branch="main", jobs=[desktop]))
        result_path = work / "choco.env"
        output_dir = work / "choco"
        result = subprocess.run(
            [
                sys.executable,
                str(ROOT / "tools/release/package_channel.py"),
                "prepare",
                "--run-id",
                RUN_ID,
                "--attempt",
                "2",
                "--channel",
                "chocolatey",
                "--output",
                str(output_dir),
                "--github-output",
                str(result_path),
                "--publish",
            ],
            env=env,
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=20,
        )
        value = result_path.read_text() if result_path.exists() else ""
        results.append(
            dict(
                case="Chocolatey Alpha remains a preview even with publish requested",
                passed=result.returncode == 0
                and {"track=alpha", "publish=false"} <= set(value.splitlines())
                and (output_dir / "chocolatey/uniclipboard.nuspec").is_file(),
                output=value,
                stderr=result.stderr,
            )
        )
        # Stop before any remote write and record which preflight the publish
        # script actually invoked for each product.
        fake_python = work / "python3"
        fake_python.write_text('#!/bin/sh\nprintf "%s\\n" "$2"\nexit 75\n')
        fake_python.chmod(0o755)
        for product, expected in (
            ("desktop", "check-current"),
            ("cli", "check-cli-current"),
        ):
            result = subprocess.run(
                [
                    "bash",
                    "tools/release/package-github.sh",
                    "push",
                    "UniClipboard/homebrew-tap",
                    "Fixture",
                ],
                env=dict(env, PACKAGE_PRODUCT=product),
                cwd=ROOT,
                capture_output=True,
                text=True,
                timeout=10,
            )
            results.append(
                dict(
                    case=f"{product} tap push selects its own preflight",
                    passed=result.returncode == 75
                    and result.stdout.strip() == expected,
                    output=result.stdout,
                    stderr=result.stderr,
                )
            )
        results.extend(dispatch_cases(work))
        results.extend(copr_cases(work))
        results.extend(aur_cases(work))
        from aur_recovery import cases, resume_cases, preparation_cases, proposal_cases

        results.extend(cases(work))
        results.extend(resume_cases(work))
        results.extend(preparation_cases(work))
        results.extend(proposal_cases(work))
    passed = all(result["passed"] for result in results)
    report = output / "report.json"
    digest = save(
        report,
        dict(
            scope="disposable project release and artifact processes",
            passed=passed,
            cases=results,
        ),
    )
    (output / "SHA256SUMS").write_text(f"{digest}  {report.name}\n")
    print(report)
    return 0 if passed else 1


if __name__ == "__main__":
    if Path(sys.argv[0]).name == "gh":
        gh(sys.argv[1:])
    else:
        raise SystemExit(main())
