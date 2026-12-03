#!/usr/bin/env python3
"""Manage iOS production profiles, App Store Connect build slots and TestFlight notes."""

import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import plistlib
import subprocess
import sys
import tempfile
import time
from urllib.error import HTTPError, URLError
from urllib.parse import quote, urlencode
from urllib.request import Request, urlopen

import prepare_release
from mobile import METADATA, mobile_metadata

ASC_API = "https://api.appstoreconnect.apple.com"
TESTFLIGHT_LOCALES = ("en-US", "zh-Hans")
PREFERRED_PROFILE_NAMES = {
    "": "UniClipboard App Store",
    ".Share": "UniClipboard Share App Store",
    ".Keyboard": "UniClipboard Keyboard App Store",
    ".LiveActivity": "UniClipboard LiveActivity App Store",
}
PRODUCTION_SUFFIXES = ("", ".Share", ".Keyboard", ".LiveActivity")
SHARE_GROUP_SUFFIXES = ("", ".Share", ".Keyboard")


def decode_private_key(raw: str) -> bytes:
    stripped = raw.strip()
    if stripped.startswith("-----BEGIN "):
        data = (stripped + "\n").encode("utf-8")
    else:
        data = base64.b64decode(stripped)
    if b"-----BEGIN PRIVATE KEY-----" not in data:
        raise ValueError("ASC private key must be a PKCS#8 PEM or base64-encoded PEM")
    return data


def make_asc_jwt(key_id: str, issuer_id: str, key_path: Path) -> str:
    ruby_script = r"""
require 'openssl'
require 'json'
require 'base64'
key_id, issuer_id, key_path = ARGV
key = OpenSSL::PKey.read(File.read(key_path))
b64 = ->(d) { Base64.urlsafe_encode64(d).delete('=') }
header = b64.({ alg: 'ES256', kid: key_id, typ: 'JWT' }.to_json)
now = Time.now.to_i
payload = b64.({ iss: issuer_id, iat: now, exp: now + 1200, aud: 'appstoreconnect-v1' }.to_json)
input = "#{header}.#{payload}"
der = key.sign(OpenSSL::Digest::SHA256.new, input)
r, s = OpenSSL::ASN1.decode(der).value.map { |i| i.value.to_s(2) }
raw = [r, s].map { |c| c.length > 32 ? c[-32..-1] : c.rjust(32, "\x00") }.join
print "#{input}.#{b64.(raw)}"
"""
    return subprocess.check_output(
        ["ruby", "-e", ruby_script, key_id, issuer_id, str(key_path)],
        text=True,
    ).strip()


def asc_request(base: str, path: str, token: str, *, method="GET", body=None) -> dict:
    req = Request(
        base.rstrip("/") + path,
        data=json.dumps(body).encode("utf-8") if body is not None else None,
        headers={
            "Authorization": f"Bearer {token}",
            "Accept": "application/json",
            "Content-Type": "application/json",
            "User-Agent": "UniClipboard-Release",
        },
        method=method,
    )
    with urlopen(req, timeout=60) as response:
        data = response.read((8 << 20) + 1)
    if len(data) > 8 << 20:
        raise ValueError("App Store Connect response exceeds size limit")
    return json.loads(data)


def decode_mobileprovision(path: Path) -> dict:
    raw = subprocess.check_output(["security", "cms", "-D", "-i", str(path)])
    return plistlib.loads(raw)


def validate_profile_plist(profile: dict, app: str, bundle: str, team: str | None) -> tuple[str, str]:
    group = f"group.{app}.incoming-share"
    legacy_group = f"group.{app}"
    (identifier,) = profile["TeamIdentifier"]
    if team is not None and identifier != team:
        raise ValueError("iOS production profiles must use the same team")
    entitlements = profile["Entitlements"]
    if entitlements["application-identifier"] != identifier + "." + bundle:
        raise ValueError(f"iOS production profile application identifier mismatch for {bundle}")
    groups = entitlements.get("com.apple.security.application-groups", [])
    if bundle in {app + suffix for suffix in SHARE_GROUP_SUFFIXES} and group not in groups:
        raise ValueError(f"iOS production share group ({group}) is missing from profile for {bundle}")
    if bundle == app and legacy_group not in groups:
        raise ValueError(f"iOS production legacy history App Group ({legacy_group}) is missing from app profile")
    if entitlements.get("get-task-allow") or profile.get("ProvisionedDevices") or profile.get("ProvisionsAllDevices"):
        raise ValueError(f"iOS archive export requires App Store distribution profile for {bundle}")
    return identifier, profile["Name"]


