#!/usr/bin/env python3
"""Prepare package channels from verified product publication jobs."""

import argparse
import json
import os
import re
import shutil
import sys
from dataclasses import dataclass
from pathlib import Path
from tempfile import TemporaryDirectory
from urllib.parse import quote

sys.dont_write_bytecode = True
import joint_plan as joint  # noqa: E402
from channels import homebrew_formula, render  # noqa: E402
from joint_plan import API, PREFIX, PUBLIC, REPO, GitHub, cli, desktop  # noqa: E402


# The destination workflow may consume only the formats it actually packages.
INPUTS = {
    "homebrew-tap": ("dmg", "darwin"),
    "homebrew-cask": ("dmg", "darwin"),
    "scoop": ("portable.zip", "windows"),
    "chocolatey": ("setup.exe", "windows"),
    "winget": ("setup.exe", "windows"),
    "aur": ("deb", "linux"),
    "pacman": ("archlinux", "linux"),
    "copr": ("rpm", "linux"),
    "snap": ("deb", "linux"),
    "nix": ("deb", "linux"),
    "flatpak": ("deb", "linux"),
}


def get_jobs(path):
    pages = json.loads(cli.run(["gh", "api", "--paginate", "--slurp", path]))
    return [job for page in pages for job in page["jobs"]]


def product_job(gh, run_id, attempt, name, *, desktop):
    # Pre-split Desktop promotions remain retryable by their original run ID.
    workflows = {".github/workflows/release-cli.yml"}
    if desktop:
        workflows.add(".github/workflows/publish-desktop.yml")
    if not all(re.fullmatch(r"[1-9][0-9]*", value) for value in (run_id, attempt)):
        raise ValueError("expected a numeric product run ID and attempt")
    run = gh.api("GET", f"{PREFIX}/actions/runs/{run_id}/attempts/{attempt}")
    default_branch = gh.api("GET", PREFIX)["default_branch"]
    if (
        run["path"].partition("@")[0] not in workflows
        or run["event"] != "workflow_dispatch"
        or run["head_repository"]["full_name"] != REPO
        or run["head_branch"] != default_branch
    ):
        raise ValueError("expected a canonical release run on the default branch")
    # The run-wide jobs listing can fail while paginating a large rerun history.
    # Read each attempt through the requested one, including artifact origins.
    matching = [
        job
        for number in range(1, int(attempt) + 1)
        for job in get_jobs(
            f"{PREFIX}/actions/runs/{run_id}/attempts/{number}/jobs?per_page=100"
        )
        if job["name"] == name and job["run_attempt"] == number
    ]
    if matching:
        newest = max(job["run_attempt"] for job in matching)
        [job] = [job for job in matching if job["run_attempt"] == newest]
        if job["conclusion"] == "success":
            # GitHub can copy a reused job into a new attempt with a new ID
            # and attempt number. Its execution timestamps still point to
            # the original job that uploaded the attempt-named artifact.
            return min(
                item["run_attempt"]
                for item in matching
                if item["conclusion"] == "success"
                and item["started_at"] == job["started_at"]
                and item["completed_at"] == job["completed_at"]
            )
    return None


def download_receipt(run_id, prefix, attempt, path):
    cli.run(
        [
            "gh",
            "run",
            "download",
            run_id,
            "--repo",
            REPO,
            "--name",
            f"{prefix}-{attempt}",
            "--dir",
            str(path),
        ]
    )


# Reviewed independently of the delivery branch. Never read trust anchors from
# dispatch inputs, a downloaded receipt or the candidate checkout.
@dataclass(frozen=True)
class CoprHotfix:
    tag: str
    source: str
    branch: str
    revision: str
    required_jobs: tuple[str, ...]
    manifest: str
    acceptance: str
    native_workflow: str
    native_runs: tuple[tuple[int, str, str], ...]


