#!/usr/bin/env python3
"""Build-set validation, npm packaging and immutable CLI publication."""

import argparse
import base64
from concurrent.futures import ThreadPoolExecutor, as_completed
from contextlib import contextmanager, nullcontext
import hashlib
import itertools
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
import tomllib
from urllib.error import HTTPError, URLError
from urllib.parse import quote, urlparse
from urllib.request import Request, urlopen
import zipfile

ROOT = Path(
    os.environ.get("UNIC_RELEASE_SOURCE_ROOT", Path(__file__).resolve().parents[2])
).resolve()
SEMVER = re.compile(r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\Z")
NPM_BUILD = re.compile(r"(\d+)\.(\d+)\.(\d+)-build\.([1-9][0-9]*)\Z")
LEGACY_V1 = re.compile(
    r"1\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-(?:alpha|beta|rc)\.(0|[1-9][0-9]*)\Z"
)
SHA256 = re.compile(r"[a-f0-9]{64}\Z")
MAX_FILE = 512 * 1024 * 1024
NODE_OS = {"darwin": "darwin", "linux": "linux", "windows": "win32"}
NODE_ARCH = {"amd64": "x64", "arm64": "arm64"}
LOG_LOCK = threading.Lock()


def log(message):
    with LOG_LOCK:
        print(message, file=sys.stderr, flush=True)


def digest(path, algorithm="sha256"):
    h = hashlib.new(algorithm)
    with open(path, "rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def read_json(path):
    return json.loads(Path(path).read_text())


def save(path, value):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, indent=2, sort_keys=True) + "\n")


def run(args, **kwargs):
    if os.name == "nt" and str(args[0]) == "npm":
        executable = shutil.which("npm")
        if not executable:
            raise ValueError("npm is not installed")
        entry = Path(executable).parent / "node_modules/npm/bin/npm-cli.js"
        if not entry.is_file():
            raise ValueError("npm JavaScript entrypoint is missing")
        args = ["node", str(entry), *args[1:]]
    result = subprocess.run(
        args, cwd=ROOT, check=True, text=True, stdout=subprocess.PIPE, **kwargs
    )
    return result.stdout.strip()


def metadata(path, product="cli"):
    path = Path(path)
    data = tomllib.loads(path.read_text())
    record = data["products"][product]
    if data["schema"] != 1 or not SEMVER.fullmatch(record["version"]):
        raise ValueError("invalid product version")
    number = record["build_number"]
    if type(number) is not int or not 1 <= number <= 999999999:
        raise ValueError("invalid product build number")
    if len(record["targets"]) != len(set(record["targets"])):
        raise ValueError("duplicate target")
    return record


def identity(record):
    return f"{record['version']}-build.{record['build_number']}"


def package_name(target):
    operating_system, arch = target.split("-")
    return f"@uniclipboard/cli-{NODE_OS[operating_system]}-{NODE_ARCH[arch]}"


def checked_file(directory, name, expected):
    if Path(name).name != name or not SHA256.fullmatch(expected):
        raise ValueError("invalid asset name or SHA-256")
    path = Path(directory) / name
    if path.is_symlink() or not path.is_file() or digest(path) != expected:
        raise ValueError(f"asset digest mismatch: {name}")
    return path


def pack(directory, output):
    packed = json.loads(
        run(
            [
                "npm",
                "pack",
                str(directory),
                "--ignore-scripts",
                "--json",
                "--pack-destination",
                str(output),
            ]
        )
    )[0]
    archive = Path(output) / packed["filename"]
    integrity = (
        "sha512-"
        + base64.b64encode(hashlib.sha512(archive.read_bytes()).digest()).decode()
    )
    if integrity != packed["integrity"]:
        raise ValueError("npm pack integrity mismatch")
    return {
        "name": packed["name"],
        "version": packed["version"],
        "file": archive.name,
        "integrity": integrity,
        "sha256": digest(archive),
    }


