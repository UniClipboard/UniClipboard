#!/usr/bin/env python3
"""Plan, render LLM prompts for, validate, and extract iOS App Store version changelogs."""

from __future__ import annotations

import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tomllib
from urllib.parse import quote, urlencode, urlparse

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/release"))

import ios_profiles  # noqa: E402
import prepare_release  # noqa: E402
from mobile import mobile_metadata  # noqa: E402
from release_source import require_source  # noqa: E402

PROMPT_TEMPLATE = ROOT / ".github/prompts/ios-appstore-changelog.codex.md"
APPSTORE_LOCALES = ("en-US", "zh-Hans")
MAX_APPSTORE_UTF8_BYTES = 4000
MAX_APPSTORE_UTF16_UNITS = 4000

LIVE_VERSION_STATES = frozenset({
    "READY_FOR_SALE",
    "READY_FOR_DISTRIBUTION",
})
HISTORICAL_LIVE_STATES = frozenset({
    "REPLACED_WITH_NEW_VERSION",
})
SHIPPED_APPSTORE_STATES = LIVE_VERSION_STATES | HISTORICAL_LIVE_STATES
UNCERTAIN_HISTORY_STATES = frozenset({
    "REMOVED_FROM_SALE",
    "DEVELOPER_REMOVED_FROM_SALE",
    "PREORDER_READY_FOR_SALE",
})
NON_SHIPPED_KNOWN_STATES = frozenset({
    "ACCEPTED",
    "DEVELOPER_REJECTED",
    "IN_REVIEW",
    "INVALID_BINARY",
    "METADATA_REJECTED",
    "PENDING_APPLE_RELEASE",
    "PENDING_CONTRACT",
    "PENDING_DEVELOPER_RELEASE",
    "PREPARE_FOR_SUBMISSION",
    "PROCESSING_FOR_APP_STORE",
    "PROCESSING_FOR_DISTRIBUTION",
    "READY_FOR_REVIEW",
    "REJECTED",
    "WAITING_FOR_EXPORT_COMPLIANCE",
    "WAITING_FOR_REVIEW",
    "NOT_APPLICABLE",
})
ALL_KNOWN_ASC_STATES = SHIPPED_APPSTORE_STATES | UNCERTAIN_HISTORY_STATES | NON_SHIPPED_KNOWN_STATES
_EQUIVALENT_ASC_STATES = {
    "READY_FOR_DISTRIBUTION": "READY_FOR_SALE",
    "PROCESSING_FOR_DISTRIBUTION": "PROCESSING_FOR_APP_STORE",
}

SEMVER_RE = re.compile(r"^(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)$")
BUILD_NUMBER_RE = re.compile(r"^[1-9][0-9]{0,8}\Z")
IOS_TAG_RE = re.compile(r"^ios/v(\d+\.\d+\.\d+)-build\.(\d+)$")
BUILD_CHANGELOG_RE = re.compile(r"^v(\d+\.\d+\.\d+)-build\.(\d+)(\.zh)?\.md$")
PR_REF_RE = re.compile(r"[\(\（]#\d+[\)\）]")
MD_HEADING_RE = re.compile(r"^#{1,6}\s+", re.MULTILINE)
FORBIDDEN_MARKERS = ("<!--", "-->", "TODO", "TBD")


def semver_tuple(version: str) -> tuple[int, int, int]:
    if not SEMVER_RE.fullmatch(version):
        raise ValueError(f"invalid iOS version {version!r}; expected canonical X.Y.Z semver")
    major, minor, patch = (int(part) for part in version.split("."))
    return (major, minor, patch)


def safe_service_base(value: str, fixture: bool = False) -> str:
    parsed = urlparse(value)
    if (
        parsed.username is not None
        or parsed.password is not None
        or parsed.params
        or parsed.query
        or parsed.fragment
        or not parsed.hostname
    ):
        raise ValueError("unsafe service URL")
    if fixture:
        if (
            parsed.scheme != "http"
            or parsed.hostname != "127.0.0.1"
            or parsed.path not in ("", "/")
        ):
            raise ValueError("fixture requires loopback http://127.0.0.1 URL")
    elif parsed.scheme != "https":
        raise ValueError("service must use HTTPS")
    return value.rstrip("/")


def normalize_version(raw: str, repo_root: Path) -> str:
    cleaned = raw.strip().lstrip("vV")
    if not cleaned:
        return mobile_metadata("ios", repo_root / "release/products.toml")["version"]
    if not SEMVER_RE.fullmatch(cleaned):
        raise ValueError(f"invalid iOS version {raw!r}; expected canonical X.Y.Z semver")
    return cleaned


def appstore_changelog_paths(version: str) -> tuple[str, str]:
    base = f"release/changelogs/ios/v{version}"
    return (f"{base}.md", f"{base}.zh.md")


