#!/usr/bin/env python3
"""Unit, loopback HTTP E2E, and workflow wiring tests for iOS FlareRelease registration."""

from __future__ import annotations

import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
import os
from pathlib import Path
import plistlib
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest
from urllib.error import HTTPError, URLError
from urllib.parse import unquote, urlparse
import zipfile

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/release"))

import ios_release  # noqa: E402
import mobile  # noqa: E402

IOS_WORKFLOW = ROOT / ".github/workflows/release-ios.yml"
RELEASE_CHECKS_WORKFLOW = ROOT / ".github/workflows/release-checks.yml"


def load_yaml(path: Path) -> dict:
    try:
        import yaml  # type: ignore
    except ImportError:
        out = subprocess.check_output(
            [
                "ruby",
                "-ryaml",
                "-rjson",
                "-e",
                "puts JSON.generate(YAML.load_file(ARGV[0], aliases: true))",
                str(path),
            ],
            text=True,
        )
        return json.loads(out)
    return yaml.safe_load(path.read_text(encoding="utf-8"))


def commit_fixture_source(root: Path, message: str) -> str:
    subprocess.run(["git", "-c", "core.autocrlf=false", "add", "--all"], cwd=root, check=True)
    subprocess.run(
        [
            "git",
            "-c",
            "user.name=Release Fixture",
            "-c",
            "user.email=fixture@example.invalid",
            "commit",
            "--quiet",
            "--no-gpg-sign",
            "-m",
            message,
        ],
        cwd=root,
        env={
            **os.environ,
            "GIT_AUTHOR_DATE": "2026-08-20T08:00:00Z",
            "GIT_COMMITTER_DATE": "2026-08-20T08:00:00Z",
        },
        check=True,
    )
    return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip()


def make_http_error(code: int, body: dict | str, headers: dict[str, str] | None = None) -> HTTPError:
    raw = (json.dumps(body) if isinstance(body, dict) else body).encode("utf-8")
    return HTTPError(
        url="https://release-admin.uniclipboard.app/api/releases/register",
        code=code,
        msg=f"HTTP {code}",
        hdrs=headers or {},
        fp=io.BytesIO(raw),
    )


def create_ios_fixture(root: Path, version: str = "2.0.0", build_number: int = 178):
    source_root = root / "ios-source"
    changelogs = source_root / "release/changelogs/ios"
    changelogs.mkdir(parents=True)
    subprocess.run(["git", "init", "--quiet"], cwd=source_root, check=True)
    metadata = source_root / "release/products.toml"
    bundle_id = "app.uniclipboard.UniClipboard"
    metadata.write_text(
        "schema = 1\n"
        "[products.ios]\n"
        f'version = "{version}"\n'
        f"build_number = {build_number}\n"
        'targets = ["ios-arm64"]\n'
        f'application_id = "{bundle_id}"\n'
        "legacy_build_floor = 100\n",
        encoding="utf-8",
    )
    header = f"## v{version}-build.{build_number} (ios) - 2026-08-20\n\n"
    en = changelogs / f"v{version}-build.{build_number}.md"
    zh = changelogs / f"v{version}-build.{build_number}.zh.md"
    en.write_text(header + "### Features\n\n- TestFlight sync improvements.\n", encoding="utf-8")
    zh.write_text(header + "### 新功能\n\n- 优化 TestFlight 同步体验。\n", encoding="utf-8")
    source_sha = commit_fixture_source(source_root, "Prepare iOS release")
    # Uncommitted decoy must never leak into FlareRelease notes.
    zh.write_text(header + "- Uncommitted decoy.\n", encoding="utf-8")

    ipa = root / "UniClipboard.ipa"
    with zipfile.ZipFile(ipa, "w") as archive:
        entry = zipfile.ZipInfo("Payload/UniClipboard.app/Info.plist")
        archive.writestr(
            entry,
            plistlib.dumps(
                {
                    "CFBundleIdentifier": bundle_id,
                    "CFBundleShortVersionString": version,
                    "CFBundleVersion": str(build_number),
                }
            ),
        )
    candidate_path = root / "candidate.json"
    mobile.candidate(
        "ios",
        ipa,
        candidate_path,
        metadata_path=metadata,
        source_sha=source_sha,
        published_at="2026-08-20T08:00:00.000Z",
        fixture=True,
    )
    data = json.loads(candidate_path.read_text(encoding="utf-8"))
    data["source_clean"] = True
    candidate_path.write_text(json.dumps(data), encoding="utf-8")
    return source_root, candidate_path, source_sha


