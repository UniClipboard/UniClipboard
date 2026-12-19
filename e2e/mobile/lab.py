"""Bind explicit mobile targets and prepare isolated local desktop peers."""

from dataclasses import dataclass
import json
import os
from pathlib import Path
import subprocess
import time

from .driver import REPO, sha256_bytes, sha256_file, sha256_tree, verify_artifact


@dataclass(frozen=True)
class MobileTarget:
    platform: str
    device: str
    app: Path
    digest: str

    @classmethod
    def bind(cls, platform, device, path):
        app = Path(path).resolve(strict=True)
        verify_artifact(platform, app)
        return cls(platform, device, app, sha256_tree(app))

    def verify_build(self):
        verify_artifact(self.platform, self.app)
        if sha256_tree(self.app) != self.digest:
            raise RuntimeError(f"{self.platform}: mobile build changed after preflight")

    def roles(self, *, safari, paint):
        if safari:
            return {"sender": "windows", "receiver": self.platform, "consumer": "safari"}
        return {"sender": self.platform, "receiver": "windows", "consumer": "paint" if paint else "desktop"}


def source_identity():
    commit = checked("git", "rev-parse", "HEAD")
    patch = subprocess.check_output(["git", "diff", "--binary", "--no-ext-diff", commit], cwd=REPO)
    return {"commit": commit, "tracked_diff_sha256_at_test": sha256_bytes(patch),
            "driver_sha256": sha256_file(Path(__file__).with_name("driver.py"))}


def checked(*args, env=None, input=None, timeout=60):
    return subprocess.run(
        args,
        cwd=REPO,
        env=env,
        input=input,
        capture_output=True,
        text=True,
        timeout=timeout,
        check=True,
    ).stdout.strip()


def until(description, predicate, timeout=90, interval=0.6):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if value := predicate():
            return value
        time.sleep(interval)
    raise RuntimeError(f"Timed out waiting for {description}")


def start(cleanup, output, program, args=(), env=None):
    stream = cleanup.enter_context((output / (program.name + ".log")).open("a"))
    process = subprocess.Popen(
        [program, *args], cwd=REPO, env=env, stdout=stream, stderr=stream
    )

    def stop():
        if process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=8)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait(timeout=5)
                raise RuntimeError(f"{program.name} required forced shutdown") from None

    cleanup.callback(stop)
    return process


def start_derp(cleanup, options, *, interval):
    ready = options.output / "derp-ready.json"
    start(cleanup, options.output, options.derp_bin, ("--ready", str(ready)))
    until("local DERP", ready.exists, timeout=10, interval=interval)
    return json.loads(ready.read_text())


def desktop_env(home, derp):
    env = os.environ | {
        "UNIC_HOME": str(home),
        "UNIC_SOCK": str(home / "unic.sock"),
        "UNIC_TAILCAT_DERP_MAP_URL": derp["map_url"],
        "TMPDIR": "/private/tmp",
    }
    for key in ("UNIC_PROFILE", "UNIC_MOCK_CLIPBOARD_DIR", "UNIC_E2E_NAMED_PASTEBOARD"):
        env.pop(key, None)
    return env