def _parse_products_ios_build(raw: str) -> tuple[str, int] | None:
    ios_cfg = tomllib.loads(raw).get("products", {}).get("ios")
    if not isinstance(ios_cfg, dict):
        return None
    ver = ios_cfg.get("version")
    build = ios_cfg.get("build_number")
    floor = ios_cfg.get("legacy_build_floor", 0)
    targets = ios_cfg.get("targets")
    if (
        not isinstance(ver, str)
        or not SEMVER_RE.fullmatch(ver)
        or type(build) is not int
        or build <= 0
        or not isinstance(targets, list)
        or not targets
        or (type(floor) is int and build <= floor)
    ):
        return None
    return (ver, build)


def discover_ios_builds_in_range(
    repo_root: Path,
    target_ref: str,
    target_version: str,
    after_version_build: tuple[str, int],
    *,
    max_build: int | None = None,
    prev_tag: str | None = None,
    read_working_tree: bool = False,
) -> set[tuple[str, int]]:
    """Discover iOS builds in (after_version_build, target] independently of existing changelog files."""
    lower_key = (semver_tuple(after_version_build[0]), after_version_build[1])
    upper_key = (semver_tuple(target_version), max_build if max_build is not None else 10**9)
    if lower_key >= upper_key:
        raise ValueError(
            f"baseline {after_version_build[0]}-build.{after_version_build[1]} "
            f"is not older than target {target_version}-build.{upper_key[1]}"
        )
    target_sha = subprocess.check_output(
        ["git", "-C", str(repo_root), "rev-parse", "--verify", f"{target_ref}^{{commit}}"],
        text=True,
    ).strip()

    discovered: set[tuple[str, int]] = set()

    def maybe_add(item_ver: str, item_build: int) -> None:
        if not SEMVER_RE.fullmatch(item_ver) or item_build <= 0:
            return
        key = (semver_tuple(item_ver), item_build)
        if lower_key < key <= upper_key:
            discovered.add((item_ver, item_build))

    # Source A: Ancestor ios/v* tags merged into target_sha (excludes unmerged side branches and future tags).
    merged_tags = subprocess.check_output(
        ["git", "-C", str(repo_root), "tag", "--merged", target_sha, "--list", "ios/v*"],
        text=True,
    ).splitlines()
    for tag in merged_tags:
        match = IOS_TAG_RE.match(tag.strip())
        if match:
            maybe_add(match.group(1), int(match.group(2)))

    # Source B: First-parent release/products.toml [products.ios] history (catches untagged builds like build 236).
    is_initial = after_version_build == ("0.0.0", 0)
    if not is_initial:
        resolved_prev_tag = prev_tag or f"ios/v{after_version_build[0]}-build.{after_version_build[1]}"
        prev_tag_sha = verify_release_baseline(repo_root, resolved_prev_tag, target_sha)
        rev_range = f"{prev_tag_sha}..{target_sha}"
    else:
        rev_range = target_sha
    product_commits = subprocess.check_output(
        ["git", "-C", str(repo_root), "rev-list", "--first-parent", "--reverse", rev_range, "--", "release/products.toml"],
        text=True,
    ).splitlines()
    candidate_commits = list(dict.fromkeys([*product_commits, target_sha]))
    for sha in candidate_commits:
        show_res = subprocess.run(
            ["git", "-C", str(repo_root), "show", f"{sha}:release/products.toml"],
            capture_output=True,
            text=True,
        )
        if show_res.returncode != 0:
            continue
        parsed_build = _parse_products_ios_build(show_res.stdout)
        if parsed_build is None:
            continue
        if is_initial:
            has_changelogs = subprocess.run(
                [
                    "git", "-C", str(repo_root), "ls-tree", "-r", "--name-only", sha,
                    "--", "release/changelogs/ios", "release/changelogs/mobile",
                ],
                capture_output=True,
                text=True,
            )
            if has_changelogs.returncode != 0 or not has_changelogs.stdout.strip():
                continue
        maybe_add(*parsed_build)

    if read_working_tree:
        wt_products = repo_root / "release/products.toml"
        if wt_products.is_file():
            parsed_wt = _parse_products_ios_build(wt_products.read_text(encoding="utf-8"))
            if parsed_wt is not None:
                maybe_add(*parsed_wt)

    # Source C: Committed or working-tree changelog filenames in range (catches builds with partial/legacy files).
    if read_working_tree:
        for product in ("ios", "mobile"):
            directory = repo_root / f"release/changelogs/{product}"
            if not directory.is_dir():
                continue
            for entry in directory.iterdir():
                match = BUILD_CHANGELOG_RE.match(entry.name)
                if match:
                    maybe_add(match.group(1), int(match.group(2)))
    else:
        ls_res = subprocess.run(
            [
                "git", "-C", str(repo_root), "ls-tree", "-r", "--name-only", target_sha,
                "--", "release/changelogs/ios", "release/changelogs/mobile",
            ],
            capture_output=True,
            text=True,
            check=True,
        )
        for relpath in ls_res.stdout.splitlines():
            match = BUILD_CHANGELOG_RE.match(Path(relpath).name)
            if match:
                maybe_add(match.group(1), int(match.group(2)))

    return discovered


