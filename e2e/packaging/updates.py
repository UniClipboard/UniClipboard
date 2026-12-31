#!/usr/bin/env python3
"""Real signed HTTP downloads and mygo installation in disposable directories."""

import argparse
from contextlib import contextmanager
import copy
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
import os
from pathlib import Path
import platform
import plistlib
import shutil
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
from urllib.parse import parse_qs, urlsplit

ROOT = Path(__file__).resolve().parents[2]
p = argparse.ArgumentParser()
p.add_argument("--source-sha", help="Source revision for isolated checkout exports")
p.add_argument("--output", default=str(ROOT / ".cache/update-e2e"))
p.add_argument(
    "--prebuilt",
    type=Path,
    help="Task fixture directory with cross-built signer/probe, fixture keys and input.json",
)
a = p.parse_args()
out = Path(a.output).resolve()
out.mkdir(parents=True, exist_ok=True)
report = {
    "status": "running",
    "checks": [],
    "scope": "signed fixture HTTP and actual mygo install; no GUI or public mutation",
}


def run(args, env=None, passed=True, timeout=180, stdin=None):
    r = subprocess.run(
        list(map(str, args)),
        cwd=ROOT,
        env=env,
        encoding="utf-8",
        input=stdin,
        capture_output=True,
        timeout=timeout,
    )
    if (r.returncode == 0) != passed:
        raise RuntimeError(r.stderr[-3000:])
    if "-install" in args:
        lines = [line for line in r.stderr.splitlines() if '"msg":"desktop_update_install"' in line]
        assert len(lines) == 1 and len(lines[0]) < 512, "expected one bounded install record"
        record = json.loads(lines[0])
        assert record["from"] == "2.0.0-build.1" and record["to"] == "2.0.0-build.2"
        assert set(record) == {
            "time", "level", "msg", "from", "to", "selected", "last", "result",
            "verifiedBytes", "fullBytes", "fallbackReason",
        }
        assert "://" not in lines[0] and "prepare-install" not in lines[0]
        report.setdefault("install_records", []).append(record)
    return r.stdout


def build_fixture(output, package, *flags):
    started = time.monotonic()
    # Match the package build flags to reuse its Go cache. A cold compile
    # has its own deadline so the update process checks keep their limit.
    run(
        ["go", "build", "-trimpath", "-buildvcs=false", *flags, "-o", output, package],
        timeout=600,
    )
    print(f"Built {package} in {time.monotonic() - started:.1f}s", flush=True)


@contextmanager
def fixture_directory():
    temporary = tempfile.TemporaryDirectory(prefix="unic-update-e2e-")
    try:
        yield Path(temporary.name).resolve()
    finally:
        for attempt in range(10):
            try:
                temporary.cleanup()
                break
            except PermissionError as error:
                if getattr(error, "winerror", None) != 32 or attempt == 9:
                    raise
                time.sleep(0.5)


prebuilt = json.loads((a.prebuilt / "input.json").read_text()) if a.prebuilt else None
report["source_sha"] = (
    prebuilt["source_sha"] if prebuilt else a.source_sha or run(["git", "rev-parse", "HEAD"]).strip()
)
report["source_files"] = {
    f.relative_to(ROOT).as_posix(): hashlib.sha256(f.read_bytes()).hexdigest()
    for d in [
        "app/desktop/internal/appupdates",
        "internal/desktopupdate",
        "app/desktop/e2e/updateprobe",
        "tools/release/update-sign",
    ]
    for f in (ROOT / d).rglob("*.go")
}
report["source_files"]["e2e/packaging/updates.py"] = hashlib.sha256(
    Path(__file__).read_bytes()
).hexdigest()
if prebuilt:
    if prebuilt["source_files"] != report["source_files"]:
        raise ValueError("prebuilt updater fixture source mismatch")
    suffix = ".exe" if os.name == "nt" else ""
    if set(prebuilt["binaries_sha256"]) != {"sign" + suffix, "probe" + suffix}:
        raise ValueError("incomplete prebuilt updater fixture")
    for name, expected in prebuilt["binaries_sha256"].items():
        if (
            Path(name).name != name
            or hashlib.sha256((a.prebuilt / name).read_bytes()).hexdigest() != expected
        ):
            raise ValueError("prebuilt updater fixture binary mismatch")
    report["prebuilt_fixture"] = prebuilt