def assemble(args):
    record = metadata(args.metadata)
    version = identity(record)
    output = Path(args.output).resolve()
    output.mkdir(parents=True, exist_ok=True)
    inputs = Path(args.input)
    candidates = [read_json(p) for p in sorted(inputs.rglob("manifest-*.json"))]
    selected = {}
    for item in candidates:
        target = item["os"] + "-" + item["arch"]
        if target in selected:
            raise ValueError("duplicate target candidate: " + target)
        if (
            item.get("product"),
            item.get("product_version"),
            item.get("build_number"),
        ) != ("cli", record["version"], record["build_number"]):
            raise ValueError("candidate product/build identity mismatch")
        if item.get("metadata_sha256") != digest(args.metadata) or not item.get(
            "source_unchanged"
        ):
            raise ValueError("candidate source or metadata mismatch")
        if not all(
            item.get("acceptance", {}).get(key) is True
            for key in ("version_smoke", "alias_smoke", "native")
        ):
            raise ValueError("candidate lacks native version smoke receipt")
        selected[target] = item
    if set(selected) != set(record["targets"]) or not selected:
        raise ValueError("candidate target set is incomplete or unexpected")
    heads = {item["source_head"] for item in selected.values()}
    if len(heads) != 1:
        raise ValueError("candidate source SHAs disagree")
    packages = []
    with tempfile.TemporaryDirectory(prefix="unic-npm-") as work:
        work = Path(work)
        for target, item in sorted(selected.items()):
            operating_system, arch = target.split("-")
            suffix = ".exe" if operating_system == "windows" else ""
            archives = item["archives_sha256"]
            if len(archives) != 1:
                raise ValueError("CLI target must contain exactly one archive")
            archive_name, sha = next(iter(archives.items()))
            matches = [p for p in inputs.rglob(archive_name) if p.is_file()]
            if len(matches) != 1:
                raise ValueError("missing or ambiguous target archive")
            archive = checked_file(matches[0].parent, archive_name, sha)
            directory = work / target
            (directory / "bin").mkdir(parents=True)
            binaries = {}
            if operating_system == "windows":
                container = zipfile.ZipFile(archive)
                entries = {
                    name: container.getinfo(name) for name in container.namelist()
                }
                reader = container.open

                def size(entry):
                    return entry.file_size

                def regular(entry):
                    return (
                        not entry.is_dir()
                        and (entry.external_attr >> 16) & 0o170000 != 0o120000
                    )
            else:
                container = tarfile.open(archive)
                entries = {entry.name: entry for entry in container.getmembers()}

                def reader(name):
                    return container.extractfile(entries[name])

                def size(entry):
                    return entry.size

                def regular(entry):
                    return entry.isfile()

            with container:
                for name in [
                    "unic" + suffix,
                    "unicd" + suffix,
                ]:
                    entry = entries.get(name)
                    if (
                        entry is None
                        or not regular(entry)
                        or not 0 < size(entry) <= MAX_FILE
                    ):
                        raise ValueError("invalid binary archive member: " + name)
                    path = directory / "bin" / name
                    with reader(name) as source, path.open("wb") as destination:
                        remaining = size(entry)
                        while remaining:
                            block = source.read(min(remaining, 1024 * 1024))
                            if not block:
                                raise ValueError("truncated binary")
                            destination.write(block)
                            remaining -= len(block)
                    path.chmod(0o755)
                    if digest(path) != item["binaries_sha256"][name]:
                        raise ValueError("binary digest mismatch")
                    binaries[name] = digest(path)
            name = package_name(target)
            save(
                directory / "package.json",
                {
                    "name": name,
                    "version": version,
                    "license": "GPL-3.0-only",
                    "os": [NODE_OS[operating_system]],
                    "cpu": [NODE_ARCH[arch]],
                    "files": ["bin"],
                    "preferUnplugged": True,
                    "repository": {
                        "type": "git",
                        "url": "git+https://github.com/UniClipboard/UniClipboard.git",
                    },
                    "unicRelease": {
                        "version": record["version"],
                        "buildNumber": record["build_number"],
                        "sourceSha": next(iter(heads)),
                    },
                },
            )
            (directory / "LICENSE").write_bytes((ROOT / "LICENSE").read_bytes())
            package = pack(directory, output)
            package.update(target=target, binaries_sha256=binaries)
            packages.append(package)
        main = work / "main"
        main.mkdir()
        launcher = """#!/usr/bin/env node
const {spawnSync} = require('node:child_process');
const path = require('node:path');
module.exports = function(program) {
const name = `@uniclipboard/cli-${process.platform}-${process.arch}`;
let directory;
try { directory = path.dirname(require.resolve(name + '/package.json')); }
catch { console.error('unic: platform package missing: ' + name); process.exit(1); }
const executable = path.join(directory, 'bin', program + (process.platform === 'win32' ? '.exe' : ''));
const result = spawnSync(executable, process.argv.slice(2), {stdio:'inherit'});
if (result.error) { console.error('unic: ' + result.error.message); process.exit(1); }
if (result.signal) process.kill(process.pid, result.signal);
else process.exit(result.status === null ? 1 : result.status);
};
if (require.main === module) module.exports('unic');
"""
        (main / "launcher.cjs").write_text(launcher)
        (main / "launcher.cjs").chmod(0o755)
        (main / "daemon.cjs").write_text(
            "#!/usr/bin/env node\nrequire('./launcher.cjs')('unicd');\n"
        )
        (main / "daemon.cjs").chmod(0o755)
        save(
            main / "package.json",
            {
                "name": "@uniclipboard/cli",
                "version": version,
                "license": "GPL-3.0-only",
                "bin": {
                    "unic": "launcher.cjs",
                    "uniclip": "launcher.cjs",
                    "unicd": "daemon.cjs",
                },
                "files": ["launcher.cjs", "daemon.cjs"],
                "engines": {"node": ">=22.22.2"},
                "optionalDependencies": {p["name"]: version for p in packages},
                "repository": {
                    "type": "git",
                    "url": "git+https://github.com/UniClipboard/UniClipboard.git",
                },
                "unicRelease": {
                    "version": record["version"],
                    "buildNumber": record["build_number"],
                    "sourceSha": next(iter(heads)),
                },
            },
        )
        (main / "LICENSE").write_bytes((ROOT / "LICENSE").read_bytes())
        shutil.copyfile(ROOT / "tools/release/npm/README.md", main / "README.md")
        packages.append(pack(main, output))
    manifest = {
        "schema": 1,
        "product": "cli",
        "version": record["version"],
        "build_number": record["build_number"],
        "npm_version": version,
        "source_sha": next(iter(heads)),
        "source_clean": all(not item["source_dirty"] for item in selected.values()),
        "metadata_sha256": digest(args.metadata),
        "targets": sorted(selected),
        "packages": packages,
        "target_manifests": selected,
    }
    save(output / "release-manifest.json", manifest)
    print(output / "release-manifest.json")


