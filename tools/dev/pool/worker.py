"""Sent over OpenSSH. Keep the worker independent of the checkout."""

from concurrent.futures import ThreadPoolExecutor
import re
import time
import hashlib
import json
import os
import platform
import shutil
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path


def setup_path():
    sdk = Path(
        os.getenv("ANDROID_HOME")
        or os.getenv("ANDROID_SDK_ROOT")
        or Path.home()
        / ("Library/Android/sdk" if platform.system() == "Darwin" else "Android/Sdk")
    )
    if os.name == "nt":
        sdk = Path(
            os.getenv("ANDROID_HOME")
            or os.getenv("ANDROID_SDK_ROOT")
            or Path(os.environ["LOCALAPPDATA"]) / "Android/Sdk"
        )
        vbox = Path(
            os.getenv("VBOX_MSI_INSTALL_PATH")
            or Path(os.environ["ProgramFiles"]) / "Oracle/VirtualBox"
        )
        extras = [sdk / "platform-tools", sdk / "emulator", vbox]
    else:
        extras = [
            sdk / "platform-tools",
            sdk / "emulator",
            "/usr/local/bin",
            "/usr/local/go/bin",
            "/opt/homebrew/bin",
            "/Applications/UTM.app/Contents/MacOS",
            "/Applications/VirtualBox.app/Contents/MacOS",
        ]
    os.environ["PATH"] = os.pathsep.join(
        [os.environ.get("PATH", os.defpath), *map(str, extras)]
    )


def desktop():
    if os.name == "nt":
        import ctypes

        session = ctypes.c_ulong()
        kernel = ctypes.windll.kernel32
        return bool(
            kernel.ProcessIdToSessionId(os.getpid(), ctypes.byref(session))
            and session.value != 0
            and session.value == kernel.WTSGetActiveConsoleSessionId()
        )
    if platform.system() == "Darwin":
        return Path("/dev/console").stat().st_uid == os.getuid() != 0
    return bool(os.getenv("DISPLAY") or os.getenv("WAYLAND_DISPLAY"))


def read(*args):
    return subprocess.check_output(
        args, stdin=subprocess.DEVNULL, stderr=subprocess.DEVNULL, text=True, timeout=8
    ).strip()


def machines(tool):
    args = ["list"] if tool == "utmctl" else ["list", "-a", "-o", "uuid,status,name"]
    rows = read(tool, *args).splitlines()
    if not rows or rows[0].lower().split() != ["uuid", "status", "name"]:
        raise ValueError("unexpected columns")
    for line in rows[1:]:
        uid, state, name = line.split(None, 2)
        yield uid, name, state.lower(), state.lower() in ("started", "running")


def virtualbox():
    for line in read("VBoxManage", "list", "vms").splitlines():
        name, uid = line.rsplit(" {", 1)
        uid = uid.rstrip("}")
        try:
            details = read("VBoxManage", "showvminfo", uid, "--machinereadable")
            match = re.search(r'^VMState="([^"]+)"', details, re.M)
            state = match[1] if match else "unknown"
        except (OSError, subprocess.SubprocessError):
            state = "unknown"
        yield uid, name.strip('"'), state, state == "running"


def ios():
    for d in json.loads(read("xcrun", "xcdevice", "list", "--timeout", "2")):
        if (
            d.get("simulator") is False
            and d.get("platform") == "com.apple.platform.iphoneos"
        ):
            ok = d.get("available") is True and not (d.get("ignored") or d.get("error"))
            yield (
                d["identifier"],
                d.get("modelName", "iOS"),
                "connected" if ok else "unavailable",
                ok,
            )


def simulators():
    groups = json.loads(read("xcrun", "simctl", "list", "devices", "-j"))["devices"]
    for runtime, devices in groups.items():
        if ".iOS-" not in runtime:
            continue
        for d in devices:
            state = (
                d["state"].lower() if d.get("isAvailable") is True else "unavailable"
            )
            yield (
                d["udid"],
                d["name"] + " " + runtime.split(".")[-1],
                state,
                state == "booted",
            )


