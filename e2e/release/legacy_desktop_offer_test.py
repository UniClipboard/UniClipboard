#!/usr/bin/env python3
"""Unit and workflow tests for legacy Desktop alpha/stable upgrade offers."""

import hashlib
import io
from itertools import product
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import types
import unittest
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/release"))
import legacy_desktop_alpha as legacy  # noqa: E402

PREPARE_LEGACY_WORKFLOW = ROOT / ".github/workflows/prepare-legacy-desktop-alpha.yml"
PUBLISH_DESKTOP_WORKFLOW = ROOT / ".github/workflows/publish-desktop.yml"
RECOVER_ALPHA_WORKFLOW = ROOT / ".github/workflows/recover-desktop-alpha.yml"
NATIVE_SCRIPT = ROOT / "e2e/packaging/legacy-alpha-native.py"


def load_yaml(path):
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


def workflow_on(workflow):
    for key in ("on", True, "true"):
        if key in workflow:
            return workflow[key]
    raise KeyError("workflow is missing 'on' trigger block")


def sha256_bytes(data):
    return hashlib.sha256(data).hexdigest()


class FakeClientError(Exception):
    def __init__(self, code):
        super().__init__(code)
        self.response = {"Error": {"Code": code}}


def botocore_stub():
    botocore_mod = types.ModuleType("botocore")
    exceptions_mod = types.ModuleType("botocore.exceptions")
    exceptions_mod.ClientError = FakeClientError
    botocore_mod.exceptions = exceptions_mod
    return {
        "botocore": botocore_mod,
        "botocore.exceptions": exceptions_mod,
    }


class FakeR2Client:
    def __init__(self):
        self.objects = {}
        self.put_calls = []

    def head_object(self, Bucket, Key):
        if (Bucket, Key) not in self.objects:
            raise FakeClientError("404")
        body = self.objects[(Bucket, Key)]["Body"]
        return {"ContentLength": len(body)}

    def get_object(self, Bucket, Key):
        if (Bucket, Key) not in self.objects:
            raise FakeClientError("NoSuchKey")
        return {"Body": io.BytesIO(self.objects[(Bucket, Key)]["Body"])}

    def put_object(self, Bucket, Key, Body, ContentType=None, IfNoneMatch=None):
        self.put_calls.append(
            {
                "Bucket": Bucket,
                "Key": Key,
                "ContentType": ContentType,
                "IfNoneMatch": IfNoneMatch,
            }
        )
        if IfNoneMatch == "*" and (Bucket, Key) in self.objects:
            raise FakeClientError("PreconditionFailed")
        self.objects[(Bucket, Key)] = {"Body": Body, "ContentType": ContentType}


class LegacyDesktopOfferHelpersTests(unittest.TestCase):
    def test_channel_helpers(self):
        digest = "a" * 64
        self.assertEqual(legacy.offer_filename(), "desktop-legacy-alpha.json")
        self.assertEqual(legacy.offer_filename("alpha"), "desktop-legacy-alpha.json")
        self.assertEqual(legacy.offer_filename("stable"), "desktop-legacy-stable.json")
        self.assertEqual(
            legacy.offer_r2_key("alpha", digest),
            f"_control/desktop-legacy-alpha/{digest}.json",
        )
        self.assertEqual(
            legacy.offer_r2_key("stable", digest),
            f"_control/desktop-legacy-stable/{digest}.json",
        )
        self.assertEqual(legacy.channel_api_path("alpha"), "/api/channels/desktop%2Falpha")
        self.assertEqual(legacy.channel_api_path("stable"), "/api/channels/desktop%2Fstable")
        with self.assertRaises(ValueError):
            legacy.offer_filename("beta")
        with self.assertRaises(ValueError):
            legacy.offer_r2_key("stable", "not-a-digest")

    def test_validate_github_release(self):
        tag = "desktop/v2.0.1-build.1"
        legacy.validate_github_release(
            {"isDraft": False, "isPrerelease": True, "tagName": tag}, tag, channel="alpha"
        )
        with self.assertRaises(ValueError):
            legacy.validate_github_release(
                {"isDraft": False, "isPrerelease": False, "tagName": tag},
                tag,
                channel="alpha",
            )
        legacy.validate_github_release(
            {"isDraft": False, "isPrerelease": False, "tagName": tag},
            tag,
            channel="stable",
        )
        legacy.validate_github_release(
            {"isDraft": False, "isPrerelease": True, "tagName": tag},
            tag,
            channel="stable",
        )
        with self.assertRaises(ValueError):
            legacy.validate_github_release(
                {"isDraft": True, "isPrerelease": False, "tagName": tag},
                tag,
                channel="stable",
            )
        with self.assertRaises(ValueError):
            legacy.validate_github_release(
                {"isDraft": False, "isPrerelease": False, "tagName": "desktop/v2.0.0-build.1"},
                tag,
                channel="stable",
            )