def registry_url(value):
    url = urlparse(value)
    if (
        url.scheme == "https"
        and url.netloc == "registry.npmjs.org"
        and url.path in ("", "/")
    ):
        return value.rstrip("/"), False
    if (
        url.scheme == "http"
        and url.hostname in ("127.0.0.1", "::1")
        and not url.username
        and not url.password
        and url.path in ("", "/")
    ):
        return value.rstrip("/"), True
    raise ValueError("registry must be npmjs.org or a loopback acceptance fixture")


def registry_get(registry, name):
    request = Request(
        registry + "/" + quote(name, safe="@"), headers={"Cache-Control": "no-cache"}
    )
    try:
        with urlopen(request, timeout=30) as response:
            data = response.read(16 * 1024 * 1024 + 1)
            if len(data) > 16 * 1024 * 1024:
                raise ValueError("registry response too large")
            return json.loads(data)
    except HTTPError as error:
        if error.code == 404:
            return {"versions": {}, "dist-tags": {}}
        raise


def registry_readback(registry, name, select, error):
    deadline = time.monotonic() + 900
    while True:
        try:
            observed = select(registry_get(registry, name))
            if observed:
                return observed
        except HTTPError as exc:
            if exc.code not in (429, 500, 502, 503, 504):
                raise
        except (TimeoutError, URLError, OSError):
            pass
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise ValueError(error + ": " + name)
        time.sleep(min(2, remaining))


def validate_manifest(path):
    manifest = read_json(path)
    if (
        manifest.get("schema") != 1
        or manifest.get("product") != "cli"
        or not SEMVER.fullmatch(manifest["version"])
    ):
        raise ValueError("invalid CLI manifest")
    if (
        type(manifest["build_number"]) is not int
        or not 1 <= manifest["build_number"] <= 999999999
    ):
        raise ValueError("invalid build number")
    if manifest["npm_version"] != identity(manifest):
        raise ValueError("npm identity mismatch")
    expected = {package_name(target) for target in manifest["targets"]} | {
        "@uniclipboard/cli"
    }
    packages = manifest["packages"]
    if {p["name"] for p in packages} != expected or len(packages) != len(expected):
        raise ValueError("manifest package set mismatch")
    if packages[-1]["name"] != "@uniclipboard/cli" or any(
        p["version"] != manifest["npm_version"] for p in packages
    ):
        raise ValueError("invalid package publication order or version")
    return manifest


