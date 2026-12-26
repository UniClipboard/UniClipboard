"""LAN invitation selections. Discovery never opens a device."""
from hashlib import sha256
import json
import os
import sys

from runner import ROOT, Blocked, go_case, read, require

DEVICES = "./engine/internal/devices"
WORKERS = ("before-seal", "sealed", "grant", "both", "promoted", "drop-proof", "drop-proofs")
LOCAL = {
    "hello": ("./internal/session", "TestInviteNegotiation"),
    "frames": ("./internal/wire", "TestInviteFrames"),
    "restore-store": ("./internal/store", "TestLANRestore"),
    "store": ("./internal/store", "TestLANReviewDurability"),
    "boundary": (DEVICES, "TestInviteWriteBoundary"),
    "proof": (DEVICES, "TestInviteProofVector"),
    "retry": (DEVICES, "TestInviteRetry"),
    "loss": (DEVICES, "TestInviteLostRequest"),
    **{case: (DEVICES, "TestInviteProcesses/" + case) for case in WORKERS},
}
NATIVE = ("upgrade", "automatic", "approve", "one-vote", "reject", "cancel", "expire",
          "duplicate", "before-seal", "grant", "both", "drop-proof", "drop-proofs",
          "remove-lan", "reauthorize", "remove-source", "background", "denied", "restore", "wifi",
          "no-multicast", "no-wan", "mixed", "sealed", "promoted")
SUITES = {"invite-protocol": LOCAL, "lan-invite": NATIVE,
          "invite-engines": ("duplicate", "drop-proof", "drop-proofs", "restore-low", "restore-high", "restore-restart", "restore-wake", "restore-peer")}


def evidence():
    return {"selection_sha256": sha256((ROOT / "e2e/invitations.py").read_bytes()).hexdigest()}


def engine_selector(name):
    return "TestInviteFaultEndToEnd/" + name


def engines(out, cases):
    if os.environ.get("UNIC_LAN_E2E") != "1":
        raise Blocked("LAN interface permission required")
    result = go_case("./engine", *(engine_selector(name) for name in cases),
                     GOFLAGS="-tags=unic_e2e", CGO_ENABLED="1", UNIC_E2E_ARTIFACTS=str(out))
    result.update(evidence())
    for name in cases:
        if name.startswith("restore-"):
            require(read(out / (name + ".json")) == dict(deleted_dials=name in ("restore-low", "restore-wake", "restore-peer"),
                    restarted=name in ("restore-restart", "restore-peer"), declined_retained=True, reauthorized=True),
                    "missing asymmetric approval evidence")
        else:
            fault = read(out / ("fault-" + name + ".json"))
            require((fault["wake_ms"] >= 15000 if name == "drop-proofs" else fault["wake_ms"] == 0)
                    and all(fault[key].count("review") == fault[key].count("allow") == 1
                            for key in ("initiator", "responder")), "invalid fault evidence")
        require(read(out / ("auto-" + name + ".json")) == dict(restored=False, lan_only=True,
                acknowledged=True, matching_receipts=1, revoked=True), "missing LAN-only receipt")
    return result


def protocol(cases):
    results = evidence()
    children = [LOCAL[name][1] for name in cases if name in WORKERS]
    if children:
        results["workers"] = go_case(DEVICES, *children, GOFLAGS="-tags=unic_e2e", CGO_ENABLED="1")
    for name in cases:
        if name not in WORKERS:
            results[name] = go_case(*LOCAL[name], CGO_ENABLED="1")
    return results


def supervised(out, case):
    sys.path.insert(0, str(ROOT / "e2e/mobile-to-desktop"))
    from lan_invite import run
    return {**evidence(), **run(out, case)}


if __name__ == "__main__":
    # Read-only catalog for consumers that need the exact Go selectors.
    print(json.dumps({
        **SUITES,
        "invite-engines": {name: ("./engine", engine_selector(name))
                           for name in SUITES["invite-engines"]},
        "lan-invite": dict.fromkeys(SUITES["lan-invite"]),
    }))