class RegistrationPayloadTests(unittest.TestCase):
    def setUp(self):
        self.candidate = {
            "product": "ios",
            "version": "2.0.0",
            "build_number": 178,
            "source_sha": "a" * 40,
            "published_at": "2026-08-20T08:00:00.000Z",
        }
        self.notes = {
            "en": "Features\n\n- TestFlight sync improvements.",
            "zh": "新功能\n\n- 优化 TestFlight 同步体验。",
        }

    def test_alpha_and_stable_payload_contract(self):
        alpha = ios_release.registration_body(
            self.candidate,
            self.notes,
            "2026-08-20T08:00:00.000Z",
            "alpha",
            "github-actions:UniClipboard/UniClipboard:123456",
        )
        self.assertEqual(
            alpha,
            {
                "product": "ios",
                "version": "2.0.0",
                "buildNumber": "178",
                "tagName": "ios/v2.0.0-build.178",
                "prerelease": True,
                "publishedAt": "2026-08-20T08:00:00.000Z",
                "source": "github-actions:UniClipboard/UniClipboard:123456",
                "notes": self.notes,
            },
        )
        self.assertNotIn("artifacts", alpha)

        stable = ios_release.registration_body(
            self.candidate,
            self.notes,
            "2026-08-20T08:00:00+08:00",
            "stable",
            "github-actions:UniClipboard/UniClipboard:123456",
        )
        self.assertFalse(stable["prerelease"])
        self.assertNotIn("artifacts", stable)

    def test_rejects_invalid_fields(self):
        cases = [
            ({**self.candidate, "product": "android"}, self.notes, "2026-08-20T08:00:00Z", "alpha", "src"),
            ({**self.candidate, "version": "2.0.0-alpha.1"}, self.notes, "2026-08-20T08:00:00Z", "alpha", "src"),
            ({**self.candidate, "version": "02.0.0"}, self.notes, "2026-08-20T08:00:00Z", "alpha", "src"),
            ({**self.candidate, "build_number": 0}, self.notes, "2026-08-20T08:00:00Z", "alpha", "src"),
            ({**self.candidate, "build_number": "178"}, self.notes, "2026-08-20T08:00:00Z", "alpha", "src"),
            ({**self.candidate, "build_number": 1000000000}, self.notes, "2026-08-20T08:00:00Z", "alpha", "src"),
            (self.candidate, self.notes, "2026-08-20T08:00:00", "alpha", "src"),
            (self.candidate, self.notes, "", "alpha", "src"),
            (self.candidate, self.notes, "2026-08-20T08:00:00Z", "beta", "src"),
            (self.candidate, self.notes, "2026-08-20T08:00:00Z", "alpha", "   "),
            (self.candidate, {"en": "Only English"}, "2026-08-20T08:00:00Z", "alpha", "src"),
            (self.candidate, {"en": "Hello", "zh": "   "}, "2026-08-20T08:00:00Z", "alpha", "src"),
        ]
        for candidate, notes, published_at, channel, source in cases:
            with self.subTest(candidate=candidate, notes=notes, published_at=published_at, channel=channel, source=source):
                with self.assertRaises(ValueError):
                    ios_release.registration_body(candidate, notes, published_at, channel, source)

    def test_resolve_registration_source_precedence(self):
        original_run_id = os.environ.get("GITHUB_RUN_ID")
        original_repo = os.environ.get("GITHUB_REPOSITORY")
        try:
            os.environ["GITHUB_RUN_ID"] = "98765"
            os.environ["GITHUB_REPOSITORY"] = "UniClipboard/UniClipboard"
            self.assertEqual(
                ios_release.resolve_registration_source(self.candidate, "custom-source"),
                "custom-source",
            )
            self.assertEqual(
                ios_release.resolve_registration_source(self.candidate, ""),
                "github-actions:UniClipboard/UniClipboard:98765",
            )
            os.environ.pop("GITHUB_RUN_ID", None)
            self.assertEqual(
                ios_release.resolve_registration_source(self.candidate, ""),
                self.candidate["source_sha"],
            )
        finally:
            if original_run_id is None:
                os.environ.pop("GITHUB_RUN_ID", None)
            else:
                os.environ["GITHUB_RUN_ID"] = original_run_id
            if original_repo is None:
                os.environ.pop("GITHUB_REPOSITORY", None)
            else:
                os.environ["GITHUB_REPOSITORY"] = original_repo


