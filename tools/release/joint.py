#!/usr/bin/env python3
"""Prepare the Desktop metadata for an accepted bundle."""

import argparse
import json
from pathlib import Path

from release import digest, identity, metadata, run, validate_manifest

PRODUCTS = Path("release/products.toml")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version")
    parser.add_argument("--metadata", type=Path, default=PRODUCTS)
    parser.add_argument("--cli-manifest", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--github-output", type=Path, required=True)
    args = parser.parse_args()
    cli = metadata(args.metadata)
    desktop = metadata(args.metadata, "desktop")
    manifest = validate_manifest(args.cli_manifest)
    if (
        desktop["version"] != args.version
        or not manifest["source_clean"]
        or manifest["source_sha"] != run(["git", "rev-parse", "HEAD"])
        or manifest["metadata_sha256"] != digest(args.metadata)
        or identity(manifest) != identity(cli)
        or identity(manifest) != identity(desktop)
        or set(manifest["targets"]) != set(cli["targets"])
        or set(desktop["targets"]) != set(cli["targets"])
    ):
        raise ValueError("Bundled programs do not match the Desktop plan")
    lock = {
        "version": desktop["version"],
        "build_number": desktop["build_number"],
        "targets": desktop["targets"],
        "update_public_key": desktop["update_public_key"],
        "cli_version": manifest["version"],
        "cli_build_number": manifest["build_number"],
        "cli_manifest_sha256": digest(args.cli_manifest),
    }
    args.output.write_text(
        "schema = 1\n[products.desktop]\n"
        + "".join(f"{key} = {json.dumps(value)}\n" for key, value in lock.items())
    )
    with args.github_output.open("a") as output:
        print(f"desktop_build={desktop['build_number']}", file=output)
        print(f"cli_manifest_sha256={lock['cli_manifest_sha256']}", file=output)


if __name__ == "__main__":
    main()
