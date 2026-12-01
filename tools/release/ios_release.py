#!/usr/bin/env python3
"""Publish the signed iOS candidate as an immutable GitHub Release."""

import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile
from urllib.parse import quote, urlparse

import github_desktop
import mobile
import prepare_release
import release


IPA_NAME = "UniClipboard.ipa"
REPO_PATH = f"/repos/{github_desktop.REPO}"


def load_candidate(candidate_path, source_root):
    candidate = release.read_json(candidate_path)
    source_sha = prepare_release.run_git(["rev-parse", "HEAD"], cwd=source_root)
    if (
        candidate.get("schema") != 1
        or candidate.get("product") != "ios"
        or candidate.get("platform") != "ios"
        or candidate.get("format") != "ipa"
        or candidate.get("architecture") != "arm64"
        or candidate.get("source_clean") is not True
        or candidate.get("source_sha") != source_sha
    ):
        raise ValueError("invalid iOS candidate identity or source checkout")
    metadata = Path("release/products.toml")
    metadata_path = source_root / metadata
    committed = github_desktop.read_source_file(source_root, source_sha, metadata.as_posix(), use_git=True)
    if committed != metadata_path.read_text(encoding="utf-8"):
        raise ValueError("iOS release metadata differs from the source commit")
    product = mobile.mobile_metadata("ios", metadata_path)
    for key in ("version", "build_number", "application_id"):
        if candidate.get(key) != product[key]:
            raise ValueError(f"iOS candidate {key} differs from release metadata")
    artifact = candidate["artifact"]
    if artifact.get("name") != IPA_NAME:
        raise ValueError("unexpected iOS IPA filename")
    ipa = release.checked_file(candidate_path.parent, IPA_NAME, artifact["sha256"])
    if ipa.stat().st_size != artifact.get("bytes"):
        raise ValueError("iOS IPA size mismatch")
    return candidate, ipa


def release_body(candidate, source_root):
    source_sha = candidate["source_sha"]
    version, build = candidate["version"], candidate["build_number"]
    paths = prepare_release.changelog_paths("ios", version, build)
    notes = []
    links = []
    for language, path in zip(("English", "中文"), paths, strict=True):
        content = github_desktop.read_source_file(source_root, source_sha, path.as_posix(), use_git=True)
        if content is None:
            raise ValueError(f"missing iOS changelog {path} at source commit {source_sha}")
        body = prepare_release.changelog_body(content, path, version, build, "ios")
        prepare_release.validate_note_size("ios", body, path)
        notes.append(body)
        links.append(f"[{language}]({github_desktop.WEB}/blob/{source_sha}/{path.as_posix()})")
    return (
        f"## {version} — iOS build {build}\n\n"
        f"{notes[0]}\n\n"
        "<details>\n<summary>中文变更日志</summary>\n\n"
        f"{notes[1]}\n\n</details>\n\n"
        f"Changelog files · {' · '.join(links)}\n\n"
        f"Source commit [`{source_sha}`]({github_desktop.WEB}/commit/{source_sha})\n\n"
        f"`{IPA_NAME}` is signed for App Store Connect distribution.\n\n"
        f"IPA SHA-256 `{candidate['artifact']['sha256']}`"
    )


def verify_tag(gh, ref_path, source_sha):
    ref = gh.api("GET", ref_path, missing=True)
    if ref and (ref["object"]["type"], ref["object"]["sha"]) != ("commit", source_sha):
        raise ValueError("iOS tag source conflict")
    return ref is not None


def verify_ipa(gh, release_record, asset_id, size, receipt):
    assets = github_desktop.release_assets(gh, REPO_PATH, release_record)
    if set(assets) != {IPA_NAME} or (assets[IPA_NAME]["id"], assets[IPA_NAME]["size"]) != (asset_id, size):
        raise ValueError("iOS Release attachment set changed during staging")
    github_desktop.verify_existing_asset_bytes(gh, REPO_PATH, assets, receipt)