def version_order(version):
    match = NPM_BUILD.fullmatch(version)
    if match:
        return tuple(int(v) for v in match.groups())
    if SEMVER.fullmatch(version):
        return tuple(int(v) for v in version.split(".")) + (0,)
    raise ValueError("unrecognized existing channel version; requires explicit review")


def channel_downgrade(current, candidate):
    selected = version_order(candidate)
    try:
        return version_order(current) > selected
    except ValueError:
        legacy = LEGACY_V1.fullmatch(current)
        if legacy and (1, int(legacy[1]), int(legacy[2])) < selected[:3]:
            return False
        raise


def distribute_package(
    package, exists, manifest_path, registry, tag, fixture, mutation_slots=None
):
    name, version = package["name"], package["version"]
    slots = mutation_slots if mutation_slots is not None else nullcontext()
    if not exists:
        command = [
            "npm",
            "publish",
            str(manifest_path.parent / package["file"]),
            "--registry",
            registry,
            "--access",
            "public",
            "--ignore-scripts",
            "--tag",
            tag,
        ]
        if not fixture:
            command.append("--provenance")
        with slots:
            started = time.monotonic()
            run(command)
            elapsed = time.monotonic() - started
        log(
            f"release: uploaded {name}@{version} in {elapsed:.1f}s; waiting for registry read-back"
        )
    readback_started = time.monotonic()
    remote = registry_readback(
        registry,
        name,
        lambda data: data if version in data.get("versions", {}) else None,
        "package read-back timed out",
    )
    published = remote["versions"][version]
    if published.get("dist", {}).get("integrity") != package["integrity"]:
        raise ValueError("package read-back integrity conflict: " + name)
    log(
        f"release: read back {name}@{version} in {time.monotonic() - readback_started:.1f}s"
    )
    selected = remote.get("dist-tags", {}).get(tag)
    if selected == version:
        return
    if selected and channel_downgrade(selected, version):
        raise ValueError("refusing channel downgrade: " + name)
    with slots:
        tag_started = time.monotonic()
        run(
            ["npm", "dist-tag", "add", name + "@" + version, tag, "--registry", registry]
        )
        tag_elapsed = time.monotonic() - tag_started
    log(
        f"release: updated dist-tag {tag} for {name}@{version} in {tag_elapsed:.1f}s; waiting for read-back"
    )
    tag_readback_started = time.monotonic()
    registry_readback(
        registry,
        name,
        lambda data: data.get("dist-tags", {}).get(tag) == version,
        "channel read-back timed out",
    )
    log(
        f"release: verified dist-tag {tag} for {name}@{version} in {time.monotonic() - tag_readback_started:.1f}s"
    )


def has_development_target(manifest):
    return any(item.get("development") for item in manifest["target_manifests"].values())


