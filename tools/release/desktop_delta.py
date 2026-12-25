#!/usr/bin/env python3
"""Build verified Desktop patches with the unmodified codec pinned by go.mod."""

import argparse
import json
import os
from pathlib import Path
import re
import shutil
import sys
import subprocess
import tempfile
import tomllib

ROOT = Path(__file__).resolve().parents[2]
MYGO = "github.com/egoist/mygo"


def build_tool(directory):
    # Compile in a separate module. Never alter the Go cache or impersonate
    # an upstream import path to access Go internal packages.
    env = dict(os.environ, GOWORK="off")
    env.pop("UNIC_UPDATE_PRIVATE_KEY", None)
    module = json.loads(
        subprocess.check_output(
            ["go", "mod", "download", "-json", MYGO], cwd=ROOT, env=env
        )
    )
    version = module["Version"]
    if module["Path"] != MYGO or "Replace" in module:
        raise ValueError("expected the pinned mygo module")
    sums = (ROOT / "go.sum").read_text().splitlines()
    if f"{MYGO} {version} {module['Sum']}" not in sums:
        raise ValueError("untrusted mygo version")
    go_version = re.search(r"^go (.+)$", (ROOT / "go.mod").read_text(), re.M)[1]
    (directory / "go.mod").write_text(
        f"module desktopdelta\n\ngo {go_version}\nrequire {MYGO} {version}\n"
    )
    shutil.copyfile(ROOT / "go.sum", directory / "go.sum")
    subprocess.run(
        ["go", "mod", "verify"],
        cwd=directory,
        env=env,
        stdout=subprocess.DEVNULL,
        check=True,
    )
    upstream = Path(module["Dir"])
    codec = directory / "codec"
    codec.mkdir()
    shutil.copyfile(upstream / "LICENSE", codec / "LICENSE")
    for f in (upstream / "internal/update").glob("*.go"):
        if not f.name.endswith("_test.go"):
            shutil.copyfile(f, codec / f.name)
    source = Path(__file__).with_name("delta")
    (directory / "driver").mkdir()
    shutil.copyfile(source / "driver.go", directory / "driver/driver.go")
    shutil.copyfile(source / "main.go.in", directory / "main.go")
    tool = directory / "desktop-delta"
    subprocess.run(
        ["go", "build", "-trimpath", "-o", tool, "main.go"],
        cwd=directory,
        env=env,
        check=True,
    )
    return tool


def select(catalog, platform):
    data = json.loads(catalog.read_bytes())
    (item,) = [a for a in data["artifacts"] if a["target"] == platform and a["updater"]]
    name = item["file"]
    if (
        data["product"] != "desktop"
        or name != Path(name).name
        or name in ("", ".", "..")
        or not re.fullmatch(
            r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)", data["version"]
        )
        or type(data["build_number"]) is not int
        or not 1 <= data["build_number"] <= 999999999
    ):
        raise ValueError("invalid Desktop catalogue")
    return dict(
        file=str(catalog.parent / name),
        version=data["version"],
        build=data["build_number"],
        sha256=item["sha256"],
        signature=item["signature"],
        size=item["size"],
    )


def generate(tool, base, target, platform, key, output):
    request = dict(
        base=select(base, platform),
        target=select(target, platform),
        platform=platform,
        key=key,
        output=str(output),
    )
    env = os.environ.copy()
    env.pop("UNIC_UPDATE_PRIVATE_KEY", None)
    return json.loads(
        subprocess.check_output(
            [tool], input=json.dumps(request).encode(), env=env, timeout=1200
        )
    )


def prepare(
    directory, bases, target, public_key, private_key, public, prefix, platforms
):
    """Keep optional generation separate from immutable upload and signing gates."""
    patches = {}
    files = []
    try:
        tool = build_tool(directory)
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        print(f"Delta compiler unavailable: {type(error).__name__}", file=sys.stderr)
        return patches, files
    seen = set()
    for base in bases:
        try:
            old = json.loads(base.read_bytes())
            number = (old["version"], old["build_number"])
            if number in seen:
                continue
            seen.add(number)
        except (OSError, KeyError, TypeError, ValueError):
            print("Skipping unavailable delta base", file=sys.stderr)
            continue
        for platform in platforms:
            path = directory / f"{len(files)}.delta"
            try:
                record = generate(tool, base, target, platform, public_key, path)
            except (
                OSError,
                TypeError,
                KeyError,
                ValueError,
                subprocess.SubprocessError,
            ) as error:
                print(
                    f"Skipping delta for {platform}: {type(error).__name__}",
                    file=sys.stderr,
                )
                path.unlink(missing_ok=True)
                continue
            signed = json.loads(
                subprocess.check_output(
                    ["go", "run", "./tools/release/update-sign", "-file", path],
                    cwd=ROOT,
                    env={**os.environ, "UNIC_UPDATE_PRIVATE_KEY": private_key},
                )
            )
            if (
                signed["public_key"] != public_key
                or signed["sha256"] != record["sha256"]
                or signed["size"] != record["size"]
            ):
                raise ValueError("delta changed before signing or key mismatch")
            name = f"{platform}-from-{record['from']}.delta"
            key = prefix + name
            url = public + "/" + key
            patches.setdefault(platform, []).append(
                {
                    "from": record["from"],
                    "format": record["format"],
                    "identity": record["identity"],
                    "size": record["size"],
                    "sha256": record["sha256"],
                    "signature": signed["signature"],
                    "downloadUrl": url,
                    "fallbackUrls": [url + "?source=origin"],
                }
            )
            files.append((key, path))
    return patches, files


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--base", type=Path, required=True, help="Old release-manifest.json"
    )
    parser.add_argument(
        "--target", type=Path, required=True, help="New release-manifest.json"
    )
    parser.add_argument("--platform", required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    with (ROOT / "release/products.toml").open("rb") as stream:
        key = tomllib.load(stream)["products"]["desktop"]["update_public_key"]
    with tempfile.TemporaryDirectory() as d:
        print(
            json.dumps(
                generate(
                    build_tool(Path(d)),
                    args.base,
                    args.target,
                    args.platform,
                    key,
                    args.output,
                ),
                indent=2,
            )
        )
