#!/usr/bin/env python3
"""Unit tests for tools/release/package_channel_assets.py."""

import hashlib
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/release"))

import package_channel_assets as pca  # noqa: E402


def _sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


class FakeGitHub:
    """In-memory GitHub API fake that simulates list read-after-write lag."""

    def __init__(self, initial_releases=None, lag_created_in_list=True):
        self.releases = {}
        self.list_visible = []
        self.lag_created_in_list = lag_created_in_list
        self.next_id = 100
        self.calls = []
        for rel in initial_releases or []:
            self.releases[rel["id"]] = rel
            self.list_visible.append(rel)

    def api(self, method, path, body=None, upload=None, download=None, missing=False):
        self.calls.append((method, path, body, upload))
        if method == "GET" and path.startswith(f"{pca.PREFIX}/releases?"):
            return list(self.list_visible)
        if method == "GET" and path.startswith(f"{pca.PREFIX}/git/ref/tags/"):
            tag = path.removeprefix(f"{pca.PREFIX}/git/ref/tags/")
            for rel in self.releases.values():
                if not rel["draft"] and rel["tag_name"] == tag.replace("%2F", "/"):
                    return {"object": {"type": "commit", "sha": rel["target_commitish"]}}
            if missing:
                return None
            raise AssertionError(f"missing ref: {tag}")
        if method == "POST" and path == f"{pca.PREFIX}/releases":
            self.next_id += 1
            rel = {
                "id": self.next_id,
                "tag_name": body["tag_name"],
                "target_commitish": body["target_commitish"],
                "name": body["name"],
                "body": body["body"],
                "draft": body["draft"],
                "prerelease": body["prerelease"],
                "html_url": f"https://github.com/{pca.REPO}/releases/tag/{body['tag_name']}",
                "assets": [],
            }
            self.releases[rel["id"]] = rel
            if not self.lag_created_in_list:
                self.list_visible.append(rel)
            return dict(rel, assets=list(rel["assets"]))
        if method == "POST" and "/assets?name=" in path:
            rel_id = int(path.split("/releases/")[1].split("/")[0])
            name = path.split("name=", 1)[1]
            data = Path(upload).read_bytes()
            asset = {
                "name": name,
                "size": len(data),
                "digest": f"sha256:{_sha256(data)}",
                "_bytes": data,
            }
            self.releases[rel_id]["assets"].append(asset)
            return asset
        if method == "GET" and path.startswith(f"{pca.PREFIX}/releases/tags/"):
            tag = path.removeprefix(f"{pca.PREFIX}/releases/tags/").replace("%2F", "/")
            for rel in self.releases.values():
                if not rel["draft"] and rel["tag_name"] == tag:
                    return dict(rel, assets=list(rel["assets"]))
            raise AssertionError(f"published release not found: {tag}")
        if method == "GET" and path.startswith(f"{pca.PREFIX}/releases/"):
            rel_id = int(path.rsplit("/", 1)[1])
            rel = self.releases[rel_id]
            return dict(rel, assets=list(rel["assets"]))
        if method == "PATCH" and path.startswith(f"{pca.PREFIX}/releases/"):
            rel_id = int(path.rsplit("/", 1)[1])
            rel = self.releases[rel_id]
            rel["draft"] = body["draft"]
            rel["prerelease"] = body["prerelease"]
            return dict(rel, assets=list(rel["assets"]))
        raise AssertionError(f"unexpected call: {method} {path}")


class PackageChannelAssetsTest(unittest.TestCase):
    def _write_inputs(self, root: Path):
        manifest_path = root / "release-manifest.json"
        manifest = {
            "version": "2.1.0",
            "build_number": 9,
            "source_sha": "a" * 40,
        }
        manifest_path.write_text(json.dumps(manifest))
        bundle_path = root / "uniclipboard-nix.tar.gz"
        bundle_path.write_bytes(b"fake-nix-bundle")
        output = root / "out"
        output.mkdir()
        return manifest_path, bundle_path, output

    def _fake_download(self, gh: FakeGitHub):
        def _download(tag, directory, *patterns):
            directory.mkdir(parents=True, exist_ok=True)
            rel = next(
                r for r in gh.releases.values() if not r["draft"] and r["tag_name"] == tag
            )
            by_name = {a["name"]: a["_bytes"] for a in rel["assets"]}
            for pattern in patterns:
                (directory / pattern).write_bytes(by_name[pattern])

        return _download

    def test_publish_new_release_handles_list_read_after_write_lag(self):
        with tempfile.TemporaryDirectory() as tmp:
            manifest_path, bundle_path, output = self._write_inputs(Path(tmp))
            gh = FakeGitHub(lag_created_in_list=True)
            with (
                mock.patch.object(pca, "check_current"),
                mock.patch.object(pca, "release_assets", side_effect=self._fake_download(gh)),
            ):
                pca.publish(gh, "nix", output, manifest_path, [bundle_path], upload=gh)

            list_calls = [
                c for c in gh.calls if c[0] == "GET" and c[1].startswith(f"{pca.PREFIX}/releases?")
            ]
            self.assertEqual(len(list_calls), 1, "should not re-list releases after POST")
            rel = gh.releases[101]
            self.assertFalse(rel["draft"])
            self.assertTrue(rel["prerelease"])
            self.assertEqual(
                {a["name"] for a in rel["assets"]},
                {"uniclipboard-nix.tar.gz", "release-manifest.json", "SHA256SUMS.txt"},
            )
            pub = json.loads((output / "publication.json").read_text())
            self.assertEqual(pub["status"], "available")
            self.assertEqual(pub["tag"], "nix/v2.1.0-build.9")

    def test_publish_resumes_existing_partial_draft(self):
        with tempfile.TemporaryDirectory() as tmp:
            manifest_path, bundle_path, output = self._write_inputs(Path(tmp))
            bundle_bytes = bundle_path.read_bytes()
            existing = {
                "id": 42,
                "tag_name": "nix/v2.1.0-build.9",
                "target_commitish": "a" * 40,
                "name": "UniClipboard nix 2.1.0-build.9",
                "body": "Package-manager assets for Desktop 2.1.0-build.9.",
                "draft": True,
                "prerelease": True,
                "html_url": f"https://github.com/{pca.REPO}/releases/tag/nix/v2.1.0-build.9",
                "assets": [
                    {
                        "name": "uniclipboard-nix.tar.gz",
                        "size": len(bundle_bytes),
                        "digest": f"sha256:{_sha256(bundle_bytes)}",
                        "_bytes": bundle_bytes,
                    }
                ],
            }
            gh = FakeGitHub(initial_releases=[existing])
            with (
                mock.patch.object(pca, "check_current"),
                mock.patch.object(pca, "release_assets", side_effect=self._fake_download(gh)),
            ):
                pca.publish(gh, "nix", output, manifest_path, [bundle_path], upload=gh)

            post_releases = [c for c in gh.calls if c[0] == "POST" and c[1] == f"{pca.PREFIX}/releases"]
            self.assertEqual(post_releases, [])
            upload_paths = [c[1] for c in gh.calls if c[0] == "POST" and "/assets?name=" in c[1]]
            self.assertEqual(
                upload_paths,
                [
                    f"{pca.PREFIX}/releases/42/assets?name=SHA256SUMS.txt",
                    f"{pca.PREFIX}/releases/42/assets?name=release-manifest.json",
                ],
            )
            self.assertFalse(gh.releases[42]["draft"])


if __name__ == "__main__":
    unittest.main()
