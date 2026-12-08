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
from urllib.error import HTTPError, URLError
from urllib.parse import quote, urlparse

sys.dont_write_bytecode = True

import desktop_release as desktop  # noqa: E402
import github_desktop  # noqa: E402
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


def release_body(candidate, source_root, channel="alpha"):
    source_sha = candidate["source_sha"]
    version, build = candidate["version"], candidate["build_number"]
    notes = resolve_changelog(candidate, source_root)
    version_notes = (
        github_desktop.version_changelog(candidate, source_root, "ios")
        if channel == "stable" else None
    )
    displayed = version_notes or notes
    if version_notes:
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
    for env in ("CF_ACCESS_CLIENT_ID", "CF_ACCESS_CLIENT_SECRET"):
        secret = os.environ.get(env)
        if secret:
            output = output.replace(secret, "***")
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
):
    call = request_fn or desktop.request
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
):
    call = request_fn or desktop.request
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
    admin = desktop.safe_base(args.admin or DEFAULT_ADMIN_URL, args.fixture)
    public = desktop.safe_base(args.public or DEFAULT_PUBLIC_URL, args.fixture)
    notes = flarerelease_notes(resolve_changelog(candidate, args.source_root))
    published_at = args.published_at or candidate.get("published_at")
    source = resolve_registration_source(candidate, args.source)
    payload = registration_body(candidate, notes, published_at, args.channel, source)

    check_ios_contract(
        admin,
        public,
        initial_delay_seconds=min(args.initial_delay_seconds, 1.0),
        max_delay_seconds=min(args.max_delay_seconds, 5.0),
    )
    result, attempts = submit_registration(
        admin,
        payload,
        max_attempts=args.max_attempts,
        max_wait_seconds=args.max_wait_seconds,
        initial_delay_seconds=args.initial_delay_seconds,
        max_delay_seconds=args.max_delay_seconds,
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


def publish(args):
    candidate, ipa = load_candidate(args.candidate, args.source_root)
    source_sha = candidate["source_sha"]
    version, build = candidate["version"], candidate["build_number"]
    tag = f"ios/v{version}-build.{build}"
    title = f"Unic iOS {version} (build {build})"
    body = release_body(candidate, args.source_root, args.channel)
    alpha_body = release_body(candidate, args.source_root)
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

    gh = github_desktop.GitHub(args.api_base)
    ref_path = f"{REPO_PATH}/git/ref/tags/{quote(tag, safe='')}"
    has_tag = verify_tag(gh, ref_path, source_sha)
    existing = release.find_github_release(
        github_desktop.REPO, tag, read=lambda endpoint: gh.api("GET", "/" + endpoint),
    )
    if existing:
        if not has_tag:
            raise ValueError("existing iOS Release is missing its source tag")
        if prerelease and not existing["prerelease"]:
            raise ValueError("cannot downgrade stable iOS Release to alpha")
        accepted_legacy = args.channel == "stable" and existing["body"] == alpha_body
        if existing["name"] != title or (existing["body"] != body and not accepted_legacy):
            raise ValueError("existing iOS Release title or notes conflict")
        if accepted_legacy and not existing["prerelease"] and not existing["draft"]:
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
    gh_cmd.add_argument("--candidate", required=True, type=Path)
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
            parser.exit(1, f"error: {error}\n")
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
