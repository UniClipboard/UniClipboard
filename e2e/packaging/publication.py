#!/usr/bin/env python3
"""Exercise real release subprocesses and boto3 against disposable HTTP/S3 services."""

import argparse
import base64
import hashlib
import io
import tarfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
from urllib.parse import parse_qs, unquote, urlparse

ROOT = Path(__file__).resolve().parents[2]
p = argparse.ArgumentParser()
p.add_argument("--output", default=str(ROOT / ".cache/publication-e2e"))
a = p.parse_args()
out = Path(a.output).resolve()
out.mkdir(parents=True, exist_ok=True)
report = {
    "status": "running",
    "checks": [],
    "scope": "real boto3 conditional writes and release HTTP process fixture; no production credentials or mutations",
}
sys.path.insert(0, str(ROOT / "tools/release"))
import desktop_release as release  # noqa: E402 - repository tool path

report["source_sha"] = subprocess.check_output(
    ["git", "rev-parse", "HEAD"], cwd=ROOT, text=True
).strip()
report["source_files"] = {
    str(f.relative_to(ROOT)): hashlib.sha256(f.read_bytes()).hexdigest()
    for f in [
        ROOT / "tools/release/desktop_release.py",
        ROOT / "tools/release/desktop_delta.py",
        ROOT / "tools/release/delta/main.go.in",
        ROOT / "tools/release/delta/driver.go",
        ROOT / "tools/release/github_desktop.py",
        ROOT / "tools/release/requirements.txt",
        ROOT / "tools/release/update-sign/main.go",
        Path(__file__),
    ]
}

