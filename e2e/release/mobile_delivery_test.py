#!/usr/bin/env python3
"""Fixture E2E tests for Android and iOS release delivery."""

import argparse
import base64
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import plistlib
import stat
import subprocess
import sys
import tempfile
import threading
from urllib.parse import parse_qs, unquote, urlparse
import zipfile

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/release"))
import ios_profiles  # noqa: E402
import mobile  # noqa: E402


def make_fake_apk(path: Path, abis=("arm64-v8a",), omit=None):
    with zipfile.ZipFile(path, "w") as zf:
        zf.writestr(zipfile.ZipInfo("AndroidManifest.xml"), b"binary-manifest-placeholder")
        for abi in abis:
            if omit != "libgojni.so":
                zf.writestr(zipfile.ZipInfo(f"lib/{abi}/libgojni.so"), b"\x7fELF-placeholder-UNICSCV1\0\0\0\2" + abi.encode())
            zf.writestr(zipfile.ZipInfo(f"lib/{abi}/libandroidx.graphics.path.so"), b"graphics")


def write_executable(path: Path, body: str):
    path.write_text(body, encoding="utf-8")
    path.chmod(path.stat().st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)


def test_mobile_candidate_apk(temp: Path, source_sha: str):
    meta = temp / "products.toml"
    meta.write_text(
        'schema = 1\n'
        '[products.android]\n'
        'version = "3.0.0"\n'
        'build_number = 205\n'
        'targets = ["android-apk-arm64", "android-apk-armv7", "android-apk-x86_64", "android-aab"]\n'
        'application_id = "app.uniclipboard.android"\n'
        'legacy_build_floor = 204\n'
        '[products.ios]\n'
        'version = "3.0.0"\n'
        'build_number = 205\n'
        'targets = ["ios-arm64"]\n'
        'application_id = "app.uniclipboard.UniClipboard"\n'
        'legacy_build_floor = 204\n',
        encoding="utf-8",
    )
    aapt2 = temp / "fake-aapt2"
    write_executable(
        aapt2,
        "#!/usr/bin/env bash\n"
        "echo \"package: name='app.uniclipboard.android' versionCode='205' versionName='3.0.0' compileSdkVersion='36'\"\n",
    )
    legacy_sha = "fac61745dc0903786fb9ede62a962b399f7348f0bb6f899b8332667591033b9c"
    apksigner = temp / "fake-apksigner"
    write_executable(
        apksigner,
        "#!/usr/bin/env bash\n"
        "if [ \"$1\" = \"lineage\" ]; then\n"
        f"  echo 'Signer #1 in lineage certificate SHA-256 digest: {legacy_sha}'\n"
        "  echo 'Signer #2 in lineage certificate SHA-256 digest: 743578a9932abe04e37865a3d5e4c54fb7f7ede27b69c88e7603453993d0dc22'\n"
        "  exit 0\n"
        "fi\n"
        "echo 'Verifies'\n"
        "echo 'Verified using v2 scheme (APK Signature Scheme v2): true'\n"
        "echo 'Verified using v3 scheme (APK Signature Scheme v3): true'\n",
    )
    cand_dir = temp / "android-cand"
    cand_dir.mkdir()
    for abi, receipt in (
        ("arm64-v8a", "candidate.json"),
        ("armeabi-v7a", "armv7-candidate.json"),
        ("x86_64", "x86_64-candidate.json"),
    ):
        apk = cand_dir / f"unic-android-3.0.0-205-{abi}.apk"
        make_fake_apk(apk, abis=(abi,))
        cand_json = cand_dir / receipt
        mobile.candidate(
            "android", apk, cand_json,
            aapt2=str(aapt2),
            apksigner=str(apksigner),
            architecture=abi,
            require_v3_rotation_from=legacy_sha,
            metadata_path=meta,
            published_at="2026-11-26T08:00:00Z",
            source_sha=source_sha,
            fixture=True,
        )
        data = json.loads(cand_json.read_text(encoding="utf-8"))
        assert data["product"] == "android"
        assert data["format"] == "apk"
        assert data["architecture"] == abi
        assert data["version"] == "3.0.0"
        assert data["build_number"] == 205
        assert data["sync_compat_version"] == 2
        assert data["artifact"]["name"] == apk.name

    # Reject mismatched legacy rotation lineage root.
    try:
        mobile.candidate(
            "android",
            cand_dir / "unic-android-3.0.0-205-arm64-v8a.apk",
            temp / "bad-lineage.json",
            aapt2=str(aapt2),
            apksigner=str(apksigner),
            architecture="arm64-v8a",
            require_v3_rotation_from="0" * 64,
            metadata_path=meta,
            source_sha="a" * 40,
            fixture=True,
        )
    except ValueError as err:
        assert "lineage" in str(err)
    else:
        raise AssertionError("expected lineage mismatch failure")

    # Reject APK containing unexpected ABI.
    bad_apk = temp / "bad.apk"
    make_fake_apk(bad_apk, abis=("arm64-v8a", "x86_64"))
    try:
        mobile.candidate(
            "android",
            bad_apk,
            temp / "bad.json",
            aapt2=str(aapt2),
            apksigner=str(apksigner),
            architecture="arm64-v8a",
            metadata_path=meta,
            source_sha="a" * 40,
            fixture=True,
        )
    except ValueError as err:
        assert "ABIs" in str(err)
    else:
        raise AssertionError("expected ABI mismatch failure")

    for invalid in ("libgojni.so", "libexpo-modules-core.so", "libreactnative.so", "libhermesvm.so", "index.android.bundle"):
        make_fake_apk(bad_apk, abis=("x86_64",), omit=invalid)
        if invalid != "libgojni.so":
            path = "assets/" if invalid.endswith(".bundle") else "lib/x86_64/"
            with zipfile.ZipFile(bad_apk, "a") as zf:
                zf.writestr(path + invalid, b"legacy")
        try:
            mobile.candidate(
                "android", bad_apk, temp / "bad.json", aapt2=str(aapt2),
                architecture="x86_64", metadata_path=meta, source_sha=source_sha, fixture=True,
            )
        except ValueError as err:
            assert invalid in str(err)
        else:
            raise AssertionError(f"accepted x86_64 APK with invalid runtime: {invalid}")

    bundle = {"BundleConfig.pb", "base/manifest/AndroidManifest.xml",
              "base/lib/arm64-v8a/libgojni.so", "base/lib/x86_64/libgojni.so"}
    for invalid in ("base/assets/index.android.bundle", "base/lib/x86_64/libhermes.so"):
        try:
            mobile._verify_android_aab(temp / "bad.aab", bundle | {invalid}, {}, None)
        except ValueError as err:
            assert invalid in str(err)
        else:
            raise AssertionError(f"accepted Android bundle with legacy runtime: {invalid}")

    return cand_dir


