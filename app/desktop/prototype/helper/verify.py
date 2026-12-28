"""Exercise only an isolated macOS build. Requires an authorized desktop or the macOS CI check."""

import argparse
import ctypes as C
import hashlib
import json
import math
import os
from pathlib import Path
import plistlib
import signal
import shutil
import statistics
import struct
import subprocess
import tempfile
import time
from urllib.parse import quote


BASE_CONFIG = """[telemetry]
enabled = false
[sync]
enabled = false
automatic = false
files = false
[sync.directories]
automatic = false
[sync.relay]
enabled = false
[history]
auto_cleanup = false
[desktop]
mode = "normal"
language = "en"
launch_at_login = false
start_in_background = true
quick_panel_shortcut = ""
quick_panel_double_tap = ""
[desktop.shortcuts]
"global.toggleQuickPanel" = []
"global.toggleFloatingStack" = []
"global.showFavoritePanel" = []
"global.showMainWindow" = []
[desktop.notifications]
enabled = false
"""

BINDING = "super+ctrl+alt+shift+9"
CONFIGURED = BASE_CONFIG.replace(
    '"global.toggleQuickPanel" = []', '"global.toggleQuickPanel" = ["' + BINDING + '"]'
).replace(
    "[desktop.notifications]\nenabled = false",
    "[desktop.notifications]\nenabled = true",
)
LOCAL_METRICS = CONFIGURED.replace(
    "[telemetry]\nenabled = false",
    """[telemetry]
enabled = true
endpoint = ""
[telemetry.logs]
enabled = false
[telemetry.metrics]
enabled = true
[telemetry.analytics]
enabled = false
[telemetry.traces]
enabled = false""",
)
STACK_CONFIG = BASE_CONFIG.replace(
    "[desktop.notifications]",
    """\
"stack.prev" = []
"stack.next" = []
"stack.paste" = []
"stack.exit" = []
[desktop.stack]
intercept_paste = false
[desktop.notifications]""",
)
CUE_CONFIG = (
    BASE_CONFIG
    + """
[desktop.cue]
enabled = true
duration_ms = 12000
shortcut = ""
"""
)


LIB = C.CDLL("/usr/lib/libproc.dylib", use_errno=True)


def require(ok, reason):
    if not ok:
        raise RuntimeError(reason)