class RetryLogicTests(unittest.TestCase):
    def setUp(self):
        self.payload = {
            "product": "ios",
            "version": "2.0.0",
            "buildNumber": "178",
            "tagName": "ios/v2.0.0-build.178",
            "prerelease": True,
            "publishedAt": "2026-08-20T08:00:00.000Z",
            "source": "github-actions:UniClipboard/UniClipboard:42",
            "notes": {"en": "English", "zh": "中文"},
        }

    def test_error_classification(self):
        self.assertTrue(
            ios_release.is_retryable_registration_http_error(
                422, "Expected exactly one TestFlight build for 2.0.0 (178), found 0"
            )
        )
        self.assertTrue(
            ios_release.is_retryable_registration_http_error(
                400, "Expected exactly one TestFlight build for 2.0.0 (178); found 0"
            )
        )
        self.assertTrue(
            ios_release.is_retryable_registration_http_error(
                404, "Expected exactly one TestFlight build matching 2.0.0/178, found 0"
            )
        )
        self.assertTrue(ios_release.is_retryable_registration_http_error(429, "rate limited"))
        self.assertTrue(ios_release.is_retryable_registration_http_error(502, "upstream bad gateway"))
        self.assertTrue(ios_release.is_retryable_registration_http_error(503, "temporarily unavailable"))

        # Fail-fast cases.
        self.assertFalse(ios_release.is_retryable_registration_http_error(401, "unauthorized"))
        self.assertFalse(ios_release.is_retryable_registration_http_error(403, "forbidden"))
        self.assertFalse(
            ios_release.is_retryable_registration_http_error(500, "TestFlight integration is not configured")
        )
        self.assertFalse(
            ios_release.is_retryable_registration_http_error(503, "TestFlight integration is not configured")
        )
        self.assertFalse(
            ios_release.is_retryable_registration_http_error(400, "TestFlight integration is not configured")
        )
        self.assertFalse(
            ios_release.is_retryable_registration_http_error(
                422, "Expected exactly one TestFlight build for 2.0.0 (178), found 2"
            )
        )
        self.assertFalse(
            ios_release.is_retryable_registration_http_error(422, "TestFlight build is expired")
        )
        self.assertFalse(ios_release.is_retryable_registration_http_error(302, "redirect"))
        self.assertFalse(ios_release.is_retryable_registration_http_error(409, "conflict"))

    def test_retries_transient_testflight_found_zero_429_5xx_and_network(self):
        responses = [
            make_http_error(422, {"error": "Expected exactly one TestFlight build for 2.0.0 (178), found 0"}),
            make_http_error(429, {"error": "rate limit"}, headers={"Retry-After": "12"}),
            make_http_error(503, {"error": "upstream unavailable"}),
            URLError("temporary dns failure"),
            {"data": {"id": "ios/2.0.0/build.178", "status": "ready"}},
        ]
        sleeps: list[float] = []
        now = [0.0]

        def fake_sleep(seconds: float):
            sleeps.append(seconds)
            now[0] += seconds

        def fake_request(base, path, body=None, access=False):
            self.assertEqual(path, "/api/releases/register")
            self.assertTrue(access)
            item = responses.pop(0)
            if isinstance(item, Exception):
                raise item
            return item

        data, attempts = ios_release.submit_registration(
            "https://release-admin.uniclipboard.app",
            self.payload,
            max_attempts=6,
            max_wait_seconds=120.0,
            initial_delay_seconds=5.0,
            max_delay_seconds=30.0,
            request_fn=fake_request,
            sleep_fn=fake_sleep,
            monotonic_fn=lambda: now[0],
        )
        self.assertEqual(data, {"id": "ios/2.0.0/build.178", "status": "ready"})
        self.assertEqual(attempts, 5)
        self.assertEqual(sleeps, [5.0, 12.0, 20.0, 30.0])

    def test_fails_fast_on_auth_and_unconfigured_errors(self):
        for code, detail in (
            (401, {"error": "Unauthorized"}),
            (403, {"error": "Forbidden"}),
            (500, {"error": "TestFlight integration is not configured"}),
            (400, {"error": "TestFlight integration is not configured"}),
            (422, {"error": "TestFlight build is expired"}),
        ):
            with self.subTest(code=code, detail=detail):
                calls = 0
                sleeps = []

                def fake_request(base, path, body=None, access=False):
                    nonlocal calls
                    calls += 1
                    raise make_http_error(code, detail)

                with self.assertRaises(ios_release.RegistrationError) as ctx:
                    ios_release.submit_registration(
                        "https://release-admin.uniclipboard.app",
                        self.payload,
                        max_attempts=5,
                        max_wait_seconds=60.0,
                        initial_delay_seconds=5.0,
                        max_delay_seconds=30.0,
                        request_fn=fake_request,
                        sleep_fn=sleeps.append,
                    )
                self.assertTrue(ctx.exception.permanent)
                self.assertEqual(ctx.exception.attempts, 1)
                self.assertEqual(ctx.exception.status_code, code)
                self.assertEqual(calls, 1)
                self.assertEqual(sleeps, [])

    def test_stops_when_max_wait_budget_exhausted(self):
        now = [0.0]
        sleeps = []

        def fake_sleep(seconds: float):
            sleeps.append(seconds)
            now[0] += seconds

        def fake_request(base, path, body=None, access=False):
            raise make_http_error(
                422, {"error": "Expected exactly one TestFlight build for 2.0.0 (178), found 0"}
            )

        with self.assertRaises(ios_release.RegistrationError) as ctx:
            ios_release.submit_registration(
                "https://release-admin.uniclipboard.app",
                self.payload,
                max_attempts=10,
                max_wait_seconds=12.0,
                initial_delay_seconds=5.0,
                max_delay_seconds=30.0,
                request_fn=fake_request,
                sleep_fn=fake_sleep,
                monotonic_fn=lambda: now[0],
            )
        self.assertFalse(ctx.exception.permanent)
        self.assertEqual(ctx.exception.attempts, 3)
        self.assertEqual(sleeps, [5.0, 7.0])


