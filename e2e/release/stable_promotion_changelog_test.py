#!/usr/bin/env python3
"""Red-first tests for Desktop & Android stable promotion changelogs (F8-F12)."""

import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest
from urllib.parse import unquote, urlparse

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/release"))
sys.path.insert(0, str(ROOT / "tools/package"))


class StablePromotionChangelogTest(unittest.TestCase):
    def test_no_circular_import_between_desktop_release_and_github_desktop(self):
        code = (
            "import sys; sys.path.insert(0, 'tools/release'); "
            "import desktop_release, github_desktop; "
            "assert hasattr(desktop_release, 'promote') and hasattr(github_desktop, 'version_changelog')"
        )
        res = subprocess.run(
            [sys.executable, "-c", code],
            cwd=ROOT,
            capture_output=True,
            text=True,
        )
        self.assertEqual(res.returncode, 0, res.stderr)

        code_rev = (
            "import sys; sys.path.insert(0, 'tools/release'); "
            "import github_desktop, desktop_release; "
            "assert hasattr(desktop_release, 'promote') and hasattr(github_desktop, 'version_changelog')"
        )
        res_rev = subprocess.run(
            [sys.executable, "-c", code_rev],
            cwd=ROOT,
            capture_output=True,
            text=True,
        )
        self.assertEqual(res_rev.returncode, 0, res_rev.stderr)

    def _start_fixture_server(self):
        state = {
            "channels": {
                "desktop/stable": {
                    "internalRevision": 0,
                    "currentVersion": None,
                    "currentBuildNumber": None,
                    "release": None,
                },
                "desktop/alpha": {
                    "internalRevision": 0,
                    "currentVersion": None,
                    "currentBuildNumber": None,
                    "release": None,
                },
                "android/stable": {
                    "internalRevision": 0,
                    "currentVersion": None,
                    "currentBuildNumber": None,
                    "release": None,
                },
                "android/alpha": {
                    "internalRevision": 0,
                    "currentVersion": None,
                    "currentBuildNumber": None,
                    "release": None,
                },
            },
            "promote_requests": [],
            "tamper_feed_changelog": False,
            "omit_feed_changelog": False,
            "feeds": {},
        }

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def send_json(self, status, payload):
                raw = json.dumps(payload).encode()
                self.send_response(status)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def do_GET(self):
                path = unquote(urlparse(self.path).path)
                if path in ("/api/contract", "/contract"):
                    return self.send_json(
                        200,
                        {
                            "buildIdentity": "product-version-build-v1",
                            "products": ["desktop", "android", "ios"],
                            "channels": ["alpha", "stable"],
                        },
                    )
                if path.startswith("/api/channels/"):
                    cid = path.removeprefix("/api/channels/")
                    if cid in state["channels"]:
                        ch = state["channels"][cid]
                        return self.send_json(
                            200,
                            {
                                "data": {
                                    "internalRevision": ch["internalRevision"],
                                    "currentVersion": ch["currentVersion"],
                                    "currentBuildNumber": ch["currentBuildNumber"],
                                }
                            },
                        )
                if path.startswith("/v1/") and path.endswith(".json"):
                    parts = path.removeprefix("/v1/").removesuffix(".json").split("/")
                    if len(parts) == 2:
                        cid = f"{parts[0]}/{parts[1]}"
                        feed = state["feeds"].get(cid)
                        if not feed:
                            return self.send_json(404, {"error": "Not found"})
                        out = dict(feed)
                        if state["omit_feed_changelog"]:
                            out.pop("changelog", None)
                        elif state["tamper_feed_changelog"] and "changelog" in out:
                            out["changelog"] = {"en": "tampered", "zh": "被篡改"}
                        return self.send_json(200, out)
                return self.send_json(404, {"error": f"unhandled GET {path}"})

            def do_POST(self):
                path = unquote(urlparse(self.path).path)
                raw = self.rfile.read(int(self.headers["Content-Length"]))
                if path.startswith("/api/channels/") and path.endswith("/promote"):
                    cid = path.removeprefix("/api/channels/").removesuffix("/promote")
                    payload = json.loads(raw)
                    state["promote_requests"].append((cid, payload))
                    ch = state["channels"][cid]
                    if payload["expectedRevisions"][cid] != ch["internalRevision"]:
                        return self.send_json(409, {"error": "stale revision"})
                    ch["internalRevision"] += 1
                    feed = dict(state["feeds"][cid])
                    if "changelog" in payload:
                        feed["changelog"] = payload["changelog"]
                    state["feeds"][cid] = feed
                    ch["currentVersion"] = feed["version"]
                    ch["currentBuildNumber"] = feed["buildNumber"]
                    return self.send_json(
                        200, {"data": {"internalRevision": ch["internalRevision"]}}
                    )
                return self.send_json(404, {"error": f"unhandled POST {path}"})

        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        return server, f"http://127.0.0.1:{server.server_port}", state

    def _desktop_fixture(self, temp: Path, version: str, build_number: int, source_sha: str):
        import desktop_release as dr
        import desktop as pkg

        cli_path = temp / "cli.json"
        dr.save(
            cli_path,
            {
                "schema": 1,
                "product": "cli",
                "version": "2.0.0",
                "build_number": 1,
                "npm_version": "2.0.0-build.1",
                "source_clean": True,
                "targets": dr.TARGETS,
                "packages": [
                    {
                        "name": name,
                        "version": "2.0.0-build.1",
                        "file": name.rsplit("/", 1)[-1] + ".tgz",
                    }
                    for name in [
                        *(pkg.cli.package_name(t) for t in dr.TARGETS),
                        "@uniclipboard/cli",
                    ]
                ],
            },
        )
        cli_sha = pkg.sha(cli_path)
        artifacts = []
        for target in dr.TARGETS:
            os_name = target.split("-")[0]
            for fmt in sorted(dr.FORMATS[os_name]):
                blob = f"{target}-{fmt}-{version}-{build_number}".encode()
                fname = f"{target}.{fmt}"
                (temp / fname).write_bytes(blob)
                is_updater = fmt in ("app.tar.gz", "update.tar.gz")
                artifacts.append(
                    {
                        "target": target,
                        "format": fmt,
                        "file": fname,
                        "sha256": hashlib.sha256(blob).hexdigest(),
                        "size": len(blob),
                        "signature": "sig" if is_updater else "",
                        "updater": is_updater,
                    }
                )
        manifest_path = temp / "desktop-manifest.json"
        manifest_data = {
            "schema": 1,
            "product": "desktop",
            "version": version,
            "build_number": build_number,
            "source_sha": source_sha,
            "source_clean": True,
            "development": False,
            "cli_manifest_sha256": cli_sha,
            "targets": dr.TARGETS,
            "artifacts": artifacts,
        }
        dr.save(manifest_path, manifest_data)
        manifest_sha = pkg.sha(manifest_path)

        pub_path = temp / "desktop-pub.json"
        dr.save(
            pub_path,
            {
                "status": "available",
                "product": "desktop",
                "version": version,
                "build_number": build_number,
                "manifest_sha256": manifest_sha,
                "update_manifest_sha256": "a" * 64,
                "release": {"id": f"desktop-{version}-b{build_number}"},
                "fixture": True,
            },
        )
        acc_path = temp / "desktop-acc.json"
        dr.save(
            acc_path,
            {
                platform: {
                    "manifest_sha256": manifest_sha,
                    "evidence": "https://example.com/acc/" + platform,
                    "artifacts": [
                        {
                            "file": a["file"],
                            "sha256": a["sha256"],
                            "package_lifecycle": "passed",
                            "native_gui": "passed",
                        }
                        for a in artifacts
                        if a["target"].split("-")[0] == platform
                    ],
                }
                for platform in dr.FORMATS
            },
        )
        feed_template = {
            "product": "desktop",
            "version": version,
            "buildNumber": str(build_number),
            "notes": "Single build EN\n\n<!-- zh -->\n\n单构建 ZH",
            "artifacts": [
                {
                    "platform": a["target"],
                    "sha256": a["sha256"],
                    "updater": True,
                }
                for a in artifacts
                if a["updater"]
            ],
        }
        return manifest_path, pub_path, acc_path, cli_path, manifest_data, feed_template

    def _android_fixture(self, base: str, temp: Path, version: str, build_number: int, source_sha: str):
        import desktop_release as dr

        apk_bytes = f"apk-{version}-{build_number}".encode()
        apk_sha = hashlib.sha256(apk_bytes).hexdigest()
        apk_name = f"uniclipboard-{version}.apk"
        (temp / apk_name).write_bytes(apk_bytes)
        cand_path = temp / "android-candidate.json"
        cand_data = {
            "schema": 1,
            "platform": "android",
            "format": "apk",
            "version": version,
            "build_number": build_number,
            "source_sha": source_sha,
            "source_clean": True,
            "application_id": "app.uniclipboard.android",
            "architecture": "arm64-v8a",
            "artifact": {
                "name": apk_name,
                "sha256": apk_sha,
                "bytes": len(apk_bytes),
            },
        }
        dr.save(cand_path, cand_data)
        pub_path = temp / "android-pub.json"
        dr.save(
            pub_path,
            {
                "status": "available",
                "product": "android",
                "version": version,
                "build_number": build_number,
                "candidate_sha256": hashlib.sha256(cand_path.read_bytes()).hexdigest(),
                "release": {"id": f"android-{version}-b{build_number}"},
                "fixture": True,
            },
        )
        feed_template = {
            "product": "android",
            "version": version,
            "buildNumber": str(build_number),
            "notes": {"en": "Single build EN", "zh": "单构建 ZH"},
            "artifacts": [
                {
                    "filename": cand_data["artifact"]["name"],
                    "format": "apk",
                    "architecture": "arm64-v8a",
                    "downloadUrl": f"{base}/artifacts/android/{version}/build.{build_number}/{apk_name}",
                    "sha256": apk_sha,
                }
            ],
        }
        return cand_path, pub_path, cand_data, feed_template

    def _has_commit(self, sha: str) -> bool:
        return (
            subprocess.run(
                ["git", "cat-file", "-e", f"{sha}^{{commit}}"],
                cwd=ROOT,
                capture_output=True,
            ).returncode
            == 0
        )

    def _build_synthetic_source_root(self, temp: Path, desktop_sha: str, android_sha: str) -> Path:
        # Used when CI runs a shallow checkout without historical release commits.
        src = temp / "synthetic-source"
        d_dir = src / "release/changelogs/desktop"
        a_dir = src / "release/changelogs/android"
        d_dir.mkdir(parents=True)
        a_dir.mkdir(parents=True)
        (src / ".source-commit").write_text(desktop_sha + "\n", encoding="utf-8")
        # 6 desktop builds summing to > 4000 UTF-16 chars and 36 items
        for b in range(1, 7):
            lines_en = [f"## v2.4.0-build.{b} (desktop) - 2026-12-01", "", "### Features", ""]
            lines_zh = [f"## v2.4.0-build.{b} (desktop) - 2026-12-01", "", "### 新功能", ""]
            for i in range(6):
                lines_en.append(f"- Desktop change {b}.{i} {'x' * 110} (#{2800 + b * 10 + i})")
                lines_zh.append(f"- 桌面变更 {b}.{i} (#{2800 + b * 10 + i})")
            (d_dir / f"v2.4.0-build.{b}.md").write_text("\n".join(lines_en) + "\n", encoding="utf-8")
            (d_dir / f"v2.4.0-build.{b}.zh.md").write_text("\n".join(lines_zh) + "\n", encoding="utf-8")
        for idx, b in enumerate(range(234, 239)):
            count = 3 if idx == 0 else 2
            lines_en = [f"## v3.5.0-build.{b} (android) - 2026-12-01", "", "### Fixes", ""]
            lines_zh = [f"## v3.5.0-build.{b} (android) - 2026-12-01", "", "### 修复", ""]
            for i in range(count):
                lines_en.append(f"- Android change {b}.{i} {'y' * 80} (#{2700 + idx * 10 + i})")
                lines_zh.append(f"- 安卓变更 {b}.{i} (#{2700 + idx * 10 + i})")
            (a_dir / f"v3.5.0-build.{b}.md").write_text("\n".join(lines_en) + "\n", encoding="utf-8")
            (a_dir / f"v3.5.0-build.{b}.zh.md").write_text("\n".join(lines_zh) + "\n", encoding="utf-8")
        return src

    def test_desktop_240_b6_and_android_350_b238_promote_backfill_and_fail_closed(self):
        import github_desktop

        desktop_sha = "179a81f5792c52e0f6e12743a8c731e7f5880965"
        android_sha = "42589b9540faea16689f67f2786b2cc559cbe028"
        has_real_history = self._has_commit(desktop_sha) and self._has_commit(android_sha)

        server, base, state = self._start_fixture_server()
        env = {
            "PATH": "/usr/bin:/bin:/opt/homebrew/bin",
            "CF_ACCESS_CLIENT_ID": "id",
            "CF_ACCESS_CLIENT_SECRET": "secret",
        }
        try:
            with tempfile.TemporaryDirectory() as tmp:
                temp = Path(tmp)
                if has_real_history:
                    d_source_root = ROOT
                    a_source_root = ROOT
                    a_sha = android_sha
                else:
                    synth = self._build_synthetic_source_root(temp, desktop_sha, android_sha)
                    d_source_root = synth
                    a_source_root = synth
                    a_sha = desktop_sha

                expected_desktop_vc = github_desktop.version_changelog(
                    {"source_sha": desktop_sha, "version": "2.4.0", "build_number": 6},
                    d_source_root,
                    "desktop",
                )
                expected_android_vc = github_desktop.version_changelog(
                    {"source_sha": a_sha, "version": "3.5.0", "build_number": 238},
                    a_source_root,
                    "android",
                )
                self.assertGreater(len(expected_desktop_vc["en"].encode("utf-16-le")) // 2, 4000)
                self.assertEqual(expected_desktop_vc["en"].count("\n- "), 36)
                self.assertEqual(expected_android_vc["en"].count("\n- "), 11)

                d_manifest, d_pub, d_acc, d_cli, _, d_feed = self._desktop_fixture(
                    temp, "2.4.0", 6, desktop_sha
                )
                a_cand, a_pub, _, a_feed = self._android_fixture(
                    base, temp, "3.5.0", 238, a_sha
                )

                # Simulate ALREADY promoted 2.4.0 b6 and 3.5.0 b238 WITHOUT changelog (backfill test F11)
                state["feeds"]["desktop/stable"] = dict(d_feed)
                state["channels"]["desktop/stable"] = {
                    "internalRevision": 2,
                    "currentVersion": "2.4.0",
                    "currentBuildNumber": "6",
                }
                state["feeds"]["android/stable"] = dict(a_feed)
                state["channels"]["android/stable"] = {
                    "internalRevision": 5,
                    "currentVersion": "3.5.0",
                    "currentBuildNumber": "238",
                }
                state["feeds"]["desktop/alpha"] = dict(d_feed)
                state["feeds"]["android/alpha"] = dict(a_feed)

                # F8 + F11: Desktop backfill promote with --source-root on already-selected build
                d_receipt = temp / "d-promote.json"
                res_d = subprocess.run(
                    [
                        sys.executable,
                        str(ROOT / "tools/release/desktop_release.py"),
                        "promote",
                        "--manifest", str(d_manifest),
                        "--publication", str(d_pub),
                        "--acceptance", str(d_acc),
                        "--cli-manifest", str(d_cli),
                        "--admin", base,
                        "--public", base,
                        "--channel", "stable",
                        "--expected-revision", "auto",
                        "--forward-only",
                        "--source-root", str(d_source_root),
                        "--receipt", str(d_receipt),
                        "--fixture",
                    ],
                    cwd=ROOT,
                    env=env,
                    capture_output=True,
                    text=True,
                )
                self.assertEqual(res_d.returncode, 0, res_d.stderr)
                self.assertEqual(len(state["promote_requests"]), 1)
                cid, payload = state["promote_requests"][0]
                self.assertEqual(cid, "desktop/stable")
                self.assertEqual(
                    payload.get("changelog"),
                    {"en": expected_desktop_vc["en"], "zh": expected_desktop_vc["zh"]},
                )

                # F8 + F11: Android backfill promote with --source-root on already-selected build
                a_receipt = temp / "a-promote.json"
                res_a = subprocess.run(
                    [
                        sys.executable,
                        str(ROOT / "tools/release/android_release.py"),
                        "promote",
                        "--candidate", str(a_cand),
                        "--publication", str(a_pub),
                        "--admin", base,
                        "--public", base,
                        "--channel", "stable",
                        "--expected-revision", "auto",
                        "--forward-only",
                        "--source-root", str(a_source_root),
                        "--receipt", str(a_receipt),
                        "--fixture",
                    ],
                    cwd=ROOT,
                    env=env,
                    capture_output=True,
                    text=True,
                )
                self.assertEqual(res_a.returncode, 0, res_a.stderr)
                self.assertEqual(len(state["promote_requests"]), 2)
                cid_a, payload_a = state["promote_requests"][1]
                self.assertEqual(cid_a, "android/stable")
                self.assertEqual(
                    payload_a.get("changelog"),
                    {"en": expected_android_vc["en"], "zh": expected_android_vc["zh"]},
                )

                # F10: Tampered or missing public changelog must fail closed with status=failed
                state["tamper_feed_changelog"] = True
                res_tamper = subprocess.run(
                    [
                        sys.executable,
                        str(ROOT / "tools/release/desktop_release.py"),
                        "promote",
                        "--manifest", str(d_manifest),
                        "--publication", str(d_pub),
                        "--acceptance", str(d_acc),
                        "--cli-manifest", str(d_cli),
                        "--admin", base,
                        "--public", base,
                        "--channel", "stable",
                        "--expected-revision", "auto",
                        "--forward-only",
                        "--source-root", str(d_source_root),
                        "--receipt", str(d_receipt),
                        "--fixture",
                    ],
                    cwd=ROOT,
                    env=env,
                    capture_output=True,
                    text=True,
                )
                self.assertNotEqual(res_tamper.returncode, 0)
                self.assertEqual(json.loads(d_receipt.read_text())["status"], "failed")
                state["tamper_feed_changelog"] = False

                state["omit_feed_changelog"] = True
                res_omit = subprocess.run(
                    [
                        sys.executable,
                        str(ROOT / "tools/release/android_release.py"),
                        "promote",
                        "--candidate", str(a_cand),
                        "--publication", str(a_pub),
                        "--admin", base,
                        "--public", base,
                        "--channel", "stable",
                        "--expected-revision", "auto",
                        "--forward-only",
                        "--source-root", str(a_source_root),
                        "--receipt", str(a_receipt),
                        "--fixture",
                    ],
                    cwd=ROOT,
                    env=env,
                    capture_output=True,
                    text=True,
                )
                self.assertNotEqual(res_omit.returncode, 0)
                self.assertEqual(json.loads(a_receipt.read_text())["status"], "failed")
                state["omit_feed_changelog"] = False

                # F12: Alpha channel with --source-root must NOT send changelog
                state["promote_requests"].clear()
                res_alpha = subprocess.run(
                    [
                        sys.executable,
                        str(ROOT / "tools/release/android_release.py"),
                        "promote",
                        "--candidate", str(a_cand),
                        "--publication", str(a_pub),
                        "--admin", base,
                        "--public", base,
                        "--channel", "alpha",
                        "--expected-revision", "0",
                        "--source-root", str(a_source_root),
                        "--receipt", str(a_receipt),
                        "--fixture",
                    ],
                    cwd=ROOT,
                    env=env,
                    capture_output=True,
                    text=True,
                )
                self.assertEqual(res_alpha.returncode, 0, res_alpha.stderr)
                self.assertNotIn("changelog", state["promote_requests"][0][1])

                # F9: Missing source commit / exported dir mismatch fails before sending any /promote
                state["promote_requests"].clear()
                bad_source = temp / "bad-source"
                bad_source.mkdir()
                (bad_source / ".source-commit").write_text("0" * 40 + "\n")
                res_bad_src = subprocess.run(
                    [
                        sys.executable,
                        str(ROOT / "tools/release/desktop_release.py"),
                        "promote",
                        "--manifest", str(d_manifest),
                        "--publication", str(d_pub),
                        "--acceptance", str(d_acc),
                        "--cli-manifest", str(d_cli),
                        "--admin", base,
                        "--public", base,
                        "--channel", "stable",
                        "--expected-revision", "auto",
                        "--forward-only",
                        "--source-root", str(bad_source),
                        "--receipt", str(d_receipt),
                        "--fixture",
                    ],
                    cwd=ROOT,
                    env=env,
                    capture_output=True,
                    text=True,
                )
                self.assertNotEqual(res_bad_src.returncode, 0)
                self.assertEqual(state["promote_requests"], [])

                # F9: Markerless exported source directory (no .git and no .source-commit) must be rejected by both Desktop and Android
                markerless = temp / "markerless-export"
                for product_name, version, build, sha in (
                    ("desktop", "2.4.0", 6, desktop_sha),
                    ("android", "3.5.0", 238, android_sha),
                ):
                    for suffix in ("md", "zh.md"):
                        rel = f"release/changelogs/{product_name}/v{version}-build.{build}.{suffix}"
                        dest = markerless / rel
                        dest.parent.mkdir(parents=True, exist_ok=True)
                        dest.write_bytes(
                            subprocess.check_output(
                                ["git", "-C", str(ROOT), "show", f"{sha}:{rel}"]
                            )
                        )
                import android_release as ar
                import desktop_release as dr

                with self.assertRaises(ValueError):
                    dr.stable_promotion_changelog(
                        {"version": "2.4.0", "build_number": 6, "source_sha": desktop_sha},
                        markerless,
                    )
                with self.assertRaises(ValueError):
                    ar.stable_promotion_changelog(
                        {"version": "3.5.0", "build_number": 238, "source_sha": android_sha},
                        markerless,
                    )

                # CLI promote subprocesses with markerless directory must fail before any /promote write
                state["promote_requests"].clear()
                for cli_cmd in (
                    [
                        sys.executable,
                        str(ROOT / "tools/release/desktop_release.py"),
                        "promote",
                        "--manifest", str(d_manifest),
                        "--publication", str(d_pub),
                        "--acceptance", str(d_acc),
                        "--cli-manifest", str(d_cli),
                        "--admin", base,
                        "--public", base,
                        "--channel", "stable",
                        "--expected-revision", "auto",
                        "--forward-only",
                        "--source-root", str(markerless),
                        "--receipt", str(d_receipt),
                        "--fixture",
                    ],
                    [
                        sys.executable,
                        str(ROOT / "tools/release/android_release.py"),
                        "promote",
                        "--candidate", str(a_cand),
                        "--publication", str(a_pub),
                        "--admin", base,
                        "--public", base,
                        "--channel", "stable",
                        "--expected-revision", "auto",
                        "--forward-only",
                        "--source-root", str(markerless),
                        "--receipt", str(a_receipt),
                        "--fixture",
                    ],
                ):
                    res_markerless = subprocess.run(
                        cli_cmd, cwd=ROOT, env=env, capture_output=True, text=True
                    )
                    self.assertNotEqual(res_markerless.returncode, 0)
                self.assertEqual(state["promote_requests"], [])
        finally:
            server.shutdown()
            server.server_close()

    def test_android_workflow_supports_older_expected_source_and_alpha_omits_source_root(self):
        workflow_text = (ROOT / ".github/workflows/release-android.yml").read_text(encoding="utf-8")
        # Workflow must check out current release tools when expected_source differs from github.sha,
        # invoke $RELEASE_TOOLS/release/android_release.py, and pass --source-root . only on stable.
        self.assertIn("RELEASE_TOOLS", workflow_text)
        self.assertIn(".release-tools", workflow_text)
        self.assertIn("$RELEASE_TOOLS/release/android_release.py", workflow_text)
        self.assertIn('[[ "$CHANNEL" == stable ]]', workflow_text)

        # Simulate deliver checkout at ancestor Android commit 42589b9540faea16689f67f2786b2cc559cbe028
        # with current tools/ sparse-checked out to .release-tools/tools
        android_sha = "42589b9540faea16689f67f2786b2cc559cbe028"
        if not self._has_commit(android_sha):
            return
        with tempfile.TemporaryDirectory(prefix="unic-android-wf-compat-") as tmp:
            temp = Path(tmp)
            candidate_checkout = temp / "workspace"
            subprocess.run(
                ["git", "-C", str(ROOT), "worktree", "add", "--detach", str(candidate_checkout), android_sha],
                check=True,
                capture_output=True,
                text=True,
            )
            try:
                tools_dst = candidate_checkout / ".release-tools/tools"
                shutil.copytree(ROOT / "tools", tools_dst)

                server, base, state = self._start_fixture_server()
                try:
                    cand_json, pub_json, _, a_feed_tpl = self._android_fixture(
                        base, temp, "3.5.0", 238, android_sha
                    )
                    state["feeds"]["android/alpha"] = dict(a_feed_tpl)
                    state["feeds"]["android/stable"] = dict(a_feed_tpl)
                    env = {
                        **os.environ,
                        "CF_ACCESS_CLIENT_ID": "test-id",
                        "CF_ACCESS_CLIENT_SECRET": "test-secret",
                        "UNIC_RELEASE_SOURCE_ROOT": str(candidate_checkout),
                    }
                    # Alpha invocation omits --source-root and uses --template from candidate checkout
                    alpha_receipt = temp / "alpha-promotion.json"
                    res_alpha = subprocess.run(
                        [
                            sys.executable,
                            "-B",
                            str(tools_dst / "release/android_release.py"),
                            "promote",
                            "--candidate", str(cand_json),
                            "--publication", str(pub_json),
                            "--admin", base,
                            "--public", base,
                            "--channel", "alpha",
                            "--expected-revision", "auto",
                            "--forward-only",
                            "--receipt", str(alpha_receipt),
                            "--fixture",
                        ],
                        cwd=candidate_checkout,
                        env=env,
                        capture_output=True,
                        text=True,
                    )
                    self.assertEqual(res_alpha.returncode, 0, res_alpha.stderr)
                    self.assertNotIn("changelog", state["promote_requests"][0][1])

                    # Stable invocation passes --source-root . against the older candidate checkout
                    state["promote_requests"].clear()
                    stable_receipt = temp / "stable-promotion.json"
                    res_stable = subprocess.run(
                        [
                            sys.executable,
                            "-B",
                            str(tools_dst / "release/android_release.py"),
                            "promote",
                            "--candidate", str(cand_json),
                            "--publication", str(pub_json),
                            "--admin", base,
                            "--public", base,
                            "--channel", "stable",
                            "--expected-revision", "auto",
                            "--forward-only",
                            "--source-root", ".",
                            "--receipt", str(stable_receipt),
                            "--fixture",
                        ],
                        cwd=candidate_checkout,
                        env=env,
                        capture_output=True,
                        text=True,
                    )
                    self.assertEqual(res_stable.returncode, 0, res_stable.stderr)
                    self.assertIn("changelog", state["promote_requests"][0][1])
                finally:
                    server.shutdown()
                    server.server_close()
            finally:
                subprocess.run(
                    ["git", "-C", str(ROOT), "worktree", "remove", "--force", str(candidate_checkout)],
                    check=True,
                    capture_output=True,
                )


if __name__ == "__main__":
    unittest.main()
