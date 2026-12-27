#!/usr/bin/env python3
"""Register the iOS TestFlight candidate with FlareRelease and publish its GitHub Release."""

import argparse
from datetime import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
import tomllib
from typing import Any
from urllib.error import HTTPError, URLError
from urllib.parse import quote, urlencode, urlparse

sys.dont_write_bytecode = True

import desktop_release as desktop  # noqa: E402
import github_desktop  # noqa: E402
import ios_appstore_changelog  # noqa: E402
import ios_profiles  # noqa: E402
import mobile  # noqa: E402
import prepare_release  # noqa: E402
import release  # noqa: E402


IPA_NAME = "UniClipboard.ipa"
REPO_PATH = f"/repos/{github_desktop.REPO}"
DEFAULT_ADMIN_URL = "https://release-admin.uniclipboard.app"
DEFAULT_PUBLIC_URL = "https://release.uniclipboard.app"
BUILD_NUMBER_RE = re.compile(r"^[1-9][0-9]{0,8}\Z")
TESTFLIGHT_NOT_VISIBLE_RE = re.compile(
    r"expected\s+exactly\s+one\s+testflight\s+build\b.*\bfound\s+0\b",
    re.IGNORECASE | re.DOTALL,
)
PERMANENT_REGISTRATION_ERROR_MARKERS = (
    "testflight integration is not configured",
)
DEFAULT_MAX_ATTEMPTS = 12
DEFAULT_MAX_WAIT_SECONDS = 360.0
DEFAULT_INITIAL_DELAY_SECONDS = 5.0
DEFAULT_MAX_DELAY_SECONDS = 30.0
DEFAULT_CONTRACT_ATTEMPTS = 3


class RegistrationError(Exception):
    """Error raised during FlareRelease iOS registration."""

    def __init__(self, message, *, permanent=False, attempts=1, status_code=None):
        super().__init__(message)
        self.permanent = permanent
        self.attempts = attempts
        self.status_code = status_code


def load_candidate(candidate_path, source_root):
    candidate = release.read_json(candidate_path)
    source_sha = prepare_release.run_git(["rev-parse", "HEAD"], cwd=source_root)
    if (
        candidate.get("schema") != 1
        or candidate.get("product") != "ios"
        or candidate.get("platform") != "ios"
        or candidate.get("format") != "ipa"
        or candidate.get("architecture") != "arm64"
        or candidate.get("source_clean") is not True
        or candidate.get("source_sha") != source_sha
    ):
        raise ValueError("invalid iOS candidate identity or source checkout")
    metadata = Path("release/products.toml")
    metadata_path = source_root / metadata
    committed = github_desktop.read_source_file(source_root, source_sha, metadata.as_posix(), use_git=True)
    if committed != metadata_path.read_text(encoding="utf-8"):
        raise ValueError("iOS release metadata differs from the source commit")
    product = mobile.mobile_metadata("ios", metadata_path)
    for key in ("version", "build_number", "application_id"):
        if candidate.get(key) != product[key]:
            raise ValueError(f"iOS candidate {key} differs from release metadata")
    artifact = candidate["artifact"]
    if artifact.get("name") != IPA_NAME:
        raise ValueError("unexpected iOS IPA filename")
    ipa = release.checked_file(candidate_path.parent, IPA_NAME, artifact["sha256"])
    if ipa.stat().st_size != artifact.get("bytes"):
        raise ValueError("iOS IPA size mismatch")
    return candidate, ipa


def resolve_changelog(candidate, source_root):
    source_sha = candidate["source_sha"]
    version, build = candidate["version"], candidate["build_number"]
    if not github_desktop.has_git_commit(source_root, source_sha):
        raise ValueError(f"iOS candidate source commit {source_sha} is not available in {source_root}")
    paths = prepare_release.changelog_paths("ios", version, build)
    notes = {}
    for language, path in zip(("en", "zh"), paths, strict=True):
        content = github_desktop.read_source_file(source_root, source_sha, path.as_posix(), use_git=True)
        if content is None:
            raise ValueError(f"missing iOS changelog {path} at source commit {source_sha}")
        body = prepare_release.changelog_body(content, path, version, build, "ios")
        prepare_release.validate_note_size("ios", body, path)
        notes[language] = body
    return notes


def flarerelease_notes(changelog):
    return {
        language: prepare_release.strip_changelog_heading_markers(body)
        for language, body in changelog.items()
    }


def release_body(candidate, source_root, channel="alpha", after_version_build=None):
    source_sha = candidate["source_sha"]
    version, build = candidate["version"], candidate["build_number"]
    notes = resolve_changelog(candidate, source_root)
    version_notes = (
        github_desktop.version_changelog(
            candidate, source_root, "ios", after_version_build=after_version_build
        )
        if channel == "stable" else None
    )
    displayed = version_notes or notes
    if version_notes:
        if after_version_build is not None and "versioned_paths" in version_notes:
            links = [
                f"[{language} v{item_ver} build {build_number}]({github_desktop.WEB}/blob/{source_sha}/{path})"
                for language, key in (("English", "en"), ("中文", "zh"))
                for item_ver, build_number, path in version_notes["versioned_paths"][key]
            ]
        else:
            links = [
                f"[{language} build {build_number}]({github_desktop.WEB}/blob/{source_sha}/{path})"
                for language, key in (("English", "en"), ("中文", "zh"))
                for build_number, path in version_notes["paths"][key]
            ]
    else:
        paths = prepare_release.changelog_paths("ios", version, build)
        links = [
            f"[{language}]({github_desktop.WEB}/blob/{source_sha}/{path.as_posix()})"
            for language, path in zip(("English", "中文"), paths, strict=True)
        ]
    heading = "" if version_notes else f"## {version} — iOS build {build}\n\n"
    return (
        f"{heading}{displayed['en']}\n\n"
        "<details>\n<summary>中文变更日志</summary>\n\n"
        f"{displayed['zh']}\n\n</details>\n\n"
        f"Changelog files · {' · '.join(links)}\n\n"
        f"Source commit [`{source_sha}`]({github_desktop.WEB}/commit/{source_sha})\n\n"
        f"`{IPA_NAME}` is signed for App Store Connect distribution.\n\n"
        f"IPA SHA-256 `{candidate['artifact']['sha256']}`"
    )


def resolve_registration_source(candidate, source=""):
    value = (source or "").strip()
    if value:
        return value
    run_id = os.environ.get("GITHUB_RUN_ID", "").strip()
    if run_id:
        repo = os.environ.get("GITHUB_REPOSITORY", "").strip() or github_desktop.REPO
        return f"github-actions:{repo}:{run_id}"
    return candidate["source_sha"]


def registration_body(candidate, notes, published_at, channel, source):
    if candidate.get("product") != "ios":
        raise ValueError("iOS FlareRelease registration requires an iOS candidate")
    version = candidate.get("version", "")
    if not isinstance(version, str) or not release.SEMVER.fullmatch(version):
        raise ValueError(f"invalid iOS version {version!r}; expected channel-free major.minor.patch")
    build = candidate.get("build_number")
    if type(build) is not int or not 1 <= build <= 999999999:
        raise ValueError(f"invalid iOS build number {build!r}")
    build_number = str(build)
    if not BUILD_NUMBER_RE.fullmatch(build_number):
        raise ValueError(f"invalid canonical iOS buildNumber {build_number!r}")
    if channel not in ("alpha", "stable"):
        raise ValueError(f"unsupported iOS release channel {channel!r}")
    if not isinstance(published_at, str) or not published_at.strip():
        raise ValueError("candidate publication timestamp is missing")
    parsed_date = datetime.fromisoformat(published_at.replace("Z", "+00:00"))
    if parsed_date.tzinfo is None:
        raise ValueError("published-at must include a timezone offset")
    resolved_source = (source or "").strip()
    if not resolved_source:
        raise ValueError("FlareRelease registration source must be non-empty")
    if (
        not isinstance(notes, dict)
        or set(notes) != {"en", "zh"}
        or not all(isinstance(value, str) and value.strip() for value in notes.values())
    ):
        raise ValueError("FlareRelease iOS notes must contain non-empty en and zh strings")
    return {
        "product": "ios",
        "version": version,
        "buildNumber": build_number,
        "tagName": f"ios/v{version}-build.{build_number}",
        "prerelease": channel == "alpha",
        "publishedAt": published_at,
        "source": resolved_source,
        "notes": {"en": notes["en"], "zh": notes["zh"]},
    }


