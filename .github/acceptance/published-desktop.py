"""Exercise the published Desktop binaries inside disposable native runners."""

import base64
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import platform
import plistlib
import shutil
import subprocess
import sys
import tempfile
from threading import Thread
import time
import traceback
from urllib.request import Request, urlopen
from uuid import uuid4

VERSION = '2.8.1'
BUILD = '1'
SOURCE = '4406d82e2a01e5eab45fab4ea343422c76b35cc5'
CATALOGUE = '2e913b5c7da843089d59becbbdfb9ee2e93cba66348e2b40bb77868335aa4324'
REPO = "UniClipboard/UniClipboard"
CLI_MANIFEST = "desktop-cli-manifest.json"
CLI_CATALOGUE = 'd88b8cd8a8a5e97193a6767c9c38426a1479ed5af5f92b6c905e9d9c2acdf57b'
CLI_IDENTITY = (VERSION, BUILD, SOURCE)
TAG = f"desktop/v{VERSION}-build.{BUILD}"
ASSETS = Path(".published-desktop-assets").resolve()
EVIDENCE = Path(".published-desktop-evidence").resolve()
TOOLS = Path(__file__).resolve().parent
UPDATE_KEY = "4/pGKRfV8KGneAnMEci+DnpdrnoFLM5uVhDq0Kp/pvk="


def sha(path):
    with path.open("rb") as handle:
        return hashlib.file_digest(handle, "sha256").hexdigest()


def run(*argv, env=None, cwd=None, capture=False, timeout=120):
    return subprocess.run(
        [str(arg) for arg in argv],
        env=env,
        cwd=cwd,
        check=True,
        timeout=timeout,
        stdout=subprocess.PIPE if capture else None,
        stderr=subprocess.PIPE if capture else None,
    ).stdout


def fetch(name):
    run(
        "gh", "release", "download", TAG, "-R", REPO, "--pattern", name, "--dir", ASSETS
    )
    return ASSETS / name


def artifacts(target, scope):
    manifest = ASSETS / "release-manifest.json"
    if sha(manifest) != CATALOGUE:
        raise RuntimeError("Published catalogue digest mismatch")
    info = json.loads(manifest.read_bytes())
    if (info["source_sha"], str(info["build_number"]), info["version"]) != (
        SOURCE,
        BUILD,
        VERSION,
    ):
        raise RuntimeError("Published catalogue identity mismatch")
    cli_path = ASSETS / CLI_MANIFEST
    if sha(cli_path) != CLI_CATALOGUE or info["cli_manifest_sha256"] != CLI_CATALOGUE:
        raise RuntimeError("Published CLI lock mismatch")
    cli = json.loads(cli_path.read_bytes())
    if (cli["version"], str(cli["build_number"]), cli["source_sha"]) != CLI_IDENTITY:
        raise RuntimeError("Published CLI identity mismatch")
    result = [
        item
        for item in info["artifacts"]
        if item["target"] == target
        and (
            item["format"] == scope
            if scope != "desktop"
            else item["format"] not in {"rpm", "archlinux"}
        )
    ]
    if not result:
        raise RuntimeError(f"No artifacts for {target} / {scope}")
    return result


def download(target, scope):
    ASSETS.mkdir()
    manifest = fetch("release-manifest.json")
    cli_manifest = fetch(CLI_MANIFEST)
    rows = artifacts(target, scope)
    shutil.copyfile(cli_manifest, EVIDENCE / cli_manifest.name)
    shutil.copyfile(manifest, EVIDENCE / manifest.name)
    for item in rows:
        path = fetch(item["file"])
        if path.stat().st_size != item["size"] or sha(path) != item["sha256"]:
            raise RuntimeError(f"Published artifact mismatch: {path.name}")
        if item["format"] in {"app.tar.gz", "update.tar.gz"}:
            signature = fetch(path.name + ".sig")
            shutil.copyfile(signature, EVIDENCE / signature.name)
        print(f"{path.name} {item['sha256']}", flush=True)


def identity(program, env):
    value = json.loads(run(program, "--version", "--json", env=env, capture=True))
    if (value["version"], value["build_number"], value["source_sha"]) != (
        VERSION,
        BUILD,
        SOURCE,
    ):
        raise RuntimeError(f"Installed Desktop identity mismatch: {value}")
    return value


