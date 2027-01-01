"""Share complete development bindings across checkouts, never build directories."""

import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

BINDINGS = Path(__file__).resolve().parents[1]
BUILD = BINDINGS / "scripts/build-mobile.sh"
CACHE_HOME = Path.home() / ("Library/Caches" if sys.platform == "darwin" else ".cache")
CACHE = Path(os.environ.get("UNIC_MOBILE_CACHE_DIR", CACHE_HOME / "UniClipboard/bindings"))

# Module versions and checksums cover downloaded code. Ask Go for the selected
# files of *local* modules, including replacements, untracked edits and embeds.
FIELDS = (
    "GoFiles CgoFiles CFiles CXXFiles MFiles HFiles FFiles SFiles SwigFiles SwigCXXFiles SysoFiles EmbedFiles"
)
LIST = (
    "{{if and .Module (or .Module.Main (and .Module.Replace (not .Module.Replace.Version)))}}"
    '{{.ImportPath}}{{"\\t"}}{{.Dir}}'
    + "".join('{{"\\t"}}{{join .' + field + ' "\\t"}}' for field in FIELDS.split())
    + "{{end}}"
)


def run(*args, **env):
    return subprocess.check_output(args, cwd=BINDINGS, env={**os.environ, **env}, text=True).strip()


def digest(path):
    with path.open("rb") as stream:
        h = hashlib.sha256()
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            h.update(block)
        return h.hexdigest()


def fingerprint(platform):
    files = {
        str(p.relative_to(BINDINGS.parent)): p
        for p in (
            BUILD,
            Path(__file__).resolve(),
            BINDINGS / "go.mod",
            BINDINGS / "go.sum",
            BINDINGS.parent / "go.mod",
            BINDINGS.parent / "go.sum",
        )
    }
    go_settings = (
        "GOVERSION GOHOSTARCH GOHOSTOS GOFLAGS GOEXPERIMENT CGO_CFLAGS CGO_CPPFLAGS CGO_CXXFLAGS CGO_LDFLAGS"
    )
    overrides = "GOAMD64 GOARM64 GOARM CC CXX SDKROOT TOOLCHAINS"
    tools = [
        platform,
        run("go", "env", "-json", *go_settings.split()),
        {key: os.getenv(key) for key in overrides.split()},
    ]
    if platform == "android":
        for script in ("bind-android.py", "check-android-elf.py"):
            files["bindings/scripts/" + script] = BUILD.with_name(script)
        archs = [t.split("/")[1] for t in os.environ["UNIC_ANDROID_ABI_TARGETS"].split(",")]
        tools.extend(
            [run("javac", "-version"), digest(Path(os.environ["ANDROID_NDK_HOME"]) / "source.properties")]
        )
        for jar in sorted(Path(os.environ["ANDROID_HOME"]).glob("platforms/android-*/android.jar")):
            files["sdk/" + jar.parent.name] = jar
        for asset in (BINDINGS / "mobile/assets").rglob("*"):
            if asset.is_file():
                files[str(asset.relative_to(BINDINGS))] = asset
    else:
        archs = ["arm64", "amd64"]
        tools.extend([run("xcodebuild", "-version"), run("clang", "--version")])
        for tool in ("lipo", "strip"):
            files["path/" + tool] = Path(shutil.which(tool) or tool)
            files["xcode/" + tool] = Path(run("xcrun", "--find", tool))
        for sdk in ("iphoneos", "iphonesimulator"):
            tools.append(run("xcrun", "--sdk", sdk, "--show-sdk-build-version"))
    for arch in archs:
        packages = run(
            "go",
            "list",
            "-mod=readonly",
            "-deps",
            "-f",
            LIST,
            "-tags=sqlite_fts5" if platform == "android" else "-tags=ios",
            "./mobile",
            GOOS=platform,
            GOARCH=arch,
            CGO_ENABLED="1",
        )
        for package in packages.splitlines():
            name, directory, *sources = package.split("\t")
            for source in filter(None, sources):
                files[name + "/" + source] = Path(directory) / source
    inputs = {name: digest(path) for name, path in files.items()}
    return hashlib.sha256(json.dumps([tools, archs, inputs], sort_keys=True).encode()).hexdigest()


