#!/usr/bin/env python3
"""Authenticate the exact release source against the trusted main checkout."""
import json
import os
from pathlib import Path
import re
import subprocess
import tomllib

REPO = "UniClipboard/UniClipboard"
PRODUCTS = "release/products.toml"
MOBILE_PRODUCTS = ("android", "ios", "harmonyos")
PLATFORMS = ("desktop", "cli", "mobile", *MOBILE_PRODUCTS)
CHANNELS = ("alpha", "stable")
BUILD_RE = r"[1-9][0-9]{0,8}"
BRANCH_RE = re.compile(
    rf"release/(?P<platform>{'|'.join(PLATFORMS)})-"
    rf"(?P<channel>{'|'.join(CHANNELS)})-"
    rf"v(?P<version>(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))-"
    rf"build\.(?P<build>{BUILD_RE})\Z"
)
SHA = re.compile("[0-9a-f]{40}")


def git(root, *args):
    return subprocess.check_output(["git", *args], cwd=root, text=True).strip()


def metadata(sha, root):
    data = tomllib.loads(git(root, "show", sha + ":" + PRODUCTS))
    allowed = {PRODUCTS}
    for name in ("cli", "desktop", *MOBILE_PRODUCTS):
        if name == "harmonyos" and name not in data["products"]:
            continue  # Historical release heads predate this product.
        product = data["products"][name]
        version = product.pop("version")
        build = product.pop("build_number")
        if (not isinstance(version, str) or not re.fullmatch(r"(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}", version)
                or type(build) is not int or not 1 <= build <= (65535 if name in {"desktop", "cli"} else 999999999)):
            raise ValueError("invalid release version or build")
        identity = f"v{version}-build.{build}"
        for suffix in (".md", ".zh.md"):
            allowed.add(f"release/changelogs/{name}/{identity}{suffix}")
        if name == "desktop":
            allowed.add(f"release/promotions/desktop/{identity}.md")
        if name == "android":
            for locale in ("en-US", "zh-CN"):
                allowed.add(f"fastlane/metadata/android/{locale}/changelogs/{build}.txt")
    # Canonical serialization also distinguishes true, 1 and 1.0.
    return json.dumps(data, sort_keys=True, allow_nan=False), allowed


def equivalent(verified, source, root="."):
    if not re.fullmatch("[0-9a-f]{40}", verified):
        raise ValueError("invalid verification source")
    if verified == source:
        return True
    if git(root, "merge-base", verified, source) != verified:
        return False
    raw = subprocess.check_output(["git", "diff", "--raw", "--no-renames", "-z", "--no-ext-diff",
                                   "--no-textconv", "--ignore-submodules=none", verified, source, "--"], cwd=root)
    if not raw:
        return True
    if not raw.endswith(b"\0"):
        raise ValueError("truncated release diff")
    changes = raw[:-1].split(b"\0")
    if len(changes) % 2:
        raise ValueError("incomplete release diff")
    current, allowed = metadata(source, root)
    for header, path in zip(changes[::2], changes[1::2]):
        old, new, _, _, status = header.split()
        if (old, new, status) not in {(b":000000", b"100644", b"A"), (b":100644", b"100644", b"M")}:
            return False
        if os.fsdecode(path) not in allowed:
            return False
    return metadata(verified, root)[0] == current


def require_source(source, head="HEAD", root=".", *, offline=False):
    """Allow a main commit or the reviewed metadata head of a merged release."""
    if not SHA.fullmatch(source):
        raise ValueError("expected an immutable release commit")
    if subprocess.run(["git", "merge-base", "--is-ancestor", source, head],
                      cwd=root, stderr=subprocess.DEVNULL).returncode == 0:
        if git(root, "rev-parse", source + "^{commit}") != source:
            raise ValueError("expected an immutable release commit")
        return source

    if offline:
        raise ValueError("offline release source is not an ancestor")
    return require_merged_release(source, head, root)