def _redact_secrets(text):
    output = str(text)
    for env in (
        "CF_ACCESS_CLIENT_ID",
        "CF_ACCESS_CLIENT_SECRET",
        "ASC_PRIVATE_KEY",
        "ASC_KEY_ID",
        "ASC_ISSUER_ID",
        "GH_TOKEN",
        "GH_ENTERPRISE_TOKEN",
    ):
        secret = os.environ.get(env)
        if secret:
            output = output.replace(secret, "***")
    output = re.sub(r"Bearer\s+[A-Za-z0-9._-]+", "Bearer ***", output)
    return output


def _extract_error_detail(body):
    if not body:
        return ""
    try:
        parsed = json.loads(body)
    except ValueError:
        return body
    if isinstance(parsed, dict):
        parts = []
        for key in ("error", "message", "detail"):
            value = parsed.get(key)
            if isinstance(value, str) and value.strip():
                parts.append(value.strip())
            elif isinstance(value, dict):
                nested = value.get("message")
                if isinstance(nested, str) and nested.strip():
                    parts.append(nested.strip())
        details = parsed.get("details")
        if details:
            parts.append(json.dumps(details, ensure_ascii=False, sort_keys=True))
        if parts:
            return "; ".join(parts)
    return body


def _read_http_error_detail(error, limit=65536):
    try:
        raw = error.read(limit)
    except OSError:
        raw = b""
    finally:
        try:
            error.close()
        except OSError:
            pass
    if not raw:
        return ""
    body = raw.decode("utf-8", errors="replace").strip()
    return _redact_secrets(_extract_error_detail(body))


def _parse_retry_after(headers):
    if not headers:
        return None
    raw = headers.get("Retry-After")
    if not raw:
        return None
    try:
        seconds = float(str(raw).strip())
    except ValueError:
        return None
    return seconds if seconds >= 0 else None


def is_retryable_registration_http_error(status_code, detail):
    lowered = (detail or "").lower()
    if status_code in (401, 403):
        return False
    if any(marker in lowered for marker in PERMANENT_REGISTRATION_ERROR_MARKERS):
        return False
    if status_code == 429 or 500 <= status_code <= 599:
        return True
    if status_code in (400, 404, 409, 422) and TESTFLIGHT_NOT_VISIBLE_RE.search(detail or ""):
        return True
    return False


def _compute_retry_delay(attempt, initial_delay, max_delay, remaining, retry_after=None):
    backoff = min(max_delay, initial_delay * (2 ** (attempt - 1)))
    delay = min(max_delay, max(backoff, retry_after)) if retry_after is not None else backoff
    return max(0.0, min(delay, remaining))


def check_ios_contract(
    admin,
    public,
    *,
    max_attempts=DEFAULT_CONTRACT_ATTEMPTS,
    initial_delay_seconds=1.0,
    max_delay_seconds=5.0,
    request_fn=None,
    sleep_fn=time.sleep,
    fixture=False,
):
    call = request_fn or (
        lambda base, path, body=None, access=False: desktop.request(
            base, path, body=body, access=access, fixture=fixture
        )
    )
    for label, base, path, access in (
        ("admin", admin, "/api/contract", True),
        ("public", public, "/contract", False),
    ):
        last_error = None
        for attempt in range(1, max_attempts + 1):
            try:
                contract = call(base, path, access=access)
                break
            except HTTPError as error:
                detail = _read_http_error_detail(error)
                summary = f"HTTP {error.code}: {detail}" if detail else f"HTTP {error.code}"
                retryable = error.code == 429 or 500 <= error.code <= 599
                if not retryable or attempt >= max_attempts:
                    raise RegistrationError(
                        f"FlareRelease {label} contract check failed ({summary})",
                        permanent=not retryable,
                        attempts=attempt,
                        status_code=error.code,
                    ) from error
                last_error = summary
                retry_after = _parse_retry_after(error.headers)
                delay = _compute_retry_delay(
                    attempt, initial_delay_seconds, max_delay_seconds, max_delay_seconds, retry_after
                )
                print(
                    f"FlareRelease {label} contract check attempt {attempt}/{max_attempts} failed ({summary}); retrying in {delay:.1f}s",
                    file=sys.stderr,
                    flush=True,
                )
                sleep_fn(delay)
            except (URLError, TimeoutError, OSError) as error:
                summary = _redact_secrets(error)
                if attempt >= max_attempts:
                    raise RegistrationError(
                        f"FlareRelease {label} contract check failed ({summary})",
                        permanent=False,
                        attempts=attempt,
                    ) from error
                last_error = summary
                delay = _compute_retry_delay(
                    attempt, initial_delay_seconds, max_delay_seconds, max_delay_seconds
                )
                print(
                    f"FlareRelease {label} contract check attempt {attempt}/{max_attempts} failed ({summary}); retrying in {delay:.1f}s",
                    file=sys.stderr,
                    flush=True,
                )
                sleep_fn(delay)
        else:
            raise RegistrationError(
                f"FlareRelease {label} contract check failed ({last_error})",
                permanent=False,
                attempts=max_attempts,
            )
        if (
            not isinstance(contract, dict)
            or contract.get("buildIdentity") != "product-version-build-v1"
            or "ios" not in contract.get("products", [])
            or not {"alpha", "stable"} <= set(contract.get("channels", []))
        ):
            raise ValueError(f"FlareRelease {label} does not implement numbered iOS channels")


def submit_registration(
    admin,
    payload,
    *,
    max_attempts=DEFAULT_MAX_ATTEMPTS,
    max_wait_seconds=DEFAULT_MAX_WAIT_SECONDS,
    initial_delay_seconds=DEFAULT_INITIAL_DELAY_SECONDS,
    max_delay_seconds=DEFAULT_MAX_DELAY_SECONDS,
    request_fn=None,
    sleep_fn=time.sleep,
    monotonic_fn=time.monotonic,
    fixture=False,
):
    call = request_fn or (
        lambda base, path, body=None, access=False: desktop.request(
            base, path, body=body, access=access, fixture=fixture
        )
    )
    deadline = monotonic_fn() + max_wait_seconds
    for attempt in range(1, max_attempts + 1):
        try:
            response = call(admin, "/api/releases/register", payload, access=True)
        except HTTPError as error:
            detail = _read_http_error_detail(error)
            summary = f"HTTP {error.code}: {detail}" if detail else f"HTTP {error.code}"
            retryable = is_retryable_registration_http_error(error.code, detail)
            if not retryable:
                raise RegistrationError(
                    f"FlareRelease iOS registration failed permanently ({summary})",
                    permanent=True,
                    attempts=attempt,
                    status_code=error.code,
                ) from error
            remaining = deadline - monotonic_fn()
            if attempt >= max_attempts or remaining <= 0:
                raise RegistrationError(
                    f"FlareRelease iOS registration exhausted retries after {attempt} attempt(s) ({summary})",
                    permanent=False,
                    attempts=attempt,
                    status_code=error.code,
                ) from error
            retry_after = _parse_retry_after(error.headers)
            delay = _compute_retry_delay(
                attempt, initial_delay_seconds, max_delay_seconds, remaining, retry_after
            )
            print(
                f"FlareRelease iOS registration attempt {attempt}/{max_attempts} failed transiently ({summary}); retrying in {delay:.1f}s",
                file=sys.stderr,
                flush=True,
            )
            sleep_fn(delay)
            continue
        except (URLError, TimeoutError, OSError) as error:
            summary = _redact_secrets(error)
            remaining = deadline - monotonic_fn()
            if attempt >= max_attempts or remaining <= 0:
                raise RegistrationError(
                    f"FlareRelease iOS registration exhausted retries after {attempt} attempt(s) ({summary})",
                    permanent=False,
                    attempts=attempt,
                ) from error
            delay = _compute_retry_delay(attempt, initial_delay_seconds, max_delay_seconds, remaining)
            print(
                f"FlareRelease iOS registration attempt {attempt}/{max_attempts} failed transiently ({summary}); retrying in {delay:.1f}s",
                file=sys.stderr,
                flush=True,
            )
            sleep_fn(delay)
            continue

        data = response.get("data") if isinstance(response, dict) else None
        if not isinstance(data, dict) or not isinstance(data.get("id"), str) or not data["id"].strip():
            raise ValueError("FlareRelease registration response is missing release id")
        if data.get("status") != "ready":
            raise ValueError(f"FlareRelease registration did not reach ready: {data.get('status')!r}")
        return data, attempt

    raise RegistrationError(
        f"FlareRelease iOS registration exhausted retries after {max_attempts} attempt(s)",
        permanent=False,
        attempts=max_attempts,
    )


