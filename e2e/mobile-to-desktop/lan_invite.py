"""Supervised native decisions, with machine-checked outcomes."""
from contextlib import nullcontext
import os
import re
import sys
import time

from runner import Blocked, RunFailure, require
from invite_driver import LAN, Lab, paste

CRASH = {"before-seal", "sealed", "grant", "both", "promoted"}
FAULT = CRASH | {"drop-proof", "drop-proofs", "duplicate"}


def until(lab, condition, why, seconds=60):
    def probe():
        lab.refresh()
        return condition()
    paste.wait_for(probe, why, seconds)


def observe(lab, condition, seconds):
    end = time.monotonic() + seconds
    while True:
        lab.refresh()
        require(condition(), "unexpected change during observation")
        if time.monotonic() >= end:
            return
        time.sleep(.4)


def prove_fault(lab, case):
    a, b = lab.a, lab.b
    if case == "duplicate":
        a.once("duplicate")
    if case in ("drop-proof", "drop-proofs"):
        losses = 1 if case == "drop-proof" else 2
        require(b.count("lost") == losses and b.count("proof-2") == 1, "wrong retry count")
        require(a.count("recover") == losses - 1, "wrong recovery count")
        if losses == 2:
            delay = a.once("recover") - a.once("exhausted")
            require(delay >= 15000 and a.count("initiator") == a.count("boot") == 1,
                    "early or externally triggered retry")
            lab.report["wake_ms"] = delay
    if case in ("before-seal", "sealed"):
        require(a.count("sealed") == int(case == "sealed"), "wrong seal boundary")
    if case in ("grant", "both"):
        if case == "grant":
            a.once("boot")
        a.once("sealed")
        b.once("grant")
        a.once("recover")
        a.once("promoted")
    for trace in (a, b):
        trace.once("review")
        trace.once("allow")
        require(not ({"reject", "cancel"} & set(trace.names)), "unexpected denial")


def crash(lab, case):
    victim = lab.b if case in ("grant", "both") else lab.a
    until(lab, lambda: victim.count("paused"), "missed crash checkpoint")
    point = "grant" if case == "both" else case
    require(victim.names[-2:] == [point, "paused"], "wrong crash boundary")
    targets = [lab.a, lab.b] if case == "both" else [victim]
    for target in targets:
        target.once("boot")
    if lab.phone in targets:
        before = lab.android_processes()
        require(before, "no live Android test process")
        lab.shell("am", "force-stop", lab.app)
        paste.wait_for(lambda: not lab.android_processes(), "Android did not stop")
    if lab.desktop in targets:
        pid = int(paste.command("lsof", "-nP", "-t", str(lab.home / "unic.sock")))
        print("Force quit only the isolated test unicd. Wait for the restart prompt.", flush=True)

        def stopped():
            try:
                os.kill(pid, 0)  # Probe for exit without sending a signal.
            except ProcessLookupError:
                return True
            return False
        paste.wait_for(stopped, "desktop process still alive", 60)
    if case == "grant":
        # A survived. A new Tailcat session must respect the five-minute
        # cycle budget. B returns within the ten-minute receipt lifetime.
        print("Keeping the responder offline through the initiator cooldown.", flush=True)
        end = time.monotonic() + 301
        while time.monotonic() < end:
            lab.offered()
            require(lab.a.count("boot") == lab.b.count("boot") == 1 and
                    not {"ready", "promoted"}.intersection(lab.a.names), "unexpected recovery while offline")
            time.sleep(2)
        lab.report["responder_offline_seconds"] = 301
    if lab.desktop in targets:
        print("Restart the private daemon with the same profile now.", flush=True)

        def rebooted():
            lab.desktop.read((lab.dir / "events").read_text())
            return lab.desktop.count("boot") == 2
        paste.wait_for(rebooted, "desktop not restarted", 70)
    if lab.phone in targets:
        lab.activate()
    if lab.desktop in targets:
        after = {}
        lab.check_devices(after)
        for key in ("mac", "driver", lab.app):
            require(lab.report[key] == after[key], "build changed at crash")
    until(lab, lambda: all(t.count("boot") == 2 for t in targets), "missing restart")
    if lab.phone in targets:
        after = lab.android_processes()
        require(after and not set(before.values()).intersection(after.values()), "Android did not restart")
    require(victim.names.index("paused") < len(victim.names) - 1, "no restart after pause")


