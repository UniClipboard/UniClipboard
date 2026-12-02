"""Prepare and stage a legacy Desktop upgrade offer from exact release assets and v1 signer receipts."""

import argparse
import hashlib
from itertools import product
import json
from pathlib import Path
import re
import subprocess
import sys
from urllib.parse import quote

from desktop_release import request, safe_base

CHANNELS = ("alpha", "stable")
TARGETS = {
    "darwin-aarch64": "darwin-arm64.app.tar.gz",
    "darwin-x86_64": "darwin-amd64.app.tar.gz",
    "linux-aarch64": "linux-arm64.AppImage.tar.gz",
    "linux-x86_64": "linux-amd64.AppImage.tar.gz",
    "windows-aarch64": "windows-arm64-setup.exe",
    "windows-x86_64": "windows-amd64-setup.exe",
}
SOURCE_COMMITS = {
    "1.6.2-alpha.2": "0a72be0fc1532824b72d8d3828462c205ad348f5",
    "1.6.2": "c6483d73c7a0234be68571fdb5fa3d38a17c4871",
}
REPOSITORY = "UniClipboard/UniClipboard"
PUBLIC = "https://release.uniclipboard.app"
RELEASE_BUCKET = "uniclipboard-releases"


def validate_channel(channel):
    if channel not in CHANNELS:
        raise ValueError(f"unsupported legacy Desktop offer channel: {channel}")
    return channel


def offer_filename(channel="alpha"):
    return f"desktop-legacy-{validate_channel(channel)}.json"


def offer_r2_key(channel, manifest_digest):
    channel = validate_channel(channel)
    if not re.fullmatch(r"[a-f0-9]{64}", manifest_digest or ""):
        raise ValueError("invalid manifest digest")
    return f"_control/desktop-legacy-{channel}/{manifest_digest}.json"


def channel_api_path(channel="alpha"):
    return f"/api/channels/desktop%2F{validate_channel(channel)}"


def validate_github_release(release, tag, channel="alpha"):
    channel = validate_channel(channel)
    if channel == "alpha":
        if release != {"isDraft": False, "isPrerelease": True, "tagName": tag}:
            raise ValueError("expected an exact published GitHub prerelease")
        return
    if (
        not isinstance(release, dict)
        or set(release) != {"isDraft", "isPrerelease", "tagName"}
        or release.get("isDraft") is not False
        or not isinstance(release.get("isPrerelease"), bool)
        or release.get("tagName") != tag
    ):
        raise ValueError("expected an exact published GitHub release")


def digest(path):
    with path.open("rb") as data:
        return hashlib.file_digest(data, "sha256").hexdigest()