def install_update(artifact, dest, target, expected, env):
    """Install the original signed archive using the existing native SDK probe."""
    suffix = ".exe" if platform.system() == "Windows" else ""
    probe = dest / f"probe{suffix}"
    probe.parent.mkdir(parents=True)
    linker = (
        "-X github.com/egoist/mygo.production=1 "
        f"-X github.com/egoist/mygo.packageUpdateKey={UPDATE_KEY} "
        "-X github.com/egoist/mygo.packageUpdateFeed=https://invalid.example/update.json"
    )
    run(
        "go",
        "build",
        "-ldflags",
        linker,
        "-o",
        probe,
        "./app/desktop/e2e/updateprobe",
        env=env,
        timeout=270,
    )
    data = dest / "data"
    data.mkdir()
    preserved = data / "acceptance-data"
    preserved.write_text("user-data")
    (dest / "obsolete.txt").write_text("previous-owned-file")
    (dest / ".mygo-files").write_text("obsolete.txt\n")
    signed_path = f"/artifacts/desktop/{VERSION}/build.{BUILD}/desktop-update-v1.json?source=origin"
    request = Request("https://release.uniclipboard.app" + signed_path,
                      headers={"User-Agent": "UniClipboard-Release"})
    with urlopen(request, timeout=30) as response:
        signed = response.read()
    if hashlib.sha256(signed).hexdigest() != "870b7bce909627cbb3e77cab0c02b63db16a52945384d022f56cdfefc4b1bc52":
        raise RuntimeError("Unexpected numbered update manifest")
    (EVIDENCE / "desktop-update-v1.json").write_bytes(signed)
    payload = json.loads(base64.b64decode(json.loads(signed)["payload"]))
    selected, = [a for a in payload["artifacts"] if a["platform"] == target and a["updater"]]
    if (selected["sha256"], selected["size"], selected["format"], selected["signature"]) != (
        expected["sha256"], expected["size"], expected["format"],
        (ASSETS / (artifact.name + ".sig")).read_text().strip(),
    ):
        raise RuntimeError("Numbered update differs from the accepted archive")
    # Keep the live Alpha and Stable channels unchanged. The SDK verifies the
    # published signed manifest and downloads from its real release URLs.
    feed = json.dumps(dict(product="desktop", version=VERSION, buildNumber=BUILD,
                           artifacts=[selected])).encode()
    requests = []

    class ReleaseServer(BaseHTTPRequestHandler):
        def do_GET(self):
            requests.append(self.path)
            if self.path == signed_path:
                body = signed
            elif self.path.partition("?")[0] == "/v1/desktop/stable.json":
                body = feed
            else:
                self.send_error(404)
                return
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

    with ThreadingHTTPServer(("127.0.0.1", 0), ReleaseServer) as server:
        base = f"http://127.0.0.1:{server.server_port}"
        worker = Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            run(probe, "-base", base, "-key", UPDATE_KEY, "-install", env=env)
        finally:
            server.shutdown()
            worker.join()
        wait_for(
            lambda: (dest / f"unic-desktop{suffix}").is_file(), "SDK to install Desktop"
        )
        if (
            signed_path not in requests
            or (dest / "obsolete.txt").exists()
            or preserved.read_text() != "user-data"
        ):
            raise RuntimeError(
                "Native update did not replace owned files and preserve local data"
            )