def denied(lab, case):
    if case == "reject":
        print("Reject on Android.", flush=True)
        until(lab, lambda: lab.phone.count("reject"), "missing rejection")
    elif case in ("cancel", "one-vote"):
        print("Cancel the outstanding request on the desktop.", flush=True)
        until(lab, lambda: lab.desktop.count("cancel"), "missing cancellation")
    until(lab, lambda: not lab.pair.pending and all(t.count("retired") for t in (lab.a, lab.b)),
          "review not retired", 150)
    if case == "reject":
        lab.phone.once("reject")
    elif case in ("cancel", "one-vote"):
        lab.desktop.once("cancel")
    if case == "expire":
        require(time.time() * 1000 >= lab.deadline and not
                {"allow", "cancel", "reject"}.intersection(lab.a.names + lab.b.names), "early expiry")
    observe(lab, lambda: not lab.pair.pending and not lab.pair.lan and not lab.phone.count("allow")
            and not {"sealed", "grant", "promoted", "ready"}.intersection(lab.a.names + lab.b.names), 16)
    if case in ("reject", "cancel", "one-vote"):
        lab.deliver(tailcat_only=True)


def legacy(lab, case):
    expected = os.getenv("INVITE_LEGACY_APK")
    if not expected or expected != lab.report[lab.app]:
        raise Blocked("pinned legacy Android APK required")
    lab.pair.update(lab.api("status"))
    if case == "mixed":
        lab.desktop.read((lab.dir / "events").read_text())
        require(lab.desktop.names == ["boot"], "stale desktop lab")
        end = time.monotonic() + 20
        while time.monotonic() < end:
            lab.pair.update(lab.api("status"))
            require(lab.pair.source_connected and not lab.pair.pending and not lab.pair.lan, "legacy peer invited")
            time.sleep(.5)
        trace = (lab.dir / "events").read_text().splitlines()
        require(len(trace) == 1 and trace[0].endswith(" boot"), "unexpected negotiation")
        return
    print("Upgrade the Android test APK in place and open it. Keep both profiles.", flush=True)
    lab.report["legacy_apk"] = expected

    def upgraded():
        if not lab.foreground():
            return False
        apk = lab.shell("pm", "path", lab.app).removeprefix("package:")
        return re.fullmatch(r"/data/app/[\w=+./~-]+/base.apk", apk) and (
            lab.shell("sha256sum", apk).split()[0] != expected)
    paste.wait_for(upgraded, "upgrade not observed", 120)
    lab.check_devices(lab.report)
    require(lab.report[lab.app] != expected, "same Android build")


def scenario(lab, case):
    lab.check_devices(lab.report)
    if case in ("mixed", "upgrade"):
        legacy(lab, case)
        if case == "mixed":
            return
    mode = "grant" if case == "both" else case if case in FAULT else "observe"
    lab.prepare(mode)
    if case == "no-multicast":
        lab.network(case)
    if case == "background":
        lab.shell("input", "keyevent", "KEYCODE_HOME")
        paste.wait_for(lambda: not lab.foreground(), "still in foreground")
    if case in ("denied", "restore") and lab.a is lab.phone:
        raise Blocked("permission cases require desktop initiator to observe an independent probe")
    if case in ("denied", "restore") and lab.permission():
        raise Blocked("start with Android local network permission denied")
    lab.release()
    if case == "background":
        observe(lab, lambda: not lab.foreground() and not lab.pair.granted, 3)
        lab.activate()
    if case in ("denied", "restore"):
        observe(lab, lambda: not lab.permission() and not lab.pair.pending
                and not lab.pair.lan and "review" not in lab.phone.names, 6)
        lab.a.once("boot")
        require("add" in lab.a.names, "denial without a probe")
        if case == "denied":
            observe(lab, lambda: not lab.permission() and not lab.pair.pending and not lab.pair.lan, 16)
            return
        print("Allow local network in system settings and reopen the Android app.", flush=True)
        paste.wait_for(lambda: lab.permission() and lab.foreground(), "permission not restored", 60)
    until(lab, lambda: lab.pair.pending and lab.desktop.count("review") and lab.phone.count("review"),
          "automatic invitation missing", 90)
    require("add" in lab.a.names and not lab.pair.pending.get("lan_request_sent")
            and "allow" not in lab.a.names + lab.b.names, "missing unapproved observation")
    lab.deadline = lab.pair.pending["lan_request_expires_ms"]
    if case == "expire":
        return denied(lab, case)
    if case == "approve":
        print("Compare both fingerprints. Approve LAN on Android only.", flush=True)
        until(lab, lambda: lab.phone.count("allow"), "missing Android vote")
        observe(lab, lambda: lab.pair.pending and not lab.desktop.count("allow")
                and not lab.pair.pending.get("lan_request_sent") and not lab.pair.granted, 5)
        print("Approve LAN on the desktop and open Android history.", flush=True)
        until(lab, lambda: lab.desktop.count("allow"), "missing desktop vote")
    else:
        desktop_first(lab, case)
        if case in ("one-vote", "reject", "cancel"):
            return
    finish(lab, case)