def prepare(version, build, admin, legacy_source, output, channel="alpha"):
    channel = validate_channel(channel)
    # Every 2.x Desktop line upgrades from the same v1 fixture set, so the
    # verification accepts any stable 2.x version instead of only 2.0.x.
    if not re.fullmatch(r"2\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)", version):
        raise ValueError("invalid Desktop version")
    if not re.fullmatch(r"[1-9][0-9]{0,8}", build):
        raise ValueError("invalid Desktop build number")
    commit = subprocess.check_output(
        ["git", "-C", legacy_source, "rev-parse", "HEAD"], text=True
    ).strip()
    if commit not in SOURCE_COMMITS.values():
        raise ValueError("unexpected v1 updater source")
    publication = request(
        PUBLIC,
        f"/artifacts/desktop/{version}/build.{build}/publication.json?source=origin",
    )
    if (
        publication.get("status") != "available"
        or publication.get("product") != "desktop"
        or publication.get("version") != version
        or publication.get("build_number") != int(build)
        or publication.get("fixture") is not False
    ):
        raise ValueError("unexpected numbered Desktop publication receipt")
    release_id = publication["release"]["id"]
    registered = request(
        safe_base(admin), "/api/releases/" + quote(release_id, safe=""), access=True
    )["data"]
    tag = f"desktop/v{version}-build.{build}"
    registration_digest = registered.get("contentHash", "")
    if (
        registered.get("productId") != "desktop"
        or registered.get("version") != version
        or registered.get("buildNumber") != build
        or registered.get("tagName") != tag
        or registered.get("status") != "ready"
        or not re.fullmatch(r"[a-f0-9]{64}", registration_digest or "")
    ):
        raise ValueError("unexpected numbered Desktop registration")
    release = json.loads(
        subprocess.check_output(
            [
                "gh",
                "release",
                "view",
                tag,
                "--repo",
                REPOSITORY,
                "--json",
                "isDraft,isPrerelease,tagName",
            ],
            text=True,
        )
    )
    validate_github_release(release, tag, channel=channel)
    output.mkdir(parents=True, exist_ok=False)
    assets = output / "assets"
    assets.mkdir()
    filenames = {
        platform: f"uniclipboard-{version}-build.{build}-{suffix}"
        for platform, suffix in TARGETS.items()
    }
    subprocess.run(
        [
            "gh",
            "release",
            "download",
            tag,
            "--repo",
            REPOSITORY,
            "--dir",
            output,
            "--pattern",
            "release-manifest.json",
        ]
        + [arg for name in filenames.values() for arg in ("--pattern", name)],
        check=True,
    )
    manifest = output / "release-manifest.json"
    if digest(manifest) != publication["manifest_sha256"]:
        raise ValueError("GitHub catalogue differs from the origin publication")
    catalogue = json.loads(manifest.read_text())
    if (
        catalogue["version"] != version
        or catalogue["build_number"] != int(build)
        or catalogue["product"] != "desktop"
        or catalogue["development"]
        or not catalogue["source_clean"]
        or catalogue["source_sha"] != registered.get("source")
    ):
        raise ValueError("unexpected GitHub release catalogue")
    records = {record["file"]: record for record in catalogue["artifacts"]}
    for name in filenames.values():
        path = output / name
        record = records[name]
        if path.stat().st_size != record["size"] or digest(path) != record["sha256"]:
            raise ValueError(f"release payload does not match catalogue: {name}")
        if "-darwin-" in name and not (
            record["payload_signed"] and record["notarized"]
        ):
            raise ValueError(f"macOS payload requires signing and notarization: {name}")
        # The pinned legacy signer expects the historical capitalized prefix.
        path.rename(assets / ("UniClipboard" + name.removeprefix("uniclipboard")))
    verification = output / "v1-signature-verification.json"
    subprocess.run(
        [
            "go",
            "run",
            "./cmd/updater-sign",
            "--artifacts-dir",
            assets,
            "--evidence",
            verification,
        ],
        cwd=legacy_source / "apps/gui-go",
        check=True,
    )
    signed = {
        item["filename"]: item
        for item in json.loads(verification.read_text())["artifacts"]
    }
    signatures = {}
    for platform, name in filenames.items():
        legacy_name = "UniClipboard" + name.removeprefix("uniclipboard")
        record = signed[legacy_name]
        sidecar = assets / (legacy_name + ".sig")
        if (
            not record["verifiedByClient"]
            or record["sha256"] != records[name]["sha256"]
            or record["signatureSha256"] != digest(sidecar)
        ):
            raise ValueError(f"legacy verifier did not accept {name}")
        signatures[platform] = sidecar.read_text().strip()
    record = {
        "version": version,
        "buildNumber": build,
        "manifestDigest": registration_digest,
        "sourceVersions": list(SOURCE_COMMITS),
        "signatures": signatures,
    }
    (output / offer_filename(channel)).write_text(
        json.dumps(record, indent=2) + "\n"
    )
    return record


