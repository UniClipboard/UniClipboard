#!/usr/bin/env python3
"""Loopback E2E tests for iOS App Store version staging and review submission."""

from hashlib import sha256
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
import unittest
from urllib.parse import parse_qs, urlsplit

ROOT = Path(__file__).resolve().parents[2]
TOOL = ROOT / "tools/release/ios_appstore_submit.py"
BUNDLE_ID = "app.uniclipboard.UniClipboard"
VERSION = "3.2.0"
BUILD = 224
EN_BODY = "Unic 3.2 introduces one-tap Shortcuts sync.\n\nWhat's New:\n• Sync clipboard via Apple Shortcuts."
ZH_BODY = "Unic 3.2 带来全新快捷指令一键同步。\n\n【新功能】\n• 新增 Apple 快捷指令后台同步。"


class IosAppStoreSubmitE2ETest(unittest.TestCase):
    def setUp(self):
        self.tempdir = tempfile.TemporaryDirectory(prefix="unic-appstore-submit-e2e-")
        self.root = Path(self.tempdir.name)
        release = self.root / "release"
        changelogs = release / "changelogs" / "ios"
        changelogs.mkdir(parents=True)
        (release / "products.toml").write_text(
            f'schema = 1\n[products.ios]\nversion = "{VERSION}"\n'
            f'build_number = {BUILD}\napplication_id = "{BUNDLE_ID}"\n'
            'targets = ["ios-arm64"]\nlegacy_build_floor = 204\n',
            encoding="utf-8",
        )
        (changelogs / f"v{VERSION}.md").write_text(
            f"## v{VERSION} (ios-appstore) - 2026-12-04\n\n{EN_BODY}\n",
            encoding="utf-8",
        )
        (changelogs / f"v{VERSION}.zh.md").write_text(
            f"## v{VERSION} (ios-appstore) - 2026-12-04\n\n{ZH_BODY}\n",
            encoding="utf-8",
        )
        self.key = self.root / "fixture.p8"
        subprocess.run(
            ["openssl", "genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-out", self.key],
            check=True,
            capture_output=True,
        )

        self.state = {
            "requests": [],
            "writes": [],
            "version": None,
            "attached_build": None,
            "localizations": {
                "en-US": {"id": "loc-en", "type": "appStoreVersionLocalizations", "attributes": {"locale": "en-US", "whatsNew": "Old notes"}},
            },
            "review_submissions": [],
            "review_items": [],
        }
        state = self.state

        class ASCHandler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def respond(self, status, payload=None):
                self.send_response(status)
                if payload is None:
                    self.send_header("Content-Length", "0")
                    self.end_headers()
                    return
                raw = json.dumps(payload).encode("utf-8")
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def check_auth(self):
                auth = self.headers.get("Authorization", "")
                assert auth.startswith("Bearer ") and auth.count(".") == 2
                state["requests"].append((self.command, self.path))

            def do_GET(self):
                self.check_auth()
                parsed = urlsplit(self.path)
                path = parsed.path
                if path == "/v1/apps":
                    return self.respond(200, {"data": [{"id": "app-1", "attributes": {"bundleId": BUNDLE_ID}}]})
                if path == "/v1/builds":
                    return self.respond(200, {
                        "data": [{
                            "id": "build-224",
                            "type": "builds",
                            "attributes": {"version": str(BUILD), "processingState": "VALID"},
                            "relationships": {"preReleaseVersion": {"data": {"type": "preReleaseVersions", "id": "train-320"}}},
                        }],
                        "included": [{
                            "id": "train-320",
                            "type": "preReleaseVersions",
                            "attributes": {"platform": "IOS", "version": VERSION},
                        }],
                    })
                if path == "/v1/apps/app-1/appStoreVersions":
                    rows = [state["version"]] if state["version"] is not None else []
                    return self.respond(200, {"data": rows})
                if path == "/v1/appStoreVersions/ver-320/build":
                    if state["attached_build"] is None:
                        return self.respond(200, {"data": None})
                    return self.respond(200, {"data": {"id": state["attached_build"], "type": "builds"}})
                if path == "/v1/appStoreVersions/ver-320/appStoreVersionLocalizations":
                    return self.respond(200, {"data": list(state["localizations"].values())})
                if path == "/v1/apps/app-1/reviewSubmissions":
                    return self.respond(200, {"data": state["review_submissions"]})
                if path.startswith("/v1/reviewSubmissions/") and path.endswith("/items"):
                    return self.respond(200, {"data": state["review_items"]})
                self.respond(404, {"errors": [{"status": "404", "detail": path}]})

            def do_POST(self):
                self.check_auth()
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))["data"]
                if self.path == "/v1/appStoreVersions":
                    state["writes"].append("POST appStoreVersions")
                    state["version"] = {
                        "id": "ver-320",
                        "type": "appStoreVersions",
                        "attributes": {
                            "platform": body["attributes"]["platform"],
                            "versionString": body["attributes"]["versionString"],
                            "releaseType": body["attributes"]["releaseType"],
                            "appStoreState": "PREPARE_FOR_SUBMISSION",
                        },
                    }
                    return self.respond(201, {"data": state["version"]})
                if self.path == "/v1/appStoreVersionLocalizations":
                    locale = body["attributes"]["locale"]
                    state["writes"].append(f"POST loc {locale}")
                    loc = {"id": f"loc-{locale}", "type": "appStoreVersionLocalizations", "attributes": body["attributes"]}
                    state["localizations"][locale] = loc
                    return self.respond(201, {"data": loc})
                if self.path == "/v1/reviewSubmissions":
                    state["writes"].append("POST reviewSubmissions")
                    sub = {"id": "sub-1", "type": "reviewSubmissions", "attributes": {"platform": "IOS", "state": "READY_FOR_REVIEW"}}
                    state["review_submissions"].append(sub)
                    return self.respond(201, {"data": sub})
                if self.path == "/v1/reviewSubmissionItems":
                    state["writes"].append("POST reviewSubmissionItems")
                    item = {"id": "item-1", "type": "reviewSubmissionItems", "relationships": body["relationships"]}
                    state["review_items"].append(item)
                    return self.respond(201, {"data": item})
                self.respond(404, {"errors": [{"status": "404", "detail": self.path}]})

            def do_PATCH(self):
                self.check_auth()
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))["data"]
                if self.path == "/v1/appStoreVersions/ver-320":
                    state["writes"].append("PATCH appStoreVersions")
                    state["version"]["attributes"].update(body["attributes"])
                    return self.respond(200, {"data": state["version"]})
                if self.path == "/v1/appStoreVersions/ver-320/relationships/build":
                    state["writes"].append("PATCH build")
                    state["attached_build"] = body["id"]
                    return self.respond(204)
                if self.path == "/v1/appStoreVersionLocalizations/loc-en":
                    state["writes"].append("PATCH loc en-US")
                    state["localizations"]["en-US"]["attributes"].update(body["attributes"])
                    return self.respond(200, {"data": state["localizations"]["en-US"]})
                if self.path == "/v1/reviewSubmissions/sub-1":
                    state["writes"].append("PATCH reviewSubmissions submitted")
                    assert body["attributes"]["submitted"] is True
                    state["review_submissions"][0]["attributes"]["state"] = "WAITING_FOR_REVIEW"
                    state["version"]["attributes"]["appStoreState"] = "WAITING_FOR_REVIEW"
                    return self.respond(200, {"data": state["review_submissions"][0]})
                self.respond(404, {"errors": [{"status": "404", "detail": self.path}]})

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), ASCHandler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.tempdir.cleanup()

    def run_cli(self, *extra_args, expect_error=None):
        receipt_path = self.root / f"receipt-{len(self.state['requests'])}.json"
        cmd = [
            sys.executable, "-B", str(TOOL),
            "--key-id", "fixture-key",
            "--issuer-id", "fixture-issuer",
            "--key-path", str(self.key),
            "--repo-root", str(self.root),
            "--api-base", f"http://127.0.0.1:{self.server.server_port}",
            "--receipt", str(receipt_path),
            *extra_args,
        ]
        result = subprocess.run(cmd, capture_output=True, text=True, timeout=15)
        if expect_error is not None:
            self.assertNotEqual(result.returncode, 0, result.stdout)
            self.assertIn(expect_error, result.stderr)
            self.assertFalse(receipt_path.exists())
            return None
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(receipt_path.read_text(encoding="utf-8"))

    def test_missing_appstore_changelog_fails_before_api_calls(self):
        (self.root / f"release/changelogs/ios/v{VERSION}.zh.md").unlink()
        self.run_cli(expect_error="missing App Store changelog file")
        self.assertEqual(self.state["requests"], [])

    def test_stage_then_submit_then_idempotent_retry(self):
        # 1) Stage without --submit: creates version, attaches build, updates en-US & creates zh-Hans.
        staged = self.run_cli("--release-type", "MANUAL")
        self.assertEqual(staged["status"], "staged")
        self.assertTrue(staged["created_version"])
        self.assertFalse(staged["submitted_for_review"])
        self.assertEqual(staged["app_store_version_id"], "ver-320")
        self.assertEqual(staged["notes_sha256"]["en-US"], sha256(EN_BODY.encode("utf-8")).hexdigest())
        self.assertEqual(staged["notes_sha256"]["zh-Hans"], sha256(ZH_BODY.encode("utf-8")).hexdigest())
        self.assertEqual(
            self.state["writes"],
            ["POST appStoreVersions", "PATCH build", "PATCH loc en-US", "POST loc zh-Hans"],
        )

        # 2) Submit with --submit and AFTER_APPROVAL: reuses version, skips redundant build/loc writes, submits review.
        submitted = self.run_cli("--release-type", "AFTER_APPROVAL", "--submit")
        self.assertEqual(submitted["status"], "submitted")
        self.assertFalse(submitted["created_version"])
        self.assertTrue(submitted["submitted_for_review"])
        self.assertEqual(submitted["review_submission_id"], "sub-1")
        self.assertEqual(submitted["review_submission_state"], "WAITING_FOR_REVIEW")
        self.assertEqual(
            self.state["writes"],
            [
                "POST appStoreVersions",
                "PATCH build",
                "PATCH loc en-US",
                "POST loc zh-Hans",
                "PATCH appStoreVersions",
                "POST reviewSubmissions",
                "POST reviewSubmissionItems",
                "PATCH reviewSubmissions submitted",
            ],
        )

        # 3) Re-running while WAITING_FOR_REVIEW with the same build is idempotent.
        again = self.run_cli("--release-type", "AFTER_APPROVAL", "--submit")
        self.assertEqual(again["status"], "already_submitted")
        self.assertEqual(len(self.state["writes"]), 8)

    def test_submitted_version_with_different_build_fails_fast(self):
        self.state["version"] = {
            "id": "ver-320",
            "type": "appStoreVersions",
            "attributes": {
                "platform": "IOS",
                "versionString": VERSION,
                "releaseType": "MANUAL",
                "appStoreState": "WAITING_FOR_REVIEW",
            },
        }
        self.state["attached_build"] = "other-build-999"
        self.run_cli("--submit", expect_error="already WAITING_FOR_REVIEW with build other-build-999")
        self.assertEqual(self.state["writes"], [])


if __name__ == "__main__":
    unittest.main()
