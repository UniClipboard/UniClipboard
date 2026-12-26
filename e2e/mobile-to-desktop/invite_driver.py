"""Private desktop service and Android test-profile observations."""
import json
import os
from pathlib import Path
import re
import secrets
from types import SimpleNamespace
import time

from runner import Blocked, require
import lan_paste as paste

TAIL, LAN = "builtin.tailcat", "engine:lan"
PRIVATE = "files/unic-v2/invite-e2e"
POINTS = set("""boot initiator responder start add recover duplicate review retired allow reject cancel
                before-seal sealed grant proof-1 proof-2 lost exhausted promoted paused ready""".split())


def network_evidence(condition, token, reply):
    signals = {
        "wifi": {"interface_changed": True, "same_lan": True},
        "no-wan": {"wan_reachable": False, "unicast": True},
        "no-multicast": {"multicast_received": False, "unicast": True},
    }[condition]
    require(reply == dict(token=token, condition=condition, **signals)
            and all(reply[key] is value for key, value in signals.items()), "network measurement failed")


class Trace:
    def __init__(self):
        self.events = []
        self.start = 0

    def begin_restore(self):
        for point in ("review", "allow", "ready"):
            self.once(point)
        self.start = len(self.events)

    def read(self, text):
        rows = []
        for line in text.splitlines():
            stamp, point = line.split()
            require(stamp.isdigit() and point in POINTS, "invalid or timed out test checkpoint")
            rows.append((int(stamp), point))
        require(rows and rows[0][1] == "boot" and rows[:len(self.events)] == self.events,
                "missing or replaced test trace")
        self.events = rows
        for point in ("review", "allow", "reject", "cancel", "paused"):
            require(self.count(point) <= 1, "repeated invitation or decision")
        if self.count("allow"):
            require(self.count("review"), "missing review")
            require(self.names.index("review") < self.names.index("allow"), "unreviewed approval")

    @property
    def names(self):
        return [point for _, point in self.events[self.start:]]

    def count(self, point):
        return self.names.count(point)

    def once(self, point):
        require(self.count(point) == 1, "expected one " + point)
        return self.events[self.start + self.names.index(point)][0]


class Pair:
    """Keep stable handles only in memory. A pending path is never a grant."""
    identity = request = None

    def update(self, status):
        peers, pending = status["peers"], status["pending"]
        require(len(peers) == 1 and len(pending) <= 1, "unexpected peer or review count")
        peer = peers[0]
        paths = {b["instance_id"]: b for b in peer["bindings"]}
        require(len(paths) == len(peer["bindings"]) and TAIL in paths and set(paths) <= {TAIL, LAN},
                "unexpected binding set")
        source = paths[TAIL]
        key = peer["id"], peer["fingerprint"], source["id"], source["revision"]
        require(all(key) and source["state"] == "authorized" and source["sync_enabled"], "invalid source")
        self.source_connected = source["connection"] == "connected"
        if self.identity is None:
            require(not pending and LAN not in paths and source["connection"] == "connected",
                    "require connected Tailcat-only baseline")
            self.identity = key
        require(key == self.identity, "peer or source replaced")
        self.pending = pending[0] if pending else None
        if self.pending:
            p = self.pending
            rid = p.get("lan_request_id")
            require((p["id"], p["fingerprint"]) == key[:2] and p.get("trusted")
                    and p.get("lan_request_automatic") and rid and self.request in (None, rid),
                    "manual, unrelated or superseded request")
            self.request = rid
            require(LAN in paths and paths[LAN]["state"] == "pending", "wrong review path")
        self.lan = paths.get(LAN, {})
        self.granted = self.lan.get("state") == "authorized"
        require(self.granted or self.lan.get("connection") != "connected", "connected before authorization")
        self.connected = bool(self.granted and self.lan["sync_enabled"]
                              and self.lan["connection"] == "connected" and not pending)