COPR_281_RUN = "52071877294"
COPR_HOTFIXES = {
    "49728111263": CoprHotfix(
        tag="desktop/v2.5.2-build.1",
        source="6e8d79cabbcc42341d42a7ecab176f19248ab399",
        branch="ci/desktop-252-independent",
        revision="a31131bba0d88eb8dc1ae406ca8954aca2ecc183",
        required_jobs=("verify_desktop",),
        manifest="e29b10d3118058d1aca30103e57776a8886996a45d740097719e504475a6cb62",
        acceptance="8a051b2d63c6657c0663f539c3119773991e8daa47aa19878dc9bf6f860458d4",
        native_workflow="desktop-252-build-1-native-acceptance",
        native_runs=(
            (49726288705, "faadd34dd7991fdf7b19e86be042432129ffef48", "failure"),
            (49726789973, "7bfa56f5417045d93ad778553aad39d7b34b7e3b", "success"),
            (49727270546, "2de186b9d2844945ecfb484fe65c828f4d28b842", "success"),
        ),
    ),
    COPR_281_RUN: CoprHotfix(
        tag="desktop/v2.8.1-build.1",
        source="4406d82e2a01e5eab45fab4ea343422c76b35cc5",
        branch="ci/desktop-281-stable",
        revision="c68f5002dc974161f35d681316b22888058c553e",
        required_jobs=(
            "Select product builds",
            "Publish CLI to npm",
            "Verify joint release and dispatch",
        ),
        manifest="2e913b5c7da843089d59becbbdfb9ee2e93cba66348e2b40bb77868335aa4324",
        acceptance="64bf7934e8f8f8ef52855da062b6af1b7bd25070493a5991a30cf952c462daec",
        native_workflow="desktop-281-build-1-native-acceptance",
        native_runs=(
            (52071153608, "73fe850c384c1b8deaa3fbd09f2bae129f06414e", "success"),
        ),
    ),
}


def reviewed_jobs(gh, run_id, sha, branch, workflow, event, conclusion):
    path = f"{PREFIX}/actions/runs/{run_id}/attempts/1"
    run = gh.api("GET", path)
    if (
        run["id"] != run_id
        or run["run_attempt"] != 1
        or run["repository"]["full_name"] != REPO
        or run["head_repository"]["full_name"] != REPO
        or run["path"] != f".github/workflows/{workflow}.yml"
        or run["head_branch"] != branch
        or run["head_sha"] != sha
        or run["event"] != event
        or run["conclusion"] != conclusion
    ):
        raise ValueError(f"untrusted COPR hotfix run: {run_id}")
    jobs = get_jobs(f"{path}/jobs?per_page=100")
    if any(
        job["run_id"] != run_id or job["run_attempt"] != 1 or job["head_sha"] != sha
        for job in jobs
    ) or len({job["name"] for job in jobs}) != len(jobs):
        raise ValueError(f"ambiguous COPR hotfix jobs: {run_id}")
    return {job["name"] for job in jobs if job["conclusion"] == "success"}


def verify_copr_hotfix(gh, hotfix, manifest, catalogue, release):
    acceptance = manifest.parent.parent / "stable-acceptance.json"
    if (
        catalogue["source_sha"] != hotfix.source
        or release["tag_name"] != hotfix.tag
        or cli.digest(manifest) != hotfix.manifest
        or cli.digest(acceptance) != hotfix.acceptance
    ):
        raise ValueError("unreviewed COPR hotfix catalogue or acceptance")
    verify_asset(release, "desktop-cli-manifest.json", catalogue["cli_manifest_sha256"])
    # The 2.5.2 receipt names replacement jobs per file. The 2.8.1 matrix
    # succeeded in a single run and records its evidence per platform.
    passed = set()
    for run_id, sha, conclusion in hotfix.native_runs:
        jobs = reviewed_jobs(
            gh,
            run_id,
            sha,
            "ci/" + hotfix.native_workflow,
            hotfix.native_workflow,
            "push",
            conclusion,
        )
        passed.update(
            (f"https://github.com/{REPO}/actions/runs/{run_id}", name) for name in jobs
        )
    evidence = {
        a["file"]: a.get("evidence", receipt["evidence"])
        for receipt in cli.read_json(acceptance).values()
        for a in receipt["artifacts"]
    }
    for asset in catalogue["artifacts"]:
        verify_asset(release, asset["file"], asset["sha256"], asset["size"])
        scope = (
            asset["format"] if asset["format"] in {"rpm", "archlinux"} else "desktop"
        )
        if (evidence[asset["file"]], f"{asset['target']} / {scope}") not in passed:
            raise ValueError("missing successful native job: " + asset["file"])


