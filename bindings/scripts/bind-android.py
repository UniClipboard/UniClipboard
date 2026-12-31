"""Build the Android binding from bindings/ using the pinned gomobile tools."""

import json
import os
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile


# Go 1.27's Android shared library may not receive auxv, and non-debuggable
# apps can be denied /proc/self/auxv. On the x86-64 16 KiB emulator mincore
# accepts 4 KiB offsets, while madvise rounds lengths to 16 KiB. An undersized
# physPageSize lets the scavenger discard live objects on the same OS page.
# Remove this overlay once the toolchain's fallback passes both release runs.
PROBE = "\t\t\terr := mincore(unsafe.Pointer(uintptr(p)+n), 1, &addrspace_vec[0])\n"
CHECK = """\t\t\tif err == 0 && GOOS == "android" && GOARCH == "amd64" {
\t\t\t\t// MADV_NORMAL tests alignment without discarding any memory.
\t\t\t\tconst madvNormal, invalidArgument = 0, 22
\t\t\t\tif madvise(add(p, n), 1, madvNormal) == -invalidArgument {
\t\t\t\t\tcontinue
\t\t\t\t}
\t\t\t}
"""


def page_env(tmp):
    settings = json.loads(subprocess.check_output(["go", "env", "-json", "GOROOT", "GOMODCACHE", "GOFLAGS"]))
    root = Path(settings["GOROOT"])
    source = Path("src/runtime/os_linux.go")
    code = (root / source).read_text(encoding="utf-8")
    if code.count(PROBE) != 1:
        raise SystemExit("Go page probe changed. Recheck the Android 4 KiB and 16 KiB release builds.")
    patched = tmp / "os_linux.go"
    patched.write_text(code.replace(PROBE, PROBE + CHECK), encoding="utf-8")

    # Go forbids overlays directly under GOMODCACHE. Auto-downloaded
    # toolchains need a temporary GOROOT name. Never edit the installed tree.
    env = os.environ.copy()
    if Path(settings["GOMODCACHE"]) in root.parents:
        alias = tmp / "go"
        if os.name == "nt":
            import _winapi

            _winapi.CreateJunction(str(root), str(alias))
        else:
            alias.symlink_to(root, target_is_directory=True)
        env["GOROOT"] = str(alias)
        root = alias

    flags = settings["GOFLAGS"]
    overlay = {}
    for arg in shlex.split(flags, posix=False):
        arg = arg.strip("\"'").lstrip("-")
        if arg.startswith("overlay="):
            overlay = json.loads(Path(arg.split("=", 1)[1]).read_text(encoding="utf-8"))
    replacements = overlay.setdefault("Replace", {})
    if any(Path(name).resolve() == (root / source).resolve() for name in replacements):
        raise SystemExit("Conflicting Go runtime overlay for Android page detection")
    replacements[str(root / source)] = str(patched)
    config = tmp / "pages.json"
    config.write_text(json.dumps(overlay), encoding="utf-8")
    env["GOFLAGS"] = f'{flags} "-overlay={config}"'.strip()
    return env


def bind(targets, output, ldflags="-s -w"):
    # API 29 ignores the standard DT_RELR tags and jumps to unrelocated constructors.
    linker = "-Wl,--pack-dyn-relocs=android+relr,--use-android-relr-tags,-z,max-page-size=16384,-z,common-page-size=16384"
    # Android defaults to MADV_FREE. Even after FreeOSMemory the process can
    # retain those pages until pressure. Use Go's Linux scavenging policy for
    # this AAR only. A runtime GODEBUG setting still takes precedence.
    ldflags += " -X=runtime.godebugDefault=madvdontneed=1"
    tool = Path(".bin", "gomobile.exe" if os.name == "nt" else "gomobile").absolute()
    args = [
        tool, "bind", f"-target={targets}", "-androidapi=29", "-tags=sqlite_fts5",
        "-trimpath", f"-ldflags={ldflags} -extldflags={linker}", "-o", output,
        "github.com/uniclipboard/unic/bindings/mobile",
    ]
    with tempfile.TemporaryDirectory() as tmp:
        env = page_env(Path(tmp)) if "android/amd64" in targets.split(",") else None
        return subprocess.run(args, env=env).returncode


if __name__ == "__main__":
    sys.exit(bind(*sys.argv[1:]))