class Lab(paste.Lab):
    host = "mac"
    tailcat_only = False

    def board_driver(self):
        return Path(os.environ["INVITE_BOARD"]).resolve()

    def __init__(self, out):
        env = os.environ
        super().__init__(SimpleNamespace(home=Path(env["UNIC_HOME"]), package=env["ANDROID_PACKAGE"],
                                         device=env["ANDROID_DEVICE"], driver=self.board_driver(),
                                         bin=Path(env["INVITE_BIN"]), authorized=True, write_counts=False))
        self.dir = self.home / "invite-e2e"
        self.pair = Pair()
        self.desktop, self.phone = Trace(), Trace()
        self.out = out
        self.report = {"drivers": {name: paste.sha((paste.HERE / name).read_bytes())
                                   for name in ("invite_driver.py", "lan_invite.py", "lan_paste.py")}}

    def save(self):
        self.report[self.host + "_steps"] = [p for _, p in self.desktop.events]
        self.report["android_steps"] = [p for _, p in self.phone.events]
        (self.out / "observations.json").write_text(json.dumps(self.report, indent=2))

    def private(self, action, name):
        return self.shell("run-as", self.app, action, PRIVATE + "/" + name)

    def offered(self):
        self.desktop.read((self.dir / "events").read_text())
        self.phone.read(self.private("cat", "events"))
        return ((self.desktop.count("start") and self.phone.count("responder")) or
                (self.phone.count("start") and self.desktop.count("responder")))

    def prepare(self, mode):
        if not self.dir.is_dir() or self.dir.is_symlink():
            raise Blocked("missing isolated test profile")
        require((self.dir / "armed").read_text().strip() == self.private("cat", "armed") == mode,
                "wrong lab mode")
        require(not (self.dir / "release").exists() and "release" not in
                self.shell("run-as", self.app, "ls", PRIVATE).split(), "stale release gate")
        paste.wait_for(self.offered, "missing negotiated invitation", 50)
        self.a, self.b = (self.desktop, self.phone) if self.desktop.count("start") else (self.phone, self.desktop)
        require("initiator" in self.a.names and "responder" in self.b.names, "missing role evidence")
        for trace in (self.a, self.b):
            trace.once("boot")
            require(set(trace.names) <= {"boot", "initiator", "start", "responder"}, "stale fixture")
        self.report["initiator"] = self.host if self.a is self.desktop else "android"
        self.refresh()
        self.peer = self.pair.identity[0]

    def release(self):
        if self.a is self.desktop:
            (self.dir / "release").touch(exist_ok=False)
        else:
            self.private("touch", "release")

    def refresh(self):
        self.pair.update(self.api("status"))
        self.offered()
        if self.pair.granted or {"sealed", "grant", "promoted", "ready"} & set(self.a.names + self.b.names):
            require(self.desktop.count("allow") == self.phone.count("allow") == 1, "unilateral commitment")

    def ready(self):
        self.refresh()
        if self.tailcat_only:
            require((not self.pair.pending and not self.pair.lan) or
                    (self.pair.pending and self.pair.pending.get("lan_request_restore")
                     and not self.pair.granted), "LAN returned after removal or denial")
            return self.peer if self.pair.source_connected else None
        return self.peer if self.pair.connected else None

    def permission(self):
        state = re.findall(r"android\.permission\.ACCESS_LOCAL_NETWORK: granted=(true|false)",
                           self.shell("dumpsys", "package", self.app))
        if len(state) != 1:
            raise Blocked("no unique Android local network runtime permission")
        return state == ["true"]

    def network(self, condition):
        # Independent lab monitor must reply to this run, never reuse a stale flag.
        token = secrets.token_hex(16)
        (self.out / "probe.json").write_text(json.dumps(dict(condition=condition, token=token)))
        reply = self.out / (token + ".json")
        print("Waiting for lab monitor in", self.out, flush=True)
        end = time.monotonic() + 30
        while not reply.exists():
            if time.monotonic() >= end:
                raise Blocked("isolated network measurement unavailable")
            time.sleep(.3)
        network_evidence(condition, token, json.loads(reply.read_bytes()))
        self.report.setdefault("network", []).append(condition)

    def deliver(self, *, tailcat_only=False):
        self.tailcat_only = tailcat_only
        print("Keep Android history visible and the lab clipboard idle.", flush=True)
        data = secrets.token_hex(16).encode()
        row = {"kind": "text", "to": "android", "paste": False}
        self.expected_generation = self.board("generation")
        paste.exercise(self, row, data, paste.sha(data),
                       expected_route="p2p" if tailcat_only else "lan_direct")
        before = self.snapshot()
        cards = self.cards()
        require(cards, "Android history not visible after paste")
        end = time.monotonic() + 5
        while time.monotonic() < end:
            paste.verify_snapshot(before, self.snapshot())
            time.sleep(.5)
        require(cards == self.cards(), "Android history changed after paste")
        require(self.ready() == self.peer, "lost expected path after delivery")
        self.report["tailcat_delivery" if tailcat_only else "delivery"] = row
