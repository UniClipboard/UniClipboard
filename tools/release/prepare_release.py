#!/usr/bin/env python3
"""Prepare multi-platform v2 release PRs and validate merge-time dispatch."""

import argparse
import datetime as dt
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
import tomllib

sys.dont_write_bytecode = True
import mobile as mobile_release  # noqa: E402
import release as cli_release  # noqa: E402

ROOT = cli_release.ROOT
REPO = "UniClipboard/UniClipboard"
NPM = "https://registry.npmjs.org"
PLATFORMS = ("desktop", "cli", "mobile", "android", "ios")
CHANGELOG_PLATFORMS = ("desktop", "cli", "android", "ios")
CHANNELS = ("alpha", "stable")
DAILY_ALPHA_WORKFLOWS = {
    "desktop": "release-cli.yml",
    "android": "release-android.yml",
    "ios": "release-ios.yml",
}
DESKTOP_INTERNAL = {
    "benchstartup", "climigration", "clipboardintegration", "desktopkeys",
    "desktopupdate", "localapi", "logarchive", "nativeboard", "pairnotice",
    "quickopen", "serviceautostart", "servicelaunch", "waylandwire", "webtransfer",
    "winjob",
}
CLI_EXCLUDED_DESKTOP_INTERNAL = {"desktopupdate", "quickopen", "pairnotice"}
MOBILE_PLATFORMS = {"android", "ios"}
BUILD_RE = r"[1-9][0-9]{0,8}"
BRANCH_RE = re.compile(
    rf"release/(?P<platform>{'|'.join(PLATFORMS)})-"
    rf"(?P<channel>{'|'.join(CHANNELS)})-"
    rf"v(?P<version>(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))-"
    rf"build\.(?P<build>{BUILD_RE})\Z"
)
PLACEHOLDER_MARKERS = (
    "<!--",
    "Release notes are not available yet.",
    "Release notes pending.",
    "Pending release notes.",
    "No desktop installer artifacts found for this release.",
    "No CLI artifacts found for this release.",
)
MAX_NOTE_CHARS = 4000
MAX_FDROID_NOTE_CHARS = 500
# Leave room for the template and encoding overhead in the action's prompt input.
MAX_PROMPT_HISTORY_BYTES = 64000
CHANGELOG_LOCALES = ("en-US", "zh-Hans")
MAINTENANCE_CHANGELOG = {
    "en-US": "### Fixes\n\n- General stability improvements.",
    "zh-Hans": "### 修复\n\n- 提升了整体稳定性。",
}
MERGE_PR_RE = re.compile(r"^Merge pull request #([1-9][0-9]*) from ")
SQUASH_PR_RE = re.compile(r" \(#([1-9][0-9]*)\)$")
CHANGELOG_SOURCE_RE = re.compile(r"[ \t]*[\(（]commit[ \t]+([^()（）\s]+)[\)）][ \t]*$")
GENERATED_PR_SUFFIX_RE = re.compile(r"[ \t]*[\(（]#[0-9]+[\)）]")
GENERATED_PR_REF_RE = re.compile(r"(?<!\w)#[0-9]+\b|github\.com/[^/\s]+/[^/\s]+/pull/[0-9]+", re.I)
UNRESOLVED_COMMIT_REF_RE = re.compile(r"[\(（]commit[ \t]+[0-9a-f]{7,40}[\)）]", re.I)
TRAILER_LINE_RE = re.compile(
    r"^(?:Docs-Verified|Review-Source|Review-Issue|Signed-off-by|Co-authored-by|Refs|Fixes|Closes):",
    re.I,
)
MAX_COMMIT_BODY_CHARS = 500
MAX_PATHS_PER_GROUP = 12
MAX_OTHER_PATHS = 6


def parse_version(raw):
    value = raw.strip()
    if value.startswith("v"):
        value = value[1:]
    if not cli_release.SEMVER.fullmatch(value):
        raise ValueError(
            f"invalid canonical semver version {raw!r}; expected major.minor.patch"
        )
    return value


def semver_tuple(version):
    return tuple(int(part) for part in version.split("."))


def product_tag_match(tag, product):
    match = re.fullmatch(
        rf"{re.escape(product)}/v((?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))-build\.({BUILD_RE})",
        tag,
    )
    if not match:
        return None
    return match[1], int(match[2])


def stable_v1_tag_match(tag):
    match = re.fullmatch(
        r"v((?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))", tag
    )
    return match[1] if match else None


def run_git(args, cwd=ROOT):
    result = subprocess.run(
        ["git", *args],
        cwd=cwd,
        check=True,
        text=True,
        stdout=subprocess.PIPE,
    )
    return result.stdout.strip()


def list_local_tags(cwd=ROOT):
    output = run_git(["tag", "-l"], cwd=cwd)
    return [line.strip() for line in output.splitlines() if line.strip()]


def github_pages(endpoint):
    return json.loads(cli_release.run(["gh", "api", "--paginate", "--slurp", endpoint]))


def fetch_github_releases(repo):
    return [entry for page in github_pages(f"/repos/{repo}/releases?per_page=100") for entry in page]


def fetch_github_tags(repo, prefix):
    output = cli_release.run(
        [
            "gh",
            "api",
            "--paginate",
            "--slurp",
            f"/repos/{repo}/git/matching-refs/tags/{prefix}",
        ]
    )
    return [
        item["ref"].removeprefix("refs/tags/")
        for page in json.loads(output)
        for item in page
    ]


def fetch_npm_cli_builds(metadata_path, version):
    targets = cli_release.metadata(metadata_path, "cli")["targets"]
    names = ["@uniclipboard/cli", *[cli_release.package_name(t) for t in targets]]
    builds = []
    for name in names:
        data = cli_release.registry_get(NPM, name)
        for ident in data.get("versions", {}):
            matched = product_tag_match("cli/v" + ident, "cli")
            if matched and matched[0] == version:
                builds.append(matched[1])
    return builds