def commit_fixture_source(root: Path, message: str) -> str:
    subprocess.run(["git", "-c", "core.autocrlf=false", "add", "--all"], cwd=root, check=True)
    subprocess.run(
        ["git", "-c", "user.name=Release Fixture", "-c", "user.email=fixture@example.invalid",
         "commit", "--quiet", "--no-gpg-sign", "-m", message],
        cwd=root,
        env={**os.environ, "GIT_AUTHOR_DATE": "2026-11-26T08:00:00Z", "GIT_COMMITTER_DATE": "2026-11-26T08:00:00Z"},
        check=True,
    )
    return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip()


def test_ios_github_delivery(temp, base, env, git_refs, releases, assets, registrations):
    source_root = temp / "ios-source"
    changelogs = source_root / "release/changelogs/ios"
    changelogs.mkdir(parents=True)
    subprocess.run(["git", "init", "--quiet"], cwd=source_root, check=True)
    metadata = source_root / "release/products.toml"
    bundle_id = "app.uniclipboard.UniClipboard"
    metadata.write_text(
        'schema = 1\n[products.ios]\nversion = "3.0.0"\nbuild_number = 216\n'
        f'targets = ["ios-arm64"]\napplication_id = "{bundle_id}"\nlegacy_build_floor = 204\n',
        encoding="utf-8",
    )
    header = "## v3.0.0-build.216 (ios) - 2026-11-26\n\n"
    en = changelogs / "v3.0.0-build.216.md"
    zh = changelogs / "v3.0.0-build.216.zh.md"
    en.write_text(header + "### Features\n\n- Signed IPA is available.\n", encoding="utf-8")
    zh.write_text(header + "### 新功能\n\n- 提供签名 IPA。\n", encoding="utf-8")
    earlier_header = "## v3.0.0-build.215 (ios) - 2026-11-25\n\n"
    (changelogs / "v3.0.0-build.215.md").write_text(
        earlier_header + "### Fixes\n\n- Earlier iOS fix. (#1215)\n", encoding="utf-8",
    )
    (changelogs / "v3.0.0-build.215.zh.md").write_text(
        earlier_header + "### 修复\n\n- 更早的 iOS 修复。 (#1215)\n", encoding="utf-8",
    )
    # A historical checkout contains data, never the publisher or its credentials.
    old_tool = source_root / "tools/release/ios_release.py"
    old_tool.parent.mkdir(parents=True)
    old_tool.write_text("raise SystemExit('historical release tool executed')\n", encoding="utf-8")
    source_sha = commit_fixture_source(source_root, "Prepare iOS release")
    env = {**env, "UNIC_RELEASE_SOURCE_ROOT": str(source_root)}
    zh.write_text(header + "- Uncommitted decoy.\n", encoding="utf-8")

    ipa = temp / "UniClipboard.ipa"
    with zipfile.ZipFile(ipa, "w") as archive:
        entry = zipfile.ZipInfo("Payload/UniClipboard.app/Info.plist")
        archive.writestr(entry, plistlib.dumps({
            "CFBundleIdentifier": bundle_id,
            "CFBundleShortVersionString": "3.0.0",
            "CFBundleVersion": "216",
        }))
        archive.writestr("Payload/UniClipboard.app/Frameworks/UnicCore.framework/UnicCore", b"mock-framework-UNICSCV1\0\0\0\2")
    candidate = temp / "ios-candidate.json"
    mobile.candidate(
        "ios", ipa, candidate, metadata_path=metadata, source_sha=source_sha,
        fixture=True, published_at="2026-11-26T08:00:00Z",
    )
    data = json.loads(candidate.read_text(encoding="utf-8"))
    assert data["sync_compat_version"] == 2
    # The fixture's working tree contains a decoy. Model the build receipt for
    # the clean export at its committed source.
    data["source_clean"] = True
    candidate.write_text(json.dumps(data), encoding="utf-8")
    receipt = temp / "ios-github-receipt.json"
    tag = "ios/v3.0.0-build.216"
    command = [
        sys.executable, "-B", str(ROOT / "tools/release/ios_release.py"),
        "--candidate", str(candidate), "--receipt", str(receipt),
        "--api-base", base, "--fixture",
    ]

    def publish(channel="alpha", error=None):
        result = subprocess.run(
            command + ["--channel", channel], capture_output=True, text=True, env=env, timeout=30,
        )
        if error:
            assert result.returncode != 0 and error in result.stderr, result.stderr
        else:
            assert result.returncode == 0, result.stderr

    wrong_source = "0" * 40
    candidate.write_text(json.dumps({**data, "source_sha": wrong_source}), encoding="utf-8")
    publish(error="source")
    candidate.write_text(json.dumps(data), encoding="utf-8")
    raw_ipa = ipa.read_bytes()
    ipa.write_bytes(b"changed IPA")
    publish(error="digest mismatch")
    ipa.write_bytes(raw_ipa)
    assert tag not in git_refs
    assert not any(release["tag_name"] == tag for release in releases)

    git_refs[tag] = wrong_source
    publish(error="tag source conflict")
    removed_source = git_refs.pop(tag)
    assert removed_source == wrong_source

    flare_receipt = temp / "ios-flarerelease-receipt.json"
    flare_cmd = [
        sys.executable, "-B", str(ROOT / "tools/release/ios_release.py"),
        "register",
        "--candidate", str(candidate),
        "--receipt", str(flare_receipt),
        "--channel", "alpha",
        "--admin", base,
        "--public", base,
        "--source", "github-actions:UniClipboard/UniClipboard:424242",
        "--initial-delay-seconds", "0",
        "--max-delay-seconds", "0",
        "--max-attempts", "3",
        "--fixture",
    ]
    flare_result = subprocess.run(flare_cmd, capture_output=True, text=True, env=env, timeout=30)
    assert flare_result.returncode == 0, flare_result.stderr
    flare_data = json.loads(flare_receipt.read_text(encoding="utf-8"))
    assert flare_data["status"] == "ready"
    assert flare_data["product"] == "ios"
    assert flare_data["tag"] == tag
    assert flare_data["attempts"] == 2
    assert flare_data["channel_changed"] is False
    ios_reg = next(r for r in registrations if r["product"] == "ios")
    assert "artifacts" not in ios_reg
    assert ios_reg["notes"] == {
        "en": "Features\n\n- Signed IPA is available.",
        "zh": "新功能\n\n- 提供签名 IPA。",
    }
    assert ios_reg["source"] == "github-actions:UniClipboard/UniClipboard:424242"

    # Reproduce both permission failures in order. A valid tag survives a
    # draft creation failure, and neither attempt may create an attachment.
    for endpoint in ("git/refs", "releases"):
        publish(error="HTTP 403")
        failure = json.loads(receipt.read_text(encoding="utf-8"))
        assert failure["status"] == "failed" and failure["status_code"] == 403
        assert f"POST /repos/UniClipboard/UniClipboard/{endpoint}" in failure["error"]
        assert "Workflows" in failure["error"] and "Contents" in failure["error"]
        assert "private-server-detail" not in receipt.read_text(encoding="utf-8")
        assert git_refs.get(tag) == (None if endpoint == "git/refs" else source_sha)
        assert not any(item["tag_name"] == tag for item in releases)

    # The GitHub fixture rejects the first iOS publication after accepting its draft and IPA.
    publish(error="HTTP 503")
    release = next(release for release in releases if release["tag_name"] == tag)
    assert release["draft"] is True
    asset_id, = [aid for aid, asset in assets.items() if asset["release_id"] == release["id"]]
    assert assets[asset_id]["name"] == "UniClipboard.ipa"
    assert assets[asset_id]["bytes"] == raw_ipa
    assert git_refs[tag] == source_sha
    assert release["name"] == "Unic iOS 3.0.0 (build 216)"
    assert "### Features\n\n- Signed IPA is available." in release["body"]
    assert "### 新功能\n\n- 提供签名 IPA。" in release["body"]
    assert "Uncommitted decoy" not in release["body"]
    for path in (en, zh):
        assert f"/blob/{source_sha}/{path.relative_to(source_root).as_posix()}" in release["body"]
    assert data["artifact"]["sha256"] in release["body"]

    publish()
    assert release["draft"] is False and release["prerelease"] is True
    alpha_body = release["body"]
    assert release["make_latest"] == "false"
    alpha_receipt = json.loads(receipt.read_text(encoding="utf-8"))
    assert alpha_receipt["tag"] == tag
    assert alpha_receipt["source_sha"] == source_sha
    assert alpha_receipt["assets"] == {"UniClipboard.ipa": data["artifact"]["sha256"]}
    publish()
    assert json.loads(receipt.read_text(encoding="utf-8")) == alpha_receipt
    assert [aid for aid, asset in assets.items() if asset["release_id"] == release["id"]] == [asset_id]
    assert len([item for item in releases if item["tag_name"] == tag]) == 1

    assets[asset_id]["digest"] = "sha256:" + wrong_source
    publish(channel="stable", error="attachment byte conflict")
    assert release["prerelease"] is True
    assets[asset_id]["digest"] = "sha256:" + data["artifact"]["sha256"]
    publish(channel="stable")
    assert release["draft"] is False and release["prerelease"] is False
    assert release["make_latest"] == "true"
    assert "## v3.0.0" in release["body"]
    assert "Earlier iOS fix. (#1215, v3.0.0 build 215)" in release["body"]
    assert "Signed IPA is available. (v3.0.0 build 216)" in release["body"]
    assert "## v3.0.0-build.215" not in release["body"]
    stable_receipt = json.loads(receipt.read_text(encoding="utf-8"))
    assert stable_receipt["channel"] == "stable"
    assert stable_receipt["assets"] == alpha_receipt["assets"]
    publish(error="cannot downgrade")
    assert release["prerelease"] is False
    release["body"] = alpha_body
    publish(channel="stable")
    assert release["body"] == alpha_body
    return {
        "checks": [
            "source and IPA identity verified before GitHub writes",
            "tag conflicts rejected",
            "iOS tag and draft permission failures diagnosed and resumed without retagging",
            "iOS FlareRelease registration retries transient TestFlight found 0 and omits artifacts",
            "draft and IPA reused after publication failure",
            "both changelogs read from the tagged commit",
            "alpha publication and exact retry preserve IPA bytes",
            "asset digest conflicts and stable downgrade rejected",
            "stable publication reuses the same IPA",
        ],
        "flarerelease": flare_data,
        "alpha": alpha_receipt,
        "stable": stable_receipt,
    }