def selection(gh, run_id, attempt, path, *, copr=False):
    delivery = "Advance and verify Desktop channel / deliver"
    hotfix = COPR_HOTFIXES.get(run_id) if copr else None
    if hotfix:
        if attempt != "1":
            raise ValueError("unreviewed COPR hotfix attempt")
        jobs = reviewed_jobs(
            gh,
            int(run_id),
            hotfix.revision,
            hotfix.branch,
            "release-cli",
            "workflow_dispatch",
            "success",
        )
        if not {delivery, *hotfix.required_jobs} <= jobs:
            raise ValueError("missing successful COPR hotfix delivery")
        success = 1
    else:
        success = product_job(gh, run_id, attempt, delivery, desktop=True)
    if success is None:
        return None
    path = path / "desktop-delivery-promote"
    download_receipt(run_id, "desktop-delivery-promote", success, path)
    manifest = path / "catalogue/release-manifest.json"
    m = cli.read_json(manifest)
    digest = cli.digest(manifest)
    receipt = cli.read_json(path / "promotion.json")
    channel = receipt["channel"].removeprefix("desktop/")
    if (
        channel not in {"alpha", "stable"}
        or receipt["channel"] != f"desktop/{channel}"
        or receipt["status"] != "promoted"
        or receipt["fixture"] is not False
        or receipt["manifest_sha256"] != digest
        or m["product"] != "desktop"
        or m["development"] is not False
        or m["source_clean"] is not True
    ):
        raise ValueError("invalid production Desktop promotion receipt")
    tag = "desktop/v" + cli.identity(m)
    joint.check_product_ref(gh, tag, m["source_sha"])
    release = joint.published_release(gh, tag)
    # An Alpha build can be promoted in a later run. It is still safe to
    # render an Alpha preview after that transition.
    if channel == "stable" and release["prerelease"]:
        raise ValueError("stable Desktop release is still a prerelease")
    verify_asset(release, manifest.name, digest, manifest.stat().st_size)
    if hotfix:
        if channel != "stable":
            raise ValueError("independent COPR delivery requires Stable")
        verify_copr_hotfix(gh, hotfix, manifest, m, release)
    return channel, tag, manifest, m, release


def verify_asset(release, filename, digest, size=None):
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._+-]{0,254}", filename):
        raise ValueError("invalid release asset name")
    matches = [asset for asset in release["assets"] if asset["name"] == filename]
    if (
        len(matches) != 1
        or matches[0]["digest"] != f"sha256:{digest}"
        or (size is not None and matches[0]["size"] != size)
    ):
        raise ValueError(
            f"published release asset differs from its manifest: {filename}"
        )


def check_current(channel, manifest):
    desktop.verify_channel_feed(
        desktop.request(PUBLIC, f"/v1/desktop/{channel}.json"), manifest
    )


def require_release_gate(gh, args, *, desktop):
    # A package retry can target an older release run. The publication
    # receipt alone does not establish that its source cleared the gate.
    prefix = "Advance and verify Desktop channel / " if desktop else ""
    name = prefix + "Product verification / Verify release source"
    if product_job(gh, args.run_id, args.attempt, name, desktop=desktop) is None:
        raise ValueError("missing successful release gate in the selected product run")