def distribute(args):
    registry, fixture = registry_url(args.registry)
    manifest = validate_manifest(args.manifest)
    receipt = {
        "product": "cli",
        "version": manifest["version"],
        "build_number": manifest["build_number"],
        "manifest_sha256": digest(args.manifest),
        "channel": args.channel,
        "registry": registry,
        "fixture": fixture,
        "operation": args.command,
        "status": "running",
        "packages": [],
    }
    tag = "alpha" if args.channel == "alpha" else "latest"
    try:
        if not fixture and has_development_target(manifest):
            raise ValueError("development builds cannot be publicly released")
        if not fixture and not manifest["source_clean"]:
            raise ValueError("dirty candidates cannot be publicly released")
        if not fixture:
            npm_version = tuple(int(x) for x in run(["npm", "--version"]).split("."))
            if npm_version < (11, 21, 0) or (
                npm_version[0] == 12 and npm_version < (12, 2, 0)
            ):
                raise ValueError("npm dist-tag OIDC requires npm >=11.21 or >=12.2")
            if (
                not os.environ.get("ACTIONS_ID_TOKEN_REQUEST_URL")
                or os.environ.get("GITHUB_ACTIONS") != "true"
            ):
                raise ValueError("public release requires GitHub Actions OIDC")
        existing = {}
        for package in manifest["packages"]:
            data = registry_get(registry, package["name"])
            current = data.get("dist-tags", {}).get(tag)
            if current and channel_downgrade(current, package["version"]):
                raise ValueError("refusing channel downgrade: " + package["name"])
            remote = data.get("versions", {}).get(package["version"])
            if (
                remote
                and remote.get("dist", {}).get("integrity") != package["integrity"]
            ):
                raise ValueError(
                    "published package integrity conflict: " + package["name"]
                )
            if args.command == "promote" and not remote:
                raise ValueError("promotion package missing: " + package["name"])
            if args.command == "publish":
                archive = checked_file(
                    Path(args.manifest).parent, package["file"], package["sha256"]
                )
                actual = (
                    "sha512-"
                    + base64.b64encode(
                        bytes.fromhex(digest(archive, "sha512"))
                    ).decode()
                )
                if actual != package["integrity"]:
                    raise ValueError("local npm integrity mismatch: " + package["name"])
                with tarfile.open(archive) as packed:
                    entry = packed.getmember("package/package.json")
                    if not entry.isfile() or entry.size > 65536:
                        raise ValueError("invalid npm package metadata")
                    payload = json.load(packed.extractfile(entry))
                if (payload["name"], payload["version"]) != (
                    package["name"],
                    package["version"],
                ):
                    raise ValueError("packed npm identity mismatch")
                if package["name"] == "@uniclipboard/cli":
                    expected = {
                        p["name"]: p["version"] for p in manifest["packages"][:-1]
                    }
                    if payload.get("optionalDependencies") != expected:
                        raise ValueError("packed platform dependency set mismatch")
            existing[package["name"]] = remote
        manifest_path = Path(args.manifest).resolve()
        receipt["packages"] = [
            {
                "name": package["name"],
                "version": package["version"],
                "integrity": package["integrity"],
                "status": "pending",
            }
            for package in manifest["packages"]
        ]
        save(args.receipt, receipt)

        mutation_slots = threading.Semaphore(3)

        def publish(package):
            distribute_package(
                package,
                existing[package["name"]],
                manifest_path,
                registry,
                tag,
                fixture,
                mutation_slots,
            )

        # Complete preflight before mutating. Bound concurrent npm mutations to 3 while
        # allowing all platform packages to poll registry read-back without blocking uploads.
        # Wait for all platform read-backs before the main package.
        failure = None
        platform_packages = manifest["packages"][:-1]
        platform_receipts = receipt["packages"][:-1]
        with ThreadPoolExecutor(
            max_workers=max(1, len(platform_packages))
        ) as executor:
            platforms = {
                executor.submit(publish, package): item
                for package, item in zip(
                    platform_packages, platform_receipts, strict=True
                )
            }
            for future in as_completed(platforms):
                item = platforms[future]
                try:
                    future.result()
                except Exception as error:
                    item["status"] = "failed"
                    item["error"] = str(error)
                    if failure is None:
                        failure = error
                else:
                    item["status"] = "available"
                save(args.receipt, receipt)
        if failure is not None:
            raise failure
        try:
            publish(manifest["packages"][-1])
        except Exception:
            receipt["packages"][-1]["status"] = "failed"
            raise
        receipt["packages"][-1]["status"] = "available"
        receipt["status"] = "available"
    except Exception as error:
        receipt["status"] = "failed"
        receipt["error"] = str(error)
        raise
    finally:
        save(args.receipt, receipt)


@contextmanager
def smoke_directory():
    temporary = tempfile.TemporaryDirectory(prefix="unic-smoke-")
    try:
        yield temporary.name
    finally:
        attempts = 10 if os.name == "nt" else 1
        for attempt in range(attempts):
            try:
                temporary.cleanup()
                break
            except PermissionError as error:
                if getattr(error, "winerror", None) != 32 or attempt == attempts - 1:
                    raise
                time.sleep(0.5)