def sha(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def read(pid):
    # rusage_info_v4 in the macOS SDK. ri_uuid occupies the first 16 bytes.
    buf = C.create_string_buffer(1024)
    if LIB.proc_pid_rusage(pid, 4, C.byref(buf)) != 0:
        raise ProcessLookupError(pid)
    x = struct.unpack_from("=34Q", buf, 16)
    return dict(
        start=x[8],
        rss=x[6],
        footprint=x[7],
        peak=x[28],
        cpu=x[0] + x[1],
        wakes=x[2],
        interrupt=x[3],
    )


def summarize(rows):
    tail = rows[-60:]
    scale = (C.c_uint32 * 2)()
    require(C.CDLL(None).mach_timebase_info(scale) == 0, "missing Mach timebase")
    duration = tail[-1]["offset"] - tail[0]["offset"]

    def role(key):
        last = tail[-1][key]
        cpu_ns = (last["cpu"] - tail[0][key]["cpu"]) * scale[0] / scale[1]
        footprint = sorted(row[key]["footprint"] for row in tail)
        return dict(
            median_bytes=statistics.median(footprint),
            p95_bytes=footprint[math.ceil(len(footprint) * 0.95) - 1],
            lifetime_peak_bytes=last["peak"],
            rss_median_bytes=statistics.median(row[key]["rss"] for row in tail),
            cpu_percent_core=cpu_ns / (duration * 1e7) if duration else None,
            idle_wakeups=last["wakes"] - tail[0][key]["wakes"],
        )

    return dict(
        samples=len(tail),
        duration_s=duration,
        timebase=list(scale),
        helper=role("h"),
        daemon=role("d"),
        joint_median_bytes=statistics.median(row["total"] for row in tail),
        max_gap_s=max(
            (b["offset"] - a["offset"] for a, b in zip(rows, rows[1:])), default=0
        ),
    )


def image(pid):
    buf = C.create_string_buffer(4096)
    if LIB.proc_pidpath(pid, buf, len(buf)) <= 0:
        raise ProcessLookupError(pid)
    return Path(os.fsdecode(buf.value)).resolve()


def alive(instance):
    try:
        return read(instance[0])["start"] == instance[1]
    except ProcessLookupError:
        return False


def seq():
    return int(
        subprocess.check_output(
            [
                "/usr/bin/osascript",
                "-l",
                "JavaScript",
                "-e",
                'ObjC.import("AppKit"); $.NSPasteboard.generalPasteboard.changeCount',
            ],
            text=True,
        )
    )


def wait(fn, timeout=16):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        result = fn()
        if result:
            return result
        time.sleep(0.08)
    raise RuntimeError("deadline exceeded")


def validate(bundle):
    require(bundle.suffix == ".app" and bundle.is_dir(), "missing bundle")
    info = plistlib.loads((bundle / "Contents/Info.plist").read_bytes())
    require(
        info["CFBundleIdentifier"].startswith("org.uniclipboard.prototype."),
        "use a prototype bundle",
    )
    subprocess.run(
        ["/usr/bin/codesign", "--verify", "--strict", "--deep", bundle], check=True
    )
    bin_dir = bundle / "Contents/MacOS"
    tags = subprocess.check_output(
        ["go", "version", "-m", bin_dir / "unicd"], text=True
    )
    require(
        "-tags=unic_e2e" in tags,
        "refusing to launch a daemon without named pasteboard support",
    )
    return {p.name: sha(p) for p in sorted(bin_dir.iterdir()) if p.is_file()}


class Session:
    def __init__(self, bundle, t, record, config=BASE_CONFIG):
        self.t = t
        self.home = t / "p"
        u = t / "user"
        self.home.mkdir(mode=0o700)
        u.mkdir(mode=0o700)
        for k in ("config", "cache", "data", "roaming", "local", "Downloads"):
            (u / k).mkdir()
        self.bin = bundle / "Contents/MacOS"
        self.desktop = self.bin / "unic-desktop"
        self.helper = self.bin / "unic-helper"
        if not self.helper.exists():
            self.helper = self.desktop
        self.socket = str(self.home / "s.sock")
        self.env = {
            k: v
            for k, v in os.environ.items()
            if k
            in [
                "PATH",
                "LANG",
                "LC_ALL",
                "TERM",
                "USER",
                "LOGNAME",
                "SHELL",
                "__CF_USER_TEXT_ENCODING",
            ]
        }
        self.env.update(
            HOME=str(u),
            USERPROFILE=str(u),
            APPDATA=str(u / "roaming"),
            LOCALAPPDATA=str(u / "local"),
            XDG_CONFIG_HOME=str(u / "config"),
            XDG_DATA_HOME=str(u / "data"),
            XDG_CACHE_HOME=str(u / "cache"),
            UNIC_HOME=str(self.home),
            UNIC_SOCK=self.socket,
            UNIC_DESKTOP_PROFILE_KIND="custom",
            UNIC_TELEMETRY_ENABLED="false",
            UNIC_RENDEZVOUS_URL="http://127.0.0.1:1",
            UNIC_E2E_NAMED_PASTEBOARD="org.uniclipboard.e2e.prototype." + t.name,
            TMPDIR="/private/tmp",
        )
        self.r = record
        self.started = time.monotonic()
        self.r.update(events=[], input=hashlib.sha256(config.encode()).hexdigest())
        if config == LOCAL_METRICS:
            self.env.pop("UNIC_TELEMETRY_ENABLED")
        self.managed = {}
        self.child = None
        self.named = False
        (self.home / "config.toml").write_text(config)
        (self.home / "desktop-login.json").write_text('{"requested":false}\n')

    def event(self, action):
        self.r["events"].append(
            dict(action=action, ms=round(1000 * (time.monotonic() - self.started), 1))
        )

    def command(self, argv, check=True, timeout=30):
        proc = subprocess.run(argv, env=self.env, timeout=timeout, capture_output=True)
        if check and proc.returncode != 0:
            self.r["command"] = dict(
                image=Path(argv[0]).name,
                code=proc.returncode,
                stderr_sha256=hashlib.sha256(proc.stderr).hexdigest(),
            )
            for key in (
                b"invalid desktop role installation",
                b"setup is required",
                b"unavailable",
                b"executable mismatch",
                b"identity mismatch",
                b"already running",
                b"deadline exceeded",
                b"permission denied",
                b"service is starting",
            ):
                if key in proc.stderr:
                    self.r["command"]["category"] = key.decode()
            raise RuntimeError("command failed")
        return proc

    def role(self, verb, name="helper", payload=None, check=True):
        cmd = [self.desktop, "--role", name, "--command", verb]
        if payload is not None:
            cmd.extend(["--payload", json.dumps(payload)])
        proc = self.command(cmd, check)
        if proc.returncode:
            return None
        return json.loads(proc.stdout or b"null")

    def rejected(self, verb, reason, payload=None):
        cmd = [self.desktop, "--role", "helper", "--command", verb]
        if payload is not None:
            cmd.extend(["--payload", json.dumps(payload)])
        proc = self.command(cmd, False)
        require(
            proc.returncode != 0 and reason.encode() in proc.stderr,
            "wrong rejection for " + verb,
        )

    def service(self):
        proc = self.command(
            [
                "/usr/bin/curl",
                "-q",
                "--silent",
                "--max-time",
                "2",
                "--unix-socket",
                self.socket,
                "http://localhost/v1/service",
            ],
            False,
            4,
        )
        if proc.returncode or not proc.stdout:
            return {}
        state = json.loads(proc.stdout)
        require(state["directory"] == str(self.home), "foreign service")
        return state

    def instance(self, pid, path):
        require(pid > 1 and image(pid) == path, "unexpected live image")
        obj = (pid, read(pid)["start"])
        self.managed[obj] = path
        return obj

    def probe(self, role="helper"):
        state = self.role("probe", role)
        target = self.helper if role in ("tray", "helper") else self.desktop
        require(state["profile"] == str(self.home), "profile mismatch")
        require(Path(state["binary_path"]) == target, "wrong role image")
        require(
            state["binary_sha256"] == self.r["images"][target.name], "digest mismatch"
        )
        return self.instance(state["pid"], target)

    def setup(self):
        self.event("prepare")
        dataset = self.r.get("dataset", "empty")
        if dataset != "empty":
            self.seed(dataset)
            return
        self.command([self.bin / "unic", "migrate", "--initialize-empty", "--json"])
        (self.home / "desktop-setup.json").write_text('{"complete":true}\n')

    def seed(self, dataset):
        # Use the repository corpus and its own commit-count and shutdown
        # checks. Restore the requested shortcut and notification policy.
        tool = self.t / "unic-bench"
        subprocess.run(
            [
                "go",
                "build",
                "-buildvcs=false",
                "-o",
                tool,
                "./tools/bench/cmd/unic-bench",
            ],
            check=True,
        )
        config = (self.home / "config.toml").read_text()
        report = json.loads(
            self.command(
                [
                    tool,
                    "seed",
                    "--preset",
                    dataset,
                    "--out",
                    self.t / "corpus",
                    "--profile",
                    self.home,
                    "--unic",
                    self.bin / "unic",
                    "--unicd",
                    self.bin / "unicd",
                    "--json",
                ],
                timeout=600,
            ).stdout
        )
        result = report["seed_result"]
        require(
            result["daemon_stopped"] and result["history_count"] > 0, "incomplete seed"
        )
        self.r["history_count"] = result["history_count"]
        self.r["corpus_sha256"] = report["manifest"]["manifest_sha256"]
        self.configure(config)
        self.event("seeded")

    def launch(self, first_copy=False):
        self.event("launch")
        start = time.monotonic()
        self.command([self.desktop, "--background"], timeout=50)
        self.r["ready_ms"] = round(1000 * (time.monotonic() - start), 2)
        if first_copy:
            # Role probes hide an event subscription race on cold startup.
            self.event("private-copy")
            self.named_copy()
        self.h = self.probe()
        self.ready(prewarming=first_copy)

    def alias(self):
        self.event("explicit-tray-alias")
        self.child = subprocess.Popen(
            [self.desktop, "--role", "tray", "--background"],
            env=self.env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        wait(lambda: (self.role("status", check=False) or {}).get("ready"))
        self.h = self.probe()
        require(self.h[0] == self.child.pid, "extra resident launcher")
        self.ready()

    def ready(self, prewarming=False):
        self.event("service")
        s = self.service()
        self.service_id = s["id"]
        self.d = self.instance(s["pid"], self.bin / "unicd")
        state = self.role("status")
        require(
            state["ready"]
            and not state.get("clipboard_unavailable")
            and state["service_pid"] == s["pid"],
            "role not ready",
        )
        self.r.update(
            helper=self.h,
            daemon=self.d,
            mode=s["mode"],
            shortcut=bool(state["shortcut"]["effective"]),
        )
        for role in ("gui", "quick-panel", "cue", "stack", "update"):
            if prewarming and role == "quick-panel":
                continue
            require(not self.role("probe", role, check=False), "unexpected view")
        self.event("ready")

    def close(self):
        self.event("quit")
        self.role("quit")
        if self.child and self.child.pid == self.h[0]:
            self.child.wait(timeout=10)
        wait(lambda: not alive(self.h))
        if self.r["mode"] == "desktop":
            wait(lambda: not alive(self.d))
        else:
            require(self.service().get("id") == self.service_id, "borrowed daemon lost")
        self.event("shutdown-confirmed")

    def cleanup(self):
        # The private socket is the only source for an unobserved daemon.
        if Path(self.socket).exists():
            s = self.service()
            if s:
                self.instance(s["pid"], self.bin / "unicd")
        if (self.home / "desktop-runtime").exists():
            for role in ("helper", "gui", "quick-panel", "cue", "stack", "update"):
                if self.role("probe", role, check=False):
                    self.probe(role)
                    self.role("quit", role, check=False)
        for obj, path in self.managed.items():
            if alive(obj) and image(obj[0]) == path:
                os.kill(obj[0], signal.SIGTERM)
        if self.child:
            self.child.wait(timeout=12)
        wait(lambda: not any(alive(obj) for obj in self.managed), 15)
        if self.named:
            self.named_copy(release=True)
        for log in (self.home / "desktop-runtime").glob("*.log"):
            with log.open("rb") as f:
                for line in f:
                    require(
                        not line.startswith(
                            (b"WARNING: DATA RACE", b"panic:", b"fatal error:")
                        ),
                        "runtime failure in " + log.name,
                    )

    def sample(self, seconds):
        rows = self.r["series"] = []
        start = time.monotonic()
        for i in range(seconds):
            time.sleep(max(0, start + i - time.monotonic()))
            h, d = read(self.h[0]), read(self.d[0])
            require(
                (h["start"], d["start"]) == (self.h[1], self.d[1]), "process changed"
            )
            rows.append(
                dict(
                    offset=round(time.monotonic() - start, 3),
                    h=h,
                    d=d,
                    total=h["footprint"] + d["footprint"],
                )
            )
        self.r["steady"] = summarize(rows)
        self.r["last_median"] = self.r["steady"]["helper"]["median_bytes"]

    def check_local_metrics(self):
        proc = self.command(
            [
                "/usr/bin/curl",
                "-q",
                "-fsS",
                "--max-time",
                "2",
                "--unix-socket",
                self.socket,
                "http://localhost/v1/diagnostics/telemetry",
            ]
        )
        state = json.loads(proc.stdout)
        require(
            state["configured_enabled"]
            and not state["credential_configured"]
            and state["metrics"]["requested_enabled"]
            and state["metrics"]["last_error_code"] == "not_configured",
            "expected local resource reporting with no exporter",
        )
        self.r["local_metrics"] = True

    def independent(self):
        self.event("standalone")
        self.child = subprocess.Popen(
            [self.bin / "unicd"],
            env=self.env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        wait(lambda: self.service().get("pid") == self.child.pid)
        self.d = self.instance(self.child.pid, self.bin / "unicd")

    def admission(self):
        self.event("uninitialized")
        env = dict(self.env, UNIC_DESKTOP_LAUNCHER_STARTUP="1")
        self.child = subprocess.Popen(
            [self.desktop, "--role", "tray", "--background"],
            env=env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        wait(lambda: self.role("probe", check=False))
        self.h = self.probe()
        require(self.h[0] == self.child.pid, "launcher did not exec")
        state = self.role("status")
        require(
            state.get("paused") and state["setup_required"] and not state["ready"],
            "premature admission",
        )
        self.rejected("start-runtime", "setup is required")
        require(not self.service(), "service before setup")
        self.event("complete-setup")
        self.role("start-runtime", payload="finish-setup")
        self.ready()
        old = self.d
        self.event("pause")
        self.role("pause-runtime")
        wait(lambda: not alive(old))
        state = self.role("status")
        require(
            state.get("paused") and state["setup_required"] and not state["ready"],
            "migration not pending",
        )
        self.rejected("start-runtime", "setup is required")
        self.event("resume")
        self.role("start-runtime", payload="skip-migration")
        self.ready()
        require(self.d != old and self.h == self.probe(), "wrong recovery generation")

    def supervise(self):
        self.event("owned-service-stop")
        old, generation = self.d, self.service_id
        require(
            self.r["mode"] == "desktop"
            and alive(old)
            and image(old[0]) == self.bin / "unicd"
            and self.service().get("id") == generation,
            "unexpected service identity",
        )
        os.kill(old[0], signal.SIGTERM)
        wait(lambda: not alive(old))
        wait(lambda: self.service().get("pid") not in (None, old[0]), 40)
        wait(lambda: self.role("status").get("ready"))
        self.ready()
        require(
            self.d != old
            and self.service_id != generation
            and self.r["mode"] == "desktop",
            "failed to replace stopped daemon",
        )
        self.event("recovered")

    def configure(self, text):
        p = self.home / "config.new"
        p.write_text(text)
        p.replace(self.home / "config.toml")

    def shortcuts(self):
        self.event("hot-reload")
        binding = BINDING
        pref = BASE_CONFIG.replace(
            '"global.toggleQuickPanel" = []',
            '"global.toggleQuickPanel" = ["' + binding + '"]',
        )
        self.configure(
            pref.replace('language = "en"', 'language = "ja"\ntray_icon = "glyph"')
        )
        state = wait(lambda: self.role("status")["shortcut"].get("requested"))
        require(state == binding, "wrong binding")
        status = self.role("retry-shortcut")
        require(
            status["effective"] == binding and not status["error"],
            "binding registration failed",
        )
        self.event("registered")
        self.configure(BASE_CONFIG)
        wait(lambda: not self.role("status")["shortcut"]["requested"])
        require(
            not self.role("retry-shortcut")["effective"], "binding still registered"
        )
        self.event("released")

    def lightweight(self, window=False):
        self.event("lightweight")
        if window:
            self.role("open-gui", payload="main")
            gui = self.view("gui")
            self.visible("gui")
        self.configure(BASE_CONFIG.replace('mode = "normal"', 'mode = "lightweight"'))
        if window:
            self.role("close", "gui")
            wait(lambda: not alive(gui))
        else:
            self.role("gui-closed")
        wait(lambda: not alive(self.h))
        wait(lambda: self.service().get("mode") == "standalone")
        require(
            self.service()["id"] == self.service_id and alive(self.d),
            "service changed on detach",
        )
        self.command([self.desktop, "--background"])
        require(
            not self.role("probe", check=False)
            and self.service()["id"] == self.service_id,
            "lightweight brought back helper",
        )
        self.event("detached")

    def view(self, name):
        wait(lambda: self.role("probe", name, check=False))
        obj = self.probe(name)
        if name in ("quick-panel", "gui"):
            wait(lambda: self.role("status", name)["ready"])
        self.r.setdefault("views", {})[name] = obj
        return obj

    def visible(self, role):
        wait(lambda: self.role("status", role)["visible"])

    def windows(self):
        self.event("open-main")
        self.role("open-gui", payload="main")
        gui = self.view("gui")
        self.visible("gui")
        self.event("open-settings")
        self.role("open-gui", payload="settings:notifications")
        require(self.probe("gui") == gui, "settings started another GUI")
        self.role("close", "gui")
        wait(lambda: not alive(gui))
        self.event("closed-main")
        self.role("open-quick-panel")
        panel = self.view("quick-panel")
        self.visible("quick-panel")
        self.event("open-panel")
        self.command([self.desktop, "--quick-panel-favorites"])
        require(self.probe("quick-panel") == panel, "favorites did not reuse panel")
        self.role("close", "quick-panel")
        wait(lambda: not self.role("status", "quick-panel")["visible"])
        self.event("close-panel")
        self.role("quit", "quick-panel")
        wait(lambda: not alive(panel))

    def standalone_panel(self):
        self.independent()
        self.event("public-panel")
        self.command([self.desktop, "--quick-panel"])
        panel = self.view("quick-panel")
        self.visible("quick-panel")
        require(
            not self.role("probe", check=False)
            and not self.role("probe", "gui", check=False),
            "standalone panel created a host",
        )
        self.role("quit", "quick-panel")
        wait(lambda: not alive(panel))
        require(
            self.service().get("pid") == self.child.pid,
            "standalone panel replaced service",
        )
        self.event("retired-panel")

    def restart(self):
        self.event("foreground-reopen")
        self.command([self.desktop])
        first = self.view("gui")
        self.visible("gui")
        old, generation = self.d, self.service_id
        self.event("restart-gui")
        self.role("restart-gui", payload="settings:notifications")
        wait(lambda: not alive(first))
        second = self.view("gui")
        self.visible("gui")
        require(
            second != first and alive(old) and self.service()["id"] == generation,
            "GUI restart lost service ownership",
        )
        self.event("restart-service")
        self.role("restart", payload="main")
        wait(lambda: not alive(second) and not alive(old))
        third = self.view("gui")
        self.visible("gui")
        require(third != second and self.probe() == self.h, "unexpected restart owner")
        self.role("close", "gui")
        wait(lambda: not alive(third))
        self.ready()
        require(
            self.d != old
            and self.service_id != generation
            and self.r["mode"] == "desktop",
            "missing replacement service",
        )
        self.event("copy-after-restart")
        self.named_copy()
        panel = self.view("quick-panel")
        require(not self.role("status", "quick-panel")["visible"], "visible prewarm")
        self.role("quit", "quick-panel")
        wait(lambda: not alive(panel))
        self.event("recovered-event-stream")

    def cue_post(self, path, payload):
        proc = self.command(
            [
                "/usr/bin/curl",
                "-q",
                "--silent",
                "--fail",
                "--max-time",
                "4",
                "--unix-socket",
                self.socket,
                "--json",
                json.dumps(payload),
                "http://localhost/v1/" + path,
            ]
        )
        return json.loads(proc.stdout)

    def publish_cue(self, title):
        self.event("cue-publish")
        response = self.cue_post(
            "dev/cue",
            {
                "text": "Synthetic Cue",
                "actions": [
                    {
                        "key": "prototype.inspect",
                        "kind": "plugin_action",
                        "title": title,
                        "icon": "info",
                    }
                ],
            },
        )
        cue_id = response["slot"]["cue_id"]
        require(cue_id, "no active Cue")
        return cue_id

    def dismiss_cue(self, cue_id):
        path = "cue/" + quote(cue_id, safe="") + "/dismiss"
        require(self.cue_post(path, {})["ok"], "dismiss failed")

    def cue_handoff(self):
        # An independent service can have an active standalone window
        # before the first Helper takes the profile lock.
        self.independent()
        service_id = self.service()["id"]
        cue_id = self.publish_cue("Inspect")
        child = subprocess.Popen(
            [self.desktop, "--cue"],
            env=self.env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        try:
            window = self.view("cue")
            require(window[0] == child.pid, "unexpected standalone Cue")
            wait(lambda: self.role("status", "cue").get("cue_id") == cue_id, 5)
            self.command([self.desktop, "--background"], timeout=50)
            require(child.wait(timeout=6) == 0, "standalone Cue failed to yield")
            self.h = self.probe()
            self.ready()
            require(self.service_id == service_id, "handoff replaced service")
            wait(lambda: self.role("cue-status").get("cue_id") == cue_id, 5)
            self.dismiss_cue(cue_id)
            wait(lambda: not self.role("cue-status")["visible"], 5)
            self.event("cue-handoff-complete")
            self.close()
        finally:
            if child.poll() is None:
                child.terminate()
                child.wait(timeout=6)

    def cue(self, control):
        def observe(window=None):
            data = {}
            roles = [("helper", self.h), ("unicd", self.d)]
            if window:
                roles.append(("cue", window))
            for role, identity in roles:
                reading = read(identity[0])
                require(reading["start"] == identity[1], "replaced " + role)
                data[role] = reading["footprint"]
            data["total"] = sum(data.values())
            return data

        def interval():
            time.sleep(20)
            samples = []
            for _ in range(10):
                samples.append(observe())
                time.sleep(0.5)
            return samples

        def status():
            if control:
                return self.role("status", "cue")
            return self.role("cue-status")

        def presented(cue_id):
            def poll():
                state = status()
                if state.get("cue_id") == cue_id and (control or state.get("visible")):
                    return state
                return None

            frame = wait(poll, 5)
            self.event("cue-visible")
            if not control:
                require(not self.role("probe", "cue", check=False), "extra Cue process")
            require(self.probe() == self.h, "Cue replaced Helper")
            return frame.get("event_to_frame_us")

        if not control:
            require(not status()["visible"], "unexpected startup surface")
        self.r["cue_before"] = interval()
        runs = self.r["cue_frames"] = []
        for number in range(6):
            cue_id = self.publish_cue("Inspect")
            window = self.view("cue") if control else None
            row = dict(open_us=presented(cue_id), displayed=observe(window))
            runs.append(row)
            if number == 0:
                self.command([self.desktop, "--cue"])
                require(status().get("cue_id") == cue_id, "explicit refresh lost Cue")
                if control:
                    require(self.probe("cue") == window, "duplicate standalone Cue")
                else:
                    require(not self.role("probe", "cue", check=False), "duplicate Cue")
                old = cue_id
                cue_id = self.publish_cue("Preview")
                require(old != cue_id, "slot did not change")
                row["replace_us"] = presented(cue_id)
                self.dismiss_cue(old)
                require(status().get("cue_id") == cue_id, "stale clear hid replacement")
            self.dismiss_cue(cue_id)
            if control:
                wait(lambda: not alive(window), 5)
            else:
                wait(lambda: not status()["visible"], 5)
            require(not self.role("probe", "cue", check=False), "residual Cue")
            self.event("cue-dismissed")
            row["closed"] = observe()
        self.r["cue_after"] = interval()
        require(self.probe() == self.h, "Helper generation changed")
        if not control:
            # Keep first display, replacements and later opens distinguishable.
            times = [r["open_us"] for r in runs] + [runs[0]["replace_us"]]
            self.r["cue_latency"] = {
                "target_us_exclusive": 16000,
                "unmatched": sum(not t for t in times),
                "over_target": sum(t is not None and t >= 16000 for t in times),
                "met": all(t is not None and 0 < t < 16000 for t in times),
            }
            require(all(times), "missing event or native frame")

    def stack(self):
        self.event("collect")
        self.command([self.desktop, "--stack"])
        require(self.role("stack-status")["active"], "stack not active")
        obj = self.view("stack")
        self.event("exit-collection")
        self.role("stack-exit")
        wait(lambda: not self.role("stack-status")["active"])
        wait(lambda: not alive(obj))
        self.event("retired-stack")

    def named_copy(self, release=False, serial=1):
        # Only this unique board is writable. Never query the general board contents.
        name = self.env["UNIC_E2E_NAMED_PASTEBOARD"]
        require(
            name == "org.uniclipboard.e2e.prototype." + self.t.name,
            "not a private board",
        )
        action = (
            "pb.releaseGlobally;"
            if release
            else """
            const text = $("Synthetic item " + argv[1]);
            const type = $.NSPasteboardTypeString;
            pb.clearContents;
            if (!pb.setStringForType(text, type) ||
                !pb.stringForType(type).isEqualToString(text)) {
              throw Error("private board unavailable")
            }
        """
        )
        code = (
            'ObjC.import("AppKit"); function run(argv) { const pb=$.NSPasteboard.pasteboardWithName($(argv[0]));'
            + action
            + "}"
        )
        self.named = True
        self.command(
            ["/usr/bin/osascript", "-l", "JavaScript", "-e", code, name, str(serial)]
        )

    def prewarm(self):
        panel = self.view("quick-panel")
        require(
            not self.role("status", "quick-panel")["visible"],
            "prewarm opened a visible window",
        )
        self.event("prewarmed")
        for stage in ("prewarmed", "warm_idle"):
            if stage == "warm_idle":
                time.sleep(15)
            snapshot = {}
            for name, instance in (
                ("helper", self.h),
                ("service", self.d),
                ("panel", panel),
            ):
                values = read(instance[0])
                require(values["start"] == instance[1], "process changed while warm")
                snapshot[name] = values["footprint"]
            snapshot["total"] = sum(snapshot.values())
            self.r[stage] = snapshot
        self.r["prewarmed_bytes"] = self.r["prewarmed"]["panel"]
        if self.r["case"] == "prewarm":
            self.event("second-private-copy")
            self.named_copy(serial=2)
            renewed = time.monotonic()
            # The first copy expires about 45 seconds from here. The second
            # must keep the original hidden panel alive through that deadline.
            time.sleep(51)
            require(
                self.probe("quick-panel") == panel
                and not self.role("status", "quick-panel")["visible"],
                "second copy did not renew the original hidden panel",
            )
            self.event("same-panel-renewed")
            wait(lambda: not alive(panel), 26)
            self.r["seconds_after_second_copy"] = time.monotonic() - renewed
        else:
            wait(lambda: not alive(panel), 77)
        require(
            not self.role("probe", "quick-panel", check=False),
            "another panel survived retirement",
        )
        self.event("idle-retirement")

    def incomplete(self):
        # Work on copies only. The supplied app and receipt stay intact.
        self.event("incomplete-pair")
        bundle = self.bin.parent.parent
        tmp = self.t / bundle.name
        binary = tmp / "Contents/MacOS/unic-desktop"
        receipt = tmp / "Contents/Resources/unic-desktop.roles"
        shutil.copytree(bundle, tmp, symlinks=True)
        receipt.unlink()

        def refuses():
            proc = self.command(
                [binary, "--role", "helper", "--command", "probe"], False
            )
            require(
                proc.returncode != 0
                and b"invalid desktop role installation" in proc.stderr,
                "incomplete pair was not rejected",
            )

        refuses()
        self.event("wrong-receipt")
        receipt.write_bytes(bytes(64))
        refuses()
        self.event("missing-companion")
        shutil.copyfile(bundle / "Contents/Resources/unic-desktop.roles", receipt)
        companion = binary.with_name("unic-helper")
        companion.unlink()
        refuses()
        self.event("wrong-companion")
        shutil.copy2(binary, companion)
        refuses()
        companion.unlink()
        self.event("link-in-place-of-companion")
        companion.symlink_to(self.helper)
        refuses()
        require(not self.service(), "unexpected service")
        self.event("incomplete-rejected")

    def scenario(self, case, seconds):
        if case == "incomplete":
            self.incomplete()
            return
        if case == "standalone-panel":
            self.setup()
            self.standalone_panel()
            return
        if case == "admission":
            self.admission()
        else:
            if case in ("cue", "cue-control", "cue-handoff"):
                self.env["UNIC_DEV_CUE"] = "1"
            self.setup()
            if case == "cue-handoff":
                self.cue_handoff()
                return
            if case == "borrow":
                self.independent()
            if case == "alias":
                self.alias()
            else:
                self.launch(first_copy=case == "prewarm")
        require(
            self.r["mode"] == ("standalone" if case == "borrow" else "desktop"),
            "wrong ownership",
        )
        if case == "smoke":
            self.event("duplicate")
            self.command([self.desktop, "--background"])
            require(self.probe("tray") == self.h, "duplicate role owner")
            self.event("legacy-launcher")
            alias = self.command(
                [
                    self.bin / "gui-go",
                    "--background-restart",
                    "--role",
                    "tray",
                    "--command",
                    "probe",
                ]
            )
            require(
                json.loads(alias.stdout) == self.role("probe"),
                "legacy launcher reached a different owner",
            )
            status = self.role("status")
            require(
                self.role("update-owner") == status["updates"]["owner"],
                "inconsistent update state",
            )
            if not status["updates"]["supported"]:
                self.rejected("prepare-update", "unsupported")
        elif case == "supervise":
            self.supervise()
        elif case == "borrow":
            self.rejected("pause-runtime", "independent service")
            require(self.role("status")["ready"], "borrow did not recover")
        elif case in ("lightweight", "lightweight-window"):
            self.lightweight(window=case == "lightweight-window")
            return
        elif case == "shortcuts":
            self.shortcuts()
        elif case == "windows":
            self.windows()
        elif case == "restart":
            self.restart()
        elif case in ("cue", "cue-control"):
            self.cue(control=case == "cue-control")
        elif case == "stack":
            self.stack()
        elif case == "prewarm":
            self.prewarm()
        elif case in ("configured", "reporting", "after-use"):
            wait(lambda: self.role("status")["shortcut"]["effective"] == BINDING)
            self.r["shortcut"] = True
            if case == "reporting":
                self.check_local_metrics()
            if case == "after-use":
                self.windows()
                self.event("private-copy")
                self.named_copy()
                self.prewarm()
                require(
                    self.role("status")["shortcut"]["effective"] == BINDING,
                    "lost shortcut after use",
                )
        if seconds:
            self.sample(seconds)
            for view in ("gui", "quick-panel", "cue", "stack", "update"):
                require(
                    not self.role("probe", view, check=False), "view survived workload"
                )
        require(
            self.probe() == self.h and self.service()["id"] == self.service_id,
            "generation drift",
        )
        self.close()


def verify(bundle, case, seconds, dest, dataset="empty"):
    r = dict(
        case=case,
        dataset=dataset,
        images=validate(bundle),
        status="FAIL",
        load=os.getloadavg()[0],
    )
    before = seq()
    try:
        with tempfile.TemporaryDirectory(prefix="hs-", dir="/private/tmp") as tmp:
            config = {
                "configured": CONFIGURED,
                "reporting": LOCAL_METRICS,
                "after-use": CONFIGURED,
                "stack": STACK_CONFIG,
                "cue": CUE_CONFIG,
                "cue-control": CUE_CONFIG,
                "cue-handoff": CUE_CONFIG,
            }.get(case, BASE_CONFIG)
            run = Session(bundle, Path(tmp), r, config)
            try:
                run.scenario(case, seconds)
            finally:
                run.cleanup()
        r["status"] = "PASS"
    finally:
        r["clipboard_counter_unchanged"] = seq() == before
        dest.write_text(json.dumps(r, indent=2) + "\n")
        print(
            case,
            r["status"],
            r.get("events", [])[-1:],
            r.get("last_median"),
            r.get("command", {}),
            r["clipboard_counter_unchanged"],
            flush=True,
        )


CASES = (
    "smoke",
    "alias",
    "borrow",
    "supervise",
    "admission",
    "lightweight",
    "shortcuts",
    "incomplete",
)
VIEWS = (
    "windows",
    "stack",
    "cue",
    "cue-handoff",
    "restart",
    "standalone-panel",
    "lightweight-window",
    "prewarm",
)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("bundle", type=Path)
    parser.add_argument(
        "case",
        choices=[
            *CASES,
            *VIEWS,
            "views",
            "cue-control",
            "memory",
            "configured",
            "reporting",
            "after-use",
            "acceptance",
        ],
    )
    parser.add_argument("--seconds", type=int, default=0)
    parser.add_argument(
        "--dataset", choices=("empty", "standard", "startup-10k"), default="empty"
    )
    parser.add_argument("--report", type=Path, help="single configured benchmark receipt")
    args = parser.parse_args()
    if args.report is not None and (args.case != "configured" or args.dataset != "empty"):
        parser.error("--report requires the empty configured workload")
    ci_gate = (
        args.report is not None
        and os.getenv("GITHUB_ACTIONS") == "true"
        and os.getenv("RUNNER_OS") == "macOS"
        and os.getenv("RUNNER_ARCH") == "ARM64"
    )
    require(
        os.getenv("UNIC_E2E_GUI") == "1" or ci_gate,
        "authorized local desktop (UNIC_E2E_GUI=1) or macOS ARM64 CI gate required",
    )
    if args.seconds < 0:
        parser.error("sampling duration must be nonnegative")
    sampled = args.case in ("memory", "configured", "reporting", "after-use")
    if args.dataset != "empty" and not sampled:
        parser.error("seeded profiles require a memory workload")
    if args.seconds and not sampled:
        parser.error("sampling requires a memory workload")
    if sampled and not args.seconds:
        args.seconds = 105
    if args.report is not None:
        require(
            (args.bundle / "Contents/MacOS/unic-helper").is_file(),
            "the memory gate requires an independent Helper",
        )
        verify(args.bundle.resolve(), args.case, args.seconds, args.report)
        raise SystemExit(0)
    out = Path(os.environ["UNIC_E2E_OUT"])
    if args.case in ("acceptance", "views"):
        failed = []
        for name in CASES if args.case == "acceptance" else VIEWS:
            try:
                verify(args.bundle.resolve(), name, 0, out / (name + ".json"))
            except Exception as e:
                failed.append(name)
                print(
                    name,
                    type(e).__name__,
                    str(e) if type(e) is RuntimeError else "",
                    flush=True,
                )
        require(not failed, "failed cases " + ", ".join(failed))
    else:
        verify(
            args.bundle.resolve(),
            args.case,
            args.seconds,
            out / "result.json",
            args.dataset,
        )
