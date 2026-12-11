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
from urllib.parse import quote, urlencode, urlparse
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener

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


class _NoRedirectHandler(HTTPRedirectHandler):
    """Never follow HTTP redirects on Bearer-authenticated or fixture ASC requests."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def _validate_asc_request_url(url: str, *, fixture: bool | None = None) -> None:
    parsed = urlparse(url)
    if (
        parsed.username is not None
        or parsed.password is not None
        or parsed.fragment
        or not parsed.hostname
    ):
        raise ValueError("unsafe App Store Connect service URL")
    if fixture is True:
        if parsed.scheme != "http" or parsed.hostname != "127.0.0.1":
            raise ValueError("ASC fixture requires loopback http://127.0.0.1 URL")
    elif fixture is False:
        if parsed.scheme != "https":
            raise ValueError("App Store Connect service must use HTTPS")
    elif parsed.scheme != "https" and not (
        parsed.scheme == "http" and parsed.hostname == "127.0.0.1"
    ):
        raise ValueError("App Store Connect service must use HTTPS")


def asc_request(
    base: str,
    path: str,
    token: str,
    *,
    method="GET",
    body=None,
    fixture: bool | None = None,
) -> dict:
    url = base.rstrip("/") + path
    _validate_asc_request_url(url, fixture=fixture)
    req = Request(
        url,
        data=json.dumps(body).encode("utf-8") if body is not None else None,
        headers={
            "Authorization": f"Bearer {token}",
            "Accept": "application/json",
            "Content-Type": "application/json",
            "User-Agent": "UniClipboard-Release",
        },
        method=method,
    )
    handlers = [ProxyHandler({}), _NoRedirectHandler] if fixture is True else [_NoRedirectHandler]
    with build_opener(*handlers).open(req, timeout=60) as response:
        data = response.read((8 << 20) + 1)
    if len(data) > 8 << 20:
        raise ValueError("App Store Connect response exceeds size limit")
    if not data.strip():
        return {}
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


def asc_app_id(base: str, bundle_id: str, token: str, *, fixture: bool | None = None) -> str:
    query = urlencode({"filter[bundleId]": bundle_id, "limit": 10})
    apps = asc_request(base, f"/v1/apps?{query}", token, fixture=fixture)["data"]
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


ACTIVE_BETA_REVIEW_STATES = ("WAITING_FOR_REVIEW", "IN_REVIEW")
APPROVED_EXTERNAL_BUILD_STATES = ("BETA_APPROVED", "IN_BETA_TESTING", "READY_FOR_BETA_TESTING")
IN_REVIEW_EXTERNAL_BUILD_STATES = ("WAITING_FOR_BETA_REVIEW", "IN_BETA_REVIEW")


def parse_beta_group_names(raw: str) -> list[str]:
    names = []
    seen = set()
    for part in raw.split(","):
        name = part.strip()
        if name and name not in seen:
            names.append(name)
            seen.add(name)
    return names


def asc_get_all(
    base: str,
    path: str,
    token: str,
    *,
    max_pages: int = 10,
    fixture: bool | None = None,
) -> tuple[list[dict], list[dict]]:
    data: list[dict] = []
    included: list[dict] = []
    next_path: str | None = path
    base_parsed = urlparse(base.rstrip("/"))
    for _ in range(max_pages):
        payload = asc_request(base, next_path, token, fixture=fixture)
        page_data = payload.get("data")
        if not isinstance(page_data, list):
            raise ValueError(f"malformed App Store Connect response for {path}: missing data list")
        data.extend(page_data)
        included.extend(payload.get("included", []))
        next_url = (payload.get("links") or {}).get("next")
        if not next_url:
            paging = ((payload.get("meta") or {}).get("paging") or {})
            total = paging.get("total")
            if isinstance(total, int) and len(data) < total:
                raise ValueError(
                    f"incomplete App Store Connect pagination for {path}: received {len(data)} of {total}"
                )
            return data, included
        if not isinstance(next_url, str) or any(ord(ch) <= 0x20 or ord(ch) == 0x7F for ch in next_url):
            raise ValueError(f"unexpected App Store Connect pagination URL: {next_url!r}")
        if next_url.startswith("/") and not next_url.startswith("//") and not next_url.startswith("/\\"):
            resolved = urlparse(base.rstrip("/") + next_url)
            if (
                resolved.scheme != base_parsed.scheme
                or resolved.netloc != base_parsed.netloc
                or resolved.username is not None
                or resolved.password is not None
                or resolved.fragment
            ):
                raise ValueError(f"unexpected App Store Connect pagination URL: {next_url}")
            next_path = next_url
        else:
            next_parsed = urlparse(next_url)
            if (
                next_parsed.scheme != base_parsed.scheme
                or next_parsed.netloc != base_parsed.netloc
                or next_parsed.username is not None
                or next_parsed.password is not None
                or next_parsed.fragment
            ):
                raise ValueError(f"unexpected App Store Connect pagination URL: {next_url}")
            next_path = (next_parsed.path or "/") + (f"?{next_parsed.query}" if next_parsed.query else "")
    raise ValueError(f"App Store Connect pagination exceeded {max_pages} pages for {path}")


def app_beta_groups(base: str, app_id: str, token: str) -> list[dict]:
    query = urlencode({"filter[app]": app_id, "limit": 200})
    rows, _ = asc_get_all(base, f"/v1/betaGroups?{query}", token)
    return rows


def build_beta_group_ids(base: str, build_id: str, token: str) -> set[str]:
    query = urlencode({"filter[builds]": build_id, "limit": 200})
    rows, _ = asc_get_all(base, f"/v1/betaGroups?{query}", token)
    return {row["id"] for row in rows}


def build_external_state(base: str, build_id: str, token: str) -> str:
    payload = asc_request(base, f"/v1/builds/{quote(build_id, safe='')}/buildBetaDetail", token)
    return (payload.get("data") or {}).get("attributes", {}).get("externalBuildState", "")


def ios_builds_with_review_states(
    base: str,
    app_id: str,
    states: tuple[str, ...],
    token: str,
    *,
    version: str | None = None,
) -> list[dict]:
    params = {
        "filter[app]": app_id,
        "filter[betaAppReviewSubmission.betaReviewState]": ",".join(states),
        "include": "preReleaseVersion,betaAppReviewSubmission",
        "limit": 200,
    }
    if version is not None:
        params["filter[preReleaseVersion.version]"] = version
    rows, included = asc_get_all(base, f"/v1/builds?{urlencode(params)}", token)
    trains = {
        row["id"]: row.get("attributes") or {}
        for row in included
        if row.get("type") == "preReleaseVersions"
    }
    submissions = {
        row["id"]: (row.get("attributes") or {}).get("betaReviewState", "")
        for row in included
        if row.get("type") == "betaAppReviewSubmissions"
    }
    matches = []
    for row in rows:
        rels = row.get("relationships") or {}
        train_id = ((rels.get("preReleaseVersion") or {}).get("data") or {}).get("id", "")
        train_attrs = trains.get(train_id)
        if not train_attrs or train_attrs.get("platform") != "IOS":
            continue
        train_version = train_attrs.get("version", "")
        if version is not None and train_version != version:
            continue
        sub_id = ((rels.get("betaAppReviewSubmission") or {}).get("data") or {}).get("id", "")
        matches.append({
            "id": row["id"],
            "version": train_version,
            "build_number": (row.get("attributes") or {}).get("version", ""),
            "review_state": submissions.get(sub_id, ""),
        })
    return matches


def attach_beta_groups(base: str, build_id: str, group_ids: list[str], token: str) -> None:
    if not group_ids:
        return
    asc_request(
        base,
        f"/v1/builds/{quote(build_id, safe='')}/relationships/betaGroups",
        token,
        method="POST",
        body={"data": [{"type": "betaGroups", "id": gid} for gid in group_ids]},
    )


def submit_beta_app_review(base: str, build_id: str, token: str) -> dict:
    return asc_request(
        base,
        "/v1/betaAppReviewSubmissions",
        token,
        method="POST",
        body={
            "data": {
                "type": "betaAppReviewSubmissions",
                "relationships": {
                    "build": {"data": {"type": "builds", "id": build_id}},
                },
            }
        },
    )


def distribute_testflight_build(
    key_id: str,
    issuer_id: str,
    key_path: Path,
    repo_root: Path,
    api_base: str,
    wait_seconds: int,
    beta_groups_raw: str,
    *,
    build_id: str = "",
) -> dict:
    product = mobile_metadata("ios", repo_root / "release/products.toml")
    version, build_number = product["version"], product["build_number"]
    bundle_id = product["application_id"]
    requested_names = parse_beta_group_names(beta_groups_raw)
    if not requested_names:
        return {
            "status": "skipped",
            "reason": "no_beta_groups_configured",
            "bundle_id": bundle_id,
            "version": version,
            "build_number": build_number,
        }

    token = make_asc_jwt(key_id, issuer_id, key_path)
    app_id = asc_app_id(api_base, bundle_id, token)
    resolved_build_id = build_id.strip() or wait_for_build(api_base, app_id, product, token, wait_seconds)

    all_groups = app_beta_groups(api_base, app_id, token)
    groups_by_name: dict[str, list[dict]] = {}
    for group in all_groups:
        name = (group.get("attributes") or {}).get("name", "")
        groups_by_name.setdefault(name, []).append(group)

    resolved_groups: list[dict] = []
    missing_names: list[str] = []
    for name in requested_names:
        matches = groups_by_name.get(name, [])
        if not matches:
            missing_names.append(name)
            continue
        if len(matches) > 1:
            raise ValueError(f"ambiguous TestFlight beta group name {name!r} in App Store Connect")
        resolved_groups.append(matches[0])
    if missing_names:
        available = sorted(k for k in groups_by_name if k)
        raise ValueError(
            f"TestFlight beta group(s) not found in App Store Connect: {', '.join(missing_names)} "
            f"(available: {', '.join(available) or 'none'})"
        )

    internal_groups = [g for g in resolved_groups if (g.get("attributes") or {}).get("isInternalGroup")]
    external_groups = [g for g in resolved_groups if not (g.get("attributes") or {}).get("isInternalGroup")]

    existing_group_ids = build_beta_group_ids(api_base, resolved_build_id, token)
    external_state = build_external_state(api_base, resolved_build_id, token)

    attached_now: list[str] = []
    missing_internal = [g["id"] for g in internal_groups if g["id"] not in existing_group_ids]
    if missing_internal:
        try:
            attach_beta_groups(api_base, resolved_build_id, missing_internal, token)
        except HTTPError as error:
            if error.code != 422:
                raise
            existing_group_ids = build_beta_group_ids(api_base, resolved_build_id, token)
            if not existing_group_ids.issuperset(missing_internal):
                raise
        else:
            attached_now.extend(missing_internal)
            existing_group_ids.update(missing_internal)

    review_status = "not_needed_internal_only"
    overall_status = "distributed"
    blocking_review_build = None
    submission_id = ""
    submission_state = ""

    if external_groups:
        active_reviews = ios_builds_with_review_states(
            api_base, app_id, ACTIVE_BETA_REVIEW_STATES, token
        )
        current_active = next((b for b in active_reviews if b["id"] == resolved_build_id), None)
        other_active = next((b for b in active_reviews if b["id"] != resolved_build_id), None)

        missing_external = [g["id"] for g in external_groups if g["id"] not in existing_group_ids]

        if external_state in APPROVED_EXTERNAL_BUILD_STATES:
            if missing_external:
                attach_beta_groups(api_base, resolved_build_id, missing_external, token)
                attached_now.extend(missing_external)
            review_status = "not_needed_build_approved"
            overall_status = "distributed"
        elif current_active is not None or external_state in IN_REVIEW_EXTERNAL_BUILD_STATES:
            if missing_external:
                attach_beta_groups(api_base, resolved_build_id, missing_external, token)
                attached_now.extend(missing_external)
            review_status = "already_in_review"
            overall_status = "waiting_for_review"
            submission_state = (current_active or {}).get("review_state", external_state)
        elif other_active is not None:
            # App Store Connect allows only one build in Beta App Review at a time.
            # Defer external group submission cleanly rather than failing the release.
            review_status = "blocked_by_active_review"
            overall_status = "deferred_active_review"
            blocking_review_build = other_active
        else:
            if missing_external:
                attach_beta_groups(api_base, resolved_build_id, missing_external, token)
                attached_now.extend(missing_external)
            try:
                submission = submit_beta_app_review(api_base, resolved_build_id, token)
            except HTTPError as error:
                if error.code != 409:
                    raise
                # Handle race condition where another build entered review just before POST.
                rechecked = ios_builds_with_review_states(
                    api_base, app_id, ACTIVE_BETA_REVIEW_STATES, token
                )
                raced_other = next((b for b in rechecked if b["id"] != resolved_build_id), None)
                if raced_other is None:
                    raise
                review_status = "blocked_by_active_review"
                overall_status = "deferred_active_review"
                blocking_review_build = raced_other
            else:
                sub_data = submission.get("data") or {}
                submission_id = sub_data.get("id", "")
                submission_state = (sub_data.get("attributes") or {}).get("betaReviewState", "")
                review_status = "submitted"
                overall_status = "waiting_for_review"

    observed_group_ids = build_beta_group_ids(api_base, resolved_build_id, token)
    expected_attached = [g["id"] for g in internal_groups]
    if overall_status != "deferred_active_review":
        expected_attached.extend(g["id"] for g in external_groups)
    missing_after_write = [gid for gid in expected_attached if gid not in observed_group_ids]
    if missing_after_write:
        raise ValueError(
            f"TestFlight beta group read-back missing group ID(s): {', '.join(missing_after_write)}"
        )

    receipt = {
        "status": overall_status,
        "review_status": review_status,
        "bundle_id": bundle_id,
        "version": version,
        "build_number": build_number,
        "app_store_connect_build_id": resolved_build_id,
        "external_build_state": external_state,
        "requested_beta_groups": [
            {
                "id": g["id"],
                "name": (g.get("attributes") or {}).get("name", ""),
                "is_internal": bool((g.get("attributes") or {}).get("isInternalGroup")),
            }
            for g in resolved_groups
        ],
        "attached_beta_group_ids": sorted(observed_group_ids & {g["id"] for g in resolved_groups}),
        "newly_attached_beta_group_ids": sorted(attached_now),
    }
    if submission_id:
        receipt["beta_app_review_submission_id"] = submission_id
    if submission_state:
        receipt["beta_review_state"] = submission_state
    if blocking_review_build is not None:
        receipt["blocking_review_build"] = blocking_review_build
    return receipt


def main():
    # Preserve backwards-compatible positional invocation:
    #   ios_profiles.py <app.mobileprovision> <share.mobileprovision> <keyboard.mobileprovision> <live-activity.mobileprovision>
    if len(sys.argv) == 5 and not sys.argv[1].startswith("-") and sys.argv[1] not in {"validate", "fetch", "check-build", "decode-key", "testflight-notes", "testflight-distribute"}:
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

    dist = sub.add_parser("testflight-distribute")
    dist.add_argument("--key-id", required=True)
    dist.add_argument("--issuer-id", required=True)
    dist.add_argument("--key-path", type=Path, required=True)
    dist.add_argument("--repo-root", type=Path, default=METADATA.parents[1])
    dist.add_argument("--api-base", default=ASC_API)
    dist.add_argument("--wait-seconds", type=int, default=900)
    dist.add_argument("--beta-groups", default="")
    dist.add_argument("--build-id", default="")
    dist.add_argument("--receipt", type=Path, required=True)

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
    elif args.command == "testflight-distribute":
        if not 0 <= args.wait_seconds <= 900:
            cli.error("--wait-seconds must be between 0 and 900")
        receipt = distribute_testflight_build(
            args.key_id,
            args.issuer_id,
            args.key_path,
            args.repo_root,
            args.api_base,
            args.wait_seconds,
            args.beta_groups,
            build_id=args.build_id,
        )
        args.receipt.parent.mkdir(parents=True, exist_ok=True)
        args.receipt.write_text(json.dumps(receipt, indent=2) + "\n", encoding="utf-8")
        print(json.dumps(receipt))


if __name__ == "__main__":
    main()