def desktop_first(lab, case):
    print("Compare both fingerprints. Approve LAN on the desktop only.", flush=True)
    until(lab, lambda: lab.pair.pending and lab.pair.pending.get("lan_request_sent")
          and lab.desktop.count("allow"), "missing first vote")
    observe(lab, lambda: lab.pair.pending and lab.pair.pending.get("lan_request_sent")
            and not lab.phone.count("allow") and not lab.pair.granted, 16 if case == "one-vote" else 5)
    if case in ("one-vote", "reject", "cancel"):
        return denied(lab, case)
    print("Approve LAN on Android, then open history.", flush=True)
    until(lab, lambda: lab.phone.count("allow"), "missing Android approval")


def finish(lab, case):
    if case in CRASH:
        crash(lab, case)
        if case in ("before-seal", "sealed"):
            prove_fault(lab, case)
            observe(lab, lambda: not lab.pair.granted and not lab.pair.pending
                    and not {"grant", "promoted", "ready"}.intersection(lab.a.names + lab.b.names), 20)
            return
    until(lab, lambda: lab.pair.connected and (case == "promoted" or
          all(t.count("ready") for t in (lab.desktop, lab.phone))), "LAN not ready", 90)
    prove_fault(lab, case)
    if case in ("wifi", "no-wan"):
        lab.network(case)
        paste.wait_for(lab.ready, "missing reconnect", 90)
    lab.deliver()
    prove_fault(lab, case)
    if case in ("wifi", "no-wan", "no-multicast"):
        lab.network(case)
    if case in ("remove-lan", "remove-source", "reauthorize"):
        remove_lan = case != "remove-source"
        if remove_lan:
            previous = lab.pair.request
            for trace in (lab.desktop, lab.phone):
                trace.begin_restore()
            lab.pair.request = None
        print("Remove only the desktop LAN path." if remove_lan
              else "Remove the original desktop Tailcat path.", flush=True)
        def removed():
            status = lab.api("status")
            peers = status["peers"]
            require(len(peers) == 1 and peers[0]["id"] == lab.peer and (not status["pending"] or (remove_lan and len(status["pending"]) == 1 and status["pending"][0].get("lan_request_restore"))),
                    "unexpected unpair or new request")
            if remove_lan:
                lab.pair.update(status)
                return not lab.pair.granted and lab.pair.source_connected
            paths = {b["instance_id"] for b in peers[0]["bindings"]}
            return paths == {LAN}
        paste.wait_for(removed, "path still present", 60)
        end = time.monotonic() + 16
        while time.monotonic() < end:
            time.sleep(.5)
            require(removed(), "removed path reappeared")
        if remove_lan:
            lab.deliver(tailcat_only=True)
        lab.report["removed"] = "remove-lan" if remove_lan else case
        if case == "reauthorize":
            reauthorize(lab, previous)


def reauthorize(lab, previous):
    require(previous and not lab.pair.granted, "missing original review or removal")
    lab.tailcat_only = False
    lab.report["original_delivery"] = lab.report.pop("delivery")
    print("Check Pending on both devices without starting a manual restore.", flush=True)
    until(lab, lambda: lab.pair.pending and lab.pair.pending.get("lan_request_restore")
          and lab.pair.request != previous and all(t.count("review") for t in (lab.desktop, lab.phone)),
          "missing fresh restoration review")
    desktop_first(lab, "reauthorize")
    until(lab, lambda: lab.pair.connected and all(t.count("ready") for t in (lab.desktop, lab.phone)),
          "restored LAN not ready")
    prove_fault(lab, "reauthorize")
    lab.deliver()
    prove_fault(lab, "reauthorize")
    lab.report["reauthorized"] = True


def run(out, case):
    if sys.platform == "win32":
        from invite_windows import WindowsLab, desktop_session
        if case not in ("automatic", "approve", "one-vote", "reject", "cancel", "remove-lan", "reauthorize"):
            raise Blocked("case requires the macOS driver")
        lab = WindowsLab(out)
        session = desktop_session()
    elif sys.platform == "darwin":
        lab = Lab(out)
        session = nullcontext()
    else:
        raise Blocked("requires supervised Windows or macOS and Android")
    with session:
        try:
            scenario(lab, case)
            return lab.report
        except paste.Failure as error:
            raise RunFailure(str(error)) from None
        finally:
            lab.save()