def load_inventory(args, platform, version, metadata_path, releases=None):
    if args.offline_inventory:
        data = json.loads(Path(args.offline_inventory).read_text(encoding="utf-8"))
        return (
            list(data.get("tags", [])),
            list(data.get("releases", [])),
            list(data.get("npm_cli_builds", [])),
        )

    tags = list_local_tags(cwd=args.repo_root)
    npm_cli_builds = []
    if not args.local_only:
        if releases is None:
            releases = fetch_github_releases(args.repo)
        prefixes = {
            "desktop": [f"desktop/v{version}-build.", "joint-release/"],
            "cli": [f"cli/v{version}-build.", "joint-release/alpha/"],
            "mobile": ["android/v", "ios/v"],
            "android": ["android/v"],
            "ios": ["ios/v"],
        }[platform]
        tag_set = set(tags)
        for prefix in prefixes:
            tag_set.update(fetch_github_tags(args.repo, prefix))
        tags = sorted(tag_set)
        if platform == "cli":
            npm_cli_builds = fetch_npm_cli_builds(metadata_path, version)
    return tags, releases or [], npm_cli_builds


def reservation_builds(tags, version, product):
    prefix = f"joint-release/alpha/v{version}/"
    result = []
    for tag in tags:
        if not tag.startswith(prefix):
            continue
        match = re.fullmatch(
            rf"{re.escape(prefix)}[1-9][0-9]*-(0|{BUILD_RE})-({BUILD_RE})", tag
        )
        if not match:
            continue
        cli_build, desktop_build = int(match[1]), int(match[2])
        if product == "desktop":
            result.append(desktop_build)
        elif product == "cli" and cli_build > 0:
            result.append(cli_build)
    return result


def accepted_desktop_builds(tags, version):
    prefix = f"joint-release/accepted/v{version}-build."
    builds = []
    for tag in tags:
        if not tag.startswith(prefix):
            continue
        suffix = tag.removeprefix(prefix)
        if re.fullmatch(BUILD_RE, suffix):
            builds.append(int(suffix))
    return builds


def existing_product_builds(tags, releases, product, version=None):
    all_names = list(tags) + [r.get("tag_name", "") for r in releases]
    builds = []
    for name in all_names:
        matched = product_tag_match(name, product)
        if not matched:
            continue
        if version is None or matched[0] == version:
            builds.append(matched[1])
    return builds


def select_previous_tag(platform, channel, version, build_number, tags, releases, cwd, metadata_path):
    published_tags = {
        r["tag_name"]: r
        for r in releases
        if not r.get("draft", False) and r.get("tag_name")
    }
    candidates = []
    seen = set()
    for tag in list(published_tags.keys()) + list(tags):
        if tag in seen:
            continue
        seen.add(tag)
        matched = product_tag_match(tag, platform)
        if not matched:
            continue
        rel = published_tags.get(tag)
        if (
            platform == "desktop"
            and channel == "stable"
            and (rel is None or rel.get("prerelease", True))
        ):
            continue
        ver, bld = matched
        if (semver_tuple(ver), bld) < (semver_tuple(version), build_number):
            candidates.append((semver_tuple(ver), bld, tag, f"{ver}-build.{bld}"))

    if candidates:
        candidates.sort(key=lambda item: (item[0], item[1]))
        _, _, prev_tag, prev_ver = candidates[-1]
        return prev_tag, prev_ver

    if platform == "desktop" and channel == "stable":
        v1_candidates = []
        for tag in list(published_tags.keys()) + list(tags):
            v1_ver = stable_v1_tag_match(tag)
            if v1_ver and semver_tuple(v1_ver) < semver_tuple(version):
                v1_candidates.append((semver_tuple(v1_ver), tag, v1_ver))
        if v1_candidates:
            v1_candidates.sort(key=lambda item: item[0])
            _, prev_tag, prev_ver = v1_candidates[-1]
            return prev_tag, prev_ver

    if platform == "ios":
        # Older iOS uploads may have no Git tag. Use the last iOS preparation
        # commit, including the legacy combined Markdown layout.
        prior = mobile_release.mobile_metadata("ios", metadata_path)
        prior_version, prior_build = prior["version"], prior["build_number"]
        if (semver_tuple(prior_version), prior_build) < (semver_tuple(version), build_number):
            for product in ("ios", "mobile"):
                en, zh = changelog_paths(product, prior_version, prior_build)
                if (Path(cwd) / en).is_file() and (Path(cwd) / zh).is_file():
                    commit = run_git(
                        ["log", "-1", "--diff-filter=A", "--format=%H", "--", en.as_posix()],
                        cwd=cwd,
                    )
                    if commit:
                        return commit, f"{prior_version}-build.{prior_build}"

    root_commit = run_git(["rev-list", "--max-parents=0", "HEAD"], cwd=cwd).splitlines()[
        0
    ]
    return root_commit, "initial commit"


def resolve_version_and_build(platform, channel, requested_version, metadata_path, tags, releases, npm_cli_builds):
    data = tomllib.loads(Path(metadata_path).read_text(encoding="utf-8"))
    products = data["products"]

    if requested_version:
        version = parse_version(requested_version)
    else:
        default_product = "android" if platform == "mobile" else platform
        version = parse_version(products[default_product]["version"])

    needs_acceptance = False
    if platform == "desktop":
        record = products["desktop"]
        if channel == "stable":
            accepted = accepted_desktop_builds(tags, version)
            if accepted:
                build_number = max(accepted)
            else:
                needs_acceptance = True
                existing = existing_product_builds(tags, releases, "desktop", version)
                floor = record["build_number"] if record["version"] == version else 1
                build_number = max(existing, default=floor)
        else:
            existing = existing_product_builds(tags, releases, "desktop", version)
            reserved = reservation_builds(tags, version, "desktop")
            floor = record["build_number"] if record["version"] == version else 1
            build_number = max(
                max(existing, default=0) + 1,
                max(reserved, default=0) + 1,
                floor + (1 if record["version"] == version and not existing and not reserved else 0),
                1,
            )
    elif platform == "cli":
        record = products["cli"]
        existing = existing_product_builds(tags, releases, "cli", version)
        reserved = reservation_builds(tags, version, "cli")
        floor = record["build_number"] if record["version"] == version else 0
        highest = max(
            max(existing, default=0),
            max(reserved, default=0),
            max(npm_cli_builds, default=0),
            floor,
        )
        build_number = highest + 1
    elif platform == "mobile":
        android_rec = products["android"]
        ios_rec = products["ios"]
        existing = existing_product_builds(
            tags, releases, "android"
        ) + existing_product_builds(tags, releases, "ios")
        highest = max(
            android_rec["build_number"],
            ios_rec["build_number"],
            android_rec["legacy_build_floor"],
            ios_rec["legacy_build_floor"],
            max(existing, default=0),
        )
        build_number = highest + 1
    else:
        record = products[platform]
        existing = existing_product_builds(tags, releases, platform)
        highest = max(
            record["build_number"],
            record["legacy_build_floor"],
            max(existing, default=0),
        )
        build_number = highest + 1

    if not 1 <= build_number <= 999999999:
        raise ValueError(f"build number out of range: {build_number}")
    if platform in ("desktop", "cli") and build_number > 65535:
        raise ValueError(f"{platform} build number exceeds Windows limit 65535")

    return version, build_number, needs_acceptance