def install(artifact, item, work, env):
    kind = item["format"]
    dest = work / "install"
    if kind == "dmg":
        mount = work / "volume"
        details = plistlib.loads(
            run(
                "hdiutil",
                "attach",
                "-readonly",
                "-nobrowse",
                "-mountpoint",
                mount,
                "-plist",
                artifact,
                capture=True,
            )
        )
        device = details["system-entities"][0]["dev-entry"]
        try:
            dest.mkdir()
            run("ditto", mount / "UniClipboard.app", dest / "UniClipboard.app")
        finally:
            run("hdiutil", "detach", device)
    elif kind == "update.tar.gz":
        install_update(artifact, dest, item["target"], item, env)
    elif kind in {"app.tar.gz", "portable.zip"}:
        dest.mkdir()
        run("tar", "-xf", artifact, "-C", dest)
    elif kind == "setup.exe":
        if any(char.isspace() for char in str(dest)):
            raise RuntimeError("Use a runner-owned NSIS destination with no spaces")
        run(artifact, "/S", f"/D={dest}", env=env)
        run(artifact, "/S", f"/D={dest}", env=env)
    elif kind in {"deb", "rpm", "archlinux"}:
        if kind == "deb":
            run("sudo", "apt-get", "install", "-y", artifact)
            run("sudo", "apt-get", "install", "--reinstall", "-y", artifact)
        elif kind == "rpm":
            run("dnf", "-y", "install", artifact)
            run("rpm", "-U", "--replacepkgs", artifact)
        else:
            run("pacman", "-U", "--noconfirm", "--disable-sandbox-filesystem", artifact)
            run("pacman", "-U", "--noconfirm", "--disable-sandbox-filesystem", artifact)
        dest = Path("/usr/lib/uniclipboard")
    else:
        if kind == "AppImage.tar.gz":
            run("tar", "-xf", artifact, "-C", work)
            (artifact,) = work.glob("*.AppImage")
        else:
            shutil.copy2(artifact, work / artifact.name)
            artifact = work / artifact.name
        artifact.chmod(0o755)
        run(artifact, "--appimage-extract", cwd=work, env=env, capture=True)
        return artifact, work / "squashfs-root/usr/lib/uniclipboard/unic"

    if platform.system() == "Darwin":
        bundle = dest / "UniClipboard.app"
        run("codesign", "--verify", "--deep", "--strict", bundle)
        run("xcrun", "stapler", "validate", bundle)
        with (bundle / "Contents/Info.plist").open("rb") as handle:
            executable = plistlib.load(handle)["CFBundleExecutable"]
        return bundle / "Contents/MacOS" / executable, bundle / "Contents/MacOS/unic"

    suffix = ".exe" if platform.system() == "Windows" else ""
    return dest / f"unic-desktop{suffix}", dest / f"unic{suffix}"


def uninstall(kind, executable, work):
    if kind == "setup.exe":
        run(executable.parent / "uninstall.exe", "/S")
    elif kind == "deb":
        run("sudo", "apt-get", "remove", "-y", "uniclipboard")
    elif kind == "rpm":
        run("dnf", "-y", "remove", "uniclipboard")
    elif kind == "archlinux":
        run("pacman", "-R", "--noconfirm", "uniclipboard")
    elif kind in {"AppImage", "AppImage.tar.gz"}:
        executable.unlink()
        shutil.rmtree(work / "squashfs-root")
    else:
        shutil.rmtree(work / "install")
    wait_for(lambda: not executable.exists(), "package removed")


def wait_for(condition, name, seconds=25):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        result = condition()
        if result:
            return result
        time.sleep(0.25)
    raise RuntimeError(f"Timed out waiting for {name}")


def role(program, env, name, command, payload=None):
    args = [program, "--role", name, "--command", command]
    if payload is not None:
        args += ["--payload", json.dumps(payload)]
    return json.loads(run(*args, env=env, capture=True, timeout=8))


def ready(program, env):
    try:
        status = role(program, env, "gui", "status")
        return status if status["ready"] and status["visible"] else None
    except (subprocess.SubprocessError, json.JSONDecodeError):
        return None


def windows_probe():
    name = (
        "windows-arm-window.ps1"
        if platform.machine().lower() in {"arm64", "aarch64"}
        else "windows-window.ps1"
    )
    return TOOLS / name


def native_window(program, destination, navigate=False):
    system = platform.system()
    if system == "Linux":
        window = (
            run(
                "xdotool",
                "search",
                "--onlyvisible",
                "--name",
                "^Unic$",
                capture=True,
                timeout=5,
            )
            .decode()
            .splitlines()[-1]
        )
        run("xdotool", "windowactivate", "--sync", window, timeout=5)
        if navigate:
            run("xdotool", "key", "--clearmodifiers", "ctrl+comma")
            time.sleep(1)
        run("import", "-window", window, destination, timeout=8)
        return
    if system == "Darwin":
        run(
            Path(os.environ["RUNNER_TEMP"]) / "unic-published-window",
            destination,
            "settings" if navigate else "capture",
            timeout=30,
        )
        return
    run(
        "pwsh",
        "-NoProfile",
        "-File",
        windows_probe(),
        program,
        destination,
        "settings" if navigate else "capture",
        timeout=20,
    )