class LegacyDesktopOfferFlowTests(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="unic-legacy-offer-test-"))
        self.legacy_source = self.tmp / "v1-source"
        (self.legacy_source / "apps/gui-go").mkdir(parents=True)

    def tearDown(self):
        shutil.rmtree(self.tmp, ignore_errors=True)

    def _build_fixture(self, version="2.0.1", build="1"):
        source_sha = "1" * 40
        manifest_digest = "b" * 64
        artifacts = []
        payloads = {}
        for platform, suffix in legacy.TARGETS.items():
            name = f"uniclipboard-{version}-build.{build}-{suffix}"
            data = f"payload-{platform}-{version}-{build}".encode()
            payloads[name] = data
            artifacts.append(
                {
                    "file": name,
                    "size": len(data),
                    "sha256": sha256_bytes(data),
                    "payload_signed": "-darwin-" in name,
                    "notarized": "-darwin-" in name,
                }
            )
        catalogue = {
            "version": version,
            "build_number": int(build),
            "product": "desktop",
            "development": False,
            "source_clean": True,
            "source_sha": source_sha,
            "artifacts": artifacts,
        }
        manifest_bytes = (json.dumps(catalogue, indent=2) + "\n").encode()
        return {
            "version": version,
            "build": build,
            "tag": f"desktop/v{version}-build.{build}",
            "source_sha": source_sha,
            "manifest_digest": manifest_digest,
            "manifest_bytes": manifest_bytes,
            "manifest_sha256": sha256_bytes(manifest_bytes),
            "payloads": payloads,
            "catalogue": catalogue,
        }

    def _run_prepare(self, fixture, channel, is_prerelease):
        output = self.tmp / f"out-{channel}-{is_prerelease}"

        def fake_request(base, path, body=None, access=False):
            if path.startswith("/artifacts/desktop/"):
                return {
                    "status": "available",
                    "product": "desktop",
                    "version": fixture["version"],
                    "build_number": int(fixture["build"]),
                    "fixture": False,
                    "manifest_sha256": fixture["manifest_sha256"],
                    "release": {"id": "rel-201-1"},
                }
            if path == "/api/releases/rel-201-1":
                return {
                    "data": {
                        "productId": "desktop",
                        "version": fixture["version"],
                        "buildNumber": fixture["build"],
                        "tagName": fixture["tag"],
                        "status": "ready",
                        "contentHash": fixture["manifest_digest"],
                        "source": fixture["source_sha"],
                    }
                }
            raise AssertionError(f"unexpected request: {base}{path}")

        def fake_check_output(cmd, text=True):
            if cmd[:2] == ["git", "-C"]:
                return legacy.SOURCE_COMMITS["1.6.2-alpha.2"] + "\n"
            if cmd[:3] == ["gh", "release", "view"]:
                return json.dumps(
                    {
                        "isDraft": False,
                        "isPrerelease": is_prerelease,
                        "tagName": fixture["tag"],
                    }
                )
            raise AssertionError(f"unexpected check_output: {cmd}")

        def fake_run(cmd, cwd=None, check=True):
            if cmd[:3] == ["gh", "release", "download"]:
                dest = Path(cmd[cmd.index("--dir") + 1])
                (dest / "release-manifest.json").write_bytes(fixture["manifest_bytes"])
                for name, data in fixture["payloads"].items():
                    (dest / name).write_bytes(data)
                return subprocess.CompletedProcess(cmd, 0)
            if cmd[:3] == ["go", "run", "./cmd/updater-sign"]:
                assets_dir = Path(cmd[cmd.index("--artifacts-dir") + 1])
                evidence_path = Path(cmd[cmd.index("--evidence") + 1])
                evidence_items = []
                for file_path in sorted(assets_dir.iterdir()):
                    sig_bytes = f"sig-for-{file_path.name}\n".encode()
                    sidecar = assets_dir / (file_path.name + ".sig")
                    sidecar.write_bytes(sig_bytes)
                    evidence_items.append(
                        {
                            "filename": file_path.name,
                            "verifiedByClient": True,
                            "sha256": sha256_bytes(file_path.read_bytes()),
                            "signatureSha256": sha256_bytes(sig_bytes),
                        }
                    )
                evidence_path.write_text(json.dumps({"artifacts": evidence_items}))
                return subprocess.CompletedProcess(cmd, 0)
            raise AssertionError(f"unexpected run: {cmd}")

        with (
            mock.patch.object(legacy, "request", side_effect=fake_request),
            mock.patch.object(legacy.subprocess, "check_output", side_effect=fake_check_output),
            mock.patch.object(legacy.subprocess, "run", side_effect=fake_run),
        ):
            record = legacy.prepare(
                fixture["version"],
                fixture["build"],
                "https://admin.example.test",
                self.legacy_source,
                output,
                channel=channel,
            )
        return output, record

    def test_prepare_stable_accepts_published_stable_release(self):
        fixture = self._build_fixture(version="2.0.1", build="1")
        output, record = self._run_prepare(fixture, channel="stable", is_prerelease=False)
        offer_path = output / "desktop-legacy-stable.json"
        self.assertTrue(offer_path.is_file())
        self.assertFalse((output / "desktop-legacy-alpha.json").exists())
        self.assertEqual(record["version"], "2.0.1")
        self.assertEqual(record["buildNumber"], "1")
        self.assertEqual(record["manifestDigest"], fixture["manifest_digest"])
        self.assertEqual(record["sourceVersions"], list(legacy.SOURCE_COMMITS))
        self.assertEqual(set(record["signatures"]), set(legacy.TARGETS))

    def test_prepare_alpha_rejects_non_prerelease_and_accepts_prerelease(self):
        fixture = self._build_fixture(version="2.0.1", build="1")
        with self.assertRaisesRegex(ValueError, "prerelease"):
            self._run_prepare(fixture, channel="alpha", is_prerelease=False)
        output, _ = self._run_prepare(fixture, channel="alpha", is_prerelease=True)
        self.assertTrue((output / "desktop-legacy-alpha.json").is_file())

    def test_stage_stable_and_alpha_to_distinct_r2_keys(self):
        fixture = self._build_fixture(version="2.0.1", build="1")
        for channel, is_prerelease, expected_rev in (
            ("alpha", True, 11),
            ("stable", False, 4),
        ):
            work, _ = self._run_prepare(fixture, channel=channel, is_prerelease=is_prerelease)
            receipts = self.tmp / f"receipts-{channel}"
            by_name = {item["file"]: item["sha256"] for item in fixture["catalogue"]["artifacts"]}
            for src_ver, target in product(legacy.SOURCE_COMMITS, legacy.TARGETS):
                rdir = receipts / f"legacy-native-{src_ver}-{target}"
                rdir.mkdir(parents=True)
                name = f"uniclipboard-{fixture['version']}-build.{fixture['build']}-{legacy.TARGETS[target]}"
                (rdir / "report.json").write_text(
                    json.dumps(
                        {
                            "status": "passed",
                            "channel": channel,
                            "source_version": src_ver,
                            "target": target,
                            "manifest_digest": fixture["manifest_digest"],
                            "candidate_sha256": by_name[name],
                        }
                    )
                )

            def fake_request(base, path, body=None, access=False, _channel=channel, _rev=expected_rev):
                if path.startswith("/artifacts/desktop/"):
                    return {
                        "status": "available",
                        "manifest_sha256": fixture["manifest_sha256"],
                        "release": {"id": "rel-201-1"},
                    }
                if path == "/api/releases/rel-201-1":
                    return {
                        "data": {
                            "contentHash": fixture["manifest_digest"],
                            "status": "ready",
                        }
                    }
                if path == legacy.channel_api_path(_channel):
                    return {
                        "data": {
                            "internalRevision": _rev,
                            "currentVersion": "2.0.0",
                            "currentBuildNumber": "9",
                        }
                    }
                raise AssertionError(f"unexpected request: {base}{path}")

            client = FakeR2Client()
            gh_output = self.tmp / f"gh-output-{channel}.txt"
            with (
                mock.patch.dict(sys.modules, botocore_stub()),
                mock.patch.object(legacy, "request", side_effect=fake_request),
            ):
                result = legacy.stage(
                    fixture["version"],
                    fixture["build"],
                    "https://admin.example.test",
                    "https://r2.example.test",
                    work,
                    receipts,
                    channel=channel,
                    github_output=gh_output,
                    client=client,
                )
                # Idempotent second call should not upload again.
                legacy.stage(
                    fixture["version"],
                    fixture["build"],
                    "https://admin.example.test",
                    "https://r2.example.test",
                    work,
                    receipts,
                    channel=channel,
                    github_output=gh_output,
                    client=client,
                )

            expected_key = f"_control/desktop-legacy-{channel}/{fixture['manifest_digest']}.json"
            self.assertEqual(result["status"], "staged")
            self.assertEqual(result["channel"], channel)
            self.assertEqual(result["r2_key"], expected_key)
            self.assertEqual(result["expected_revision"], expected_rev)
            self.assertEqual(result["native_receipts"], 12)
            self.assertEqual(len(client.put_calls), 1)
            self.assertEqual(client.put_calls[0]["Key"], expected_key)
            self.assertEqual(client.put_calls[0]["IfNoneMatch"], "*")
            self.assertIn(f"expected_revision={expected_rev}", gh_output.read_text())

    def test_stage_rejects_mismatched_receipt_channel(self):
        fixture = self._build_fixture(version="2.0.1", build="1")
        work, _ = self._run_prepare(fixture, channel="stable", is_prerelease=False)
        receipts = self.tmp / "receipts-bad-channel"
        by_name = {item["file"]: item["sha256"] for item in fixture["catalogue"]["artifacts"]}
        for src_ver, target in product(legacy.SOURCE_COMMITS, legacy.TARGETS):
            rdir = receipts / f"legacy-native-{src_ver}-{target}"
            rdir.mkdir(parents=True)
            name = f"uniclipboard-{fixture['version']}-build.{fixture['build']}-{legacy.TARGETS[target]}"
            (rdir / "report.json").write_text(
                json.dumps(
                    {
                        "status": "passed",
                        "channel": "alpha",
                        "source_version": src_ver,
                        "target": target,
                        "manifest_digest": fixture["manifest_digest"],
                        "candidate_sha256": by_name[name],
                    }
                )
            )
        with self.assertRaisesRegex(ValueError, "receipt channel mismatch"):
            legacy.stage(
                fixture["version"],
                fixture["build"],
                "https://admin.example.test",
                "https://r2.example.test",
                work,
                receipts,
                channel="stable",
                client=FakeR2Client(),
            )