def changelog_paths(platform, version, build_number):
    base = Path("release") / "changelogs" / platform
    stem = f"v{version}-build.{build_number}"
    return base / f"{stem}.md", base / f"{stem}.zh.md"


def changelog_products(platform):
    return ("android", "ios") if platform == "mobile" else (platform,)


def write_github_output(path, values):
    with Path(path).open("a", encoding="utf-8") as stream:
        for key, value in values.items():
            text = str(value)
            if "\n" in text:
                marker = f"__UNIC_OUTPUT_{key.upper()}__"
                while marker in text:
                    marker += "_"
                stream.write(f"{key}<<{marker}\n{text}\n{marker}\n")
            else:
                stream.write(f"{key}={text}\n")


def is_ignored_release_path(path):
    parts = path.split("/")
    name = parts[-1]
    return (
        name.endswith((".md", "_test.go"))
        or ".test." in name or ".spec." in name
        or bool({"e2e", "designspec", "__tests__", "testdata"}.intersection(parts))
    )


def release_platforms(path):
    if is_ignored_release_path(path):
        return set()
    parts = path.split("/")
    name = parts[-1]
    if path.startswith(("app/desktop/", "app/service/", "packaging/", "tools/package/")):
        return {"desktop"}
    if parts[0] == "internal" and len(parts) > 2:
        # Most internal packages are shared Engine inputs. Host packages,
        # server-only packages, and test support have narrower scopes.
        package = parts[1]
        if package in {"relayserver", "testboard", "texttoolsfixture"}:
            return set()
        if package in DESKTOP_INTERNAL:
            return {"desktop"}
        if package == "mobilemigration":
            return MOBILE_PLATFORMS
    if path in {"go.mod", "go.sum"} or path.startswith(("engine/", "internal/", "plugin/", "sourceapp/")):
        return DAILY_ALPHA_WORKFLOWS.keys()
    if path.startswith(("app/ios/", "app/android/")):
        return {parts[1]}
    if path.startswith("bindings/"):
        if name == "network_android_route_other.go" or name.endswith(("_ios.go", "_darwin.go")):
            return {"ios"}
        if name.endswith("_android.go") or "_android_" in name:
            return {"android"}
        return MOBILE_PLATFORMS
    if not path.startswith("app/expo/"):
        return set()
    if {"android", "android-splash"}.intersection(parts) or ".android." in name:
        return {"android"}
    if {"ios", "ios-shims", "ios-intents", "targets"}.intersection(parts) or ".ios." in name:
        return {"ios"}
    if path.startswith("app/expo/plugins/") and "Android" in name:
        return {"android"}
    if path.startswith("app/expo/plugins/") and (
        name.startswith("withXcode") or name in {"withAppIntents.js", "withKeyboardUnicCore.js"}
    ):
        return {"ios"}
    if name in {"iosDesignTokens.ts", "settingsIos.json", "patch-apple-targets.cjs"}:
        return {"ios"}
    if name in {"androidUpdater.ts", "build-fdroid-android.sh", "prepare-fdroid-expo.cjs"}:
        return {"android"}
    return MOBILE_PLATFORMS


def path_scope_for_platform(path, platform):
    """Classify a changed path for a changelog target platform.

    Returns "direct" for platform-owned code, "shared-engine" for shared Go
    core code compiled into the platform, or "" when the path does not affect
    the platform.
    """
    if is_ignored_release_path(path):
        return ""
    parts = path.split("/")
    if parts[0] == "internal" and len(parts) > 2:
        package = parts[1]
        if package in {"relayserver", "testboard", "texttoolsfixture"}:
            return ""
        if package in DESKTOP_INTERNAL:
            if platform == "desktop":
                return "direct"
            if platform == "cli" and package not in CLI_EXCLUDED_DESKTOP_INTERNAL:
                return "direct"
            return ""
        if package == "mobilemigration":
            return "direct" if platform in MOBILE_PLATFORMS else ""
    if path in {"go.mod", "go.sum"} or path.startswith(("engine/", "internal/", "plugin/", "sourceapp/")):
        return "shared-engine"
    if platform == "cli":
        if path.startswith(("app/service/", "packaging/", "tools/package/")):
            return "direct"
        return ""
    if platform in release_platforms(path):
        return "direct"
    return ""


def latest_published_release(platform, releases):
    candidates = []
    for release in releases:
        tag = release["tag_name"]
        identity = product_tag_match(tag, platform)
        if identity and not release["draft"] and release["published_at"]:
            version, build = identity
            candidates.append((semver_tuple(version), build, tag, release["prerelease"]))
    if not candidates:
        raise ValueError(f"no published numbered {platform} release")
    return max(candidates)


def daily_alpha_blocker(repo, platform):
    prefixes = [f"release/{platform}-"]
    if platform in MOBILE_PLATFORMS:
        prefixes.append("release/mobile-")
    for page in github_pages(f"/repos/{repo}/pulls?state=open&base=main&per_page=100"):
        for pr in page:
            head = pr["head"]
            if (head.get("repo") or {}).get("full_name") == repo and head["ref"].startswith(tuple(prefixes)):
                return f"Release PR #{pr['number']} is open."

    for workflow in ("release-on-merge.yml", DAILY_ALPHA_WORKFLOWS[platform]):
        command = ["gh", "run", "list", "--repo", repo, "--workflow", workflow,
                   "--limit", "25", "--json", "status,headBranch"]
        if workflow != "release-on-merge.yml":
            command += ["--branch", "main"]
        for run in json.loads(cli_release.run(command)):
            matches = (run["headBranch"].startswith(tuple(prefixes)) if workflow == "release-on-merge.yml"
                       else run["headBranch"] == "main")
            if matches and run["status"] != "completed":
                return f"A run of {workflow} is active."
    return ""