def require_copr_281_gate(channel, manifest):
    # Only the trusted COPR workflow supplies the results of its three
    # dependencies. No dispatch input or delivery artifact can assert success.
    hotfix = COPR_HOTFIXES[COPR_281_RUN]
    if (
        channel != "stable"
        or cli.digest(manifest) != hotfix.manifest
        or os.getenv("GITHUB_EVENT_NAME") != "workflow_dispatch"
        or os.getenv("GITHUB_REPOSITORY") != REPO
        or os.getenv("GITHUB_REF") != "refs/heads/main"
        or os.getenv("GITHUB_WORKFLOW_REF")
        != f"{REPO}/.github/workflows/release-copr.yml@refs/heads/main"
        or os.getenv("COPR_CHECK_SOURCE") != hotfix.source
        or os.getenv("COPR_CHECK_RESULTS") != "success success success"
    ):
        raise ValueError("missing verified 2.8.1 COPR package checks on main")

    sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ci"))
    import pr_batch

    _, state = pr_batch.read()
    if not state or state.get("active"):
        raise ValueError("missing verification ledger or unresolved ten-PR batch")


def prepare(gh, args, work, selected):
    channel, tag, manifest, m, release = selected
    kind, platform = INPUTS[args.channel]
    live = args.publish and (channel == "stable" or args.channel == "copr")
    if live and args.channel == "copr" and args.run_id == COPR_281_RUN:
        require_copr_281_gate(channel, manifest)
    elif live:
        require_release_gate(gh, args, desktop=True)
    if live or (args.channel == "copr" and args.run_id in COPR_HOTFIXES):
        check_current(channel, m)
    if channel == "stable":
        desktop.verify_stable_acceptance(
            manifest, m, manifest.parent.parent / "stable-acceptance.json"
        )

    path = work / "packages"
    files = []
    for arch in ("amd64", "arm64"):
        target = f"{platform}-{arch}"
        [asset] = [
            a for a in m["artifacts"] if (a["target"], a["format"]) == (target, kind)
        ]
        verify_asset(release, asset["file"], asset["sha256"], asset["size"])
        directory = path / target
        joint.release_assets(tag, directory, asset["file"])
        cli.checked_file(directory, asset["file"], asset["sha256"])
        cli.save(
            directory / "artifacts.json",
            {
                "schema": 1,
                "product": "desktop",
                "version": m["version"],
                "build_number": m["build_number"],
                "source_sha": m["source_sha"],
                "source_clean": True,
                "development": False,
                "target": target,
                "cli": {"manifest_sha256": m["cli_manifest_sha256"]},
                "artifacts": [asset],
                "acceptance": {"package_lifecycle": channel == "stable"},
            },
        )
        files.append(directory / asset["file"])

    base = f"https://github.com/{REPO}/releases/download/{quote(tag, safe='')}"
    output = Path(args.output).resolve()
    render(
        argparse.Namespace(
            input=path,
            base_url=base,
            output=output,
            channel=args.channel,
            development=False,
            cli_manifest=None,
            stable=channel == "stable",
            release_channel=channel,
            release_date=release["published_at"][:10],
        )
    )
    (output / "release-manifest.json").write_bytes(manifest.read_bytes())
    if args.channel == "pacman":
        shutil.move(path, output / "packages")
    elif args.channel == "copr":
        (output / "copr/payloads").mkdir()
        for file in files:
            shutil.move(file, output / "copr/payloads" / file.name)
    with args.github_output.open("a", encoding="utf-8") as stream:
        print(f"publish={str(live).lower()}", file=stream)
        print(f"tag={tag}", file=stream)
        print(f"track={channel}", file=stream)
        print(f"version={m['version']}", file=stream)
        print(f"build={m['build_number']}", file=stream)
    print(f"{args.channel}: {tag}, {channel}, publish={live}")