def install_profile_bytes(uuid: str, content: bytes, destinations: list[Path] | None = None) -> None:
    targets = destinations or [
        Path.home() / "Library/Developer/Xcode/UserData/Provisioning Profiles",
        Path.home() / "Library/MobileDevice/Provisioning Profiles",
    ]
    for directory in targets:
        directory.mkdir(parents=True, exist_ok=True)
        (directory / f"{uuid}.mobileprovision").write_bytes(content)


def validate_local_files(paths: list[str], metadata_path: Path = METADATA, destinations: list[Path] | None = None) -> dict:
    app = mobile_metadata("ios", metadata_path)["application_id"]
    bundles = tuple(app + suffix for suffix in PRODUCTION_SUFFIXES)
    if len(paths) != len(bundles):
        raise ValueError("expected four mobileprovision paths (app, share, keyboard, live-activity)")
    profiles = {}
    team = None
    for bundle, raw_path in zip(bundles, paths, strict=True):
        path = Path(raw_path)
        profile = decode_mobileprovision(path)
        team, name = validate_profile_plist(profile, app, bundle, team)
        profiles[bundle] = name
        install_profile_bytes(profile["UUID"], path.read_bytes(), destinations)
    return {"team": team, "profiles": profiles}


def fetch_asc_profiles(
    key_id: str,
    issuer_id: str,
    key_path: Path,
    api_base: str = ASC_API,
    metadata_path: Path = METADATA,
    destinations: list[Path] | None = None,
    decode_fn=decode_mobileprovision,
) -> dict:
    app = mobile_metadata("ios", metadata_path)["application_id"]
    bundles = tuple(app + suffix for suffix in PRODUCTION_SUFFIXES)
    token = make_asc_jwt(key_id, issuer_id, key_path)
    payload = asc_request(
        api_base,
        "/v1/profiles?filter[profileType]=IOS_APP_STORE&filter[profileState]=ACTIVE&include=bundleId&limit=200",
        token,
    )
    bundle_ids_by_resource = {
        item["id"]: item["attributes"]["identifier"]
        for item in payload.get("included", [])
        if item.get("type") == "bundleIds"
    }
    candidates_by_bundle: dict[str, list[dict]] = {bundle: [] for bundle in bundles}
    for item in payload.get("data", []):
        rel = (item.get("relationships") or {}).get("bundleId", {}).get("data") or {}
        identifier = bundle_ids_by_resource.get(rel.get("id", ""))
        if identifier in candidates_by_bundle:
            candidates_by_bundle[identifier].append(item)

    profiles = {}
    team = None
    with tempfile.TemporaryDirectory(prefix="unic-ios-profiles-") as temporary:
        temp_dir = Path(temporary)
        for bundle in bundles:
            suffix = bundle[len(app):]
            preferred_name = PREFERRED_PROFILE_NAMES.get(suffix, "")
            items = candidates_by_bundle[bundle]
            if not items:
                raise ValueError(f"no active IOS_APP_STORE provisioning profile found in ASC for {bundle}")
            items.sort(
                key=lambda item: (
                    item.get("attributes", {}).get("name") == preferred_name,
                    item.get("attributes", {}).get("expirationDate", ""),
                ),
                reverse=True,
            )
            chosen = None
            last_error = None
            for index, item in enumerate(items):
                encoded = (item.get("attributes") or {}).get("profileContent")
                if not encoded:
                    continue
                content = base64.b64decode(encoded)
                probe = temp_dir / f"{bundle}-{index}.mobileprovision"
                probe.write_bytes(content)
                try:
                    plist = decode_fn(probe)
                    next_team, name = validate_profile_plist(plist, app, bundle, team)
                except Exception as exc:  # noqa: BLE001 - try remaining active profiles
                    last_error = exc
                    continue
                chosen = (next_team, name, plist["UUID"], content)
                break
            if chosen is None:
                raise ValueError(
                    f"no active ASC profile for {bundle} satisfied production entitlements"
                ) from last_error
            team, name, uuid, content = chosen
            profiles[bundle] = name
            install_profile_bytes(uuid, content, destinations)
    return {"team": team, "profiles": profiles}


