"""Verify the isolated signing guest before importing the production identity."""

import concurrent.futures
import ipaddress
import re
import socket
import subprocess

if not __debug__:
    raise RuntimeError("Network checks require assertions")


def out(*args):
    return subprocess.check_output(args, text=True, timeout=20)


for key in ("net.inet.ip.forwarding", "net.inet6.ip6.forwarding"):
    assert out("/usr/sbin/sysctl", "-n", key).strip() == "0"

r4 = [
    s.split()
    for s in out("/usr/sbin/netstat", "-rn", "-f", "inet").splitlines()
    if s.split() and s.split()[0] == "default"
]
assert len(r4) == 1
assert r4[0][1] == "192.0.2.1" and r4[0][-1] == "en0"

en0 = out("/sbin/ifconfig", "en0")
assert re.search(r"\binet 192\.0\.2\.2 netmask 0xfffffffc\b", en0)
assert not re.search(r"\binet6\b", en0)

for section in re.split(r"(?m)(?=^[A-Za-z][A-Za-z0-9]*:)", out("/sbin/ifconfig", "-a")):
    if not section or section.startswith(("lo0:", "en0:")):
        continue
    assert not re.search(r"\binet\s", section)
    for addr in re.findall(r"\binet6\s+(\S+)", section):
        assert ipaddress.IPv6Address(addr.split("%")[0]).is_link_local

r6 = [
    s.split()
    for s in out("/usr/sbin/netstat", "-rn", "-f", "inet6").splitlines()
    if s.split() and s.split()[0] == "default"
]
for r in r6:
    assert len(r) == 4 and re.fullmatch(r"utun[0-9]+", r[3])
    assert r[1] == "fe80::%" + r[3] and "I" in r[2]

# The guest must not be able to use the virtual gateway or reach a public
# HTTPS endpoint directly. Apple traffic goes through the restricted proxy.
tests = [(h, 443, socket.AF_INET, 0) for h in ("192.0.2.1", "1.1.1.1")]
for scope in [0] + [socket.if_nametoindex(r[3]) for r in r6]:
    tests += [
        (h, 443, socket.AF_INET6, scope)
        for h in ("2606:4700:4700::1111", "fc00::1", "fe80::1")
    ]


def denied(t):
    host, port, family, scope = t
    with socket.socket(family, socket.SOCK_STREAM) as s:
        s.settimeout(1)
        try:
            s.connect(
                (host, port, 0, scope) if family == socket.AF_INET6 else (host, port)
            )
        except OSError:
            return True
        return False


with concurrent.futures.ThreadPoolExecutor(max_workers=24) as pool:
    assert all(pool.map(denied, tests)), "unexpected direct connectivity"
print("isolated signing guest verified")