def find_version_build_changelogs(
    repo_root: Path,
    version: str,
    *,
    after_version_build: tuple[str, int] | None = None,
    max_build: int | None = None,
    target_ref: str = "HEAD",
    prev_tag: str | None = None,
    read_working_tree: bool = True,
) -> list[tuple[str, int, str, str]]:
    """Return sorted (version, build_number, en_rel_path, zh_rel_path) for (after_version_build, version]."""
    target_key = (semver_tuple(version), max_build if max_build is not None else 10**9)
    lower_key = (
        (semver_tuple(after_version_build[0]), after_version_build[1])
        if after_version_build is not None
        else None
    )
    by_key: dict[tuple[str, int], dict[str, dict[str, str]]] = {}
    for product in ("ios", "mobile"):
        directory = repo_root / f"release/changelogs/{product}"
        if not directory.is_dir():
            continue
        for entry in directory.iterdir():
            match = BUILD_CHANGELOG_RE.match(entry.name)
            if not match:
                continue
            item_ver = match.group(1)
            if not SEMVER_RE.fullmatch(item_ver):
                continue
            build_num = int(match.group(2))
            if build_num <= 0:
                continue
            item_semver = semver_tuple(item_ver)
            item_sort_key = (item_semver, build_num)
            if lower_key is not None:
                if not (lower_key < item_sort_key <= target_key):
                    continue
            else:
                if item_ver != version or (max_build is not None and build_num > max_build):
                    continue
            lang = "zh" if match.group(3) else "en"
            by_key.setdefault((item_ver, build_num), {}).setdefault(product, {})[lang] = (
                f"release/changelogs/{product}/{entry.name}"
            )
    if after_version_build is not None:
        discovered = discover_ios_builds_in_range(
            repo_root,
            target_ref,
            version,
            after_version_build,
            max_build=max_build,
            prev_tag=prev_tag,
            read_working_tree=read_working_tree,
        )
    else:
        discovered = set(by_key)
    result = []
    for item_ver, build_num in sorted(discovered, key=lambda pair: (semver_tuple(pair[0]), pair[1])):
        variants = by_key.get((item_ver, build_num))
        if not variants:
            raise ValueError(
                f"missing bilingual ios changelog for v{item_ver}-build.{build_num}"
            )
        product = "ios" if "ios" in variants else "mobile"
        pair = variants[product]
        if set(pair) != {"en", "zh"}:
            raise ValueError(
                f"incomplete bilingual {product} changelog for v{item_ver}-build.{build_num}"
            )
        for lang in ("en", "zh"):
            prepare_release.assert_finalized_markdown(
                repo_root / pair[lang], item_ver, build_num, product
            )
        result.append((item_ver, build_num, pair["en"], pair["zh"]))
    return result


def _resolve_asc_row_state(attrs: dict, version: str) -> str:
    """Resolve authoritative ASC version state, preferring appVersionState and rejecting conflicts."""
    version_state = (attrs.get("appVersionState") or "").strip()
    store_state = (attrs.get("appStoreState") or "").strip()
    for label, state in (("appVersionState", version_state), ("appStoreState", store_state)):
        if state and state not in ALL_KNOWN_ASC_STATES:
            raise ValueError(f"unrecognized App Store Connect {label} {state!r} for iOS {version}")
    if version_state and store_state:
        norm_v = _EQUIVALENT_ASC_STATES.get(version_state, version_state)
        norm_s = _EQUIVALENT_ASC_STATES.get(store_state, store_state)
        if norm_v != norm_s:
            raise ValueError(
                f"conflicting App Store Connect states for iOS {version}: "
                f"appVersionState={version_state!r}, appStoreState={store_state!r}"
            )
    state = version_state or store_state
    if not state:
        raise ValueError(f"missing App Store Connect version state for iOS {version}")
    return state