def register_flarerelease(args):
    candidate, _ = load_candidate(args.candidate, args.source_root)
    admin = ios_appstore_changelog.safe_service_base(args.admin or DEFAULT_ADMIN_URL, args.fixture)
    public = ios_appstore_changelog.safe_service_base(args.public or DEFAULT_PUBLIC_URL, args.fixture)
    notes = flarerelease_notes(resolve_changelog(candidate, args.source_root))
    published_at = args.published_at or candidate.get("published_at")
    source = resolve_registration_source(candidate, args.source)
    payload = registration_body(candidate, notes, published_at, args.channel, source)

    check_ios_contract(
        admin,
        public,
        initial_delay_seconds=min(args.initial_delay_seconds, 1.0),
        max_delay_seconds=min(args.max_delay_seconds, 5.0),
        fixture=args.fixture,
    )
    result, attempts = submit_registration(
        admin,
        payload,
        max_attempts=args.max_attempts,
        max_wait_seconds=args.max_wait_seconds,
        initial_delay_seconds=args.initial_delay_seconds,
        max_delay_seconds=args.max_delay_seconds,
        fixture=args.fixture,
    )
    receipt = {
        "status": "ready",
        "product": "ios",
        "version": candidate["version"],
        "build_number": candidate["build_number"],
        "tag": payload["tagName"],
        "channel": args.channel,
        "prerelease": payload["prerelease"],
        "source_sha": candidate["source_sha"],
        "source": payload["source"],
        "published_at": payload["publishedAt"],
        "candidate_sha256": release.digest(args.candidate),
        "notes_sha256": {
            language: hashlib.sha256(text.encode("utf-8")).hexdigest()
            for language, text in notes.items()
        },
        "release": {
            "id": result["id"],
            "status": result["status"],
        },
        "attempts": attempts,
        "channel_changed": False,
        "fixture": args.fixture,
    }
    release.save(args.receipt, receipt)
    print(json.dumps({"status": "ready", "tag": payload["tagName"], "release_id": result["id"], "attempts": attempts}))


def verify_tag(gh, ref_path, source_sha):
    ref = gh.api("GET", ref_path, missing=True)
    if ref and (ref["object"]["type"], ref["object"]["sha"]) != ("commit", source_sha):
        raise ValueError("iOS tag source conflict")
    return ref is not None


def verify_ipa(gh, release_record, asset_id, size, receipt):
    assets = github_desktop.release_assets(gh, REPO_PATH, release_record)
    if set(assets) != {IPA_NAME} or (assets[IPA_NAME]["id"], assets[IPA_NAME]["size"]) != (asset_id, size):
        raise ValueError("iOS Release attachment set changed during staging")
    github_desktop.verify_existing_asset_bytes(gh, REPO_PATH, assets, receipt)


MAX_CHANGELOG_UTF16_UNITS = 64000
MAX_CHANGELOG_UTF8_BYTES = 192 * 1024


def validate_flarerelease_changelog(changelog):
    if (
        not isinstance(changelog, dict)
        or set(changelog) != {"en", "zh"}
        or not all(isinstance(v, str) and v.strip() for v in changelog.values())
    ):
        raise ValueError("iOS stable promotion changelog requires non-empty en and zh strings")
    for language, text in changelog.items():
        utf16_len = len(text.encode("utf-16-le")) // 2
        if utf16_len > MAX_CHANGELOG_UTF16_UNITS:
            raise ValueError(
                f"iOS stable {language} changelog exceeds {MAX_CHANGELOG_UTF16_UNITS} UTF-16 code units ({utf16_len})"
            )
    total_utf8 = sum(len(text.encode("utf-8")) for text in changelog.values())
    if total_utf8 > MAX_CHANGELOG_UTF8_BYTES:
        raise ValueError(
            f"iOS stable bilingual changelog exceeds {MAX_CHANGELOG_UTF8_BYTES} UTF-8 bytes ({total_utf8})"
        )


def _read_source_ios_metadata(source_root, source_sha):
    raw = github_desktop.read_source_file(source_root, source_sha, "release/products.toml", use_git=True)
    if raw is None:
        raise ValueError(f"missing release/products.toml at source commit {source_sha}")
    ios_meta = tomllib.loads(raw).get("products", {}).get("ios")
    if not isinstance(ios_meta, dict):
        raise ValueError(f"missing [products.ios] metadata at source commit {source_sha}")
    return ios_meta


def _verify_local_ios_tag(source_root, version, build_number, source_sha):
    tag = f"ios/v{version}-build.{build_number}"
    probe = subprocess.run(
        ["git", "-C", str(source_root), "rev-parse", "--verify", "--quiet", f"refs/tags/{tag}^{{commit}}"],
        capture_output=True,
        text=True,
    )
    if probe.returncode != 0:
        raise ValueError(f"missing iOS release tag {tag!r} in {source_root}")
    tag_sha = probe.stdout.strip()
    if tag_sha != source_sha:
        raise ValueError(f"iOS release tag {tag!r} points to {tag_sha}, expected {source_sha}")
    return tag


def _run_verify_appstore_live(
    *,
    version,
    build_number,
    source_root,
    source_sha,
    bundle_id,
    key_id,
    issuer_id,
    key_path,
    api_base,
    allow_initial_release=False,
    fixture=False,
):
    safe_api = ios_appstore_changelog.safe_service_base(api_base, fixture)
    tag = _verify_local_ios_tag(source_root, version, build_number, source_sha)
    token = ios_profiles.make_asc_jwt(key_id, issuer_id, key_path)
    app_id = ios_profiles.asc_app_id(safe_api, bundle_id, token, fixture=fixture)
    shipped, uncertain = ios_appstore_changelog.query_asc_version_inventory(
        safe_api, app_id, token, fixture=fixture
    )
    live = ios_appstore_changelog.verify_target_live_on_appstore(shipped, version, build_number)
    baseline = ios_appstore_changelog.resolve_previous_live_baseline(
        version,
        build_number,
        shipped,
        source_root,
        source_sha,
        allow_initial=allow_initial_release,
        uncertain_versions=uncertain,
    )
    receipt = {
        "status": "live",
        "product": "ios",
        "bundle_id": bundle_id,
        "version": version,
        "build_number": build_number,
        "source_sha": source_sha,
        "tag": tag,
        "app_store_version_id": live["app_store_version_id"],
        "app_store_connect_build_id": live["build_id"],
        "app_store_state": live["app_store_state"],
        "previous_live_version": baseline[1] if baseline else "",
        "previous_live_build": baseline[2] if baseline else 0,
        "previous_live_tag": baseline[0] if baseline else "",
        "initial_release": baseline is None,
        "fixture": fixture,
    }
    run_id = os.environ.get("GITHUB_RUN_ID", "").strip()
    run_attempt = os.environ.get("GITHUB_RUN_ATTEMPT", "").strip()
    if run_id:
        receipt["workflow_run_id"] = run_id
    if run_attempt:
        receipt["workflow_run_attempt"] = run_attempt
    return receipt


def verify_appstore_live(args):
    source_root = args.source_root
    source_sha = prepare_release.run_git(["rev-parse", "HEAD"], cwd=source_root)
    ios_meta = _read_source_ios_metadata(source_root, source_sha)
    version = ios_appstore_changelog.normalize_version(args.version, source_root)
    if args.build_number.strip():
        build_number = int(args.build_number.strip())
    elif args.candidate is not None:
        build_number = int(release.read_json(args.candidate)["build_number"])
    else:
        build_number = int(ios_meta["build_number"])
    if not 1 <= build_number <= 999999999:
        raise ValueError(f"invalid iOS build number {build_number!r}")
    if ios_meta.get("version") != version or ios_meta.get("build_number") != build_number:
        raise ValueError(
            f"source commit {source_sha} release/products.toml ({ios_meta.get('version')} build {ios_meta.get('build_number')}) "
            f"does not match requested {version} build {build_number}"
        )
    bundle_id = ios_meta["application_id"]
    if args.candidate is not None:
        cand = release.read_json(args.candidate)
        if (
            cand.get("product") != "ios"
            or cand.get("version") != version
            or cand.get("build_number") != build_number
            or cand.get("source_sha") != source_sha
            or cand.get("application_id") != bundle_id
            or cand.get("source_clean") is not True
        ):
            raise ValueError("iOS candidate identity disagrees with source commit")
    receipt = _run_verify_appstore_live(
        version=version,
        build_number=build_number,
        source_root=source_root,
        source_sha=source_sha,
        bundle_id=bundle_id,
        key_id=args.key_id,
        issuer_id=args.issuer_id,
        key_path=args.key_path,
        api_base=args.api_base,
        allow_initial_release=args.allow_initial_release,
        fixture=args.fixture,
    )
    release.save(args.receipt, receipt)
    print(json.dumps({
        "status": "live",
        "version": version,
        "build_number": build_number,
        "app_store_state": receipt["app_store_state"],
        "previous_live_tag": receipt["previous_live_tag"] or "none",
    }))