def android():
    lines = read("adb", "devices", "-l").splitlines()
    if not lines or not lines[0].startswith("List of devices"):
        raise ValueError("unexpected adb listing")
    for line in lines[1:]:
        if not line.strip():
            continue
        uid, state, *fields = line.split()
        name = next((x[6:] for x in fields if x.startswith("model:")), "Android")
        virtual = uid.startswith("emulator-")
        if state == "device":
            try:
                if not virtual:
                    virtual = (
                        read("adb", "-s", uid, "shell", "getprop", "ro.kernel.qemu")
                        == "1"
                    )
                if (
                    read("adb", "-s", uid, "shell", "getprop", "sys.boot_completed")
                    != "1"
                ):
                    state = "booting"
                if virtual and uid.startswith("emulator-"):
                    name = read("adb", "-s", uid, "emu", "avd", "name").splitlines()[0]
            except (OSError, subprocess.SubprocessError, IndexError):
                state = "unknown"
        kind = "android-emulator" if virtual else "android-device"
        yield kind, uid, name, state, state == "device"


def probe_tool(key):
    try:
        if key == "utm":
            if not shutil.which("utmctl"):
                return [], "missing"
            # utmctl can open UTM when it is closed.
            if (
                platform.system() == "Darwin"
                and subprocess.run(
                    ["pgrep", "-x", "UTM"],
                    stdout=subprocess.DEVNULL,
                    stderr=subprocess.DEVNULL,
                    timeout=2,
                ).returncode
            ):
                return [], "closed"
        if key == "adb":
            return list(android()), "ok"
        if key == "avd":
            return [
                ("android-emulator", "avd:" + name, name, "stopped", False)
                for name in read("emulator", "-list-avds").splitlines()
                if name
            ], "ok"
        return [(key, *row) for row in PROVIDERS[key]()], "ok"
    except FileNotFoundError:
        return [], "missing"
    except subprocess.TimeoutExpired:
        return [], "timeout"
    except (
        OSError,
        ValueError,
        KeyError,
        TypeError,
        AttributeError,
        subprocess.SubprocessError,
    ):
        return [], "error"


PROVIDERS = {
    "utm": lambda: machines("utmctl"),
    "parallels": lambda: machines("prlctl"),
    "virtualbox": virtualbox,
    "ios-device": ios,
    "ios-simulator": simulators,
    "adb": android,
    "avd": None,
}


def discover(kind):
    keys = (
        list(PROVIDERS)
        if kind == "all"
        else (["adb"] if kind.startswith("android-") else [kind])
    )
    resources, ids, checks = {}, {}, {}
    active_avds = set()
    with ThreadPoolExecutor(max_workers=7) as executor:
        for key, (rows, check) in zip(keys, executor.map(probe_tool, keys)):
            checks[key] = check
            for category, uid, name, state, ok in rows:
                if not uid or not isinstance(uid, str) or kind not in ("all", category):
                    continue
                if key == "adb" and category == "android-emulator":
                    active_avds.add(name)
                if key == "avd":
                    if name in active_avds:
                        continue
                    if checks.get("adb") != "ok":
                        state = "unknown"
                identity = uid
                if category == "android-emulator" and ok:
                    identity += "/" + str(name)
                alias = (
                    category + "-" + hashlib.sha256(identity.encode()).hexdigest()[:12]
                )
                # Avoid exposing endpoint-like names or control codes.
                label = re.sub(r"[^\w .()+-]", "_", str(name))[:90]
                if uid in str(name) or re.search(r"\d+\.\d+\.\d+\.\d+|:.*:", str(name)):
                    label = category
                resources[alias] = dict(
                    kind=category, name=label, state=state, ready=ok
                )
                if ok:
                    ids[alias] = uid
    return resources, ids, checks


def cpu_usage():
    import ctypes

    def sample():
        idle, kernel, user = (ctypes.c_ulonglong() for _ in range(3))
        if not ctypes.windll.kernel32.GetSystemTimes(
            ctypes.byref(idle), ctypes.byref(kernel), ctypes.byref(user)
        ):
            raise ctypes.WinError()
        return idle.value, kernel.value + user.value

    before, total = sample()
    time.sleep(0.3)
    after, end = sample()
    return 1 - (after - before) / (end - total) if end > total else 1.0


def acquire(lock, exclusive):
    if os.name == "nt":
        import msvcrt

        lock.seek(0)
        try:
            msvcrt.locking(lock.fileno(), msvcrt.LK_NBLCK, 1)
        except PermissionError:
            return False
    else:
        import fcntl

        mode = fcntl.LOCK_EX if exclusive else fcntl.LOCK_SH
        try:
            fcntl.flock(lock, mode | fcntl.LOCK_NB)
        except BlockingIOError:
            return False
    return True