def query_asc_version_inventory(
    api_base: str,
    app_id: str,
    token: str,
    *,
    fixture: bool | None = None,
) -> tuple[list[dict], list[dict]]:
    """Query App Store Connect for unambiguously shipped and uncertain/removed iOS versions."""
    query = urlencode({
        "filter[platform]": "IOS",
        "include": "build",
        "limit": 200,
    })
    rows, included = ios_profiles.asc_get_all(
        api_base,
        f"/v1/apps/{quote(app_id, safe='')}/appStoreVersions?{query}",
        token,
        fixture=fixture,
    )
    builds_by_id = {
        row["id"]: row
        for row in included
        if row.get("type") == "builds"
    }
    shipped: list[dict] = []
    uncertain: list[dict] = []
    seen_live_versions: dict[str, tuple[str, int]] = {}
    seen_tuples: dict[tuple[str, int, str], str] = {}
    for row in rows:
        attrs = row.get("attributes") or {}
        platform = attrs.get("platform", "IOS")
        if platform != "IOS":
            continue
        version = (attrs.get("versionString") or "").strip()
        state = _resolve_asc_row_state(attrs, version or row.get("id", "unknown"))
        if state not in SHIPPED_APPSTORE_STATES and state not in UNCERTAIN_HISTORY_STATES:
            continue
        if not SEMVER_RE.fullmatch(version):
            raise ValueError(f"invalid shipped App Store Connect iOS version {version!r}")
        build_rel = ((row.get("relationships") or {}).get("build") or {}).get("data") or {}
        build_id = build_rel.get("id", "")
        build_obj = builds_by_id.get(build_id) if build_id else None
        if build_obj is None:
            fetched = ios_profiles.asc_request(
                api_base,
                f"/v1/appStoreVersions/{quote(row['id'], safe='')}/build",
                token,
                fixture=fixture,
            ).get("data")
            if isinstance(fetched, dict):
                build_obj = fetched
                build_id = fetched.get("id", build_id)
        build_str = ((build_obj or {}).get("attributes") or {}).get("version", "")
        if not isinstance(build_str, str) or not BUILD_NUMBER_RE.fullmatch(build_str):
            if state in UNCERTAIN_HISTORY_STATES:
                uncertain.append({
                    "app_store_version_id": row["id"],
                    "version": version,
                    "build_number": None,
                    "app_store_state": state,
                    "build_id": build_id,
                })
                continue
            raise ValueError(
                f"shipped App Store Connect iOS version {version} ({state}) is missing a canonical build number"
            )
        build_num = int(build_str)
        if state in UNCERTAIN_HISTORY_STATES:
            uncertain.append({
                "app_store_version_id": row["id"],
                "version": version,
                "build_number": build_num,
                "app_store_state": state,
                "build_id": build_id,
            })
            continue
        if state in LIVE_VERSION_STATES:
            prev_live = seen_live_versions.get(version)
            if prev_live is not None:
                raise ValueError(
                    f"ambiguous live App Store Connect iOS records for {version}"
                )
            seen_live_versions[version] = (row["id"], build_num)
        tuple_key = (version, build_num, state)
        if tuple_key in seen_tuples and seen_tuples[tuple_key] != build_id:
            raise ValueError(
                f"conflicting App Store Connect build bindings for iOS {version} ({build_num})"
            )
        seen_tuples[tuple_key] = build_id
        shipped.append({
            "app_store_version_id": row["id"],
            "version": version,
            "build_number": build_num,
            "app_store_state": state,
            "build_id": build_id,
        })
    return shipped, uncertain


def query_asc_shipped_versions(
    api_base: str,
    app_id: str,
    token: str,
    *,
    fixture: bool | None = None,
) -> list[dict]:
    """Query App Store Connect for unambiguously shipped iOS App Store versions and exact builds."""
    shipped, _ = query_asc_version_inventory(api_base, app_id, token, fixture=fixture)
    return shipped


def verify_target_live_on_appstore(
    shipped_versions: list[dict],
    target_version: str,
    target_build: int,
) -> dict:
    """Require exactly one currently live App Store Connect record matching (target_version, target_build)."""
    live_matches = [
        item for item in shipped_versions
        if item["version"] == target_version and item["app_store_state"] in LIVE_VERSION_STATES
    ]
    if not live_matches:
        raise ValueError(
            f"iOS {target_version} (build {target_build}) is not live on the App Store (expected READY_FOR_SALE or READY_FOR_DISTRIBUTION)"
        )
    if len(live_matches) > 1:
        raise ValueError(
            f"ambiguous live App Store Connect records for iOS {target_version}"
        )
    record = live_matches[0]
    if record["build_number"] != target_build:
        raise ValueError(
            f"App Store live iOS {target_version} is bound to build {record['build_number']}, not {target_build}"
        )
    return record