def _validate_live_receipt(
    live,
    *,
    expected_version="",
    expected_build=None,
    expected_source_sha="",
    expected_live_attempt="",
    fixture=False,
):
    if (
        not isinstance(live, dict)
        or live.get("status") != "live"
        or live.get("product") != "ios"
        or bool(live.get("fixture")) != fixture
        or live.get("app_store_state") not in ios_appstore_changelog.LIVE_VERSION_STATES
        or not isinstance(live.get("app_store_version_id"), str)
        or not live["app_store_version_id"].strip()
        or not isinstance(live.get("app_store_connect_build_id"), str)
        or not live["app_store_connect_build_id"].strip()
        or not re.fullmatch(r"[0-9a-f]{40}", live.get("source_sha", ""))
        or not ios_appstore_changelog.SEMVER_RE.fullmatch(live.get("version", ""))
        or type(live.get("build_number")) is not int
        or not 1 <= live["build_number"] <= 999999999
    ):
        raise ValueError("valid App Store live verification receipt is required before iOS stable promotion")
    version = live["version"]
    build_number = live["build_number"]
    if expected_version and version != expected_version:
        raise ValueError(f"live receipt version {version} differs from requested {expected_version}")
    if expected_build is not None and build_number != expected_build:
        raise ValueError(f"live receipt build {build_number} differs from requested {expected_build}")
    if expected_source_sha and live["source_sha"] != expected_source_sha:
        raise ValueError(f"live receipt source_sha {live['source_sha']} differs from expected {expected_source_sha}")
    current_run_id = os.environ.get("GITHUB_RUN_ID", "").strip()
    if current_run_id and live.get("workflow_run_id") != current_run_id:
        raise ValueError(
            f"live receipt workflow_run_id {live.get('workflow_run_id')!r} differs from current run {current_run_id!r}"
        )
    if expected_live_attempt and str(live.get("workflow_run_attempt", "")) != expected_live_attempt:
        raise ValueError(
            f"live receipt workflow_run_attempt {live.get('workflow_run_attempt')!r} differs from expected {expected_live_attempt!r}"
        )
    if live.get("tag") != f"ios/v{version}-build.{build_number}":
        raise ValueError("live receipt tag disagrees with version and build number")
    initial = bool(live.get("initial_release"))
    if initial:
        if live.get("previous_live_version") or live.get("previous_live_build"):
            raise ValueError("initial_release live receipt must not specify a previous live build")
    else:
        prev_ver = live.get("previous_live_version", "")
        prev_build = live.get("previous_live_build")
        if (
            not ios_appstore_changelog.SEMVER_RE.fullmatch(prev_ver)
            or type(prev_build) is not int
            or not 1 <= prev_build <= 999999999
            or live.get("previous_live_tag") != f"ios/v{prev_ver}-build.{prev_build}"
        ):
            raise ValueError("live receipt is missing canonical previous live baseline")
    return live


def canonical_changelog_sha256(changelog: dict[str, str]) -> str:
    canonical = json.dumps(
        {"en": changelog["en"], "zh": changelog["zh"]},
        ensure_ascii=False,
        separators=(",", ":"),
        sort_keys=True,
    ).encode("utf-8")
    return hashlib.sha256(canonical).hexdigest()


def _event_rev_edge(entry: dict[str, Any], channel_id: str) -> dict[str, Any] | None:
    after = entry.get("afterState")
    if not isinstance(after, dict):
        return None
    revs = after.get("channelRevisions")
    if not isinstance(revs, dict):
        return None
    edge = revs.get(channel_id)
    if not isinstance(edge, dict):
        return None
    before = edge.get("before")
    after_rev = edge.get("after")
    if isinstance(before, bool) or not isinstance(before, int):
        return None
    if isinstance(after_rev, bool) or not isinstance(after_rev, int):
        return None
    result: dict[str, Any] = {"before": before, "after": after_rev}
    if isinstance(edge.get("releaseId"), str):
        result["releaseId"] = edge["releaseId"]
    return result


def _mentions_release(entry: dict[str, Any], channel_id: str, release_id: str) -> bool:
    if entry.get("releaseId") == release_id:
        return True
    edge = _event_rev_edge(entry, channel_id)
    return edge is not None and edge.get("releaseId") == release_id


def verify_ios_stable_feed(
    feed,
    *,
    version,
    build_number,
    expected_changelog,
    expected_testflight_build_id,
    expected_manifest_digest,
    expected_pub_date,
):
    expected_identity = {
        "product": "ios",
        "version": version,
        "buildNumber": str(build_number),
    }
    if (
        feed.get("product") != "ios"
        or feed.get("channel") != "stable"
        or feed.get("version") != version
        or str(feed.get("buildNumber")) != str(build_number)
        or feed.get("identity") != expected_identity
    ):
        raise ValueError("public iOS stable feed identity differs from promoted build")
    if feed.get("storeState") != "registered" or feed.get("publicAvailability") != "unverified":
        raise ValueError("public iOS stable feed storeState or publicAvailability mismatch")
    if feed.get("testflightBuildId") != expected_testflight_build_id:
        raise ValueError("public iOS stable feed testflightBuildId differs from verified ASC build")
    if type(feed.get("expired")) is not bool:
        raise ValueError("public iOS stable feed expired flag must be a boolean")
    if feed.get("manifestDigest") != expected_manifest_digest:
        raise ValueError("public iOS stable feed manifestDigest differs from registered contentHash")
    if feed.get("pub_date") != expected_pub_date:
        raise ValueError("public iOS stable feed pub_date differs from registered publishedAt")
    if "notes" in feed:
        raise ValueError("public iOS stable feed must not contain per-build notes")
    if feed.get("changelog") != expected_changelog:
        raise ValueError("public iOS stable feed changelog read-back mismatch")