def test_mobile_delivery_end_to_end(
    temp: Path, cand_dir: Path, source_root: Path, rejected_sha: str, expected_notes: dict,
):
    cand_json = cand_dir / "candidate.json"
    candidate = json.loads(cand_json.read_text(encoding="utf-8"))
    source_sha = candidate["source_sha"]

    objects: dict[str, bytes] = {}
    registrations: list[dict] = []
    channels = {
        "android/alpha": {"internalRevision": 0, "currentVersion": None, "currentBuildNumber": None, "release": None},
        "android/stable": {"internalRevision": 0, "currentVersion": None, "currentBuildNumber": None, "release": None},
    }
    git_refs: dict[str, str] = {}
    releases: list[dict] = []
    assets: dict[int, dict] = {}
    next_id = [100]
    denied_ios_writes = {"git/refs", "releases"}
    failed_ios_publish = False
    failed_ios_register = False

    def alloc_id():
        next_id[0] += 1
        return next_id[0]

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

        def read_body(self):
            length = int(self.headers.get("Content-Length", "0"))
            return self.rfile.read(length)

        def do_GET(self):
            parsed = urlparse(self.path)
            path = unquote(parsed.path)
            # S3 path-style: /uniclipboard-releases/<key>
            if path.startswith("/uniclipboard-releases/"):
                key = path[len("/uniclipboard-releases/"):]
                if key not in objects:
                    return self.send_bytes(404, b"<Error><Code>NoSuchKey</Code></Error>")
                return self.send_bytes(200, objects[key])
            # Public R2 origin read-back
            if path.startswith("/artifacts/"):
                key = path.lstrip("/")
                if key not in objects:
                    return self.send_json(404, {"error": "Not found"})
                return self.send_bytes(200, objects[key])
            if path in ("/api/contract", "/contract"):
                if path.startswith("/api/") and (
                    self.headers.get("CF-Access-Client-Id") != "fixture-id"
                    or self.headers.get("CF-Access-Client-Secret") != "fixture-secret"
                ):
                    return self.send_json(403, {"error": "forbidden"})
                return self.send_json(200, {
                    "buildIdentity": "product-version-build-v1",
                    "products": ["desktop", "android", "ios"],
                    "channels": ["alpha", "stable"],
                })
            if path.startswith("/api/channels/"):
                channel_id = unquote(path[len("/api/channels/"):])
                st = channels[channel_id]
                return self.send_json(200, {
                    "data": {
                        "id": channel_id,
                        "internalRevision": st["internalRevision"],
                        "currentVersion": st["currentVersion"],
                        "currentBuildNumber": st["currentBuildNumber"],
                    }
                })
            if path.startswith("/v1/android/") and path.endswith(".json"):
                ch = path[len("/v1/android/"):-len(".json")]
                st = channels["android/" + ch]
                if not st["release"]:
                    return self.send_json(404, {"error": "Build not found"})
                return self.send_json(200, st["release"])
            # GitHub API fixture
            if path.startswith("/repos/UniClipboard/UniClipboard/git/ref/tags/"):
                tag = unquote(path[len("/repos/UniClipboard/UniClipboard/git/ref/tags/"):])
                if tag not in git_refs:
                    return self.send_json(404, {"message": "Not Found"})
                return self.send_json(200, {"object": {"type": "commit", "sha": git_refs[tag]}})
            if path == "/repos/UniClipboard/UniClipboard/releases":
                return self.send_json(200, releases)
            if path.startswith("/repos/UniClipboard/UniClipboard/releases/assets/"):
                aid = int(path.rsplit("/", 1)[1])
                return self.send_bytes(200, assets[aid]["bytes"])
            if path.startswith("/repos/UniClipboard/UniClipboard/releases/") and path.endswith("/assets"):
                rid = int(path.split("/")[-2])
                items = [
                    {k: v for k, v in a.items() if k != "bytes"}
                    for a in assets.values()
                    if a["release_id"] == rid
                ]
                return self.send_json(200, items)
            if path.startswith("/repos/UniClipboard/UniClipboard/releases/"):
                rid = int(path.rsplit("/", 1)[1])
                rel = next(r for r in releases if r["id"] == rid)
                return self.send_json(200, rel)
            return self.send_json(404, {"error": f"unhandled GET {path}"})

        def do_PUT(self):
            path = unquote(urlparse(self.path).path)
            if path.startswith("/uniclipboard-releases/"):
                key = path[len("/uniclipboard-releases/"):]
                body = self.read_body()
                if self.headers.get("If-None-Match") == "*" and key in objects:
                    return self.send_bytes(412, b"<Error><Code>PreconditionFailed</Code></Error>")
                objects[key] = body
                self.send_response(200)
                self.send_header("ETag", f'"{hashlib.md5(body).hexdigest()}"')
                self.end_headers()
                return
            self.send_json(404, {"error": f"unhandled PUT {path}"})

        def do_POST(self):
            nonlocal failed_ios_register
            parsed = urlparse(self.path)
            path = unquote(parsed.path)
            raw = self.read_body()
            if path == "/api/releases/register":
                payload = json.loads(raw)
                if payload["product"] == "android":
                    assert payload["buildNumber"] == "205"
                    assert payload["prerelease"] is True
                    assert all(item["r2Key"] in objects for item in payload["artifacts"])
                elif payload["product"] == "ios":
                    assert payload["buildNumber"] == "216"
                    assert payload["tagName"] == "ios/v3.0.0-build.216"
                    assert payload["prerelease"] is True
                    assert "artifacts" not in payload
                    if not failed_ios_register:
                        failed_ios_register = True
                        return self.send_json(
                            422,
                            {"error": "Expected exactly one TestFlight build for 3.0.0 (216), found 0"},
                        )
                else:
                    raise AssertionError(f"unexpected product {payload['product']!r}")
                rid = f"rel-{len(registrations) + 1}"
                registrations.append({"id": rid, **payload})
                return self.send_json(200, {"data": {"id": rid, "status": "ready"}})
            if path.startswith("/api/channels/") and path.endswith("/promote"):
                channel_id = unquote(path[len("/api/channels/"):-len("/promote")])
                payload = json.loads(raw)
                st = channels[channel_id]
                assert payload["expectedRevisions"][channel_id] == st["internalRevision"]
                reg = next(r for r in registrations if r["id"] == payload["releaseId"])
                st["internalRevision"] += 1
                st["currentVersion"] = reg["version"]
                st["currentBuildNumber"] = reg["buildNumber"]
                st["release"] = {
                    "product": "android",
                    "version": reg["version"],
                    "buildNumber": reg["buildNumber"],
                    "channel": channel_id.split("/")[1],
                    "notes": reg["notes"],
                    "artifacts": reg["artifacts"],
                    **({"changelog": payload["changelog"]} if "changelog" in payload else {}),
                }
                return self.send_json(200, {"data": {"id": channel_id, "internalRevision": st["internalRevision"]}})
            if path == "/repos/UniClipboard/UniClipboard/git/refs":
                payload = json.loads(raw)
                tag = payload["ref"].removeprefix("refs/tags/")
                if tag.startswith("ios/"):
                    if "git/refs" in denied_ios_writes:
                        denied_ios_writes.remove("git/refs")
                        return self.send_json(403, {"message": "private-server-detail"})
                    assert tag not in git_refs
                git_refs[tag] = payload["sha"]
                return self.send_json(201, {"ref": payload["ref"], "object": {"type": "commit", "sha": payload["sha"]}})
            if path == "/repos/UniClipboard/UniClipboard/releases":
                payload = json.loads(raw)
                if payload["tag_name"].startswith("ios/") and "releases" in denied_ios_writes:
                    denied_ios_writes.remove("releases")
                    return self.send_json(403, {"message": "private-server-detail"})
                rid = alloc_id()
                rel = {
                    "id": rid,
                    "tag_name": payload["tag_name"],
                    "name": payload["name"],
                    "body": payload["body"],
                    "draft": payload["draft"],
                    "prerelease": payload["prerelease"],
                    "html_url": f"http://127.0.0.1/releases/{rid}",
                }
                releases.append(rel)
                return self.send_json(201, rel)
            if path.startswith("/repos/UniClipboard/UniClipboard/releases/") and path.endswith("/assets"):
                rid = int(path.split("/")[-2])
                name = parse_qs(parsed.query)["name"][0]
                aid = alloc_id()
                assets[aid] = {
                    "id": aid,
                    "release_id": rid,
                    "name": name,
                    "size": len(raw),
                    "digest": "sha256:" + hashlib.sha256(raw).hexdigest(),
                    "bytes": raw,
                }
                return self.send_json(201, {k: v for k, v in assets[aid].items() if k != "bytes"})
            return self.send_json(404, {"error": f"unhandled POST {path}"})

        def do_PATCH(self):
            nonlocal failed_ios_publish
            path = unquote(urlparse(self.path).path)
            raw = self.read_body()
            if path.startswith("/repos/UniClipboard/UniClipboard/releases/"):
                rid = int(path.rsplit("/", 1)[1])
                payload = json.loads(raw)
                rel = next(r for r in releases if r["id"] == rid)
                if rel["tag_name"].startswith("ios/") and not failed_ios_publish:
                    failed_ios_publish = True
                    return self.send_json(503, {"message": "fixture publication failure"})
                rel.update(payload)
                return self.send_json(200, rel)
            return self.send_json(404, {"error": f"unhandled PATCH {path}"})

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    port = server.server_address[1]
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    base = f"http://127.0.0.1:{port}"
    env = {
        **os.environ,
        "AWS_ACCESS_KEY_ID": "fixture-key",
        "AWS_SECRET_ACCESS_KEY": "fixture-secret",
        "CF_ACCESS_CLIENT_ID": "fixture-id",
        "CF_ACCESS_CLIENT_SECRET": "fixture-secret",
        "GH_TOKEN": "fixture-only",
        "GH_ENTERPRISE_TOKEN": "fixture-only",
    }
    try:
        gh_out = temp / "gh-page"
        pub_receipt = temp / "publication.json"
        pro_receipt = temp / "promotion.json"
        rejected_candidate = cand_json.with_name("missing-translation.json")
        rejected_candidate.write_text(json.dumps({**candidate, "source_sha": rejected_sha}), encoding="utf-8")
        armv7_candidate = cand_dir / "armv7-candidate.json"
        x86_64_candidate = cand_dir / "x86_64-candidate.json"
        armv7 = json.loads(armv7_candidate.read_bytes())
        x86_64 = json.loads(x86_64_candidate.read_bytes())
        candidates = [candidate, armv7, x86_64]
        apk_names = [item["artifact"]["name"] for item in candidates]
        arm_args = ["--candidate", str(cand_json), "--armv7-candidate", str(armv7_candidate)]
        candidate_args = [*arm_args, "--x86_64-candidate", str(x86_64_candidate)]
        draft_command = [
            sys.executable, str(ROOT / "tools/release/android_release.py"),
            "github", "draft",
            "--source-root", str(source_root),
            "--output", str(gh_out),
            "--channel", "alpha",
            "--api-base", base,
            "--fixture",
        ]

        # A later source has a missing Chinese Markdown file, even though a working-tree copy exists.
        rejected = subprocess.run(
            draft_command + ["--candidate", str(rejected_candidate)],
            capture_output=True, text=True, env=env,
        )
        assert rejected.returncode != 0 and "missing Android changelog" in rejected.stderr, rejected.stderr
        assert not git_refs and not releases and not assets

        preview = draft_command.copy()
        preview[preview.index("draft")] = "preview"
        subprocess.run(preview + arm_args, check=True, env=env)
        assert "either ARM architecture" in (gh_out / "release-notes.md").read_text(encoding="utf-8")
        for path, invalid, reason in (
            (armv7_candidate, {**armv7, "source_sha": rejected_sha}, "ARMv7 candidate identity"),
            (x86_64_candidate, {**x86_64, "source_sha": rejected_sha}, "x86_64 candidate identity"),
            (x86_64_candidate, {**x86_64, "sync_compat_version": 3}, "x86_64 candidate identity"),
            (x86_64_candidate, {**x86_64, "architecture": "arm64-v8a"}, "unsupported Android APK architecture"),
            (x86_64_candidate, {**x86_64, "artifact": armv7["artifact"]}, "duplicate Android APK"),
            (cand_json, {**candidate, "architecture": "x86_64"}, "duplicate Android APK"),
        ):
            original = path.read_bytes()
            path.write_text(json.dumps(invalid), encoding="utf-8")
            invalid_draft = subprocess.run(draft_command + candidate_args, capture_output=True, text=True, env=env)
            assert invalid_draft.returncode != 0 and reason in invalid_draft.stderr, invalid_draft.stderr
            assert not git_refs and not releases and not assets
            path.write_bytes(original)

        # 1. Stage GitHub draft
        subprocess.run(draft_command + candidate_args, check=True, env=env)
        assert releases[0]["draft"] is True
        assert releases[0]["prerelease"] is True
        assert releases[0]["name"] == "Unic Android 3.0.0 (build 205)"
        for item in candidates:
            assert f"| {item['architecture']} | APK | [{item['artifact']['name']}]" in releases[0]["body"]
        assert "either ARM architecture" not in releases[0]["body"]
        expected_paths = "release/changelogs/android/v3.0.0-build.205"
        for suffix in (".md", ".zh.md"):
            assert f"/blob/{source_sha}/{expected_paths}{suffix}" in releases[0]["body"]
        assert all(note in releases[0]["body"] for note in expected_notes.values())
        assert "<summary>中文变更日志</summary>" in releases[0]["body"]
        assert "Decoy" not in releases[0]["body"]
        notes_asset = next(a for a in assets.values() if a["name"] == "android-notes.json")
        expected_updater_notes = {
            language: body.removeprefix("### ") for language, body in expected_notes.items()
        }
        assert json.loads(notes_asset["bytes"]) == expected_updater_notes
        release_context = json.loads((gh_out / "release-page.json").read_text(encoding="utf-8"))
        assert release_context["notes_sha256"] == hashlib.sha256(notes_asset["bytes"]).hexdigest()

        # A retry accepts a draft created by the previous release script.
        draft_assets = {a["name"]: (a["id"], a["digest"]) for a in assets.values()}
        releases[0]["name"] = "UniClipboard Android 3.0.0 (build 205)"
        subprocess.run(draft_command + candidate_args, check=True, env=env)
        assert len(releases) == 1
        assert releases[0]["name"] == "UniClipboard Android 3.0.0 (build 205)"
        assert {a["name"]: (a["id"], a["digest"]) for a in assets.values()} == draft_assets
        releases[0]["name"] = "Unic Android 3.0.0 (build 205)"

        # 2. Publish APK to R2 + register with FlareRelease
        subprocess.run(
            [
                sys.executable, str(ROOT / "tools/release/android_release.py"),
                "publish-r2",
                *candidate_args,
                "--source-root", str(source_root),
                "--endpoint", base,
                "--admin", base,
                "--public", base,
                "--channel", "alpha",
                "--receipt", str(pub_receipt),
                "--fixture",
            ],
            check=True,
            env=env,
        )
        pub = json.loads(pub_receipt.read_text())
        assert pub["status"] == "available"
        candidate_hashes = {
            path.name: hashlib.sha256(path.read_bytes()).hexdigest()
            for path in (cand_json, armv7_candidate, x86_64_candidate)
        }
        assert "candidate_sha256" not in pub, "an ARM-only promoter could accept this publication"
        assert pub["apk_candidate_sha256"] == candidate_hashes
        assert objects["artifacts/android/3.0.0/build.205/x86_64-candidate.json"] == x86_64_candidate.read_bytes()
        assert "artifacts/android/3.0.0/build.205/publication.json" in objects
        assert len(registrations) == 1
        assert registrations[0]["notes"] == expected_updater_notes
        assert registrations[0]["source"] == source_sha
        assert [entry["filename"] for entry in registrations[0]["artifacts"]] == apk_names
        for entry, expected in zip(registrations[0]["artifacts"], candidates, strict=True):
            assert entry["architecture"] == expected["architecture"]
            assert entry["downloadUrl"] == base + "/" + entry["r2Key"]
            assert hashlib.sha256(objects[entry["r2Key"]]).hexdigest() == expected["artifact"]["sha256"] == entry["sha256"]
        assert pub["objects"] == 6

        # 3. Promote android/alpha and verify public feed read-back
        promote_alpha = [
            sys.executable, str(ROOT / "tools/release/android_release.py"),
            "promote",
            "--publication", str(pub_receipt),
            "--admin", base,
            "--public", base,
            "--channel", "alpha",
            "--expected-revision", "auto",
            "--forward-only",
            "--receipt", str(pro_receipt),
            "--fixture",
        ]
        omitted = subprocess.run(promote_alpha + arm_args, capture_output=True, text=True, env=env)
        assert omitted.returncode != 0 and "publication read-back receipt" in omitted.stderr, omitted.stderr
        assert channels["android/alpha"]["release"] is None
        promote_alpha += candidate_args
        subprocess.run(promote_alpha, check=True, env=env)
        promoted = json.loads(pro_receipt.read_text())
        assert promoted["status"] == "promoted"
        assert "candidate_sha256" not in promoted
        assert promoted["apk_candidate_sha256"] == candidate_hashes

        # A retry must reject a partial or altered public feed even after selection.
        failed_receipt = temp / "rejected-promotion.json"
        promote_alpha[promote_alpha.index("--receipt") + 1] = str(failed_receipt)
        alpha = channels["android/alpha"]["release"]
        artifacts = alpha["artifacts"]
        primary, armv7_item, x86_64_item = artifacts
        for extra, other in ((armv7_item, x86_64_item), (x86_64_item, armv7_item)):
            for altered in (
                [primary, other],
                [primary, other, {**extra, "architecture": primary["architecture"]}],
                [primary, other, {**extra, "downloadUrl": primary["downloadUrl"]}],
                [primary, other, {**extra, "sha256": primary["sha256"]}],
            ):
                alpha["artifacts"] = altered
                invalid = subprocess.run(promote_alpha, capture_output=True, text=True, env=env)
                assert invalid.returncode != 0 and "does not match accepted APKs" in invalid.stderr, invalid.stderr
                assert json.loads(failed_receipt.read_text())["status"] == "failed"
        alpha["artifacts"] = artifacts

        # 4. Publish GitHub prerelease
        publish = [
            sys.executable, str(ROOT / "tools/release/android_release.py"),
            "github", "publish", *candidate_args,
            "--source-root", str(source_root), "--output", str(gh_out),
            "--channel", "alpha", "--publication", str(pub_receipt),
            "--promotion", str(pro_receipt), "--api-base", base, "--fixture",
        ]
        for path, receipt in ((pub_receipt, pub), (pro_receipt, promoted)):
            original = path.read_bytes()
            tampered = {**candidate_hashes, x86_64_candidate.name: "0" * 64}
            path.write_text(json.dumps({**receipt, "apk_candidate_sha256": tampered}), encoding="utf-8")
            invalid = subprocess.run(publish, capture_output=True, text=True, env=env)
            assert invalid.returncode != 0 and "receipt mismatch" in invalid.stderr, invalid.stderr
            assert releases[0]["draft"] is True
            path.write_bytes(original)
        subprocess.run(publish, check=True, env=env)
        assert releases[0]["draft"] is False
        assert releases[0]["prerelease"] is True
        alpha_body = releases[0]["body"]
        assert releases[0]["name"] == "Unic Android 3.0.0 (build 205)"
        expected_assets = {
            *apk_names,
            armv7_candidate.name,
            x86_64_candidate.name,
            "candidate.json",
            "android-notes.json",
            "release-page.json",
            "SHA256SUMS.txt",
        }
        assert {a["name"] for a in assets.values()} == expected_assets
        checksums = next(a["bytes"].decode() for a in assets.values() if a["name"] == "SHA256SUMS.txt")
        assert f"{release_context['notes_sha256']}  android-notes.json" in checksums.splitlines()
        for item in candidates:
            assert f"{item['artifact']['sha256']}  {item['artifact']['name']}" in checksums.splitlines()
        for name, digest in candidate_hashes.items():
            assert f"{digest}  {name}" in checksums.splitlines()
        stable_promotion = temp / "stable-promotion.json"
        subprocess.run(
            [
                sys.executable, str(ROOT / "tools/release/android_release.py"),
                "promote", *candidate_args,
                "--publication", str(pub_receipt),
                "--admin", base, "--public", base,
                "--channel", "stable", "--expected-revision", "auto",
                "--forward-only", "--receipt", str(stable_promotion), "--fixture",
            ],
            check=True, env=env,
        )
        assert "changelog" not in channels["android/stable"]["release"]
        subprocess.run(
            [
                sys.executable, str(ROOT / "tools/release/android_release.py"),
                "promote", *candidate_args,
                "--publication", str(pub_receipt),
                "--admin", base, "--public", base,
                "--channel", "stable", "--expected-revision", "auto",
                "--forward-only", "--source-root", str(source_root),
                "--receipt", str(stable_promotion), "--fixture",
            ],
            check=True, env=env,
        )
        assert "Earlier Android feature. (#1204, v3.0.0 build 204)" in channels["android/stable"]["release"]["changelog"]["en"]
        assert "Alpha Android notes. (v3.0.0 build 205)" in channels["android/stable"]["release"]["changelog"]["en"]
        assert channels["android/stable"]["release"]["notes"] == expected_updater_notes
        subprocess.run(
            [
                sys.executable, str(ROOT / "tools/release/android_release.py"),
                "github", "publish", *candidate_args,
                "--source-root", str(source_root), "--output", str(gh_out),
                "--channel", "stable", "--publication", str(pub_receipt),
                "--promotion", str(stable_promotion), "--api-base", base, "--fixture",
            ],
            check=True, env=env,
        )
        stable_body = releases[0]["body"]
        assert releases[0]["prerelease"] is False
        assert stable_body.count("### Features") == 1
        assert "Earlier Android feature. (#1204, v3.0.0 build 204)" in stable_body
        assert "Alpha Android notes. (v3.0.0 build 205)" in stable_body
        assert "## v3.0.0-build.204" not in stable_body
        assert {a["name"] for a in assets.values()} == expected_assets
        legacy_stable_body = alpha_body.replace(
            "## Prerelease Warning\n\nThis is an alpha release for testing.\n\n", ""
        )
        releases[0]["body"] = legacy_stable_body
        subprocess.run(
            [
                sys.executable, str(ROOT / "tools/release/android_release.py"),
                "github", "publish", *candidate_args,
                "--source-root", str(source_root), "--output", str(gh_out),
                "--channel", "stable", "--publication", str(pub_receipt),
                "--promotion", str(stable_promotion), "--api-base", base, "--fixture",
            ],
            check=True, env=env,
        )
        assert releases[0]["body"] == legacy_stable_body
        android_receipt = {
            "registration": registrations[0],
            "stable_feed": channels["android/stable"]["release"],
            "source_sha": source_sha,
            "fixture_head_sha": rejected_sha,
            "checks": [
                "missing committed translation rejected before GitHub writes",
                "Inconsistent ARMv7 and x86_64 candidates rejected before GitHub writes",
                "ARM64, ARMv7 and x86_64 APKs verified on GitHub, R2 and FlareRelease in one build",
                "Promotion rejects missing APKs, incorrect ABI, URL or digest",
                "GitHub publication rejects modified x86_64 receipt digests",
                "GitHub page and links use the candidate commit",
                "New GitHub drafts and published prereleases use the Unic title",
                "GitHub retry accepts the legacy title and reuses exact draft attachments",
                "FlareRelease registration uses both candidate Markdown bodies",
                "Published GitHub checksums cover the registered changelog",
            ],
            "missing_translation_stderr": rejected.stderr.strip(),
            "github": json.loads((gh_out / "github-receipt.json").read_text(encoding="utf-8")),
            "notes_sha256": release_context["notes_sha256"],
        }
        ios_receipt = test_ios_github_delivery(temp, base, env, git_refs, releases, assets, registrations)
        return android_receipt, ios_receipt
    finally:
        server.shutdown()