def prepare_formula(gh, args, work):
    success = product_job(gh, args.run_id, args.attempt, "Publish CLI to npm", desktop=False)
    if success is None:
        raise ValueError("expected a verified CLI publication job")
    download_receipt(args.run_id, "cli-publication-receipt", success, work)
    receipt = cli.read_json(work / "publication.json")
    channel = receipt["channel"]
    if (
        receipt["product"] != "cli"
        or channel not in {"alpha", "stable"}
        or receipt["status"] != "available"
        or receipt["fixture"] is not False
    ):
        raise ValueError("expected a public CLI publication receipt")
    if args.publish and channel == "stable":
        require_release_gate(gh, args, desktop=False)
    tag = "cli/v" + cli.identity(receipt)
    release = joint.published_release(gh, tag)
    directory = work / "cli"
    joint.release_assets(tag, directory, "release-manifest.json")
    manifest_path = directory / "release-manifest.json"
    manifest = cli.validate_manifest(manifest_path)
    digest = receipt["manifest_sha256"]
    if cli.digest(manifest_path) != digest or not manifest["source_clean"]:
        raise ValueError("Homebrew Formula requires the verified CLI manifest")
    if tag != "cli/v" + cli.identity(manifest):
        raise ValueError("released CLI manifest identity mismatch")
    joint.check_product_ref(gh, tag, manifest["source_sha"])
    verify_asset(release, manifest_path.name, digest, manifest_path.stat().st_size)
    for package in manifest["packages"]:
        if package.get("target", "").startswith("darwin-"):
            verify_asset(release, package["file"], package["sha256"])
            joint.release_assets(tag, directory, package["file"])

    output = Path(args.output)
    output.mkdir(parents=True)
    (output / "uniclipboard.rb").write_text(homebrew_formula(manifest_path))
    (output / "release-manifest.json").write_bytes(manifest_path.read_bytes())
    with args.github_output.open("a", encoding="utf-8") as stream:
        print(
            f"publish={str(args.publish and channel == 'stable').lower()}", file=stream
        )
        print(f"tag={tag}", file=stream)
        print(f"version={manifest['version']}", file=stream)
        print(f"build={manifest['build_number']}", file=stream)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument(
        "operation",
        choices=(
            "select",
            "prepare",
            "prepare-formula",
            "check-current",
            "check-cli-current",
        ),
    )
    p.add_argument("--run-id")
    p.add_argument("--attempt")
    p.add_argument("--channel", choices=INPUTS)
    p.add_argument("--output")
    p.add_argument("--publish", action="store_true")
    p.add_argument("--manifest", type=Path)
    p.add_argument("--track", choices=("alpha", "stable"), default="stable")
    p.add_argument("--github-output", type=Path)
    args = p.parse_args()
    if args.operation == "check-current":
        if args.channel == "copr" and args.run_id == COPR_281_RUN:
            require_copr_281_gate(args.track, args.manifest)
        check_current(args.track, cli.read_json(args.manifest))
        return
    if args.operation == "check-cli-current":
        for package in cli.validate_manifest(args.manifest)["packages"]:
            data = cli.registry_get("https://registry.npmjs.org", package["name"])
            remote = data.get("versions", {}).get(package["version"], {})
            if (
                data.get("dist-tags", {}).get("latest") != package["version"]
                or remote.get("dist", {}).get("integrity") != package["integrity"]
            ):
                raise ValueError("Stable npm selection changed: " + package["name"])
        return
    gh = GitHub(API)
    with TemporaryDirectory(prefix="unic-package-release-") as temp:
        work = Path(temp)
        if args.operation == "prepare-formula":
            prepare_formula(gh, args, work)
            return
        selected = selection(
            gh,
            args.run_id,
            args.attempt,
            work,
            copr=args.operation == "prepare" and args.channel == "copr",
        )
        if args.operation == "select":
            with args.github_output.open("a", encoding="utf-8") as stream:
                print(f"joint={str(selected is not None).lower()}", file=stream)
                print(
                    f"tag={selected[1] if selected is not None else ''}",
                    file=stream,
                )
        elif selected is None:
            raise ValueError("expected a verified Desktop promotion job")
        else:
            prepare(gh, args, work, selected)


if __name__ == "__main__":
    main()
