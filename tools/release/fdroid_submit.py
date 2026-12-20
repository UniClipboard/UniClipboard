#!/usr/bin/env python3
"""Submit a published Android stable source build to the F-Droid review queue."""

import argparse
import base64
import hashlib
import io
import json
import os
import re
import sys
from collections.abc import Mapping
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.parse import quote, urlencode
from urllib.request import HTTPRedirectHandler, Request, build_opener, urlopen

from ruamel.yaml import YAML
from ruamel.yaml.comments import CommentedMap


REPO = "UniClipboard/UniClipboard"
GITHUB_API = "https://api.github.com"
OFFICIAL_PROJECT = "fdroid/fdroiddata"
GITLAB_API = "https://gitlab.com/api/v4/projects"
PACKAGE_ID = "app.uniclipboard.android"
METADATA_PATH = f"metadata/{PACKAGE_ID}.yml"
TEMPLATE_PATH = f"release/fdroid/{PACKAGE_ID}.yml"
BRANCH_PREFIX = "uniclipboard-android-"
NEW_APP_TITLE = "New app: UniClipboard"
SHA_PATTERN = re.compile(r"[0-9a-f]{40}")
ANDROID_TAG_PATTERN = re.compile(r"android/v(\d+\.\d+\.\d+)-build\.([1-9][0-9]{0,8})")
APK_NAME_PATTERN = re.compile(r"[0-9A-Za-z][0-9A-Za-z._+-]{0,123}\.apk")
SHA256_PATTERN = re.compile(r"[0-9a-f]{64}")


class _NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


_NO_REDIRECT_OPENER = build_opener(_NoRedirect)


def _redact(text: str, secrets: list[str | None]) -> str:
    output = re.sub(r"access_token=[^&\s\"']+", "access_token=***", str(text))
    for secret in secrets:
        if secret:
            output = output.replace(secret, "***")
    return output


def _github_request(
    url: str,
    token: str,
    *,
    accept: str = "application/vnd.github+json",
) -> bytes:
    max_bytes = 8 << 20
    headers = {
        "Accept": accept,
        "Authorization": f"Bearer {token}",
        "X-GitHub-Api-Version": "2022-11-28",
        "User-Agent": "UniClipboard-Release",
    }
    req = Request(url, headers=headers, method="GET")
    try:
        with _NO_REDIRECT_OPENER.open(req, timeout=60.0) as response:
            data = response.read(max_bytes + 1)
    except HTTPError as error:
        body = error.read(4096).decode("utf-8", errors="replace")
        raise ValueError(f"GitHub API {url} returned HTTP {error.code}: {body[:300]}") from error
    except URLError as error:
        raise ValueError(f"GitHub API {url} failed: {error.reason}") from error
    if len(data) > max_bytes:
        raise ValueError(f"GitHub API response from {url} exceeded size limit")
    return data


def _download_candidate(project: str, assets_by_name: dict[str, dict], token: str) -> dict:
    asset_name = "candidate.json"
    asset = assets_by_name.get(asset_name)
    if not asset:
        raise ValueError(f"GitHub Release is missing required metadata asset {asset_name!r}")
    asset_id = asset.get("id")
    if type(asset_id) is not int or asset_id <= 0:
        raise ValueError(f"invalid GitHub asset id for {asset_name!r}")
    url = f"{project}/releases/assets/{asset_id}"
    # GitHub asset downloads redirect to a signed object-storage URL; follow redirects
    # without sending Authorization to the redirected host.
    request = Request(url, headers={
        "Accept": "application/octet-stream",
        "User-Agent": "UniClipboard-Release",
    })
    request.add_unredirected_header("Authorization", f"Bearer {token}")
    request.add_unredirected_header("X-GitHub-Api-Version", "2022-11-28")
    try:
        with urlopen(request, timeout=60.0) as response:
            raw = response.read((4 << 20) + 1)
    except HTTPError as error:
        body = error.read(4096).decode("utf-8", errors="replace")
        raise ValueError(
            f"downloading GitHub asset {asset_name!r} returned HTTP {error.code}: {body[:300]}"
        ) from error
    except URLError as error:
        raise ValueError(f"downloading GitHub asset {asset_name!r} failed: {error.reason}") from error
    if len(raw) > (4 << 20):
        raise ValueError(f"GitHub metadata asset {asset_name!r} exceeds size limit")
    digest = asset.get("digest")
    if digest:
        actual = "sha256:" + hashlib.sha256(raw).hexdigest()
        if digest != actual:
            raise ValueError(
                f"GitHub metadata asset {asset_name!r} digest mismatch (expected {digest}, got {actual})"
            )
    if asset.get("size") is not None and len(raw) != asset["size"]:
        raise ValueError(f"GitHub metadata asset {asset_name!r} size mismatch")
    try:
        parsed = json.loads(raw.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError) as error:
        raise ValueError(f"invalid JSON in {asset_name!r}: {error}") from error
    if not isinstance(parsed, dict):
        raise ValueError(f"expected JSON object in {asset_name!r}")
    return parsed