def daily_alpha_version(args, current_version, releases):
    version, build, tag, prerelease = latest_published_release(args.platform, releases)
    ref = f"refs/tags/{tag}"
    if not args.offline_inventory and not run_git(["tag", "--list", tag], cwd=args.repo_root):
        # Publication can complete between checkout and the Releases API read.
        run_git(["fetch", "--no-tags", "origin", f"{ref}:{ref}"], cwd=args.repo_root)
    base = run_git(["rev-parse", "--verify", f"{ref}^{{commit}}"], cwd=args.repo_root)
    run_git(["merge-base", "--is-ancestor", base, "HEAD"], cwd=args.repo_root)
    changed = run_git(["diff", "--name-only", "--no-renames", "-z", base, "HEAD", "--"], cwd=args.repo_root)
    if not any(args.platform in release_platforms(path) for path in changed.split("\0")):
        return None, f"No release inputs changed since {tag}."

    major, minor, patch = version
    target = version if prerelease else (major, minor + 1, 0)
    if semver_tuple(current_version) > target:
        return None, f"A newer version ({current_version}) is already prepared."
    return (".".join(map(str, target)), tag, f"{major}.{minor}.{patch}-build.{build}"), ""


def cmd_plan(args):
    metadata_path = Path(args.metadata)
    product = "android" if args.platform == "mobile" else args.platform
    record = cli_release.metadata(metadata_path, product)
    requested_version = parse_version(args.version) if args.version else record["version"]
    releases = None
    daily = None
    if args.daily_alpha:
        if args.platform not in DAILY_ALPHA_WORKFLOWS or args.channel != "alpha" or args.version or args.local_only:
            raise ValueError("daily Alpha requires desktop, ios or android, channel alpha, and no version override")
        if args.offline_inventory:
            releases = json.loads(Path(args.offline_inventory).read_text(encoding="utf-8"))["releases"]
        else:
            releases = fetch_github_releases(args.repo)
        daily, reason = daily_alpha_version(args, record["version"], releases)
        if daily and not args.offline_inventory:
            reason = daily_alpha_blocker(args.repo, args.platform)
        if reason:
            skipped = {"skip_reason": reason}
            if args.github_output:
                write_github_output(args.github_output, skipped)
            print(json.dumps(skipped))
            return
        requested_version = daily[0]

    tags, releases, npm_cli_builds = load_inventory(
        args, args.platform, requested_version, metadata_path, releases,
    )
    version, build_number, needs_acceptance = resolve_version_and_build(
        args.platform,
        args.channel,
        requested_version,
        metadata_path,
        tags,
        releases,
        npm_cli_builds,
    )
    if daily and args.platform == "desktop" and record["version"] == version:
        build_number = max(build_number, record["build_number"] + 1)
        if build_number > 65535:
            raise ValueError("desktop build number exceeds Windows limit 65535")
    identity = f"v{version}-build.{build_number}"
    branch = f"release/{args.platform}-{args.channel}-{identity}"
    products = changelog_products(args.platform)

    plan = {
        "platform": args.platform,
        "channel": args.channel,
        "version": version,
        "build_number": build_number,
        "identity": identity,
        "branch": branch,
        "changelog_files": "\n".join(
            path.as_posix()
            for product in products
            for path in changelog_paths(product, version, build_number)
        ),
        "needs_acceptance": "true" if needs_acceptance else "false",
    }
    for index, product in enumerate(products):
        if daily:
            _, prev_tag, prev_version = daily
        else:
            prev_tag, prev_version = select_previous_tag(
                product, args.channel, version, build_number, tags, releases,
                args.repo_root, metadata_path,
            )
        prefix = "ios_" if index else ""
        plan[prefix + "previous_tag"] = prev_tag
        plan[prefix + "previous_version"] = prev_version
        plan[prefix + "range_expression"] = f"{prev_tag}..HEAD"

    if args.json_output:
        cli_release.save(args.json_output, plan)
    if args.github_output:
        write_github_output(args.github_output, plan)
    print(json.dumps(plan, indent=2, sort_keys=True))


def cmd_merge_daily_alpha(args):
    branch = BRANCH_RE.fullmatch(args.branch)
    if not branch or branch["channel"] != "alpha" or branch["platform"] not in DAILY_ALPHA_WORKFLOWS:
        raise ValueError("expected a Desktop, iOS, or Android Alpha release branch")

    required = {".github/workflows/pr-checks.yml", ".github/workflows/release-checks.yml"}
    endpoint = f"/repos/{args.repo}/actions/runs?event=pull_request&head_sha={args.head}&per_page=100"
    deadline = time.monotonic() + 25 * 60
    while time.monotonic() < deadline:
        latest = {}
        for page in github_pages(endpoint):
            for run in page["workflow_runs"]:
                if run["head_branch"] != args.branch or run["head_sha"] != args.head:
                    continue
                previous = latest.get(run["path"])
                if previous is None or run["id"] > previous["id"]:
                    latest[run["path"]] = run
        for path, run in latest.items():
            allowed = {"success"} if path in required else {"success", "neutral", "skipped"}
            if run["status"] == "completed" and run["conclusion"] not in allowed:
                raise ValueError(f"PR workflow {path} concluded {run['conclusion']}: {run['html_url']}")
        if required <= latest.keys() and all(run["status"] == "completed" for run in latest.values()):
            break
        time.sleep(15)
    else:
        raise TimeoutError(f"Timed out waiting for PR workflows on {args.head}")

    pr = json.loads(cli_release.run([
        "gh", "pr", "view", args.pr, "--repo", args.repo, "--json",
        "headRefOid,headRefName,baseRefName,state,isDraft,isCrossRepository,reviewDecision",
    ]))
    if (
        (pr["headRefOid"], pr["headRefName"], pr["baseRefName"], pr["state"])
        != (args.head, args.branch, "main", "OPEN")
        or pr["isDraft"] or pr["isCrossRepository"] or pr["reviewDecision"] == "CHANGES_REQUESTED"
    ):
        raise ValueError(f"PR cannot be merged at the checked head {args.head}: {args.pr}")
    cli_release.run([
        "gh", "pr", "merge", args.pr, "--repo", args.repo,
        "--auto", "--squash", "--match-head-commit", args.head,
    ])


