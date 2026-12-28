"""Windows host adapter for supervised invitation acceptance on isolated profiles."""
from contextlib import contextmanager
import ctypes
import ipaddress
import os
from pathlib import Path
import platform
import re
import socket
import time

from invite_driver import Lab, paste
from runner import Blocked, require


@contextmanager
def desktop_session():
    """Keep a single invitation driver per interactive Windows session."""
    if os.getenv("UNIC_E2E_GUI") != "1":
        raise Blocked("Windows desktop permission required")
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel.CreateMutexW.restype = ctypes.c_void_p
    kernel.CreateMutexW.argtypes = (ctypes.c_void_p, ctypes.c_int, ctypes.c_wchar_p)
    kernel.CloseHandle.argtypes = (ctypes.c_void_p,)
    # The named object exists until the last handle closes, including on process exit.
    handle = kernel.CreateMutexW(None, False, r"Local\UniClipboard-LAN-invite-E2E")
    if not handle:
        raise Blocked("Windows desktop lock unavailable")
    try:
        if ctypes.get_last_error() == 183:  # ERROR_ALREADY_EXISTS
            raise Blocked("another Windows invitation run is active")
        yield
    finally:
        kernel.CloseHandle(handle)


def service_socket(path, expected_pid):
    # Windows CPython omits AF_UNIX from its address parser. Winsock accepts
    # sockaddr_un and exposes the peer PID on the connected socket.
    name = str(path).encode("utf-8")
    require(0 < len(name) < 108 and b"\0" not in name, "use a short private socket path")
    address = b"\x01\x00" + name.ljust(108, b"\0")
    ws = ctypes.windll.ws2_32
    sock = socket.socket(1, socket.SOCK_STREAM)
    try:
        fd = ctypes.c_size_t(sock.fileno())
        require(ws.connect(fd, address, len(address)) == 0, "private Windows socket unavailable")
        pid, size = ctypes.c_ulong(), ctypes.c_ulong()
        # afunix.h SIO_AF_UNIX_GETPEERPID = _WSAIOR(IOC_VENDOR, 256)
        rc = ws.WSAIoctl(fd, 0x58000100, None, 0, ctypes.byref(pid), ctypes.sizeof(pid),
                         ctypes.byref(size), None, None)
        # The Windows provider may return zero bytesReported despite writing
        # the ULONG. Require a successful call and an exact nonzero PID.
        require(rc == 0 and pid.value != 0 and pid.value == expected_pid,
                "unexpected Windows service owner")
        sock.settimeout(5)
        return sock
    except Exception:
        sock.close()
        raise


def powershell(script, data=None):
    return paste.command("powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-Command",
                         "$ErrorActionPreference='Stop';" + script, data=data)


def private_interfaces(text):
    allowed = [ipaddress.ip_network(cidr) for cidr in
               ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7")]
    result = []
    for value in text.split():
        if "/" not in value or "%" in value:
            continue
        try:
            addr = ipaddress.ip_interface(value)
        except ValueError:
            continue
        if any(addr.ip in network for network in allowed):
            result.append(addr)
    return result


def route_observation(phone):
    # Necessary, not sufficient. Do not persist either device's addresses.
    host = private_interfaces(powershell(
        "Get-NetIPAddress -AddressState Preferred | ForEach-Object {"
        "$_.IPAddress + '/' + $_.PrefixLength}"))
    guest = private_interfaces(phone.shell("ip", "-o", "addr", "show", "up"))
    return dict(host_private=len(host), guest_private=len(guest),
                mutual_prefix=any(a.ip != b.ip and a.ip in b.network and b.ip in a.network
                                  for a in host for b in guest))


class WindowsLab(Lab):
    host = "windows"

    def board_driver(self):
        return Path(__file__)

    def check_android_target(self, report):
        avd = os.getenv("INVITE_AVD")
        if not avd:
            return super().check_android_target(report)
        serial = self.args.device
        require(re.fullmatch(r"emulator-[0-9]+", serial), "emulator serial required")
        paste.command("node", "--input-type=module", "-e",
                      'import {inspectDevice} from "./e2e/mobile/device.mjs";'
                      'if (inspectDevice("android",process.argv[1]).type!=="emulator") process.exit(1)',
                      serial)
        output = paste.command("adb", "-s", serial, "emu", "avd", "name")
        names = [line for line in output.splitlines() if line]
        require(names in ([avd], [avd, "OK"]), "unexpected emulator profile")
        report["android_emulator"] = True

    def check_avd_route(self, report):
        # Android can signal boot completion before the virtual NIC has an address.
        deadline = time.monotonic() + 30
        while True:
            check = report["route_preflight"] = route_observation(self)
            if check["guest_private"] and check["host_private"]:
                break
            if time.monotonic() >= deadline:
                raise Blocked("private interface not ready for Windows and AVD")
            time.sleep(1)
        if not check["mutual_prefix"]:
            raise Blocked("no shared private LAN prefix for Windows and AVD")

    def check_devices(self, report):
        if not self.args.authorized or os.getenv("UNIC_E2E_GUI") != "1":
            raise Blocked("Windows desktop permission required")
        require((self.home / "e2e-owner").read_bytes() == b"desktop-e2e", "missing isolated home marker")
        folder = self.args.bin.resolve()
        # Do not write a system clipboard while a second, daily client can observe it.
        owner = powershell(r"""
$session = (Get-Process -Id $PID).SessionId
foreach ($name in 'unicd','unic-desktop') {
    $items = @(Get-Process -Name $name | Where-Object SessionId -eq $session)
    if ($items.Count -ne 1 -or $items[0].Path -ne (Join-Path $env:INVITE_BIN "$name.exe")) {exit 2}
    if ($name -eq 'unicd') { $items[0].Id }
}
""")
        require(owner.isdigit(), "isolated daemon missing")
        self.owner = int(owner)
        with service_socket(self.home / "unic.sock", self.owner):
            pass
        self.check_android(report)
        if report.get("android_emulator"):
            self.check_avd_route(report)
        report["windows"] = {name: paste.sha((folder / name).read_bytes())
                             for name in ("unicd.exe", "unic-desktop.exe")}
        report["driver"] = paste.sha(self.args.driver.read_bytes())
        report["platform"] = ["Windows " + platform.version(),
                              "Android " + self.shell("getprop", "ro.build.version.release")]

    def connect_service(self, conn):
        conn.sock = service_socket(self.home / "unic.sock", self.owner)

    def board(self, action, kind="text", data=None):
        require(kind == "text" and action in ("generation", "copy"), "unsupported clipboard operation")
        sequence = ctypes.windll.user32.GetClipboardSequenceNumber
        sequence.restype = ctypes.c_uint32
        if action == "copy":
            require(data and re.fullmatch(rb"[a-f0-9]{32}", data), "synthetic text required")
            require(sequence() == self.expected_generation, "clipboard changed before copy")
            powershell("Add-Type -AssemblyName System.Windows.Forms;"
                       "[System.Windows.Forms.Clipboard]::SetText([Console]::In.ReadToEnd())", data)
        value = sequence()
        require(value, "clipboard unavailable")
        return value
