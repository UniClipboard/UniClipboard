#!/usr/bin/env python3
"""Exercise portable profile selection and the real default opener in an AppImage."""

import argparse
import http.server
import json
import os
from pathlib import Path
import shutil
import socketserver
import subprocess
import tempfile
import threading
import time


URL = "https://appimage-portable.invalid/"


class CueHandler(http.server.BaseHTTPRequestHandler):
    def address_string(self):
        return "fixture"

    def reply(self, value):
        body = json.dumps(value).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path != "/v1/service":
            return self.send_error(404)
        self.reply({"directory": str(self.server.profile), "mode": "desktop"})

    def do_POST(self):
        if self.path != "/v1/cue/trigger":
            return self.send_error(404)
        self.rfile.read(int(self.headers["Content-Length"]))
        self.reply({
            "triggered": True,
            "result": {"host_open": self.server.host_open},
        })


def check(image, profile, env, name, *, target="uri", value=URL):
    receipt = image.parent / "opened"
    receipt.unlink(missing_ok=True)
    env = dict(env, OPEN_RECEIPT=str(receipt))
    with socketserver.UnixStreamServer(str(profile / "unic.sock"), CueHandler) as server:
        server.profile = profile
        server.host_open = {"target": target, "value": value}
        thread = threading.Thread(target=server.serve_forever)
        thread.start()
        try:
            subprocess.run([str(image), "--cue-trigger"], env=env, check=True, timeout=20)
        finally:
            server.shutdown()
            thread.join()
    (profile / "unic.sock").unlink()
    expected = [value, env["HOME"], env["XDG_CONFIG_HOME"]]
    for _ in range(40):
        if receipt.exists() and receipt.read_text().splitlines() == expected:
            print(f"PASS {name}")
            return
        time.sleep(0.1)
    raise AssertionError(f"{name}: expected the host's default application association")


def run(image):
    with tempfile.TemporaryDirectory(prefix="unic-portable-") as temporary:
        root = Path(temporary)
        host = root / "home"
        config = root / "session-config"
        applications = root / "session-data" / "applications"
        for directory in (host, config, applications):
            directory.mkdir(parents=True)

        opener = root / "browser"
        opener.write_text(
            '#!/bin/sh\nprintf "%s\\n" "$1" "$HOME" "$XDG_CONFIG_HOME" > "$OPEN_RECEIPT"\n'
        )
        opener.chmod(0o755)
        (applications / "unic-portable-test.desktop").write_text(
            "[Desktop Entry]\nType=Application\nName=Portable Test Browser\n"
            f'Exec="{opener}" %u\nMimeType=x-scheme-handler/https;text/plain;\n'
        )
        (config / "mimeapps.list").write_text(
            "[Default Applications]\nx-scheme-handler/https=unic-portable-test.desktop\n"
            "text/plain=unic-portable-test.desktop\n"
        )
        env = dict(
            os.environ,
            HOME=str(host),
            XDG_CONFIG_HOME=str(config),
            XDG_DATA_HOME=str(applications.parent),
            XDG_CURRENT_DESKTOP="GNOME",
        )
        for name in ("UNIC_HOME", "UNIC_PROFILE", "UNIC_SOCK", "BROWSER",
                     "APPIMAGE_EXTRACT_AND_RUN", "APPIMAGE_EXTRACT_AND_RUN_NO_CLEANUP"):
            env.pop(name, None)
        fixture_image = root / "Example App.AppImage"
        shutil.copy2(image, fixture_image)
        fixture_image.chmod(0o755)
        default = config / "unic"
        default.mkdir()
        check(fixture_image, default, env, "ordinary AppImage uses the default profile")

        portable = Path(f"{fixture_image}.unic")
        legacy = Path(f"{fixture_image}.home") / ".config" / "unic"
        legacy.mkdir(parents=True)
        (legacy / "config.toml").write_text("[desktop]\nmode = 'lightweight'\n")
        shutil.copytree(legacy, portable)
        legacy_home = legacy.parent.parent
        backup = legacy_home.with_suffix(".home-backup")
        legacy_home.rename(backup)
        check(fixture_image, portable, env, "copied portable profile uses the host browser")
        previous_config = backup / ".config" / "unic" / "config.toml"
        assert (portable / "config.toml").read_bytes() == previous_config.read_bytes()

        text_file = root / "sample.txt"
        text_file.write_text("portable file association fixture\n")
        check(fixture_image, portable, env, "portable profile uses the host file association",
              target="file", value=str(text_file))

        named = config / "unic-test"
        named.mkdir()
        check(fixture_image, named, dict(env, UNIC_PROFILE="test"), "named profile overrides portable")
        explicit = root / "explicit"
        explicit.mkdir()
        check(fixture_image, explicit, dict(env, UNIC_HOME=str(explicit)), "explicit home overrides portable")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("appimage", type=Path)
    run(parser.parse_args().appimage.resolve(strict=True))
