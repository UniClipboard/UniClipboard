#!/usr/bin/env python3
"""Plan, render LLM prompts for, validate, and extract iOS App Store version changelogs."""

from __future__ import annotations

import argparse
from datetime import datetime, timezone
import json
from pathlib import Path
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/release"))

from mobile import METADATA, mobile_metadata  # noqa: E402

PROMPT_TEMPLATE = ROOT / ".github/prompts/ios-appstore-changelog.codex.md"
APPSTORE_LOCALES = ("en-US", "zh-Hans")
MAX_APPSTORE_UTF8_BYTES = 4000
MAX_APPSTORE_UTF16_UNITS = 4000

SEMVER_RE = re.compile(r"^\d+\.\d+\.\d+$")
IOS_TAG_RE = re.compile(r"^ios/v(\d+)\.(\d+)\.(\d+)-build\.(\d+)$")
BUILD_CHANGELOG_RE = re.compile(r"^v(\d+\.\d+\.\d+)-build\.(\d+)(\.zh)?\.md$")
PR_REF_RE = re.compile(r"[\(\（]#\d+[\)\）]")
MD_HEADING_RE = re.compile(r"^#{1,6}\s+", re.MULTILINE)
FORBIDDEN_MARKERS = ("<!--", "-->", "TODO", "TBD")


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


def find_version_build_changelogs(repo_root: Path, version: str) -> list[tuple[int, str, str]]:
    """Return sorted (build_number, en_rel_path, zh_rel_path) for a marketing version."""
    directory = repo_root / "release/changelogs/ios"
    if not directory.is_dir():
        return []
    by_build: dict[int, dict[str, str]] = {}
    for entry in directory.iterdir():
        match = BUILD_CHANGELOG_RE.match(entry.name)
        if not match or match.group(1) != version:
            continue
        build_num = int(match.group(2))
        lang = "zh" if match.group(3) else "en"
        by_build.setdefault(build_num, {})[lang] = f"release/changelogs/ios/{entry.name}"
    result = []
    for build_num in sorted(by_build):
        pair = by_build[build_num]
        result.append((build_num, pair.get("en", ""), pair.get("zh", "")))
    return result


def resolve_previous_ios_version_tag(repo_root: Path, target_version: str) -> tuple[str, str]:
    """Find the latest ios/v<ver>-build.<n> tag whose marketing version != target_version."""
    output = subprocess.check_output(
        ["git", "-C", str(repo_root), "tag", "-l", "ios/v*-build.*"],
        text=True,
    )
    candidates = []
    for line in output.splitlines():
        tag = line.strip()
        match = IOS_TAG_RE.match(tag)
        if not match:
            continue
        major, minor, patch, build = (int(match.group(i)) for i in range(1, 5))
        ver = f"{major}.{minor}.{patch}"
        if ver == target_version:
            continue
        candidates.append(((major, minor, patch, build), ver, tag))
    if not candidates:
        return "", ""
    candidates.sort(key=lambda item: item[0])
    _, prev_version, prev_tag = candidates[-1]
    return prev_tag, prev_version


def build_plan(repo_root: Path, version_raw: str) -> dict:
    version = normalize_version(version_raw, repo_root)
    prev_tag, prev_version = resolve_previous_ios_version_tag(repo_root, version)
    range_expr = f"{prev_tag}..HEAD" if prev_tag else "HEAD"
    en_path, zh_path = appstore_changelog_paths(version)
    builds = find_version_build_changelogs(repo_root, version)
    return {
        "version": version,
        "branch": f"ios-appstore/v{version}",
        "previous_tag": prev_tag or "none",
        "previous_version": prev_version or "none",
        "range_expression": range_expr,
        "changelog_en": en_path,
        "changelog_zh": zh_path,
        "build_numbers": [b[0] for b in builds],
        "build_changelogs": [
            {"build_number": b[0], "en": b[1], "zh": b[2]} for b in builds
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
) -> str:
    en_rel, zh_rel = appstore_changelog_paths(version)
    builds = find_version_build_changelogs(repo_root, version)
    if builds:
        list_lines = []
        content_blocks = []
        for build_num, b_en, b_zh in builds:
            files = [p for p in (b_en, b_zh) if p]
            list_lines.append(f"- build {build_num}: {', '.join(files)}")
            for rel in files:
                text = (repo_root / rel).read_text(encoding="utf-8").strip()
                content_blocks.append(f"### {rel}\n\n{text}")
        build_list = "\n".join(list_lines)
        build_contents = "\n\n".join(content_blocks)
    else:
        build_list = "- (none found; inspect git log directly)"
        build_contents = "(no per-build changelog files found for this version)"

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
    p_plan.add_argument("--github-output", type=Path, default=None)

    p_init = sub.add_parser("init")
    p_init.add_argument("--version", default="")
    p_init.add_argument("--date", default=datetime.now(timezone.utc).strftime("%Y-%m-%d"))
    p_init.add_argument("--repo-root", type=Path, default=ROOT)

    p_prompt = sub.add_parser("render-prompt")
    p_prompt.add_argument("--version", required=True)
    p_prompt.add_argument("--previous-tag", required=True)
    p_prompt.add_argument("--previous-version", required=True)
    p_prompt.add_argument("--range-expression", required=True)
    p_prompt.add_argument("--date", required=True)
    p_prompt.add_argument("--repo-root", type=Path, default=ROOT)
    p_prompt.add_argument("--template", type=Path, default=PROMPT_TEMPLATE)
    p_prompt.add_argument("--github-output", type=Path, default=None)

    for cmd_name in ("validate", "extract"):
        p_val = sub.add_parser(cmd_name)
        p_val.add_argument("--version", default="")
        p_val.add_argument("--repo-root", type=Path, default=ROOT)

    args = parser.parse_args()
    if args.command == "plan":
        plan = build_plan(args.repo_root, args.version)
        if args.github_output is not None:
            write_github_outputs(
                args.github_output,
                {
                    "version": plan["version"],
                    "branch": plan["branch"],
                    "previous_tag": plan["previous_tag"],
                    "previous_version": plan["previous_version"],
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
        )
        if args.github_output is not None:
            write_github_outputs(args.github_output, {"prompt": prompt})
        else:
            print(prompt)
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