def update_toml_section(text, product, version, build_number):
    header = f"[products.{product}]"
    lines = text.splitlines(keepends=False)
    start = None
    for idx, line in enumerate(lines):
        if line.strip() == header:
            start = idx
            break
    if start is None:
        raise ValueError(f"missing section {header}")

    end = len(lines)
    for idx in range(start + 1, len(lines)):
        stripped = lines[idx].strip()
        if stripped.startswith("[") and stripped.endswith("]"):
            end = idx
            break

    found_version = False
    found_build = False
    for idx in range(start + 1, end):
        line = lines[idx]
        if re.match(r"^\s*version\s*=", line):
            lines[idx] = f'version = "{version}"'
            found_version = True
        elif build_number is not None and re.match(r"^\s*build_number\s*=", line):
            lines[idx] = f"build_number = {build_number}"
            found_build = True

    if not found_version:
        raise ValueError(f"missing version key in {header}")
    if build_number is not None and not found_build:
        raise ValueError(f"missing build_number key in {header}")

    return "\n".join(lines) + "\n"


def cmd_bump(args):
    version = parse_version(args.version)
    build_number = int(args.build_number)
    if not 1 <= build_number <= 999999999:
        raise ValueError("build_number must be in 1..999999999")

    metadata_path = Path(args.metadata)
    original = metadata_path.read_bytes().decode("utf-8").replace("\r\n", "\n")

    if args.platform == "desktop":
        updated = update_toml_section(
            original,
            "desktop",
            version,
            None if args.channel == "stable" else build_number,
        )
    elif args.platform == "cli":
        updated = update_toml_section(original, "cli", version, build_number)
    elif args.platform == "mobile":
        updated = update_toml_section(original, "android", version, build_number)
        updated = update_toml_section(updated, "ios", version, build_number)
    elif args.platform in ("android", "ios"):
        updated = update_toml_section(original, args.platform, version, build_number)
    else:
        raise ValueError(f"unsupported platform: {args.platform}")

    # Enforce strict LF bytes per release contract.
    metadata_path.write_bytes(updated.encode("utf-8"))

    # Re-validate all products after editing.
    for product in ("cli", "desktop"):
        cli_release.metadata(metadata_path, product)
    original_mobile_meta = mobile_release.METADATA
    try:
        mobile_release.METADATA = metadata_path
        for product in ("android", "ios"):
            mobile_release.mobile_metadata(product)
    finally:
        mobile_release.METADATA = original_mobile_meta


def english_skeleton(platform, version, build_number, release_date):
    return (
        f"## v{version}-build.{build_number} ({platform}) - {release_date}\n\n"
        "### Features\n\n"
        "<!-- Replace with user-facing additions or remove this section if not needed. -->\n\n"
        "### Fixes\n\n"
        "<!-- Replace with user-facing fixes or remove this section if not needed. -->\n"
    )


def chinese_skeleton(platform, version, build_number, release_date):
    return (
        f"## v{version}-build.{build_number} ({platform}) - {release_date}\n\n"
        "### Features\n\n"
        "<!-- 填写本次版本中用户能直接感受到的新增或改进；若没有可删除整个小节。 -->\n\n"
        "### Fixes\n\n"
        "<!-- 填写本次版本中修复的用户可感知问题；若没有可删除整个小节。 -->\n"
    )


def cmd_init_changelog(args):
    version = parse_version(args.version)
    build_number = int(args.build_number)
    release_date = args.date or dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%d")
    root = Path(args.repo_root)
    for product in changelog_products(args.platform):
        paths = changelog_paths(product, version, build_number)
        for relative, skeleton in zip(paths, (english_skeleton, chinese_skeleton), strict=True):
            path = root / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            if not path.exists():
                path.write_bytes(skeleton(product, version, build_number, release_date).encode("utf-8"))


def changelog_body(content, path, version, build_number, platform):
    content = content.replace("\r\n", "\n").replace("\r", "\n")
    prefix = f"## v{version}-build.{build_number} ({platform}) - "
    if not content.startswith(prefix):
        raise ValueError(f"unexpected changelog heading in {path}; expected {prefix!r}")
    for marker in PLACEHOLDER_MARKERS:
        if marker in content:
            raise ValueError(
                f"changelog file {path} contains forbidden marker {marker!r}"
            )
    body = content.split("\n", 1)[1].strip() if "\n" in content else ""
    if not body:
        raise ValueError(f"changelog file {path} has no content")
    return body


def strip_changelog_heading_markers(body):
    return re.sub(r"^### +", "", body, flags=re.MULTILINE)


def validate_desktop_note_size(body, path):
    if len(body.encode("utf-16-le")) // 2 > MAX_NOTE_CHARS:
        raise ValueError(f"changelog file {path} exceeds {MAX_NOTE_CHARS} characters")


def validate_note_size(platform, body, path):
    if platform in ("desktop", "android"):
        validate_desktop_note_size(body, path)
    if platform == "ios" and len(body.encode("utf-8")) > MAX_NOTE_CHARS:
        raise ValueError(f"changelog file {path} exceeds {MAX_NOTE_CHARS} UTF-8 bytes")


def assert_finalized_markdown(path, version, build_number, platform):
    if not path.is_file():
        raise ValueError(f"missing changelog file: {path}")
    body = changelog_body(
        path.read_text(encoding="utf-8"), path, version, build_number, platform
    )
    validate_note_size(platform, body, path)
    return body


def validate_changelogs(root, platform, version, build_number):
    for product in changelog_products(platform):
        for path in changelog_paths(product, version, build_number):
            assert_finalized_markdown(Path(root) / path, version, build_number, product)


def cmd_validate_changelog(args):
    version = parse_version(args.version)
    build_number = int(args.build_number)
    validate_changelogs(args.repo_root, args.platform, version, build_number)


def cmd_write_changelog(args):
    response = sys.stdin.read().strip()
    # The release endpoint can decorate otherwise valid structured output.
    response = response.removeprefix("<result>").removesuffix("</result>").strip()
    fenced = re.fullmatch(r"```json\s*\n(.*)\n```", response, flags=re.DOTALL)
    notes = json.loads(fenced[1] if fenced else response)
    if (
        not isinstance(notes, dict)
        or set(notes) != set(CHANGELOG_LOCALES)
        or not all(isinstance(body, str) for body in notes.values())
    ):
        raise ValueError("changelog output must contain en-US and zh-Hans text bodies")

    version = parse_version(args.version)
    build_number = int(args.build_number)
    root = Path(args.repo_root)
    heading = f"## v{version}-build.{build_number} ({args.platform}) - {args.date}"
    pull_requests = changelog_pull_requests(root, args.previous_tag)
    files = {}
    paths = changelog_paths(args.platform, version, build_number)
    for locale, relative in zip(CHANGELOG_LOCALES, paths, strict=True):
        path = root / relative
        body = notes[locale].replace("\r\n", "\n").replace("\r", "\n").strip()
        text = f"{heading}\n\n{body}\n"
        files[path] = finalized_changelog(text, path, version, build_number, args.platform, pull_requests)

    for path, text in files.items():
        path.write_text(text, encoding="utf-8", newline="\n")


