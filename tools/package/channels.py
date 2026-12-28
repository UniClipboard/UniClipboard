#!/usr/bin/env python3
"""Render channel-native definitions from verified immutable Desktop artifacts."""

import argparse
import base64
from datetime import date
import json
from pathlib import Path
import re
import sys
from urllib.parse import quote, urlparse

sys.dont_write_bytecode = True
from desktop import APP_NAME, LINUX_APP_ID, cli, fresh_output, sha  # noqa: E402

CHANNELS = [
    "homebrew-tap",
    "homebrew-cask",
    "scoop",
    "chocolatey",
    "winget",
    "aur",
    "pacman",
    "copr",
    "snap",
    "nix",
    "flatpak",
    "npm",
]


def homebrew_formula(manifest_path):
    manifest = cli.validate_manifest(manifest_path)
    cli_base = (
        "https://github.com/UniClipboard/UniClipboard/releases/download/"
        + quote("cli/v" + manifest["npm_version"], safe="")
        + "/"
    )
    binaries = {}
    for arch in ("arm64", "amd64"):
        package = next(
            p for p in manifest["packages"] if p.get("target") == "darwin-" + arch
        )
        cli.checked_file(
            Path(manifest_path).parent,
            package["file"],
            package["sha256"],
        )
        binaries[arch] = package
    return f'''class Uniclipboard < Formula
  desc "Cross-device clipboard CLI"
  homepage "https://uniclipboard.app/"
  version "{manifest["npm_version"]}"
  if Hardware::CPU.arm?
    url "{cli_base + binaries["arm64"]["file"]}"
    sha256 "{binaries["arm64"]["sha256"]}"
  else
    url "{cli_base + binaries["amd64"]["file"]}"
    sha256 "{binaries["amd64"]["sha256"]}"
  end
  license "GPL-3.0-only"

  depends_on :macos

  def install
    libexec.install "bin"
    bin.install_symlink libexec/"bin/unic"
    bin.install_symlink libexec/"bin/unicd"
    bin.install_symlink libexec/"bin/unic" => "uniclip"
  end

  test do
    system bin/"unic", "--version"
    system bin/"unicd", "--version"
    system bin/"uniclip", "--version"
  end
end
'''