class LoopbackCliRegistrationTests(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="unic-ios-flarerelease-test-"))
        self.source_root, self.candidate, self.source_sha = create_ios_fixture(self.tmp)
        self.register_calls: list[dict] = []
        self.promoted_channels: list[str] = []
        self.state = {
            "contract_products": ["desktop", "android", "ios"],
            "contract_503s": 0,
            "register_responses": [],
        }

        test_case = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def send_json(self, code, payload, extra_headers=None):
                raw = json.dumps(payload).encode("utf-8")
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                for key, value in (extra_headers or {}).items():
                    self.send_header(key, value)
                self.end_headers()
                self.wfile.write(raw)

            def do_GET(self):
                path = unquote(urlparse(self.path).path)
                if path == "/api/contract":
                    if (
                        self.headers.get("CF-Access-Client-Id") != "secret-client-id"
                        or self.headers.get("CF-Access-Client-Secret") != "secret-client-token"
                    ):
                        return self.send_json(403, {"error": "forbidden"})
                    if test_case.state["contract_503s"] > 0:
                        test_case.state["contract_503s"] -= 1
                        return self.send_json(503, {"error": "transient contract error"})
                    return self.send_json(
                        200,
                        {
                            "buildIdentity": "product-version-build-v1",
                            "products": test_case.state["contract_products"],
                            "channels": ["alpha", "stable"],
                        },
                    )
                if path == "/contract":
                    return self.send_json(
                        200,
                        {
                            "buildIdentity": "product-version-build-v1",
                            "products": test_case.state["contract_products"],
                            "channels": ["alpha", "stable"],
                        },
                    )
                return self.send_json(404, {"error": f"unhandled GET {path}"})

            def do_POST(self):
                path = unquote(urlparse(self.path).path)
                length = int(self.headers.get("Content-Length", "0"))
                raw = self.rfile.read(length)
                if path.startswith("/api/channels/") and path.endswith("/promote"):
                    test_case.promoted_channels.append(path)
                    return self.send_json(200, {"data": {}})
                if path != "/api/releases/register":
                    return self.send_json(404, {"error": f"unhandled POST {path}"})
                if (
                    self.headers.get("CF-Access-Client-Id") != "secret-client-id"
                    or self.headers.get("CF-Access-Client-Secret") != "secret-client-token"
                ):
                    return self.send_json(403, {"error": "Cloudflare Access denied"})
                payload = json.loads(raw)
                test_case.register_calls.append(payload)
                if test_case.state["register_responses"]:
                    code, body, extra = test_case.state["register_responses"].pop(0)
                    return self.send_json(code, body, extra_headers=extra)
                return self.send_json(200, {"data": {"id": "ios/2.0.0/build.178", "status": "ready"}})

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.base = f"http://127.0.0.1:{self.server.server_port}"
        self.env = {
            **os.environ,
            "CF_ACCESS_CLIENT_ID": "secret-client-id",
            "CF_ACCESS_CLIENT_SECRET": "secret-client-token",
        }

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        shutil.rmtree(self.tmp, ignore_errors=True)

    def run_register(self, receipt: Path, *, channel="alpha", env=None, extra_args=None):
        cmd = [
            sys.executable,
            "-B",
            str(ROOT / "tools/release/ios_release.py"),
            "register",
            "--candidate",
            str(self.candidate),
            "--receipt",
            str(receipt),
            "--channel",
            channel,
            "--admin",
            self.base,
            "--public",
            self.base,
            "--source-root",
            str(self.source_root),
            "--source",
            "github-actions:UniClipboard/UniClipboard:99999",
            "--initial-delay-seconds",
            "0",
            "--max-delay-seconds",
            "0",
            "--max-attempts",
            "5",
            "--fixture",
            *(extra_args or []),
        ]
        return subprocess.run(cmd, capture_output=True, text=True, env=env or self.env, timeout=30)

    def test_register_retries_found_zero_and_succeeds_without_promoting(self):
        self.state["contract_503s"] = 1
        self.state["register_responses"] = [
            (422, {"error": "Expected exactly one TestFlight build for 2.0.0 (178), found 0"}, None),
            (502, {"error": "App Store Connect gateway timeout"}, None),
            (200, {"data": {"id": "ios/2.0.0/build.178", "status": "ready"}}, None),
        ]
        receipt = self.tmp / "receipt.json"
        result = self.run_register(receipt, channel="alpha")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(self.register_calls), 3)
        self.assertEqual(self.promoted_channels, [])

        payload = self.register_calls[-1]
        self.assertEqual(
            payload,
            {
                "product": "ios",
                "version": "2.0.0",
                "buildNumber": "178",
                "tagName": "ios/v2.0.0-build.178",
                "prerelease": True,
                "publishedAt": "2026-08-20T08:00:00.000Z",
                "source": "github-actions:UniClipboard/UniClipboard:99999",
                "notes": {
                    "en": "Features\n\n- TestFlight sync improvements.",
                    "zh": "新功能\n\n- 优化 TestFlight 同步体验。",
                },
            },
        )
        self.assertNotIn("artifacts", payload)
        self.assertNotIn("Uncommitted decoy", payload["notes"]["zh"])

        saved = json.loads(receipt.read_text(encoding="utf-8"))
        self.assertEqual(saved["status"], "ready")
        self.assertEqual(saved["product"], "ios")
        self.assertEqual(saved["version"], "2.0.0")
        self.assertEqual(saved["build_number"], 178)
        self.assertEqual(saved["tag"], "ios/v2.0.0-build.178")
        self.assertEqual(saved["channel"], "alpha")
        self.assertTrue(saved["prerelease"])
        self.assertEqual(saved["attempts"], 3)
        self.assertFalse(saved["channel_changed"])
        self.assertEqual(saved["release"], {"id": "ios/2.0.0/build.178", "status": "ready"})
        self.assertEqual(
            saved["notes_sha256"],
            {
                "en": hashlib.sha256(payload["notes"]["en"].encode("utf-8")).hexdigest(),
                "zh": hashlib.sha256(payload["notes"]["zh"].encode("utf-8")).hexdigest(),
            },
        )

    def test_register_fails_fast_and_redacts_secrets(self):
        self.state["register_responses"] = [
            (
                503,
                {"error": "TestFlight integration is not configured (leaked secret-client-token)"},
                None,
            )
        ]
        receipt = self.tmp / "failed-receipt.json"
        result = self.run_register(receipt, channel="stable")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(len(self.register_calls), 1)
        self.assertIn("TestFlight integration is not configured", result.stderr)
        self.assertNotIn("secret-client-token", result.stderr)
        self.assertNotIn("secret-client-id", result.stderr)

        saved = json.loads(receipt.read_text(encoding="utf-8"))
        self.assertEqual(saved["status"], "failed")
        self.assertTrue(saved["permanent"])
        self.assertEqual(saved["attempts"], 1)
        self.assertEqual(saved["status_code"], 503)

    def test_register_fails_fast_on_403_auth_error(self):
        bad_env = {
            **self.env,
            "CF_ACCESS_CLIENT_SECRET": "wrong-secret",
        }
        receipt = self.tmp / "auth-failed.json"
        result = self.run_register(receipt, env=bad_env)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(len(self.register_calls), 0)
        self.assertIn("HTTP 403", result.stderr)
        self.assertNotIn("wrong-secret", result.stderr)
        saved = json.loads(receipt.read_text(encoding="utf-8"))
        self.assertEqual(saved["status"], "failed")
        self.assertTrue(saved["permanent"])
        self.assertEqual(saved["status_code"], 403)