def _check_android_candidate(candidate, assets, version, build):
    if (
        candidate.get("schema") != 1
        or candidate.get("platform") != "android"
        or candidate.get("format") != "apk"
        or candidate.get("version") != version
        or candidate.get("build_number") != build
    ):
        raise ValueError("Android candidate.json identity does not match the release tag")
    if candidate.get("source_clean") is not True:
        raise ValueError("F-Droid requires a clean Android build")
    artifact = candidate.get("artifact")
    if not isinstance(artifact, dict):
        raise ValueError("Android candidate.json is missing artifact metadata")
    filename, size, sha256 = artifact.get("name"), artifact.get("bytes"), artifact.get("sha256")
    if not isinstance(filename, str) or not APK_NAME_PATTERN.fullmatch(filename) or ".." in filename:
        raise ValueError(f"invalid Android APK filename: {filename!r}")
    if not isinstance(sha256, str) or not SHA256_PATTERN.fullmatch(sha256):
        raise ValueError(f"{filename} sha256 must be 64 lowercase hex characters")
    if type(size) is not int or size <= 0:
        raise ValueError(f"{filename} size must be a positive integer")
    asset = assets.get(filename)
    if not asset:
        raise ValueError(f"published GitHub Release is missing artifact {filename!r}")
    if asset.get("size") != size:
        raise ValueError(
            f"GitHub Release asset {filename!r} size {asset.get('size')} differs from manifest size {size}"
        )
    digest = asset.get("digest")
    if digest and digest != f"sha256:{sha256}":
        raise ValueError(
            f"GitHub Release asset {filename!r} digest {digest} differs from manifest sha256:{sha256}"
        )


def published_source(tag, token):
    match = ANDROID_TAG_PATTERN.fullmatch(tag)
    if not match:
        raise ValueError("F-Droid requires an Android release tag")
    version, build_string = match.groups()
    build = int(build_string)
    project = f"{GITHUB_API}/repos/{REPO}"
    tag_path = quote(tag, safe="")
    release = json.loads(_github_request(f"{project}/releases/tags/{tag_path}", token))
    if release.get("tag_name") != tag or release.get("draft") is not False or release.get("prerelease") is not False:
        raise ValueError("F-Droid requires a published Android stable release")
    assets = {asset["name"]: asset for asset in release["assets"]}
    candidate = _download_candidate(project, assets, token)
    _check_android_candidate(candidate, assets, version, build)
    source_sha = candidate.get("source_sha", "")
    if (
        candidate.get("application_id") != PACKAGE_ID
        or candidate.get("architecture") != "arm64-v8a"
        or not SHA_PATTERN.fullmatch(source_sha)
    ):
        raise ValueError("invalid F-Droid release candidate source or package")

    ref = json.loads(_github_request(f"{project}/git/ref/tags/{tag_path}", token))
    tagged = ref.get("object") or {}
    if ref.get("ref") != f"refs/tags/{tag}" or tagged.get("type") != "commit" or tagged.get("sha") != source_sha:
        raise ValueError("published tag and candidate point to different source commits")
    template_url = f"{project}/contents/{TEMPLATE_PATH}?ref={source_sha}"
    template = _github_request(
        template_url, token, accept="application/vnd.github.raw+json"
    ).decode("utf-8")
    return version, build, source_sha, template


def gitlab(token, project, path="", *, query=None, body=None, missing=False):
    url = f"{GITLAB_API}/{quote(str(project), safe='')}{path}"
    if query:
        url += "?" + urlencode(query)
    request = Request(url, data=json.dumps(body).encode("utf-8") if body is not None else None)
    request.add_unredirected_header("PRIVATE-TOKEN", token)
    if body is not None:
        request.add_header("Content-Type", "application/json")
    try:
        with urlopen(request, timeout=45) as response:
            data = response.read((4 << 20) + 1)
            if len(data) > 4 << 20 or response.headers.get("X-Next-Page"):
                raise ValueError(f"GitLab API response exceeds expected bounds for {path}")
            return json.loads(data)
    except HTTPError as error:
        if missing and error.code == 404:
            return None
        raise ValueError(f"GitLab API {request.get_method()} {path or '/projects'} failed (HTTP {error.code})") from error
    except URLError as error:
        raise ValueError(f"GitLab API request failed for {path or '/projects'}") from error