def stage(
    version,
    build,
    admin,
    endpoint,
    work,
    receipts_dir,
    channel="alpha",
    bucket=RELEASE_BUCKET,
    github_output=None,
    client=None,
):
    from desktop_release import matches, storage

    channel = validate_channel(channel)
    path = work / offer_filename(channel)
    offer = json.loads(path.read_text())
    manifest_path = work / "release-manifest.json"
    manifest = json.loads(manifest_path.read_text())
    registration = offer["manifestDigest"]
    if (offer["version"], offer["buildNumber"]) != (version, build):
        raise ValueError("offer identity does not match requested version/build")
    if not re.fullmatch(r"[a-f0-9]{64}", registration):
        raise ValueError("invalid offer manifest digest")
    if set(offer["sourceVersions"]) != set(SOURCE_COMMITS):
        raise ValueError("unexpected offer source versions")
    if set(offer["signatures"]) != set(TARGETS):
        raise ValueError("unexpected offer target signatures")
    by_name = {item["file"]: item["sha256"] for item in manifest["artifacts"]}
    checked = set()
    for receipt_path in sorted(receipts_dir.glob("*/report.json")):
        receipt = json.loads(receipt_path.read_text())
        if "channel" in receipt and receipt["channel"] != channel:
            raise ValueError(f"receipt channel mismatch: {receipt_path}")
        identity = (receipt["source_version"], receipt["target"])
        name = f"uniclipboard-{version}-build.{build}-" + TARGETS[identity[1]]
        if (
            receipt["status"] != "passed"
            or receipt["manifest_digest"] != registration
            or receipt["candidate_sha256"] != by_name[name]
            or identity in checked
        ):
            raise ValueError(f"invalid native receipt: {receipt_path}")
        checked.add(identity)
    if checked != set(product(SOURCE_COMMITS, TARGETS)):
        raise ValueError("incomplete native upgrade receipts")

    origin = request(
        PUBLIC,
        f"/artifacts/desktop/{version}/build.{build}/publication.json?source=origin",
    )
    if (
        origin.get("status") != "available"
        or origin.get("manifest_sha256") != digest(manifest_path)
    ):
        raise ValueError("origin publication receipt does not match manifest")
    admin_base = safe_base(admin)
    release = request(
        admin_base, "/api/releases/" + quote(origin["release"]["id"], safe=""), access=True
    )["data"]
    if release.get("contentHash") != registration or release.get("status") != "ready":
        raise ValueError("FlareRelease registration does not match offer")
    state = request(admin_base, channel_api_path(channel), access=True)["data"]

    if client is None:
        client = storage(endpoint, False)
    key = offer_r2_key(channel, registration)
    if not matches(client, bucket, key, path):
        try:
            client.put_object(
                Bucket=bucket,
                Key=key,
                Body=path.read_bytes(),
                ContentType="application/json",
                IfNoneMatch="*",
            )
        except Exception as error:
            code = getattr(error, "response", {}).get("Error", {}).get("Code")
            if code not in ("PreconditionFailed", "412"):
                raise
    if not matches(client, bucket, key, path):
        raise ValueError(f"staged R2 object does not match local offer: {key}")
    result = {
        "status": "staged",
        "channel": channel,
        "r2_key": key,
        "registration_digest": registration,
        "offer_sha256": digest(path),
        "native_receipts": len(checked),
        "expected_revision": state["internalRevision"],
        "current_version": state["currentVersion"],
        "current_build_number": state["currentBuildNumber"],
    }
    (work / "legacy-staging.json").write_text(json.dumps(result, indent=2) + "\n")
    if github_output:
        with Path(github_output).open("a", encoding="utf-8") as output:
            print(f"expected_revision={state['internalRevision']}", file=output)
    return result


def main(argv=None):
    argv = list(sys.argv[1:] if argv is None else argv)
    if argv[:1] == ["stage"]:
        parser = argparse.ArgumentParser(description="Stage a verified legacy Desktop offer in R2.")
        parser.add_argument("--version", required=True)
        parser.add_argument("--build", required=True)
        parser.add_argument("--channel", choices=CHANNELS, default="alpha")
        parser.add_argument("--admin", required=True)
        parser.add_argument("--endpoint", required=True)
        parser.add_argument("--work", required=True, type=Path)
        parser.add_argument("--receipts", required=True, type=Path)
        parser.add_argument("--bucket", default=RELEASE_BUCKET)
        parser.add_argument("--github-output", type=Path)
        args = parser.parse_args(argv[1:])
        result = stage(
            args.version,
            args.build,
            args.admin,
            args.endpoint,
            args.work.resolve(),
            args.receipts.resolve(),
            channel=args.channel,
            bucket=args.bucket,
            github_output=args.github_output,
        )
        print(json.dumps(result))
        return

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", required=True)
    parser.add_argument("--build", required=True)
    parser.add_argument("--channel", choices=CHANNELS, default="alpha")
    parser.add_argument("--admin", required=True)
    parser.add_argument("--legacy-source", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args(argv)
    prepare(
        args.version,
        args.build,
        args.admin,
        args.legacy_source.resolve(),
        args.output.resolve(),
        channel=args.channel,
    )


if __name__ == "__main__":
    main()
