#!/usr/bin/env python3
"""Create/update an iOS App Store version, attach a TestFlight build, upload What's New, and submit for review."""

from __future__ import annotations

import argparse
import hashlib
import json
from pathlib import Path
import sys
from urllib.parse import quote, urlencode

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/release"))

import ios_appstore_changelog  # noqa: E402
import ios_profiles  # noqa: E402
from mobile import mobile_metadata  # noqa: E402

EDITABLE_VERSION_STATES = {
    "PREPARE_FOR_SUBMISSION",
    "DEVELOPER_REJECTED",
    "REJECTED",
    "METADATA_REJECTED",
    "INVALID_BINARY",
}
SUBMITTED_VERSION_STATES = {
    "WAITING_FOR_REVIEW",
    "IN_REVIEW",
    "PENDING_DEVELOPER_RELEASE",
    "PENDING_APPLE_RELEASE",
    "PROCESSING_FOR_APP_STORE",
    "PROCESSING_FOR_DISTRIBUTION",
}
LIVE_VERSION_STATES = {
    "READY_FOR_SALE",
    "READY_FOR_DISTRIBUTION",
}
VALID_RELEASE_TYPES = ("MANUAL", "AFTER_APPROVAL")


def find_app_store_versions(base: str, app_id: str, version: str, token: str) -> list[dict]:
    query = urlencode({
        "filter[platform]": "IOS",
        "filter[versionString]": version,
        "limit": 20,
    })
    rows, _ = ios_profiles.asc_get_all(base, f"/v1/apps/{quote(app_id, safe='')}/appStoreVersions?{query}", token)
    return [
        row for row in rows
        if (row.get("attributes") or {}).get("versionString") == version
        and (row.get("attributes") or {}).get("platform") == "IOS"
    ]


def version_attached_build_id(base: str, version_id: str, token: str) -> str:
    payload = ios_profiles.asc_request(
        base, f"/v1/appStoreVersions/{quote(version_id, safe='')}/build", token
    )
    data = payload.get("data")
    if isinstance(data, dict):
        return data.get("id", "")
    return ""


def version_localizations(base: str, version_id: str, token: str) -> dict[str, dict]:
    rows, _ = ios_profiles.asc_get_all(
        base,
        f"/v1/appStoreVersions/{quote(version_id, safe='')}/appStoreVersionLocalizations?limit=200",
        token,
    )
    result: dict[str, dict] = {}
    for row in rows:
        locale = (row.get("attributes") or {}).get("locale", "")
        if locale:
            result[locale] = row
    return result


def submit_version_for_review(base: str, app_id: str, version_id: str, token: str) -> tuple[str, str]:
    """Submit an appStoreVersion via the modern Review Submissions API."""
    query = urlencode({
        "filter[platform]": "IOS",
        "filter[state]": "READY_FOR_REVIEW,WAITING_FOR_REVIEW,IN_REVIEW,UNRESOLVED_ISSUES",
        "limit": 20,
    })
    existing_subs, _ = ios_profiles.asc_get_all(
        base, f"/v1/apps/{quote(app_id, safe='')}/reviewSubmissions?{query}", token
    )

    reusable_sub = None
    for sub in existing_subs:
        sub_state = (sub.get("attributes") or {}).get("state", "")
        if sub_state in {"WAITING_FOR_REVIEW", "IN_REVIEW"}:
            raise ValueError(
                f"another iOS App Store review submission ({sub['id']}) is already {sub_state}"
            )
        if sub_state == "READY_FOR_REVIEW" and reusable_sub is None:
            reusable_sub = sub

    if reusable_sub is not None:
        sub_id = reusable_sub["id"]
    else:
        created = ios_profiles.asc_request(
            base,
            "/v1/reviewSubmissions",
            token,
            method="POST",
            body={
                "data": {
                    "type": "reviewSubmissions",
                    "attributes": {"platform": "IOS"},
                    "relationships": {
                        "app": {"data": {"type": "apps", "id": app_id}},
                    },
                }
            },
        )
        sub_id = created["data"]["id"]

    items, _ = ios_profiles.asc_get_all(
        base, f"/v1/reviewSubmissions/{quote(sub_id, safe='')}/items?limit=200", token
    )
    already_linked = any(
        ((item.get("relationships") or {}).get("appStoreVersion") or {}).get("data", {}).get("id") == version_id
        for item in items
    )
    if not already_linked:
        ios_profiles.asc_request(
            base,
            "/v1/reviewSubmissionItems",
            token,
            method="POST",
            body={
                "data": {
                    "type": "reviewSubmissionItems",
                    "relationships": {
                        "reviewSubmission": {"data": {"type": "reviewSubmissions", "id": sub_id}},
                        "appStoreVersion": {"data": {"type": "appStoreVersions", "id": version_id}},
                    },
                }
            },
        )

    confirmed = ios_profiles.asc_request(
        base,
        f"/v1/reviewSubmissions/{quote(sub_id, safe='')}",
        token,
        method="PATCH",
        body={
            "data": {
                "type": "reviewSubmissions",
                "id": sub_id,
                "attributes": {"submitted": True},
            }
        },
    )
    final_state = (confirmed.get("data") or {}).get("attributes", {}).get("state", "WAITING_FOR_REVIEW")
    return sub_id, final_state


