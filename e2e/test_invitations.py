"""Offline driver regressions. Never start a service or discover a device."""
import ctypes
import os
from pathlib import Path
import socket
import tempfile
import threading
import sys
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import run
import scenarios

sys.path.insert(0, str(Path(__file__).resolve().parent / "mobile-to-desktop"))
from invite_driver import Lab, Pair, Trace, LAN, TAIL, network_evidence
import lan_invite
import invite_avd
from lan_invite import prove_fault
from runner import Blocked, RunFailure
from invite_windows import WindowsLab, desktop_session, service_socket
import invitations


def status():
    source = dict(instance_id=TAIL, id="s", revision=1, state="authorized",
                  sync_enabled=True, connection="connected")
    return dict(peers=[dict(id="p", fingerprint="f", bindings=[source])], pending=[])


def pending(data):
    data["pending"] = [dict(id="p", fingerprint="f", trusted=True, lan_request_id="r",
                            lan_request_automatic=True)]
    data["peers"][0]["bindings"].append(dict(instance_id=LAN, state="pending"))


def trace(points):
    result = Trace()
    result.read("\n".join(f"{index} {name}" for index, name in enumerate(points.split())))
    return result


class Invitation(unittest.TestCase):
    def test_dual_lan_requires_permission_and_all_invitation_cases(self):
        with patch.dict(os.environ, UNIC_LAN_E2E=""), patch.object(scenarios, "invoke") as launch:
            with self.assertRaises(Blocked):
                scenarios.dual_lan(Path("."))
            launch.assert_not_called()
            with patch("builtins.print"):
                self.assertEqual(run.main(["doctor", "engine", "dual-lan", "--lab-ready"]), 2)
        with tempfile.TemporaryDirectory() as tmp, patch.dict(os.environ, UNIC_LAN_E2E="1"), \
                patch.object(scenarios, "invoke") as launch, patch.object(scenarios, "go_case") as go, \
                patch.object(invitations, "check_receipt") as check:
            out = Path(tmp)
            cases = invitations.SUITES["invite-engines"]
            self.assertEqual(len(cases), 12)
            with self.assertRaises(RunFailure):
                scenarios.dual_lan(out)
            launch.reset_mock()
            receipt = out / "invite-engines-test" / "result.json"
            receipt.parent.mkdir()
            receipt.write_text('{"status":"PASS","selected":[],"scratch_removed":true}')
            with self.assertRaises(RunFailure):
                scenarios.dual_lan(out)
            go.assert_not_called()
            launch.reset_mock()
            with patch.object(scenarios, "read", return_value={
                    "status": "PASS", "selected": list(cases), "scratch_removed": True}):
                scenarios.dual_lan(out)
            launch.assert_called_once_with(sys.executable, "-B", "e2e/run.py", "run", "invite-engines",
                                           *cases, "--lab-ready", UNIC_E2E_OUT=tmp)
            check.assert_called_once_with(receipt)
            self.assertTrue(all(call.kwargs["artifact_dir"] == out for call in go.call_args_list))
            self.assertEqual([call.args[1] for call in go.call_args_list], [
                "TestLANBilateralApprovalEndToEnd", "TestLANDirectExplicitFilesEndToEnd", "TestNearbyEndToEnd"])

    def setUp(self):
        self.data = status()
        self.pair = Pair()
        self.pair.update(self.data)
        pending(self.data)
        self.pair.update(self.data)

    def test_restore_starts_after_a_complete_review_and_rejects_duplicates(self):
        trace = Trace()
        original = "1 boot\n2 review\n3 allow\n4 ready\n"
        trace.read(original)
        trace.begin_restore()
        trace.read(original + "5 review\n")
        self.assertEqual(trace.names, ["review"])
        with self.assertRaises(RunFailure):
            trace.read(original + "5 review\n6 review\n")
        with self.assertRaises(RunFailure):
            Trace().begin_restore()

    def test_reject_manual_or_replaced(self):
        p = self.data["pending"][0]
        for key, value in (("trusted", False), ("lan_request_id", "next"),
                           ("lan_request_automatic", False), ("fingerprint", "changed")):
            with self.subTest(key=key), patch.dict(p, {key: value}), self.assertRaises(RunFailure):
                self.pair.update(self.data)
        self.data["peers"][0]["bindings"][0]["revision"] += 1
        with self.assertRaises(RunFailure):
            self.pair.update(self.data)

    def test_reject_preexisting_lan_and_duplicates(self):
        with self.assertRaises(RunFailure):
            Pair().update(self.data)
        self.data["pending"] *= 2
        with self.assertRaises(RunFailure):
            self.pair.update(self.data)
        for points in ("boot review review", "boot review allow allow", "boot timeout",
                       "boot review paused paused", "boot allow"):
            with self.subTest(points=points), self.assertRaises(RunFailure):
                trace(points)

    def test_no_early_grant_or_fallback(self):
        lab = Lab.__new__(Lab)
        lab.pair, lab.peer = self.pair, "p"
        lab.api = lambda _: self.data
        lab.offered = lambda: True
        lab.desktop = lab.a = trace("boot review allow")
        lab.phone = lab.b = trace("boot review")
        self.assertIsNone(lab.ready())
        self.data["pending"] = []
        path = self.data["peers"][0]["bindings"][1]
        path.update(state="authorized", sync_enabled=True, connection="disconnected")
        with self.assertRaises(RunFailure):
            lab.ready()
        lab.phone = lab.b = trace("boot review allow")
        self.assertIsNone(lab.ready())
        path.update(connection="connected")
        self.assertEqual(lab.ready(), "p")

    def test_revoked_lan_cannot_return_during_tailcat_paste(self):
        lab = WindowsLab.__new__(WindowsLab)
        lab.peer, lab.pair, lab.tailcat_only = "p", self.pair, True
        lab.desktop = lab.a = trace("boot review allow ready")
        lab.phone = lab.b = trace("boot review allow ready")
        lab.offered = lambda: True
        data = status()
        lab.api = lambda _: data
        self.assertEqual(lab.ready(), "p")
        data["peers"][0]["bindings"].append(dict(instance_id=LAN, state="authorized",
                                                 sync_enabled=True, connection="connected"))
        with self.assertRaisesRegex(RunFailure, "LAN returned"):
            lab.ready()

    def test_wake_requires_exhaustion_without_reconnect(self):
        for delay, extra, fails in ((14999, "", True), (15000, "", False), (15001, "initiator", True)):
            a = trace("boot initiator review allow exhausted " + extra)
            a.events.append((delay + 4, "recover"))
            b = trace("boot review allow proof-1 lost proof-2 lost proof-1")
            lab = SimpleNamespace(a=a, b=b, report={})
            if fails:
                with self.assertRaises(RunFailure):
                    prove_fault(lab, "drop-proofs")
            else:
                prove_fault(lab, "drop-proofs")
                self.assertEqual(lab.report["wake_ms"], 15000)

    def test_trace_cannot_be_truncated(self):
        current = trace("boot review")
        with self.assertRaises(RunFailure):
            current.read("0 boot")

    def test_network_probe_rejects_old_or_incomplete_measurement(self):
        reply = dict(token="new", condition="no-wan", wan_reachable=False, unicast=True)
        network_evidence("no-wan", "new", reply)
        for changes in (dict(token="old"), dict(unicast=False), dict(wan_reachable=True)):
            with self.assertRaises(RunFailure):
                network_evidence("no-wan", "new", {**reply, **changes})

    def test_native_vote_order(self):
        for case in ("automatic", "approve", "one-vote", "reject", "cancel", "remove-lan"):
            lab = Lab.__new__(Lab)
            lab.desktop = lab.a = trace("boot initiator start")
            lab.phone = lab.b = trace("boot responder")
            lab.pair, lab.report = Pair(), {}
            data = status()
            lab.pair.update(data)
            lab.check_devices = lambda _: None
            lab.prepare = lambda _: None
            lab.api = lambda _: data
            lab.offered = lambda: True
            deliveries = []
            lab.deliver = lambda *, tailcat_only=False: deliveries.append("p2p" if tailcat_only else "lan_direct")
            lab.peer = lab.pair.identity[0]

            def release():
                pending(data)
                data["pending"][0]["lan_request_expires_ms"] = 100000
                lab.a.events.extend([(4, "add"), (5, "review")])
                lab.b.events.append((5, "review"))

            def prompt(message, **kw):
                if message.startswith(("Reject", "Cancel")):
                    data["pending"] = []
                    data["peers"][0]["bindings"].pop()
                    if message.startswith("Reject"):
                        lab.phone.events.append((7, "reject"))
                    else:
                        lab.desktop.events.append((7, "cancel"))
                    for t in (lab.desktop, lab.phone):
                        t.events.append((8, "retired"))
                if message.startswith("Remove only"):
                    data["peers"][0]["bindings"].pop()
                if "Approve LAN" not in message:
                    return
                if "on Android" in message:
                    lab.phone.events.append((6, "allow"))
                else:
                    data["pending"][0]["lan_request_sent"] = True
                    lab.desktop.events.append((6, "allow"))
                if lab.desktop.count("allow") and lab.phone.count("allow"):
                    data["pending"] = []
                    data["peers"][0]["bindings"][1].update(state="authorized", sync_enabled=True,
                                                              connection="connected")
                    for trace_ in (lab.desktop, lab.phone):
                        trace_.events.append((7, "ready"))

            lab.release = release
            with self.subTest(case=case), patch("builtins.print", side_effect=prompt), \
                    patch.object(lan_invite.time, "monotonic", side_effect=iter(range(0, 1000, 20))), \
                    patch.object(lan_invite, "observe",
                    side_effect=lambda _, check, seconds: self.assertTrue(check())):
                lan_invite.scenario(lab, case)
            expected = ["lan_direct"] if case in ("automatic", "approve") else ["p2p"]
            if case == "remove-lan":
                expected = ["lan_direct", "p2p"]
            self.assertEqual(deliveries, expected)

    def test_android_crash_requires_process_exit_and_fresh_boot(self):
        lab = Lab.__new__(Lab)
        lab.app = "dedicated"
        lab.a = lab.phone = trace("boot review allow before-seal paused")
        lab.b = lab.desktop = trace("boot review allow")
        lab.refresh = lambda: None
        lab.activate = lambda: lab.phone.events.append((6, "boot"))
        for pid in ("42", "43"):
            with self.subTest(pid=pid), patch.object(lab, "shell") as shell:
                lab.phone.events = lab.phone.events[:5]
                shell.side_effect = ["42 dedicated", "", "99 other", pid + " dedicated"]
                if pid == "42":
                    with self.assertRaises(RunFailure):
                        lan_invite.crash(lab, "before-seal")
                else:
                    lan_invite.crash(lab, "before-seal")
                shell.assert_any_call("am", "force-stop", "dedicated")

    def test_headless_avd_rejects_p2p_when_lan_is_required(self):
        def endpoint(*_):
            ready = SimpleNamespace(pending=True, granted=False, connected=True, request="r")
            def call(action, value=""):
                if action == "state":
                    return dict(fingerprint="f", bindings=[dict(connection="connected")])
                if action == "send":
                    return "p2p"
                return "ok"
            return SimpleNamespace(pair=ready, refresh=lambda: ready, call=call)

        result = {}
        with (patch.object(invite_avd, "Endpoint", endpoint),
              patch.object(invite_avd, "observe"),
              self.assertRaisesRegex(RunFailure, "unexpected transport")):
            invite_avd.scenario("approve", [1, 2], [1, 2], result)
        self.assertEqual(result, dict(step="lan_direct", routes=["p2p"]))

    def test_headless_avd_only_supports_approved_cases(self):
        with self.assertRaisesRegex(RunFailure, "unknown case"):
            invite_avd.scenario("denied", [], [], {})

    def test_avd_requires_explicit_emulator_and_matching_profile(self):
        lab = WindowsLab.__new__(WindowsLab)
        lab.args = SimpleNamespace(device="usb-test")
        with patch.dict(os.environ, INVITE_AVD="lab"), patch("invite_windows.paste.command") as cmd:
            with self.assertRaises(RunFailure):
                lab.check_android_target({})
            cmd.assert_not_called()
            lab.args.device = "emulator-5554"
            cmd.side_effect = ["", "other\nOK", "", "lab\r\r\nOK"]
            with self.assertRaises(RunFailure):
                lab.check_android_target({})
            report = {}
            lab.check_android_target(report)
            self.assertTrue(report["android_emulator"])

    def test_avd_boot_can_precede_network(self):
        lab = WindowsLab.__new__(WindowsLab)
        with patch("invite_windows.powershell", return_value="192.168.1.3/24"), \
                patch.object(lab, "shell", side_effect=["", "inet 192.168.1.4/24"]), \
                patch("invite_windows.time.sleep") as wait:
            lab.check_avd_route({})
            wait.assert_called_once_with(1)

    def test_avd_nat_is_not_lan_evidence(self):
        lab = WindowsLab.__new__(WindowsLab)
        with patch("invite_windows.powershell", return_value="192.168.1.3/24"), patch.object(lab, "shell") as ip:
            ip.return_value = "inet 10.0.2.15/24"
            with self.assertRaises(Blocked):
                lab.check_avd_route({})
            ip.return_value = "inet 192.168.1.4/24"
            report = {}
            lab.check_avd_route(report)
            self.assertTrue(report["route_preflight"]["mutual_prefix"])
            self.assertNotIn("192.168", str(report))

    def test_windows_missing_permission_stops_before_devices(self):
        lab = WindowsLab.__new__(WindowsLab)
        for authorized, gui in ((True, ""), (True, "0"), (False, "1")):
            lab.args = SimpleNamespace(authorized=authorized)
            with patch.dict(os.environ, UNIC_E2E_GUI=gui), patch("invite_windows.powershell") as shell:
                with self.assertRaises(Blocked):
                    lab.check_devices({})
                shell.assert_not_called()

    @unittest.skipUnless(sys.platform == "win32", "requires Windows session objects")
    def test_windows_invitation_lock_excludes_a_second_run_and_releases_on_failure(self):
        with patch.dict(os.environ, UNIC_E2E_GUI="1"):
            with self.assertRaisesRegex(RuntimeError, "fixture failure"), desktop_session():
                with self.assertRaises(Blocked), desktop_session():
                    self.fail("overlapping Windows invitation run")
                raise RuntimeError("fixture failure")
            with desktop_session():
                pass

    @unittest.skipUnless(sys.platform == "win32", "requires Windows AF_UNIX")
    def test_windows_private_api_checks_owner(self):
        with tempfile.TemporaryDirectory() as folder, socket.socket(1, socket.SOCK_STREAM) as listener:
            lab = WindowsLab.__new__(WindowsLab)
            lab.home, lab.owner = Path(folder), os.getpid()
            path = lab.home / "unic.sock"
            addr = b"\x01\x00" + str(path).encode().ljust(108, b"\0")
            self.assertEqual(ctypes.windll.ws2_32.bind(ctypes.c_size_t(listener.fileno()), addr, len(addr)), 0)
            listener.listen(2)
            def accept():
                # CPython cannot decode a Windows sockaddr_un on accept.
                native = ctypes.windll.ws2_32.accept
                native.restype = ctypes.c_size_t
                fd = native(ctypes.c_size_t(listener.fileno()), None, None)
                return socket.socket(1, socket.SOCK_STREAM, fileno=fd)

            with self.assertRaisesRegex(RunFailure, "service owner"):
                service_socket(path, lab.owner + 1)
            accept().close()
            requests = []

            def serve():
                with accept() as conn:
                    conn.settimeout(5)
                    requests.append(conn.recv(4096).split(b"\r\n")[0])
                    conn.sendall(b'HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\n{}')

            thread = threading.Thread(target=serve, daemon=True)
            thread.start()
            try:
                self.assertEqual(lab.api("status"), {})
            finally:
                thread.join(6)
            self.assertEqual(requests, [b"GET /v1/status HTTP/1.1"])

    def test_receipt_is_required(self):
        with patch.dict("os.environ", UNIC_LAN_E2E="1"), patch.object(invitations, "go_case"), \
                patch.object(invitations, "read", side_effect=[
                    dict(wake_ms=0, initiator=["review", "allow"], responder=["review", "allow"]),
                    {"acknowledged": True}]):
            with self.assertRaises(RunFailure):
                invitations.engines(Path("."), ["duplicate"])


if __name__ == "__main__":
    unittest.main()