def promote(args):
    admin = ios_appstore_changelog.safe_service_base(args.admin, args.fixture)
    public = ios_appstore_changelog.safe_service_base(args.public, args.fixture)
    expected_version = args.version.strip().lstrip("vV") if args.version.strip() else ""
    expected_build = int(args.build_number.strip()) if args.build_number.strip() else None
    expected_source_sha = args.expected_source_sha.strip()
    expected_live_attempt = args.expected_live_attempt.strip()

    if args.live_receipt is not None:
        live = _validate_live_receipt(
            release.read_json(args.live_receipt),
            expected_version=expected_version,
            expected_build=expected_build,
            expected_source_sha=expected_source_sha,
            expected_live_attempt=expected_live_attempt,
            fixture=args.fixture,
        )
    elif args.key_id and args.issuer_id and args.key_path is not None:
        source_sha = prepare_release.run_git(["rev-parse", "HEAD"], cwd=args.source_root)
        ios_meta = _read_source_ios_metadata(args.source_root, source_sha)
        version = ios_appstore_changelog.normalize_version(expected_version, args.source_root)
        build_number = expected_build if expected_build is not None else int(ios_meta["build_number"])
        if ios_meta.get("version") != version or ios_meta.get("build_number") != build_number:
            raise ValueError("source commit release/products.toml disagrees with requested iOS build")
        live = _run_verify_appstore_live(
            version=version,
            build_number=build_number,
            source_root=args.source_root,
            source_sha=source_sha,
            bundle_id=ios_meta["application_id"],
            key_id=args.key_id,
            issuer_id=args.issuer_id,
            key_path=args.key_path,
            api_base=args.asc_api_base,
            allow_initial_release=args.allow_initial_release,
            fixture=args.fixture,
        )
    else:
        raise ValueError("iOS stable promotion requires --live-receipt or App Store Connect credentials")

    version = live["version"]
    build_number = live["build_number"]
    source_sha = live["source_sha"]
    initial_release = bool(live.get("initial_release"))
    prev_version = live.get("previous_live_version", "")
    prev_build = int(live.get("previous_live_build", 0) or 0)
    prev_tag = live.get("previous_live_tag", "")

    github_desktop.require_verified_source_root(args.source_root, source_sha)
    if (args.source_root / ".git").exists():
        if expected_source_sha:
            head_sha = prepare_release.run_git(["rev-parse", "HEAD"], cwd=args.source_root)
            if head_sha != expected_source_sha:
                raise ValueError(f"source checkout HEAD {head_sha} disagrees with expected {expected_source_sha}")
        _verify_local_ios_tag(args.source_root, version, build_number, source_sha)
        if not initial_release:
            ios_appstore_changelog.verify_tag_is_ancestor(args.source_root, prev_tag, source_sha)

    after_vb = ("0.0.0", 0) if initial_release else (prev_version, prev_build)
    vc = github_desktop.version_changelog(
        {"version": version, "build_number": build_number, "source_sha": source_sha},
        args.source_root,
        "ios",
        after_version_build=after_vb,
    )
    expected_changelog = {"en": vc["en"], "zh": vc["zh"]}
    validate_flarerelease_changelog(expected_changelog)

    check_ios_contract(admin, public, fixture=args.fixture)
    releases_resp = desktop.request(
        admin,
        f"/api/releases?product=ios&version={quote(version, safe='')}&buildNumber={build_number}",
        access=True,
        fixture=args.fixture,
    )
    exact_matches = [
        item for item in releases_resp.get("data", [])
        if item.get("productId") == "ios"
        and item.get("version") == version
        and str(item.get("buildNumber")) == str(build_number)
    ]
    if len(exact_matches) != 1:
        raise ValueError(
            f"expected exactly 1 registered FlareRelease iOS release for {version} build {build_number}, found {len(exact_matches)}"
        )
    matched = exact_matches[0]
    if matched.get("status") != "ready":
        raise ValueError(f"iOS FlareRelease release {matched.get('id')} status is {matched.get('status')!r}, expected 'ready'")
    release_id = matched["id"]
    channel_id = "ios/stable"
    channel_path = f"/api/channels/{quote(channel_id, safe='')}"
    state_before = desktop.request(admin, channel_path, access=True, fixture=args.fixture)["data"]
    detail = desktop.request(admin, f"/api/releases/{quote(release_id, safe='')}", access=True, fixture=args.fixture)["data"]
    if detail.get("tagName") != f"ios/v{version}-build.{build_number}":
        raise ValueError(f"FlareRelease release {release_id} tagName mismatch: {detail.get('tagName')!r}")
    detail_tf = detail.get("testflight")
    if (
        not isinstance(detail_tf, dict)
        or detail_tf.get("buildId") != live["app_store_connect_build_id"]
        or detail_tf.get("version") != version
        or str(detail_tf.get("buildNumber")) != str(build_number)
    ):
        raise ValueError(
            f"FlareRelease release {release_id} TestFlight build disagrees with App Store Connect build {live['app_store_connect_build_id']}"
        )
    detail_notes = detail.get("notes")
    if (
        not isinstance(detail_notes, dict)
        or not all(isinstance(detail_notes.get(lang), str) and detail_notes[lang].strip() for lang in ("en", "zh"))
    ):
        raise ValueError(f"FlareRelease release {release_id} admin record is missing per-build notes")
    content_hash = detail.get("contentHash")
    published_at = detail.get("publishedAt")
    if not isinstance(content_hash, str) or not content_hash.strip():
        raise ValueError(f"FlareRelease release {release_id} admin record is missing contentHash")
    if not isinstance(published_at, str) or not published_at.strip():
        raise ValueError(f"FlareRelease release {release_id} admin record is missing publishedAt")

    activity_rows = desktop.request(
        admin, "/api/activity?product=ios", access=True, fixture=args.fixture
    ).get("data") or []
    state_after = desktop.request(admin, channel_path, access=True, fixture=args.fixture)["data"]

    activity_truncated = len(activity_rows) >= 500
    channel_events = [
        entry for entry in activity_rows
        if isinstance(entry, dict)
        and entry.get("result") == "succeeded"
        and entry.get("action") in ("channel.promoted", "channel.rollback", "release.withdrawn")
        and (
            entry.get("channelId") == channel_id
            or (isinstance(entry.get("affectedChannels"), list) and channel_id in entry["affectedChannels"])
        )
    ]

    r_before = state_before.get("internalRevision")
    r_after = state_after.get("internalRevision")
    if (
        isinstance(r_before, bool)
        or not isinstance(r_before, int)
        or r_before != r_after
        or state_before.get("currentReleaseId") != state_after.get("currentReleaseId")
        or state_before.get("previousReleaseId") != state_after.get("previousReleaseId")
    ):
        raise ValueError(
            f"iOS stable channel changed during preflight read "
            f"(before revision {r_before!r}, after revision {r_after!r}); aborting without promotion"
        )
    for event in channel_events:
        edge = _event_rev_edge(event, channel_id)
        if edge is not None and edge["after"] > r_before:
            raise ValueError(
                f"iOS stable channel activity observed revision {edge['after']} ahead of preflight revision {r_before}; "
                "aborting without promotion"
            )

    state = state_after
    cur_id = state.get("currentReleaseId")
    prev_id = state.get("previousReleaseId")
    cur_rev = r_after
    channel_history = state.get("history") if isinstance(state.get("history"), list) else []

    if args.forward_only:
        cur_ver = state.get("currentVersion")
        if cur_ver:
            cur_build = state.get("currentBuildNumber")
            current_id = f"{cur_ver}-build.{cur_build}" if cur_build else cur_ver
            target_id = f"{version}-build.{build_number}"
            if release.channel_downgrade(current_id, target_id):
                raise ValueError("iOS promotion cannot downgrade the selected channel")

    detail_cl = detail.get("changelog")
    same_applied_changelog = (
        isinstance(detail_cl, dict)
        and detail_cl.get("en") == expected_changelog["en"]
        and detail_cl.get("zh") == expected_changelog["zh"]
    )
    diff_applied_changelog = detail_cl is not None and not same_applied_changelog
    expected_sha = canonical_changelog_sha256(expected_changelog)

    def transition_at(before_rev: int, after_rev: int) -> tuple[int, dict[str, Any]] | None:
        if after_rev != before_rev + 1:
            return None
        matches: list[tuple[int, dict[str, Any]]] = []
        for idx, ev in enumerate(channel_events):
            edge = _event_rev_edge(ev, channel_id)
            if edge is not None and edge["before"] == before_rev and edge["after"] == after_rev:
                matches.append((idx, ev))
        if len(matches) != 1:
            return None
        return matches[0]

    if args.expected_revision is None:
        if not args.forward_only:
            raise ValueError("--expected-revision is required unless --forward-only is set")
        if activity_truncated:
            raise ValueError(
                f"FlareRelease iOS activity log reached 500-entry truncation limit; "
                f"inspect ios/stable (current revision {cur_rev}) and re-run with --expected-revision {cur_rev}"
            )
        if diff_applied_changelog:
            raise ValueError(
                f"FlareRelease release {release_id} already has a different changelog on ios/stable; "
                f"inspect ios/stable (current revision {cur_rev}) and re-run with --expected-revision {cur_rev} to overwrite"
            )
        has_prior_target_history = any(
            isinstance(h, dict) and h.get("releaseId") == release_id
            for h in channel_history
        )
        has_prior_target_event = any(
            _mentions_release(ev, channel_id, release_id) for ev in channel_events
        )
        is_s1_fresh_promote = (
            cur_id != release_id
            and detail_cl is None
            and prev_id != release_id
            and not has_prior_target_history
            and not has_prior_target_event
        )
        is_s2_first_backfill = False
        if cur_id == release_id and detail_cl is None and prev_id != release_id and cur_rev >= 1:
            t_match = transition_at(cur_rev - 1, cur_rev)
            if t_match is not None:
                t_idx, t_ev = t_match
                t_after = t_ev.get("afterState") if isinstance(t_ev.get("afterState"), dict) else {}
                after_events_ok = all(
                    ev.get("action") == "channel.promoted"
                    and ev.get("releaseId") == release_id
                    and (edge := _event_rev_edge(ev, channel_id)) is not None
                    and edge["before"] == cur_rev
                    and edge["after"] == cur_rev
                    for ev in channel_events[:t_idx]
                )
                before_events_clean = not any(
                    _mentions_release(ev, channel_id, release_id)
                    for ev in channel_events[t_idx + 1:]
                )
                if (
                    t_ev.get("action") == "channel.promoted"
                    and t_ev.get("channelId") == channel_id
                    and t_ev.get("releaseId") == release_id
                    and t_after.get("pointerChanged") is True
                    and t_after.get("changelogSha256") is None
                    and t_after.get("changelogUpdated") is not True
                    and after_events_ok
                    and before_events_clean
                ):
                    is_s2_first_backfill = True
        is_s3_default_retry = False
        if cur_id == release_id and same_applied_changelog and prev_id != release_id and cur_rev >= 1:
            tenure_transitions: list[tuple[int, dict[str, Any]]] = []
            t_start_idx: int | None = None
            k = cur_rev
            while k >= 1:
                match = transition_at(k - 1, k)
                if match is None:
                    break
                ev_idx, ev = match
                if ev.get("action") != "channel.promoted" or ev.get("releaseId") != release_id:
                    break
                tenure_transitions.append((ev_idx, ev))
                ev_after = ev.get("afterState") if isinstance(ev.get("afterState"), dict) else {}
                if ev_after.get("pointerChanged") is True:
                    t_start_idx = ev_idx
                    break
                k -= 1
            if t_start_idx is not None:
                after_start_events_ok = all(
                    ev.get("action") == "channel.promoted"
                    and ev.get("releaseId") == release_id
                    and (
                        not isinstance(ev.get("afterState"), dict)
                        or ev["afterState"].get("changelogSha256") is None
                        or ev["afterState"].get("changelogSha256") == expected_sha
                    )
                    for ev in channel_events[:t_start_idx]
                )
                before_start_clean = not any(
                    _mentions_release(ev, channel_id, release_id)
                    for ev in channel_events[t_start_idx + 1:]
                )
                tenure_shas = [
                    ev["afterState"].get("changelogSha256")
                    for _, ev in tenure_transitions
                    if isinstance(ev.get("afterState"), dict)
                    and ev["afterState"].get("changelogSha256") is not None
                ]
                shas_match = bool(tenure_shas) and all(sha == expected_sha for sha in tenure_shas)
                if after_start_events_ok and before_start_clean and shas_match:
                    is_s3_default_retry = True
        if not (is_s1_fresh_promote or is_s2_first_backfill or is_s3_default_retry):
            raise ValueError(
                f"refusing default iOS promotion on ios/stable (current release {cur_id!r}, revision {cur_rev}) "
                f"due to prior intervention, rollback, or ABA history; inspect FlareRelease and re-run with "
                f"--expected-revision {cur_rev} after confirming"
            )
        revision = cur_rev
    else:
        revision = args.expected_revision
        is_s6_explicit_recovery = False
        if cur_id == release_id and cur_rev == revision + 1 and same_applied_changelog:
            t_match = transition_at(revision, revision + 1)
            if t_match is not None:
                t_idx, t_ev = t_match
                t_after = t_ev.get("afterState") if isinstance(t_ev.get("afterState"), dict) else {}
                later_events_ok = all(
                    ev.get("action") == "channel.promoted"
                    and ev.get("releaseId") == release_id
                    and (edge := _event_rev_edge(ev, channel_id)) is not None
                    and edge["before"] == cur_rev
                    and edge["after"] == cur_rev
                    and (
                        not isinstance(ev.get("afterState"), dict)
                        or ev["afterState"].get("changelogSha256") is None
                        or ev["afterState"].get("changelogSha256") == expected_sha
                    )
                    for ev in channel_events[:t_idx]
                )
                if (
                    t_ev.get("action") == "channel.promoted"
                    and t_ev.get("channelId") == channel_id
                    and t_ev.get("releaseId") == release_id
                    and t_after.get("changelogSha256") == expected_sha
                    and later_events_ok
                ):
                    is_s6_explicit_recovery = True
        if cur_rev != revision and not is_s6_explicit_recovery:
            raise ValueError("iOS stable channel revision changed before promotion")

    promote_result = desktop.request(
        admin,
        channel_path + "/promote",
        {
            "releaseId": release_id,
            "expectedRevisions": {channel_id: revision},
            "changelog": expected_changelog,
        },
        access=True,
        fixture=args.fixture,
    )
    feed = desktop.request(public, "/v1/ios/stable.json", fixture=args.fixture)
    verify_ios_stable_feed(
        feed,
        version=version,
        build_number=build_number,
        expected_changelog=expected_changelog,
        expected_testflight_build_id=live["app_store_connect_build_id"],
        expected_manifest_digest=content_hash,
        expected_pub_date=published_at,
    )
    detail_after = desktop.request(
        admin, f"/api/releases/{quote(release_id, safe='')}", access=True, fixture=args.fixture
    )["data"]
    if detail_after.get("notes") != detail_notes:
        raise ValueError(f"FlareRelease release {release_id} per-build admin notes changed during stable promotion")
    admin_changelog = detail_after.get("changelog")
    if (
        not isinstance(admin_changelog, dict)
        or admin_changelog.get("en") != expected_changelog["en"]
        or admin_changelog.get("zh") != expected_changelog["zh"]
    ):
        raise ValueError(f"FlareRelease release {release_id} admin changelog read-back mismatch")

    receipt = {
        "status": "promoted",
        "product": "ios",
        "channel": channel_id,
        "version": version,
        "build_number": build_number,
        "source_sha": source_sha,
        "tag": f"ios/v{version}-build.{build_number}",
        "release_id": release_id,
        "app_store_version_id": live["app_store_version_id"],
        "app_store_connect_build_id": live["app_store_connect_build_id"],
        "app_store_state": live["app_store_state"],
        "previous_live_version": prev_version,
        "previous_live_build": prev_build,
        "previous_live_tag": prev_tag,
        "initial_release": initial_release,
        "changelog_sha256": {
            lang: hashlib.sha256(text.encode("utf-8")).hexdigest()
            for lang, text in expected_changelog.items()
        },
        "public_pub_date": feed["pub_date"],
        "result": promote_result,
        "fixture": args.fixture,
    }
    release.save(args.receipt, receipt)
    print(json.dumps({"status": "promoted", "channel": channel_id, "tag": receipt["tag"], "release_id": release_id}))