def submit_appstore_release(
    key_id: str,
    issuer_id: str,
    key_path: Path,
    repo_root: Path,
    api_base: str,
    *,
    version_raw: str = "",
    build_number_raw: str = "",
    release_type: str = "MANUAL",
    submit_for_review: bool = False,
    wait_seconds: int = 0,
) -> dict:
    if release_type not in VALID_RELEASE_TYPES:
        raise ValueError(f"release_type must be one of {', '.join(VALID_RELEASE_TYPES)}")

    product = mobile_metadata("ios", repo_root / "release/products.toml")
    version = ios_appstore_changelog.normalize_version(version_raw, repo_root)
    if build_number_raw.strip():
        build_number = int(build_number_raw.strip())
        if build_number <= 0:
            raise ValueError("build_number must be positive")
    else:
        build_number = int(product["build_number"])
    bundle_id = product["application_id"]

    # Validate & extract localized App Store notes BEFORE touching App Store Connect.
    whats_new_by_locale = ios_appstore_changelog.validate_and_extract(repo_root, version)

    token = ios_profiles.make_asc_jwt(key_id, issuer_id, key_path)
    app_id = ios_profiles.asc_app_id(api_base, bundle_id, token)
    target_product = {"version": version, "build_number": build_number, "application_id": bundle_id}
    build_id = ios_profiles.wait_for_build(api_base, app_id, target_product, token, wait_seconds)

    versions = find_app_store_versions(api_base, app_id, version, token)
    if len(versions) > 1:
        raise ValueError(f"ambiguous App Store Connect iOS versions for {version}")

    created_version = False
    if versions:
        ver_obj = versions[0]
        version_id = ver_obj["id"]
        ver_attrs = ver_obj.get("attributes") or {}
        app_store_state = (
            ios_appstore_changelog._resolve_asc_row_state(ver_attrs, version)
            if (ver_attrs.get("appVersionState") or ver_attrs.get("appStoreState"))
            else ""
        )
        if app_store_state in SUBMITTED_VERSION_STATES or app_store_state in LIVE_VERSION_STATES:
            attached = version_attached_build_id(api_base, version_id, token)
            if attached != build_id:
                raise ValueError(
                    f"App Store iOS version {version} is already {app_store_state} with build {attached or 'unknown'} "
                    f"(requested build {build_id})"
                )
            status = "already_live" if app_store_state in LIVE_VERSION_STATES else "already_submitted"
            return {
                "status": status,
                "bundle_id": bundle_id,
                "version": version,
                "build_number": build_number,
                "app_store_connect_build_id": build_id,
                "app_store_version_id": version_id,
                "app_store_state": app_store_state,
                "release_type": ver_attrs.get("releaseType", release_type),
                "created_version": False,
                "submitted_for_review": status == "already_submitted",
            }
        if app_store_state and app_store_state not in EDITABLE_VERSION_STATES:
            raise ValueError(
                f"App Store iOS version {version} is in non-editable state {app_store_state}"
            )
        if ver_attrs.get("releaseType") != release_type:
            ios_profiles.asc_request(
                api_base,
                f"/v1/appStoreVersions/{quote(version_id, safe='')}",
                token,
                method="PATCH",
                body={
                    "data": {
                        "type": "appStoreVersions",
                        "id": version_id,
                        "attributes": {"releaseType": release_type},
                    }
                },
            )
    else:
        created = ios_profiles.asc_request(
            api_base,
            "/v1/appStoreVersions",
            token,
            method="POST",
            body={
                "data": {
                    "type": "appStoreVersions",
                    "attributes": {
                        "platform": "IOS",
                        "versionString": version,
                        "releaseType": release_type,
                    },
                    "relationships": {
                        "app": {"data": {"type": "apps", "id": app_id}},
                    },
                }
            },
        )
        ver_obj = created["data"]
        version_id = ver_obj["id"]
        created_attrs = ver_obj.get("attributes") or {}
        app_store_state = (
            created_attrs.get("appVersionState")
            or created_attrs.get("appStoreState")
            or "PREPARE_FOR_SUBMISSION"
        )
        created_version = True

    # Attach build if not already linked, then read back to verify.
    current_build = version_attached_build_id(api_base, version_id, token)
    if current_build != build_id:
        ios_profiles.asc_request(
            api_base,
            f"/v1/appStoreVersions/{quote(version_id, safe='')}/relationships/build",
            token,
            method="PATCH",
            body={"data": {"type": "builds", "id": build_id}},
        )
    observed_build = version_attached_build_id(api_base, version_id, token)
    if observed_build != build_id:
        raise ValueError(
            f"App Store version {version} build read-back mismatch: expected {build_id}, got {observed_build}"
        )

    # Update localized What's New text and verify read-back.
    existing_locs = version_localizations(api_base, version_id, token)
    for locale, expected_text in whats_new_by_locale.items():
        existing = existing_locs.get(locale)
        if existing is None:
            ios_profiles.asc_request(
                api_base,
                "/v1/appStoreVersionLocalizations",
                token,
                method="POST",
                body={
                    "data": {
                        "type": "appStoreVersionLocalizations",
                        "attributes": {"locale": locale, "whatsNew": expected_text},
                        "relationships": {
                            "appStoreVersion": {
                                "data": {"type": "appStoreVersions", "id": version_id}
                            }
                        },
                    }
                },
            )
        elif (existing.get("attributes") or {}).get("whatsNew") != expected_text:
            ios_profiles.asc_request(
                api_base,
                f"/v1/appStoreVersionLocalizations/{quote(existing['id'], safe='')}",
                token,
                method="PATCH",
                body={
                    "data": {
                        "type": "appStoreVersionLocalizations",
                        "id": existing["id"],
                        "attributes": {"whatsNew": expected_text},
                    }
                },
            )

    observed_locs = version_localizations(api_base, version_id, token)
    notes_sha256: dict[str, str] = {}
    for locale, expected_text in whats_new_by_locale.items():
        actual = (observed_locs.get(locale) or {}).get("attributes", {}).get("whatsNew")
        if actual != expected_text:
            raise ValueError(f"App Store What's New read-back differs for {locale}")
        notes_sha256[locale] = hashlib.sha256(expected_text.encode("utf-8")).hexdigest()

    review_submission_id = ""
    review_submission_state = ""
    if submit_for_review:
        review_submission_id, review_submission_state = submit_version_for_review(
            api_base, app_id, version_id, token
        )
        status = "submitted"
    else:
        status = "staged"

    receipt = {
        "status": status,
        "bundle_id": bundle_id,
        "version": version,
        "build_number": build_number,
        "app_store_connect_build_id": build_id,
        "app_store_version_id": version_id,
        "app_store_state": app_store_state,
        "release_type": release_type,
        "created_version": created_version,
        "notes_sha256": notes_sha256,
        "submitted_for_review": submit_for_review,
    }
    if review_submission_id:
        receipt["review_submission_id"] = review_submission_id
        receipt["review_submission_state"] = review_submission_state
    return receipt


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--key-id", required=True)
    parser.add_argument("--issuer-id", required=True)
    parser.add_argument("--key-path", type=Path, required=True)
    parser.add_argument("--repo-root", type=Path, default=ROOT)
    parser.add_argument("--api-base", default=ios_profiles.ASC_API)
    parser.add_argument("--version", default="")
    parser.add_argument("--build-number", default="")
    parser.add_argument("--release-type", choices=VALID_RELEASE_TYPES, default="MANUAL")
    parser.add_argument("--submit", action="store_true", help="Submit the App Store version for review")
    parser.add_argument("--wait-seconds", type=int, default=0)
    parser.add_argument("--receipt", type=Path, required=True)
    args = parser.parse_args()

    if not 0 <= args.wait_seconds <= 900:
        parser.error("--wait-seconds must be between 0 and 900")

    receipt = submit_appstore_release(
        args.key_id,
        args.issuer_id,
        args.key_path,
        args.repo_root,
        args.api_base,
        version_raw=args.version,
        build_number_raw=args.build_number,
        release_type=args.release_type,
        submit_for_review=args.submit,
        wait_seconds=args.wait_seconds,
    )
    args.receipt.parent.mkdir(parents=True, exist_ok=True)
    args.receipt.write_text(json.dumps(receipt, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(receipt, indent=2))


if __name__ == "__main__":
    main()