def asc_app_id(base: str, bundle_id: str, token: str) -> str:
    query = urlencode({"filter[bundleId]": bundle_id, "limit": 10})
    apps = asc_request(base, f"/v1/apps?{query}", token)["data"]
    matches = [item["id"] for item in apps if item["attributes"]["bundleId"] == bundle_id]
    if len(matches) != 1:
        raise ValueError(f"expected one App Store Connect app for bundle ID {bundle_id}")
    return matches[0]


def check_asc_build(
    key_id: str,
    issuer_id: str,
    key_path: Path,
    api_base: str = ASC_API,
    metadata_path: Path = METADATA,
) -> dict:
    product = mobile_metadata("ios", metadata_path)
    bundle_id = product["application_id"]
    build_number = str(product["build_number"])
    token = make_asc_jwt(key_id, issuer_id, key_path)
    app_id = asc_app_id(api_base, bundle_id, token)
    builds = asc_request(
        api_base,
        f"/v1/builds?filter[app]={quote(app_id, safe='')}&filter[version]={quote(build_number, safe='')}&limit=5",
        token,
    ).get("data", [])
    if builds:
        raise ValueError(
            f"iOS build number {build_number} already exists in App Store Connect for {bundle_id}; bump build_number in release/products.toml"
        )
    return {"app_id": app_id, "bundle_id": bundle_id, "build_number": product["build_number"], "available": True}


def testflight_changelogs(root: Path, product: dict) -> dict[str, str]:
    version, build = product["version"], product["build_number"]
    notes = {}
    paths = prepare_release.changelog_paths("ios", version, build)
    for locale, path in zip(TESTFLIGHT_LOCALES, paths, strict=True):
        body = prepare_release.assert_finalized_markdown(
            root / path, version, build, "ios"
        )
        notes[locale] = prepare_release.strip_changelog_heading_markers(body)
    return notes


def wait_for_build(base: str, app_id: str, product: dict, token: str, wait_seconds: int) -> str:
    version, build = product["version"], str(product["build_number"])
    query = urlencode({
        "filter[app]": app_id,
        "filter[preReleaseVersion.version]": version,
        "filter[version]": build,
        "include": "preReleaseVersion",
        "limit": 20,
    })
    deadline = time.monotonic() + wait_seconds
    while True:
        try:
            payload = asc_request(base, f"/v1/builds?{query}", token)
        except HTTPError as error:
            if error.code != 429 and error.code < 500:
                raise
        except (URLError, TimeoutError):
            pass
        else:
            if (payload.get("links") or {}).get("next"):
                raise ValueError("unexpected pagination for an exact App Store Connect build")
            trains = {
                row["id"]
                for row in payload.get("included", [])
                if row["type"] == "preReleaseVersions"
                and row["attributes"]["platform"] == "IOS"
                and row["attributes"]["version"] == version
            }
            matches = [
                row for row in payload["data"]
                if row["attributes"]["version"] == build
                and (row["relationships"]["preReleaseVersion"].get("data") or {}).get("id") in trains
            ]
            if len(matches) > 1:
                raise ValueError(f"ambiguous App Store Connect iOS build {version} ({build})")
            if matches:
                state = matches[0]["attributes"]["processingState"]
                if state == "VALID":
                    return matches[0]["id"]
                if state != "PROCESSING":
                    raise ValueError(f"App Store Connect iOS build {version} ({build}) is {state}")
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise TimeoutError(f"App Store Connect iOS build {version} ({build}) is not ready for TestFlight notes")
        time.sleep(min(15, remaining))


def build_localizations(base: str, build_id: str, token: str) -> dict[str, dict]:
    path = f"/v1/builds/{quote(build_id, safe='')}/betaBuildLocalizations?limit=200"
    payload = asc_request(base, path, token)
    rows = {item["attributes"]["locale"]: item for item in payload["data"]}
    if len(rows) != len(payload["data"]) or (payload.get("links") or {}).get("next"):
        raise ValueError("ambiguous TestFlight build localizations")
    return rows


