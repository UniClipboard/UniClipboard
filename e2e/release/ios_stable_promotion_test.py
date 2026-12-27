#!/usr/bin/env python3
"""Loopback E2E, failure-mode, and workflow wiring tests for iOS stable promotion & cross-version changelogs."""

from __future__ import annotations

import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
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
from urllib.parse import parse_qs, unquote, urlparse
import zipfile

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/release"))

import github_desktop  # noqa: E402
import ios_appstore_changelog  # noqa: E402
import ios_release  # noqa: E402
import mobile  # noqa: E402

PROMOTE_IOS_WORKFLOW = ROOT / ".github/workflows/promote-ios-stable.yml"
PREPARE_APPSTORE_WORKFLOW = ROOT / ".github/workflows/prepare-ios-appstore-notes.yml"
RELEASE_IOS_WORKFLOW = ROOT / ".github/workflows/release-ios.yml"
RELEASE_CHECKS_WORKFLOW = ROOT / ".github/workflows/release-checks.yml"


def load_yaml(path: Path) -> dict:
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
            "GIT_AUTHOR_DATE": "2026-12-10T08:00:00Z",
            "GIT_COMMITTER_DATE": "2026-12-10T08:00:00Z",
        },
        check=True,
    )
    return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip()


def build_cross_version_ios_fixture(root: Path):
    source_root = root / "ios-source"
    changelogs = source_root / "release/changelogs/ios"
    changelogs.mkdir(parents=True)
    subprocess.run(["git", "init", "-b", "main", "--quiet"], cwd=source_root, check=True)
    metadata = source_root / "release/products.toml"
    bundle_id = "app.uniclipboard.UniClipboard"

    def write_meta(version: str, build: int):
        metadata.write_text(
            "schema = 1\n"
            "[products.ios]\n"
            f'version = "{version}"\n'
            f"build_number = {build}\n"
            'targets = ["ios-arm64"]\n'
            f'application_id = "{bundle_id}"\n'
            "legacy_build_floor = 204\n",
            encoding="utf-8",
        )

    def write_notes(version: str, build: int, en_body: str, zh_body: str):
        header = f"## v{version}-build.{build} (ios) - 2026-12-08\n\n"
        (changelogs / f"v{version}-build.{build}.md").write_text(header + en_body, encoding="utf-8")
        (changelogs / f"v{version}-build.{build}.zh.md").write_text(header + zh_body, encoding="utf-8")

    # 3.3.0 build 233 (historical App Store live release)
    write_meta("3.3.0", 233)
    write_notes("3.3.0", 233, "### Fixes\n\n- Old App Store fix. (#2770)\n", "### 修复\n\n- 旧版上架修复。(#2770)\n")
    sha_330 = commit_fixture_source(source_root, "Release 3.3.0 build 233")
    subprocess.run(["git", "tag", "ios/v3.3.0-build.233", sha_330], cwd=source_root, check=True)

    # 3.4.0 build 234 (TestFlight-only marketing version — never shipped to App Store)
    write_meta("3.4.0", 234)
    write_notes(
        "3.4.0",
        234,
        "### Features\n\n- Unified transfer center and Live Activities. (#2792)\n",
        "### 新功能\n\n- 统一传输中心与灵动岛实时活动。(#2792)\n",
    )
    sha_340 = commit_fixture_source(source_root, "Alpha 3.4.0 build 234")
    subprocess.run(["git", "tag", "ios/v3.4.0-build.234", sha_340], cwd=source_root, check=True)

    # 3.5.0 builds 235..238 (note: build 236 has no git tag, mimicking failed build workflow)
    write_meta("3.5.0", 235)
    write_notes(
        "3.5.0",
        235,
        "### Features\n\n- Save received media to Photos. (#2832)\n",
        "### 新功能\n\n- 接收图片和视频保存至“照片”。(#2832)\n",
    )
    commit_fixture_source(source_root, "Alpha 3.5.0 build 235")

    write_meta("3.5.0", 236)
    write_notes(
        "3.5.0",
        236,
        "### Fixes\n\n- Clarified sync toggle labels. (#2868)\n",
        "### 修复\n\n- 优化同步开关命名。(#2868)\n",
    )
    commit_fixture_source(source_root, "Alpha 3.5.0 build 236")

    write_meta("3.5.0", 237)
    write_notes(
        "3.5.0",
        237,
        "### Features\n\n- Full-screen pairing input. (#2901)\n",
        "### 新功能\n\n- 全屏配对页面。(#2901)\n",
    )
    commit_fixture_source(source_root, "Alpha 3.5.0 build 237")

    write_meta("3.5.0", 238)
    write_notes(
        "3.5.0",
        238,
        "### Fixes\n\n- Collapsed account deletion section. (#2912)\n",
        "### 修复\n\n- 默认折叠账号删除操作。(#2912)\n",
    )
    sha_350 = commit_fixture_source(source_root, "Release 3.5.0 build 238")
    subprocess.run(["git", "tag", "ios/v3.5.0-build.238", sha_350], cwd=source_root, check=True)

    # Advance HEAD past 3.5.0 (to 3.6.0-build.240) so tests verify source_sha isolation.
    write_meta("3.6.0", 240)
    write_notes(
        "3.6.0",
        240,
        "### Features\n\n- Future 3.6.0 unreleased feature. (#3000)\n",
        "### 新功能\n\n- 未来 3.6.0 未发布功能。(#3000)\n",
    )
    commit_fixture_source(source_root, "Future 3.6.0 build 240")

    ipa = root / "UniClipboard.ipa"
    with zipfile.ZipFile(ipa, "w") as archive:
        archive.writestr(
            zipfile.ZipInfo("Payload/UniClipboard.app/Info.plist"),
            plistlib.dumps(
                {
                    "CFBundleIdentifier": bundle_id,
                    "CFBundleShortVersionString": "3.5.0",
                    "CFBundleVersion": "238",
                }
            ),
        )
    return source_root, ipa, sha_350, sha_330, bundle_id


class CrossVersionAggregationTests(unittest.TestCase):
    def test_github_desktop_version_changelog_crosses_skipped_versions_only_when_bounded(self):
        with tempfile.TemporaryDirectory(prefix="unic-ios-agg-") as tmp:
            root = Path(tmp)
            source_root, _, sha_350, _, _ = build_cross_version_ios_fixture(root)
            candidate = {"version": "3.5.0", "build_number": 238, "source_sha": sha_350}

            # Default behavior (after_version_build=None) remains single-marketing-version (Android/Desktop parity).
            same_ver = github_desktop.version_changelog(candidate, source_root, "ios")
            self.assertNotIn("234", same_ver["en"])
            self.assertIn("v3.5.0 build 238", same_ver["en"])

            # Bounded cross-version mode includes (3.3.0-build.233, 3.5.0-build.238] -> 234..238, excluding 233 & 240.
            cross = github_desktop.version_changelog(
                candidate, source_root, "ios", after_version_build=("3.3.0", 233)
            )
            self.assertIn("## v3.5.0", cross["en"])
            self.assertIn("Unified transfer center and Live Activities. (#2792, v3.4.0 build 234)", cross["en"])
            self.assertIn("统一传输中心与灵动岛实时活动。 (#2792, v3.4.0 build 234)", cross["zh"])
            for b in ("build 234", "build 235", "build 236", "build 237", "build 238"):
                self.assertIn(b, cross["en"])
                self.assertIn(b, cross["zh"])
            self.assertNotIn("233", cross["en"])
            self.assertNotIn("240", cross["en"])

    def test_real_repo_v350_replay_includes_v340_build_234(self):
        # Read-only historical replay against actual repo tags ios/v3.3.0-build.233 & ios/v3.5.0-build.238 if present.
        probe = subprocess.run(
            ["git", "-C", str(ROOT), "rev-parse", "--verify", "--quiet", "refs/tags/ios/v3.5.0-build.238^{commit}"],
            capture_output=True,
            text=True,
        )
        if probe.returncode != 0:
            self.skipTest("historical ios/v3.5.0-build.238 tag not present in this clone")
        sha_350 = probe.stdout.strip()
        candidate = {"version": "3.5.0", "build_number": 238, "source_sha": sha_350}
        cross = github_desktop.version_changelog(
            candidate, ROOT, "ios", after_version_build=("3.3.0", 233)
        )
        self.assertIn("#2792", cross["en"])
        self.assertIn("v3.4.0 build 234", cross["en"])
        for b in (234, 235, 236, 237, 238):
            self.assertIn(f"build {b}", cross["en"])
            self.assertIn(f"build {b}", cross["zh"])