def require_merged_release(source, head, root):
    # Squash merges do not retain their second parent. Authenticate the PR
    # through GitHub, then replay the merge entirely from immutable objects.
    path = f"repos/{REPO}/commits/{source}/pulls?per_page=100"
    pages = json.loads(subprocess.check_output([
        "gh", "api", path, "--paginate", "--slurp", "-H", "X-GitHub-Api-Version: 2022-11-28",
    ], timeout=45))
    matches = [pr for page in pages for pr in page
               if pr.get("merged_at") and pr["head"]["sha"] == source
               and BRANCH_RE.fullmatch(pr["head"]["ref"]) and pr["base"]["ref"] == "main"
               and all((pr[side].get("repo") or {}).get("full_name") == REPO for side in ("head", "base"))]
    if len(matches) != 1:
        raise ValueError("expected the exact head of one merged release PR")
    pr = matches[0]
    merge = pr["merge_commit_sha"]
    fetch = ("-c", "credential.helper=", "-c", "credential.helper=!gh auth git-credential",
             "fetch", "--no-tags")
    if git(root, "rev-parse", "--is-shallow-repository") == "true":
        # Only a squashed head needs history in the lightweight resolver.
        git(root, *fetch, "--unshallow", "origin", git(root, "rev-parse", head))
    if not SHA.fullmatch(merge) or git(root, "merge-base", merge, head) != merge:
        raise ValueError("release PR was not merged into the trusted history")
    if subprocess.run(["git", "cat-file", "-e", source], cwd=root, stderr=subprocess.DEVNULL).returncode:
        # A full checkout fetches heads and tags, but not closed PR refs.
        git(root, *fetch, "origin", f"refs/pull/{int(pr['number'])}/head")
        if git(root, "rev-parse", "FETCH_HEAD") != source:
            raise ValueError("release PR head changed")
    parent = git(root, "rev-parse", merge + "^1")
    base = git(root, "merge-base", parent, source)
    if not equivalent(base, source, root) or git(root, "merge-tree", "--write-tree", parent, source) != git(
            root, "rev-parse", merge + "^{tree}"):
        raise ValueError("release PR does not reproduce the merged metadata")
    return merge


def check_release_base(source, merge):
    """Reject a release branch that absorbed product changes after planning."""
    # The event's exact merge can precede HEAD. Its first parent excludes
    # unrelated main commits even when main was merged back into the PR.
    if not SHA.fullmatch(merge) or git(".", "merge-base", merge, "HEAD") != merge:
        raise ValueError("release merge is not on main")
    changes = f"{merge}^1..{source}"
    commits = git(".", "rev-list", "--first-parent", "--reverse", changes).splitlines()
    if not commits:
        raise ValueError("missing release base")
    base = git(".", "rev-parse", commits[0] + "^1")
    recorded = git(".", "log", "--first-parent", "--format=%(trailers:key=Release-Base,valueonly)", changes)
    if (recorded and recorded != base) or not equivalent(base, source):
        raise ValueError("release base changed after preparation, restart from the intended commit")


def resolve(source, head, root="."):
    """Resolve expected_source before running any code from that revision."""
    if not SHA.fullmatch(source):
        raise ValueError("expected_source must be a 40-character lowercase hex SHA")
    if source != head:
        repo = os.environ.get("GITHUB_REPOSITORY", REPO)
        comparison = json.loads(subprocess.check_output([
            "gh", "api", f"repos/{repo}/compare/{source}...{head}",
        ], timeout=45))
        if comparison.get("status") not in ("ahead", "identical") or comparison.get("behind_by") != 0:
            if repo != REPO or comparison.get("status") != "diverged":
                raise ValueError("candidate source is not an ancestor of workflow head")
            try:
                require_merged_release(source, head, root)
            except (ValueError, KeyError, TypeError, AttributeError, subprocess.CalledProcessError) as error:
                raise ValueError("candidate source is not an ancestor or verified release PR head") from error
    return source


if __name__ == "__main__":
    head = os.environ["GITHUB_SHA"]
    source = resolve(os.getenv("EXPECTED_SOURCE") or head, head)
    with Path(os.environ["GITHUB_OUTPUT"]).open("a") as output:
        print(f"source_sha={source}", file=output)
