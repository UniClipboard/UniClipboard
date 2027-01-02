#!/usr/bin/env python3
"""Real packager/npm processes with a disposable loopback registry."""

import argparse
import base64
import copy
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tempfile
import threading
import tomllib
from urllib.parse import unquote, urlparse

sys.dont_write_bytecode = True
from migration_acceptance import accept_migration  # noqa: E402 - prevent bytecode in the checkout

ROOT = Path(__file__).resolve().parents[2]
p = argparse.ArgumentParser()
p.add_argument("--output", default=str(ROOT / ".cache/release-e2e"))
a = p.parse_args()
out = Path(a.output).resolve()
out.mkdir(parents=True, exist_ok=True)
report = {
    "checks": [],
    "commands": [],
    "status": "running",
    "not_run": [
        "production npm/OIDC/provenance",
        "native Windows/Linux hosts",
        "GUI",
        "Store",
        "real GitHub release APIs (command fixture only)",
    ],
}


def source_identity():
    paths = [
        p
        for directory in [
            "tools/release",
            "tools/package",
            "internal/releaseinfo",
            "e2e/release",
            "release",
            "app/service/cmd/unic",
            "internal/localpaths",
        ]
        for p in (ROOT / directory).rglob("*")
        if p.is_file() and "__pycache__" not in str(p)
    ]
    paths.extend((ROOT / "internal/v1migration").glob("*.go"))
    if (ROOT / ".gitattributes").exists():
        paths.append(ROOT / ".gitattributes")
    paths.extend(
        ROOT / name
        for name in [
            "go.mod",
            "go.sum",
            "LICENSE",
            "internal/v1migration/testdata/v3.json",
            "app/service/cmd/unic/main.go",
            "app/service/cmd/unicd/main.go",
            "app/desktop/cmd/unic-desktop/main.go",
            ".github/workflows/build-cli.yml",
            ".github/workflows/release-cli.yml",
            ".github/workflows/promote.yml",
        ]
    )
    return {
        str(p.relative_to(ROOT)): hashlib.sha256(p.read_bytes()).hexdigest()
        for p in sorted(set(paths))
    }


initial_source = source_identity()
registry_lock = threading.Lock()
packages = {}
pending_packages = {}
blobs = {}
uploads = []
tag_writes = []
fail_tag = None
upload_barrier = threading.Barrier(3, timeout=10)
overlap_targets = set()
overlap_entered = 0
active_uploads = 0
max_concurrent_uploads = 0
delayed_readback = set()
main_saw_pending = False
failed_upload = None


