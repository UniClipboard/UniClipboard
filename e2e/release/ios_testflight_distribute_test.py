#!/usr/bin/env python3
"""Exercise TestFlight Beta group distribution and single-active-review handling via a loopback ASC API."""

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
BUNDLE_ID = "app.uniclipboard.UniClipboard"
VERSION = "3.2.0"
BUILD = 250


def make_build(identifier, number, train_id, submission_id=None, state="VALID"):
    rels = {
        "preReleaseVersion": {"data": {"type": "preReleaseVersions", "id": train_id}},
    }
    if submission_id is not None:
        rels["betaAppReviewSubmission"] = {
            "data": {"type": "betaAppReviewSubmissions", "id": submission_id}
        }
    return {
        "type": "builds",
        "id": identifier,
        "attributes": {"version": str(number), "processingState": state},
        "relationships": rels,
    }


def make_train(identifier, version, platform="IOS"):
    return {
        "type": "preReleaseVersions",
        "id": identifier,
        "attributes": {"version": version, "platform": platform},
    }


def make_submission(identifier, review_state):
    return {
        "type": "betaAppReviewSubmissions",
        "id": identifier,
        "attributes": {"betaReviewState": review_state},
    }


class TestFlightDistributeE2ETest(unittest.TestCase):
    def setUp(self):
        self.tempdir = tempfile.TemporaryDirectory(prefix="unic-tf-dist-e2e-")
        self.root = Path(self.tempdir.name)
        release = self.root / "release"
        release.mkdir(parents=True)
        (release / "products.toml").write_text(
            f'schema = 1\n[products.ios]\nversion = "{VERSION}"\n'
            f'build_number = {BUILD}\napplication_id = "{BUNDLE_ID}"\n'
            'targets = ["ios-arm64"]\nlegacy_build_floor = 204\n',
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
            "attached_groups": set(),
            "external_state": "READY_FOR_BETA_SUBMISSION",
            "active_builds": [],
            "approved_builds": [],
            "race_409_build": None,
            "submissions_posted": [],
            "groups_posted": [],
        }
        self.beta_groups = [
            {"id": "grp-internal", "type": "betaGroups", "attributes": {"name": "Internal Team", "isInternalGroup": True}},
            {"id": "grp-external", "type": "betaGroups", "attributes": {"name": "Public Beta", "isInternalGroup": False}},
            {"id": "grp-external-2", "type": "betaGroups", "attributes": {"name": "Public Beta 2", "isInternalGroup": False}},
        ]

        state = self.state
        beta_groups = self.beta_groups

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
                path, query = parsed.path, parse_qs(parsed.query)
                if path == "/v1/apps":
                    return self.respond(200, {"data": [{"id": "app-1", "attributes": {"bundleId": BUNDLE_ID}}]})
                if path == "/v1/betaGroups":
                    if query.get("filter[builds]") == ["ios-build"]:
                        attached = [g for g in beta_groups if g["id"] in state["attached_groups"]]
                        return self.respond(200, {"data": attached})
                    if query.get("filter[app]") == ["app-1"]:
                        return self.respond(200, {"data": beta_groups})
                    return self.respond(400, {"errors": [{"status": "400", "detail": f"unexpected betaGroups filter: {query}"}]})
                if path == "/v1/builds/ios-build/betaGroups":
                    return self.respond(403, {"errors": [{"status": "403", "detail": "GET /v1/builds/{id}/betaGroups is forbidden"}]})
                if path == "/v1/builds/ios-build/buildBetaDetail":
                    return self.respond(
                        200,
                        {"data": {"id": "detail-1", "type": "buildBetaDetails", "attributes": {"externalBuildState": state["external_state"]}}},
                    )
                if path == "/v1/builds":
                    review_filter = query.get("filter[betaAppReviewSubmission.betaReviewState]", [""])[0]
                    if review_filter == "WAITING_FOR_REVIEW,IN_REVIEW":
                        rows, inc = [], []
                        for item in state["active_builds"]:
                            rows.append(make_build(item["id"], item["build_number"], item["train_id"], item["sub_id"]))
                            inc.append(make_train(item["train_id"], item["version"], item.get("platform", "IOS")))
                            inc.append(make_submission(item["sub_id"], item["review_state"]))
                        return self.respond(200, {"data": rows, "included": inc})
                    if review_filter == "APPROVED":
                        rows, inc = [], []
                        for item in state["approved_builds"]:
                            rows.append(make_build(item["id"], item["build_number"], item["train_id"], item["sub_id"]))
                            inc.append(make_train(item["train_id"], item["version"], item.get("platform", "IOS")))
                            inc.append(make_submission(item["sub_id"], "APPROVED"))
                        return self.respond(200, {"data": rows, "included": inc})
                    return self.respond(
                        200,
                        {
                            "data": [make_build("ios-build", BUILD, "train-320")],
                            "included": [make_train("train-320", VERSION, "IOS")],
                        },
                    )
                self.respond(404, {"errors": [{"status": "404", "detail": path}]})

            def do_POST(self):
                self.check_auth()
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                if self.path == "/v1/builds/ios-build/relationships/betaGroups":
                    gids = [item["id"] for item in body["data"]]
                    state["groups_posted"].append(gids)
                    attached_on_422 = state.pop("attached_on_422", None)
                    if attached_on_422 is not None:
                        state["attached_groups"].update(attached_on_422)
                        return self.respond(422, {"errors": [{"status": "422"}]})
                    state["attached_groups"].update(gids)
                    return self.respond(204)
                if self.path == "/v1/betaAppReviewSubmissions":
                    build_id = body["data"]["relationships"]["build"]["data"]["id"]
                    state["submissions_posted"].append(build_id)
                    if state["race_409_build"] is not None:
                        state["active_builds"].append(state["race_409_build"])
                        return self.respond(409, {"errors": [{"status": "409", "code": "ENTITY_ERROR.RELATIONSHIP.INVALID"}]})
                    state["external_state"] = "WAITING_FOR_BETA_REVIEW"
                    state["active_builds"].append({
                        "id": build_id,
                        "version": VERSION,
                        "build_number": str(BUILD),
                        "train_id": "train-320",
                        "sub_id": "sub-new",
                        "review_state": "WAITING_FOR_REVIEW",
                    })
                    return self.respond(
                        201,
                        {"data": {"id": "sub-new", "type": "betaAppReviewSubmissions", "attributes": {"betaReviewState": "WAITING_FOR_REVIEW"}}},
                    )
                self.respond(404, {"errors": [{"status": "404", "detail": self.path}]})

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), ASCHandler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.tempdir.cleanup()

    def run_cli(self, beta_groups, *, build_id="ios-build", expect_error=None):
        receipt_path = self.root / f"receipt-{len(self.state['requests'])}.json"
        cmd = [
            sys.executable, "-B", str(ROOT / "tools/release/ios_profiles.py"),
            "testflight-distribute",
            "--key-id", "fixture-key",
            "--issuer-id", "fixture-issuer",
            "--key-path", str(self.key),
            "--repo-root", str(self.root),
            "--api-base", f"http://127.0.0.1:{self.server.server_port}",
            "--wait-seconds", "0",
            "--beta-groups", beta_groups,
            "--receipt", str(receipt_path),
        ]
        if build_id:
            cmd.extend(["--build-id", build_id])
        result = subprocess.run(cmd, capture_output=True, text=True, timeout=15)
        if expect_error is not None:
            self.assertNotEqual(result.returncode, 0, result.stdout)
            self.assertIn(expect_error, result.stderr)
            self.assertFalse(receipt_path.exists())
            return None
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(receipt_path.read_text(encoding="utf-8"))

    def test_empty_beta_groups_skips_without_api_calls(self):
        receipt = self.run_cli("   ")
        self.assertEqual(receipt["status"], "skipped")
        self.assertEqual(receipt["reason"], "no_beta_groups_configured")
        self.assertEqual(self.state["requests"], [])

    def test_unknown_beta_group_fails_fast(self):
        self.run_cli("Nonexistent Group", expect_error="not found in App Store Connect")
        self.assertEqual(self.state["groups_posted"], [])
        self.assertEqual(self.state["submissions_posted"], [])

    def test_first_build_attaches_group_and_submits_review_idempotently(self):
        receipt = self.run_cli("Public Beta", build_id="")
        self.assertEqual(receipt["status"], "waiting_for_review")
        self.assertEqual(receipt["review_status"], "submitted")
        self.assertEqual(receipt["beta_app_review_submission_id"], "sub-new")
        self.assertEqual(receipt["beta_review_state"], "WAITING_FOR_REVIEW")
        self.assertEqual(self.state["groups_posted"], [["grp-external"]])
        self.assertEqual(self.state["submissions_posted"], ["ios-build"])

        # Idempotent retry while the same build is already waiting for review.
        retry = self.run_cli("Public Beta")
        self.assertEqual(retry["status"], "waiting_for_review")
        self.assertEqual(retry["review_status"], "already_in_review")
        self.assertEqual(self.state["groups_posted"], [["grp-external"]])
        self.assertEqual(self.state["submissions_posted"], ["ios-build"])

    def test_another_build_in_review_defers_external_submission_cleanly(self):
        self.state["active_builds"].append({
            "id": "older-build",
            "version": VERSION,
            "build_number": "249",
            "train_id": "train-320",
            "sub_id": "sub-older",
            "review_state": "WAITING_FOR_REVIEW",
        })
        receipt = self.run_cli("Internal Team, Public Beta")
        self.assertEqual(receipt["status"], "deferred_active_review")
        self.assertEqual(receipt["review_status"], "blocked_by_active_review")
        self.assertEqual(receipt["blocking_review_build"]["build_number"], "249")
        self.assertEqual(receipt["blocking_review_build"]["review_state"], "WAITING_FOR_REVIEW")
        # Internal group still attached; external group and review submission deferred.
        self.assertEqual(self.state["groups_posted"], [["grp-internal"]])
        self.assertEqual(self.state["submissions_posted"], [])
        self.assertEqual(receipt["attached_beta_group_ids"], ["grp-internal"])

    def test_same_version_approval_does_not_activate_an_unsubmitted_build(self):
        # An older approved build does not make this build available to external testers.
        self.state["approved_builds"].append({
            "id": "approved-320-build",
            "version": VERSION,
            "build_number": "248",
            "train_id": "train-320",
            "sub_id": "sub-248",
        })
        receipt = self.run_cli("Internal Team, Public Beta, Public Beta 2")
        self.assertEqual(receipt["status"], "waiting_for_review")
        self.assertEqual(receipt["review_status"], "submitted")
        self.assertEqual(self.state["groups_posted"], [["grp-internal"], ["grp-external", "grp-external-2"]])
        self.assertEqual(self.state["submissions_posted"], ["ios-build"])

    def test_409_race_condition_defers_cleanly(self):
        self.state["race_409_build"] = {
            "id": "raced-build",
            "version": VERSION,
            "build_number": "249",
            "train_id": "train-320",
            "sub_id": "sub-raced",
            "review_state": "IN_REVIEW",
        }
        receipt = self.run_cli("Public Beta")
        self.assertEqual(receipt["status"], "deferred_active_review")
        self.assertEqual(receipt["review_status"], "blocked_by_active_review")
        self.assertEqual(receipt["blocking_review_build"]["id"], "raced-build")

    def test_422_with_internal_group_present_continues_distribution(self):
        # The group becomes visible after the initial read and the attach returns 422.
        self.state["attached_on_422"] = ["grp-internal"]
        receipt = self.run_cli("Internal Team, Public Beta, Public Beta 2")
        self.assertEqual(receipt["status"], "waiting_for_review")
        self.assertEqual(receipt["review_status"], "submitted")
        self.assertEqual(
            receipt["attached_beta_group_ids"],
            ["grp-external", "grp-external-2", "grp-internal"],
        )
        self.assertEqual(
            receipt["newly_attached_beta_group_ids"], ["grp-external", "grp-external-2"]
        )
        self.assertEqual(self.state["groups_posted"], [["grp-internal"], ["grp-external", "grp-external-2"]])
        self.assertEqual(self.state["submissions_posted"], ["ios-build"])

    def test_422_with_internal_group_missing_fails_before_external_distribution(self):
        self.state["attached_on_422"] = []
        self.run_cli("Internal Team, Public Beta", expect_error="HTTP Error 422")
        self.assertEqual(self.state["groups_posted"], [["grp-internal"]])
        self.assertEqual(self.state["submissions_posted"], [])

    def test_internal_group_only_skips_review(self):
        receipt = self.run_cli("Internal Team")
        self.assertEqual(receipt["status"], "distributed")
        self.assertEqual(receipt["review_status"], "not_needed_internal_only")
        self.assertEqual(self.state["groups_posted"], [["grp-internal"]])
        self.assertEqual(self.state["submissions_posted"], [])


if __name__ == "__main__":
    unittest.main()