def changelog_pull_requests(root, previous_tag):
    baseline = run_git(
        ["rev-parse", "--verify", "--end-of-options", f"{previous_tag}^{{commit}}"], cwd=root,
    )
    mainline = run_git(
        ["log", "--first-parent", "--format=%H %P%x09%s", f"{baseline}..HEAD", "--"], cwd=root,
    )
    pull_requests = {}
    for line in mainline.splitlines():
        history, _, subject = line.partition("\t")
        commit, *parents = history.split()
        merge = MERGE_PR_RE.match(subject)
        squash = SQUASH_PR_RE.search(subject)
        if len(parents) == 2 and merge:
            # Only commits introduced by this merge and still in the release
            # range inherit its PR. Adjacent log entries convey no ownership.
            introduced = run_git(
                ["rev-list", commit, f"^{parents[0]}", f"^{baseline}", "--"], cwd=root,
            )
            pull_requests.update(dict.fromkeys(introduced.splitlines(), merge[1]))
        elif len(parents) == 1 and squash:
            pull_requests[commit] = squash[1]
    return pull_requests


def attribute_changelog(body, pull_requests, path):
    lines = []
    for line in body.splitlines():
        line = GENERATED_PR_SUFFIX_RE.sub("", line)
        if GENERATED_PR_REF_RE.search(line):
            raise ValueError(f"changelog file {path} contains a direct PR reference")
        source = CHANGELOG_SOURCE_RE.search(line)
        if source:
            line = line[:source.start()].rstrip()
            pull_request = pull_requests.get(source[1])
            if pull_request and line.startswith("- "):
                line += f" (#{pull_request})"
        if UNRESOLVED_COMMIT_REF_RE.search(line):
            raise ValueError(f"changelog file {path} contains an unresolved commit reference")
        lines.append(line)
    return "\n".join(lines)


def finalized_changelog(content, path, version, build_number, platform, pull_requests):
    body = changelog_body(content, path, version, build_number, platform)
    body = attribute_changelog(body, pull_requests, path)
    finalized = f"{content.splitlines()[0]}\n\n{body}\n"
    changelog_body(finalized, path, version, build_number, platform)
    validate_note_size(platform, body, path)
    return finalized


def cmd_finalize_changelog(args):
    version = parse_version(args.version)
    build_number = int(args.build_number)
    root = Path(args.repo_root)
    pull_requests = changelog_pull_requests(root, args.previous_tag)
    pending = []
    for relative in changelog_paths(args.platform, version, build_number):
        path = root / relative
        content = path.read_text(encoding="utf-8")
        finalized = finalized_changelog(content, path, version, build_number, args.platform, pull_requests)
        pending.append((path, finalized))
    for path, finalized in pending:
        path.write_text(finalized, encoding="utf-8", newline="\n")


def fdroid_note(body, path):
    lines = [line.strip() for line in body.splitlines()]
    lines = [line for line in lines if line and not line.startswith("#")]
    if not lines:
        raise ValueError(f"changelog file {path} has no F-Droid release notes")

    # Preserve whole entries where possible. Reserve one character for the
    # final newline so the complete Fastlane file fits the limit.
    limit = MAX_FDROID_NOTE_CHARS - 1
    first = lines[0]
    if len(first) > limit:
        return first[:limit - 1].rstrip() + "…\n"
    result = first
    for line in lines[1:]:
        if len(result) + 1 + len(line) > limit:
            break
        result += "\n" + line
    return result + "\n"


def cmd_write_fdroid_changelog(args):
    version = parse_version(args.version)
    if not re.fullmatch(BUILD_RE, args.build_number):
        raise ValueError(f"invalid Android build number {args.build_number!r}")
    build_number = int(args.build_number)
    root = Path(args.repo_root)
    metadata = root / "fastlane/metadata/android"
    pending = []
    for locale, relative in zip(
        ("en-US", "zh-CN"), changelog_paths("android", version, build_number), strict=True
    ):
        source = root / relative
        body = assert_finalized_markdown(source, version, build_number, "android")
        target = metadata / locale / "changelogs" / f"{build_number}.txt"
        if target.exists():
            custom = target.read_text(encoding="utf-8")
            if not custom.strip() or len(custom) > MAX_FDROID_NOTE_CHARS:
                raise ValueError(f"F-Droid changelog {target} must have 1–{MAX_FDROID_NOTE_CHARS} characters")
        else:
            pending.append((target, fdroid_note(body, source)))
    for target, note in pending:
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(note, encoding="utf-8", newline="\n")


def clean_commit_body(body):
    lines = []
    for raw_line in body.replace("\r\n", "\n").splitlines():
        line = raw_line.strip()
        if not line:
            if lines and lines[-1] != "":
                lines.append("")
            continue
        if TRAILER_LINE_RE.match(line):
            continue
        lines.append(line)
    while lines and lines[-1] == "":
        lines.pop()
    text = " ".join(part for part in lines if part)
    text = re.sub(r"\s+", " ", text).strip()
    if len(text) > MAX_COMMIT_BODY_CHARS:
        text = text[: MAX_COMMIT_BODY_CHARS - 1].rstrip() + "…"
    return text


def format_path_group(paths, limit):
    if len(paths) <= limit:
        return ", ".join(paths)
    return ", ".join(paths[:limit]) + f" (+{len(paths) - limit} more)"