def windows_exit(program):
    if platform.system() != "Windows":
        return
    run(
        "pwsh",
        "-NoProfile",
        "-File",
        windows_probe(),
        program,
        "-",
        "wait-for-exit",
        timeout=30,
    )


def exercise_clipboard(cli, program, env, output):
    sample = f"Unic native clipboard {uuid4().hex[:10]}"
    run(
        "pwsh",
        "-NoProfile",
        "-Command",
        f"$ErrorActionPreference = 'Stop'; Set-Clipboard -Value '{sample}'",
        env=env,
    )

    def captured():
        entries = json.loads(
            run(
                cli,
                "history",
                "list",
                "--origin",
                "local_system",
                "--limit",
                "4",
                "--json",
                env=env,
                capture=True,
                timeout=8,
            )
        )
        for entry in entries:
            data = run(
                cli, "history", "show", entry["id"], env=env, capture=True, timeout=8
            )
            if data == sample.encode("ascii"):
                return {
                    "entry_id": entry["id"],
                    "origin": entry["origin"],
                    "sample": sample,
                }
        return None

    result = wait_for(captured, "exact OS clipboard entry", seconds=20)
    time.sleep(1)
    native_window(program, output / "clipboard.png")
    if (output / "history.png").read_bytes() == (output / "clipboard.png").read_bytes():
        raise RuntimeError("Capturing the clipboard did not update the native window")
    return result


def exercise_window(program, cli, env, output):
    with (output / "desktop.log").open("wb") as log:
        launcher = subprocess.Popen([str(program)], env=env, stdout=log, stderr=log)
        try:
            if launcher.wait(timeout=45) != 0:
                raise RuntimeError("Desktop launcher failed")
            result = {
                "history": wait_for(lambda: ready(program, env), "ready history window")
            }
            native_window(program, output / "history.png")
            if platform.system() == "Windows" and platform.machine().lower() in {
                "arm64",
                "aarch64",
            }:
                result["clipboard"] = exercise_clipboard(cli, program, env, output)
            else:
                native_window(program, output / "settings.png", navigate=True)
                if (output / "history.png").read_bytes() == (
                    output / "settings.png"
                ).read_bytes():
                    raise RuntimeError("History and settings screenshots are identical")
            role(program, env, "gui", "close")
            wait_for(lambda: not ready(program, env), "closed GUI")
            role(program, env, "tray", "open-gui")
            result["reopened"] = wait_for(
                lambda: ready(program, env), "reopened window"
            )
            native_window(program, output / "reopened.png")
            return result
        finally:
            if launcher.poll() is None:
                launcher.terminate()
                launcher.wait(timeout=8)
            for name in ("gui", "tray"):
                try:
                    role(program, env, name, "quit")
                except (subprocess.SubprocessError, json.JSONDecodeError):
                    pass
            windows_exit(program)
            if platform.system() == "Linux":
                def desktop_processes_exited():
                    processes = run("ps", "-eo", "stat=,comm=", capture=True)
                    return not any(
                        name in {"unic-desktop", "unicd", "unic"} and not state.startswith("Z")
                        for state, name in (row.split(None, 1) for row in processes.decode().splitlines())
                    )

                wait_for(desktop_processes_exited, "isolated Linux desktop processes to exit")
            if platform.system() == "Darwin":
                bundle_prefix = str(program.parents[2]) + "/"

                def bundle_processes_exited():
                    commands = run("ps", "-axww", "-o", "comm=", capture=True)
                    return not any(
                        command.strip().startswith(bundle_prefix)
                        for command in commands.decode().splitlines()
                    )

                wait_for(bundle_processes_exited, "installed macOS bundle processes to exit")