def _parse_after_version_build(raw):
    value = (raw or "").strip()
    if not value:
        return None
    match = re.fullmatch(r"v?((?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))-build\.([1-9][0-9]{0,8})", value)
    if not match:
        raise ValueError(f"invalid --after-version-build {raw!r}; expected X.Y.Z-build.N")
    return (match.group(1), int(match.group(2)))


def _validate_promote_receipt(data, *, fixture=False):
    if (
        not isinstance(data, dict)
        or data.get("status") != "promoted"
        or data.get("product") != "ios"
        or data.get("channel") != "ios/stable"
        or bool(data.get("fixture")) != fixture
        or not ios_appstore_changelog.SEMVER_RE.fullmatch(data.get("version", ""))
        or type(data.get("build_number")) is not int
        or not 1 <= data["build_number"] <= 999999999
        or not re.fullmatch(r"[0-9a-f]{40}", data.get("source_sha", ""))
    ):
        raise ValueError("valid iOS stable promote receipt is required for GitHub stable release")
    return data


def publish(args):
    promote_receipt = None
    if args.promote_receipt is not None:
        promote_receipt = _validate_promote_receipt(
            release.read_json(args.promote_receipt), fixture=args.fixture
        )
    elif args.channel == "stable" and (not args.fixture or args.candidate is None):
        raise ValueError("iOS GitHub stable release requires --promote-receipt")

    explicit_after = _parse_after_version_build(args.after_version_build)
    if promote_receipt is not None:
        receipt_after = (
            ("0.0.0", 0)
            if promote_receipt.get("initial_release")
            else (promote_receipt["previous_live_version"], int(promote_receipt["previous_live_build"]))
        )
        if explicit_after is not None and explicit_after != receipt_after:
            raise ValueError("--after-version-build disagrees with --promote-receipt baseline")
        after_version_build = receipt_after
    else:
        after_version_build = explicit_after

    gh = github_desktop.GitHub(args.api_base)
    with tempfile.TemporaryDirectory(prefix="unic-ios-gh-ipa-") as ipa_tmp:
        if args.candidate is not None:
            candidate, ipa = load_candidate(args.candidate, args.source_root)
            if promote_receipt is not None and (
                candidate["version"] != promote_receipt["version"]
                or candidate["build_number"] != promote_receipt["build_number"]
                or candidate["source_sha"] != promote_receipt["source_sha"]
            ):
                raise ValueError("iOS candidate identity disagrees with --promote-receipt")
            existing = None
        else:
            if args.channel != "stable" or promote_receipt is None:
                raise ValueError("--candidate is required unless upgrading a promoted stable release via --promote-receipt")
            version = promote_receipt["version"]
            build = promote_receipt["build_number"]
            source_sha = promote_receipt["source_sha"]
            ios_meta = _read_source_ios_metadata(args.source_root, source_sha)
            if ios_meta.get("version") != version or ios_meta.get("build_number") != build:
                raise ValueError("source commit release/products.toml disagrees with --promote-receipt")
            tag = f"ios/v{version}-build.{build}"
            ref_path = f"{REPO_PATH}/git/ref/tags/{quote(tag, safe='')}"
            if not verify_tag(gh, ref_path, source_sha):
                raise ValueError(f"existing iOS Release tag {tag!r} is missing on GitHub")
            existing = release.find_github_release(
                github_desktop.REPO, tag, read=lambda endpoint: gh.api("GET", "/" + endpoint),
            )
            if not existing or existing["draft"]:
                raise ValueError(f"existing published iOS Alpha Release {tag!r} is required for stable upgrade")
            assets = github_desktop.release_assets(gh, REPO_PATH, existing)
            if set(assets) != {IPA_NAME}:
                raise ValueError("existing iOS Release is missing UniClipboard.ipa or has unexpected assets")
            ipa = Path(ipa_tmp) / IPA_NAME
            gh.api("GET", f"{REPO_PATH}/releases/assets/{assets[IPA_NAME]['id']}", download=ipa)
            ipa_sha256 = release.digest(ipa)
            ipa_size = ipa.stat().st_size
            if ipa_size != assets[IPA_NAME]["size"]:
                raise ValueError("downloaded iOS IPA size mismatch")
            body_match = re.search(r"IPA SHA-256 `([0-9a-f]{64})`", existing.get("body", ""))
            if body_match and body_match.group(1) != ipa_sha256:
                raise ValueError("existing iOS Release IPA digest conflicts with release body")
            candidate = {
                "schema": 1,
                "product": "ios",
                "platform": "ios",
                "format": "ipa",
                "architecture": "arm64",
                "version": version,
                "build_number": build,
                "application_id": ios_meta["application_id"],
                "source_sha": source_sha,
                "source_clean": True,
                "artifact": {
                    "name": IPA_NAME,
                    "sha256": ipa_sha256,
                    "bytes": ipa_size,
                },
            }

        source_sha = candidate["source_sha"]
        version, build = candidate["version"], candidate["build_number"]
        tag = f"ios/v{version}-build.{build}"
        title = f"Unic iOS {version} (build {build})"
        if args.channel == "stable" and promote_receipt is not None and "changelog_sha256" in promote_receipt:
            vc = github_desktop.version_changelog(
                candidate, args.source_root, "ios", after_version_build=after_version_build
            )
            for lang in ("en", "zh"):
                actual_sha = hashlib.sha256(vc[lang].encode("utf-8")).hexdigest()
                if actual_sha != promote_receipt["changelog_sha256"].get(lang):
                    raise ValueError(f"iOS GitHub {lang} changelog disagrees with --promote-receipt")
        body = release_body(
            candidate, args.source_root, args.channel, after_version_build=after_version_build
        )
        alpha_body = release_body(candidate, args.source_root)
        legacy_stable_body = (
            release_body(candidate, args.source_root, "stable", after_version_build=None)
            if args.channel == "stable" and after_version_build is not None
            else None
        )
        prerelease = args.channel == "alpha"
        receipt = {
            "status": "published",
            "tag": tag,
            "source_sha": source_sha,
            "version": version,
            "build_number": build,
            "channel": args.channel,
            "fixture": args.fixture,
            "assets": {IPA_NAME: candidate["artifact"]["sha256"]},
        }

        ref_path = f"{REPO_PATH}/git/ref/tags/{quote(tag, safe='')}"
        has_tag = verify_tag(gh, ref_path, source_sha)
        if existing is None:
            existing = release.find_github_release(
                github_desktop.REPO, tag, read=lambda endpoint: gh.api("GET", "/" + endpoint),
            )
        if existing:
            if not has_tag:
                raise ValueError("existing iOS Release is missing its source tag")
            if prerelease and not existing["prerelease"]:
                raise ValueError("cannot downgrade stable iOS Release to alpha")
            accepted_legacy = args.channel == "stable" and (
                existing["body"] == alpha_body
                or (legacy_stable_body is not None and existing["body"] == legacy_stable_body)
            )
            if existing["name"] != title or (existing["body"] != body and not accepted_legacy):
                raise ValueError("existing iOS Release title or notes conflict")
            if accepted_legacy and not existing["prerelease"] and not existing["draft"] and promote_receipt is None:
                body = existing["body"]
        else:
            if not has_tag:
                gh.api("POST", f"{REPO_PATH}/git/refs", {"ref": f"refs/tags/{tag}", "sha": source_sha})
            existing = gh.api(
                "POST", f"{REPO_PATH}/releases",
                {
                    "tag_name": tag,
                    "target_commitish": source_sha,
                    "name": title,
                    "body": body,
                    "draft": True,
                    "prerelease": prerelease,
                    "make_latest": "false",
                },
            )

        release_path = f"{REPO_PATH}/releases/{existing['id']}"
        assets = github_desktop.release_assets(gh, REPO_PATH, existing)
        if set(assets) - {IPA_NAME}:
            raise ValueError("unexpected existing iOS Release attachment")
        if IPA_NAME in assets:
            asset_id = assets[IPA_NAME]["id"]
        else:
            if not existing["draft"]:
                raise ValueError("published iOS Release is missing its IPA")
            upload_host = args.api_base if args.fixture else "https://uploads.github.com"
            upload = github_desktop.GitHub(upload_host)
            asset = upload.api("POST", f"{release_path}/assets?name={IPA_NAME}", upload=ipa)
            asset_id = asset["id"]
            with tempfile.TemporaryDirectory(prefix="unic-ios-release-") as temporary:
                downloaded = Path(temporary) / IPA_NAME
                gh.api("GET", f"{REPO_PATH}/releases/assets/{asset_id}", download=downloaded)
                if release.digest(downloaded) != receipt["assets"][IPA_NAME]:
                    raise ValueError("uploaded iOS Release attachment read-back mismatch")
        size = ipa.stat().st_size
        verify_ipa(gh, existing, asset_id, size, receipt)
        if not verify_tag(gh, ref_path, source_sha):
            raise ValueError("iOS Release source tag disappeared during staging")
        if existing["draft"] or existing["prerelease"] != prerelease or existing["body"] != body:
            gh.api(
                "PATCH", release_path,
                {"draft": False, "prerelease": prerelease, "body": body, "make_latest": "false" if prerelease else "true"},
            )
            if not verify_tag(gh, ref_path, source_sha):
                raise ValueError("published iOS Release is missing its source tag")
            verify_ipa(gh, existing, asset_id, size, receipt)
        final = gh.api("GET", release_path)
        if (
            final["tag_name"] != tag
            or final["name"] != title
            or final["body"] != body
            or final["draft"]
            or final["prerelease"] != prerelease
        ):
            raise ValueError("published iOS Release state read-back mismatch")
        receipt["url"] = final["html_url"]
        release.save(args.receipt, receipt)
        print(json.dumps({"status": "published", "tag": tag, "url": receipt["url"]}))


