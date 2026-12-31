"""Check every Go JNI slice before publishing the Android binding or caching it."""

import os
from pathlib import Path
import subprocess
import sys
from zipfile import ZipFile

PAGE = 16 * 1024


def check(aar):
    toolchains = Path(os.environ["ANDROID_NDK_HOME"]) / "toolchains/llvm/prebuilt"
    tool = "llvm-readelf.exe" if os.name == "nt" else "llvm-readelf"
    readelf = next(toolchains.glob(f"*/bin/{tool}"), None)
    if readelf is None:
        raise SystemExit(f"Missing {tool} under {toolchains}")
    with ZipFile(aar) as archive:
        libs = [name for name in archive.namelist() if name.startswith("jni/") and name.endswith(".so")]
        if not any(name.endswith("/libgojni.so") for name in libs):
            raise SystemExit("Android binding is missing libgojni.so")
        for name in libs:
            report = subprocess.check_output([readelf, "-lW", "-d", "-"], input=archive.read(name))
            # Android 10 understands Android RELR tags but ignores standard DT_RELR.
            if b"(RELR)" in report:
                raise SystemExit(f"{name}: standard RELR tags are incompatible with Android 10")
            loads = [line.split() for line in report.splitlines() if line.lstrip().startswith(b"LOAD ")]
            if not loads:
                raise SystemExit(f"{name}: no ELF load segments")
            for fields in loads:
                offset, address, alignment = (int(fields[i], 0) for i in (1, 2, -1))
                if alignment < PAGE or (address - offset) % PAGE:
                    raise SystemExit(f"{name}: PT_LOAD at {offset:#x} is not 16 KiB aligned")
            print(f"{name}: {len(loads)} PT_LOAD segments aligned for 16 KiB pages")


if __name__ == "__main__":
    check(sys.argv[1])