def manifest(outputs):
    return {
        str(p.relative_to(out.parent)): digest(p)
        for out in outputs
        for p in (out.rglob("*") if out.is_dir() else [out])
        if p.is_file()
    }


def copy_outputs(outputs, dest):
    for src in outputs:
        target = dest / src.name
        if src.is_dir():
            shutil.copytree(src, target)
        else:
            shutil.copyfile(src, target)


def build(platform, stage=None):
    args = ["--cache-stage", stage] if stage else ["--no-cache"]
    result = subprocess.run(
        ["bash", BUILD, *args], env={**os.environ, "UNIC_MOBILE_RELEASE_PLATFORM": platform}
    )
    if result.returncode:
        raise SystemExit(result.returncode)


def prune(root, current):
    # Bound disk use without waiting for other worktrees that are still building.
    entries = []
    for p in root.iterdir():
        if p != current and re.fullmatch("[a-f0-9]{64}", p.name) and (p / "manifest.json").is_file():
            try:
                entries.append((p.stat().st_mtime_ns, p))
            except FileNotFoundError:
                pass
    for modified, old in sorted(entries, reverse=True)[3:]:
        try:
            with old.with_suffix(".lock").open("a") as lock:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                if old.stat().st_mtime_ns == modified:
                    shutil.rmtree(old)
        except (BlockingIOError, FileNotFoundError):
            continue


def install(files, outputs, expected):
    # Distinct keys can target the same worktree. Serialize only the local copy.
    with (BINDINGS / ".bin/mobile-output.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if manifest(outputs) == expected:
            return
        with tempfile.TemporaryDirectory(dir=outputs[0].parent) as staging:
            copy_outputs(files, Path(staging))
            for out in outputs:
                if out.is_dir():
                    shutil.rmtree(out)
                (Path(staging) / out.name).replace(out)


def restore(entry, outputs):
    saved = [entry / out.name for out in outputs]
    try:
        expected = json.loads((entry / "manifest.json").read_text())
    except (FileNotFoundError, ValueError):
        return False
    if not expected or manifest(saved) != expected:
        return False
    install(saved, outputs, expected)
    os.utime(entry)
    return True


def cached_build(platform, outputs):
    key = fingerprint(platform)
    root = CACHE / platform
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    entry = root / key
    with (root / (key + ".lock")).open("a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            fcntl.flock(lock, fcntl.LOCK_EX)
            if fingerprint(platform) != key:
                raise SystemExit("Binding inputs changed while waiting for the cache. Rebuild before use.")
        if entry.is_dir():
            if restore(entry, outputs):
                print(f"==> {platform} binding cache HIT {key[:16]}", flush=True)
                return
            print(f"==> {platform} binding cache invalid, rebuilding", flush=True)
            shutil.rmtree(entry)

        print(f"==> {platform} binding cache MISS {key[:16]}", flush=True)
        with tempfile.TemporaryDirectory(dir=root) as tmp:
            stage = Path(tmp) / "entry"
            build(platform, stage)
            if fingerprint(platform) != key:
                raise SystemExit("Binding inputs changed during compilation. Rebuild before use.")
            generated = [stage / out.name for out in outputs]
            expected = manifest(generated)
            install(generated, outputs, expected)
            try:
                (stage / "manifest.json").write_text(json.dumps(expected, sort_keys=True))
                stage.rename(entry)
                prune(root, entry)
            except OSError as error:
                print(f"warning: cannot publish {platform} binding cache: {error.strerror}", file=sys.stderr)


if __name__ == "__main__":
    selected, ios, android = sys.argv[1:]
    # Flags such as -overlay and -modfile can change compiler inputs outside
    # the files reported by go list. Use the original recipe for those builds.
    if set(run("go", "env", "GOFLAGS").split()) - {"-trimpath", "-mod=readonly"}:
        print("==> Skipping binding cache for custom GOFLAGS", flush=True)
        build(selected)
        sys.exit(0)
    aar = Path(android)
    for name, outputs in (("ios", [Path(ios)]), ("android", [aar, aar.with_name(aar.stem + "-sources.jar")])):
        if selected in ("all", name):
            try:
                cached_build(name, outputs)
            except subprocess.CalledProcessError as error:
                sys.exit(error.returncode)
            except OSError as error:
                print(f"warning: {name} binding cache unavailable: {error.strerror}", file=sys.stderr)
                build(name)