def publish(args):
    candidate, ipa = load_candidate(args.candidate, args.source_root)
    source_sha = candidate["source_sha"]
    version, build = candidate["version"], candidate["build_number"]
    tag = f"ios/v{version}-build.{build}"
    title = f"Unic iOS {version} (build {build})"
    body = release_body(candidate, args.source_root)
    prerelease = args.channel == "alpha"
    receipt = {
        "status": "published",
        "tag": tag,
        "source_sha": source_sha,
        "version": version,
        "build_number": build,
        "channel": args.channel,
        "fixture": args.fixture,
        "assets": {IPA_NAME: candidate["artifact"]["sha256"]},
    }

    gh = github_desktop.GitHub(args.api_base)
    ref_path = f"{REPO_PATH}/git/ref/tags/{quote(tag, safe='')}"
    has_tag = verify_tag(gh, ref_path, source_sha)
    existing = release.find_github_release(
        github_desktop.REPO, tag, read=lambda endpoint: gh.api("GET", "/" + endpoint),
    )
    if existing:
        if not has_tag:
            raise ValueError("existing iOS Release is missing its source tag")
        if existing["name"] != title or existing["body"] != body:
            raise ValueError("existing iOS Release title or notes conflict")
        if prerelease and not existing["prerelease"]:
            raise ValueError("cannot downgrade stable iOS Release to alpha")
    else:
        if not has_tag:
            gh.api("POST", f"{REPO_PATH}/git/refs", {"ref": f"refs/tags/{tag}", "sha": source_sha})
        existing = gh.api(
            "POST", f"{REPO_PATH}/releases",
            {
                "tag_name": tag,
                "target_commitish": source_sha,
                "name": title,
                "body": body,
                "draft": True,
                "prerelease": prerelease,
                "make_latest": "false",
            },
        )

    release_path = f"{REPO_PATH}/releases/{existing['id']}"
    assets = github_desktop.release_assets(gh, REPO_PATH, existing)
    if set(assets) - {IPA_NAME}:
        raise ValueError("unexpected existing iOS Release attachment")
    if IPA_NAME in assets:
        asset_id = assets[IPA_NAME]["id"]
    else:
        if not existing["draft"]:
            raise ValueError("published iOS Release is missing its IPA")
        upload_host = args.api_base if args.fixture else "https://uploads.github.com"
        upload = github_desktop.GitHub(upload_host)
        asset = upload.api("POST", f"{release_path}/assets?name={IPA_NAME}", upload=ipa)
        asset_id = asset["id"]
        with tempfile.TemporaryDirectory(prefix="unic-ios-release-") as temporary:
            downloaded = Path(temporary) / IPA_NAME
            gh.api("GET", f"{REPO_PATH}/releases/assets/{asset_id}", download=downloaded)
            if release.digest(downloaded) != receipt["assets"][IPA_NAME]:
                raise ValueError("uploaded iOS Release attachment read-back mismatch")
    size = ipa.stat().st_size
    verify_ipa(gh, existing, asset_id, size, receipt)
    if not verify_tag(gh, ref_path, source_sha):
        raise ValueError("iOS Release source tag disappeared during staging")
    if existing["draft"] or existing["prerelease"] != prerelease:
        gh.api(
            "PATCH", release_path,
            {"draft": False, "prerelease": prerelease, "make_latest": "false" if prerelease else "true"},
        )
        if not verify_tag(gh, ref_path, source_sha):
            raise ValueError("published iOS Release is missing its source tag")
        verify_ipa(gh, existing, asset_id, size, receipt)
    final = gh.api("GET", release_path)
    if (
        final["tag_name"] != tag
        or final["name"] != title
        or final["body"] != body
        or final["draft"]
        or final["prerelease"] != prerelease
    ):
        raise ValueError("published iOS Release state read-back mismatch")
    receipt["url"] = final["html_url"]
    release.save(args.receipt, receipt)
    print(json.dumps({"status": "published", "tag": tag, "url": receipt["url"]}))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--candidate", required=True, type=Path)
    parser.add_argument("--receipt", required=True, type=Path)
    parser.add_argument("--channel", required=True, choices=("alpha", "stable"))
    parser.add_argument("--source-root", type=Path, default=release.ROOT)
    parser.add_argument("--api-base", default=github_desktop.API)
    parser.add_argument("--fixture", action="store_true")
    args = parser.parse_args()
    endpoint = urlparse(args.api_base)
    if args.fixture:
        if (
            endpoint.scheme != "http"
            or endpoint.hostname != "127.0.0.1"
            or endpoint.path
            or endpoint.params
            or endpoint.query
            or endpoint.fragment
            or endpoint.username is not None
            or endpoint.password is not None
            or os.environ.get("GH_TOKEN") != "fixture-only"
            or os.environ.get("GH_ENTERPRISE_TOKEN") != "fixture-only"
        ):
            parser.error("fixture requires loopback API and disposable credentials")
    elif args.api_base != github_desktop.API or args.source_root.resolve() != release.ROOT:
        parser.error("production GitHub API and source checkout are fixed")
    try:
        publish(args)
    except (ValueError, KeyError, OSError, subprocess.CalledProcessError) as error:
        parser.exit(1, f"error: {error}\n")


if __name__ == "__main__":
    main()