def smoke(args):
    directory = Path(args.directory)
    paths = list(directory.glob("manifest-*.json"))
    if len(paths) != 1:
        raise ValueError("expected one target manifest")
    manifest = read_json(paths[0])
    archive_name, sha = next(iter(manifest["archives_sha256"].items()))
    archive = checked_file(directory, archive_name, sha)
    suffix = ".exe" if manifest["os"] == "windows" else ""
    with smoke_directory() as temporary:
        dest = Path(temporary)
        if suffix:
            with zipfile.ZipFile(archive) as z:
                for name in ["unic.exe", "unicd.exe"]:
                    (dest / name).write_bytes(z.read(name))
                shim = z.read("uniclip.cmd")
                if (
                    shim
                    != b'@echo off\r\n"%~dp0unic.exe" %*\r\nexit /b %errorlevel%\r\n'
                ):
                    raise ValueError("invalid Windows alias")
                (dest / "uniclip.cmd").write_bytes(shim)
        else:
            with tarfile.open(archive) as t:
                for name in ["unic", "unicd"]:
                    entry = t.getmember(name)
                    if not entry.isfile():
                        raise ValueError("invalid smoke member")
                    (dest / name).write_bytes(t.extractfile(entry).read())
                    (dest / name).chmod(0o755)
                alias = t.getmember("uniclip")
                if not alias.issym() or alias.linkname != "unic":
                    raise ValueError("invalid Unix alias")
                (dest / "uniclip").symlink_to("unic")
        for name in ["unic", "unicd", "uniclip"]:
            executable = dest / (name + suffix if name != "uniclip" else name)
            if (
                name != "uniclip"
                and digest(executable) != manifest["binaries_sha256"][executable.name]
            ):
                raise ValueError("smoke binary digest mismatch")
            command = [str(executable), "--version", "--json"]
            if name == "uniclip" and suffix:
                command = [
                    "cmd",
                    "/d",
                    "/c",
                    str(dest / "uniclip.cmd"),
                    "--version",
                    "--json",
                ]
            value = json.loads(run(command))
            if (
                value["product"],
                value["version"],
                int(value["build_number"]),
                value["source_sha"],
            ) != (
                "cli",
                manifest["product_version"],
                manifest["build_number"],
                manifest["source_head"],
            ):
                raise ValueError("native binary identity mismatch")
            if name == "unic":
                env = dict(os.environ, HOME=temporary, APPDATA=temporary, XDG_CONFIG_HOME=temporary)
                config = run([executable, "--profile", "default", "config", "path"], env=env, timeout=10)
                expected = "unic-development" if manifest["development"] else "unic"
                if Path(config).parent.name != expected:
                    raise ValueError("CLI profile namespace does not match build mode")
            if name == "unicd":
                sync_version = value.get("sync_compat_version")
                if type(sync_version) is not int or not 0 < sync_version <= 0xFFFFFFFF:
                    raise ValueError("invalid sync compatibility version from packaged unicd")
                manifest["sync_compat_version"] = sync_version
    manifest["acceptance"] = {
        "version_smoke": True,
        "alias_smoke": True,
        "native": True,
    }
    save(paths[0], manifest)


def matrix(args):
    record = metadata(args.metadata, args.product)
    runners = {
        "darwin-arm64": "macos-15",
        "darwin-amd64": "macos-15-intel",
        "linux-arm64": "ubuntu-24.04-arm",
        "linux-amd64": "ubuntu-24.04",
        "windows-amd64": "windows-2025",
        "windows-arm64": "windows-11-arm",
    }
    if not record["targets"]:
        raise ValueError("product has no implemented native targets")
    print(
        json.dumps(
            {
                "include": [
                    {
                        "target": target,
                        "runner": runners[target],
                        "goos": target.split("-")[0],
                        "goarch": target.split("-")[1],
                    }
                    for target in record["targets"]
                ]
            }
        )
    )


_GRAPHQL_LIST_RELEASES = """
query($owner: String!, $name: String!, $cursor: String) {
  repository(owner: $owner, name: $name) {
    releases(first: 100, after: $cursor, orderBy: {field: CREATED_AT, direction: DESC}) {
      nodes {
        databaseId
        tagName
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
}
"""