try:
    with tempfile.TemporaryDirectory(prefix="unic-publication-e2e-") as temporary:
        temp = Path(temporary)
        records = temp / "records"
        records.mkdir()
        cli_path = temp / "cli.json"
        release.save(
            cli_path,
            {
                "schema": 1,
                "product": "cli",
                "version": "2.0.0",
                "build_number": 1,
                "npm_version": "2.0.0-build.1",
                "source_clean": True,
                "targets": release.TARGETS,
                "packages": [
                    {
                        "name": name,
                        "version": "2.0.0-build.1",
                        "file": name.rsplit("/", 1)[-1] + ".tgz",
                    }
                    for name in [
                        *(release.package.cli.package_name(t) for t in release.TARGETS),
                        "@uniclipboard/cli",
                    ]
                ],
            },
        )
        cli_sha256 = release.package.sha(cli_path)
        keys = temp / "keys"
        for directory in (keys, temp / "mirror-keys"):
            subprocess.run(["go", "run", "./tools/release/update-sign", "-keygen", directory], cwd=ROOT, check=True)
        mirror_key = (temp / "mirror-keys/public.key").read_text().strip()
        metadata = temp / "products.toml"
        metadata.write_text(
            'schema=1\n[products.desktop]\nversion="2.0.0"\nbuild_number=1\ncli_manifest_sha256="'
            + cli_sha256
            + '"\ntargets='
            + json.dumps(release.TARGETS)
            + '\nupdate_public_key="' + (keys / "public.key").read_text().strip() + '"'
            + "\n"
        )
        for target in release.TARGETS:
            for kind in release.FORMATS[target.split("-")[0]]:
                directory = records / target / kind
                directory.mkdir(parents=True)
                name = target + "." + kind
                blob = ("fixture " + name).encode()
                (directory / name).write_bytes(blob)
                release.save(
                    directory / "artifacts.json",
                    {
                        "schema": 1,
                        "product": "desktop",
                        "version": "2.0.0",
                        "build_number": 1,
                        "source_sha": "a" * 40,
                        "source_clean": False,
                        "development": True,
                        "cli": {"manifest_sha256": cli_sha256},
                        "target": target,
                        "acceptance": {"native": True, "version_smoke": True},
                        "artifacts": [
                            {
                                "file": name,
                                "format": kind,
                                "sha256": hashlib.sha256(blob).hexdigest(),
                                "size": len(blob),
                                "signature": "fixture-only",
                            }
                        ],
                    },
                )
        objects, registrations, writes = {}, [], []
        revision = 0
        channel_build = None
        channel_changelogs = {}
        contract = "product-version-build-v1"
        inject = None
        github_prefix = "/repos/UniClipboard/UniClipboard"
        github_tag, github_page, github_assets = None, {}, {}
        simultaneous_delivery = False
        github_upload = threading.Event()
        r2_upload = threading.Event()
        reject_github_attachment = None

        def object_key(path):
            return (
                path.removeprefix("/uniclipboard-releases/")
                .removeprefix("/bucket/")
                .lstrip("/")
            )

        def asset_record(asset_id):
            name, data = github_assets[asset_id]
            return {
                "id": asset_id,
                "name": name,
                "size": len(data),
                "digest": "sha256:" + hashlib.sha256(data).hexdigest(),
            }

        delta_requests = []
        delta_bases = []
        class Server(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def send(self, status, data, content_type="application/json"):
                if isinstance(data, (dict, list)):
                    data = json.dumps(data).encode()
                self.send_response(status)
                self.send_header("Content-Type", content_type)
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)

            def access(self):
                return (
                    self.headers.get("CF-Access-Client-Id") == "fixture-id"
                    and self.headers.get("CF-Access-Client-Secret") == "fixture-secret"
                )

            def do_GET(self):
                path = unquote(urlparse(self.path).path)
                if path.startswith(github_prefix):
                    path = path.removeprefix(github_prefix)
                    if path.startswith("/git/ref/tags/") and github_tag:
                        return self.send(
                            200, {"object": {"type": "commit", "sha": github_tag}}
                        )
                    if path == "/releases":
                        return self.send(200, [github_page] if github_page else [])
                    if path == "/releases/1/assets":
                        return self.send(200, [asset_record(i) for i in github_assets])
                    if path.startswith("/releases/assets/"):
                        asset_id = int(path.rsplit("/", 1)[-1])
                        return self.send(
                            200, github_assets[asset_id][1], "application/octet-stream"
                        )
                    if path == "/releases/1":
                        return self.send(200, github_page)
                    return self.send(404, {"message": "Not Found"})
                if path.startswith("/api/") and not self.access():
                    return self.send(403, {})
                if path == "/api/desktop/delta-bases":
                    query = parse_qs(urlparse(self.path).query)
                    assert query == {"version": ["2.0.0"], "buildNumber": ["1"]}
                    delta_requests.append(query)
                    return self.send(200, {"data": {"bases": delta_bases}})
                if path in ("/api/contract", "/contract"):
                    return self.send(
                        200, {"buildIdentity": contract, "products": ["desktop"]}
                    )
                if path in (
                    "/api/channels/desktop/alpha",
                    "/api/channels/desktop/stable",
                ):
                    return self.send(
                        200,
                        {
                            "data": {
                                "internalRevision": revision,
                                "currentVersion": "2.0.0" if channel_build else None,
                                "currentBuildNumber": channel_build,
                            }
                        },
                    )
                if path in ("/v1/desktop/alpha.json", "/v1/desktop/stable.json"):
                    m = registrations[-1]
                    payload = {
                        **{
                            k: m[k]
                            for k in ["product", "version", "buildNumber", "artifacts"]
                        },
                        "notes": m.get("notes", {}).get("en", "")
                        + "\n\n<!-- zh -->\n\n"
                        + m.get("notes", {}).get("zh", ""),
                    }
                    if path == "/v1/desktop/stable.json" and "desktop/stable" in channel_changelogs:
                        payload["changelog"] = channel_changelogs["desktop/stable"]
                    return self.send(200, payload)
                key = object_key(path)
                if key not in objects:
                    return self.send(
                        404, b"<Error><Code>NoSuchKey</Code></Error>", "application/xml"
                    )
                return self.send(200, objects[key], "application/octet-stream")

            def do_PUT(self):
                global inject
                assert self.headers.get("Authorization", "").startswith(
                    "AWS4-HMAC-SHA256 "
                )
                assert self.headers.get("If-None-Match") == "*"
                key = object_key(unquote(urlparse(self.path).path))
                body = self.rfile.read(int(self.headers["Content-Length"]))
                if simultaneous_delivery:
                    r2_upload.set()
                    if not github_upload.wait(10):
                        return self.send(
                            400,
                            b"<Error><Code>GitHubUploadDidNotOverlap</Code></Error>",
                            "application/xml",
                        )
                if inject == key:
                    objects[key] = b"racing-conflict"
                    inject = None
                if key in objects:
                    return self.send(
                        412,
                        b"<Error><Code>PreconditionFailed</Code></Error>",
                        "application/xml",
                    )
                objects[key] = body
                writes.append(key)
                return self.send(200, b"", "application/xml")

            def do_POST(self):
                global github_tag, revision
                url = urlparse(self.path)
                if url.path.startswith(github_prefix):
                    path = url.path.removeprefix(github_prefix)
                    body = self.rfile.read(int(self.headers["Content-Length"]))
                    if path == "/git/refs":
                        github_tag = json.loads(body)["sha"]
                        return self.send(
                            201, {"object": {"type": "commit", "sha": github_tag}}
                        )
                    if path == "/releases":
                        github_page.update(
                            json.loads(body), id=1, html_url="http://127.0.0.1/fixture"
                        )
                        return self.send(201, github_page)
                    if path == "/releases/1/assets":
                        name = parse_qs(url.query)["name"][0]
                        if simultaneous_delivery:
                            github_upload.set()
                            if not r2_upload.wait(10):
                                return self.send(
                                    400, {"message": "R2 upload did not overlap"}
                                )
                        if name == reject_github_attachment:
                            return self.send(
                                422, {"message": "Injected attachment failure"}
                            )
                        if any(
                            existing == name for existing, _ in github_assets.values()
                        ):
                            return self.send(
                                422, {"message": "Cannot overwrite attachment"}
                            )
                        asset_id = len(github_assets) + 1
                        github_assets[asset_id] = name, body
                        return self.send(201, asset_record(asset_id))
                    return self.send(404, {"message": "Not Found"})
                if not self.access():
                    return self.send(403, {})
                data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                path = unquote(self.path)
                if path == "/api/releases/register":
                    assert len(data["artifacts"]) == 6
                    if registrations and data != registrations[0]:
                        return self.send(409, {})
                    if not registrations:
                        registrations.append(data)
                    return self.send(201, {"data": {"id": "desktop/2.0.0/build.1"}})
                if path in (
                    "/api/channels/desktop/alpha/promote",
                    "/api/channels/desktop/stable/promote",
                ):
                    channel = path.removeprefix("/api/channels/").removesuffix(
                        "/promote"
                    )
                    if data["expectedRevisions"][channel] != revision:
                        return self.send(409, {})
                    if "changelog" in data:
                        assert channel == "desktop/stable"
                        channel_changelogs[channel] = data["changelog"]
                    revision += 1
                    return self.send(200, {"data": {"internalRevision": revision}})
                return self.send(404, {})

            def do_PATCH(self):
                if self.path != github_prefix + "/releases/1":
                    return self.send(404, {"message": "Not Found"})
                github_page.update(
                    json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                )
                return self.send(200, github_page)

        server = ThreadingHTTPServer(("127.0.0.1", 0), Server)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        base = f"http://127.0.0.1:{server.server_port}"
        env = dict(
            os.environ,
            UNIC_MIRROR_PUBLIC_KEY=mirror_key,
            UNIC_UPDATE_PRIVATE_KEY=(keys / "private.key").read_text().strip(),
            AWS_ACCESS_KEY_ID="fixture-id",
            AWS_SECRET_ACCESS_KEY="fixture-secret",
            AWS_EC2_METADATA_DISABLED="true",
            CF_ACCESS_CLIENT_ID="fixture-id",
            CF_ACCESS_CLIENT_SECRET="fixture-secret",
            R2_ENDPOINT=base,
            RELEASE_ADMIN=base,
            GH_TOKEN="fixture-only",
            GH_ENTERPRISE_TOKEN="fixture-only",
        )
        tool = ROOT / "tools/release/desktop_release.py"

        def run(args, passed=True, error=None, script=tool):
            r = subprocess.run(
                [sys.executable, str(script), *map(str, args)],
                cwd=ROOT,
                env=env,
                text=True,
                capture_output=True,
                timeout=90,
            )
            if (r.returncode == 0) != passed:
                raise RuntimeError(r.stderr[-3000:])
            if error and error not in r.stderr:
                raise RuntimeError(r.stderr[-3000:])

        catalogue = temp / "catalogue"
        run(
            [
                "assemble",
                "--input",
                records,
                "--output",
                catalogue,
                "--metadata",
                metadata,
                "--development",
            ]
        )
        manifest = catalogue / "release-manifest.json"
        report["checks"].append("complete target/format catalogue assembled")
        notes = temp / "notes.json"
        release.save(notes, {"en": "Fixture", "zh": "Fixture"})
        publication = temp / "publication.json"
        command = [
            "publish",
            "--manifest",
            manifest,
            "--fixture",
            "--admin",
            base,
            "--public",
            base,
            "--endpoint",
            base,
            "--bucket",
            "bucket",
            "--cli-manifest",
            cli_path,
            "--notes",
            notes,
            "--published-at",
            "2026-11-13T00:00:00Z",
            "--receipt",
            publication,
        ]
        # The production path must reject this development fixture before contacting services.
        production = command.copy()
        production.remove("--fixture")
        run(production, passed=False)
        assert not writes and not registrations
        report["checks"].append(
            "development candidate rejected before production writes"
        )
        wrong_lock = temp / "wrong-cli.json"
        wrong_lock.write_bytes(cli_path.read_bytes() + b" ")
        mismatched = command.copy()
        mismatched[mismatched.index("--cli-manifest") + 1] = wrong_lock
        run(mismatched, passed=False, error="exact locked CLI manifest is required")
        assert not writes and not registrations
        report["checks"].append("Desktop publication rejects the wrong CLI lock")
        contract = "legacy"
        run(command, passed=False)
        assert not writes
        report["checks"].append("legacy service contract rejected before writes")
        contract = "product-version-build-v1"
        for invalid_key in ("", (keys / "public.key").read_text().strip()):
            env["UNIC_MIRROR_PUBLIC_KEY"] = invalid_key
            run(command, passed=False, error="distinct Ed25519 public key")
            assert not writes and not registrations
        env["UNIC_MIRROR_PUBLIC_KEY"] = mirror_key
        report["checks"].append("missing and reused mirror keys block publication before writes")
        run(command)
        assert (
            len(writes)
            == 3 + sum(len(release.FORMATS[t.split("-")[0]]) for t in release.TARGETS)
            and len(registrations) == 1
        )
        report["checks"].append(
            "all 22 packages, catalogue, signed update manifest and publication receipt uploaded and read back"
        )
        signed = objects["artifacts/desktop/2.0.0/build.1/desktop-update-v1.json"]
        assert hashlib.sha256(signed).hexdigest() == json.loads(publication.read_text())["update_manifest_sha256"]
        payload = json.loads(base64.b64decode(json.loads(signed)["payload"], validate=True))
        assert payload["mirrorPublicKey"] == mirror_key
        assert len(payload["artifacts"]) == 6
        for entry in payload["artifacts"]:
            assert len(base64.b64decode(entry["signature2"], validate=True)) == 64
            assert entry["signature2"] != entry["signature"]
            primary = entry["downloadUrl"]
            assert "urls" not in entry
            assert entry["fallbackUrls"] == [
                primary + "?source=origin",
                "https://github.com/UniClipboard/UniClipboard/releases/download/"
                "desktop%2Fv2.0.0-build.1/" + entry["filename"],
            ]
        report["checks"].append("six signed targets bind the independent mirror key, origin and exact GitHub tag")
        previous = len(writes)
        run(command)
        assert len(writes) == previous
        report["checks"].append(
            "retry preserves exact immutable bytes without overwrite"
        )
        first = next(iter(objects))
        original = objects[first]
        objects[first] = b"conflict"
        run(command, passed=False)
        assert len(writes) == previous
        report["checks"].append("existing conflicting object rejected before mutation")
        objects[first] = original
        run(command)
        promote = [
            "promote",
            "--manifest",
            manifest,
            "--publication",
            publication,
            "--fixture",
            "--admin",
            base,
            "--public",
            base,
            "--channel",
            "alpha",
            "--expected-revision",
            "0",
            "--receipt",
            temp / "promotion.json",
        ]
        # Only a current successful read-back can authorize promotion.
        unsigned = json.loads(publication.read_bytes())
        del unsigned["update_manifest_sha256"]
        missing = temp / "missing-sidecar.json"
        release.save(missing, unsigned)
        blocked = promote.copy()
        blocked[blocked.index(publication)] = missing
        run(blocked, passed=False, error="matching publication read-back receipt")
        assert revision == 0
        report["checks"].append("promotion requires signed manifest read-back")
        run(promote)
        assert revision == 1
        report["checks"].append(
            "revision-bound promotion and public numbered identity read-back"
        )
        run(promote, passed=False)
        assert revision == 1
        report["checks"].append("stale revision rejected")
        catalogue_json = release.package.cli.read_json(manifest)
        availability = release.package.cli.read_json(publication)
        acceptance_path = temp / "acceptance.json"
        acceptance = {
            platform: {
                "manifest_sha256": availability["manifest_sha256"],
                "evidence": "https://example.com/native-acceptance/" + platform,
                "artifacts": [
                    {
                        "file": a["file"],
                        "sha256": a["sha256"],
                        "package_lifecycle": "passed",
                        "native_gui": "passed",
                    }
                    for a in catalogue_json["artifacts"]
                    if a["target"].split("-")[0] == platform
                ],
            }
            for platform in release.FORMATS
        }
        stable = promote.copy()
        stable[stable.index("--channel") + 1] = "stable"
        stable[stable.index("--expected-revision") + 1] = "1"
        run(
            stable,
            passed=False,
            error="stable requires three native acceptance receipts",
        )
        stable += [
            "--cli-manifest",
            cli_path,
            "--acceptance",
            acceptance_path,
        ]
        release.save(
            acceptance_path, {k: v for k, v in acceptance.items() if k != "linux"}
        )
        run(stable, passed=False, error="stable requires one receipt each")
        release.save(acceptance_path, acceptance)
        mismatched = stable.copy()
        mismatched[mismatched.index("--cli-manifest") + 1] = wrong_lock
        run(mismatched, passed=False, error="exact locked CLI manifest is required")
        acceptance["linux"]["artifacts"][0]["sha256"] = "0" * 64
        release.save(acceptance_path, acceptance)
        run(stable, passed=False, error="invalid stable acceptance artifact")
        assert revision == 1
        acceptance["linux"]["artifacts"][0]["sha256"] = next(
            a["sha256"]
            for a in catalogue_json["artifacts"]
            if a["file"] == acceptance["linux"]["artifacts"][0]["file"]
        )
        release.save(acceptance_path, acceptance)
        run(stable)
        assert revision == 2
        report["checks"].append(
            "Stable verifies the exact CLI lock and all native receipts without an npm registry"
        )
        joint = stable + ["--forward-only"]
        joint[joint.index("--expected-revision") + 1] = "auto"
        run(joint)
        assert revision == 3
        channel_build = "1"
        run(joint)
        assert revision == 3
        channel_build = "2"
        run(joint, passed=False, error="joint release cannot downgrade")
        assert revision == 3
        report["checks"].append(
            "joint promotion reads the revision, resumes an exact selection and rejects a downgrade"
        )
        objects.clear()
        writes.clear()
        registrations.clear()
        catalogue_file = catalogue_json["artifacts"][0]["file"]
        conflict_key = f"artifacts/desktop/2.0.0/build.1/{catalogue_file}"
        inject = conflict_key
        publication.unlink()
        run(command, passed=False, error="conflicting immutable object")
        assert objects[conflict_key] == b"racing-conflict"
        assert (
            conflict_key not in writes
            and not registrations
            and not any(key.endswith("/publication.json") for key in objects)
            and release.package.cli.read_json(publication)["status"] == "failed"
        )
        report["checks"].append("racing conditional writer cannot overwrite an object")

        objects.clear()
        writes.clear()
        source = temp / "source"
        changelogs = source / "release/changelogs/desktop"
        changelogs.mkdir(parents=True)
        (source / ".source-commit").write_text(catalogue_json["source_sha"] + "\n")
        for suffix, note in [
            ("", "Parallel release fixture."),
            (".zh", "并行发布夹具。"),
        ]:
            (changelogs / f"v2.0.0-build.1{suffix}.md").write_text(
                f"## v2.0.0-build.1 (desktop) - 2026-11-13\n\n### Fixes\n\n- {note}\n",
                encoding="utf-8",
            )
        catalogue_json["published_at"] = "2026-11-13T00:00:00Z"
        release.save(manifest, catalogue_json)
        github_tool = ROOT / "tools/release/github_desktop.py"
        github_args = [
            f"--manifest={manifest}",
            f"--cli-manifest={cli_path}",
            f"--source-root={source}",
            f"--output={temp / 'github'}",
            "--fixture",
            f"--api-base={base}",
        ]

        def github(operation, receipt_option, error=None):
            run(
                [operation, *github_args, receipt_option, publication],
                passed=error is None,
                error=error,
                script=github_tool,
            )

        github_tag = "b" * 40
        github(
            "draft",
            "--publish-origin",
            error="Desktop tag source conflict",
        )
        assert not writes and not registrations and not github_page
        github_tag = None

        simultaneous_delivery = True
        reject_github_attachment = "darwin-amd64.dmg"
        github("draft", "--publish-origin", error="GitHub request failed")
        assert github_upload.is_set() and r2_upload.is_set()
        assert github_page["draft"] and len(registrations) == 1
        assert release.package.cli.read_json(publication)["status"] == "available"
        objects_after_upload = dict(objects)
        assets_after_upload = dict(github_assets)
        github(
            "publish",
            "--publication",
            error="complete draft staging is required",
        )
        assert github_page["draft"]
        report["checks"].append(
            "GitHub uploads and R2 writes overlap, with a failed GitHub attachment blocking the public page"
        )

        simultaneous_delivery = False
        reject_github_attachment = None
        github("draft", "--publish-origin")
        assert len(github_assets) == 33 and github_page["draft"]
        assert all(
            github_assets[id_] == asset for id_, asset in assets_after_upload.items()
        )
        assert objects == objects_after_upload and len(registrations) == 1
        rendered_notes = release.package.cli.read_json(
            temp / "github/desktop-notes.json"
        )
        assert registrations[0]["notes"] == rendered_notes
        report["checks"].append(
            "retry reuses the exact origin objects, restores missing GitHub attachments and shares the same notes"
        )

        contract = "legacy"
        github("draft", "--publish-origin", error="numbered product builds")
        assert github_page["draft"] and objects == objects_after_upload
        assert release.package.cli.read_json(publication)["status"] == "failed"
        github(
            "publish",
            "--publication",
            error="Release availability/promotion receipt mismatch",
        )
        assert github_page["draft"]
        contract = "product-version-build-v1"
        github("draft", "--publish-origin")
        github("publish", "--publication")
        assert not github_page["draft"] and github_page["prerelease"]
        assert objects == objects_after_upload and len(registrations) == 1
        report["checks"].append(
            "failed origin blocks a finished draft until both delivery proofs pass on retry"
        )
        channel_build = "1"
        updated_digest = release.package.sha(manifest)
        for entry in acceptance.values():
            entry["manifest_sha256"] = updated_digest
        release.save(acceptance_path, acceptance)
        run(
            [
                "promote",
                "--manifest",
                manifest,
                "--publication",
                publication,
                "--acceptance",
                acceptance_path,
                "--cli-manifest",
                cli_path,
                "--fixture",
                "--admin",
                base,
                "--public",
                base,
                "--channel",
                "stable",
                "--expected-revision",
                "auto",
                "--forward-only",
                "--source-root",
                source,
                "--receipt",
                temp / "stable-changelog-promotion.json",
            ]
        )
        assert "Parallel release fixture." in channel_changelogs["desktop/stable"]["en"]
        assert "并行发布夹具。" in channel_changelogs["desktop/stable"]["zh"]
        report["checks"].append(
            "desktop stable promote sends and reads back aggregated version_changelog"
        )

        # A new disposable origin exercises real delta generation and read-back.
        objects.clear()
        writes.clear()
        registrations.clear()
        sample = os.urandom(128 * 1024)
        def signed_linux(path, version):
            identity = dict(product="desktop", version=version, build_number=1, target="linux-amd64")
            with tarfile.open(path, "w:gz") as packed:
                for name, data in (("shared.bin", sample), ("release-identity.json", json.dumps(identity).encode())):
                    entry = tarfile.TarInfo(name)
                    entry.size = len(data)
                    packed.addfile(entry, io.BytesIO(data))
            return json.loads(subprocess.check_output(
                ["go", "run", "./tools/release/update-sign", "-file", path], cwd=ROOT, env=env
            ))

        old = temp / "prior.tar.gz"
        old_meta = signed_linux(old, "1.9.0")
        prior = temp / "prior.json"
        release.save(prior, dict(product="desktop", version="1.9.0", build_number=1, artifacts=[
            dict(old_meta, file=old.name, target="linux-amd64", updater=True)
        ]))
        linux = next(i for i in catalogue_json["artifacts"] if i["target"] == "linux-amd64" and i["updater"])
        linux.update(signed_linux(catalogue / linux["file"], "2.0.0"))
        release.save(manifest, catalogue_json)
        with_delta = command + ["--delta-base", prior, "--delta-base", prior]
        run(with_delta)
        signed = objects["artifacts/desktop/2.0.0/build.1/desktop-update-v1.json"]
        payload = json.loads(base64.b64decode(json.loads(signed)["payload"]))
        patch, = [d for item in payload["artifacts"] for d in item.get("deltas", [])]
        assert patch["from"] == "1.9.0-build.1" and patch["identity"]["path"] == "release-identity.json"
        assert len(base64.b64decode(patch["signature2"], validate=True)) == 64
        assert patch["signature2"] != patch["signature"]
        assert patch["fallbackUrls"] == [patch["downloadUrl"] + "?source=origin"]
        content = objects[urlparse(patch["downloadUrl"]).path.lstrip("/")]
        assert hashlib.sha256(content).hexdigest() == patch["sha256"] and len(content) == patch["size"]
        local = temp / "verified.delta"
        local.write_bytes(content)
        subprocess.run(["go", "run", "./tools/release/update-sign", "-verify", "-file", local,
                        "-public-key", old_meta["public_key"], "-signature", patch["signature"]], cwd=ROOT, check=True)
        previous = len(writes)
        run(with_delta)
        assert len(writes) == previous
        report["checks"].append("one verified signed patch per exact base, immutable publication and repeatable read-back")

        objects.clear()
        writes.clear()
        registrations.clear()
        delta_requests.clear()
        delta_bases.extend([
            dict(version="1.9.0", buildNumber="1"),
            dict(version="1.9.0", buildNumber="1"),
            dict(version="1.8.0", buildNumber="3"),
        ])
        old_prefix = "artifacts/desktop/1.9.0/build.1/"
        objects[old_prefix + "release-manifest.json"] = prior.read_bytes()
        objects[old_prefix + old.name] = old.read_bytes()
        automatic = command + ["--auto-deltas"]
        run(automatic)
        assert len(delta_requests) == 1
        assert objects["artifacts/desktop/2.0.0/build.1/desktop-update-v1.json"] == signed
        release.save(out / "registration.json", registrations[0])
        registered, = registrations[0]["deltas"]
        assert registered["platform"] == "linux-amd64"
        assert registered["sha256"] == patch["sha256"]
        assert registered["r2Key"] == urlparse(patch["downloadUrl"]).path.lstrip("/")
        assert registered["filename"] == "linux-amd64-from-1.9.0-build.1.delta"
        delta_bases.clear()
        del objects[old_prefix + old.name]
        del objects[old_prefix + "release-manifest.json"]
        previous = len(writes)
        run(automatic)
        assert len(delta_requests) == 1 and len(writes) == previous
        report["checks"].append("authenticated channel history, unavailable base omitted, patch registration and retry after history change")

        server.shutdown()
        server.server_close()
        report["status"] = "passed"
except BaseException as error:
    report["status"] = "failed"
    report["error"] = str(error)
    raise
finally:
    release.save(out / "report.json", report)
    (out / "SHA256SUMS").write_text(
        hashlib.sha256((out / "report.json").read_bytes()).hexdigest()
        + "  report.json\n"
    )
print(out / "report.json")