def render_commit_history(repo_root, platform, range_expression):
    raw = subprocess.check_output(
        [
            "git", "log", "--no-merges", "--name-only", "--no-renames", "-z",
            "--format=%x1e%H%x1f%s%x1f%b%x1f", "--end-of-options", range_expression, "--",
        ],
        cwd=repo_root,
    )
    entries = []
    for chunk in raw.split(b"\x1e"):
        if not chunk:
            continue
        parts = chunk.split(b"\x1f", 3)
        if len(parts) != 4:
            continue
        sha = parts[0].decode("utf-8", errors="replace").strip()
        subject = parts[1].decode("utf-8", errors="replace").strip()
        body = clean_commit_body(parts[2].decode("utf-8", errors="replace"))
        files = [
            item.decode("utf-8", errors="replace").strip("\n")
            for item in parts[3].lstrip(b"\x00\n").split(b"\x00")
            if item and item != b"\n"
        ]
        direct_paths = []
        shared_paths = []
        other_paths = []
        for path in files:
            scope = path_scope_for_platform(path, platform)
            if scope == "direct":
                direct_paths.append(path)
            elif scope == "shared-engine":
                shared_paths.append(path)
            elif not is_ignored_release_path(path) and release_platforms(path):
                other_paths.append(path)
        if not direct_paths and not shared_paths:
            continue

        scope_labels = []
        if direct_paths:
            scope_labels.append("direct")
        if shared_paths:
            if platform in MOBILE_PLATFORMS:
                scope_labels.append(f"shared-engine (compiled into {platform} via bindings/mobile)")
            else:
                scope_labels.append("shared-engine")

        block = [
            f"{sha} {subject}",
            f"Scope: {', '.join(scope_labels)}",
        ]
        if body:
            block.append(f"Summary: {body}")
        if direct_paths:
            block.append(f"Direct {platform} paths: {format_path_group(direct_paths, MAX_PATHS_PER_GROUP)}")
        if shared_paths:
            block.append(f"Shared engine paths: {format_path_group(shared_paths, MAX_PATHS_PER_GROUP)}")
        if other_paths:
            block.append(f"Other platform paths: {format_path_group(other_paths, MAX_OTHER_PATHS)}")
        entries.append("\n".join(block))

    if not entries:
        return f"(No product code changes matched {platform} in {range_expression}.)\n", False

    selected = []
    total_bytes = 0
    truncated = False
    for entry in entries:
        encoded = (entry + "\n\n").encode("utf-8")
        if total_bytes + len(encoded) > MAX_PROMPT_HISTORY_BYTES:
            truncated = True
            break
        selected.append(entry)
        total_bytes += len(encoded)
    return "\n\n".join(selected) + "\n", truncated


def cmd_render_prompt(args):
    version = parse_version(args.version)
    build_number = int(args.build_number)
    if args.github_output and args.platform in DAILY_ALPHA_WORKFLOWS:
        changed = run_git(
            [
                "log", "--format=", "--name-only", "--no-renames", "-z",
                "--diff-merges=first-parent", "--end-of-options", args.range_expression, "--",
            ],
            cwd=args.repo_root,
        )
        if not any(args.platform in release_platforms(path) for path in changed.split("\0")):
            write_github_output(args.github_output, {"maintenance": json.dumps(MAINTENANCE_CHANGELOG)})
            return

    template = Path(args.template).read_text(encoding="utf-8")
    release_date = args.date or dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%d")
    scope_hints = {
        "desktop": (
            "Desktop app (macOS/Windows/Linux GUI, Quick Panel, tray, updater, sync UX, "
            "shared Go Engine in `engine/` and shared `internal/`, and bundled CLI/service behavior noticeable to desktop users)."
        ),
        "cli": (
            "Standalone CLI and headless daemon (`unic`, `unicd`, `uniclip`, CLI flags, migration, "
            "npm package behavior, and shared Go Engine in `engine/` and shared `internal/`)."
        ),
        "android": (
            "Android app (`app/expo/` Android behavior, `bindings/mobile/`, and the in-process Go Engine compiled from "
            "`engine/`, shared `internal/`, `plugin/`, and `sourceapp/` — including sync, pairing, clipboard handling, "
            "Relay/LAN transport, Android migration, and sharing)."
        ),
        "ios": (
            "iOS app (`app/expo/` iOS behavior, Share Extension, Keyboard Extension, `bindings/mobile/`, and the in-process "
            "Go Engine compiled from `engine/`, shared `internal/`, `plugin/`, and `sourceapp/` — including sync, pairing, "
            "clipboard handling, Relay/LAN transport, iOS migration, and sharing)."
        ),
    }
    replacements = {
        "{{PLATFORM}}": args.platform,
        "{{PLATFORM_SCOPE}}": scope_hints[args.platform],
        "{{CHANNEL}}": args.channel,
        "{{IS_PRERELEASE}}": "false" if args.channel == "stable" else "true",
        "{{VERSION}}": version,
        "{{BUILD_NUMBER}}": str(build_number),
        "{{IDENTITY}}": f"v{version}-build.{build_number}",
        "{{PREVIOUS_TAG}}": args.previous_tag,
        "{{PREVIOUS_VERSION}}": args.previous_version,
        "{{RANGE_EXPRESSION}}": args.range_expression,
        "{{RELEASE_DATE}}": release_date,
    }
    rendered = template
    for token, value in replacements.items():
        rendered = rendered.replace(token, value)

    history_text, truncated = render_commit_history(args.repo_root, args.platform, args.range_expression)
    if truncated:
        rendered += "\nOnly the newest commit summaries fit below. Use the full comparison range if needed.\n"
    rendered += "\n## Commit summaries\n\n" + history_text

    if args.output:
        Path(args.output).write_text(rendered, encoding="utf-8")
    if args.github_output:
        write_github_output(args.github_output, {"prompt": rendered})
    if not args.output and not args.github_output:
        sys.stdout.write(rendered)


def parse_release_branch(branch):
    match = BRANCH_RE.fullmatch(branch.strip())
    if not match:
        raise ValueError(
            f"invalid release branch {branch!r}; expected release/<platform>-<channel>-v<version>-build.<number>"
        )
    return {
        "platform": match.group("platform"),
        "channel": match.group("channel"),
        "version": match.group("version"),
        "build_number": int(match.group("build")),
        "identity": f"v{match.group('version')}-build.{match.group('build')}",
    }


def dispatch_plan(platform, channel):
    if platform == "desktop":
        return [{"workflow": "release-cli.yml", "mode": "joint", "channel": channel}]
    if platform == "cli":
        return [
            {"workflow": "release-cli.yml", "mode": "standalone", "channel": channel}
        ]
    if platform == "mobile":
        return [
            {"workflow": "release-android.yml", "channel": channel, "publish": True},
            {"workflow": "release-ios.yml", "channel": channel, "publish": True},
        ]
    if platform == "android":
        return [{"workflow": "release-android.yml", "channel": channel, "publish": True}]
    if platform == "ios":
        return [{"workflow": "release-ios.yml", "channel": channel, "publish": True}]
    raise ValueError(f"unsupported platform: {platform}")