def status(limit):
    cores = os.cpu_count() or 1
    limit = limit or (0.9 if os.name == "nt" else 1.0)
    load = {} if os.name == "nt" else {"load1": os.getloadavg()[0]}
    ratio = cpu_usage() if os.name == "nt" else load["load1"] / cores
    return {
        "gui": desktop(),
        "tags": [
            tool
            for tool in (
                "go",
                "docker",
                "bun",
                "node",
                "java",
                "adb",
                "xcodebuild",
                "cargo",
                "flutter",
            )
            if shutil.which(tool)
        ],
        "os": platform.system().lower(),
        "arch": platform.machine(),
        "cores": cores,
        **load,
        "python_version": platform.python_version(),
        "max_load": limit,
        "ratio": ratio,
        "state": "ready" if ratio < limit else "loaded",
    }


def unpack(archive, root):
    # The controller sends regular files only. Never materialize tar links,
    # device nodes or paths outside the new empty source directory.
    for entry in archive:
        path = Path(entry.name)
        if (
            not entry.isfile()
            or path.anchor
            or ".." in path.parts
            or (
                os.name == "nt"
                and (
                    ":" in entry.name
                    or any(
                        os.path.isreserved(part)
                        if hasattr(os.path, "isreserved")
                        else Path(part).is_reserved()
                        for part in path.parts
                    )
                )
            )
        ):
            sys.exit("Invalid source member")
        dest = root / path
        dest.parent.mkdir(parents=True, exist_ok=True)
        with archive.extractfile(entry) as src, dest.open("xb") as dst:
            shutil.copyfileobj(src, dst)
        if os.name != "nt":
            dest.chmod(entry.mode & 0o777)


def execute(job, lock):
    with tempfile.TemporaryDirectory(prefix="unic-pool-") as directory:
        root = Path(directory)
        source = root / "source"
        source.mkdir()
        output = root / "output"
        output.mkdir()
        with tempfile.TemporaryFile(dir=root) as upload:
            digest = hashlib.sha256()
            while chunk := sys.stdin.buffer.read(1024 * 1024):
                digest.update(chunk)
                upload.write(chunk)
            if digest.hexdigest() != job["digest"]:
                sys.exit("Incomplete source snapshot")
            upload.seek(0)
            with tarfile.open(fileobj=upload) as archive:
                unpack(archive, source)
        target = job["env"].get("UNIC_POOL_RESOURCE")
        if target:
            kind = job["env"]["UNIC_POOL_KIND"]
            _, ids, _ = discover(kind)
            if target not in ids:
                print("declined")
                return 0
            job["env"]["UNIC_POOL_ID"] = ids[target]
            if kind.startswith("android-"):
                job["env"]["ANDROID_SERIAL"] = ids[target]
        if status(job["limit"])["state"] != "ready":
            print("declined")
            return 0
        print("ready", flush=True)
        env = dict(os.environ)
        for key in list(env):
            if key.startswith("UNIC_POOL_") or key in (
                "GIT_DIR",
                "GIT_WORK_TREE",
                "GIT_INDEX_FILE",
                "ANDROID_SERIAL",
            ):
                del env[key]
        env.update(job["env"], UNIC_POOL_OUT=str(output))
        result = subprocess.run(
            job["argv"],
            cwd=source,
            env=env,
            stdin=subprocess.DEVNULL,
            stdout=sys.stderr if job["collect"] else None,
            pass_fds=() if os.name == "nt" else (lock.fileno(),),
        )
        if job["collect"]:
            with tarfile.open(fileobj=sys.stdout.buffer, mode="w|") as archive:
                archive.add(output, arcname=".")
        return result.returncode if result.returncode >= 0 else 128 - result.returncode


def main():
    setup_path()
    job = json.loads(sys.stdin.buffer.readline())
    directory = Path.home() / ".unic-pool"
    directory.mkdir(mode=0o700, exist_ok=True)
    with (directory / "host.lock").open("a") as lock:
        info = status(job["limit"])
        if not acquire(lock, "argv" in job or job.get("reserve")):
            info["state"] = "busy"
        if job.get("reserve"):
            if info["state"] != "ready" or info["os"] != "windows":
                print("declined")
                return 75
            print("reserved", flush=True)
            sys.stdin.buffer.read(1)
            return 0
        if "argv" not in job:
            lock.close()
            if job["kind"]:
                resources, _, checks = discover(job["kind"])
                for item in resources.values():
                    item["ready"] &= info["state"] == "ready"
                info.update(resources=resources, checks=checks)
            print(json.dumps(info))
            return 0
        if (
            (job["gui"] is not None and job["gui"] != info["gui"])
            or not set(job["tags"]) <= set(info["tags"])
            or info["state"] != "ready"
            or (info["os"], info["arch"]) != tuple(job["platform"])
        ):
            print("declined")
            return 0
        return execute(job, lock)


sys.exit(main())