def verify_release_baseline(repo_root: Path, tag: str, target_source_sha: str) -> str:
    """Require a reachable release or the verified metadata head of its merged PR."""
    probe = subprocess.run(
        ["git", "-C", str(repo_root), "rev-parse", "--verify", "--quiet", f"refs/tags/{tag}^{{commit}}"],
        capture_output=True,
        text=True,
    )
    if probe.returncode != 0:
        raise ValueError(f"baseline git tag {tag!r} does not exist in {repo_root}")
    tag_sha = probe.stdout.strip()
    try:
        require_source(tag_sha, target_source_sha, repo_root, offline=not os.getenv("GH_TOKEN"))
    except (ValueError, subprocess.CalledProcessError) as error:
        raise ValueError(
            f"baseline git tag {tag!r} ({tag_sha}) is not an ancestor or merged release of {target_source_sha}"
        ) from error
    return tag_sha


def resolve_previous_live_baseline(
    target_version: str,
    target_build: int | None,
    shipped_versions: list[dict],
    repo_root: Path,
    target_source_sha: str,
    *,
    allow_initial: bool = False,
    uncertain_versions: list[dict] | tuple[dict, ...] = (),
) -> tuple[str, str, int] | None:
    """Resolve the highest shipped App Store (version, build) strictly older than target and verify git ancestry."""
    target_semver = semver_tuple(target_version)
    if target_build is None:
        candidates = [
            item for item in shipped_versions
            if semver_tuple(item["version"]) < target_semver
        ]
        uncertain_older = [
            item for item in uncertain_versions
            if semver_tuple(item["version"]) < target_semver
        ]
    else:
        target_key = (target_semver, target_build)
        candidates = [
            item for item in shipped_versions
            if (semver_tuple(item["version"]), item["build_number"]) < target_key
        ]
        uncertain_older = [
            item for item in uncertain_versions
            if (
                semver_tuple(item["version"]) < target_semver
                or (
                    semver_tuple(item["version"]) == target_semver
                    and (item.get("build_number") is None or item["build_number"] < target_build)
                )
            )
        ]
    if not candidates:
        if uncertain_older:
            summary = ", ".join(
                f"{item['version']} ({item['app_store_state']})"
                for item in uncertain_older
            )
            raise ValueError(
                f"cannot treat iOS {target_version} as an initial release because uncertain/removed-only "
                f"App Store version(s) exist without a confirmed prior live version: {summary}"
            )
        if allow_initial:
            return None
        raise ValueError(
            f"no prior shipped App Store iOS baseline found before {target_version}"
            + (f" (build {target_build})" if target_build is not None else "")
            + "; pass --allow-initial-release only for an initial App Store release"
        )
    best_key = max(
        (semver_tuple(item["version"]), item["build_number"])
        for item in candidates
    )
    best_items = [
        item for item in candidates
        if (semver_tuple(item["version"]), item["build_number"]) == best_key
    ]
    if len({item["build_id"] for item in best_items}) > 1:
        raise ValueError(
            f"ambiguous shipped App Store baseline at {best_items[0]['version']} build {best_items[0]['build_number']}"
        )
    prev = best_items[0]
    prev_tag = f"ios/v{prev['version']}-build.{prev['build_number']}"
    verify_release_baseline(repo_root, prev_tag, target_source_sha)
    return prev_tag, prev["version"], prev["build_number"]


