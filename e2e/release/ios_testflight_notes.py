#!/usr/bin/env python3
"""Exercise TestFlight notes through the production CLI and a loopback ASC API."""

import argparse
from copy import deepcopy
from hashlib import sha256
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
from urllib.parse import parse_qs, urlsplit

ROOT = Path(__file__).resolve().parents[2]
BUNDLE_ID = "app.uniclipboard.UniClipboard"
VERSION = "3.1.0"
BUILD = 250
NOTES = {
    "en-US": "Fixes\n\n- iOS share sheets import photos.",
    "zh-Hans": "修复\n\n- iOS 分享扩展可以导入照片。",
}


def train(identifier, version, platform):
    return {"type": "preReleaseVersions", "id": identifier, "attributes": {
        "version": version, "platform": platform,
    }}


def build(identifier, number, train_id, state="VALID"):
    return {
        "type": "builds",
        "id": identifier,
        "attributes": {"version": str(number), "processingState": state},
        "relationships": {"preReleaseVersion": {"data": {
            "type": "preReleaseVersions", "id": train_id,
        }}},
    }


def exercise(root, first_failure_path):
    release = root / "release"
    changelogs = release / "changelogs" / "ios"
    changelogs.mkdir(parents=True)
    (release / "products.toml").write_text(
        f'schema = 1\n[products.ios]\nversion = "{VERSION}"\n'
        f'build_number = {BUILD}\napplication_id = "{BUNDLE_ID}"\n'
        'targets = ["ios-arm64"]\nlegacy_build_floor = 204\n',
        encoding="utf-8",
    )
    heading = f"## v{VERSION}-build.{BUILD} (ios) - 2026-11-30\n\n"
    paths = dict(zip(NOTES, (
        changelogs / f"v{VERSION}-build.{BUILD}.md",
        changelogs / f"v{VERSION}-build.{BUILD}.zh.md",
    ), strict=True))
    for locale, path in paths.items():
        path.write_text(heading + "### " + NOTES[locale] + "\n", encoding="utf-8")

    key = root / "fixture.p8"
    subprocess.run(
        ["openssl", "genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-out", key],
        check=True,
    )
    requests = []
    writes = []
    localizations = {
        "en-US": {"id": "english", "attributes": {"locale": "en-US", "whatsNew": "Earlier notes"}},
        "fr-FR": {"id": "french", "attributes": {"locale": "fr-FR", "whatsNew": "French notes"}},
    }
    state = {"processing_polls": 1, "fail_chinese": True, "reads_until_mismatch": 0}

    class ASCHandler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def respond(self, status, payload):
            raw = json.dumps(payload).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def authenticated(self):
            auth = self.headers.get("Authorization", "")
            assert auth.startswith("Bearer ") and auth.count(".") == 2
            requests.append(self.command)

        def do_GET(self):
            self.authenticated()
            path, query = urlsplit(self.path).path, parse_qs(urlsplit(self.path).query)
            if path == "/v1/apps":
                assert query["filter[bundleId]"] == [BUNDLE_ID]
                return self.respond(200, {"data": [{"id": "app", "attributes": {"bundleId": BUNDLE_ID}}]})
            if path == "/v1/builds":
                assert query["filter[app]"] == ["app"]
                assert query["filter[preReleaseVersion.version]"] == [VERSION]
                assert query["filter[version]"] == [str(BUILD)]
                assert query["include"] == ["preReleaseVersion"]
                processing = state["processing_polls"] > 0
                if processing:
                    state["processing_polls"] -= 1
                return self.respond(200, {"data": [
                    build("mac-build", BUILD, "mac"),
                    build("old-version", BUILD, "old"),
                    build("other-build", BUILD + 1, "ios"),
                    build("ios-build", BUILD, "ios", "PROCESSING" if processing else "VALID"),
                ], "included": [
                    train("mac", VERSION, "MAC_OS"),
                    train("old", "3.0.0", "IOS"),
                    train("ios", VERSION, "IOS"),
                ]})
            assert path == "/v1/builds/ios-build/betaBuildLocalizations"
            rows = deepcopy(list(localizations.values()))
            if state["reads_until_mismatch"]:
                state["reads_until_mismatch"] -= 1
                if state["reads_until_mismatch"] == 0:
                    rows[0]["attributes"]["whatsNew"] = "Stale read-back"
            return self.respond(200, {"data": rows})

        def do_PATCH(self):
            self.authenticated()
            assert self.path == "/v1/betaBuildLocalizations/english"
            data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))["data"]
            assert data == {
                "type": "betaBuildLocalizations",
                "id": "english",
                "attributes": {"whatsNew": NOTES["en-US"]},
            }
            writes.append("PATCH en-US")
            localizations["en-US"]["attributes"].update(data["attributes"])
            return self.respond(200, {"data": localizations["en-US"]})

        def do_POST(self):
            self.authenticated()
            assert self.path == "/v1/betaBuildLocalizations"
            data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))["data"]
            assert data == {
                "type": "betaBuildLocalizations",
                "attributes": {"locale": "zh-Hans", "whatsNew": NOTES["zh-Hans"]},
                "relationships": {"build": {"data": {"type": "builds", "id": "ios-build"}}},
            }
            writes.append("POST zh-Hans")
            if state["fail_chinese"]:
                return self.respond(500, {"errors": [{"status": "500"}]})
            localizations["zh-Hans"] = {"id": "chinese", "attributes": data["attributes"]}
            return self.respond(201, {"data": localizations["zh-Hans"]})

    with ThreadingHTTPServer(("127.0.0.1", 0), ASCHandler) as server:
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        command = [
            sys.executable, "-B", ROOT / "tools/release/ios_profiles.py", "testflight-notes",
            "--key-id", "fixture-key", "--issuer-id", "fixture-issuer", "--key-path", key,
            "--repo-root", root, "--api-base", f"http://127.0.0.1:{server.server_port}",
        ]

        def run(case, error=None, *, wait_seconds=0):
            path = root / f"{case}.json"
            result = subprocess.run(
                [*command, "--wait-seconds", str(wait_seconds), "--receipt", path],
                capture_output=True, text=True, timeout=15,
            )
            if error is not None:
                assert result.returncode != 0 and error in result.stderr, result.stderr
                assert not path.exists()
                return result.stderr.splitlines()[-1]
            assert result.returncode == 0, result.stderr
            return json.loads(path.read_text(encoding="utf-8"))

        try:
            paths["zh-Hans"].unlink()
            run("missing-changelog", "missing changelog file")
            assert not requests
            paths["zh-Hans"].write_text(heading + "猫" * 1334, encoding="utf-8")
            run("overlong-changelog", "4000")
            assert not requests
            paths["zh-Hans"].write_text(heading + "### " + NOTES["zh-Hans"] + "\n", encoding="utf-8")

            run("processing-build", "not ready for TestFlight notes")
            assert not writes
            state["processing_polls"] = 1
            failure = run("partial-write", "HTTP Error 500", wait_seconds=1)
            first_failure_path.write_text(json.dumps({
                "case": "partial-write", "error": failure, "writes": writes,
            }, indent=2) + "\n", encoding="utf-8")
            assert writes == ["PATCH en-US", "POST zh-Hans"]
            assert "zh-Hans" not in localizations

            state["fail_chinese"] = False
            verified = run("retry")
            assert writes == ["PATCH en-US", "POST zh-Hans", "POST zh-Hans"]
            assert run("idempotent-retry") == verified
            assert len(writes) == 3
            assert verified["app_store_connect_build_id"] == "ios-build"
            assert verified["notes_sha256"] == {
                locale: sha256(note.encode("utf-8")).hexdigest() for locale, note in NOTES.items()
            }
            assert localizations["fr-FR"]["attributes"]["whatsNew"] == "French notes"

            state["reads_until_mismatch"] = 2
            run("read-back-mismatch", "read-back differs for en-US")
            assert len(writes) == 3
        finally:
            server.shutdown()

    return {
        "schema": 1,
        "fixture": "loopback",
        "cases": ["missing-changelog", "overlong-changelog", "processing-build", "partial-write",
                  "retry", "idempotent-retry", "read-back-mismatch"],
        "writes": writes,
        "verified": verified,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--receipt", type=Path, required=True)
    args = parser.parse_args()
    args.receipt.parent.mkdir(parents=True, exist_ok=True)
    first_failure = args.receipt.with_name(f"{args.receipt.stem}-first-failure.json")
    with tempfile.TemporaryDirectory(prefix="unic-testflight-notes-e2e-") as temporary:
        result = exercise(Path(temporary), first_failure)
    args.receipt.write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
    print(f"PASS: iOS TestFlight notes loopback checks ({args.receipt})")


if __name__ == "__main__":
    main()
