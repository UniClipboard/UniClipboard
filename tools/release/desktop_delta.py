#!/usr/bin/env python3
"""Build verified Desktop patches with the codec pinned by go.mod."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import sys
import subprocess
import tempfile
import tomllib

TOOLS_ROOT = Path(__file__).resolve().parents[2]
ROOT = Path(os.environ.get("UNIC_RELEASE_SOURCE_ROOT", TOOLS_ROOT)).resolve()
MYGO = "github.com/egoist/mygo"
MYGO_FORK = "github.com/UniClipboard/mygo"


def build_tool(directory):
    # Compile in a separate module. Never alter the Go cache or impersonate
    # an upstream import path to access Go internal packages.
    env = dict(os.environ, GOWORK="off")
    env.pop("UNIC_UPDATE_PRIVATE_KEY", None)
    sums = (ROOT / "go.sum").read_text().splitlines()
    pinned = json.loads(
        subprocess.check_output(
            ["go", "list", "-mod=readonly", "-m", "-json", MYGO], cwd=ROOT, env=env
        )
    )
    effective = pinned.get("Replace", pinned)
    path = effective["Path"]
    if path not in (MYGO, MYGO_FORK) or not effective.get("Version"):
        raise ValueError("expected the pinned mygo module")
    version = effective["Version"]
    module = json.loads(
        subprocess.check_output(
            ["go", "mod", "download", "-json", MYGO], cwd=ROOT, env=env
        )
    )
    if module["Path"] != path or module["Version"] != version:
        raise ValueError("expected the pinned mygo module")
    if f"{path} {version} {module['Sum']}" not in sums:
        raise ValueError("untrusted mygo version")
    go_version = re.search(r"^go (.+)$", (ROOT / "go.mod").read_text(), re.M)[1]
    config = f"module desktopdelta\n\ngo {go_version}\nrequire {MYGO} {pinned['Version']}\n"
    if "Replace" in pinned:
        config += f"replace {MYGO} => {path} {version}\n"
    (directory / "go.mod").write_text(config)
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
    # beta.19 split out the version comparator. Relocate only its import
    # so this independent module can build the same codec and comparator.
    update = upstream / "internal/update"
    for package in (update, update / "version"):
        for f in package.glob("*.go"):
            if f.name.endswith("_test.go"):
                continue
            dest = codec / f.relative_to(update)
            dest.parent.mkdir(exist_ok=True)
            dest.write_bytes(
                f.read_bytes().replace(
                    b'"github.com/egoist/mygo/internal/update/version"',
                    b'"desktopdelta/codec/version"',
                )
            )
    source = Path(__file__).with_name("delta")
    (directory / "driver").mkdir()
    shutil.copyfile(source / "driver.go", directory / "driver/driver.go")
    shutil.copyfile(source / "main.go.in", directory / "main.go")
    tool = directory / ("desktop-delta.exe" if os.name == "nt" else "desktop-delta")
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


def fetch(client, bucket, key, path, size):
    if type(size) is not int or not 0 < size <= 512 << 20:
        raise ValueError("invalid release object size")
    digest = hashlib.sha256()
    obj = client.get_object(Bucket=bucket, Key=key)
    with obj["Body"] as stream, path.open("xb") as out:
        remaining = size
        while chunk := stream.read(min(1 << 20, remaining + 1)):
            remaining -= len(chunk)
            if remaining < 0:
                raise ValueError("oversized release object")
            digest.update(chunk)
            out.write(chunk)
        if remaining:
            raise ValueError("short release object")
    return digest.hexdigest()


def existing(directory, client, bucket, prefix, public_key, body):
    """Retry the signed selection even when the base has since been withdrawn."""
    from botocore.exceptions import ClientError

    try:
        obj = client.get_object(Bucket=bucket, Key=prefix + "desktop-update-v1.json")
    except ClientError as error:
        if error.response["Error"]["Code"] in ("NoSuchKey", "404"):
            return None
        raise
    with obj["Body"] as stream:
        raw = stream.read((96 << 10) + 1)
    payload = json.loads(
        subprocess.check_output(
            [
                "go",
                "run",
                TOOLS_ROOT / "tools/release/update-sign/main.go",
                "-manifest",
                "-verify",
                "-public-key",
                public_key,
            ],
            input=raw,
            cwd=ROOT,
        )
    )
    for field in ("version", "buildNumber", "product"):
        if payload[field] != body[field]:
            raise ValueError("existing release identity mismatch")
    patches, files = {}, []
    for item in payload["artifacts"]:
        platform = item["platform"]
        for patch in item.get("deltas", []):
            name = f"{platform}-from-{patch['from']}.delta"
            if Path(name).name != name:
                raise ValueError("unsafe patch name")
            path = directory / name
            if (
                fetch(client, bucket, prefix + name, path, patch["size"])
                != patch["sha256"]
            ):
                raise ValueError("immutable delta checksum mismatch")
            patches.setdefault(platform, []).append(patch)
            files.append((prefix + name, path))
    return patches, files


def discover(directory, client, bucket, platforms, history):
    from botocore.exceptions import BotoCoreError, ClientError

    frozen = {}
    try:
        items = history()["data"]["bases"]
        if not isinstance(items, list) or len(items) > 4:
            raise ValueError("invalid Desktop base list")
        for item in items:
            frozen[(item["version"], item["buildNumber"])] = platforms
    except (OSError, KeyError, TypeError, ValueError) as e:
        print(f"Delta history unavailable: {type(e).__name__}", file=sys.stderr)
        return []
    bases = []
    for version, build in frozen:
        if (
            not isinstance(version, str)
            or not isinstance(build, str)
            or not re.fullmatch(r"[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}", version)
            or not re.fullmatch(r"[1-9][0-9]{0,8}", build)
        ):
            continue
        root = f"artifacts/desktop/{version}/build.{build}/"
        dest = directory / f"{version}-build.{build}"
        dest.mkdir()
        try:
            obj = client.get_object(Bucket=bucket, Key=root + "release-manifest.json")
            with obj["Body"] as stream:
                raw = stream.read((2 << 20) + 1)
            if len(raw) > 2 << 20:
                raise ValueError("oversized release catalogue")
            data = json.loads(raw)
            if (data["product"], data["version"], str(data["build_number"])) != (
                "desktop",
                version,
                build,
            ):
                raise ValueError("base identity mismatch")
            catalog = dest / "release-manifest.json"
            catalog.write_bytes(json.dumps(data).encode())
        except (ClientError, BotoCoreError, KeyError, ValueError, TypeError) as e:
            print(f"Skipping {root}: {type(e).__name__}", file=sys.stderr)
            continue
        available = []
        for platform in platforms:
            try:
                spec = select(catalog, platform)
                path = Path(spec["file"])
                if (
                    fetch(client, bucket, root + path.name, path, spec["size"])
                    != spec["sha256"]
                ):
                    raise ValueError("base checksum mismatch")
                available.append(platform)
            except (
                OSError,
                ClientError,
                BotoCoreError,
                KeyError,
                ValueError,
                TypeError,
            ) as e:
                print(f"Skipping {root}{platform}: {type(e).__name__}", file=sys.stderr)
        if available:
            bases.append((catalog, available))
    return bases


def prepare(directory, bases, target, public_key, private_key, public, prefix, budget):
    """Keep optional generation separate from immutable upload and signing gates."""
    patches = {}
    files = []
    try:
        tool = build_tool(directory)
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        print(f"Delta compiler unavailable: {type(error).__name__}", file=sys.stderr)
        return patches, files
    seen = set()
    for base, platforms in bases:
        try:
            old = json.loads(base.read_bytes())
            number = (old["version"], old["build_number"])
            if number in seen or len(seen) >= 4:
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
            if record["size"] > budget:
                print(
                    f"Skipping {platform} delta over release size limit",
                    file=sys.stderr,
                )
                path.unlink()
                continue
            budget -= record["size"]
            signed = json.loads(
                subprocess.check_output(
                    [
                        "go",
                        "run",
                        TOOLS_ROOT / "tools/release/update-sign/main.go",
                        "-file",
                        path,
                    ],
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