def build_parser():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)

    gh_cmd = sub.add_parser("github", help="Publish the signed iOS IPA as a GitHub Release")
    gh_cmd.add_argument("--candidate", type=Path, default=None)
    gh_cmd.add_argument("--promote-receipt", type=Path, default=None)
    gh_cmd.add_argument("--after-version-build", default="")
    gh_cmd.add_argument("--receipt", required=True, type=Path)
    gh_cmd.add_argument("--channel", required=True, choices=("alpha", "stable"))
    gh_cmd.add_argument("--source-root", type=Path, default=release.ROOT)
    gh_cmd.add_argument("--api-base", default=github_desktop.API)
    gh_cmd.add_argument("--fixture", action="store_true")

    reg_cmd = sub.add_parser("register", help="Register the iOS TestFlight build with FlareRelease")
    reg_cmd.add_argument("--candidate", required=True, type=Path)
    reg_cmd.add_argument("--receipt", required=True, type=Path)
    reg_cmd.add_argument("--channel", required=True, choices=("alpha", "stable"))
    reg_cmd.add_argument("--admin", default=DEFAULT_ADMIN_URL)
    reg_cmd.add_argument("--public", default=DEFAULT_PUBLIC_URL)
    reg_cmd.add_argument("--source-root", type=Path, default=release.ROOT)
    reg_cmd.add_argument("--published-at", default="")
    reg_cmd.add_argument("--source", default="")
    reg_cmd.add_argument("--max-attempts", type=int, default=DEFAULT_MAX_ATTEMPTS)
    reg_cmd.add_argument("--max-wait-seconds", type=float, default=DEFAULT_MAX_WAIT_SECONDS)
    reg_cmd.add_argument("--initial-delay-seconds", type=float, default=DEFAULT_INITIAL_DELAY_SECONDS)
    reg_cmd.add_argument("--max-delay-seconds", type=float, default=DEFAULT_MAX_DELAY_SECONDS)
    reg_cmd.add_argument("--fixture", action="store_true")

    live_cmd = sub.add_parser("verify-appstore-live", help="Verify an iOS build is live on the App Store and resolve its previous live baseline")
    live_cmd.add_argument("--version", default="")
    live_cmd.add_argument("--build-number", default="")
    live_cmd.add_argument("--candidate", type=Path, default=None)
    live_cmd.add_argument("--source-root", type=Path, default=release.ROOT)
    live_cmd.add_argument("--key-id", required=True)
    live_cmd.add_argument("--issuer-id", required=True)
    live_cmd.add_argument("--key-path", type=Path, required=True)
    live_cmd.add_argument("--api-base", default=ios_profiles.ASC_API)
    live_cmd.add_argument("--receipt", required=True, type=Path)
    live_cmd.add_argument("--allow-initial-release", action="store_true")
    live_cmd.add_argument("--fixture", action="store_true")

    prom_cmd = sub.add_parser("promote", help="Promote an App-Store-live iOS build to FlareRelease ios/stable with cross-version changelog")
    prom_cmd.add_argument("--live-receipt", type=Path, default=None)
    prom_cmd.add_argument("--version", default="")
    prom_cmd.add_argument("--build-number", default="")
    prom_cmd.add_argument("--expected-source-sha", default="")
    prom_cmd.add_argument("--expected-live-attempt", default="")
    prom_cmd.add_argument("--source-root", type=Path, default=release.ROOT)
    prom_cmd.add_argument("--admin", default=DEFAULT_ADMIN_URL)
    prom_cmd.add_argument("--public", default=DEFAULT_PUBLIC_URL)
    prom_cmd.add_argument("--expected-revision", type=int, default=None)
    prom_cmd.add_argument("--forward-only", action="store_true")
    prom_cmd.add_argument("--allow-initial-release", action="store_true")
    prom_cmd.add_argument("--key-id", default="")
    prom_cmd.add_argument("--issuer-id", default="")
    prom_cmd.add_argument("--key-path", type=Path, default=None)
    prom_cmd.add_argument("--asc-api-base", default=ios_profiles.ASC_API)
    prom_cmd.add_argument("--receipt", required=True, type=Path)
    prom_cmd.add_argument("--fixture", action="store_true")

    return parser


