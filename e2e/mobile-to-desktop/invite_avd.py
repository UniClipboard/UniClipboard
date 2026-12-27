"""Headless 0078 protocol subset. Only the controller may supply the isolated link."""
import contextlib
import json
import os
import queue
import re
import secrets
import subprocess
import threading
import time

from invite_driver import Pair, require


class Endpoint:
    def __init__(self, command, config, stack):
        self.pair = Pair()
        self.process = p = subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                            stderr=subprocess.DEVNULL, env=dict(os.environ, UNIC_AVD_WORKER="1"))
        stack.callback(self.close)
        self.responses = queue.Queue()

        def read():
            for line in p.stdout:
                self.responses.put(line)
            self.responses.put(None)

        threading.Thread(target=read, daemon=True).start()
        require(self.exchange(config) == "started", "worker startup")

    def exchange(self, cmd):
        self.process.stdin.write(json.dumps(cmd).encode() + b"\n")
        self.process.stdin.flush()
        while True:
            line = self.responses.get(timeout=25)
            require(line, "worker closed")
            try:
                return json.loads(line)
            except ValueError:
                location = re.search(rb"(\w+_test.go:\d+):", line)
                if location:
                    raise RuntimeError("worker failed at " + location[1].decode()) from None

    def call(self, action, value=""):
        return self.exchange(dict(Action=action, Value=value))

    def close(self):
        self.process.stdin.close()
        try:
            self.process.wait(5)
        except subprocess.TimeoutExpired:
            self.process.kill()
            self.process.wait()

    def refresh(self):
        d = self.call("state")
        d["trusted"] = d["trust"] == "trusted"
        self.pair.update(dict(peers=[d], pending=[d] if d.get("lan_request_id") else []))
        return self.pair


def until(condition):
    deadline = time.monotonic() + 45
    while not condition():
        require(time.monotonic() < deadline, "transition timeout")
        time.sleep(.25)


def observe(seconds, condition):
    deadline = time.monotonic() + seconds
    while True:
        require(condition(), "observation failed")
        if time.monotonic() >= deadline:
            return
        time.sleep(.25)


def scenario(case, commands, configs, result):
    require(case in ("automatic", "approve", "one-vote", "reject", "cancel", "remove-lan"), "unknown case")
    with contextlib.ExitStack() as stack:
        result["step"] = "startup"
        endpoints = [Endpoint(cmd, config, stack) for cmd, config in zip(commands, configs, strict=True)]
        desktop, phone = endpoints
        result["step"] = "join"
        desktop.call("join", phone.call("ticket"))
        until(lambda: all(e.call("state").get("fingerprint") for e in endpoints))
        fingerprints = [e.call("state")["fingerprint"] for e in endpoints]
        require(fingerprints[0] == fingerprints[1], "fingerprints differ")
        result["step"] = "trust"
        for e in endpoints:
            e.call("approve", fingerprints[0])
        result["step"] = "baseline"
        until(lambda: all(e.call("state")["bindings"][0]["connection"] == "connected" for e in endpoints))

        def pairs():
            return [e.refresh() for e in endpoints]

        pairs()
        result["step"] = "automatic"
        for e in endpoints:
            e.call("enable")
        until(lambda: all(p.pending and not p.granted for p in pairs()))
        first, second = endpoints[::-1] if case == "approve" else endpoints
        result["step"] = "one vote"
        first.call("allow", first.pair.request)
        observe(16 if case == "one-vote" else 5,
                lambda: all(p.pending and not p.granted for p in pairs())
                and first.pair.pending.get("lan_request_sent")
                and not second.pair.pending.get("lan_request_sent"))

        def deliver(route, count):
            result["step"] = route
            value = secrets.token_hex(24)
            actual = desktop.call("send", value)
            result.setdefault("routes", []).append(actual if actual in ("p2p", "lan_direct") else "other")
            require(actual == route, "unexpected transport")
            if route == "lan_direct":
                observe(5, lambda: all(p.connected for p in pairs()))
            else:
                observe(5, retired)
            require(phone.call("received", value) == count, "delivery count")
            result.setdefault("deliveries", []).append(route)

        if case in ("reject", "cancel", "one-vote"):
            result["step"] = "deny"
            if case == "reject":
                phone.call("reject", phone.pair.request)
            else:
                desktop.call("cancel", desktop.pair.request)
        else:
            result["step"] = "both votes"
            second.call("allow", second.pair.request)
            until(lambda: all(p.connected for p in pairs()))
            deliver("lan_direct", 1)
            if case == "remove-lan":
                result["step"] = "revoke"
                desktop.call("remove")
        if case not in ("automatic", "approve"):
            result["step"] = "retirement"

            def retired():
                a, b = pairs()
                return (not a.lan and not a.pending and not b.pending and not b.connected
                        and (case == "remove-lan" or not b.lan) and a.source_connected and b.source_connected)

            until(retired)
            observe(16, retired)
            deliver("p2p", 2 if case == "remove-lan" else 1)
        for e in endpoints:
            require(e.call("stop") == "stopped" and e.process.wait(10) == 0, "worker exit")
        result["step"] = "PASS"
