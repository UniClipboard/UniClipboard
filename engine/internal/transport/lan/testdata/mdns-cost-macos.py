"""Measure a standalone discovery test on a quiet, authorized Mac."""
import ctypes
import json
import os
import subprocess
import sys
import time

lib = ctypes.CDLL("/usr/lib/libproc.dylib")
timebase = (ctypes.c_uint32 * 2)()
if ctypes.CDLL(None).mach_timebase_info(ctypes.byref(timebase)) != 0:
    raise RuntimeError("mach_timebase_info unavailable")
ms_per_tick = timebase[0] / timebase[1] / 1e6
for mode in ("off", "pair", "idle", "churn"):
    proc = subprocess.Popen(
        [sys.argv[1], "-test.run", "^TestLANDiscoveryLoadEndToEnd$", "-test.v"],
        env=dict(os.environ, UNIC_MDNS_LOAD=mode),
    )
    samples = []
    while proc.poll() is None:
        # Darwin rusage_info_v0 begins with UUID followed by ten uint64 fields.
        info = (ctypes.c_uint64 * 12)()
        if lib.proc_pid_rusage(proc.pid, 0, ctypes.byref(info)) == 0:
            samples.append(list(info)[2:])
        time.sleep(0.1)
    final = samples[-1]
    print(json.dumps(dict(mode=mode, cpu_ms=sum(final[:2]) * ms_per_tick,
                          package_wakes=final[2], interrupt_wakes=final[3],
                          peak_rss=max(s[6] for s in samples), exit=proc.returncode)), flush=True)
    if proc.returncode:
        sys.exit(proc.returncode)
