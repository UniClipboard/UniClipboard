"""Submit only the verified Windows manifests, without syncing a fork's default branch."""

import argparse
import base64
import json
import os
from pathlib import Path
import re

from package_channel import check_current
from github_desktop import API, GitHub
import release as cli

ROOT = Path("dist/channel")


def definitions(channel, version):
    if channel == "scoop":
        return {
            "bucket/uniclipboard.json": (ROOT / "scoop/uniclipboard.json").read_text(
                encoding="utf-8"
            )
        }
    folder = f"manifests/u/UniClipboard/UniClipboard/{version}"
    return {
        f"{folder}/{name}": (ROOT / "winget" / name).read_text(encoding="utf-8")
        for name in (
            "UniClipboard.UniClipboard.yaml",
            "UniClipboard.UniClipboard.installer.yaml",
            "UniClipboard.UniClipboard.locale.en-US.yaml",
        )
    }


def read_files(gh, repo, ref, files):
    result = {}
    for path in files:
        item = gh.api("GET", f"{repo}/contents/{path}?ref={ref}", missing=True)
        if item is not None:
            result[path] = (
                base64.b64decode(item["content"])
                .decode("utf-8-sig")
                .replace("\r\n", "\n")
            )
    return result


def published(channel, version, existing, files):
    if not existing:
        return False
    if channel == "winget":
        import yaml

        if set(existing) != set(files) or any(
            yaml.safe_load(existing[k]) != yaml.safe_load(files[k]) for k in files
        ):
            raise ValueError("WinGet version already exists with different manifests")
        return True
    previous = json.loads(existing["bucket/uniclipboard.json"])
    target = json.loads(files["bucket/uniclipboard.json"])
    if (
        previous["version"] == version
        and previous.get("architecture") != target["architecture"]
    ):
        raise ValueError("Scoop version already exists with different archives")
    if tuple(map(int, previous["version"].split("."))) > tuple(
        map(int, version.split("."))
    ):
        raise ValueError("Refusing a Scoop downgrade")
    return previous == target


def submit(gh, channel):
    manifest = cli.read_json(ROOT / "release-manifest.json")
    check_current("stable", manifest)
    version = f"{manifest['version']}.{manifest['build_number']}"
    branch = "uniclipboard-" + cli.identity(manifest)
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+", version):
        raise ValueError("Invalid Windows package version")
    files = definitions(channel, version)
    if channel == "scoop":
        upstream = "ScoopInstaller/Extras"
        fork = os.environ["PACKAGE_FORK"]
        title = f"uniclipboard@{version}: Track numbered Desktop releases"
    else:
        upstream = "microsoft/winget-pkgs"
        fork = gh.api("GET", "/user")["login"] + "/winget-pkgs"
        title = f"UniClipboard.UniClipboard version {version}"
    if not re.fullmatch(r"[\w.-]+/[\w.-]+", fork):
        raise ValueError("Invalid package fork")
    origin = f"/repos/{fork}"
    repo = f"/repos/{upstream}"
    owner = fork.split("/")[0]
    base = gh.api("GET", repo)["default_branch"]
    tip = gh.api("GET", f"{repo}/commits/{base}")
    parent = tip["sha"]
    if published(channel, version, read_files(gh, repo, parent, files), files):
        print("Already published", version)
        return
    if gh.api("GET", origin)["parent"]["full_name"].lower() != upstream.lower():
        raise ValueError("Wrong package fork")
    prs = gh.api("GET", f"{repo}/pulls?state=all&head={owner}:{branch}&base={base}")
    ref = gh.api("GET", f"{origin}/git/ref/heads/{branch}", missing=True)
    if ref:
        head = ref["object"]["sha"]
        commit = gh.api("GET", f"{origin}/commits/{head}?per_page=100")
        [previous] = commit["parents"]
        ancestor = previous["sha"]
        if (
            ancestor != parent
            and gh.api("GET", f"{repo}/compare/{ancestor}...{parent}")["status"]
            != "ahead"
        ):
            raise ValueError("Package branch is not based on upstream")
        changes = {item["filename"] for item in commit["files"]}
        if (
            len(commit["files"]) != len(files)
            or changes != set(files)
            or any("previous_filename" in item for item in commit["files"])
            or read_files(gh, origin, head, files) != files
        ):
            raise ValueError("Package branch content conflict")
        if ancestor != parent and read_files(gh, repo, ancestor, files) != read_files(
            gh, repo, parent, files
        ):
            raise ValueError("Upstream package changed during submission")
        if prs:
            [pr] = prs
            if (
                pr["state"],
                pr["head"]["repo"]["full_name"].lower(),
                pr["head"]["sha"],
                pr["base"]["ref"],
            ) != ("open", fork.lower(), head, base):
                raise ValueError("Unexpected package PR state or head")
            print(pr["html_url"])
            return
    else:
        if prs:
            raise ValueError("Existing package PR lost its branch")
        # GitHub forks share Git objects. Only create a new ref, never patch a ref.
        tree = gh.api(
            "POST",
            origin + "/git/trees",
            {
                "base_tree": tip["commit"]["tree"]["sha"],
                "tree": [
                    dict(path=path, type="blob", mode="100644", content=text)
                    for path, text in files.items()
                ],
            },
        )
        head = gh.api(
            "POST",
            origin + "/git/commits",
            dict(message=title, tree=tree["sha"], parents=[parent]),
        )["sha"]
        check_current("stable", manifest)
        gh.api("POST", origin + "/git/refs", dict(ref="refs/heads/" + branch, sha=head))
    check_current("stable", manifest)
    if gh.api("GET", f"{origin}/git/ref/heads/{branch}")["object"]["sha"] != head:
        raise ValueError("Package branch moved")
    body = f"Desktop {version} for x64 and ARM64.\n\nhttps://github.com/UniClipboard/UniClipboard/releases/tag/desktop/v{cli.identity(manifest)}"
    pr = gh.api(
        "POST",
        repo + "/pulls",
        dict(title=title, body=body, head=f"{owner}:{branch}", base=base),
    )
    if pr["head"]["sha"] != head:
        raise ValueError("Submitted PR head mismatch")
    print(pr["html_url"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("channel", choices=["scoop", "winget"])
    submit(GitHub(API), parser.parse_args().channel)