class IosStablePromotionE2ETests(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="unic-ios-promote-e2e-"))
        self.source_root, self.ipa, self.sha_350, self.sha_330, self.bundle_id = build_cross_version_ios_fixture(self.tmp)
        self.key = self.tmp / "AuthKey.p8"
        subprocess.run(
            ["openssl", "genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-out", self.key],
            check=True,
            capture_output=True,
        )
        self.ipa_bytes = self.ipa.read_bytes()
        self.ipa_sha256 = hashlib.sha256(self.ipa_bytes).hexdigest()

        self.alpha_body = ios_release.release_body(
            {
                "version": "3.5.0",
                "build_number": 238,
                "source_sha": self.sha_350,
                "artifact": {"name": "UniClipboard.ipa", "sha256": self.ipa_sha256, "bytes": len(self.ipa_bytes)},
            },
            self.source_root,
            channel="alpha",
        )
        self.state = {
            "asc_versions": [
                {
                    "id": "asc-ver-330",
                    "type": "appStoreVersions",
                    "attributes": {"platform": "IOS", "versionString": "3.3.0", "appStoreState": "REPLACED_WITH_NEW_VERSION"},
                    "relationships": {"build": {"data": {"type": "builds", "id": "asc-b-233"}}},
                },
                {
                    "id": "asc-ver-340",
                    "type": "appStoreVersions",
                    "attributes": {"platform": "IOS", "versionString": "3.4.0", "appStoreState": "DEVELOPER_REJECTED"},
                    "relationships": {"build": {"data": {"type": "builds", "id": "asc-b-234"}}},
                },
                {
                    "id": "asc-ver-350",
                    "type": "appStoreVersions",
                    "attributes": {"platform": "IOS", "versionString": "3.5.0", "appStoreState": "READY_FOR_SALE"},
                    "relationships": {"build": {"data": {"type": "builds", "id": "asc-b-238"}}},
                },
            ],
            "asc_builds": [
                {"id": "asc-b-233", "type": "builds", "attributes": {"version": "233"}},
                {"id": "asc-b-234", "type": "builds", "attributes": {"version": "234"}},
                {"id": "asc-b-238", "type": "builds", "attributes": {"version": "238"}},
            ],
            "asc_status": 200,
            "releases": {
                "rel-238": {
                    "id": "rel-238",
                    "productId": "ios",
                    "version": "3.5.0",
                    "buildNumber": "238",
                    "tagName": "ios/v3.5.0-build.238",
                    "prerelease": 0,
                    "status": "ready",
                    "publishedAt": "2026-12-10T08:00:00.000Z",
                    "source": "github-actions:UniClipboard/UniClipboard:48458536567",
                    "contentHash": "a" * 64,
                    "notes": {"en": "Fixes\n\n- Build 238 EN", "zh": "修复\n\n- 构建 238 ZH"},
                    "testflight": {"buildId": "asc-b-238", "version": "3.5.0", "buildNumber": "238", "expired": False},
                    "testflightBuild": {"buildId": "asc-b-238", "version": "3.5.0", "buildNumber": "238", "expired": False},
                },
                "rel-237": {
                    "id": "rel-237",
                    "productId": "ios",
                    "version": "3.5.0",
                    "buildNumber": "237",
                    "tagName": "ios/v3.5.0-build.237",
                    "prerelease": 1,
                    "status": "ready",
                    "publishedAt": "2026-12-09T08:00:00.000Z",
                    "source": "github-actions:UniClipboard/UniClipboard:48458536566",
                    "contentHash": "b" * 64,
                    "notes": {"en": "Features\n\n- Build 237 EN", "zh": "新功能\n\n- 构建 237 ZH"},
                    "testflight": {"buildId": "asc-b-237", "version": "3.5.0", "buildNumber": "237", "expired": False},
                    "testflightBuild": {"buildId": "asc-b-237", "version": "3.5.0", "buildNumber": "237", "expired": False},
                },
                "rel-238-ambiguous": None,
            },
            "channels": {
                "ios/stable": {
                    "id": "ios/stable",
                    "internalRevision": 2,
                    "currentReleaseId": None,
                    "previousReleaseId": None,
                    "currentVersion": None,
                    "currentBuildNumber": None,
                    "history": [],
                },
                "ios/alpha": {
                    "id": "ios/alpha",
                    "internalRevision": 1,
                    "currentReleaseId": "rel-238",
                    "previousReleaseId": None,
                    "currentVersion": "3.5.0",
                    "currentBuildNumber": "238",
                    "history": [],
                },
            },
            "changelogs": {},
            "activity_logs": [],
            "tamper_public_changelog": False,
            "omit_public_changelog": False,
            "forge_public_notes": False,
            "fail_public_readback_count": 0,
            "mismatch_manifest_digest": False,
            "mismatch_pub_date": False,
            "before_promote_hook": None,
            "promote_calls": [],
            "gh_refs": {"ios/v3.5.0-build.238": self.sha_350},
            "gh_releases": [
                {
                    "id": 9001,
                    "tag_name": "ios/v3.5.0-build.238",
                    "name": "Unic iOS 3.5.0 (build 238)",
                    "body": self.alpha_body,
                    "draft": False,
                    "prerelease": True,
                    "make_latest": "false",
                    "html_url": "https://github.com/UniClipboard/UniClipboard/releases/tag/ios/v3.5.0-build.238",
                }
            ],
            "gh_assets": {
                7001: {
                    "id": 7001,
                    "release_id": 9001,
                    "name": "UniClipboard.ipa",
                    "size": len(self.ipa_bytes),
                    "digest": f"sha256:{self.ipa_sha256}",
                    "bytes": self.ipa_bytes,
                }
            },
        }
        st = self.state
        bundle_id = self.bundle_id

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def send_json(self, code, payload):
                raw = json.dumps(payload).encode("utf-8")
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def send_bytes(self, code, raw):
                self.send_response(code)
                self.send_header("Content-Type", "application/octet-stream")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def do_GET(self):
                parsed = urlparse(self.path)
                path = unquote(parsed.path)
                qs = parse_qs(parsed.query)
                # ASC endpoints
                if path == "/v1/apps":
                    if st["asc_status"] != 200:
                        return self.send_json(st["asc_status"], {"errors": [{"detail": "ASC unavailable"}]})
                    return self.send_json(200, {"data": [{"id": "app-1", "attributes": {"bundleId": bundle_id}}]})
                if path == "/v1/apps/app-1/appStoreVersions":
                    if st["asc_status"] != 200:
                        return self.send_json(st["asc_status"], {"errors": [{"detail": "ASC unavailable"}]})
                    return self.send_json(200, {"data": st["asc_versions"], "included": st["asc_builds"]})
                # FlareRelease endpoints
                if path in ("/api/contract", "/contract"):
                    return self.send_json(200, {"buildIdentity": "product-version-build-v1", "products": ["desktop", "android", "ios"], "channels": ["alpha", "stable"]})
                if path == "/api/releases":
                    items = [v for v in st["releases"].values() if v is not None]
                    if "product" in qs:
                        items = [r for r in items if r["productId"] == qs["product"][0]]
                    if "version" in qs:
                        items = [r for r in items if qs["version"][0] in r["version"]]
                    if "buildNumber" in qs:
                        items = [r for r in items if r["buildNumber"] == qs["buildNumber"][0]]
                    return self.send_json(200, {"data": items})
                if path.startswith("/api/releases/"):
                    hooks = st.get("on_detail_get_hooks")
                    if hooks:
                        hooks.pop(0)(st)
                    rid = path.removeprefix("/api/releases/")
                    rel = st["releases"].get(rid)
                    if not rel:
                        return self.send_json(404, {"error": "Release not found"})
                    return self.send_json(200, {
                        "data": {
                            **rel,
                            "changelog": st["changelogs"].get(rid),
                            "activity": st.get("activities", {}).get(rid, []),
                        }
                    })
                if path.startswith("/api/channels/"):
                    hooks = st.get("on_channel_get_hooks")
                    if hooks:
                        hooks.pop(0)(st)
                    cid = path.removeprefix("/api/channels/")
                    if cid not in st["channels"]:
                        return self.send_json(404, {"error": "Not found"})
                    return self.send_json(200, {"data": st["channels"][cid]})
                if path == "/api/activity":
                    hooks = st.get("on_activity_get_hooks")
                    if hooks:
                        hooks.pop(0)(st)
                    items = list(st.get("activity_logs", []))
                    if "product" in qs:
                        items = [row for row in items if row.get("productId") == qs["product"][0]]
                    return self.send_json(200, {"data": items[:500]})
                if path == "/v1/ios/stable.json":
                    if st["fail_public_readback_count"] > 0:
                        st["fail_public_readback_count"] -= 1
                        return self.send_json(500, {"error": "simulated readback outage"})
                    ch = st["channels"]["ios/stable"]
                    if not ch["currentReleaseId"]:
                        return self.send_json(404, {"error": "Build not found"})
                    rel = st["releases"][ch["currentReleaseId"]]
                    body = {
                        "product": "ios",
                        "version": rel["version"],
                        "buildNumber": rel["buildNumber"],
                        "identity": {
                            "product": "ios",
                            "version": rel["version"],
                            "buildNumber": rel["buildNumber"],
                        },
                        "testflightBuildId": rel["testflightBuild"]["buildId"],
                        "expired": False,
                        "storeState": "registered",
                        "publicAvailability": "unverified",
                        "manifestDigest": "0" * 64 if st["mismatch_manifest_digest"] else rel["contentHash"],
                        "pub_date": "2020-01-01T00:00:00.000Z" if st["mismatch_pub_date"] else rel["publishedAt"],
                        "channel": "stable",
                    }
                    if st["forge_public_notes"]:
                        body["notes"] = rel["notes"]
                    if not st["omit_public_changelog"] and ch["currentReleaseId"] in st["changelogs"]:
                        body["changelog"] = (
                            {"en": "tampered", "zh": "被篡改"}
                            if st["tamper_public_changelog"]
                            else st["changelogs"][ch["currentReleaseId"]]
                        )
                    return self.send_json(200, body)
                if path == "/v1/ios/alpha.json":
                    ch = st["channels"]["ios/alpha"]
                    rel = st["releases"][ch["currentReleaseId"]]
                    return self.send_json(
                        200,
                        {
                            "product": "ios",
                            "version": rel["version"],
                            "buildNumber": rel["buildNumber"],
                            "storeState": "registered",
                            "publicAvailability": "unverified",
                            "pub_date": rel["publishedAt"],
                            "channel": "alpha",
                        },
                    )
                # GitHub endpoints
                if path.startswith("/repos/UniClipboard/UniClipboard/git/ref/tags/"):
                    tag = path.removeprefix("/repos/UniClipboard/UniClipboard/git/ref/tags/")
                    if tag not in st["gh_refs"]:
                        return self.send_json(404, {"message": "Not Found"})
                    return self.send_json(200, {"object": {"type": "commit", "sha": st["gh_refs"][tag]}})
                if path == "/repos/UniClipboard/UniClipboard/releases":
                    return self.send_json(200, st["gh_releases"])
                if path.startswith("/repos/UniClipboard/UniClipboard/releases/assets/"):
                    aid = int(path.rsplit("/", 1)[1])
                    return self.send_bytes(200, st["gh_assets"][aid]["bytes"])
                if path.startswith("/repos/UniClipboard/UniClipboard/releases/") and path.endswith("/assets"):
                    rid = int(path.split("/")[-2])
                    items = [{k: v for k, v in a.items() if k != "bytes"} for a in st["gh_assets"].values() if a["release_id"] == rid]
                    return self.send_json(200, items)
                if path.startswith("/repos/UniClipboard/UniClipboard/releases/"):
                    rid = int(path.rsplit("/", 1)[1])
                    rel = next(r for r in st["gh_releases"] if r["id"] == rid)
                    return self.send_json(200, rel)
                return self.send_json(404, {"error": f"unhandled GET {path}"})

            def do_POST(self):
                path = unquote(urlparse(self.path).path)
                raw = self.rfile.read(int(self.headers["Content-Length"]))
                if path == "/api/channels/ios/stable/promote":
                    payload = json.loads(raw)
                    st["promote_calls"].append(payload)
                    hook = st.get("before_promote_hook")
                    if hook is not None:
                        st["before_promote_hook"] = None
                        hook(st, payload)
                    ch = st["channels"]["ios/stable"]
                    rel = st["releases"][payload["releaseId"]]
                    expected_rev = payload["expectedRevisions"]["ios/stable"]
                    actor = self.headers.get("CF-Access-Authenticated-User-Email") or f"service-token:{self.headers.get('CF-Access-Client-Id', 'fixture')}"
                    changelog_sha = (
                        ios_release.canonical_changelog_sha256(payload["changelog"])
                        if "changelog" in payload
                        else None
                    )
                    prev_cl = st["changelogs"].get(rel["id"])
                    changelog_changed = bool("changelog" in payload and prev_cl != payload["changelog"])
                    same_retry = ch["currentReleaseId"] == rel["id"] and ch["internalRevision"] == expected_rev + 1
                    if expected_rev != ch["internalRevision"] and not same_retry:
                        return self.send_json(409, {"error": "stale revision"})
                    if same_retry:
                        if changelog_changed:
                            return self.send_json(409, {"error": "Channel ios/stable changed; refresh and confirm again"})
                        channel_audits = [
                            row for row in st.get("activity_logs", [])
                            if row.get("result") == "succeeded"
                            and row.get("action") in ("channel.promoted", "channel.rollback", "release.withdrawn")
                            and (
                                row.get("channelId") == "ios/stable"
                                or (isinstance(row.get("affectedChannels"), list) and "ios/stable" in row["affectedChannels"])
                            )
                        ]
                        t_idx = next(
                            (
                                idx for idx, row in enumerate(channel_audits)
                                if isinstance(row.get("afterState"), dict)
                                and isinstance(row["afterState"].get("channelRevisions"), dict)
                                and row["afterState"]["channelRevisions"].get("ios/stable", {}).get("before") == expected_rev
                                and row["afterState"]["channelRevisions"].get("ios/stable", {}).get("after") == expected_rev + 1
                            ),
                            -1,
                        )
                        t_row = channel_audits[t_idx] if t_idx >= 0 else None
                        later_ok = t_idx >= 0 and all(
                            row.get("action") == "channel.promoted"
                            and row.get("releaseId") == rel["id"]
                            and (row.get("afterState") or {}).get("channelRevisions", {}).get("ios/stable", {}).get("before") == expected_rev + 1
                            and (row.get("afterState") or {}).get("channelRevisions", {}).get("ios/stable", {}).get("after") == expected_rev + 1
                            for row in channel_audits[:t_idx]
                        )
                        if (
                            not t_row
                            or t_row.get("action") != "channel.promoted"
                            or t_row.get("channelId") != "ios/stable"
                            or t_row.get("releaseId") != rel["id"]
                            or t_row.get("actor") != actor
                            or (t_row.get("afterState") or {}).get("changelogSha256") != changelog_sha
                            or not later_ok
                        ):
                            return self.send_json(409, {"error": "Channel ios/stable changed; refresh and confirm again"})
                    rev_before = ch["internalRevision"]
                    changed_pointer = ch["currentReleaseId"] != rel["id"]
                    changelog_updated = False
                    if "changelog" in payload and changelog_changed:
                        if not changed_pointer and expected_rev != ch["internalRevision"]:
                            return self.send_json(409, {"error": "stale revision for changelog update"})
                        st["changelogs"][rel["id"]] = payload["changelog"]
                        changelog_updated = True
                        if not changed_pointer:
                            ch["internalRevision"] += 1
                    if changed_pointer:
                        ch["internalRevision"] += 1
                        ch["previousReleaseId"] = ch["currentReleaseId"]
                        ch["currentReleaseId"] = rel["id"]
                        ch["currentVersion"] = rel["version"]
                        ch["currentBuildNumber"] = rel["buildNumber"]
                        ch.setdefault("history", []).insert(
                            0,
                            {
                                "channelId": "ios/stable",
                                "releaseId": rel["id"],
                                "version": rel["version"],
                                "buildNumber": rel["buildNumber"],
                                "action": "promote",
                            },
                        )
                    rev_after = ch["internalRevision"]
                    after_state = {
                        "releaseId": rel["id"],
                        "pointerChanged": changed_pointer,
                        "changelogSha256": changelog_sha,
                        "channelRevisions": {
                            "ios/stable": {"before": rev_before, "after": rev_after}
                        },
                    }
                    if changed_pointer:
                        after_state["changelogUpdated"] = changelog_updated
                    elif changelog_updated:
                        after_state["unchangedPointer"] = True
                        after_state["changelogUpdated"] = True
                    else:
                        after_state["unchanged"] = True
                    st.setdefault("activities", {}).setdefault(rel["id"], []).insert(
                        0,
                        {"action": "channel.promoted", "channelId": "ios/stable", "result": "succeeded"},
                    )
                    st.setdefault("activity_logs", []).insert(
                        0,
                        {
                            "actor": actor,
                            "action": "channel.promoted",
                            "productId": "ios",
                            "channelId": "ios/stable",
                            "releaseId": rel["id"],
                            "afterState": after_state,
                            "affectedChannels": ["ios/stable"],
                            "result": "succeeded",
                        },
                    )
                    return self.send_json(200, {"data": {"channelStates": [{"id": "ios/stable", "internalRevision": ch["internalRevision"]}]}})
                return self.send_json(404, {"error": f"unhandled POST {path}"})

            def do_PATCH(self):
                path = unquote(urlparse(self.path).path)
                raw = self.rfile.read(int(self.headers["Content-Length"]))
                if path.startswith("/repos/UniClipboard/UniClipboard/releases/"):
                    rid = int(path.rsplit("/", 1)[1])
                    payload = json.loads(raw)
                    rel = next(r for r in st["gh_releases"] if r["id"] == rid)
                    rel.update(payload)
                    return self.send_json(200, rel)
                return self.send_json(404, {"error": f"unhandled PATCH {path}"})

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.base = f"http://127.0.0.1:{self.server.server_port}"
        self.env = {
            **os.environ,
            "CF_ACCESS_CLIENT_ID": "fixture-client-id",
            "CF_ACCESS_CLIENT_SECRET": "fixture-secret-xyz",
            "GH_TOKEN": "fixture-only",
            "GH_ENTERPRISE_TOKEN": "fixture-only",
        }

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        shutil.rmtree(self.tmp, ignore_errors=True)

    def _checkout_sha(self, sha: str):
        subprocess.run(["git", "-C", str(self.source_root), "checkout", "--quiet", sha], check=True)

    def _run_ios_release(self, *args, expect_ok=True):
        cmd = [sys.executable, "-B", str(ROOT / "tools/release/ios_release.py"), *args]
        res = subprocess.run(cmd, capture_output=True, text=True, env=self.env, timeout=30)
        if expect_ok:
            self.assertEqual(res.returncode, 0, res.stderr)
        else:
            self.assertNotEqual(res.returncode, 0, res.stdout)
        return res

    def test_end_to_end_live_gate_promote_retry_and_github_upgrade(self):
        self._checkout_sha(self.sha_350)
        live_receipt = self.tmp / "live-receipt.json"
        promote_receipt = self.tmp / "promote-receipt.json"
        github_receipt = self.tmp / "github-receipt.json"

        # 1. verify-appstore-live succeeds when 3.5.0 build 238 is READY_FOR_SALE and 3.3.0 build 233 is REPLACED_WITH_NEW_VERSION.
        self._run_ios_release(
            "verify-appstore-live",
            "--version", "3.5.0",
            "--build-number", "238",
            "--source-root", str(self.source_root),
            "--key-id", "KEY1",
            "--issuer-id", "ISS1",
            "--key-path", str(self.key),
            "--api-base", self.base,
            "--receipt", str(live_receipt),
            "--fixture",
        )
        live = json.loads(live_receipt.read_text(encoding="utf-8"))
        self.assertEqual(live["status"], "live")
        self.assertEqual(live["previous_live_version"], "3.3.0")
        self.assertEqual(live["previous_live_build"], 233)
        self.assertEqual(live["previous_live_tag"], "ios/v3.3.0-build.233")
        self.assertEqual(live["app_store_state"], "READY_FOR_SALE")

        # 2. promote computes cross-version changelog (234..238), promotes ios/stable, and verifies read-back.
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--forward-only",
            "--receipt", str(promote_receipt),
            "--fixture",
        )
        promoted = json.loads(promote_receipt.read_text(encoding="utf-8"))
        self.assertEqual(promoted["status"], "promoted")
        self.assertEqual(promoted["channel"], "ios/stable")
        self.assertEqual(promoted["previous_live_version"], "3.3.0")
        self.assertEqual(promoted["previous_live_build"], 233)
        sent_cl = self.state["promote_calls"][-1]["changelog"]
        self.assertIn("Unified transfer center and Live Activities. (#2792, v3.4.0 build 234)", sent_cl["en"])
        self.assertIn("统一传输中心与灵动岛实时活动。 (#2792, v3.4.0 build 234)", sent_cl["zh"])
        self.assertNotIn("233", sent_cl["en"])
        self.assertNotIn("240", sent_cl["en"])

        # 3. Idempotent retry on already-promoted 3.5.0 build 238 keeps baseline 3.3.0 (never self-anchors) and succeeds.
        self._run_ios_release(
            "verify-appstore-live",
            "--version", "3.5.0",
            "--build-number", "238",
            "--source-root", str(self.source_root),
            "--key-id", "KEY1",
            "--issuer-id", "ISS1",
            "--key-path", str(self.key),
            "--api-base", self.base,
            "--receipt", str(live_receipt),
            "--fixture",
        )
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--forward-only",
            "--receipt", str(promote_receipt),
            "--fixture",
        )
        self.assertEqual(self.state["channels"]["ios/stable"]["internalRevision"], 3)

        # 4. github --channel stable without --candidate (workflow path) upgrades existing Alpha Release cleanly.
        self._run_ios_release(
            "github",
            "--promote-receipt", str(promote_receipt),
            "--source-root", str(self.source_root),
            "--api-base", self.base,
            "--channel", "stable",
            "--receipt", str(github_receipt),
            "--fixture",
        )
        gh_rel = self.state["gh_releases"][0]
        self.assertFalse(gh_rel["prerelease"])
        self.assertEqual(gh_rel["make_latest"], "true")
        self.assertIn("Unified transfer center and Live Activities. (#2792, v3.4.0 build 234)", gh_rel["body"])
        self.assertIn("统一传输中心与灵动岛实时活动。 (#2792, v3.4.0 build 234)", gh_rel["body"])
        self.assertEqual(gh_rel["body"].count("## v3.5.0"), 2)

        # 5. Existing non-prerelease GitHub Release still holding Alpha body converges to full cross-version body via --promote-receipt.
        self.state["gh_releases"][0]["body"] = self.alpha_body
        self._run_ios_release(
            "github",
            "--promote-receipt", str(promote_receipt),
            "--source-root", str(self.source_root),
            "--api-base", self.base,
            "--channel", "stable",
            "--receipt", str(github_receipt),
            "--fixture",
        )
        self.assertIn("Unified transfer center and Live Activities. (#2792, v3.4.0 build 234)", self.state["gh_releases"][0]["body"])
        self.assertIn("统一传输中心与灵动岛实时活动。 (#2792, v3.4.0 build 234)", self.state["gh_releases"][0]["body"])

        # 6. Existing historical Stable GitHub Release (same-version body generated without cross-version baseline)
        # upgrades cleanly to cross-version body via --promote-receipt, while unknown manual body fails closed without overwrite.
        historical_stable_body = ios_release.release_body(
            {
                "version": "3.5.0",
                "build_number": 238,
                "source_sha": self.sha_350,
                "artifact": {"name": "UniClipboard.ipa", "sha256": self.ipa_sha256, "bytes": len(self.ipa_bytes)},
            },
            self.source_root,
            channel="stable",
            after_version_build=None,
        )
        self.assertNotIn("234", historical_stable_body)
        self.state["gh_releases"][0]["body"] = historical_stable_body
        self._run_ios_release(
            "github",
            "--promote-receipt", str(promote_receipt),
            "--source-root", str(self.source_root),
            "--api-base", self.base,
            "--channel", "stable",
            "--receipt", str(github_receipt),
            "--fixture",
        )
        self.assertIn("Unified transfer center and Live Activities. (#2792, v3.4.0 build 234)", self.state["gh_releases"][0]["body"])
        self.assertFalse(self.state["gh_releases"][0]["prerelease"])

        # Idempotent retry after historical stable upgrade keeps upgraded body and exits 0.
        self._run_ios_release(
            "github",
            "--promote-receipt", str(promote_receipt),
            "--source-root", str(self.source_root),
            "--api-base", self.base,
            "--channel", "stable",
            "--receipt", str(github_receipt),
            "--fixture",
        )

        # Unknown manually-edited GitHub Release body must fail closed without overwriting, while FlareRelease stays promoted.
        manual_body = historical_stable_body + "\n\nManual hotfix note added by maintainer."
        self.state["gh_releases"][0]["body"] = manual_body
        res_manual = self._run_ios_release(
            "github",
            "--promote-receipt", str(promote_receipt),
            "--source-root", str(self.source_root),
            "--api-base", self.base,
            "--channel", "stable",
            "--receipt", str(github_receipt),
            "--fixture",
            expect_ok=False,
        )
        self.assertIn("conflict", res_manual.stderr.lower())
        self.assertEqual(self.state["gh_releases"][0]["body"], manual_body)
        self.assertEqual(json.loads(github_receipt.read_text(encoding="utf-8"))["status"], "failed")
        self.assertEqual(self.state["channels"]["ios/stable"]["currentReleaseId"], "rel-238")

        # Once GitHub conflict is resolved back to reconstructible historical Stable body, retry recovers end-to-end.
        self.state["gh_releases"][0]["body"] = historical_stable_body
        self._run_ios_release(
            "github",
            "--promote-receipt", str(promote_receipt),
            "--source-root", str(self.source_root),
            "--api-base", self.base,
            "--channel", "stable",
            "--receipt", str(github_receipt),
            "--fixture",
        )
        self.assertIn("Unified transfer center and Live Activities. (#2792, v3.4.0 build 234)", self.state["gh_releases"][0]["body"])
        self.assertEqual(json.loads(github_receipt.read_text(encoding="utf-8"))["status"], "published")

    def test_partial_pointer_write_recovery_older_build_rejection_and_strict_feed_contract(self):
        self._checkout_sha(self.sha_350)
        live_receipt = self.tmp / "live-recovery.json"
        promote_receipt = self.tmp / "promote-recovery.json"
        github_receipt = self.tmp / "github-recovery.json"

        self._run_ios_release(
            "verify-appstore-live",
            "--version", "3.5.0",
            "--build-number", "238",
            "--source-root", str(self.source_root),
            "--key-id", "KEY1",
            "--issuer-id", "ISS1",
            "--key-path", str(self.key),
            "--api-base", self.base,
            "--receipt", str(live_receipt),
            "--fixture",
        )

        # 1. Simulate pointer write succeeding in FlareRelease followed by public readback failure.
        self.state["fail_public_readback_count"] = 1
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--forward-only",
            "--receipt", str(promote_receipt),
            "--fixture",
            expect_ok=False,
        )
        # Pointer was committed (temporary inconsistency preserved: GitHub not yet upgraded, receipt failed).
        self.assertEqual(self.state["channels"]["ios/stable"]["currentReleaseId"], "rel-238")
        self.assertEqual(self.state["channels"]["ios/stable"]["internalRevision"], 3)
        self.assertEqual(json.loads(promote_receipt.read_text(encoding="utf-8"))["status"], "failed")
        self.assertTrue(self.state["gh_releases"][0]["prerelease"])

        # 2. Second identical promote request recovers idempotently without advancing revision, then GitHub completes.
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--forward-only",
            "--receipt", str(promote_receipt),
            "--fixture",
        )
        self.assertEqual(self.state["channels"]["ios/stable"]["internalRevision"], 3)
        self.assertEqual(json.loads(promote_receipt.read_text(encoding="utf-8"))["status"], "promoted")

        # 2b. Explicit --expected-revision after readback failure recovers idempotently for identical (release, changelog),
        # while still rejecting stale revision after concurrent change, manual rollback, or different changelog.
        pre_2b_activity_logs = list(self.state["activity_logs"])
        self.state["channels"]["ios/stable"] = {
            "id": "ios/stable",
            "internalRevision": 10,
            "currentReleaseId": None,
            "currentVersion": None,
            "currentBuildNumber": None,
        }
        self.state["changelogs"].pop("rel-238", None)
        self.state["fail_public_readback_count"] = 1
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--expected-revision", "10",
            "--forward-only",
            "--receipt", str(promote_receipt),
            "--fixture",
            expect_ok=False,
        )
        self.assertEqual(self.state["channels"]["ios/stable"]["internalRevision"], 11)
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--expected-revision", "10",
            "--forward-only",
            "--receipt", str(promote_receipt),
            "--fixture",
        )
        self.assertEqual(self.state["channels"]["ios/stable"]["internalRevision"], 11)
        self.assertEqual(json.loads(promote_receipt.read_text(encoding="utf-8"))["status"], "promoted")

        # Stale explicit revision when currentReleaseId moved concurrently to another release must fail.
        explicit_fail_receipt = self.tmp / "promote-explicit-fail.json"
        self.state["channels"]["ios/stable"]["currentReleaseId"] = "rel-237"
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--expected-revision", "10",
            "--forward-only",
            "--receipt", str(explicit_fail_receipt),
            "--fixture",
            expect_ok=False,
        )
        # Stale explicit revision after manual rollback back to rel-238 must fail.
        self.state["channels"]["ios/stable"]["currentReleaseId"] = "rel-238"
        saved_activity_logs = list(self.state["activity_logs"])
        self.state["activities"] = {
            "rel-238": [{"action": "channel.rollback", "channelId": "ios/stable", "result": "succeeded"}]
        }
        self.state["activity_logs"] = [
            {
                "actor": "admin@example.com",
                "action": "channel.rollback",
                "productId": "ios",
                "channelId": "ios/stable",
                "releaseId": "rel-238",
                "afterState": {
                    "releaseId": "rel-238",
                    "unchanged": True,
                    "channelRevisions": {"ios/stable": {"before": 11, "after": 11}},
                },
                "affectedChannels": ["ios/stable"],
                "result": "succeeded",
            },
            *saved_activity_logs,
        ]
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--expected-revision", "10",
            "--forward-only",
            "--receipt", str(explicit_fail_receipt),
            "--fixture",
            expect_ok=False,
        )
        self.state["activities"] = {}
        self.state["activity_logs"] = saved_activity_logs
        # Stale explicit revision with modified changelog text must fail.
        self.state["changelogs"]["rel-238"] = {"en": "different", "zh": "不同"}
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--expected-revision", "10",
            "--forward-only",
            "--receipt", str(explicit_fail_receipt),
            "--fixture",
            expect_ok=False,
        )
        # Restore valid state for remaining assertions.
        self.state["changelogs"]["rel-238"] = self.state["promote_calls"][-1]["changelog"]
        self.state["channels"]["ios/stable"]["internalRevision"] = 3
        self.state["activity_logs"] = pre_2b_activity_logs
        self._run_ios_release(
            "github",
            "--promote-receipt", str(promote_receipt),
            "--source-root", str(self.source_root),
            "--api-base", self.base,
            "--channel", "stable",
            "--receipt", str(github_receipt),
            "--fixture",
        )
        self.assertFalse(self.state["gh_releases"][0]["prerelease"])

        # 3. Subsequent older build (3.5.0 build 237) cannot overwrite 3.5.0 build 238 pointer.
        sha_237 = subprocess.check_output(
            ["git", "-C", str(self.source_root), "rev-parse", "HEAD~1"], text=True
        ).strip()
        subprocess.run(
            ["git", "-C", str(self.source_root), "tag", "ios/v3.5.0-build.237", sha_237],
            check=True,
        )
        older_live = self.tmp / "live-237.json"
        older_live.write_text(
            json.dumps({
                "status": "live",
                "product": "ios",
                "bundle_id": self.bundle_id,
                "version": "3.5.0",
                "build_number": 237,
                "source_sha": sha_237,
                "tag": "ios/v3.5.0-build.237",
                "app_store_version_id": "asc-ver-350-237",
                "app_store_connect_build_id": "asc-b-237",
                "app_store_state": "READY_FOR_SALE",
                "previous_live_version": "3.3.0",
                "previous_live_build": 233,
                "previous_live_tag": "ios/v3.3.0-build.233",
                "initial_release": False,
                "fixture": True,
                "workflow_run_id": self.env.get("GITHUB_RUN_ID", "").strip(),
            }),
            encoding="utf-8",
        )
        older_promote = self.tmp / "promote-237.json"
        res = self._run_ios_release(
            "promote",
            "--live-receipt", str(older_live),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--forward-only",
            "--receipt", str(older_promote),
            "--fixture",
            expect_ok=False,
        )
        self.assertIn("downgrade", res.stderr.lower())
        self.assertEqual(self.state["channels"]["ios/stable"]["currentReleaseId"], "rel-238")

        # 4. Reject forged public notes, mismatched manifestDigest, mismatched pub_date, and mismatched testflightBuildId.
        for toggle in ("forge_public_notes", "mismatch_manifest_digest", "mismatch_pub_date"):
            self.state[toggle] = True
            self._run_ios_release(
                "promote",
                "--live-receipt", str(live_receipt),
                "--source-root", str(self.source_root),
                "--admin", self.base,
                "--public", self.base,
                "--forward-only",
                "--receipt", str(self.tmp / f"promote-{toggle}.json"),
                "--fixture",
                expect_ok=False,
            )
            self.state[toggle] = False

        # Mismatched registered testflight buildId vs ASC live buildId must reject before promote.
        self.state["releases"]["rel-238"]["testflight"]["buildId"] = "asc-b-wrong"
        self.state["releases"]["rel-238"]["testflightBuild"]["buildId"] = "asc-b-wrong"
        promote_calls_before = len(self.state["promote_calls"])
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--forward-only",
            "--receipt", str(self.tmp / "promote-tf-mismatch.json"),
            "--fixture",
            expect_ok=False,
        )
        self.assertEqual(len(self.state["promote_calls"]), promote_calls_before)

    def test_trusted_tools_isolated_from_historical_build_238_checkout(self):
        # Simulate workflow checkout layout: trusted tools loaded from pinned workflow checkout,
        # while candidate-source holds a historical tag (e.g. build 238) whose tools/ lack verify-appstore-live & promote.
        hist_dir = self.tmp / "candidate-source"
        shutil.copytree(self.source_root, hist_dir)
        subprocess.run(["git", "-C", str(hist_dir), "checkout", "--quiet", self.sha_350], check=True)
        # Overwrite tools/release/ios_release.py inside historical candidate checkout to mimic historical build 238.
        hist_tools = hist_dir / "tools/release"
        hist_tools.mkdir(parents=True, exist_ok=True)
        (hist_tools / "ios_release.py").write_text(
            "import sys\nprint('error: historical candidate tools invoked', file=sys.stderr)\nsys.exit(2)\n",
            encoding="utf-8",
        )
        subprocess.run(["git", "-C", str(hist_dir), "add", "tools"], check=True)
        subprocess.run(
            ["git", "-C", str(hist_dir), "-c", "user.name=Hist", "-c", "user.email=h@example.invalid", "commit", "--quiet", "--no-gpg-sign", "-m", "historical"],
            check=True,
        )
        hist_sha = subprocess.check_output(["git", "-C", str(hist_dir), "rev-parse", "HEAD"], text=True).strip()
        subprocess.run(["git", "-C", str(hist_dir), "tag", "-f", "ios/v3.5.0-build.238", hist_sha], check=True)
        self.state["gh_refs"]["ios/v3.5.0-build.238"] = hist_sha
        self.state["gh_releases"][0]["body"] = ios_release.release_body(
            {
                "version": "3.5.0",
                "build_number": 238,
                "source_sha": hist_sha,
                "artifact": {"name": "UniClipboard.ipa", "sha256": self.ipa_sha256, "bytes": len(self.ipa_bytes)},
            },
            hist_dir,
            channel="alpha",
        )

        trusted_root = self.tmp / "trusted-workflow"
        shutil.copytree(ROOT / "tools", trusted_root / "tools")
        fresh_cwd = self.tmp / "fresh-runner-cwd"
        fresh_cwd.mkdir()

        env = {**self.env, "UNIC_RELEASE_SOURCE_ROOT": str(hist_dir)}
        tool_py = str(trusted_root / "tools/release/ios_release.py")

        res_live = subprocess.run(
            [
                sys.executable, "-B", tool_py,
                "verify-appstore-live",
                "--version", "3.5.0",
                "--build-number", "238",
                "--source-root", str(hist_dir),
                "--key-id", "KEY1",
                "--issuer-id", "ISS1",
                "--key-path", str(self.key),
                "--api-base", self.base,
                "--receipt", "dist/ios-appstore-live.json",
                "--fixture",
            ],
            cwd=fresh_cwd,
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
        )
        self.assertEqual(res_live.returncode, 0, res_live.stderr)
        self.assertEqual(json.loads((fresh_cwd / "dist/ios-appstore-live.json").read_text())["source_sha"], hist_sha)

        res_promote = subprocess.run(
            [
                sys.executable, "-B", tool_py,
                "promote",
                "--live-receipt", "dist/ios-appstore-live.json",
                "--version", "3.5.0",
                "--build-number", "238",
                "--source-root", str(hist_dir),
                "--admin", self.base,
                "--public", self.base,
                "--forward-only",
                "--receipt", "dist/ios-promote-receipt.json",
                "--fixture",
            ],
            cwd=fresh_cwd,
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
        )
        self.assertEqual(res_promote.returncode, 0, res_promote.stderr)

        res_gh = subprocess.run(
            [
                sys.executable, "-B", tool_py,
                "github",
                "--promote-receipt", "dist/ios-promote-receipt.json",
                "--source-root", str(hist_dir),
                "--api-base", self.base,
                "--channel", "stable",
                "--receipt", "dist/ios-github-receipt.json",
                "--fixture",
            ],
            cwd=fresh_cwd,
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
        )
        self.assertEqual(res_gh.returncode, 0, res_gh.stderr)
        self.assertFalse(self.state["gh_releases"][0]["prerelease"])

    def test_removed_only_asc_version_does_not_displace_baseline_or_allow_initial(self):
        self._checkout_sha(self.sha_350)
        live_receipt = self.tmp / "live-removed.json"

        # When 3.4.0 is DEVELOPER_REMOVED_FROM_SALE and 3.3.0 is REPLACED_WITH_NEW_VERSION,
        # verify-appstore-live anchors to 3.3.0 build 233 so build 234 is covered.
        self.state["asc_versions"][1]["attributes"]["appStoreState"] = "DEVELOPER_REMOVED_FROM_SALE"
        self._run_ios_release(
            "verify-appstore-live",
            "--version", "3.5.0",
            "--build-number", "238",
            "--source-root", str(self.source_root),
            "--key-id", "KEY1",
            "--issuer-id", "ISS1",
            "--key-path", str(self.key),
            "--api-base", self.base,
            "--receipt", str(live_receipt),
            "--fixture",
        )
        live = json.loads(live_receipt.read_text(encoding="utf-8"))
        self.assertEqual(live["previous_live_version"], "3.3.0")
        self.assertEqual(live["previous_live_build"], 233)

        # When 3.3.0 is absent and only removed-only / pre-order-withdrawn 3.4.0 exists,
        # --allow-initial-release must still fail closed.
        self.state["asc_versions"] = [self.state["asc_versions"][1], self.state["asc_versions"][2]]
        self._run_ios_release(
            "verify-appstore-live",
            "--version", "3.5.0",
            "--build-number", "238",
            "--source-root", str(self.source_root),
            "--key-id", "KEY1",
            "--issuer-id", "ISS1",
            "--key-path", str(self.key),
            "--api-base", self.base,
            "--receipt", str(live_receipt),
            "--allow-initial-release",
            "--fixture",
            expect_ok=False,
        )

    def test_failure_modes_non_live_ambiguous_tampered_and_downgrade(self):
        self._checkout_sha(self.sha_350)
        live_receipt = self.tmp / "live-fail.json"

        # F1: Reject non-live App Store states
        for bad_state in (
            "PREPARE_FOR_SUBMISSION",
            "WAITING_FOR_REVIEW",
            "IN_REVIEW",
            "PENDING_DEVELOPER_RELEASE",
            "PENDING_APPLE_RELEASE",
            "PROCESSING_FOR_APP_STORE",
            "REJECTED",
        ):
            self.state["asc_versions"][2]["attributes"]["appStoreState"] = bad_state
            res = self._run_ios_release(
                "verify-appstore-live",
                "--version", "3.5.0",
                "--build-number", "238",
                "--source-root", str(self.source_root),
                "--key-id", "KEY1",
                "--issuer-id", "ISS1",
                "--key-path", str(self.key),
                "--api-base", self.base,
                "--receipt", str(live_receipt),
                "--fixture",
                expect_ok=False,
            )
            self.assertEqual(json.loads(live_receipt.read_text(encoding="utf-8"))["status"], "failed")
            self.assertEqual(self.state["promote_calls"], [])

        # Restore READY_FOR_SALE but test missing baseline without --allow-initial-release (F6)
        self.state["asc_versions"][2]["attributes"]["appStoreState"] = "READY_FOR_SALE"
        saved_versions = list(self.state["asc_versions"])
        self.state["asc_versions"] = [saved_versions[2]]
        res = self._run_ios_release(
            "verify-appstore-live",
            "--version", "3.5.0",
            "--build-number", "238",
            "--source-root", str(self.source_root),
            "--key-id", "KEY1",
            "--issuer-id", "ISS1",
            "--key-path", str(self.key),
            "--api-base", self.base,
            "--receipt", str(live_receipt),
            "--fixture",
            expect_ok=False,
        )
        self.assertIn("initial", res.stderr.lower())
        self.state["asc_versions"] = saved_versions

        # Generate valid live receipt for promote failure tests
        self._run_ios_release(
            "verify-appstore-live",
            "--version", "3.5.0",
            "--build-number", "238",
            "--source-root", str(self.source_root),
            "--key-id", "KEY1",
            "--issuer-id", "ISS1",
            "--key-path", str(self.key),
            "--api-base", self.base,
            "--receipt", str(live_receipt),
            "--fixture",
        )

        # F7: Read-back tampering fails closed and writes status: "failed" receipt
        self.state["tamper_public_changelog"] = True
        promote_receipt = self.tmp / "promote-fail.json"
        res = self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--forward-only",
            "--receipt", str(promote_receipt),
            "--fixture",
            expect_ok=False,
        )
        self.assertIn("read-back", res.stderr.lower())
        self.assertEqual(json.loads(promote_receipt.read_text(encoding="utf-8"))["status"], "failed")
        self.assertNotIn("fixture-secret-xyz", res.stderr)
        self.state["tamper_public_changelog"] = False

        # F4: --forward-only rejects downgrade when ios/stable already holds 3.6.0
        self.state["channels"]["ios/stable"]["currentVersion"] = "3.6.0"
        self.state["channels"]["ios/stable"]["currentBuildNumber"] = "240"
        res = self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base,
            "--public", self.base,
            "--forward-only",
            "--receipt", str(promote_receipt),
            "--fixture",
            expect_ok=False,
        )
        self.assertIn("downgrade", res.stderr.lower())

        # F10: --fixture rejects non-loopback URLs before transport (including verify-appstore-live, promote, and redirects)
        guard_dir = self.tmp / "transport-guard"
        guard_dir.mkdir()
        (guard_dir / "sitecustomize.py").write_text(
            "from urllib import request\n"
            "from urllib.error import URLError\n"
            "def deny(self, url, *args, **kwargs):\n"
            "    target = url if isinstance(url, str) else url.full_url\n"
            "    if not target.startswith('http://127.0.0.1:'):\n"
            "        raise URLError('TEST_TRANSPORT_BLOCK: ' + target)\n"
            "    return orig_open(self, url, *args, **kwargs)\n"
            "orig_open = request.OpenerDirector.open\n"
            "request.OpenerDirector.open = deny\n",
            encoding="utf-8",
        )
        guard_env = {**self.env, "PYTHONPATH": str(guard_dir)}
        for cmd in (
            [
                "verify-appstore-live",
                "--version", "3.5.0", "--build-number", "238",
                "--source-root", str(self.source_root),
                "--key-id", "KEY1", "--issuer-id", "ISS1", "--key-path", str(self.key),
                "--api-base", "https://outside-fixture.invalid",
                "--receipt", str(self.tmp / "live-bad-url.json"),
                "--fixture",
            ],
            [
                "promote",
                "--live-receipt", str(live_receipt),
                "--source-root", str(self.source_root),
                "--admin", "https://release-admin.uniclipboard.app",
                "--public", self.base,
                "--forward-only",
                "--receipt", str(promote_receipt),
                "--fixture",
            ],
        ):
            bad_res = subprocess.run(
                [sys.executable, "-B", str(ROOT / "tools/release/ios_release.py"), *cmd],
                capture_output=True, text=True, env=guard_env, timeout=15,
            )
            self.assertNotEqual(bad_res.returncode, 0, bad_res.stdout)
            self.assertNotIn("TEST_TRANSPORT_BLOCK", bad_res.stderr)

        # Reject mismatched source_sha / workflow run / attempt on live receipt.
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--expected-source-sha", "0" * 40,
            "--admin", self.base,
            "--public", self.base,
            "--forward-only",
            "--receipt", str(self.tmp / "promote-bad-sha.json"),
            "--fixture",
            expect_ok=False,
        )

        # Reject ASC HTTP 302 redirect from loopback fixture to external host before dialing redirect target.
        class AscRedirectHandler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                self.send_response(302)
                self.send_header("Location", "https://outside-fixture.invalid/v1/apps")
                self.end_headers()

        redir_srv = ThreadingHTTPServer(("127.0.0.1", 0), AscRedirectHandler)
        threading.Thread(target=redir_srv.serve_forever, daemon=True).start()
        try:
            redir_res = subprocess.run(
                [
                    sys.executable, "-B", str(ROOT / "tools/release/ios_release.py"),
                    "verify-appstore-live",
                    "--version", "3.5.0", "--build-number", "238",
                    "--source-root", str(self.source_root),
                    "--key-id", "KEY1", "--issuer-id", "ISS1", "--key-path", str(self.key),
                    "--api-base", f"http://127.0.0.1:{redir_srv.server_port}",
                    "--receipt", str(self.tmp / "live-redir.json"),
                    "--fixture",
                ],
                capture_output=True, text=True, env=guard_env, timeout=15,
            )
            self.assertNotEqual(redir_res.returncode, 0, redir_res.stdout)
            self.assertNotIn("TEST_TRANSPORT_BLOCK", redir_res.stderr)
        finally:
            redir_srv.shutdown()
            redir_srv.server_close()

    def test_workflow_wiring(self):
        promote_wf = load_yaml(PROMOTE_IOS_WORKFLOW)
        self.assertEqual(promote_wf["concurrency"]["group"], "ios-stable-promote")
        jobs = promote_wf["jobs"]
        self.assertEqual(jobs["verify-appstore-live"]["environment"], "mobile-ios")
        self.assertEqual(jobs["promote"]["environment"], "Production")
        self.assertEqual(jobs["promote"]["needs"], ["verify-appstore-live", "release-gate"])

        verify_steps = jobs["verify-appstore-live"]["steps"]
        verify_checkouts = [s for s in verify_steps if s.get("uses", "").startswith("actions/checkout@")]
        self.assertGreaterEqual(len(verify_checkouts), 2)
        self.assertEqual(verify_checkouts[0]["with"].get("ref"), "${{ github.sha }}")
        self.assertEqual(verify_checkouts[0]["with"].get("sparse-checkout"), "tools")
        self.assertEqual(verify_checkouts[1]["with"].get("path"), "candidate-source")
        self.assertIn("refs/tags/ios/v", verify_checkouts[1]["with"].get("ref", ""))
        verify_run = "\n".join(step.get("run", "") for step in verify_steps)
        self.assertIn("candidate-source", verify_run)

        # Producer must export verify_run_attempt and consumer must NOT download using its own github.run_attempt.
        verify_outputs = jobs["verify-appstore-live"]["outputs"]
        self.assertIn("verify_run_attempt", verify_outputs)
        self.assertIn("live_receipt_sha256", verify_outputs)
        upload_step = next(s for s in verify_steps if s.get("uses", "").startswith("actions/upload-artifact@"))
        download_step = next(s for s in jobs["promote"]["steps"] if s.get("uses", "").startswith("actions/download-artifact@"))
        upload_name = upload_step["with"]["name"]
        download_name = download_step["with"]["name"]
        self.assertNotIn("github.run_attempt", download_name)
        self.assertIn("needs.verify-appstore-live.outputs.verify_run_attempt", download_name)
        for verify_attempt, promote_attempt in (("1", "1"), ("1", "2"), ("2", "2")):
            uploaded = upload_name.replace("${{ github.run_id }}", "1234").replace("${{ github.run_attempt }}", verify_attempt)
            downloaded = (
                download_name.replace("${{ github.run_id }}", "1234")
                .replace("${{ needs.verify-appstore-live.outputs.verify_run_attempt }}", verify_attempt)
                .replace("${{ github.run_attempt }}", promote_attempt)
            )
            self.assertEqual(uploaded, downloaded)

        promote_steps = jobs["promote"]["steps"]
        promote_checkouts = [s for s in promote_steps if s.get("uses", "").startswith("actions/checkout@")]
        self.assertGreaterEqual(len(promote_checkouts), 2)
        self.assertEqual(promote_checkouts[0]["with"].get("ref"), "${{ github.sha }}")
        self.assertEqual(promote_checkouts[0]["with"].get("sparse-checkout"), "tools")
        self.assertEqual(promote_checkouts[1]["with"].get("path"), "candidate-source")
        promote_run = "\n".join(step.get("run", "") for step in promote_steps)
        self.assertIn("mkdir -p dist", promote_run)
        self.assertIn("ios_release.py promote", promote_run)
        self.assertIn("ios_release.py github", promote_run)
        self.assertIn("candidate-source", promote_run)
        self.assertEqual(
            jobs["verify-appstore-live"].get("env", {}).get("UNIC_RELEASE_SOURCE_ROOT"),
            "${{ github.workspace }}/candidate-source",
        )
        self.assertEqual(
            jobs["promote"].get("env", {}).get("UNIC_RELEASE_SOURCE_ROOT"),
            "${{ github.workspace }}/candidate-source",
        )

        prepare_wf = load_yaml(PREPARE_APPSTORE_WORKFLOW)
        self.assertEqual(prepare_wf["jobs"]["prepare"]["environment"], "mobile-ios")
        prepare_run = "\n".join(step.get("run", "") for step in prepare_wf["jobs"]["prepare"]["steps"])
        self.assertIn("ASC_KEY_ID", json.dumps(prepare_wf["jobs"]["prepare"]))

        release_ios_raw = RELEASE_IOS_WORKFLOW.read_text(encoding="utf-8")
        self.assertNotIn("/promote", release_ios_raw)
        self.assertNotIn("ios/stable", release_ios_raw)
        release_wf = load_yaml(RELEASE_IOS_WORKFLOW)
        deliver_steps = {s.get("name"): s for s in release_wf["jobs"]["deliver"]["steps"]}
        self.assertIn("--channel alpha", deliver_steps["Publish signed IPA"]["run"])

        checks_wf = load_yaml(RELEASE_CHECKS_WORKFLOW)
        steps_run = "\n".join(
            s.get("run", "") for s in checks_wf["jobs"]["release-metadata-and-tooling"]["steps"]
        )
        self.assertIn("ios_stable_promotion_test.py", steps_run)

    def test_github_version_changelog_rejects_paired_deletion_of_tagged_and_untagged_builds(self):
        self._checkout_sha(self.sha_350)
        # Create a derived branch commit at 3.5.0-build.238 where tagged 234 files are both deleted.
        subprocess.run(["git", "-C", str(self.source_root), "checkout", "-B", "missing-234"], check=True, capture_output=True)
        (self.source_root / "release/changelogs/ios/v3.4.0-build.234.md").unlink()
        (self.source_root / "release/changelogs/ios/v3.4.0-build.234.zh.md").unlink()
        sha_missing_234 = commit_fixture_source(self.source_root, "Delete 234 pair")
        with self.assertRaises(ValueError):
            github_desktop.version_changelog(
                {"version": "3.5.0", "build_number": 238, "source_sha": sha_missing_234},
                self.source_root,
                "ios",
                after_version_build=("3.3.0", 233),
            )

        # Reset to sha_350 and delete untagged build 236 pair.
        self._checkout_sha(self.sha_350)
        subprocess.run(["git", "-C", str(self.source_root), "checkout", "-B", "missing-236"], check=True, capture_output=True)
        (self.source_root / "release/changelogs/ios/v3.5.0-build.236.md").unlink()
        (self.source_root / "release/changelogs/ios/v3.5.0-build.236.zh.md").unlink()
        sha_missing_236 = commit_fixture_source(self.source_root, "Delete 236 pair")
        with self.assertRaises(ValueError):
            github_desktop.version_changelog(
                {"version": "3.5.0", "build_number": 238, "source_sha": sha_missing_236},
                self.source_root,
                "ios",
                after_version_build=("3.3.0", 233),
            )

    def test_default_retry_protects_manual_edits_rollbacks_aba_and_concurrency_with_human_takeover(self):
        self._checkout_sha(self.sha_350)
        live_receipt = self.tmp / "live-safe.json"
        promote_receipt = self.tmp / "promote-safe.json"
        self._run_ios_release(
            "verify-appstore-live",
            "--version", "3.5.0", "--build-number", "238",
            "--source-root", str(self.source_root),
            "--key-id", "KEY1", "--issuer-id", "ISS1", "--key-path", str(self.key),
            "--api-base", self.base, "--receipt", str(live_receipt), "--fixture",
        )

        # Helper to simulate an operator action directly against the FlareRelease state.
        def _cl_sha(cl):
            return hashlib.sha256(
                json.dumps(
                    {"en": cl["en"], "zh": cl["zh"]},
                    ensure_ascii=False,
                    separators=(",", ":"),
                    sort_keys=True,
                ).encode("utf-8")
            ).hexdigest()

        # F5: Default promote writes rev 9 (after starting at rev 8), readback 500, then human edits changelog (rev 10).
        self.state["channels"]["ios/stable"]["internalRevision"] = 8
        self.state["fail_public_readback_count"] = 1
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--receipt", str(promote_receipt), "--fixture",
            expect_ok=False,
        )
        self.assertEqual(self.state["channels"]["ios/stable"]["internalRevision"], 9)
        orig_cl = dict(self.state["changelogs"]["rel-238"])
        edited_cl = {"en": "## v3.5.0\n\n### Fixes\n\n- Manual human edit", "zh": "## v3.5.0\n\n### 修复\n\n- 人工编辑日志"}
        self.state["changelogs"]["rel-238"] = edited_cl
        self.state["channels"]["ios/stable"]["internalRevision"] = 10
        self.state["activity_logs"].insert(0, {
            "actor": "admin@example.com",
            "action": "channel.promoted",
            "productId": "ios",
            "channelId": "ios/stable",
            "releaseId": "rel-238",
            "afterState": {
                "releaseId": "rel-238",
                "pointerChanged": False,
                "unchangedPointer": True,
                "changelogUpdated": True,
                "changelogSha256": _cl_sha(edited_cl),
                "channelRevisions": {"ios/stable": {"before": 9, "after": 10}},
            },
            "affectedChannels": ["ios/stable"],
            "result": "succeeded",
        })

        # Same default retry MUST fail closed without calling POST /promote or overwriting rev 10 / edited_cl.
        calls_before = len(self.state["promote_calls"])
        res_edit = self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--receipt", str(promote_receipt), "--fixture",
            expect_ok=False,
        )
        self.assertEqual(len(self.state["promote_calls"]), calls_before)
        self.assertEqual(self.state["channels"]["ios/stable"]["internalRevision"], 10)
        self.assertEqual(self.state["changelogs"]["rel-238"], edited_cl)
        self.assertIn("--expected-revision 10", res_edit.stderr)

        # F7 (Content ABA): human reverts back to orig_cl at rev 11 -> default retry MUST STILL fail closed!
        self.state["changelogs"]["rel-238"] = orig_cl
        self.state["channels"]["ios/stable"]["internalRevision"] = 11
        self.state["activity_logs"].insert(0, {
            "actor": "admin@example.com",
            "action": "channel.promoted",
            "productId": "ios",
            "channelId": "ios/stable",
            "releaseId": "rel-238",
            "afterState": {
                "releaseId": "rel-238",
                "pointerChanged": False,
                "unchangedPointer": True,
                "changelogUpdated": True,
                "changelogSha256": _cl_sha(orig_cl),
                "channelRevisions": {"ios/stable": {"before": 10, "after": 11}},
            },
            "affectedChannels": ["ios/stable"],
            "result": "succeeded",
        })
        calls_before = len(self.state["promote_calls"])
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--receipt", str(promote_receipt), "--fixture",
            expect_ok=False,
        )
        self.assertEqual(len(self.state["promote_calls"]), calls_before)
        self.assertEqual(self.state["channels"]["ios/stable"]["internalRevision"], 11)

        # Explicit human takeover with --expected-revision 11 succeeds.
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--expected-revision", "11",
            "--receipt", str(promote_receipt), "--fixture",
        )
        self.assertEqual(json.loads(promote_receipt.read_text(encoding="utf-8"))["status"], "promoted")

        # F6 (Rollback away): 238 -> rollback 237 -> default retry for 238 MUST fail closed.
        self.state["channels"]["ios/stable"].update({
            "internalRevision": 12,
            "currentReleaseId": "rel-237",
            "previousReleaseId": "rel-238",
            "currentVersion": "3.5.0",
            "currentBuildNumber": "237",
        })
        self.state["channels"]["ios/stable"]["history"].insert(0, {
            "channelId": "ios/stable", "releaseId": "rel-237", "version": "3.5.0", "buildNumber": "237", "action": "rollback",
        })
        self.state["activity_logs"].insert(0, {
            "actor": "admin@example.com",
            "action": "channel.rollback",
            "productId": "ios",
            "channelId": "ios/stable",
            "releaseId": "rel-237",
            "afterState": {
                "releaseId": "rel-237",
                "channelRevisions": {"ios/stable": {"before": 11, "after": 12}},
            },
            "affectedChannels": ["ios/stable"],
            "result": "succeeded",
        })
        self.state["changelogs"].pop("rel-238", None)
        calls_before = len(self.state["promote_calls"])
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--receipt", str(promote_receipt), "--fixture",
            expect_ok=False,
        )
        self.assertEqual(len(self.state["promote_calls"]), calls_before)
        self.assertEqual(self.state["channels"]["ios/stable"]["currentReleaseId"], "rel-237")

        # F7 (Pointer ABA): promote 238 again manually after rollback -> default retry MUST fail closed.
        self.state["channels"]["ios/stable"].update({
            "internalRevision": 13,
            "currentReleaseId": "rel-238",
            "previousReleaseId": "rel-237",
            "currentVersion": "3.5.0",
            "currentBuildNumber": "238",
        })
        self.state["changelogs"]["rel-238"] = orig_cl
        self.state["activity_logs"].insert(0, {
            "actor": "admin@example.com",
            "action": "channel.promoted",
            "productId": "ios",
            "channelId": "ios/stable",
            "releaseId": "rel-238",
            "afterState": {
                "releaseId": "rel-238",
                "pointerChanged": True,
                "changelogUpdated": True,
                "changelogSha256": _cl_sha(orig_cl),
                "channelRevisions": {"ios/stable": {"before": 12, "after": 13}},
            },
            "affectedChannels": ["ios/stable"],
            "result": "succeeded",
        })
        calls_before = len(self.state["promote_calls"])
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--receipt", str(promote_receipt), "--fixture",
            expect_ok=False,
        )
        self.assertEqual(len(self.state["promote_calls"]), calls_before)

        # F6 (Rollback back to target): 238 -> 239 -> rollback 238 -> default retry MUST fail closed.
        self.state["activity_logs"] = [
            {
                "actor": "admin@example.com",
                "action": "channel.rollback",
                "productId": "ios",
                "channelId": "ios/stable",
                "releaseId": "rel-238",
                "afterState": {
                    "releaseId": "rel-238",
                    "channelRevisions": {"ios/stable": {"before": 12, "after": 13}},
                },
                "affectedChannels": ["ios/stable"],
                "result": "succeeded",
            }
        ]
        self.state["channels"]["ios/stable"]["previousReleaseId"] = "rel-239"
        calls_before = len(self.state["promote_calls"])
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--receipt", str(promote_receipt), "--fixture",
            expect_ok=False,
        )
        self.assertEqual(len(self.state["promote_calls"]), calls_before)

        # F9a: Fresh promotion of 238 when an EARLIER release (237->236) had been rolled back MUST succeed!
        self.state["channels"]["ios/stable"] = {
            "id": "ios/stable",
            "internalRevision": 5,
            "currentReleaseId": "rel-236",
            "previousReleaseId": "rel-237",
            "currentVersion": "3.5.0",
            "currentBuildNumber": "236",
            "history": [
                {"channelId": "ios/stable", "releaseId": "rel-236", "version": "3.5.0", "buildNumber": "236", "action": "rollback"},
                {"channelId": "ios/stable", "releaseId": "rel-237", "version": "3.5.0", "buildNumber": "237", "action": "promote"},
            ],
        }
        self.state["activity_logs"] = [
            {
                "actor": "admin@example.com",
                "action": "channel.rollback",
                "productId": "ios",
                "channelId": "ios/stable",
                "releaseId": "rel-236",
                "afterState": {
                    "releaseId": "rel-236",
                    "channelRevisions": {"ios/stable": {"before": 4, "after": 5}},
                },
                "affectedChannels": ["ios/stable"],
                "result": "succeeded",
            },
            {
                "actor": "admin@example.com",
                "action": "channel.promoted",
                "productId": "ios",
                "channelId": "ios/stable",
                "releaseId": "rel-237",
                "afterState": {
                    "releaseId": "rel-237",
                    "pointerChanged": True,
                    "changelogUpdated": False,
                    "changelogSha256": None,
                    "channelRevisions": {"ios/stable": {"before": 3, "after": 4}},
                },
                "affectedChannels": ["ios/stable"],
                "result": "succeeded",
            },
        ]
        self.state["changelogs"].pop("rel-238", None)
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--receipt", str(promote_receipt), "--fixture",
        )
        self.assertEqual(self.state["channels"]["ios/stable"]["currentReleaseId"], "rel-238")

        # F9b: Initial changelog backfill when rel-238 was promoted without changelog (changelog is None) MUST succeed!
        self.state["changelogs"].pop("rel-238", None)
        self.state["activity_logs"] = [
            {
                "actor": "admin@example.com",
                "action": "channel.promoted",
                "productId": "ios",
                "channelId": "ios/stable",
                "releaseId": "rel-238",
                "afterState": {
                    "releaseId": "rel-238",
                    "pointerChanged": True,
                    "changelogUpdated": False,
                    "changelogSha256": None,
                    "channelRevisions": {"ios/stable": {"before": 5, "after": 6}},
                },
                "affectedChannels": ["ios/stable"],
                "result": "succeeded",
            }
        ]
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--receipt", str(promote_receipt), "--fixture",
        )
        self.assertEqual(self.state["changelogs"]["rel-238"], orig_cl)

        # F8 (TOCTOU concurrent write): concurrent human edit between preflight GET and POST /promote returns 409 and preserves human edit!
        def inject_concurrent_edit(st_dict, _payload):
            st_dict["changelogs"]["rel-238"] = edited_cl
            st_dict["channels"]["ios/stable"]["internalRevision"] += 1

        self.state["before_promote_hook"] = inject_concurrent_edit
        res_race = self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--receipt", str(promote_receipt), "--fixture",
            expect_ok=False,
        )
        self.assertEqual(json.loads(promote_receipt.read_text(encoding="utf-8"))["status"], "failed")
        self.assertEqual(self.state["changelogs"]["rel-238"], edited_cl)
        self.assertIn("409", res_race.stderr)

    def test_fixture_proxy_env_isolated_for_live_and_promote(self):
        self._checkout_sha(self.sha_350)
        guard_dir = self.tmp / "proxy-socket-guard"
        guard_dir.mkdir()
        (guard_dir / "sitecustomize.py").write_text(
            "import sys\n"
            "def hook(event, args):\n"
            "    if event == 'socket.connect':\n"
            "        addr = args[1]\n"
            "        host = addr[0] if isinstance(addr, tuple) and addr else str(addr)\n"
            "        if host != '127.0.0.1':\n"
            "            raise RuntimeError(f'SOCKET_NON_LOOPBACK:{host}')\n"
            "sys.addaudithook(hook)\n",
            encoding="utf-8",
        )
        proxy_env = {
            **self.env,
            "PYTHONPATH": str(guard_dir),
            "http_proxy": "http://192.0.2.1:45124",
            "HTTP_PROXY": "http://192.0.2.1:45124",
            "https_proxy": "http://192.0.2.1:45124",
            "HTTPS_PROXY": "http://192.0.2.1:45124",
            "no_proxy": "",
            "NO_PROXY": "",
        }
        live_receipt = self.tmp / "live-proxy.json"
        promote_receipt = self.tmp / "promote-proxy.json"
        for cmd in (
            [
                "verify-appstore-live",
                "--version", "3.5.0", "--build-number", "238",
                "--source-root", str(self.source_root),
                "--key-id", "KEY1", "--issuer-id", "ISS1", "--key-path", str(self.key),
                "--api-base", self.base, "--receipt", str(live_receipt), "--fixture",
            ],
            [
                "promote",
                "--live-receipt", str(live_receipt),
                "--source-root", str(self.source_root),
                "--admin", self.base, "--public", self.base, "--forward-only",
                "--receipt", str(promote_receipt), "--fixture",
            ],
        ):
            res = subprocess.run(
                [sys.executable, "-B", str(ROOT / "tools/release/ios_release.py"), *cmd],
                capture_output=True, text=True, env=proxy_env, timeout=30,
            )
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertNotIn("SOCKET_NON_LOOPBACK", res.stderr)

    def test_clamped_reads_explicit_recovery_and_same_ms_rollback_regressions(self):
        self._checkout_sha(self.sha_350)
        live_receipt = self.tmp / "live-reg.json"
        promote_receipt = self.tmp / "promote-reg.json"
        self._run_ios_release(
            "verify-appstore-live",
            "--version", "3.5.0", "--build-number", "238",
            "--source-root", str(self.source_root),
            "--key-id", "KEY1", "--issuer-id", "ISS1", "--key-path", str(self.key),
            "--api-base", self.base, "--receipt", str(live_receipt), "--fixture",
        )

        def _cl_sha(cl):
            return hashlib.sha256(
                json.dumps(
                    {"en": cl["en"], "zh": cl["zh"]},
                    ensure_ascii=False,
                    separators=(",", ":"),
                    sort_keys=True,
                ).encode("utf-8")
            ).hexdigest()

        canonical_cl = github_desktop.version_changelog(
            {"version": "3.5.0", "build_number": 238, "source_sha": self.sha_350},
            self.source_root,
            "ios",
            after_version_build=("3.3.0", 233),
        )
        canonical_sha = _cl_sha(canonical_cl)
        manual_cl = {"en": "### Fixes\n\n- Manual admin save.", "zh": "### 修复\n\n- 管理员人工保存。"}
        manual_sha = _cl_sha(manual_cl)

        # Regression 1 (replay-between-reads): concurrent write between Read 1 (channel) and Read 2 (detail),
        # or Read 2 and Read 3 (activity), or Read 3 and Read 4 (channel) MUST abort preflight with 0 POSTs.
        for hook_key, hook_list in (
            ("on_detail_get_hooks", True),
            ("on_activity_get_hooks", True),
            ("on_channel_get_hooks", "second"),
        ):
            self.state["channels"]["ios/stable"] = {
                "id": "ios/stable",
                "internalRevision": 2,
                "currentReleaseId": "rel-238",
                "previousReleaseId": "rel-233",
                "currentVersion": "3.5.0",
                "currentBuildNumber": "238",
                "history": [{"channelId": "ios/stable", "releaseId": "rel-238", "version": "3.5.0", "buildNumber": "238", "action": "promote"}],
            }
            self.state["changelogs"].pop("rel-238", None)
            self.state["activity_logs"] = [
                {
                    "actor": "ci",
                    "action": "channel.promoted",
                    "productId": "ios",
                    "channelId": "ios/stable",
                    "releaseId": "rel-238",
                    "afterState": {
                        "releaseId": "rel-238",
                        "pointerChanged": True,
                        "changelogUpdated": False,
                        "changelogSha256": None,
                        "channelRevisions": {"ios/stable": {"before": 1, "after": 2}},
                    },
                    "affectedChannels": ["ios/stable"],
                    "result": "succeeded",
                }
            ]

            def _inject_admin_save(st_dict):
                st_dict["changelogs"]["rel-238"] = manual_cl
                st_dict["channels"]["ios/stable"]["internalRevision"] = 3
                st_dict["activity_logs"].insert(0, {
                    "actor": "admin@example.com",
                    "action": "channel.promoted",
                    "productId": "ios",
                    "channelId": "ios/stable",
                    "releaseId": "rel-238",
                    "afterState": {
                        "releaseId": "rel-238",
                        "pointerChanged": False,
                        "unchangedPointer": True,
                        "changelogUpdated": True,
                        "changelogSha256": manual_sha,
                        "channelRevisions": {"ios/stable": {"before": 2, "after": 3}},
                    },
                    "affectedChannels": ["ios/stable"],
                    "result": "succeeded",
                })

            if hook_list == "second":
                self.state["on_channel_get_hooks"] = [lambda _st: None, _inject_admin_save]
            else:
                self.state[hook_key] = [_inject_admin_save]

            calls_before = len(self.state["promote_calls"])
            self._run_ios_release(
                "promote",
                "--live-receipt", str(live_receipt),
                "--source-root", str(self.source_root),
                "--admin", self.base, "--public", self.base, "--forward-only",
                "--receipt", str(promote_receipt), "--fixture",
                expect_ok=False,
            )
            self.state.pop("on_detail_get_hooks", None)
            self.state.pop("on_activity_get_hooks", None)
            self.state.pop("on_channel_get_hooks", None)
            self.assertEqual(len(self.state["promote_calls"]), calls_before, f"POST fired during {hook_key}")
            self.assertEqual(self.state["channels"]["ios/stable"]["internalRevision"], 3)
            self.assertEqual(self.state["changelogs"]["rel-238"], manual_cl)
            self.assertEqual(json.loads(promote_receipt.read_text(encoding="utf-8"))["status"], "failed")

        # Regression 2 (replay-history-serial): manual edit at rev 3->4, then explicit takeover --expected-revision 4
        # commits rev 5, readback fails 500 -> exact same --expected-revision 4 retry MUST succeed at rev 5!
        self.state["channels"]["ios/stable"] = {
            "id": "ios/stable",
            "internalRevision": 4,
            "currentReleaseId": "rel-238",
            "previousReleaseId": "rel-233",
            "currentVersion": "3.5.0",
            "currentBuildNumber": "238",
            "history": [{"channelId": "ios/stable", "releaseId": "rel-238", "version": "3.5.0", "buildNumber": "238", "action": "promote"}],
        }
        self.state["changelogs"]["rel-238"] = manual_cl
        self.state["activity_logs"] = [
            {
                "actor": "admin@example.com",
                "action": "channel.promoted",
                "productId": "ios",
                "channelId": "ios/stable",
                "releaseId": "rel-238",
                "afterState": {
                    "releaseId": "rel-238",
                    "pointerChanged": False,
                    "unchangedPointer": True,
                    "changelogUpdated": True,
                    "changelogSha256": manual_sha,
                    "channelRevisions": {"ios/stable": {"before": 3, "after": 4}},
                },
                "affectedChannels": ["ios/stable"],
                "result": "succeeded",
            },
            {
                "actor": "fixture",
                "action": "channel.promoted",
                "productId": "ios",
                "channelId": "ios/stable",
                "releaseId": "rel-238",
                "afterState": {
                    "releaseId": "rel-238",
                    "pointerChanged": False,
                    "unchangedPointer": True,
                    "changelogUpdated": True,
                    "changelogSha256": canonical_sha,
                    "channelRevisions": {"ios/stable": {"before": 2, "after": 3}},
                },
                "affectedChannels": ["ios/stable"],
                "result": "succeeded",
            },
        ]
        self.state["fail_public_readback_count"] = 1
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--expected-revision", "4",
            "--receipt", str(promote_receipt), "--fixture",
            expect_ok=False,
        )
        self.assertEqual(self.state["channels"]["ios/stable"]["internalRevision"], 5)
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--expected-revision", "4",
            "--receipt", str(promote_receipt), "--fixture",
        )
        self.assertEqual(self.state["channels"]["ios/stable"]["internalRevision"], 5)
        self.assertEqual(json.loads(promote_receipt.read_text(encoding="utf-8"))["status"], "promoted")

        # Post-takeover trailing no-op rollback (5->5) MUST reject --expected-revision 4 without POST!
        self.state["activity_logs"].insert(0, {
            "actor": "admin@example.com",
            "action": "channel.rollback",
            "productId": "ios",
            "channelId": "ios/stable",
            "releaseId": "rel-238",
            "afterState": {
                "releaseId": "rel-238",
                "unchanged": True,
                "channelRevisions": {"ios/stable": {"before": 5, "after": 5}},
            },
            "affectedChannels": ["ios/stable"],
            "result": "succeeded",
        })
        calls_before = len(self.state["promote_calls"])
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--expected-revision", "4",
            "--receipt", str(promote_receipt), "--fixture",
            expect_ok=False,
        )
        self.assertEqual(len(self.state["promote_calls"]), calls_before)

        # Regression 3 (replay-fixed-clock-retry): same-ms 238 backfill (2->3) -> 239 promote (3->4)
        # -> 238 rollback (4->5) -> 238 no-op promote (5->5): --expected-revision 4 MUST be rejected before POST!
        self.state["channels"]["ios/stable"] = {
            "id": "ios/stable",
            "internalRevision": 5,
            "currentReleaseId": "rel-238",
            "previousReleaseId": "rel-239",
            "currentVersion": "3.5.0",
            "currentBuildNumber": "238",
            "history": [
                {"channelId": "ios/stable", "releaseId": "rel-238", "version": "3.5.0", "buildNumber": "238", "action": "rollback"},
                {"channelId": "ios/stable", "releaseId": "rel-239", "version": "3.6.0", "buildNumber": "239", "action": "promote"},
            ],
        }
        self.state["changelogs"]["rel-238"] = canonical_cl
        self.state["activity_logs"] = [
            {
                "actor": "fixture",
                "action": "channel.promoted",
                "productId": "ios",
                "channelId": "ios/stable",
                "releaseId": "rel-238",
                "afterState": {
                    "releaseId": "rel-238",
                    "pointerChanged": False,
                    "unchanged": True,
                    "changelogSha256": canonical_sha,
                    "channelRevisions": {"ios/stable": {"before": 5, "after": 5}},
                },
                "affectedChannels": ["ios/stable"],
                "result": "succeeded",
                "createdAt": "2026-12-10T09:00:00.000Z",
            },
            {
                "actor": "fixture",
                "action": "channel.rollback",
                "productId": "ios",
                "channelId": "ios/stable",
                "releaseId": "rel-238",
                "afterState": {
                    "releaseId": "rel-238",
                    "channelRevisions": {"ios/stable": {"before": 4, "after": 5}},
                },
                "affectedChannels": ["ios/stable"],
                "result": "succeeded",
                "createdAt": "2026-12-10T09:00:00.000Z",
            },
            {
                "actor": "fixture",
                "action": "channel.promoted",
                "productId": "ios",
                "channelId": "ios/stable",
                "releaseId": "rel-239",
                "afterState": {
                    "releaseId": "rel-239",
                    "pointerChanged": True,
                    "changelogUpdated": False,
                    "changelogSha256": None,
                    "channelRevisions": {"ios/stable": {"before": 3, "after": 4}},
                },
                "affectedChannels": ["ios/stable"],
                "result": "succeeded",
                "createdAt": "2026-12-10T09:00:00.000Z",
            },
            {
                "actor": "fixture",
                "action": "channel.promoted",
                "productId": "ios",
                "channelId": "ios/stable",
                "releaseId": "rel-238",
                "afterState": {
                    "releaseId": "rel-238",
                    "pointerChanged": False,
                    "unchangedPointer": True,
                    "changelogUpdated": True,
                    "changelogSha256": canonical_sha,
                    "channelRevisions": {"ios/stable": {"before": 2, "after": 3}},
                },
                "affectedChannels": ["ios/stable"],
                "result": "succeeded",
                "createdAt": "2026-12-10T09:00:00.000Z",
            },
        ]
        calls_before = len(self.state["promote_calls"])
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--expected-revision", "4",
            "--receipt", str(promote_receipt), "--fixture",
            expect_ok=False,
        )
        self.assertEqual(len(self.state["promote_calls"]), calls_before)

        # Regression 4 (coincidental content match): 4->5 promote omitted changelog (changelogSha256=None),
        # while rel-238 still holds canonical_cl from earlier -> --expected-revision 4 MUST fail closed!
        self.state["activity_logs"] = [
            {
                "actor": "fixture",
                "action": "channel.promoted",
                "productId": "ios",
                "channelId": "ios/stable",
                "releaseId": "rel-238",
                "afterState": {
                    "releaseId": "rel-238",
                    "pointerChanged": True,
                    "changelogUpdated": False,
                    "changelogSha256": None,
                    "channelRevisions": {"ios/stable": {"before": 4, "after": 5}},
                },
                "affectedChannels": ["ios/stable"],
                "result": "succeeded",
            },
        ]
        calls_before = len(self.state["promote_calls"])
        self._run_ios_release(
            "promote",
            "--live-receipt", str(live_receipt),
            "--source-root", str(self.source_root),
            "--admin", self.base, "--public", self.base, "--forward-only",
            "--expected-revision", "4",
            "--receipt", str(promote_receipt), "--fixture",
            expect_ok=False,
        )
        self.assertEqual(len(self.state["promote_calls"]), calls_before)


if __name__ == "__main__":
    unittest.main()