def find_github_release(repository, tag, read=None, graphql=None):
    """Find drafts and published releases by their exact tag."""
    default_read = read is None
    if read is None:

        def read(endpoint):
            return json.loads(run(["gh", "api", endpoint]))

    if graphql is None and default_read:

        def graphql(query, variables):
            with tempfile.TemporaryDirectory(prefix="unic-gh-gql-") as temporary:
                request = Path(temporary) / "request.json"
                request.write_text(
                    json.dumps({"query": query, "variables": variables}),
                    encoding="utf-8",
                )
                return json.loads(
                    run(["gh", "api", "graphql", "--input", str(request)])
                )

    matching = None
    for page in itertools.count(1):
        endpoint = f"repos/{repository}/releases?per_page=100&page={page}"
        releases = read(endpoint)
        for release in releases:
            if release["tag_name"] == tag:
                if matching is not None:
                    raise ValueError("multiple releases for tag: " + tag)
                matching = release
        if len(releases) < 100:
            break
    if matching is not None or graphql is None:
        return matching

    owner, name = repository.split("/", 1)
    cursor = None
    matching_id = None
    while True:
        payload = graphql(
            _GRAPHQL_LIST_RELEASES,
            {"owner": owner, "name": name, "cursor": cursor},
        )
        if payload.get("errors"):
            raise ValueError(
                "GraphQL release lookup failed: " + json.dumps(payload["errors"])
            )
        releases_conn = (
            (payload.get("data") or {}).get("repository") or {}
        ).get("releases") or {}
        for node in releases_conn.get("nodes") or []:
            if node and node.get("tagName") == tag:
                if matching_id is not None:
                    raise ValueError("multiple releases for tag: " + tag)
                matching_id = node.get("databaseId")
        page_info = releases_conn.get("pageInfo") or {}
        if not page_info.get("hasNextPage"):
            break
        cursor = page_info.get("endCursor")
    if matching_id is None:
        return None
    release = read(f"repos/{repository}/releases/{matching_id}")
    if release.get("tag_name") != tag:
        raise ValueError("GraphQL release lookup tag mismatch")
    return release


def github_record(args):
    manifest = validate_manifest(args.manifest)
    if has_development_target(manifest):
        raise ValueError("development builds cannot create a public build record")
    if not manifest["source_clean"]:
        raise ValueError("public build record requires clean source")
    tag = f"cli/v{manifest['version']}-build.{manifest['build_number']}"
    repository = args.repository
    if repository != "UniClipboard/UniClipboard":
        raise ValueError("unexpected release repository")
    directory = Path(args.manifest).resolve().parent
    for package in manifest["packages"]:
        checked_file(directory, package["file"], package["sha256"])
    if find_github_release(repository, tag) is None:
        if args.finish:
            raise ValueError("staged build record missing")
        ref_endpoint = "repos/" + repository + "/git/ref/tags/" + quote(tag, safe="")
        tag_result = subprocess.run(
            ["gh", "api", ref_endpoint], cwd=ROOT, text=True, capture_output=True
        )
        if tag_result.returncode:
            if "HTTP 404" not in tag_result.stderr:
                raise ValueError("cannot query build tag: " + tag_result.stderr)
            run(
                [
                    "gh",
                    "api",
                    "--method",
                    "POST",
                    "repos/" + repository + "/git/refs",
                    "-f",
                    "ref=refs/tags/" + tag,
                    "-f",
                    "sha=" + manifest["source_sha"],
                ]
            )
        else:
            obj = json.loads(tag_result.stdout)["object"]
            if obj["type"] != "commit" or obj["sha"] != manifest["source_sha"]:
                raise ValueError("existing build tag source conflict")
        run(
            [
                "gh",
                "release",
                "create",
                tag,
                "--repo",
                repository,
                "--target",
                manifest["source_sha"],
                "--draft",
                "--verify-tag",
                "--prerelease",
                "--title",
                tag,
                "--notes",
                "Immutable CLI build. npm dist-tags own channel availability.",
            ]
        )
    # Check the actual Git tag, not GitHub Release target_commitish text.
    ref = json.loads(
        run(
            [
                "gh",
                "api",
                "repos/" + repository + "/git/ref/tags/" + quote(tag, safe=""),
            ]
        )
    )["object"]
    if ref["type"] != "commit" or ref["sha"] != manifest["source_sha"]:
        raise ValueError("existing build tag source conflict")
    names = ["release-manifest.json"] + [p["file"] for p in manifest["packages"]]
    existing = json.loads(
        run(["gh", "release", "view", tag, "--repo", repository, "--json", "assets"])
    )
    assets = {asset["name"] for asset in existing["assets"]}
    for name in names:
        path = directory / name
        if name in assets:
            with tempfile.TemporaryDirectory(prefix="unic-record-") as temporary:
                run(
                    [
                        "gh",
                        "release",
                        "download",
                        tag,
                        "--repo",
                        repository,
                        "--pattern",
                        name,
                        "--dir",
                        temporary,
                    ]
                )
                if digest(Path(temporary) / name) != digest(path):
                    raise ValueError("durable build asset conflict: " + name)
        elif args.finish:
            raise ValueError("durable build asset missing: " + name)
        else:
            run(["gh", "release", "upload", tag, str(path), "--repo", repository])
    if args.finish:
        receipt = read_json(args.receipt)
        if (
            receipt["status"] != "available"
            or receipt["manifest_sha256"] != digest(args.manifest)
            or receipt["fixture"]
        ):
            raise ValueError("publication receipt does not prove real availability")
        run(["gh", "release", "edit", tag, "--repo", repository, "--draft=false"])