def exercise(item, output):
    artifact = ASSETS / item["file"]
    if sha(artifact) != item["sha256"]:
        raise RuntimeError("Artifact changed after download")
    result = {
        "file": artifact.name,
        "sha256": item["sha256"],
        "format": item["format"],
        "package_lifecycle": "not_run",
        "native_gui": "not_run",
    }
    output.mkdir()
    kind = item["format"]
    try:
        with tempfile.TemporaryDirectory(
            prefix="unic-",
            dir="/private/tmp" if platform.system() == "Darwin" else None,
        ) as folder:
            work = Path(folder).resolve()
            profile = work / "profile"
            profile.mkdir()
            env = {
                key: value
                for key, value in os.environ.items()
                if not key.startswith("UNIC_")
                and key
                not in {"UC_PROFILE", "MYGO_AUTOMATION", "GH_TOKEN", "GITHUB_TOKEN"}
            }
            env.update(UNIC_HOME=str(profile), APPIMAGE_EXTRACT_AND_RUN="1")
            (profile / "config.toml").write_text(
                "[telemetry]\nenabled=false\n[sync]\nenabled=false\n"
                "[desktop]\nmode='normal'\nlaunch_at_login=false\nstart_in_background=false\n"
                "quick_panel_shortcut=''\nlanguage='en'\n"
            )
            sentinel = profile / "acceptance-data"
            sentinel.write_text("Unic release acceptance data")
            program, cli = install(artifact, item, work, env)
            result["identity"] = identity(program, env)
            cli_id = json.loads(run(cli, "--version", "--json", env=env, capture=True))
            if (
                cli_id["version"],
                cli_id["build_number"],
                cli_id["source_sha"],
            ) != CLI_IDENTITY:
                raise RuntimeError("Unexpected bundled CLI identity")
            result["cli"] = cli_id
            run(cli, "migrate", "--initialize-empty", "--json", env=env, capture=True)
            try:
                result["window"] = exercise_window(program, cli, env, output)
                result["native_gui"] = "passed"
            finally:
                if result["native_gui"] != "passed":
                    for log_file in (profile / "desktop-runtime").glob("*.log"):
                        shutil.copyfile(log_file, output / ("role-" + log_file.name))
                uninstall(kind, program, work)
                if sentinel.read_text() != "Unic release acceptance data":
                    raise RuntimeError("Removal did not preserve isolated data")
                if kind == "app.tar.gz":
                    result["lifecycle_method"] = "bundle_extract_launch_remove"
                result["package_lifecycle"] = "passed"
    except Exception:
        result["error"] = traceback.format_exc()
        print(result["error"], flush=True)
    return result


def test(target, scope):
    arch = {
        "AMD64": "amd64",
        "x86_64": "amd64",
        "ARM64": "arm64",
        "arm64": "arm64",
        "aarch64": "arm64",
    }
    actual = f"{platform.system().lower()}-{arch[platform.machine()]}"
    if os.environ.get("GITHUB_ACTIONS") != "true" or actual != target:
        raise RuntimeError(
            f"Expected an ephemeral native runner for {target}, got {actual}"
        )
    report = {
        "target": target,
        "scope": scope,
        "manifest_sha256": CATALOGUE,
        "source_sha": SOURCE,
        "os": platform.platform(),
        "artifacts": [],
    }
    for item in artifacts(target, scope):
        kind = item["format"]
        print(f"::group::{target} {kind}", flush=True)
        report["artifacts"].append(exercise(item, EVIDENCE / kind))
        (EVIDENCE / "report.json").write_text(json.dumps(report, indent=2) + "\n")
        print("::endgroup::", flush=True)
    paths = sorted(path for path in EVIDENCE.rglob("*") if path.is_file())
    (EVIDENCE / "SHA256SUMS").write_text(
        "".join(
            f"{sha(path)}  {path.relative_to(EVIDENCE).as_posix()}\n" for path in paths
        )
    )
    if any(
        row["native_gui"] != "passed"
        or row["package_lifecycle"] != "passed"
        or "error" in row
        for row in report["artifacts"]
    ):
        raise SystemExit("Published artifact acceptance is incomplete")


if __name__ == "__main__":
    EVIDENCE.mkdir(exist_ok=True)
    action, target, scope = sys.argv[1:]
    {"download": download, "test": test}[action](target, scope)