def cmd_parse_branch(args):
    info = parse_release_branch(args.branch)
    root = Path(args.repo_root)
    if args.validate_repo:
        metadata_path = Path(args.metadata) if args.metadata else root / "release/products.toml"
        data = tomllib.loads(metadata_path.read_text(encoding="utf-8"))
        products = data["products"]
        platform = info["platform"]
        version = info["version"]
        build_number = info["build_number"]

        if platform == "desktop":
            if products["desktop"]["version"] != version:
                raise ValueError(
                    f"products.desktop.version ({products['desktop']['version']}) != branch version ({version})"
                )
            if (
                info["channel"] != "stable"
                and products["desktop"]["build_number"] != build_number
            ):
                raise ValueError(
                    f"products.desktop.build_number ({products['desktop']['build_number']}) != branch build ({build_number})"
                )
        elif platform == "cli":
            if (products["cli"]["version"], products["cli"]["build_number"]) != (
                version,
                build_number,
            ):
                raise ValueError("products.cli identity does not match release branch")
        elif platform == "mobile":
            for mobile_product in ("android", "ios"):
                if (
                    products[mobile_product]["version"],
                    products[mobile_product]["build_number"],
                ) != (version, build_number):
                    raise ValueError(
                        f"products.{mobile_product} identity does not match release branch"
                    )
        else:
            if (products[platform]["version"], products[platform]["build_number"]) != (
                version,
                build_number,
            ):
                raise ValueError(
                    f"products.{platform} identity does not match release branch"
                )

        validate_changelogs(root, platform, version, build_number)

    dispatches = dispatch_plan(info["platform"], info["channel"])
    result = {
        **info,
        "workflows": ",".join(item["workflow"] for item in dispatches),
    }
    if args.github_output:
        write_github_output(args.github_output, result)
    print(json.dumps({**result, "dispatches": dispatches}, indent=2, sort_keys=True))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)

    p = sub.add_parser("plan")
    p.add_argument("--platform", choices=PLATFORMS, required=True)
    p.add_argument("--channel", choices=CHANNELS, required=True)
    p.add_argument("--version", default="")
    p.add_argument("--metadata", default=str(ROOT / "release/products.toml"))
    p.add_argument("--repo", default=REPO)
    p.add_argument("--repo-root", default=str(ROOT))
    p.add_argument("--local-only", action="store_true")
    p.add_argument("--daily-alpha", action="store_true")
    p.add_argument("--offline-inventory", default="")
    p.add_argument("--github-output", default="")
    p.add_argument("--json-output", default="")

    p = sub.add_parser("merge-daily-alpha")
    p.add_argument("--repo", required=True)
    p.add_argument("--pr", required=True)
    p.add_argument("--branch", required=True)
    p.add_argument("--head", required=True)

    p = sub.add_parser("bump")
    p.add_argument("--platform", choices=PLATFORMS, required=True)
    p.add_argument("--channel", choices=CHANNELS, default="alpha")
    p.add_argument("--version", required=True)
    p.add_argument("--build-number", required=True)
    p.add_argument("--metadata", default=str(ROOT / "release/products.toml"))

    p = sub.add_parser("init-changelog")
    p.add_argument("--platform", choices=PLATFORMS, required=True)
    p.add_argument("--version", required=True)
    p.add_argument("--build-number", required=True)
    p.add_argument("--date", default="")
    p.add_argument("--repo-root", default=str(ROOT))

    p = sub.add_parser("validate-changelog")
    p.add_argument("--platform", choices=PLATFORMS, required=True)
    p.add_argument("--version", required=True)
    p.add_argument("--build-number", required=True)
    p.add_argument("--repo-root", default=str(ROOT))

    p = sub.add_parser("write-changelog")
    p.add_argument("--platform", choices=CHANGELOG_PLATFORMS, required=True)
    p.add_argument("--version", required=True)
    p.add_argument("--build-number", required=True)
    p.add_argument("--date", required=True)
    p.add_argument("--previous-tag", required=True)
    p.add_argument("--repo-root", default=str(ROOT))

    p = sub.add_parser("finalize-changelog")
    p.add_argument("--platform", choices=CHANGELOG_PLATFORMS, required=True)
    p.add_argument("--version", required=True)
    p.add_argument("--build-number", required=True)
    p.add_argument("--previous-tag", required=True)
    p.add_argument("--repo-root", default=str(ROOT))

    p = sub.add_parser("write-fdroid-changelog")
    p.add_argument("--version", required=True)
    p.add_argument("--build-number", required=True)
    p.add_argument("--repo-root", default=str(ROOT))

    p = sub.add_parser("render-prompt")
    p.add_argument("--template", default=str(ROOT / ".github/prompts/prepare-release-changelog.codex.md"))
    p.add_argument("--platform", choices=CHANGELOG_PLATFORMS, required=True)
    p.add_argument("--channel", choices=CHANNELS, required=True)
    p.add_argument("--version", required=True)
    p.add_argument("--build-number", required=True)
    p.add_argument("--previous-tag", required=True)
    p.add_argument("--previous-version", required=True)
    p.add_argument("--range-expression", required=True)
    p.add_argument("--repo-root", default=str(ROOT))
    p.add_argument("--date", default="")
    p.add_argument("--output", default="")
    p.add_argument("--github-output", default="")

    p = sub.add_parser("parse-branch")
    p.add_argument("--branch", required=True)
    p.add_argument("--validate-repo", action="store_true")
    p.add_argument("--metadata", default="")
    p.add_argument("--repo-root", default=str(ROOT))
    p.add_argument("--github-output", default="")

    args = parser.parse_args()
    handlers = {
        "plan": cmd_plan,
        "merge-daily-alpha": cmd_merge_daily_alpha,
        "bump": cmd_bump,
        "init-changelog": cmd_init_changelog,
        "validate-changelog": cmd_validate_changelog,
        "write-changelog": cmd_write_changelog,
        "finalize-changelog": cmd_finalize_changelog,
        "write-fdroid-changelog": cmd_write_fdroid_changelog,
        "render-prompt": cmd_render_prompt,
        "parse-branch": cmd_parse_branch,
    }
    handlers[args.command](args)


if __name__ == "__main__":
    main()