def resume(args):
    """Recover a fully staged candidate before rebuilding or publishing."""
    record = metadata(args.metadata)
    tag = f"cli/v{record['version']}-build.{record['build_number']}"
    repository = "UniClipboard/UniClipboard"
    release = find_github_release(repository, tag)
    if release is None:
        staged = False
    else:
        output = Path(args.output).resolve()
        output.mkdir(parents=True, exist_ok=True)
        base = [
            "gh",
            "release",
            "download",
            tag,
            "--repo",
            repository,
            "--dir",
            str(output),
        ]
        run(base + ["--pattern", "release-manifest.json"])
        manifest = validate_manifest(output / "release-manifest.json")
        if (manifest["version"], manifest["build_number"]) != (
            record["version"],
            record["build_number"],
        ):
            raise ValueError(
                "staged candidate conflicts with the selected product identity"
            )
        reuse_published = args.reuse_published and release.get("draft") is False
        if reuse_published:
            ref = json.loads(
                run(
                    [
                        "gh",
                        "api",
                        f"repos/{repository}/git/ref/tags/{quote(tag, safe='')}",
                    ]
                )
            )["object"]
            if (ref["type"], ref["sha"]) != ("commit", manifest["source_sha"]):
                raise ValueError("published CLI tag source conflicts with its manifest")
        if not reuse_published and (
            manifest["source_sha"],
            manifest["metadata_sha256"],
        ) != (run(["git", "rev-parse", "HEAD"]), digest(args.metadata)):
            raise ValueError(
                "staged candidate conflicts with the selected source or metadata"
            )
        for package in manifest["packages"]:
            run(base + ["--pattern", package["file"]])
            checked_file(output, package["file"], package["sha256"])
        staged = True
    with Path(args.github_output).open("a") as output:
        output.write("staged=" + str(staged).lower() + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    p = sub.add_parser("metadata")
    p.add_argument("--metadata", default=str(ROOT / "release/products.toml"))
    p.add_argument("--product", default="cli")
    p = sub.add_parser("matrix")
    p.add_argument("--metadata", default=str(ROOT / "release/products.toml"))
    p.add_argument("--product", default="cli")
    p = sub.add_parser("record")
    p.add_argument("--manifest", required=True)
    p.add_argument("--repository", default="UniClipboard/UniClipboard")
    p.add_argument("--finish", action="store_true")
    p.add_argument("--receipt")
    p = sub.add_parser("resume")
    p.add_argument("--metadata", default=str(ROOT / "release/products.toml"))
    p.add_argument("--output", required=True)
    p.add_argument("--github-output", required=True)
    p.add_argument("--reuse-published", action="store_true")
    p = sub.add_parser("smoke")
    p.add_argument("--directory", required=True)
    p = sub.add_parser("assemble")
    p.add_argument("--metadata", default=str(ROOT / "release/products.toml"))
    p.add_argument("--input", required=True)
    p.add_argument("--output", required=True)
    for name in ["publish", "promote"]:
        p = sub.add_parser(name)
        p.add_argument("--manifest", required=True)
        p.add_argument("--channel", choices=["alpha", "stable"], required=True)
        p.add_argument("--registry", default="https://registry.npmjs.org")
        p.add_argument("--receipt", required=True)
    args = parser.parse_args()
    if args.command == "metadata":
        print(json.dumps(metadata(args.metadata, args.product)))
    elif args.command == "matrix":
        matrix(args)
    elif args.command == "record":
        github_record(args)
    elif args.command == "resume":
        resume(args)
    elif args.command == "smoke":
        smoke(args)
    elif args.command == "assemble":
        assemble(args)
    else:
        distribute(args)


if __name__ == "__main__":
    main()