def load_metadata_file(token, project, ref):
    path = "/repository/files/" + quote(METADATA_PATH, safe="")
    response = gitlab(token, project, path, query={"ref": ref}, missing=True)
    if response is None:
        return None
    if response.get("encoding") != "base64":
        raise ValueError("unexpected encoding for F-Droid metadata")
    return base64.b64decode(response["content"], validate=True).decode("utf-8")


def render_metadata(template, upstream, version, build, source_sha):
    yaml = YAML()
    yaml.preserve_quotes = True
    yaml.indent(mapping=2, sequence=4, offset=2)
    recipe = yaml.load(template)
    if (
        not isinstance(recipe, Mapping)
        or recipe.get("RepoType") != "git"
        or recipe.get("Repo") != f"https://github.com/{REPO}.git"
        or not isinstance(recipe.get("Builds"), list)
        or len(recipe["Builds"]) != 1
    ):
        raise ValueError("invalid source-pinned F-Droid recipe")
    flags = recipe["Builds"][0]
    if not isinstance(flags, Mapping):
        raise ValueError("invalid source-pinned F-Droid build block")
    if flags.keys() & {"versionName", "versionCode", "commit"}:
        raise ValueError("the F-Droid template cannot set release identity fields")
    entry = CommentedMap(versionName=version, versionCode=build, commit=source_sha)
    entry.update(flags)
    # Published templates can put output last. Normalize without changing the tag.
    if "output" in entry and "rm" in entry:
        output = entry.pop("output")
        entry.insert(list(entry).index("rm"), "output", output)

    metadata = recipe
    if upstream is None:
        metadata["Builds"] = [entry]
    else:
        metadata = yaml.load(upstream)
        if (
            not isinstance(metadata, Mapping)
            or metadata.get("RepoType") != recipe["RepoType"]
            or not isinstance(metadata.get("Repo"), str)
            or metadata["Repo"].removesuffix(".git") != recipe["Repo"].removesuffix(".git")
            or not isinstance(metadata.get("Builds"), list)
        ):
            raise ValueError("upstream F-Droid metadata does not match the application source")
        known = metadata["Builds"]
        current_code = metadata.get("CurrentVersionCode", 0)
        if type(current_code) is not int or any(
            not isinstance(item, Mapping) or type(item.get("versionCode")) is not int for item in known
        ):
            raise ValueError("invalid existing F-Droid build codes")
        for item in known:
            if item["versionCode"] == build:
                if (item.get("versionName"), item.get("commit")) == (version, source_sha):
                    return None
                raise ValueError("F-Droid already has this build code with a different release identity")
        if max([current_code, *(item["versionCode"] for item in known)]) >= build:
            return None

        known.append(entry)
    metadata.yaml_set_comment_before_after_key("AutoUpdateMode", before="\n")
    metadata["CurrentVersion"] = version
    metadata["CurrentVersionCode"] = build
    output = io.StringIO()
    yaml.dump(metadata, output)
    return output.getvalue()