def main(argv=None):
    raw_argv = list(sys.argv[1:] if argv is None else argv)
    # Preserve backwards-compatible flag-only invocation for GitHub Release publication:
    #   ios_release.py --candidate ... --receipt ... --channel ...
    if raw_argv and raw_argv[0].startswith("-") and raw_argv[0] not in ("-h", "--help"):
        raw_argv = ["github", *raw_argv]

    parser = build_parser()
    args = parser.parse_args(raw_argv)

    if args.command == "github":
        endpoint = urlparse(args.api_base)
        if args.fixture:
            if (
                endpoint.scheme != "http"
                or endpoint.hostname != "127.0.0.1"
                or endpoint.path
                or endpoint.params
                or endpoint.query
                or endpoint.fragment
                or endpoint.username is not None
                or endpoint.password is not None
                or os.environ.get("GH_TOKEN") != "fixture-only"
                or os.environ.get("GH_ENTERPRISE_TOKEN") != "fixture-only"
            ):
                parser.error("fixture requires loopback API and disposable credentials")
        elif args.api_base != github_desktop.API or args.source_root.resolve() != release.ROOT:
            parser.error("production GitHub API and source checkout are fixed")
        try:
            publish(args)
        except (ValueError, KeyError, OSError, subprocess.CalledProcessError) as error:
            redacted = _redact_secrets(error)
            failure = {
                "status": "failed",
                "phase": "github",
                "product": "ios",
                "channel": args.channel,
                "error_type": type(error).__name__,
                "fixture": args.fixture,
            }
            if isinstance(error, github_desktop.GitHubRequestError):
                failure["status_code"] = error.status_code
                if error.status_code in (401, 403, 404) and error.method in ("POST", "PATCH"):
                    redacted += (
                        ". Check IOS_RELEASE_TOKEN access to this repository and Contents: write. "
                        "Historical targets with different workflow files also require Workflows: write."
                    )
            failure["error"] = redacted
            release.save(args.receipt, failure)
            parser.exit(1, f"error: {redacted}\n")
        return

    if args.command == "verify-appstore-live":
        if not args.fixture and args.source_root.resolve() != release.ROOT:
            parser.error("production source checkout is fixed")
        try:
            ios_appstore_changelog.safe_service_base(args.api_base, args.fixture)
        except ValueError as error:
            parser.error(str(error))
        try:
            verify_appstore_live(args)
        except (ValueError, KeyError, OSError, HTTPError, URLError, subprocess.CalledProcessError) as error:
            redacted = _redact_secrets(error)
            release.save(
                args.receipt,
                {
                    "status": "failed",
                    "phase": "verify-appstore-live",
                    "product": "ios",
                    "error": redacted,
                    "error_type": type(error).__name__,
                    "fixture": args.fixture,
                },
            )
            parser.exit(1, f"error: {redacted}\n")
        return

    if args.command == "promote":
        if not args.fixture and args.source_root.resolve() != release.ROOT:
            parser.error("production source checkout is fixed")
        try:
            ios_appstore_changelog.safe_service_base(args.admin or DEFAULT_ADMIN_URL, args.fixture)
            ios_appstore_changelog.safe_service_base(args.public or DEFAULT_PUBLIC_URL, args.fixture)
            if args.key_path is not None or (args.fixture and args.asc_api_base != ios_profiles.ASC_API):
                ios_appstore_changelog.safe_service_base(args.asc_api_base, args.fixture)
        except ValueError as error:
            parser.error(str(error))
        try:
            promote(args)
        except (RegistrationError, ValueError, KeyError, OSError, HTTPError, URLError, subprocess.CalledProcessError) as error:
            redacted = _redact_secrets(error)
            release.save(
                args.receipt,
                {
                    "status": "failed",
                    "phase": "promote",
                    "product": "ios",
                    "channel": "ios/stable",
                    "error": redacted,
                    "error_type": type(error).__name__,
                    "fixture": args.fixture,
                },
            )
            parser.exit(1, f"error: {redacted}\n")
        return

    if args.max_attempts < 1:
        parser.error("--max-attempts must be at least 1")
    if args.max_wait_seconds < 0:
        parser.error("--max-wait-seconds must be non-negative")
    if args.initial_delay_seconds < 0:
        parser.error("--initial-delay-seconds must be non-negative")
    if args.max_delay_seconds < 0:
        parser.error("--max-delay-seconds must be non-negative")

    admin_url = args.admin or DEFAULT_ADMIN_URL
    public_url = args.public or DEFAULT_PUBLIC_URL
    if args.fixture:
        for label, value in (("--admin", admin_url), ("--public", public_url)):
            parsed = urlparse(value)
            if (
                parsed.scheme != "http"
                or parsed.hostname != "127.0.0.1"
                or parsed.path
                or parsed.params
                or parsed.query
                or parsed.fragment
                or parsed.username is not None
                or parsed.password is not None
            ):
                parser.error(f"--fixture requires loopback URL for {label}")
    else:
        if args.source_root.resolve() != release.ROOT:
            parser.error("production source checkout is fixed")
        try:
            desktop.safe_base(admin_url, fixture=False)
            desktop.safe_base(public_url, fixture=False)
        except ValueError as error:
            parser.error(str(error))

    try:
        register_flarerelease(args)
    except (RegistrationError, ValueError, KeyError, OSError, subprocess.CalledProcessError) as error:
        failed_receipt = {
            "status": "failed",
            "phase": "register",
            "product": "ios",
            "error_type": type(error).__name__,
            "fixture": args.fixture,
        }
        if isinstance(error, RegistrationError):
            failed_receipt["permanent"] = error.permanent
            failed_receipt["attempts"] = error.attempts
            if error.status_code is not None:
                failed_receipt["status_code"] = error.status_code
        release.save(args.receipt, failed_receipt)
        parser.exit(1, f"error: {_redact_secrets(error)}\n")


if __name__ == "__main__":
    main()