def render(args):
    base = urlparse(args.base_url)
    if (
        base.scheme != "https"
        or not base.hostname
        or base.username
        or base.password
        or base.query
        or base.fragment
        or not re.fullmatch(
            r"https://[A-Za-z0-9.-]+(?::[0-9]+)?/[A-Za-z0-9._~%/-]*", args.base_url
        )
    ):
        raise ValueError("base URL must be a fixed HTTPS artifact directory")
    records = {}
    identity = None
    for path in sorted(Path(args.input).rglob("artifacts.json")):
        m = cli.read_json(path)
        if m.get("schema") != 1 or m.get("product") != "desktop":
            raise ValueError("invalid Desktop artifact record")
        key = (
            m["version"],
            m["build_number"],
            m["source_sha"],
            m["cli"]["manifest_sha256"],
        )
        if identity is not None and identity != key:
            raise ValueError("mixed Desktop or CLI identities")
        identity = key
        if not args.development and (m.get("development") or not m.get("source_clean")):
            raise ValueError("public recipes require clean production inputs")
        for artifact in m["artifacts"]:
            if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._+-]{0,254}", artifact["file"]):
                raise ValueError("unsafe artifact filename")
            slot = (m["target"], artifact["format"])
            if slot in records:
                raise ValueError("duplicate target/format")
            cli.checked_file(path.parent, artifact["file"], artifact["sha256"])
            records[slot] = dict(
                artifact,
                url=args.base_url.rstrip("/") + "/" + quote(artifact["file"], safe=""),
            )
    if identity is None:
        raise ValueError("no Desktop artifacts")
    version, build, source, lock = identity
    if (
        not cli.SEMVER.fullmatch(version)
        or type(build) is not int
        or not 1 <= build <= 999999999
        or not re.fullmatch("[a-f0-9]{40}", source)
    ):
        raise ValueError("invalid build identity")
    channels = CHANNELS if args.channel == "all" else [args.channel]
    # Construct in memory first. Missing inputs never leave a partly rendered set.
    files = {}

    def put(name, content):
        files[name] = (
            content
            if isinstance(content, str)
            else json.dumps(
                content, indent=4 if name == "scoop/uniclipboard.json" else 2
            ) + "\n"
        )

    def asset(target, kind):
        try:
            return records[(target, kind)]
        except KeyError:
            raise ValueError("missing input " + target + "/" + kind) from None

    for channel in channels:
        if channel in ["homebrew-tap", "homebrew-cask"]:
            arm = asset("darwin-arm64", "dmg")
            intel = asset("darwin-amd64", "dmg")
            arm_url = arm["url"]
            intel_url = intel["url"]
            cask_name = APP_NAME
            cask_desc = "Cross-device clipboard synchronization"
            cask_homepage = "https://uniclipboard.app/"
            stanza_gap = "\n"
            header = (
                "# typed: strict\n# frozen_string_literal: true\n\n"
                if channel == "homebrew-cask"
                else ""
            )
            if channel == "homebrew-cask" and not args.development:
                build_text = f"{version}-build.{build}"
                version_expr = "#{version.csv.first}-build.#{version.csv.second}"
                if (
                    any(url.count(build_text) != 2 for url in (arm_url, intel_url))
                    or not arm_url.endswith("-darwin-arm64.dmg")
                    or not intel_url.endswith("-darwin-amd64.dmg")
                ):
                    raise ValueError(
                        "official Cask URLs must match the accepted build identity"
                    )
                cask_url = arm_url.replace(build_text, version_expr).replace(
                    "-darwin-arm64.dmg", "-darwin-#{arch}.dmg"
                )
                if cask_url != intel_url.replace(build_text, version_expr).replace(
                    "-darwin-amd64.dmg", "-darwin-#{arch}.dmg"
                ):
                    raise ValueError("official Cask architecture URLs do not match")
                download_stanzas = f'''  arch arm: "arm64", intel: "amd64"

  version "{version},{build}"
  sha256 arm:   "{arm["sha256"]}",
         intel: "{intel["sha256"]}"

  url "{cask_url}"'''
                cask_name = "UniClipboard"
                cask_desc = "Cross-device clipboard syncing tool"
                cask_homepage = "https://www.uniclipboard.app/"
                header = ""
                stanza_gap = ""
            else:
                download_stanzas = f'''  version "{version},{build}"

  on_arm do
    sha256 "{arm["sha256"]}"

    url "{arm_url}"
  end
  on_intel do
    sha256 "{intel["sha256"]}"

    url "{intel_url}"
  end'''
            if channel == "homebrew-tap" and args.cli_manifest:
                if sha(args.cli_manifest) != lock:
                    raise ValueError(
                        "Tap Formula requires the exact locked CLI manifest"
                    )
                put(
                    "homebrew-tap/Formula/uniclipboard.rb",
                    homebrew_formula(args.cli_manifest),
                )
            put(
                channel + "/uniclipboard.rb",
                header + f'''cask "uniclipboard" do
{download_stanzas}{stanza_gap}
  name "{cask_name}"
  desc "{cask_desc}"
  homepage "{cask_homepage}"

  livecheck do
    url "https://release.uniclipboard.app/v1/desktop/stable.json"
    strategy :json do |json|
      version = json.dig("identity", "version")
      build = json.dig("identity", "buildNumber")
      next if version.blank? || build.blank?

      "#{{version}},#{{build}}"
    end
  end

  depends_on macos: :ventura

  app "UniClipboard.app"

  zap trash: [
    "~/Library/Application Support/app.uniclipboard.desktop",
    "~/Library/Application Support/app.uniclipboard.desktop-upgrade-backups",
    "~/Library/Caches/app.uniclipboard.desktop",
    "~/Library/Logs/app.uniclipboard.desktop",
    "~/Library/Preferences/app.uniclipboard.desktop.plist",
    "~/Library/WebKit/app.uniclipboard.desktop",
    "~/Library/WebKit/app.uniclipboard.desktop.ui",
  ]
end
''',
            )
        elif channel == "scoop":
            architecture = {}
            for arch, label in [("amd64", "64bit"), ("arm64", "arm64")]:
                item = asset("windows-" + arch, "portable.zip")
                architecture[label] = {"url": item["url"], "hash": item["sha256"]}
            put(
                "scoop/uniclipboard.json",
                {
                    "version": f"{version}.{build}",
                    "description": "Cross-device clipboard synchronization",
                    "homepage": "https://uniclipboard.app",
                    "license": "GPL-3.0-only",
                    "notes": [
                        "Portable v2 data stays in the persisted data directory. This package provides the bundled unic and unicd commands.",
                        "v1 history is not imported automatically. Use the Desktop setup wizard on first launch to import it.",
                    ],
                    "architecture": architecture,
                    "bin": ["unic.exe", "unicd.exe"],
                    "shortcuts": [["unic-desktop.exe", APP_NAME]],
                    "persist": "data",
                    "checkver": {
                        "url": "https://release.uniclipboard.app/v1/desktop/stable.json",
                        "jsonpath": "$.platforms['windows-amd64'].url",
                        "regex": (
                            r"/uniclipboard-(?<product>[0-9]+\.[0-9]+\.[0-9]+)"
                            r"-build\.(?<build>[0-9]+)-windows-amd64\.update\.tar\.gz$"
                        ),
                        "replace": "${product}.${build}",
                    },
                    "autoupdate": {
                        "architecture": {
                            name: {
                                "url": (
                                    "https://github.com/UniClipboard/UniClipboard/releases/download/"
                                    "desktop%2Fv$matchProduct-build.$matchBuild/"
                                    f"uniclipboard-$matchProduct-build.$matchBuild-windows-{arch}-portable.zip"
                                )
                            }
                            for arch, name in [("amd64", "64bit"), ("arm64", "arm64")]
                        },
                        "hash": {"url": "$baseurl/SHA256SUMS.txt"},
                    },
                },
            )
        elif channel == "winget":
            installers = []
            for arch, label in [("amd64", "x64"), ("arm64", "arm64")]:
                item = asset("windows-" + arch, "setup.exe")
                installers.append(
                    {
                        "Architecture": label,
                        "InstallerUrl": item["url"],
                        "InstallerSha256": item["sha256"].upper(),
                    }
                )
            common = {
                "PackageIdentifier": "UniClipboard.UniClipboard",
                "PackageVersion": f"{version}.{build}",
                "ManifestVersion": "1.9.0",
            }
            manifests = {
                ".installer.yaml": dict(
                    common,
                    InstallerType="nullsoft",
                    InstallerSwitches={"Custom": "/MANAGED=winget"},
                    Scope="user",
                    ProductCode="UniClipboard",
                    Installers=installers,
                    ManifestType="installer",
                ),
                ".yaml": dict(common, DefaultLocale="en-US", ManifestType="version"),
                ".locale.en-US.yaml": dict(
                    common,
                    PackageLocale="en-US",
                    Publisher=APP_NAME,
                    PackageName=APP_NAME,
                    License="GPL-3.0-only",
                    ShortDescription="Cross-device clipboard synchronization",
                    ManifestType="defaultLocale",
                ),
            }
            for suffix, manifest in manifests.items():
                schema = (
                    "https://aka.ms/winget-manifest."
                    f"{manifest['ManifestType']}.{manifest['ManifestVersion']}.schema.json"
                )
                put(
                    "winget/UniClipboard.UniClipboard" + suffix,
                    f"# yaml-language-server: $schema={schema}\n"
                    + json.dumps(manifest, indent=2)
                    + "\n",
                )
        elif channel == "chocolatey":
            x64 = asset("windows-amd64", "setup.exe")
            arm = asset("windows-arm64", "setup.exe")
            put(
                "chocolatey/uniclipboard.nuspec",
                f"""<?xml version="1.0"?>
<package xmlns="http://schemas.microsoft.com/packaging/2015/06/nuspec.xsd"><metadata><id>uniclipboard</id><version>{version}.{build}</version><title>{APP_NAME}</title><authors>{APP_NAME}</authors><description>Cross-device clipboard synchronization</description><tags>clipboard clipboard-manager sync</tags><projectUrl>https://uniclipboard.app</projectUrl><licenseUrl>https://github.com/UniClipboard/UniClipboard/blob/{source}/LICENSE</licenseUrl><requireLicenseAcceptance>false</requireLicenseAcceptance></metadata><files><file src="tools/**" target="tools"/></files></package>
""",
            )
            put(
                "chocolatey/tools/chocolateyInstall.ps1",
                f"""$ErrorActionPreference = 'Stop'
$url = '{x64["url"]}'
$checksum = '{x64["sha256"]}'
if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64' -or $env:PROCESSOR_ARCHITEW6432 -eq 'ARM64') {{
  $url = '{arm["url"]}'
  $checksum = '{arm["sha256"]}'
}}
Install-ChocolateyPackage -PackageName 'uniclipboard' -FileType 'exe' -SilentArgs '/S /MANAGED=chocolatey' -Url $url -Checksum $checksum -ChecksumType 'sha256' -ValidExitCodes @(0)
""",
            )
            put(
                "chocolatey/tools/chocolateyUninstall.ps1",
                """$ErrorActionPreference = 'Stop'
$exe = Join-Path $env:LOCALAPPDATA 'UniClipboard/uninstall.exe'
if (Test-Path $exe) {
  $process = Start-Process -FilePath $exe -ArgumentList '/S' -Wait -PassThru
  if ($process.ExitCode -ne 0) { throw 'Unic uninstall failed; quit its owned programs and retry.' }
}
""",
            )
        elif channel == "nix":
            entries = []
            for arch, system in [("amd64", "x86_64-linux"), ("arm64", "aarch64-linux")]:
                item = asset("linux-" + arch, "deb")
                sri = (
                    "sha256-" + base64.b64encode(bytes.fromhex(item["sha256"])).decode()
                )
                entries.append(
                    f'  "{system}" = {{ url = "{item["url"]}"; hash = "{sri}"; }};'
                )
            put("nix/sources.nix", "{\n" + "\n".join(entries) + "\n}\n")
            put(
                "nix/package.nix",
                f'''{{ lib, stdenv, fetchurl, dpkg, buildFHSEnv, wrapGAppsHook4, gtk4, gtk4-layer-shell, libxext, glib, cairo, pango, gdk-pixbuf, libxkbcommon, libpulseaudio, alsa-lib }}:
let
  sources = import ./sources.nix;
  runtimeLibs = [ gtk4 gtk4-layer-shell libxext glib cairo pango gdk-pixbuf libxkbcommon libpulseaudio alsa-lib ];
  # The signed Desktop images must retain their original interpreter and bytes.
  desktopRuntime = buildFHSEnv {{
    name = "uniclipboard-runtime";
    targetPkgs = _: runtimeLibs;
    runScript = "env";
  }};
in
stdenv.mkDerivation {{
  pname = "uniclipboard";
  version = "{version}-build.{build}";
  src = fetchurl sources.${{stdenv.hostPlatform.system}};
  nativeBuildInputs = [ dpkg wrapGAppsHook4 ];
  buildInputs = runtimeLibs;
  dontUnpack = true;
  dontPatchELF = true;
  dontWrapGApps = true;
  dontStrip = true;
  installPhase = ''
    mkdir -p $out
    dpkg-deb -x $src unpacked
    cp -r unpacked/usr/. $out/
    rm $out/bin/uniclipboard
    makeWrapper "${{desktopRuntime}}/bin/uniclipboard-runtime" "$out/bin/uniclipboard" \\
      --add-flags "$out/lib/uniclipboard/unic-desktop"
  '';
  postFixup = ''
    wrapGApp $out/bin/uniclipboard --prefix LD_LIBRARY_PATH : "${{lib.makeLibraryPath runtimeLibs}}"
  '';
  meta = {{ description = "Cross-device clipboard synchronization"; homepage = "https://uniclipboard.app"; license = lib.licenses.gpl3Only; platforms = [ "x86_64-linux" "aarch64-linux" ]; mainProgram = "uniclipboard"; }};
}}
''',
            )
        elif channel == "copr":
            amd = asset("linux-amd64", "rpm")
            arm = asset("linux-arm64", "rpm")
            rpm_version = (
                f"{version}~alpha.{build}"
                if getattr(args, "release_channel", None) == "alpha"
                else version
            )
            put(
                "copr/uniclipboard.spec",
                f"""Name: uniclipboard
Version: {rpm_version}
Release: {build}%{{?dist}}
Summary: Cross-device clipboard synchronization
License: GPL-3.0-only
URL: https://uniclipboard.app
Source0: {amd["url"]}
Source1: {arm["url"]}
%ifarch x86_64
%global payload %{{SOURCE0}}
%global payload_sha256 {amd["sha256"]}
%else
%global payload %{{SOURCE1}}
%global payload_sha256 {arm["sha256"]}
%endif
ExclusiveArch: x86_64 aarch64
BuildRequires: rpm-build
BuildRequires: cpio
Requires: gtk4 >= 4.14
Requires: gtk4-layer-shell
Requires: libXext
Requires: pulseaudio-libs
%global __os_install_post %{{nil}}
%global debug_package %{{nil}}
%description
Cross-device clipboard synchronization.
%prep
echo "%{{payload_sha256}}  %{{payload}}" | sha256sum -c -
%build
%install
mkdir -p %{{buildroot}}
cd %{{buildroot}}
rpm2cpio %{{payload}} | cpio -idm
%files
/usr/lib/uniclipboard
/usr/bin/uniclipboard
/usr/share/applications/{LINUX_APP_ID}.desktop
/usr/share/icons/hicolor/48x48/apps/uniclipboard.png
/usr/share/icons/hicolor/512x512/apps/uniclipboard.png
/usr/share/icons/hicolor/scalable/apps/uniclipboard.svg
""",
            )
        elif channel in ["aur", "pacman"]:
            # Stable repository packages are already produced by nFPM. The -git
            # source path has separate provenance and retains its exact CLI lock.
            if channel == "pacman":
                item = asset("linux-amd64", "archlinux")
                put(
                    "pacman/snapshot.json",
                    {
                        "version": version,
                        "build_number": build,
                        "source_sha": source,
                        "package": item,
                        "signing": "required-before-publication",
                    },
                )
            else:
                items = {a: asset("linux-" + a, "deb") for a in ["amd64", "arm64"]}
                put(
                    "aur/uniclipboard-git/PKGBUILD",
                    (
                        Path(__file__).resolve().parents[2]
                        / "packaging/aur/uniclipboard-git/PKGBUILD"
                    ).read_text(),
                )
                put(
                    "aur/uniclipboard-official-bin/PKGBUILD",
                    f"""# Maintainer: {APP_NAME} <release at uniclipboard dot app>
pkgname=uniclipboard-official-bin
pkgver={version}
pkgrel={build}
pkgdesc='Cross-device clipboard synchronization'
arch=('x86_64' 'aarch64')
url='https://uniclipboard.app'
license=('GPL-3.0-only')
depends=('gtk4>=1:4.14' 'gtk4-layer-shell' 'libxext' 'libpulse')
provides=('uniclipboard')
conflicts=('uniclipboard' 'uniclipboard-bin' 'uniclipboard-git')
options=('!strip' '!debug')
_deb_x86_64='{items["amd64"]["file"]}'
_deb_aarch64='{items["arm64"]["file"]}'
source_x86_64=('{items["amd64"]["url"]}')
sha256sums_x86_64=('{items["amd64"]["sha256"]}')
source_aarch64=('{items["arm64"]["url"]}')
sha256sums_aarch64=('{items["arm64"]["sha256"]}')
noextract=("$_deb_x86_64" "$_deb_aarch64")
package() {{
  local deb="$_deb_x86_64"
  [[ $CARCH == aarch64 ]] && deb="$_deb_aarch64"
  cd "$srcdir"
  bsdtar -xf "$deb"
  bsdtar -xf data.tar.* -C "$pkgdir"
}}
""",
                )
        elif channel == "flatpak":
            sources = []
            for arch, label in [("amd64", "x86_64"), ("arm64", "aarch64")]:
                item = asset("linux-" + arch, "deb")
                sources.append(
                    {
                        "type": "file",
                        "url": item["url"],
                        "sha256": item["sha256"],
                        "dest-filename": "uniclipboard.deb",
                        "only-arches": [label],
                    }
                )
            put(
                "flatpak/" + LINUX_APP_ID + ".json",
                {
                    "app-id": LINUX_APP_ID,
                    "runtime": "org.gnome.Platform",
                    "runtime-version": "50",
                    "sdk": "org.gnome.Sdk",
                    "command": "uniclipboard",
                    "rename-icon": "uniclipboard",
                    "finish-args": [
                        "--share=network",
                        "--share=ipc",
                        "--socket=wayland",
                        "--socket=fallback-x11",
                        "--socket=pulseaudio",
                        "--device=dri",
                        "--talk-name=org.kde.StatusNotifierWatcher",
                    ],
                    "modules": [
                        {
                            "name": "uniclipboard",
                            "buildsystem": "simple",
                            "build-commands": [
                                "ar x uniclipboard.deb",
                                "tar xf data.tar.*",
                                "mkdir -p /app/bin /app/lib /app/share",
                                "cp -a usr/lib/uniclipboard /app/lib/",
                                "ln -s /app/lib/uniclipboard/unic-desktop /app/bin/uniclipboard",
                                "cp -a usr/share/. /app/share/",
                                "install -Dm644 "
                                + LINUX_APP_ID
                                + ".metainfo.xml /app/share/metainfo/"
                                + LINUX_APP_ID
                                + ".metainfo.xml",
                            ],
                            "sources": sources
                            + [{"type": "file", "path": LINUX_APP_ID + ".metainfo.xml"}],
                        }
                    ],
                },
            )
            template_path = (
                Path(__file__).resolve().parents[2]
                / "packaging/linux"
                / (LINUX_APP_ID + ".metainfo.xml")
            )
            release_date = getattr(args, "release_date", None) or date.today().isoformat()
            release_tag = f"desktop/v{version}-build.{build}"
            release_block = (
                "  <releases>\n"
                f'    <release version="{version}" date="{release_date}">\n'
                f'      <url type="details">https://github.com/UniClipboard/UniClipboard/releases/tag/{release_tag}</url>\n'
                "      <description>\n"
                f"        <p>{APP_NAME} {version} (build {build}) desktop release.</p>\n"
                "      </description>\n"
                "    </release>\n"
                "  </releases>"
            )
            metainfo = re.sub(
                r"  <releases>.*?</releases>",
                release_block,
                template_path.read_text(encoding="utf-8"),
                count=1,
                flags=re.DOTALL,
            )
            if f'version="{version}"' not in metainfo:
                raise ValueError("Flatpak metainfo template missing <releases> block")
            put("flatpak/" + LINUX_APP_ID + ".metainfo.xml", metainfo)
        elif channel == "snap":
            # JSON-form YAML is accepted by YAML parsers. Render per-architecture
            # definitions to keep each download and digest explicit.
            for arch in ["amd64", "arm64"]:
                item = asset("linux-" + arch, "deb")
                put(
                    "snap/" + arch + "/snapcraft.yaml",
                    {
                        "name": "uniclipboard",
                        "base": "core24",
                        "version": f"{version}-build.{build}",
                        "summary": "Cross-device clipboard synchronization",
                        "description": "Synchronize clipboard history between paired devices.",
                        "grade": "stable"
                        if getattr(args, "stable", False)
                        else "devel",
                        "confinement": "strict",
                        "platforms": {arch: None},
                        "apps": {
                            "uniclipboard": {
                                "command": "usr/lib/uniclipboard/unic-desktop",
                                "common-id": LINUX_APP_ID,
                                "desktop": f"usr/share/applications/{LINUX_APP_ID}.desktop",
                                "environment": {"UNIC_HOME": "$SNAP_USER_COMMON/unic"},
                                "extensions": ["gnome"],
                                "plugs": [
                                    "network",
                                    "network-bind",
                                    "desktop",
                                    "desktop-legacy",
                                    "unity7",
                                    "wayland",
                                    "x11",
                                    "opengl",
                                    "audio-playback",
                                ],
                            }
                        },
                        "parts": {
                            "uniclipboard": {
                                "plugin": "dump",
                                "source": item["url"],
                                "source-checksum": "sha256/" + item["sha256"],
                                "source-type": "deb",
                                # The Snap starts unic-desktop directly inside its mount.
                                "prime": ["-usr/bin/uniclipboard"],
                                "override-prime": (
                                    "craftctl default\n"
                                    "sed -i 's|^Icon=.*|Icon=${SNAP}/usr/share/icons/"
                                    "hicolor/512x512/apps/uniclipboard.png|' "
                                    f'"$CRAFT_PRIME/usr/share/applications/{LINUX_APP_ID}.desktop"'
                                ),
                                # The GNOME content snap supplies GTK 4 and its graphics stack.
                                "stage-packages": ["libpulse0"],
                            }
                        },
                    },
                )
        elif channel == "npm":
            put(
                "npm/locked-cli.json",
                {
                    "manifest_sha256": lock,
                    "authority": "existing CLI release workflow",
                    "desktop_is_not_npm_package": True,
                },
            )
    output = fresh_output(args.output)
    output.mkdir()
    for name, value in files.items():
        path = output / name
        path.parent.mkdir(parents=True, exist_ok=True)
        # RPM executes the spec's shell fragments verbatim, including any CR.
        path.write_text(value, newline="\n" if path.suffix == ".spec" else None)
    cli.save(
        output / "channels.json",
        {
            "schema": 1,
            "product": "desktop",
            "version": version,
            "build_number": build,
            "source_sha": source,
            "cli_manifest_sha256": lock,
            "development": args.development,
            "channels": {
                name: {
                    "definition": "rendered",
                    "install": "pending",
                    "native": "pending",
                    "submission": "pending",
                    "approval": "pending",
                    "availability": "pending",
                }
                for name in channels
            },
            "files": {name: sha(output / name) for name in files},
        },
    )
    print(output / "channels.json")


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--input", required=True)
    p.add_argument("--base-url", required=True)
    p.add_argument("--output", required=True)
    p.add_argument("--channel", choices=["all"] + CHANNELS, default="all")
    p.add_argument("--development", action="store_true")
    p.add_argument("--cli-manifest")
    render(p.parse_args())


if __name__ == "__main__":
    main()