def submit(token, fork_id, tag, version, build, source_sha, template):
    official = gitlab(token, OFFICIAL_PROJECT)
    target_id, target_branch = official["id"], official["default_branch"]
    fork = gitlab(token, fork_id)
    if (
        fork_id == target_id
        or fork.get("id") != fork_id
        or fork.get("visibility") != "public"
        or (fork.get("forked_from_project") or {}).get("id") != target_id
    ):
        raise ValueError("FDROID_GITLAB_FORK_ID must identify a public fork of fdroid/fdroiddata")

    branch = f"{BRANCH_PREFIX}{build}"
    mr_path = "/merge_requests"
    branch_path = "/repository/branches/"
    target = gitlab(token, target_id, branch_path + quote(target_branch, safe=""))
    target_sha = target["commit"]["id"]
    upstream = load_metadata_file(token, target_id, target_sha)

    matching = gitlab(token, target_id, mr_path, query={"source_branch": branch, "scope": "all", "per_page": 100})
    for mr in matching:
        if mr.get("source_project_id") != fork_id or mr.get("target_branch") != target_branch:
            continue
        if mr.get("state") == "opened":
            proposed = load_metadata_file(token, fork_id, branch)
        elif mr.get("state") == "merged":
            proposed = upstream
        else:
            proposed = None
        if proposed:
            metadata = YAML(typ="safe").load(proposed)
            if any(
                (entry["versionName"], entry["versionCode"], entry["commit"]) == (version, build, source_sha)
                for entry in metadata.get("Builds", [])
            ):
                return f"F-Droid merge request already exists: {mr['web_url']}"
        raise ValueError(f"Review the existing F-Droid merge request before retrying: {mr['web_url']}")

    content = render_metadata(template, upstream, version, build, source_sha)
    if content is None:
        return f"F-Droid metadata already contains Android build {build} or a newer build."

    pending = gitlab(token, target_id, mr_path, query={
        "state": "opened", "scope": "all", "search": "UniClipboard", "in": "title", "per_page": 100,
    })
    for mr in pending:
        if (
            mr.get("title", "").casefold() == NEW_APP_TITLE.casefold()
            or (
                mr.get("source_project_id") == fork_id
                and (mr.get("source_branch") or "").startswith(BRANCH_PREFIX)
            )
        ):
            raise ValueError(f"An earlier F-Droid submission is awaiting review: {mr['web_url']}")

    title = NEW_APP_TITLE if upstream is None else f"Update UniClipboard to {version} ({build})"
    existing = gitlab(token, fork_id, branch_path + quote(branch, safe=""), missing=True)
    if existing is None:
        gitlab(token, fork_id, "/repository/commits", body={
            "branch": branch,
            "start_project": target_id,
            "start_sha": target_sha,
            "commit_message": title,
            "actions": [{
                "action": "create" if upstream is None else "update",
                "file_path": METADATA_PATH,
                "content": content,
            }],
        })
    else:
        compare = gitlab(token, fork_id, "/repository/compare", query={
            "from_project_id": target_id, "from": target_sha, "to": existing["commit"]["id"],
        })
        diffs = compare["diffs"]
        if (
            compare.get("compare_timeout") is not False
            or len(compare["commits"]) != 1
            or len(diffs) != 1
            or diffs[0]["old_path"] != METADATA_PATH
            or diffs[0]["new_path"] != METADATA_PATH
            or load_metadata_file(token, fork_id, existing["commit"]["id"]) != content
        ):
            raise ValueError(f"Existing fork branch {branch} differs from the proposed submission")

    description = (
        f"Android stable release [{version} (build {build})](https://github.com/{REPO}/releases/tag/{tag}).\n\n"
        f"Source revision: `{source_sha}`. Application ID: `{PACKAGE_ID}`.\n\n"
        "UniClipboard synchronizes clipboard text, links, images, and files between trusted devices. "
        "The F-Droid variant uses pairing codes and offers system photo capture and local diagnostic export.\n\n"
        "The GitHub APK ships a different distribution configuration. F-Droid builds this variant from "
        "source and signs it with an F-Droid key. The Android stable publication workflow explicitly "
        "submits published stable revisions for review.\n\n"
        f"Upstream discussion: https://github.com/{REPO}/issues/2251"
    )
    if upstream is None:
        screenshots = f"https://github.com/{REPO}/tree/{source_sha}/fastlane/metadata/android/en-US/images/phoneScreenshots"
        description += f"\n\n[Android screenshots]({screenshots})"
        description += '\n\n/label ~"New App"'
    mr = gitlab(token, fork_id, mr_path, body={
        "target_project_id": target_id,
        "source_branch": branch,
        "target_branch": target_branch,
        "title": title,
        "description": description,
        "remove_source_branch": True,
    })
    if mr.get("target_project_id") != target_id or mr.get("source_project_id") != fork_id:
        raise ValueError("GitLab returned a merge request for an unexpected project")
    return f"F-Droid merge request submitted: {mr['web_url']}"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag")
    args = parser.parse_args()
    fork = os.environ.get("FDROID_GITLAB_FORK_ID", "")
    gitlab_token = os.environ.get("FDROID_GITLAB_TOKEN")
    github_token = os.environ.get("GH_TOKEN")
    try:
        if not re.fullmatch(r"[1-9][0-9]*", fork) or not gitlab_token or not github_token:
            raise ValueError("configure FDROID_GITLAB_FORK_ID and FDROID_GITLAB_TOKEN in the fdroid environment")
        identity = published_source(args.tag, github_token)
        message = submit(gitlab_token, int(fork), args.tag, *identity)
    except (ValueError, KeyError, TypeError) as error:
        print(f"F-Droid submission failed: {_redact(str(error), [gitlab_token, github_token])}", file=sys.stderr)
        return 1
    print(message)
    if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
        with Path(summary).open("a", encoding="utf-8") as output:
            output.write(message + "\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