def build_plan(
    repo_root: Path,
    version_raw: str,
    *,
    key_id: str = "",
    issuer_id: str = "",
    key_path: Path | None = None,
    api_base: str = ios_profiles.ASC_API,
    previous_version: str = "",
    previous_build: int | None = None,
    allow_initial: bool = False,
    fixture: bool = False,
) -> dict:
    version = normalize_version(version_raw, repo_root)
    head_sha = subprocess.check_output(
        ["git", "-C", str(repo_root), "rev-parse", "HEAD"],
        text=True,
    ).strip()
    has_asc = bool(key_id.strip() or issuer_id.strip() or key_path is not None)
    has_explicit = bool(previous_version.strip() or previous_build is not None)
    if has_asc and has_explicit:
        raise ValueError("cannot combine App Store Connect credentials with explicit --previous-version/--previous-build")
    if has_asc:
        if not (key_id.strip() and issuer_id.strip() and key_path is not None):
            raise ValueError("App Store Connect baseline lookup requires --key-id, --issuer-id, and --key-path")
        safe_api = safe_service_base(api_base, fixture)
        product = mobile_metadata("ios", repo_root / "release/products.toml")
        token = ios_profiles.make_asc_jwt(key_id, issuer_id, key_path)
        app_id = ios_profiles.asc_app_id(safe_api, product["application_id"], token, fixture=fixture)
        shipped, uncertain = query_asc_version_inventory(safe_api, app_id, token, fixture=fixture)
        baseline = resolve_previous_live_baseline(
            version,
            None,
            shipped,
            repo_root,
            head_sha,
            allow_initial=allow_initial,
            uncertain_versions=uncertain,
        )
    elif has_explicit:
        if not previous_version.strip() or previous_build is None or previous_build <= 0:
            raise ValueError("explicit baseline requires both --previous-version and positive --previous-build")
        prev_ver = previous_version.strip().lstrip("vV")
        if semver_tuple(prev_ver) >= semver_tuple(version):
            raise ValueError(f"previous version {prev_ver} must be older than target version {version}")
        prev_tag = f"ios/v{prev_ver}-build.{previous_build}"
        verify_release_baseline(repo_root, prev_tag, head_sha)
        baseline = (prev_tag, prev_ver, previous_build)
    elif allow_initial:
        baseline = None
    else:
        raise ValueError(
            "authoritative App Store baseline is required: provide ASC credentials (--key-id/--issuer-id/--key-path), "
            "explicit --previous-version/--previous-build, or --allow-initial-release"
        )

    if baseline is not None:
        prev_tag, prev_version, prev_build = baseline
        range_expr = f"{prev_tag}..HEAD"
        after_vb = (prev_version, prev_build)
    else:
        prev_tag, prev_version, prev_build = "", "", 0
        range_expr = "HEAD"
        after_vb = ("0.0.0", 0)

    en_path, zh_path = appstore_changelog_paths(version)
    builds = find_version_build_changelogs(
        repo_root,
        version,
        after_version_build=after_vb,
        target_ref=head_sha,
        prev_tag=prev_tag or None,
        read_working_tree=True,
    )
    if not builds:
        raise ValueError(f"missing bilingual per-build iOS changelogs for v{version}")
    return {
        "version": version,
        "branch": f"ios-appstore/v{version}",
        "previous_tag": prev_tag or "none",
        "previous_version": prev_version or "none",
        "previous_build": prev_build,
        "range_expression": range_expr,
        "changelog_en": en_path,
        "changelog_zh": zh_path,
        "build_numbers": [b[1] for b in builds],
        "build_changelogs": [
            {"version": b[0], "build_number": b[1], "en": b[2], "zh": b[3]} for b in builds
        ],
    }


def expected_heading(version: str, release_date: str | None = None) -> str:
    if release_date is not None:
        return f"## v{version} (ios-appstore) - {release_date}"
    return f"## v{version} (ios-appstore) - "


def init_appstore_changelogs(repo_root: Path, version: str, release_date: str) -> tuple[Path, Path]:
    en_rel, zh_rel = appstore_changelog_paths(version)
    en_path = repo_root / en_rel
    zh_path = repo_root / zh_rel
    en_path.parent.mkdir(parents=True, exist_ok=True)
    header = expected_heading(version, release_date)
    en_path.write_text(
        f"{header}\n\n"
        f"<!-- Replace with synthesized English App Store What's New copy for v{version} -->\n",
        encoding="utf-8",
    )
    zh_path.write_text(
        f"{header}\n\n"
        f"<!-- Replace with synthesized Simplified Chinese App Store release notes for v{version} -->\n",
        encoding="utf-8",
    )
    return en_path, zh_path


def render_appstore_prompt(
    repo_root: Path,
    version: str,
    previous_tag: str,
    previous_version: str,
    range_expression: str,
    release_date: str,
    template_path: Path = PROMPT_TEMPLATE,
    previous_build: int | None = None,
) -> str:
    en_rel, zh_rel = appstore_changelog_paths(version)
    head_sha = subprocess.check_output(
        ["git", "-C", str(repo_root), "rev-parse", "HEAD"],
        text=True,
    ).strip()
    resolved_prev_build = previous_build
    resolved_prev_ver = "" if previous_version in ("", "none") else previous_version
    resolved_prev_tag = None
    if previous_tag not in ("", "none"):
        verify_release_baseline(repo_root, previous_tag, head_sha)
        resolved_prev_tag = previous_tag
        tag_match = IOS_TAG_RE.match(previous_tag)
        if tag_match:
            resolved_prev_ver = resolved_prev_ver or tag_match.group(1)
            if resolved_prev_build is None:
                resolved_prev_build = int(tag_match.group(2))
    after_vb = (
        (resolved_prev_ver, resolved_prev_build)
        if resolved_prev_ver and resolved_prev_build is not None
        else ("0.0.0", 0)
    )
    builds = find_version_build_changelogs(
        repo_root,
        version,
        after_version_build=after_vb,
        target_ref=head_sha,
        prev_tag=resolved_prev_tag,
        read_working_tree=True,
    )
    if not builds:
        raise ValueError(f"missing bilingual per-build iOS changelogs for v{version}")
    list_lines = []
    content_blocks = []
    for item_ver, build_num, b_en, b_zh in builds:
        files = [b_en, b_zh]
        list_lines.append(f"- v{item_ver} build {build_num}: {', '.join(files)}")
        for rel in files:
            text = (repo_root / rel).read_text(encoding="utf-8").strip()
            content_blocks.append(f"### {rel}\n\n{text}")
    build_list = "\n".join(list_lines)
    build_contents = "\n\n".join(content_blocks)

    template = template_path.read_text(encoding="utf-8")
    replacements = {
        "{{VERSION}}": version,
        "{{PREVIOUS_TAG}}": previous_tag,
        "{{PREVIOUS_VERSION}}": previous_version,
        "{{RANGE_EXPRESSION}}": range_expression,
        "{{RELEASE_DATE}}": release_date,
        "{{CHANGELOG_EN}}": en_rel,
        "{{CHANGELOG_ZH}}": zh_rel,
        "{{BUILD_CHANGELOG_LIST}}": build_list,
        "{{BUILD_CHANGELOG_CONTENTS}}": build_contents,
    }
    rendered = template
    for key, value in replacements.items():
        rendered = rendered.replace(key, value)
    return rendered