class Registry(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send(self, value, status=200, binary=False):
        data = value if binary else json.dumps(value).encode()
        self.send_response(status)
        self.send_header(
            "Content-Type", "application/octet-stream" if binary else "application/json"
        )
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        key = unquote(urlparse(self.path).path.lstrip("/"))
        with registry_lock:
            if key.startswith("tarballs/"):
                data = blobs.get(key)
                status = 200 if data is not None else 404
                binary = data is not None
                value = data if data is not None else {}
            elif key.startswith("-/package/") and key.endswith("/dist-tags"):
                name = key[len("-/package/") : -len("/dist-tags")]
                value = copy.deepcopy(packages.get(name, {}).get("dist-tags", {}))
                status, binary = 200, False
            elif key in packages:
                value = copy.deepcopy(packages[key])
                status, binary = 200, False
            else:
                value, status, binary = {"error": "not found"}, 404, False
        self.send(value, status, binary=binary)

    def do_PUT(self):
        global fail_tag, overlap_entered, active_uploads, max_concurrent_uploads, main_saw_pending
        key = unquote(urlparse(self.path).path.lstrip("/"))
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if key.startswith("-/package/") and "/dist-tags/" in key:
            name, tag = key[len("-/package/") :].split("/dist-tags/")
            with registry_lock:
                if fail_tag == tag:
                    fail_tag = None
                    return self.send({"error": "injected tag failure"}, 503)
                if body not in packages.get(name, {}).get("versions", {}):
                    return self.send({"error": "version missing"}, 404)
                packages[name]["dist-tags"][tag] = body
                tag_writes.append((name, tag, body))
            return self.send({"ok": True})
        if fail_tag == "publish" and key == "@uniclipboard/cli":
            fail_tag = None
            return self.send({"error": "injected package upload failure"}, 503)
        name = body["name"]
        if name == failed_upload:
            return self.send({"error": "injected platform upload failure"}, 403)
        wait_on_barrier = False
        with registry_lock:
            if name == "@uniclipboard/cli" and pending_packages:
                main_saw_pending = True
            if name in overlap_targets:
                active_uploads += 1
                max_concurrent_uploads = max(max_concurrent_uploads, active_uploads)
                overlap_entered += 1
                wait_on_barrier = overlap_entered <= upload_barrier.parties
        try:
            if wait_on_barrier:
                upload_barrier.wait()
            with registry_lock:
                if name in delayed_readback:
                    entry = pending_packages.setdefault(
                        name, {"name": name, "versions": {}, "dist-tags": {}}
                    )
                else:
                    entry = packages.setdefault(
                        name, {"name": name, "versions": {}, "dist-tags": {}}
                    )
                for version, manifest in body["versions"].items():
                    if version in entry["versions"] or version in packages.get(
                        name, {}
                    ).get("versions", {}):
                        return self.send({"error": "immutable version exists"}, 409)
                    payload = base64.b64decode(
                        next(iter(body["_attachments"].values()))["data"]
                    )
                    integrity = (
                        "sha512-"
                        + base64.b64encode(hashlib.sha512(payload).digest()).decode()
                    )
                    if manifest["dist"]["integrity"] != integrity:
                        return self.send({"error": "integrity mismatch"}, 400)
                    blob_key = f"tarballs/{name}/{version}.tgz"
                    blobs[blob_key] = payload
                    manifest["dist"]["tarball"] = base + "/" + blob_key
                    entry["versions"][version] = manifest
                    uploads.append((name, version))
                entry["dist-tags"].update(body["dist-tags"])
                if delayed_readback and delayed_readback.issubset(pending_packages):
                    for pending_name, pending_entry in pending_packages.items():
                        target_entry = packages.setdefault(
                            pending_name,
                            {"name": pending_name, "versions": {}, "dist-tags": {}},
                        )
                        target_entry["versions"].update(pending_entry["versions"])
                        target_entry["dist-tags"].update(pending_entry["dist-tags"])
                    pending_packages.clear()
        finally:
            if name in overlap_targets:
                with registry_lock:
                    active_uploads -= 1
        self.send({"ok": True}, 201)


server = ThreadingHTTPServer(("127.0.0.1", 0), Registry)
base = f"http://127.0.0.1:{server.server_port}"
threading.Thread(target=server.serve_forever, daemon=True).start()


def check(label, condition):
    report["checks"].append({"name": label, "passed": bool(condition)})
    if not condition:
        raise AssertionError(label)
    print("PASS " + label, flush=True)


def execute(argv, expected=0, input_text=None):
    r = subprocess.run(
        [str(x) for x in argv],
        cwd=ROOT,
        env=env,
        text=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        input=input_text,
    )
    report["commands"].append(
        {
            "argv": [str(x).replace(str(temp), "<TEMP>") for x in argv],
            "exit_code": r.returncode,
            "stdout": r.stdout[-2000:],
            "stderr": r.stderr[-2000:],
        }
    )
    if r.returncode != expected:
        raise AssertionError(f"command exit {r.returncode}: {argv}\n{r.stderr}")
    return r


try:
    with tempfile.TemporaryDirectory(prefix="unic-release-e2e-") as temporary:
        temp = Path(temporary)
        env = {
            k: v
            for k, v in os.environ.items()
            if not k.startswith(
                ("UNIC_", "NPM_TOKEN", "NODE_AUTH_TOKEN", "npm_config_", "NPM_CONFIG_")
            )
        }
        config = temp / "npmrc"
        config.write_text(
            f"registry={base}\n//127.0.0.1:{server.server_port}/:_authToken=local-fixture-only\nfetch-retries=0\naudit=false\nfund=false\ncache={temp}/npm-cache\n"
        )
        env["NPM_CONFIG_USERCONFIG"] = str(config)
        checkout = temp / "windows-style-checkout"
        (checkout / "release").mkdir(parents=True)
        canonical = (ROOT / "release/products.toml").read_bytes()
        metadata_file = checkout / "release/products.toml"
        metadata_file.write_bytes(canonical)
        if (ROOT / ".gitattributes").exists():
            shutil.copyfile(ROOT / ".gitattributes", checkout / ".gitattributes")
        git = [
            "git",
            "-C",
            checkout,
            "-c",
            "core.autocrlf=true",
            "-c",
            "core.hooksPath=" + str(temp / "no-hooks"),
        ]
        execute([*git, "init"])
        execute([*git, "add", "."])
        execute(
            [
                *git,
                "-c",
                "user.name=Release acceptance",
                "-c",
                "user.email=release-acceptance@example.invalid",
                "-c",
                "commit.gpgsign=false",
                "commit",
                "-m",
                "release checkout fixture",
            ]
        )
        metadata_file.unlink()
        execute([*git, "checkout", "--", "release/products.toml"])
        check(
            "Windows-style checkout preserves canonical release metadata bytes",
            metadata_file.read_bytes() == canonical,
        )
        tool = ROOT / "tools/release/release.py"
        builder = temp / "packager"
        execute(["go", "build", "-o", builder, "./tools/package"])
        operating_system = {"Darwin": "darwin", "Linux": "linux", "Windows": "windows"}[
            platform.system()
        ]
        architecture = {
            "arm64": "arm64",
            "aarch64": "arm64",
            "x86_64": "amd64",
            "AMD64": "amd64",
        }[platform.machine()]
        target = operating_system + "-" + architecture

        def build(number):
            metadata = temp / f"products-{number}.toml"
            metadata.write_text(
                f'schema = 1\n[products.cli]\nversion = "2.0.0"\nbuild_number = {number}\ntargets = ["{target}"]\n'
            )
            native = temp / f"native-{number}"
            execute(
                [builder, "-product", "cli", "-metadata", metadata, "-output", native]
            )
            execute([sys.executable, tool, "smoke", "--directory", native])
            dist = temp / f"npm-{number}"
            execute(
                [
                    sys.executable,
                    tool,
                    "assemble",
                    "--metadata",
                    metadata,
                    "--input",
                    native,
                    "--output",
                    dist,
                ]
            )
            return dist / "release-manifest.json"

        first = build(41)
        manifest = json.loads(first.read_text())
        report["candidate"] = manifest

        def distribute(command, path, channel, expected=0):
            receipt = temp / f"{command}-{channel}-receipt.json"
            execute(
                [
                    sys.executable,
                    tool,
                    command,
                    "--manifest",
                    path,
                    "--channel",
                    channel,
                    "--registry",
                    base,
                    "--receipt",
                    receipt,
                ],
                expected,
            )
            return json.loads(receipt.read_text())

        # Exercise four uploads without claiming native acceptance for other hosts.
        # Keep the first three invisible to read-back until the fourth finishes uploading,
        # proving slow registry read-back does not occupy upload slots.
        parallel = temp / "parallel"
        parallel.mkdir()
        targets = ["linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64"]
        names = [
            "@uniclipboard/cli-linux-x64",
            "@uniclipboard/cli-linux-arm64",
            "@uniclipboard/cli-darwin-x64",
            "@uniclipboard/cli-darwin-arm64",
        ]
        version = "2.0.0-build.1"
        items = []
        for name in [*names, "@uniclipboard/cli"]:
            package_dir = parallel / name.split("/")[1]
            package_dir.mkdir()
            metadata = {"name": name, "version": version}
            if name == "@uniclipboard/cli":
                metadata["optionalDependencies"] = dict.fromkeys(names, version)
            (package_dir / "package.json").write_text(json.dumps(metadata))
            output = execute(
                ["npm", "pack", package_dir, "--pack-destination", parallel]
            )
            filename = output.stdout.strip()
            data = (parallel / filename).read_bytes()
            items.append(
                {
                    "name": name,
                    "version": version,
                    "file": filename,
                    "sha256": hashlib.sha256(data).hexdigest(),
                    "integrity": "sha512-"
                    + base64.b64encode(hashlib.sha512(data).digest()).decode(),
                }
            )
        parallel_manifest = parallel / "release-manifest.json"
        parallel_manifest.write_text(
            json.dumps(
                {
                    "schema": 1,
                    "product": "cli",
                    "version": "2.0.0",
                    "build_number": 1,
                    "npm_version": version,
                    "targets": targets,
                    "packages": items,
                }
            )
        )
        overlap_targets.update(names)
        delayed_readback.update(names)
        result = distribute("publish", parallel_manifest, "alpha")
        check(
            "platform uploads overlap (capped at 3), do not stall on slow read-back, and finish before the main package",
            result["status"] == "available"
            and max_concurrent_uploads == 3
            and not main_saw_pending
            and uploads[-1][0] == "@uniclipboard/cli"
            and sorted(name for name, _ in uploads[:-1]) == sorted(names),
        )
        check("publish reuses tags set by npm publish", not tag_writes)
        overlap_targets.clear()
        delayed_readback.clear()
        pending_packages.clear()
        packages.clear()
        uploads.clear()

        for package in manifest["packages"]:
            packages[package["name"]] = {
                "name": package["name"],
                "versions": {},
                "dist-tags": {"alpha": "1.6.2-alpha.1", "latest": "1.6.1"},
            }
        untouched = copy.deepcopy(packages)
        blocked_name = manifest["packages"][0]["name"]
        for legacy in ["2.0.0-alpha.1", "99.0.0-alpha.1", "unexpected"]:
            packages[blocked_name]["dist-tags"]["alpha"] = legacy
            result = distribute("publish", first, "alpha", 1)
            check(
                "ambiguous legacy tag rejects before publication: " + legacy,
                result["status"] == "failed" and not uploads and not tag_writes,
            )
        packages.clear()
        packages.update(untouched)
        check(
            "alpha publication available",
            distribute("publish", first, "alpha")["status"] == "available",
        )
        check(
            "platform package publishes before main",
            [name for name, _ in uploads] == [p["name"] for p in manifest["packages"]],
        )
        check(
            "v2 alpha transition preserves v1 stable",
            all(p["dist-tags"]["latest"] == "1.6.1" for p in packages.values()),
        )
        installed = temp / "installed with spaces"
        execute(
            [
                "npm",
                "install",
                "--prefix",
                installed,
                "@uniclipboard/cli@alpha",
                "--registry",
                base,
                "--ignore-scripts",
                "--no-audit",
                "--no-fund",
            ]
        )
        for command in ["unic", "uniclip", "unicd"]:
            executable = installed / "node_modules" / ".bin" / command
            value = json.loads(execute([executable, "--version", "--json"]).stdout)
            check(
                command + " executes installed exact build",
                value["version"] == "2.0.0"
                and value["build_number"] == "41"
                and value["program"] == ("unic" if command == "uniclip" else command),
            )
            if command != "unicd":
                for reserved in ("Development", "Development-work"):
                    refusal = execute([executable, "--profile", reserved, "config", "path"], 2)
                    check(command + " rejects profile " + reserved,
                          "reserved for development builds" in refusal.stderr)
                failure = execute([executable, "daemon"], 2)
                check(command + " preserves failing exit code", failure.returncode == 2)
        accept_migration(ROOT, installed, temp, env, execute, check, report)
        before = len(uploads)
        alpha = copy.deepcopy(
            {name: p["dist-tags"]["alpha"] for name, p in packages.items()}
        )
        check(
            "stable promotion available",
            distribute("promote", first, "stable")["status"] == "available",
        )
        check("promotion does not upload packages", len(uploads) == before)
        check(
            "promotion preserves alpha",
            all(
                packages[name]["dist-tags"]["alpha"] == version
                for name, version in alpha.items()
            ),
        )
        check(
            "idempotent promotion reuses packages",
            distribute("promote", first, "stable")["status"] == "available"
            and len(uploads) == before,
        )
        changed = copy.deepcopy(manifest)
        changed["packages"][0]["integrity"] = "sha512-conflict"
        bad = temp / "changed.json"
        bad.write_text(json.dumps(changed))
        before_tags = len(tag_writes)
        check(
            "integrity conflict rejects before tag mutation",
            distribute("promote", bad, "stable", 1)["status"] == "failed"
            and len(tag_writes) == before_tags,
        )
        name = manifest["packages"][0]["name"]
        removed = packages[name]["versions"].pop(manifest["npm_version"])
        check(
            "missing target rejects complete promotion",
            distribute("promote", first, "stable", 1)["status"] == "failed"
            and len(tag_writes) == before_tags,
        )
        packages[name]["versions"][manifest["npm_version"]] = removed
        second = build(42)
        changed = json.loads(second.read_text())
        changed["packages"][0]["integrity"] = "sha512-wrong-unpublished-integrity"
        bad = second.parent / "wrong-integrity.json"
        bad.write_text(json.dumps(changed))
        before_uploads = len(uploads)
        check(
            "invalid local integrity rejects before any upload",
            distribute("publish", bad, "stable", 1)["status"] == "failed"
            and len(uploads) == before_uploads,
        )
        failed_upload = name
        result = distribute("publish", second, "stable", 1)
        failed_upload = None
        check(
            "platform failure keeps the main package on the previous build",
            result["status"] == "failed"
            and {p["name"]: p["status"] for p in result["packages"]}[name] == "failed"
            and ("@uniclipboard/cli", "2.0.0-build.42") not in uploads
            and packages["@uniclipboard/cli"]["dist-tags"]["latest"]
            == "2.0.0-build.41",
        )
        fail_tag = "publish"
        check(
            "partial destination failure is failed",
            distribute("publish", second, "stable", 1)["status"] == "failed",
        )
        check(
            "platform publication completed before main upload failure",
            packages[name]["dist-tags"]["latest"] == "2.0.0-build.42"
            and "2.0.0-build.42" in packages[name]["versions"],
        )
        check(
            "main stable stays on previous build after platform failure",
            packages["@uniclipboard/cli"]["dist-tags"]["latest"] == "2.0.0-build.41",
        )
        completed_uploads = len(uploads)
        check(
            "retry completes direct stable publication",
            distribute("publish", second, "stable")["status"] == "available",
        )
        check(
            "retry uploads only the previously missing main package",
            len(uploads) == completed_uploads + 1
            and uploads[-1][0] == "@uniclipboard/cli",
        )
        before_tags = len(tag_writes)
        check(
            "older build cannot replace stable",
            distribute("promote", first, "stable", 1)["status"] == "failed"
            and len(tag_writes) == before_tags,
        )
        # Isolated gh processes exercise orchestration; they do not contact GitHub.
        fixture = temp / "github"
        fixture.mkdir()
        (fixture / "bin").mkdir()
        shim = fixture / "bin" / "gh"
        shim.write_text(
            "#!"
            + sys.executable
            + "\n"
            + (ROOT / "e2e/release/github_fixture.py").read_text()
        )
        shim.chmod(0o755)
        env["PATH"] = str(shim.parent) + os.pathsep + env["PATH"]
        env["UNIC_GITHUB_FIXTURE"] = str(fixture)
        staged = temp / "staged"
        shutil.copytree(first.parent, staged)
        staged_manifest = staged / "release-manifest.json"
        value = json.loads(staged_manifest.read_text())
        value["source_clean"] = (
            True  # Fixture only; never submitted to a public registry.
        )
        staged_manifest.write_text(json.dumps(value))
        output = temp / "github-output"
        resumed = temp / "resumed"
        resume = [
            sys.executable,
            tool,
            "resume",
            "--metadata",
            temp / "products-41.toml",
            "--output",
            resumed,
            "--github-output",
            output,
        ]
        execute(resume)
        check(
            "missing durable record selects a new build",
            output.read_text().strip() == "staged=false",
        )
        record = [sys.executable, tool, "record", "--manifest", staged_manifest]
        execute(record)
        state = json.loads((fixture / "state.json").read_text())
        check(
            "durable staging creates the verified source tag first",
            state["tag"]["sha"] == value["source_sha"] and state["release"],
        )
        execute(record)
        check(
            "durable staging retry accepts identical existing assets",
            staged_manifest.read_bytes()
            == (fixture / "assets/release-manifest.json").read_bytes(),
        )
        competing = temp / "competing"
        shutil.copytree(staged, competing)
        competing_manifest = competing / "release-manifest.json"
        competing_manifest.write_text(json.dumps({**value, "metadata_sha256": "0" * 64}))
        conflict = execute([*record[:-1], competing_manifest], 1)
        check(
            "a different CLI manifest cannot claim the same source and build record",
            "durable build asset conflict: release-manifest.json" in conflict.stderr
            and (fixture / "assets/release-manifest.json").read_bytes()
            == staged_manifest.read_bytes(),
        )
        execute(resume)
        check(
            "release retry restores exact staged package bytes",
            output.read_text().splitlines()[-1] == "staged=true"
            and all(
                (resumed / p["file"]).read_bytes() == (staged / p["file"]).read_bytes()
                for p in value["packages"]
            ),
        )
        joint_metadata = temp / "joint-products.toml"
        joint_metadata.write_text(
            (temp / "products-41.toml").read_text()
            + '\n[products.desktop]\nversion = "2.0.0"\nbuild_number = 42\n'
            + f'targets = ["{target}"]\nupdate_public_key = ""\n'
        )
        joint_output = temp / "joint-cli"
        joint_resume = [
            joint_metadata
            if x == temp / "products-41.toml"
            else joint_output
            if x == resumed
            else x
            for x in resume
        ] + ["--reuse-published"]
        draft = execute(joint_resume, 1)
        check(
            "joint resume rejects a draft from different metadata",
            "conflicts with the selected source or metadata" in draft.stderr,
        )
        execute(["gh", "release", "edit", "cli/v2.0.0-build.41", "--draft=false"])
        execute(joint_resume)
        desktop_lock = temp / "desktop-lock.toml"
        execute(
            [
                sys.executable,
                ROOT / "tools/release/joint.py",
                "2.0.0",
                "--metadata",
                joint_metadata,
                "--cli-manifest",
                joint_output / "release-manifest.json",
                "--output",
                desktop_lock,
                "--github-output",
                output,
            ]
        )
        lock = tomllib.loads(desktop_lock.read_text())["products"]["desktop"]
        check(
            "joint release reuses published CLI bytes and binds the exact Desktop lock",
            (joint_output / "release-manifest.json").read_bytes()
            == staged_manifest.read_bytes()
            and (
                lock["build_number"],
                lock["cli_build_number"],
                lock["cli_manifest_sha256"],
            )
            == (42, 41, hashlib.sha256(staged_manifest.read_bytes()).hexdigest()),
        )
        bad_asset = fixture / "assets" / value["packages"][0]["file"]
        bad_asset.write_bytes(b"changed")
        execute(record, 1)
        check(
            "durable record rejects changed existing bytes",
            bad_asset.read_bytes() == b"changed",
        )
        report["status"] = "passed"
except BaseException as error:
    report["status"] = "failed"
    report["error"] = str(error)
    raise
finally:
    server.shutdown()
    report["source_sha"] = subprocess.check_output(
        ["git", "rev-parse", "HEAD"], cwd=ROOT, text=True
    ).strip()
    report["source_files"] = source_identity()
    report["source_unchanged"] = report["source_files"] == initial_source
    if not report["source_unchanged"]:
        report["status"] = "failed"
        report["error"] = "source changed during acceptance"
    text = json.dumps(report, indent=2).replace(base, "http://127.0.0.1:<PORT>") + "\n"
    (out / "report.json").write_text(text)
    (out / "SHA256SUMS").write_text(
        hashlib.sha256(text.encode()).hexdigest() + "  report.json\n"
    )
    print(
        json.dumps(
            {
                "status": report["status"],
                "checks": len(report["checks"]),
                "artifact": str(out),
            }
        )
    )

if report["status"] != "passed":
    sys.exit(1)