def publish_testflight_notes(
    key_id: str,
    issuer_id: str,
    key_path: Path,
    repo_root: Path,
    api_base: str,
    wait_seconds: int,
) -> dict:
    product = mobile_metadata("ios", repo_root / "release/products.toml")
    notes = testflight_changelogs(repo_root, product)
    token = make_asc_jwt(key_id, issuer_id, key_path)
    bundle_id = product["application_id"]
    app_id = asc_app_id(api_base, bundle_id, token)
    build_id = wait_for_build(api_base, app_id, product, token, wait_seconds)
    localizations = build_localizations(api_base, build_id, token)
    path = "/v1/betaBuildLocalizations"
    for locale, note in notes.items():
        resource = {"type": "betaBuildLocalizations", "attributes": {"whatsNew": note}}
        existing = localizations.get(locale)
        if existing is None:
            resource["attributes"]["locale"] = locale
            resource["relationships"] = {"build": {"data": {"type": "builds", "id": build_id}}}
            asc_request(api_base, path, token, method="POST", body={"data": resource})
        elif existing["attributes"].get("whatsNew") != note:
            resource["id"] = existing["id"]
            update_path = f"{path}/{quote(existing['id'], safe='')}"
            asc_request(api_base, update_path, token, method="PATCH", body={"data": resource})

    observed = build_localizations(api_base, build_id, token)
    digests = {}
    for locale, expected in notes.items():
        if observed.get(locale, {}).get("attributes", {}).get("whatsNew") != expected:
            raise ValueError(f"TestFlight What to Test read-back differs for {locale}")
        digests[locale] = hashlib.sha256(expected.encode("utf-8")).hexdigest()
    return {
        "status": "verified",
        "bundle_id": bundle_id,
        "version": product["version"],
        "build_number": product["build_number"],
        "app_store_connect_build_id": build_id,
        "notes_sha256": digests,
    }


def main():
    # Preserve backwards-compatible positional invocation:
    #   ios_profiles.py <app.mobileprovision> <share.mobileprovision> <keyboard.mobileprovision> <live-activity.mobileprovision>
    if len(sys.argv) == 5 and not sys.argv[1].startswith("-") and sys.argv[1] not in {"validate", "fetch", "check-build", "decode-key", "testflight-notes"}:
        print(json.dumps(validate_local_files(sys.argv[1:])))
        return

    cli = argparse.ArgumentParser(description=__doc__)
    sub = cli.add_subparsers(dest="command", required=True)

    val = sub.add_parser("validate")
    val.add_argument("profiles", nargs=4)
    val.add_argument("--metadata", type=Path, default=METADATA)

    dec = sub.add_parser("decode-key")
    dec.add_argument("--env", default="ASC_PRIVATE_KEY")
    dec.add_argument("--output", type=Path, required=True)

    for name in ("fetch", "check-build"):
        cmd = sub.add_parser(name)
        cmd.add_argument("--key-id", required=True)
        cmd.add_argument("--issuer-id", required=True)
        cmd.add_argument("--key-path", type=Path, required=True)
        cmd.add_argument("--api-base", default=ASC_API)
        cmd.add_argument("--metadata", type=Path, default=METADATA)

    notes = sub.add_parser("testflight-notes")
    notes.add_argument("--key-id", required=True)
    notes.add_argument("--issuer-id", required=True)
    notes.add_argument("--key-path", type=Path, required=True)
    notes.add_argument("--repo-root", type=Path, default=METADATA.parents[1])
    notes.add_argument("--api-base", default=ASC_API)
    notes.add_argument("--wait-seconds", type=int, default=900)
    notes.add_argument("--receipt", type=Path, required=True)

    args = cli.parse_args()
    if args.command == "validate":
        print(json.dumps(validate_local_files(args.profiles, args.metadata)))
    elif args.command == "decode-key":
        raw = os.environ.get(args.env, "")
        if not raw.strip():
            raise ValueError(f"environment variable {args.env} is empty")
        data = decode_private_key(raw)
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_bytes(data)
        os.chmod(args.output, 0o600)
    elif args.command == "fetch":
        print(json.dumps(fetch_asc_profiles(args.key_id, args.issuer_id, args.key_path, args.api_base, args.metadata)))
    elif args.command == "check-build":
        print(json.dumps(check_asc_build(args.key_id, args.issuer_id, args.key_path, args.api_base, args.metadata)))
    elif args.command == "testflight-notes":
        if not 0 <= args.wait_seconds <= 900:
            cli.error("--wait-seconds must be between 0 and 900")
        receipt = publish_testflight_notes(
            args.key_id, args.issuer_id, args.key_path, args.repo_root, args.api_base, args.wait_seconds
        )
        args.receipt.parent.mkdir(parents=True, exist_ok=True)
        args.receipt.write_text(json.dumps(receipt, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
