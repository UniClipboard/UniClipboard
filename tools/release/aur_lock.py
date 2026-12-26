"""Refresh an incompatible rolling AUR lock from a verified CLI publication."""

import argparse
import json
from pathlib import Path
import re
import sys
from tempfile import TemporaryDirectory

import release as cli

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "package"))
import desktop  # noqa: E402


def verify(metadata, work):
    mismatch = None
    for target in ("linux-amd64", "linux-arm64"):
        try:
            desktop.fetch_cli(
                argparse.Namespace(
                    metadata=metadata,
                    target=target,
                    allow_ci=False,
                    output=work / target,
                )
            )
        except desktop.SharedSourceMismatch as error:
            mismatch = error
    if mismatch:
        raise mismatch


def published_after(locked):
    from joint_plan import PREFIX, github_pages

    releases = github_pages(f"{PREFIX}/releases?per_page=100")
    candidates = {}
    for item in releases:
        tag = item["tag_name"]
        if item["draft"] or not tag.startswith("cli/v"):
            continue
        identity = tag.removeprefix("cli/v")
        if not cli.NPM_BUILD.fullmatch(identity) or cli.version_order(
            identity
        ) <= cli.version_order(locked):
            continue
        candidates[identity] = item
    for identity in sorted(candidates, key=cli.version_order, reverse=True):
        [asset] = [
            a
            for a in candidates[identity]["assets"]
            if a["name"] == "release-manifest.json"
        ]
        yield identity, asset["digest"].removeprefix("sha256:")


def refresh(args, work):
    current = cli.metadata(args.metadata, "desktop")
    locked = f"{current['cli_version']}-build.{current['cli_build_number']}"
    try:
        verify(args.metadata, work / "current")
        return "ready", locked
    except desktop.SharedSourceMismatch as error:
        print(error)
    if args.check:
        raise ValueError("rolling CLI lock is incompatible")
    candidates = (
        published_after(locked) if args.discover else [(args.identity, args.digest)]
    )
    for identity, digest in candidates:
        if not cli.NPM_BUILD.fullmatch(identity) or not cli.SHA256.fullmatch(digest):
            raise ValueError("invalid published CLI identity")
        if cli.version_order(identity) <= cli.version_order(locked):
            continue
        version, build = identity.split("-build.")
        text = args.metadata.read_text()
        for key, value in {
            "cli_version": version,
            "cli_build_number": int(build),
            "cli_manifest_sha256": digest,
        }.items():
            text, count = re.subn(
                rf"(?m)^{key} = .+$", f"{key} = {json.dumps(value)}", text
            )
            if count != 1:
                raise ValueError(f"expected one lock field: {key}")
        candidate = work / "products.toml"
        candidate.write_text(text)
        try:
            verify(candidate, work / identity)
        except desktop.SharedSourceMismatch as error:
            print(identity, error)
            continue
        args.metadata.write_text(text)
        return "lock", identity
    # Only a previously requested Stable source delivery can prepare a CLI PR.
    return "prepare" if args.discover else "incompatible", current["version"]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("identity", nargs="?")
    parser.add_argument("digest", nargs="?")
    parser.add_argument("--discover", action="store_true")
    parser.add_argument("--check", action="store_true")
    parser.add_argument("--metadata", type=Path, default=Path("release/products.toml"))
    parser.add_argument("--github-output", type=Path)
    args = parser.parse_args()
    if args.discover or args.check:
        if args.identity or args.digest or args.discover and args.check:
            parser.error("select one lock operation")
    elif not cli.NPM_BUILD.fullmatch(args.identity or "") or not cli.SHA256.fullmatch(
        args.digest or ""
    ):
        parser.error("expected a published CLI identity and digest")
    with TemporaryDirectory() as tmp:
        state, identity = refresh(args, Path(tmp))
    print(f"AUR lock: {state} {identity}")
    if args.github_output:
        with args.github_output.open("a") as stream:
            print(f"state={state}\nidentity={identity}", file=stream)


if __name__ == "__main__":
    main()