class IosWorkflowWiringTests(unittest.TestCase):
    def test_retry_uses_only_the_signed_build(self):
        jobs = load_yaml(IOS_WORKFLOW)["jobs"]
        build, upload = jobs["build"], jobs["upload"]
        names = [s.get("name") for s in build["steps"]]
        self.assertLess(names.index("Preflight signing and transport"), names.index("Build iOS bindings"))
        self.assertNotIn("Upload to App Store Connect (TestFlight)", names)
        self.assertEqual(upload["environment"], "mobile-ios")
        self.assertEqual(set(upload["needs"]), {"build", "release-gate"})
        self.assertIn("upload", jobs["testflight-notes"]["needs"])
        self.assertNotIn("xcodebuild", str(upload))
        self.assertNotIn("IOS_DISTRIBUTION_P12", str(upload))
        self.assertIn("iosupload", upload["runs-on"])
        for job in (upload, jobs["deliver"]):
            download, = [step for step in job["steps"] if "download-artifact" in step.get("uses", "")]
            self.assertEqual(download["with"]["artifact-ids"], "${{ needs.build.outputs.artifact_id }}")
            self.assertNotIn("run-id", download["with"])
        steps = {step.get("name"): step for step in upload["steps"]}
        send = "Upload to App Store Connect (TestFlight)"
        self.assertIn("--upload-app", steps[send]["run"])
        self.assertIn("check-build", steps["Preflight upload guest and Apple build slot"]["run"])
        self.assertLess(list(steps).index("Check previous TestFlight attempts"), list(steps).index(send))
        script = steps["Verify signed candidate"]["run"]
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            source, candidate, sha = create_ios_fixture(root)
            package = source / "dist/candidate"
            package.mkdir(parents=True)
            for name in ("candidate.json", "UniClipboard.ipa"):
                shutil.copy(root / name, package)
            (package / "dSYMs.zip").write_bytes(b"symbols")
            sums = package / "SHA256SUMS"
            sums.write_text("".join(hashlib.sha256((package / name).read_bytes()).hexdigest() + "  " + name + "\n"
                                    for name in ("UniClipboard.ipa", "dSYMs.zip", "candidate.json")))
            saved = root / "saved"
            shutil.copytree(package, saved)
            digest = hashlib.sha256(sums.read_bytes()).hexdigest()

            def verify(source_sha=sha, expected=digest):
                env = dict(os.environ, SOURCE_SHA=source_sha, SUMS_SHA256=expected,
                           PYTHONPATH=str(ROOT / "tools/release"))
                return subprocess.run(["bash", "-eo", "pipefail", "-c", script], cwd=source, env=env,
                                      capture_output=True, timeout=30).returncode

            self.assertEqual(verify(), 0)
            # Replay the actual Bash guard with local GitHub job-history responses.
            guard = steps["Check previous TestFlight attempts"]["run"]
            history = root / "repos/fixture/actions/runs/22/attempts"
            env = dict(os.environ, GH_TOKEN="fixture", GITHUB_API_URL=root.as_uri(),
                       GITHUB_OUTPUT=str(root / "output"), ARTIFACT_ID="77", BUILD_ATTEMPT="1", CONFIRMED_ABSENT="",
                       GITHUB_REPOSITORY="fixture", GITHUB_RUN_ID="22", GITHUB_RUN_ATTEMPT="3")

            def resume():
                return subprocess.run(["bash", "-eo", "pipefail", "-c", guard], cwd=source, env=env,
                                      capture_output=True, timeout=20).returncode

            def attempt(number, result):
                path = history / str(number) / "jobs"
                path.parent.mkdir(parents=True, exist_ok=True)
                job = {"name": "upload", "status": "completed", "steps": [{"name": send, "conclusion": result}]}
                path.write_text(json.dumps({"total_count": 1, "jobs": [job]}))

            markers = root / "repos/fixture/actions/artifacts"
            markers.parent.mkdir(parents=True)
            markers.write_text(json.dumps({"total_count": 0, "artifacts": []}))
            attempt(1, "skipped")
            self.assertNotEqual(resume(), 0)  # Missing attempt history.
            attempt(2, "skipped")
            self.assertEqual(resume(), 0)
            env["GITHUB_RUN_ATTEMPT"] = "1"
            def marker(run):
                markers.write_text(json.dumps({"total_count": 1, "artifacts": [{"workflow_run": {"id": run}}]}))
            marker(19)
            self.assertNotEqual(resume(), 0)
            marker(22)
            env["GITHUB_RUN_ATTEMPT"] = "3"
            self.assertEqual(resume(), 0)
            for result in ("cancelled", "failure", "success", None):
                attempt(1, result)
                self.assertNotEqual(resume(), 0)  # A delayed Apple listing cannot prove absence.
            attempt(1, "failure")
            for token in ("21:1:77", "22:2:77", "22:1:78"):
                env["CONFIRMED_ABSENT"] = token
                self.assertNotEqual(resume(), 0)
            env["CONFIRMED_ABSENT"] = "22:1:77"
            self.assertEqual(resume(), 0)
            env["BUILD_ATTEMPT"] = "2"
            self.assertNotEqual(resume(), 0)  # Rebuilding invalidates reconciliation.
            env["BUILD_ATTEMPT"] = "1"
            attempt(1, "success")
            self.assertNotEqual(resume(), 0)
            shutil.rmtree(package)
            self.assertNotEqual(verify(), 0)
            shutil.copytree(saved, package)
            self.assertEqual(verify(), 0)
            self.assertNotEqual(verify("0" * 40), 0)
            self.assertNotEqual(verify(expected=""), 0)
            self.assertNotEqual(verify(expected="0" * 64), 0)
            (package / "UniClipboard.ipa").write_bytes(b"wrong build")
            self.assertNotEqual(verify(), 0)
            sums.write_text("")
            self.assertNotEqual(verify(), 0)


    def test_release_ios_workflow_wires_flarerelease_registration(self):
        workflow = load_yaml(IOS_WORKFLOW)
        deliver = workflow["jobs"]["deliver"]
        self.assertEqual(deliver["needs"], ["build", "testflight-notes"])
        self.assertEqual(deliver["environment"], "Production")

        steps = deliver["steps"]
        step_names = [step.get("name") for step in steps]
        self.assertIn("Register iOS build with FlareRelease", step_names)
        self.assertIn("Publish signed IPA", step_names)
        register_idx = step_names.index("Register iOS build with FlareRelease")
        publish_idx = step_names.index("Publish signed IPA")
        self.assertLess(register_idx, publish_idx)

        register_step = steps[register_idx]
        env = register_step["env"]
        self.assertEqual(env["CF_ACCESS_CLIENT_ID"], "${{ secrets.FLARE_RELEASE_ACCESS_CLIENT_ID }}")
        self.assertEqual(env["CF_ACCESS_CLIENT_SECRET"], "${{ secrets.FLARE_RELEASE_ACCESS_CLIENT_SECRET }}")
        self.assertIn("vars.FLARE_RELEASE_ADMIN_URL", env["RELEASE_ADMIN"])
        self.assertIn("https://release-admin.uniclipboard.app", env["RELEASE_ADMIN"])
        self.assertEqual(env["CHANNEL"], "${{ inputs.channel }}")
        self.assertEqual(env["RELEASE_SOURCE"], "github-actions:${{ github.repository }}:${{ github.run_id }}")
        self.assertIn("tools/release/ios_release.py register", register_step["run"])
        self.assertIn("dist/flarerelease-receipt.json", register_step["run"])

        # Do not auto-promote iOS channels.
        raw_workflow = IOS_WORKFLOW.read_text(encoding="utf-8")
        self.assertNotIn("/promote", raw_workflow)
        self.assertNotIn("ios/stable", raw_workflow)

        upload_step = steps[-1]
        self.assertEqual(upload_step.get("uses"), "actions/upload-artifact@v4")
        self.assertEqual(upload_step.get("if"), "always()")
        self.assertIn("dist/flarerelease-receipt.json", upload_step["with"]["path"])
        self.assertIn("dist/github-receipt.json", upload_step["with"]["path"])

    def test_release_checks_runs_ios_flarerelease_tests(self):
        workflow = load_yaml(RELEASE_CHECKS_WORKFLOW)
        on_block = workflow.get("on", workflow.get(True))
        for event in ("pull_request", "push"):
            self.assertIn("e2e/release/ios_flarerelease_test.py", on_block[event]["paths"])
        steps_run = "\n".join(
            step.get("run", "") for step in workflow["jobs"]["release-metadata-and-tooling"]["steps"]
        )
        self.assertIn("e2e/release/ios_flarerelease_test.py", steps_run)


if __name__ == "__main__":
    unittest.main()
