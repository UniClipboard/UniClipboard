#!/usr/bin/env python3
"""Real renderer processes with disposable artifact fixtures; no native acceptance."""

import argparse
import base64
import hashlib
import json
import re
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]
p = argparse.ArgumentParser(description=__doc__)
p.add_argument("--output", default=str(ROOT / ".cache/channel-e2e"))
a = p.parse_args()
out = Path(a.output).resolve()
out.mkdir(parents=True, exist_ok=True)
report = {
    "status": "running",
    "scope": "renderer process orchestration with synthetic package bytes",
    "not_run": [
        "native package validity",
        "package-manager installation",
        "public destinations",
    ],
    "checks": [],
    "commands": [],
}


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def run(args, ok=True):
    r = subprocess.run([str(x) for x in args], text=True, cwd=ROOT, capture_output=True)
    report["commands"].append(
        {
            "argv": [str(x) for x in args],
            "exit_code": r.returncode,
            "output": (r.stdout + r.stderr)[-3000:],
        }
    )
    if (r.returncode == 0) != ok:
        raise RuntimeError(r.stderr + r.stdout)


try:
    with tempfile.TemporaryDirectory(prefix="unic-channel-e2e-") as temporary:
        temp = Path(temporary)
        inputs = temp / "inputs"
        inputs.mkdir()
        npm = temp / "npm"
        npm.mkdir()
        packages = []
        targets = []
        for arch in ["amd64", "arm64"]:
            target = "darwin-" + arch
            targets.append(target)
            file = npm / ("cli-" + target + ".tgz")
            file.write_bytes(("fixture " + target).encode())
            packages.append(
                {
                    "name": "@uniclipboard/cli-darwin-"
                    + ("x64" if arch == "amd64" else "arm64"),
                    "target": target,
                    "version": "2.0.0-build.1",
                    "file": file.name,
                    "sha256": sha(file),
                    "integrity": "sha512-"
                    + base64.b64encode(
                        hashlib.sha512(file.read_bytes()).digest()
                    ).decode(),
                }
            )
        packages.append({"name": "@uniclipboard/cli", "version": "2.0.0-build.1"})
        manifest = npm / "release-manifest.json"
        manifest.write_text(
            json.dumps(
                {
                    "schema": 1,
                    "product": "cli",
                    "version": "2.0.0",
                    "build_number": 1,
                    "npm_version": "2.0.0-build.1",
                    "targets": targets,
                    "packages": packages,
                }
            )
        )
        lock = sha(manifest)
        formats = {
            "darwin": ["dmg"],
            "windows": ["setup.exe", "portable.zip"],
            "linux": ["deb", "rpm", "archlinux"],
        }
        for os_name, kinds in formats.items():
            for arch in ["amd64", "arm64"]:
                directory = inputs / (os_name + "-" + arch)
                directory.mkdir()
                artifacts = []
                for kind in kinds:
                    file = directory / ("fixture-" + os_name + "-" + arch + "." + kind)
                    file.write_bytes(("fixture artifact " + file.name).encode())
                    artifacts.append(
                        {"format": kind, "file": file.name, "sha256": sha(file)}
                    )
                (directory / "artifacts.json").write_text(
                    json.dumps(
                        {
                            "schema": 1,
                            "product": "desktop",
                            "version": "2.0.0",
                            "build_number": 1,
                            "source_sha": "a" * 40,
                            "target": os_name + "-" + arch,
                            "source_clean": False,
                            "development": True,
                            "cli": {"manifest_sha256": lock},
                            "artifacts": artifacts,
                        }
                    )
                )
        base_url = "https://example.org/desktop/2.0.0/build-1"
        command = [
            sys.executable,
            ROOT / "tools/package/channels.py",
            "--input",
            inputs,
            "--base-url",
            base_url,
            "--cli-manifest",
            manifest,
        ]
        output = temp / "rendered"
        run(command + ["--output", output, "--development"])
        rendered = json.loads((output / "channels.json").read_text())
        assert len(rendered["channels"]) == 12
        assert all(
            x["availability"] == "pending" for x in rendered["channels"].values()
        )
        assert all(
            sha(output / name) == value for name, value in rendered["files"].items()
        )
        spec = (output / "copr/uniclipboard.spec").read_bytes()
        assert b"sha256sum -c -\n" in spec and b"\r" not in spec
        report["checks"] += [
            "all twelve channel definitions rendered",
            "COPR spec contains LF-only shell commands",
            "all publication states remain pending",
            "all definition hashes verified",
        ]
        production_inputs = temp / "production-inputs"
        shutil.copytree(inputs, production_inputs)
        for record_path in production_inputs.rglob("artifacts.json"):
            record = json.loads(record_path.read_text())
            record["development"] = False
            record["source_clean"] = True
            if record["target"].startswith("darwin-"):
                arch = record["target"].removeprefix("darwin-")
                artifact = record["artifacts"][0]
                old_file = record_path.parent / artifact["file"]
                new_file = (
                    record_path.parent
                    / f"uniclipboard-2.0.0-build.1-darwin-{arch}.dmg"
                )
                old_file.rename(new_file)
                artifact["file"] = new_file.name
            record_path.write_text(json.dumps(record))
        production_output = temp / "production-cask"
        run(
            [
                sys.executable,
                ROOT / "tools/package/channels.py",
                "--input",
                production_inputs,
                "--base-url",
                "https://github.com/UniClipboard/UniClipboard/releases/download/desktop%2Fv2.0.0-build.1",
                "--output",
                production_output,
                "--channel",
                "homebrew-cask",
            ]
        )
        production_cask = (
            production_output / "homebrew-cask/uniclipboard.rb"
        ).read_text()
        assert 'arch arm: "arm64", intel: "amd64"' in production_cask
        assert '#{version.csv.first}-build.#{version.csv.second}' in production_cask
        assert 'name "UniClipboard"' in production_cask
        assert 'dmg"\n  name "UniClipboard"' in production_cask
        assert 'homepage "https://www.uniclipboard.app/"' in production_cask
        assert "# typed: strict" not in production_cask
        for arch in ("arm64", "amd64"):
            record = json.loads(
                (production_inputs / f"darwin-{arch}/artifacts.json").read_text()
            )
            assert record["artifacts"][0]["sha256"] in production_cask
        report["checks"].append("official Cask production renderer preserves upstream shape")
        problems = []
        cask = output / "homebrew-cask/uniclipboard.rb"
        definition = cask.read_text()
        if "verified:" in definition or "depends_on macos: :ventura" not in definition:
            problems.append("Homebrew Cask reintroduced rejected URL or macOS syntax")
        for arch in ("amd64", "arm64"):
            dmg = inputs / f"darwin-{arch}/fixture-darwin-{arch}.dmg"
            if f'{base_url}/{dmg.name}"' not in definition or sha(dmg) not in definition:
                problems.append(f"Homebrew Cask lost the exact {arch} URL or SHA256")
        tap_cask = (output / "homebrew-tap/uniclipboard.rb").read_text()
        for rendered_cask in (production_cask, tap_cask):
            livecheck = rendered_cask.partition("  livecheck do\n")[2]
            livecheck = livecheck.partition("\n  end")[0]
            assert (
                'url "https://release.uniclipboard.app/v1/desktop/stable.json"'
                in livecheck
            )
            assert "strategy :json do |json|" in livecheck
            assert 'json.dig("identity", "version")' in livecheck
            assert 'json.dig("identity", "buildNumber")' in livecheck
            assert '"#{version},#{build}"' in livecheck
        report["checks"].append("both Casks read the Desktop Stable feed identity")
        scoop_text = (output / "scoop/uniclipboard.json").read_text()
        scoop = json.loads(scoop_text)
        scoop_problems = []
        if scoop_text != json.dumps(scoop, indent=4) + "\n":
            scoop_problems.append("Scoop manifest must use 4-space indentation")
        if scoop.get("bin") != ["unic.exe", "unicd.exe"]:
            scoop_problems.append("Scoop must retain the bundled CLI commands")
        assert not scoop_problems, "; ".join(scoop_problems)
        checkver = scoop["checkver"]
        assert checkver["url"] == "https://release.uniclipboard.app/v1/desktop/stable.json"
        assert checkver["jsonpath"] == "$.platforms['windows-amd64'].url"
        # Scoop uses .NET named captures; map only that syntax for this fixture.
        selector = re.compile(checkver["regex"].replace("(?<", "(?P<"))
        discovery = "https://release.uniclipboard.app/artifacts/"
        stable_url = discovery + (
            "desktop/2.3.0/build.10/uniclipboard-2.3.0-build.10-windows-amd64.update.tar.gz"
        )
        stable = selector.search(stable_url)
        assert stable is not None
        version = (
            checkver["replace"]
            .replace("${product}", stable["product"])
            .replace("${build}", stable["build"])
        )
        assert version == "2.3.0.10"
        for other in (
            "android/v3.4.0-build.229",
            "ios/v3.3.0-build.233",
            "desktop/v9.0.0-build.99",
            stable_url.replace("-build.10-", "-build.10-alpha-"),
            stable_url.replace("windows-amd64", "windows-arm64"),
            stable_url.replace(".update.tar.gz", "-portable.zip"),
        ):
            assert not selector.search(other)
        for arch, label in (("amd64", "64bit"), ("arm64", "arm64")):
            portable = inputs / f"windows-{arch}/fixture-windows-{arch}.portable.zip"
            assert scoop["architecture"][label] == {
                "url": f"{base_url}/{portable.name}",
                "hash": sha(portable),
            }
            resolved = (
                scoop["autoupdate"]["architecture"][label]["url"]
                .replace("$matchProduct", stable["product"])
                .replace("$matchBuild", stable["build"])
            )
            assert resolved == (
                "https://github.com/UniClipboard/UniClipboard/releases/download/"
                f"desktop%2Fv2.3.0-build.10/uniclipboard-2.3.0-build.10-windows-{arch}-portable.zip"
            )
        assert scoop["autoupdate"]["hash"]["url"] == "$baseurl/SHA256SUMS.txt"
        assert any(
            "Desktop setup wizard" in note and "v1 history" in note
            for note in scoop["notes"]
        )
        report["checks"].append(
            "Scoop uses four-space JSON, bundled CLI shims, the Desktop Stable feed, portable URLs, hashes and v1 import note"
        )
        for suffix, kind in (
            (".installer.yaml", "installer"),
            (".yaml", "version"),
            (".locale.en-US.yaml", "defaultLocale"),
        ):
            raw = (output / "winget" / f"UniClipboard.UniClipboard{suffix}").read_text()
            header, _, body = raw.partition("\n")
            document = json.loads(body if header.startswith("#") else raw)
            expected = (
                "# yaml-language-server: $schema=https://aka.ms/winget-manifest."
                f"{kind}.{document['ManifestVersion']}.schema.json"
            )
            if header != expected or document["ManifestType"] != kind:
                problems.append(f"WinGet {kind} schema header missing or mismatched")
            if kind == "installer":
                expected_installers = []
                for arch, name in (("amd64", "x64"), ("arm64", "arm64")):
                    setup = inputs / f"windows-{arch}/fixture-windows-{arch}.setup.exe"
                    expected_installers.append(
                        {
                            "Architecture": name,
                            "InstallerUrl": f"{base_url}/{setup.name}",
                            "InstallerSha256": sha(setup).upper(),
                        }
                    )
                if document["Installers"] != expected_installers:
                    problems.append("WinGet installer URLs or hashes changed")
        nix_recipe = (output / "nix" / "package.nix").read_text()
        libs = re.search(r"runtimeLibs\s*=\s*\[([^\]]+)\]", nix_recipe)
        if not (
            libs
            and {"gtk4", "gtk4-layer-shell", "pango"} <= set(libs[1].split())
            and "buildInputs = runtimeLibs;" in nix_recipe
            and "lib.makeLibraryPath runtimeLibs" in nix_recipe
        ):
            problems.append("Nix wrapper must include GTK4, GTK4 layer-shell and Pango in its library path")
        for arch in ("amd64", "arm64"):
            recipe = json.loads((output / "snap" / arch / "snapcraft.yaml").read_text())
            part = recipe["parts"]["uniclipboard"]
            if "-usr/bin/uniclipboard" not in part.get("prime", []):
                problems.append(f"Snap {arch} retains the external DEB launcher link")
            command_path = recipe["apps"]["uniclipboard"]["command"]
            if command_path != "usr/lib/uniclipboard/unic-desktop":
                problems.append(f"Snap {arch} desktop command changed")
        metainfo_xml = (output / "flatpak" / "app.uniclipboard.Unic.metainfo.xml").read_text(
            encoding="utf-8"
        )
        for required_snippet in (
            "<id>app.uniclipboard.Unic</id>",
            '<launchable type="desktop-id">app.uniclipboard.Unic.desktop</launchable>',
            "<id>app.uniclipboard.desktop</id>",
            '<developer id="app.uniclipboard">',
            '<content_rating type="oars-1.1" />',
            "<screenshots>",
            "<branding>",
            '<url type="bugtracker">',
            'version="2.0.0"',
            "releases/tag/desktop/v2.0.0-build.1",
        ):
            if required_snippet not in metainfo_xml:
                problems.append(f"Flatpak metainfo missing required element: {required_snippet}")
        if problems:
            raise ValueError("; ".join(problems))
        report["checks"] += [
            "WinGet schema headers match the three manifest types and versions",
            "WinGet preserves the exact installer URLs and hashes",
            "the generated Nix package includes GTK4, GTK4 layer-shell and Pango in the launcher library path",
            "both Snap recipes exclude the DEB launcher link and retain the packaged command",
            "Flatpak metainfo renders from the canonical AppStream template with release details",
        ]
        run(command + ["--output", temp / "production"], ok=False)
        report["checks"].append(
            "development fixtures rejected for production rendering"
        )
        path = inputs / "linux-amd64/artifacts.json"
        item = json.loads(path.read_text())
        item["version"] = "2.0.1"
        path.write_text(json.dumps(item))
        run(command + ["--output", temp / "mixed", "--development"], ok=False)
        report["checks"].append("mixed product versions rejected")
        item["version"] = "2.0.0"
        path.write_text(json.dumps(item))
        artifact = inputs / "linux-amd64" / item["artifacts"][0]["file"]
        artifact.write_bytes(b"corrupt")
        run(command + ["--output", temp / "corrupt", "--development"], ok=False)
        report["checks"].append("changed artifact bytes rejected")
    report["status"] = "passed"
except BaseException as error:
    report["status"] = "failed"
    report["error"] = str(error)
    raise
finally:
    (out / "report.json").write_text(json.dumps(report, indent=2) + "\n")
    (out / "SHA256SUMS").write_text(sha(out / "report.json") + "  report.json\n")
    print(out / "report.json")