class LegacyWorkflowWiringTests(unittest.TestCase):
    def test_legacy_mac_runner_is_limited_to_trusted_native_verification(self):
        jobs = load_yaml(PREPARE_LEGACY_WORKFLOW)["jobs"]
        native = jobs["native"]
        route = " ".join(native["runs-on"].split())
        self.assertEqual(
            route,
            "${{ matrix.target == 'darwin-aarch64' && github.repository == 'UniClipboard/UniClipboard' "
            "&& github.ref == 'refs/heads/main' && github.ref_protected && github.event_name == 'workflow_dispatch' "
            "&& vars.UNIC_MACBOOK != 'off' && vars.UNIC_MACBOOK_LEGACY == 'on' "
            "&& (github.workflow_ref == 'UniClipboard/UniClipboard/.github/workflows/publish-desktop.yml@refs/heads/main' "
            "|| github.workflow_ref == 'UniClipboard/UniClipboard/.github/workflows/prepare-legacy-desktop-alpha.yml@refs/heads/main') "
            "&& format('unic-mac-{0}-{1}-legacy', github.run_id, github.run_attempt) || matrix.runner }}",
        )
        entries = native["strategy"]["matrix"]["include"]
        arm = [entry for entry in entries if entry["target"] == "darwin-aarch64"]
        self.assertEqual(len(arm), 1)
        self.assertEqual(arm[0]["runner"], "macos-15")
        self.assertEqual(
            {arm[0]["source_version"], arm[0]["second_source_version"]},
            {"1.6.2", "1.6.2-alpha.2"},
        )
        self.assertNotIn("environment", native)
        for job in ("sign", "stage"):
            self.assertEqual(jobs[job]["runs-on"], "ubuntu-24.04")

    def test_prepare_legacy_workflow_supports_alpha_and_stable(self):
        wf = load_yaml(PREPARE_LEGACY_WORKFLOW)
        on_cfg = workflow_on(wf)
        dispatch_channel = on_cfg["workflow_dispatch"]["inputs"]["channel"]
        self.assertEqual(dispatch_channel["options"], ["alpha", "stable"])
        self.assertEqual(dispatch_channel["default"], "alpha")
        call_channel = on_cfg["workflow_call"]["inputs"]["channel"]
        self.assertEqual(call_channel["default"], "alpha")
        self.assertFalse(call_channel.get("required", False))

    def test_publish_desktop_stages_legacy_offer_for_both_alpha_and_stable(self):
        wf = load_yaml(PUBLISH_DESKTOP_WORKFLOW)
        legacy_job = wf["jobs"]["legacy_alpha"]
        self.assertEqual(legacy_job["with"]["channel"], "${{ inputs.channel }}")
        self.assertIn("inputs.channel == 'stable'", legacy_job["if"])
        promote_job = wf["jobs"]["desktop_promote"]
        self.assertEqual(
            promote_job["with"]["expected_revision"],
            "${{ needs.legacy_alpha.outputs.expected_revision }}",
        )
        self.assertIn("needs.legacy_alpha.result == 'success'", promote_job["if"])

    def test_recover_alpha_workflow_remains_compatible(self):
        wf = load_yaml(RECOVER_ALPHA_WORKFLOW)
        legacy_job = wf["jobs"]["legacy_alpha"]
        self.assertEqual(
            legacy_job["uses"], "./.github/workflows/prepare-legacy-desktop-alpha.yml"
        )
        self.assertNotIn("channel", legacy_job["with"])

    def test_native_script_accepts_channel_flag(self):
        proc = subprocess.run(
            [sys.executable, str(NATIVE_SCRIPT), "--help"],
            env={**os.environ, "NO_COLOR": "1"},
            text=True,
            capture_output=True,
            check=True,
        )
        plain = re.sub(r"\x1b\[[0-9;]*m", "", proc.stdout)
        self.assertIn("--channel {alpha,stable}", plain)


if __name__ == "__main__":
    unittest.main()