def extract_appstore_body(text: str, path: Path, version: str) -> str:
    lines = text.splitlines()
    if not lines:
        raise ValueError(f"App Store changelog {path} is empty")
    prefix = expected_heading(version)
    first = lines[0].strip()
    if not first.startswith(prefix) or not re.fullmatch(r"\d{4}-\d{2}-\d{2}", first[len(prefix):]):
        raise ValueError(
            f"App Store changelog {path} must start with '{prefix}YYYY-MM-DD' (got {first!r})"
        )
    for marker in FORBIDDEN_MARKERS:
        if marker in text:
            raise ValueError(f"App Store changelog {path} contains forbidden marker {marker!r}")

    body = "\n".join(lines[1:]).strip()
    if not body:
        raise ValueError(f"App Store changelog {path} has an empty body")
    if PR_REF_RE.search(body):
        raise ValueError(f"App Store changelog {path} must not contain PR references like (#1234)")
    if MD_HEADING_RE.search(body):
        raise ValueError(f"App Store changelog {path} body must not contain Markdown headings")
    if "**" in body or "```" in body or "`" in body:
        raise ValueError(f"App Store changelog {path} body must be plain text without Markdown bold/code syntax")

    utf8_len = len(body.encode("utf-8"))
    if utf8_len > MAX_APPSTORE_UTF8_BYTES:
        raise ValueError(
            f"App Store changelog {path} body is {utf8_len} UTF-8 bytes (limit {MAX_APPSTORE_UTF8_BYTES})"
        )
    utf16_len = len(body.encode("utf-16-le")) // 2
    if utf16_len > MAX_APPSTORE_UTF16_UNITS:
        raise ValueError(
            f"App Store changelog {path} body is {utf16_len} UTF-16 code units (limit {MAX_APPSTORE_UTF16_UNITS})"
        )
    return body


def validate_and_extract(repo_root: Path, version: str) -> dict[str, str]:
    en_rel, zh_rel = appstore_changelog_paths(version)
    extracted: dict[str, str] = {}
    for locale, rel in zip(APPSTORE_LOCALES, (en_rel, zh_rel), strict=True):
        path = repo_root / rel
        if not path.is_file():
            raise ValueError(f"missing App Store changelog file: {rel}")
        extracted[locale] = extract_appstore_body(path.read_text(encoding="utf-8"), path, version)
    return extracted


def write_appstore_synthesis(repo_root: Path, version: str, release_date: str, notes: object) -> None:
    if (
        not isinstance(notes, dict)
        or set(notes) != set(APPSTORE_LOCALES)
        or not all(isinstance(body, str) for body in notes.values())
    ):
        raise ValueError("App Store synthesis must contain en-US and zh-Hans text bodies")

    header = expected_heading(version, release_date)
    files = {}
    for locale, rel in zip(APPSTORE_LOCALES, appstore_changelog_paths(version), strict=True):
        path = repo_root / rel
        text = f"{header}\n\n{notes[locale].strip()}\n"
        extract_appstore_body(text, path, version)
        files[path] = text

    for path, text in files.items():
        path.write_text(text, encoding="utf-8")