try:
    with fixture_directory() as temp:
        signer = temp / ("sign.exe" if os.name == "nt" else "sign")
        if prebuilt:
            shutil.copyfile(a.prebuilt / signer.name, signer)
            shutil.copytree(a.prebuilt / "keys", temp / "keys")
        else:
            build_fixture(signer, "./tools/release/update-sign")
            run([signer, "-keygen", temp / "keys"])
        run([signer, "-keygen", temp / "mirrors"])
        mirror_key = (temp / "mirrors/public.key").read_text().strip()
        key = (temp / "keys/public.key").read_text().strip()
        env = dict(
            os.environ,
            UNIC_UPDATE_PRIVATE_KEY=(temp / "keys/private.key").read_text().strip(),
        )
        target = (
            {"Darwin": "darwin", "Linux": "linux", "Windows": "windows"}[
                platform.system()
            ]
            + "-"
            + {
                "arm64": "arm64",
                "aarch64": "arm64",
                "ARM64": "arm64",
                "AMD64": "amd64",
                "x86_64": "amd64",
            }[platform.machine()]
        )
        report["target"] = target
        bundle = (
            temp / "Installed.app"
            if target.startswith("darwin")
            else temp / "Installed with spaces"
        )
        payload = bundle / "Contents/MacOS" if target.startswith("darwin") else bundle
        payload.mkdir(parents=True)
        probe = payload / ("probe.exe" if os.name == "nt" else "probe")
        update_id = "app.uniclipboard.desktop" if target.startswith("darwin") else "UniClipboard"
        linker = f"-X github.com/egoist/mygo.packageIdentifier={update_id} -X github.com/egoist/mygo.production=1 -X github.com/egoist/mygo.packageUpdateKey={key} -X github.com/egoist/mygo.packageUpdateFeed=https://invalid.example/update.json"
        if prebuilt:
            if prebuilt["target"] != target:
                raise ValueError("prebuilt updater fixture target mismatch")
            shutil.copyfile(a.prebuilt / probe.name, probe)
        else:
            build_fixture(probe, "./app/desktop/e2e/updateprobe", "-tags", "mygo_updates", "-ldflags", linker)
        owner_env = dict(os.environ)
        for variable in ("UNIC_HOME", "UNIC_SOCK", "UNIC_PROFILE"):
            owner_env.pop(variable, None)
        owner_command = [probe, "-owner"]
        portable = payload / "portable.dat"
        portable.write_bytes(b"")
        for marker, content, expected in [
            ("update-owner", "winget", "winget"),
            ("update-owner", "chocolatey", "chocolatey"),
            ("install.json", "{}", "Scoop"),
        ]:
            (payload / marker).write_text(content)
            assert json.loads(run(owner_command, env=owner_env)) == {
                "owner": expected, "self_managed": False,
            }
            (payload / marker).unlink()
            report["checks"].append(expected + " ownership takes precedence over portable mode")
        windows_portable = target.startswith("windows-")
        owner = json.loads(run(owner_command, env=owner_env))
        assert owner["owner"] == "portable archive"
        assert owner["self_managed"] == windows_portable
        if windows_portable:
            assert Path(owner["profile_dir"]) == payload / "data"
            (payload / "README.txt").write_text("portable instructions")
        else:
            portable.unlink()
        # User data is outside a macOS bundle; portable data is an unowned app-directory entry.
        user = temp / "profile" if target.startswith("darwin") else payload / "data"
        user.mkdir()
        (user / "preserve.txt").write_text("synthetic-user-data")
        (payload / "obsolete.txt").write_text("old-owned-file")
        (payload / ".mygo-files").write_text(probe.name + "\nobsolete.txt\n")
        archive_route = "/artifacts/desktop/2.0.0/build.2/archive.tar.gz"
        state = {}

        class Server(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                request = urlsplit(self.path)
                if request.path == "/v1/desktop/mirrors.json":
                    state["lookup_digest"] = parse_qs(request.query)["sha256"][0]
                    state["lookups"] = state.get("lookups", 0) + 1
                    self.write_response(503, b"")
                    return
                if request.path.endswith("/desktop-update-v1.json"):
                    self.write_response(200, state["signed"])
                    return
                if request.path in ("/patch", archive_route, "/archive.tar.gz", "/mirror"):
                    self.serve_archive(request)
                    return
                feed = state["feed"]
                if parse_qs(request.query).get("from") == ["2.0.0-build.1"]:
                    feed = {**feed, "notes": state.get("cumulative_notes", feed["notes"])}
                self.write_response(200, json.dumps(feed).encode())

            def serve_archive(self, request):
                if "transfers" in state:
                    state["transfers"].append(request.path)
                data = state["patch" if request.path == "/patch" else "archive"]
                scenario = state.get("scenario")
                if not scenario:
                    self.write_response(200, data)
                    return
                source = parse_qs(request.query).get("source", [""])[0]
                range_header = self.headers.get("Range", "")
                if range_header == "bytes=0-65535":
                    scenario["probes"].append(source)
                    state["barrier"].wait(timeout=2)
                    scenario["concurrent"] = True
                    if (source == "origin") != (scenario["mode"] == "fast origin"):
                        time.sleep(0.08)
                    self.write_response(206, data[:65536], {"Content-Range": f"bytes 0-65535/{len(data)}"})
                    return
                scenario["requests"].append([request.path, source, range_header])
                mode = scenario["mode"]
                split = len(data) // 2
                if mode == "fast origin":
                    self.write_response(200, data)
                    return
                if mode in ("cross-source resume", "bad prefix"):
                    if not source:
                        prefix = data[:split] if mode == "cross-source resume" else b"!" + data[1:split]
                        self.write_response(200, prefix, length=len(data))
                    elif not range_header:
                        self.write_response(200, data)
                    else:
                        self.write_response(206, data[split:], {"Content-Range": f"bytes {split}-{len(data)-1}/{len(data)}"})
                    return
                if mode in (
                    "mirror missing",
                    "mirror corrupt",
                    "mirror interrupted",
                    "unmarked redirect",
                ):
                    if source == "origin":
                        self.write_response(200, data)
                    elif request.path != "/mirror":
                        redirect = {"Location": "/mirror"}
                        if mode != "unmarked redirect":
                            redirect["X-Flare-Release-Source"] = "mirror"
                        self.write_response(302, b"", redirect)
                    elif mode in ("mirror missing", "unmarked redirect"):
                        self.write_response(404, b"")
                    elif mode == "mirror corrupt":
                        self.write_response(200, b"!" + data[1:])
                    else:
                        self.write_response(200, b"!" + data[1:split], length=len(data))
                    return
                if mode == "unterminated archive":
                    if len(scenario["requests"]) == 1:
                        self.protocol_version = "HTTP/1.1"
                        self.send_response(200)
                        self.send_header("Transfer-Encoding", "chunked")
                        self.end_headers()
                        self.wfile.write(f"{len(data):x}\r\n".encode() + data + b"\r\n")
                        self.close_connection = True
                    else:
                        self.write_response(200, data)
                    return
                if not range_header:
                    self.write_response(200, data[:split], length=len(data))
                    if mode == "cancel":
                        self.wfile.flush()
                        time.sleep(2)
                elif mode == "ignored range":
                    self.write_response(200, data)
                else:
                    start = split - 1 if mode == "invalid range" else split
                    self.write_response(
                        206,
                        data[split:],
                        {"Content-Range": f"bytes {start}-{len(data) - 1}/{len(data)}"},
                    )

            def write_response(self, status, data, headers=None, length=None):
                self.send_response(status)
                for name, value in (headers or {}).items():
                    self.send_header(name, value)
                self.send_header("Content-Length", str(len(data) if length is None else length))
                self.end_headers()
                try:
                    self.wfile.write(data)
                except (BrokenPipeError, ConnectionResetError):
                    pass

        server = ThreadingHTTPServer(("127.0.0.1", 0), Server)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        base = f"http://127.0.0.1:{server.server_port}"
        identity = {
            "product": "desktop",
            "version": "2.0.0",
            "build_number": 2,
            "target": target,
        }

        def archive(identity_value=identity, duplicate=False, missing=False):
            data = io.BytesIO()
            with tarfile.open(fileobj=data, mode="w:gz") as tar:
                prefix = (
                    "Installed.app/Contents/MacOS/"
                    if target.startswith("darwin")
                    else ""
                )
                entries = [
                    ("updated.txt", b"accepted-build-2"),
                    (probe.name, probe.read_bytes()),
                ]
                if not missing:
                    entries.append(
                        ("release-identity.json", json.dumps(identity_value).encode())
                    )
                if duplicate:
                    entries.append(
                        (
                            "other/release-identity.json",
                            json.dumps(identity_value).encode(),
                        )
                    )
                for name, content in entries:
                    entry = tarfile.TarInfo(prefix + name)
                    entry.size = len(content)
                    entry.mode = 0o755 if name == probe.name else 0o644
                    tar.addfile(entry, io.BytesIO(content))
            return data.getvalue()

        def select(blob, route=archive_route):
            state["archive"] = blob
            path = temp / "archive.tar.gz"
            path.write_bytes(blob)
            signature = json.loads(run([signer, "-file", path], env=env))
            state["feed"] = {
                "product": "desktop",
                "version": "2.0.0",
                "buildNumber": "2",
                "notes": "Fixture build",
                "artifacts": [
                    {
                        "platform": target,
                        "format": (
                            "app.tar.gz"
                            if target.startswith("darwin")
                            else "update.tar.gz"
                        ),
                        "downloadUrl": base + route,
                        "updater": True,
                        **{k: signature[k] for k in ("sha256", "size", "signature")},
                    }
                ],
            }

            sign_feed()

        def sign_feed(multi=False, authority=mirror_key, deltas=None):
            payload = copy.deepcopy(state["feed"])
            item = payload["artifacts"][0]
            if deltas is not None:
                item["deltas"] = deltas
            payload["mirrorPublicKey"] = authority
            item["fallbackUrls"] = [item["downloadUrl"]]
            if multi:
                item["fallbackUrls"].append(item["downloadUrl"] + "?source=origin")
            state["signed"] = run(
                [signer, "-manifest", "-public-key", key], env=env, stdin=json.dumps(payload)
            ).encode()

        install_result = "staged" if target.startswith("darwin") else "installed"
        valid = archive()
        select(valid)
        original = copy.deepcopy(state["feed"])
        downloads = temp / "downloads"
        downloads.mkdir()
        probe_env = dict(
            os.environ, TMPDIR=str(downloads), TMP=str(downloads), TEMP=str(downloads)
        )
        command = [probe, "-base", base, "-key", key]
        run(command, env=probe_env)
        assert state["lookups"] == 1
        report["checks"].append("valid signed archive accepted while mirror service is unavailable")
        first = [archive_route, "", ""]
        resume = [archive_route, "", f"bytes={len(valid) // 2}-"]
        mirror = ["/mirror", "", ""]
        origin = [archive_route, "origin", ""]
        report["download_scenarios"] = []
        sign_feed(authority=key)
        run(command, env=probe_env, passed=False)
        report["checks"].append("release key cannot act as the mirror authority")
        state["signed"] = b"{}"
        run(command, env=probe_env, passed=False)
        sign_feed()
        envelope = json.loads(state["signed"])
        envelope["payload"] = "AAAA" + envelope["payload"][4:]
        state["signed"] = json.dumps(envelope).encode()
        run(command, env=probe_env, passed=False)
        state["feed"]["version"] = "1.9.0"
        sign_feed()
        run(command, env=probe_env, passed=False)
        assert state["lookups"] == 1, "untrusted release caused mirror discovery"
        report["checks"].append("missing signature, tampered metadata and signed rollback rejected before mirror discovery")
        for mode, route, passed, requests in [
            ("fast origin", archive_route, True, [origin]),
            ("bad prefix", archive_route, True, [first, [archive_route, "origin", resume[2]], origin]),
            ("cross-source resume", archive_route, True, [first, [archive_route, "origin", resume[2]]]),
            ("resume", archive_route, True, [first, resume]),
            ("ignored range", archive_route, True, [first, resume]),
            ("invalid range", archive_route, False, [first, resume]),
            ("unterminated archive", archive_route, True, [first, first]),
            ("cancel", archive_route, False, [first]),
            ("mirror missing", archive_route, True, [first, mirror, origin]),
            ("mirror interrupted", archive_route, True, [first, mirror, [archive_route, "origin", resume[2]]]),
            ("mirror corrupt", archive_route, False, [first, mirror]),
            ("mirror corrupt", archive_route, True, [first, mirror, origin]),
            ("unmarked redirect", archive_route, False, [first, mirror]),
            (
                "mirror missing",
                "/archive.tar.gz",
                False,
                [["/archive.tar.gz", "", ""], mirror],
            ),
        ]:
            select(valid, route)
            multi = passed and (mode.startswith("mirror") or mode in ("fast origin", "cross-source resume", "bad prefix"))
            sign_feed(multi)
            scenario = {"mode": mode, "route": route, "requests": [], "probes": []}
            state["barrier"] = threading.Barrier(2)
            state["scenario"] = scenario
            report["download_scenarios"].append(scenario)
            try:
                options = ["-timeout", "500ms"] if mode == "cancel" else []
                started = time.monotonic()
                run(command + options, env=probe_env, passed=passed)
                scenario["elapsed_ms"] = round((time.monotonic() - started) * 1000)
                assert not multi or scenario.get("concurrent"), scenario
                assert scenario["requests"] == requests, scenario
                assert sorted(scenario["probes"]) == (["", "origin"] if multi else []), scenario
                assert not list(downloads.iterdir()), "private download files remain"
                scenario["passed"] = True
            finally:
                del state["scenario"]
        state["feed"] = copy.deepcopy(original)
        sign_feed()
        # The transport treats signed patch bytes as opaque until mygo applies them.
        patch = state["patch"] = valid[:131072]
        patch_path = temp / "fixture.delta"
        patch_path.write_bytes(patch)
        meta = json.loads(run([signer, "-file", patch_path], env=env))
        url = base + "/patch"
        delta = {
            "from": "2.0.0-build.1", "format": "mygo.delta", "downloadUrl": url,
            "fallbackUrls": [url, url + "?source=origin"],
            **{k: meta[k] for k in ("size", "sha256", "signature")},
        }
        before = state["lookups"]
        for choices in ([], [dict(delta, **{"from": "1.9.0-build.1"})], [delta, delta],
                        [dict(delta, signature=original["artifacts"][0]["signature"])]):
            sign_feed(deltas=choices)
            run(command + ["-delta"], env=probe_env, passed=False)
        assert state["lookups"] == before
        sign_feed(deltas=[delta])
        scenario = {"mode": "cross-source resume", "requests": [], "probes": []}
        state["scenario"] = scenario
        state["barrier"] = threading.Barrier(2)
        run(command + ["-delta"], env=probe_env)
        del state["scenario"]
        assert state["lookup_digest"] == meta["sha256"]
        assert scenario["requests"] == [["/patch", "", ""], ["/patch", "origin", "bytes=65536-"]], scenario
        report["delta_resume"] = scenario
        state["patch"] = b"!" + patch[1:]
        run(command + ["-delta"], env=probe_env, passed=False)
        run(command, env=probe_env)
        assert state["lookup_digest"] == original["artifacts"][0]["sha256"]
        assert not list(downloads.iterdir())
        report["checks"].append("exact signed delta, independent resume, corruption rejection and full archive availability")
        sign_feed()
        report["release_notes"] = []
        for language, notes, expected in [
            ("zh-CN", "Latest\n\n<!-- zh -->\n\n最新", "最新"),
            ("en", "Latest\n\n<!-- zh -->\n\n最新", "Latest"),
            ("ja", "Latest\n\n<!-- zh -->\n\n最新", "Latest"),
            ("zh-CN", "Latest\n\n<!-- zh -->\n\n", "Latest"),
            ("zh-CN", "Latest", "Latest"),
        ]:
            state["feed"]["notes"] = notes
            actual = json.loads(run(command + ["-notes", "-language", language], env=probe_env))
            report["release_notes"].append(
                {"language": language, "expected": expected, "actual": actual}
            )
            assert actual == expected, f"wrong update notes for {language}: {actual!r}"
        report["checks"].append("mygo receives notes in one language with English fallback")
        english = "## v2.0.0-build.3\n\nLatest\n\n## v2.0.0-build.2\n\nIntermediate"
        chinese = "## v2.0.0-build.3\n\n最新\n\n## v2.0.0-build.2\n\n中间版本"
        state["cumulative_notes"] = english + "\n\n<!-- zh -->\n\n" + chinese
        state["feed"] = {**original, "buildNumber": "3"}
        sign_feed()
        report["cumulative_release_notes"] = []
        for language, expected in [("en", english), ("zh-CN", chinese)]:
            actual = json.loads(run(command + ["-notes", "-language", language], env=probe_env))
            report["cumulative_release_notes"].append(
                {"language": language, "expected": expected, "actual": actual}
            )
            assert actual == expected, f"wrong cumulative update notes for {language}: {actual!r}"
        del state["cumulative_notes"]
        report["checks"].append("mygo receives cumulative notes for the installed build and selected language")
        state["feed"] = copy.deepcopy(original)
        sign_feed()
        for label, mutate in [
            ("wrong product", lambda f: f.update(product="cli")),
            ("wrong build", lambda f: f.update(buildNumber="0")),
            (
                "duplicate updater",
                lambda f: f["artifacts"].append(copy.deepcopy(f["artifacts"][0])),
            ),
            ("wrong format", lambda f: f["artifacts"][0].update(format="portable.zip")),
            (
                "HTTP public host",
                lambda f: f["artifacts"][0].update(downloadUrl="http://example.com/a"),
            ),
            ("wrong SHA256", lambda f: f["artifacts"][0].update(sha256="0" * 64)),
            ("wrong signature", lambda f: f["artifacts"][0].update(signature="AAAA")),
            ("wrong size", lambda f: f["artifacts"][0].update(size=1)),
        ]:
            state["feed"] = copy.deepcopy(original)
            mutate(state["feed"])
            run(command, env=probe_env, passed=False)
            report["checks"].append(label + " rejected")
        state["feed"] = copy.deepcopy(original)
        run(command + ["-channel", "invalid"], env=probe_env, passed=False)
        report["checks"].append("invalid channel rejected")
        for label, blob in [
            ("signed identity mismatch", archive({**identity, "build_number": 1})),
            ("duplicate identity", archive(duplicate=True)),
            ("missing identity", archive(missing=True)),
        ]:
            select(blob)
            run(command, env=probe_env, passed=False)
            report["checks"].append(label + " rejected")
        if not prebuilt:
            sys.path.insert(0, str(ROOT / "tools/release"))
            sys.dont_write_bytecode = True
            import desktop_delta

            for source in ("tools/release/desktop_delta.py", "tools/release/delta/main.go.in",
                           "tools/release/delta/driver.go", "go.mod", "go.sum"):
                report["source_files"][source] = hashlib.sha256((ROOT / source).read_bytes()).hexdigest()
            tool = desktop_delta.build_tool(temp)
            sample = os.urandom(128 * 1024)
            mac = target.startswith("darwin")
            prefix = "Installed.app/Contents/" if mac else ""
            relative = "Resources/" if mac else ""

            executable = ("MacOS/" if mac else "") + probe.name
            info = plistlib.dumps(dict(CFBundleExecutable=probe.name, CFBundlePackageType="APPL",
                                        CFBundleIdentifier="app.uniclipboard.e2e.updateprobe", LSUIElement=True))

            def tiny(build):
                path = temp / f"build-{build}.tar.gz"
                files = {
                    relative + "release-identity.json": json.dumps(
                        dict(identity, build_number=build)
                    ).encode(),
                    executable: probe.read_bytes(),
                    relative + "shared.bin": sample,
                    relative + "version.txt": str(build).encode(),
                }
                if mac:
                    files["Info.plist"] = info
                with tarfile.open(path, "w:gz") as tar:
                    for name, content in files.items():
                        entry = tarfile.TarInfo(prefix + name)
                        entry.mode = 0o755 if name == executable else 0o644
                        entry.size = len(content)
                        tar.addfile(entry, io.BytesIO(content))
                sig = json.loads(run([signer, "-file", path], env=env))
                record = dict(sig, file=path.name, target=target, updater=True)
                catalog = path.with_suffix(".json")
                catalog.write_text(json.dumps(dict(identity, build_number=build, artifacts=[record])))
                return catalog, path

            old, old_file = tiny(1)
            new, new_file = tiny(2)
            patch_file = temp / "real.delta"
            def generate():
                return desktop_delta.generate(tool, old, new, target, key, patch_file)
            prior = old_file.read_bytes()
            old_file.write_bytes(prior[:-1] + bytes([prior[-1] ^ 1]))
            try:
                generate()
            except subprocess.CalledProcessError:
                assert not patch_file.exists()
            else:
                raise AssertionError("tampered base accepted")
            old_file.write_bytes(prior)
            meta = generate()
            patch_bytes = patch_file.read_bytes()
            assert meta["size"] < new_file.stat().st_size
            select(new_file.read_bytes())
            real = dict(meta, downloadUrl=url, fallbackUrls=[url])
            real.pop("platform")
            real.pop("version")
            real["signature"] = json.loads(run([signer, "-file", patch_file], env=env))["signature"]
            report["delta_install"] = []
            modes = ["success", "corrupt patch", "wrong identity", "damaged base", "cancel"]
            if mac or os.name == "nt" or os.environ.get("DISPLAY"):
                modes.append("rollback")
            for mode in modes:
                case = temp / mode / bundle.name
                binary = case / probe.relative_to(bundle)
                binary.parent.mkdir(parents=True)
                shutil.copy2(probe, binary)
                dest = case / "Contents/Resources" if mac else case
                dest.mkdir(exist_ok=True)
                if mac:
                    (case / "Contents/Info.plist").write_bytes(info)
                (dest / "shared.bin").write_bytes(b"broken" if mode == "damaged base" else sample)
                (dest / "version.txt").write_text("1")
                (dest / "release-identity.json").write_text(json.dumps(dict(identity, build_number=1)))
                if not mac:
                    (dest / ".mygo-files").write_text(binary.name + "\nshared.bin\nversion.txt\nrelease-identity.json\n")
                selected = copy.deepcopy(real)
                if mode == "wrong identity":
                    selected["identity"]["sha256"] = "0" * 64
                state["patch"] = patch_bytes
                if mode == "corrupt patch":
                    state["patch"] = bytes([state["patch"][0] ^ 1]) + state["patch"][1:]
                sign_feed(deltas=[selected])
                state["transfers"] = []
                args = [binary, *command[1:], "-install"]
                if mode == "cancel":
                    args.append("-cancel-install")
                output = run(args, env=probe_env, passed=mode != "cancel")
                assert output.count("prepare-install") == 1, output
                reason = {
                    "corrupt patch": "delta_download_or_verification",
                    "wrong identity": "delta_index",
                    "damaged base": "delta_apply",
                }.get(mode, "")
                expected = ["/patch"] + ([archive_route] if reason else [])
                assert state["transfers"] == expected, state["transfers"]
                record = report["install_records"][-1]
                assert record["selected"] == "delta" and record["fallbackReason"] == reason, record
                assert record["last"] == ("full" if reason else "delta")
                assert record["result"] == ("cancelled" if mode == "cancel" else install_result)
                assert record["fullBytes"] == new_file.stat().st_size
                verified_patch = 0 if mode == "corrupt patch" else meta["size"]
                assert record["verifiedBytes"] == verified_patch + (record["fullBytes"] if reason else 0)
                end = time.monotonic() + 15
                while mode != "cancel" and time.monotonic() < end:
                    if (dest / "version.txt").exists() and (dest / "version.txt").read_bytes() == b"2":
                        break
                    time.sleep(0.05)
                assert (dest / "version.txt").read_text() == ("1" if mode == "cancel" else "2")
                assert (dest / "shared.bin").read_bytes() == sample
                if mode in ("rollback", "success") and "rollback" in modes:
                    home = case.parent / "startup"
                    home.mkdir()
                    startup = [binary, "-startup", home, "-version-file", dest / "version.txt"]
                    if mode == "rollback":
                        startup.append("-fail-start")
                        first = subprocess.run(startup, env=probe_env, timeout=20)
                        assert first.returncode == 73, first.returncode
                    run(startup, env=probe_env, timeout=20)
                    receipt = home / "started"
                    end = time.monotonic() + 15
                    while not receipt.exists() and time.monotonic() < end:
                        time.sleep(0.05)
                    expected_version = "1" if mode == "rollback" else "2"
                    assert receipt.read_text() == expected_version
                    assert (dest / "version.txt").read_text() == expected_version
                    if mode == "rollback":
                        assert (home / "mygo-rolled-back").read_text().startswith("2.0.0-build.2")
                    report["checks"].append(f"native restart {mode} started build {expected_version}")
                report["delta_install"].append(dict(mode=mode, transfers=state.pop("transfers")))
            report["checks"].append("standalone generation, authenticated delta installation, cancellation and fallback")
        select(valid)
        state["archive"] = b"!" + valid[1:]
        run(command + ["-install"], env=probe_env, passed=False)
        failed = report["install_records"][-1]
        assert failed["result"] == "failed" and failed["verifiedBytes"] == 0
        assert failed["selected"] == failed["last"] == "full" and not failed["fallbackReason"]
        state["archive"] = valid
        run(command + ["-install"], env=probe_env)
        record = report["install_records"][-1]
        assert record["selected"] == record["last"] == "full" and not record["fallbackReason"]
        assert record["verifiedBytes"] == record["fullBytes"] == len(valid)
        assert record["result"] == install_result
        report["checks"].append("bounded install diagnostics agree with actual transfers and outcomes")
        deadline = time.monotonic() + 20
        while not (payload / "updated.txt").exists() and time.monotonic() < deadline:
            time.sleep(0.05)
        assert (payload / "updated.txt").read_text() == "accepted-build-2"
        assert not (payload / "obsolete.txt").exists()
        assert (user / "preserve.txt").read_text() == "synthetic-user-data"
        if windows_portable:
            assert portable.read_bytes() == b""
            assert (payload / "README.txt").read_text() == "portable instructions"
            assert json.loads(run(owner_command, env=owner_env)) == owner
            report["checks"].append("updated Windows executable resolves the same portable profile")
        report["checks"].extend(
            [
                "mygo installed numbered build",
                "obsolete owned file removed",
                "user data preserved",
            ]
        )
        assert not list(downloads.iterdir()), "private download files remain"
        report["checks"].append("private downloads removed after success and failure")
        report["archive_sha256"] = hashlib.sha256(valid).hexdigest()
        server.shutdown()
        server.server_close()
        report["status"] = "passed"
finally:
    (out / "report.json").write_text(json.dumps(report, indent=2) + "\n")
    (out / "SHA256SUMS").write_text(
        hashlib.sha256((out / "report.json").read_bytes()).hexdigest()
        + "  report.json\n"
    )
print(out / "report.json")