def test_ios_asc_profiles(temp: Path):
    # Generate a disposable P-256 private key using Ruby stdlib OpenSSL.
    key_path = temp / "AuthKey.p8"
    subprocess.run(
        [
            "ruby", "-ropenssl", "-e",
            f"k = OpenSSL::PKey::EC.generate('prime256v1'); File.write({str(key_path)!r}, k.private_to_pem)",
        ],
        check=True,
    )
    pem_text = key_path.read_text(encoding="utf-8")
    assert ios_profiles.decode_private_key(pem_text) == ios_profiles.decode_private_key(
        base64.b64encode(pem_text.encode("utf-8")).decode("ascii")
    )

    def make_profile_bytes(uuid: str, name: str, bundle: str, groups: list[str]) -> str:
        raw = plistlib.dumps({
            "UUID": uuid,
            "Name": name,
            "TeamIdentifier": ["8XG39X5CL8"],
            "Entitlements": {
                "application-identifier": "8XG39X5CL8." + bundle,
                "com.apple.security.application-groups": groups,
            },
        })
        return base64.b64encode(raw).decode("ascii")

    app = "app.uniclipboard.UniClipboard"
    existing_builds = []

    class ASCHandler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def send_json(self, code, payload):
            raw = json.dumps(payload).encode("utf-8")
            self.send_response(code)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def do_GET(self):
            auth = self.headers.get("Authorization", "")
            assert auth.startswith("Bearer ") and auth.count(".") == 2
            parsed = urlparse(self.path)
            if parsed.path == "/v1/profiles":
                return self.send_json(200, {
                    "included": [
                        {"type": "bundleIds", "id": "b-app", "attributes": {"identifier": app}},
                        {"type": "bundleIds", "id": "b-share", "attributes": {"identifier": app + ".Share"}},
                        {"type": "bundleIds", "id": "b-kbd", "attributes": {"identifier": app + ".Keyboard"}},
                        {"type": "bundleIds", "id": "b-live", "attributes": {"identifier": app + ".LiveActivity"}},
                    ],
                    "data": [
                        {
                            "id": "p-app",
                            "attributes": {
                                "name": "UniClipboard App Store",
                                "expirationDate": "2027-01-01T00:00:00Z",
                                "profileContent": make_profile_bytes(
                                    "11111111-1111-1111-1111-111111111111",
                                    "UniClipboard App Store",
                                    app,
                                    [f"group.{app}.incoming-share", f"group.{app}"],
                                ),
                            },
                            "relationships": {"bundleId": {"data": {"type": "bundleIds", "id": "b-app"}}},
                        },
                        {
                            "id": "p-share",
                            "attributes": {
                                "name": "UniClipboard Share App Store",
                                "expirationDate": "2027-01-01T00:00:00Z",
                                "profileContent": make_profile_bytes(
                                    "22222222-2222-2222-2222-222222222222",
                                    "UniClipboard Share App Store",
                                    app + ".Share",
                                    [f"group.{app}.incoming-share"],
                                ),
                            },
                            "relationships": {"bundleId": {"data": {"type": "bundleIds", "id": "b-share"}}},
                        },
                        {
                            "id": "p-kbd",
                            "attributes": {
                                "name": "UniClipboard Keyboard App Store",
                                "expirationDate": "2027-01-01T00:00:00Z",
                                "profileContent": make_profile_bytes(
                                    "33333333-3333-3333-3333-333333333333",
                                    "UniClipboard Keyboard App Store",
                                    app + ".Keyboard",
                                    [f"group.{app}.incoming-share"],
                                ),
                            },
                            "relationships": {"bundleId": {"data": {"type": "bundleIds", "id": "b-kbd"}}},
                        },
                        {
                            "id": "p-live",
                            "attributes": {
                                "name": "UniClipboard LiveActivity App Store",
                                "expirationDate": "2027-01-01T00:00:00Z",
                                "profileContent": make_profile_bytes(
                                    "44444444-4444-4444-4444-444444444444",
                                    "UniClipboard LiveActivity App Store",
                                    app + ".LiveActivity",
                                    [],
                                ),
                            },
                            "relationships": {"bundleId": {"data": {"type": "bundleIds", "id": "b-live"}}},
                        },
                    ],
                })
            if parsed.path == "/v1/apps":
                return self.send_json(200, {"data": [{"id": "app-1", "attributes": {"bundleId": app}}]})
            if parsed.path == "/v1/builds":
                return self.send_json(200, {"data": existing_builds})
            return self.send_json(404, {"error": parsed.path})

    server = ThreadingHTTPServer(("127.0.0.1", 0), ASCHandler)
    port = server.server_address[1]
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    base = f"http://127.0.0.1:{port}"
    dest = temp / "profiles-out"
    try:
        result = ios_profiles.fetch_asc_profiles(
            "KEY123",
            "ISSUER456",
            key_path,
            api_base=base,
            destinations=[dest],
            decode_fn=lambda p: plistlib.loads(p.read_bytes()),
        )
        assert result["team"] == "8XG39X5CL8"
        assert set(result["profiles"]) == {app, app + ".Share", app + ".Keyboard", app + ".LiveActivity"}
        assert len(list(dest.glob("*.mobileprovision"))) == 4

        avail = ios_profiles.check_asc_build("KEY123", "ISSUER456", key_path, api_base=base)
        assert avail["available"] is True

        existing_builds.append({"id": "build-205"})
        try:
            ios_profiles.check_asc_build("KEY123", "ISSUER456", key_path, api_base=base)
        except ValueError as err:
            assert "already exists" in str(err)
        else:
            raise AssertionError("expected duplicate ASC build rejection")
    finally:
        server.shutdown()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, help="Write the verified fixture receipt and its SHA256SUMS")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="unic-mobile-release-e2e-") as temporary:
        temp = Path(temporary)
        source_root = temp / "source"
        source_root.mkdir()
        subprocess.run(["git", "init", "--quiet"], cwd=source_root, check=True)
        notes = {"en": "### Features\n\n- Alpha Android notes.", "zh": "### 新功能\n\n- Android 中文说明。"}
        changelogs = source_root / "release/changelogs"
        for product in ("android", "ios"):
            (changelogs / product).mkdir(parents=True)
            if product == "android":
                for language, suffix, body in (
                    ("en", ".md", "### Features\n\n- Earlier Android feature. (#1204)"),
                    ("zh", ".zh.md", "### 新功能\n\n- 更早的 Android 功能。 (#1204)"),
                ):
                    (changelogs / product / ("v3.0.0-build.204" + suffix)).write_text(
                        f"## v3.0.0-build.204 ({product}) - 2026-11-25\n\n{body}\n", encoding="utf-8",
                    )
            for language, suffix in (("en", ".md"), ("zh", ".zh.md")):
                body = notes[language] if product == "android" else "- Decoy iOS notes."
                (changelogs / product / ("v3.0.0-build.205" + suffix)).write_text(
                    f"## v3.0.0-build.205 ({product}) - 2026-11-26\n\n{body}\n", encoding="utf-8",
                )
        (source_root / "release/android-notes.json").write_text(
            '{"en":"Decoy JSON","zh":"Decoy JSON"}', encoding="utf-8",
        )
        source_sha = commit_fixture_source(source_root, "Prepare separate mobile changelogs")
        en_path = changelogs / "android/v3.0.0-build.205.md"
        zh_path = changelogs / "android/v3.0.0-build.205.zh.md"
        en_path.write_text(en_path.read_text(encoding="utf-8").splitlines()[0] + "\n\n- Decoy HEAD.\n", encoding="utf-8")
        zh_path.unlink()
        rejected_sha = commit_fixture_source(source_root, "Remove Android translation from later revision")
        zh_path.write_text("## v3.0.0-build.205 (android) - 2026-11-26\n\n- Decoy working-tree translation.\n", encoding="utf-8")
        cand_dir = test_mobile_candidate_apk(temp, source_sha)
        android_receipt, ios_receipt = test_mobile_delivery_end_to_end(
            temp, cand_dir, source_root, rejected_sha, notes,
        )
        test_ios_asc_profiles(temp)
    if args.output:
        args.output.mkdir(parents=True, exist_ok=True)
        receipt = args.output / "mobile-delivery.json"
        receipt.write_text(json.dumps({
            "status": "passed",
            "android": android_receipt,
            "ios_github": ios_receipt,
            "ios_profiles": "passed",
        }, indent=2) + "\n", encoding="utf-8")
        (args.output / "SHA256SUMS").write_text(
            hashlib.sha256(receipt.read_bytes()).hexdigest() + "  mobile-delivery.json\n", encoding="utf-8",
        )
    print("PASS: mobile release fixture tests (Android APK/R2/FlareRelease/GitHub + iOS ASC profiles/GitHub)")


if __name__ == "__main__":
    main()