def write_github_outputs(path: Path, mapping: dict[str, str]) -> None:
    with path.open("a", encoding="utf-8") as handle:
        for key, value in mapping.items():
            if "\n" in value:
                delimiter = "EOF_UNIC_APPSTORE_NOTES"
                while delimiter in value:
                    delimiter += "_X"
                handle.write(f"{key}<<{delimiter}\n{value}\n{delimiter}\n")
            else:
                handle.write(f"{key}={value}\n")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)

    p_plan = sub.add_parser("plan")
    p_plan.add_argument("--version", default="")
    p_plan.add_argument("--repo-root", type=Path, default=ROOT)
    p_plan.add_argument("--key-id", default="")
    p_plan.add_argument("--issuer-id", default="")
    p_plan.add_argument("--key-path", type=Path, default=None)
    p_plan.add_argument("--api-base", default=ios_profiles.ASC_API)
    p_plan.add_argument("--previous-version", default="")
    p_plan.add_argument("--previous-build", type=int, default=None)
    p_plan.add_argument("--allow-initial-release", action="store_true")
    p_plan.add_argument("--fixture", action="store_true")
    p_plan.add_argument("--github-output", type=Path, default=None)

    p_init = sub.add_parser("init")
    p_init.add_argument("--version", default="")
    p_init.add_argument("--date", default=datetime.now(timezone.utc).strftime("%Y-%m-%d"))
    p_init.add_argument("--repo-root", type=Path, default=ROOT)

    p_prompt = sub.add_parser("render-prompt")
    p_prompt.add_argument("--version", required=True)
    p_prompt.add_argument("--previous-tag", required=True)
    p_prompt.add_argument("--previous-version", required=True)
    p_prompt.add_argument("--previous-build", type=int, default=None)
    p_prompt.add_argument("--range-expression", required=True)
    p_prompt.add_argument("--date", required=True)
    p_prompt.add_argument("--repo-root", type=Path, default=ROOT)
    p_prompt.add_argument("--template", type=Path, default=PROMPT_TEMPLATE)
    p_prompt.add_argument("--github-output", type=Path, default=None)

    p_write = sub.add_parser("write-synthesis", help="Write the two localized note bodies from JSON on stdin")
    p_write.add_argument("--version", required=True)
    p_write.add_argument("--date", required=True)
    p_write.add_argument("--repo-root", type=Path, default=ROOT)

    for cmd_name in ("validate", "extract"):
        p_val = sub.add_parser(cmd_name)
        p_val.add_argument("--version", default="")
        p_val.add_argument("--repo-root", type=Path, default=ROOT)

    args = parser.parse_args()
    if args.command == "plan":
        if (
            args.key_id.strip()
            or args.issuer_id.strip()
            or args.key_path is not None
            or (args.fixture and args.api_base != ios_profiles.ASC_API)
        ):
            try:
                safe_service_base(args.api_base, args.fixture)
            except ValueError as error:
                parser.error(str(error))
        plan = build_plan(
            args.repo_root,
            args.version,
            key_id=args.key_id,
            issuer_id=args.issuer_id,
            key_path=args.key_path,
            api_base=args.api_base,
            previous_version=args.previous_version,
            previous_build=args.previous_build,
            allow_initial=args.allow_initial_release,
            fixture=args.fixture,
        )
        if args.github_output is not None:
            write_github_outputs(
                args.github_output,
                {
                    "version": plan["version"],
                    "branch": plan["branch"],
                    "previous_tag": plan["previous_tag"],
                    "previous_version": plan["previous_version"],
                    "previous_build": str(plan["previous_build"]),
                    "range_expression": plan["range_expression"],
                    "changelog_en": plan["changelog_en"],
                    "changelog_zh": plan["changelog_zh"],
                    "build_count": str(len(plan["build_numbers"])),
                },
            )
        print(json.dumps(plan, indent=2))
    elif args.command == "init":
        version = normalize_version(args.version, args.repo_root)
        en_path, zh_path = init_appstore_changelogs(args.repo_root, version, args.date)
        print(json.dumps({"version": version, "files": [str(en_path), str(zh_path)]}))
    elif args.command == "render-prompt":
        version = normalize_version(args.version, args.repo_root)
        prompt = render_appstore_prompt(
            args.repo_root,
            version,
            args.previous_tag,
            args.previous_version,
            args.range_expression,
            args.date,
            args.template,
            previous_build=args.previous_build,
        )
        if args.github_output is not None:
            write_github_outputs(args.github_output, {"prompt": prompt})
        else:
            print(prompt)
    elif args.command == "write-synthesis":
        version = normalize_version(args.version, args.repo_root)
        try:
            write_appstore_synthesis(args.repo_root, version, args.date, json.load(sys.stdin))
        except ValueError as error:
            parser.error(str(error))
    elif args.command == "validate":
        version = normalize_version(args.version, args.repo_root)
        extracted = validate_and_extract(args.repo_root, version)
        print(json.dumps({"status": "valid", "version": version, "locales": sorted(extracted)}))
    elif args.command == "extract":
        version = normalize_version(args.version, args.repo_root)
        extracted = validate_and_extract(args.repo_root, version)
        print(json.dumps({"version": version, "whats_new": extracted}, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
