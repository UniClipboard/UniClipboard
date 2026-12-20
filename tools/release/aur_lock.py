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
    for target in ("linux-amd64", "linux-arm64"):
        desktop.fetch_cli(
            argparse.Namespace(
                metadata=metadata, target=target, allow_ci=False, output=work / target
            )
        )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("identity")
    parser.add_argument("digest")
    parser.add_argument("--metadata", type=Path, default=Path("release/products.toml"))
    args = parser.parse_args()
    current = cli.metadata(args.metadata, "desktop")
    locked = f"{current['cli_version']}-build.{current['cli_build_number']}"
    if not cli.NPM_BUILD.fullmatch(args.identity) or not cli.SHA256.fullmatch(
        args.digest
    ):
        raise ValueError("invalid published CLI identity")
    if cli.version_order(args.identity) <= cli.version_order(locked):
        return
    with TemporaryDirectory() as tmp:
        work = Path(tmp)
        try:
            verify(args.metadata, work / "current")
        except desktop.SharedSourceMismatch as error:
            print(error)
        else:
            return
        version, build = args.identity.split("-build.")
        text = args.metadata.read_text()
        for key, value in {
            "cli_version": version,
            "cli_build_number": int(build),
            "cli_manifest_sha256": args.digest,
        }.items():
            text, count = re.subn(
                rf"(?m)^{key} = .+$", f"{key} = {json.dumps(value)}", text
            )
            if count != 1:
                raise ValueError(f"expected one lock field: {key}")
        candidate = work / "products.toml"
        candidate.write_text(text)
        verify(candidate, work / "candidate")
        args.metadata.write_text(text)


if __name__ == "__main__":
    main()
