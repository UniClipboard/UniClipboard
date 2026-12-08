//go:build linux

package procmetrics

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const maxProcReadBytes = 64 << 10

const performanceMemoryBasis = "pss"

func readProcBounded(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, maxProcReadBytes))
}

func linuxBootElapsed() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0
	}
	return time.Duration(ts.Sec)*time.Second + time.Duration(ts.Nsec)
}

// BootElapsed returns time since boot, including time spent asleep, when available.
func BootElapsed() time.Duration { return linuxBootElapsed() }

func readLinuxProcCommon(base string, snap *Snapshot, allowRSSFallback bool) {
	statusBytes, statusErr := readProcBounded(base + "status")
	if rollupBytes, err := readProcBounded(base + "smaps_rollup"); err == nil {
		if pss, ok := ParseProcField(rollupBytes, "Pss", 1024); ok && pss > 0 {
			snap.MemoryFootprintBytes = pss
			snap.MemoryStatus = StatusOK
		}
	}
	if allowRSSFallback && snap.MemoryStatus != StatusOK && statusErr == nil {
		if rss, ok := ParseProcField(statusBytes, "VmRSS", 1024); ok && rss > 0 {
			snap.MemoryFootprintBytes = rss
			snap.MemoryStatus = StatusOK
		}
	}
	if snap.MemoryStatus != StatusOK {
		snap.MemoryStatus = StatusError
	}

	if statusErr == nil {
		if csw, ok := ParseProcField(statusBytes, "voluntary_ctxt_switches", 1); ok {
			snap.ContextSwitches = csw
			snap.ContextSwitchesStatus = StatusOK
		} else {
			snap.ContextSwitchesStatus = StatusError
		}
	} else {
		snap.ContextSwitchesStatus = StatusError
	}
}

func readPlatformSnapshot() Snapshot {
	snap := Snapshot{
		Monotonic:   time.Now(),
		BootElapsed: linuxBootElapsed(),
		GoHeapBytes: GoHeapBytes(),
	}
	var ru unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &ru); err != nil {
		snap.CPUStatus = StatusError
	} else {
		snap.CPUTime = float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6 +
			float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6
		snap.CPUStatus = StatusOK
	}
	readLinuxProcCommon("/proc/self/", &snap, true)
	return snap
}

func parseLinuxProcStatCPU(statBytes []byte) (float64, bool) {
	idx := bytes.LastIndexByte(statBytes, ')')
	if idx < 0 || idx+2 >= len(statBytes) {
		return 0, false
	}
	fields := strings.Fields(string(statBytes[idx+2:]))
	if len(fields) <= 12 {
		return 0, false
	}
	utime, uerr := strconv.ParseUint(fields[11], 10, 64)
	stime, serr := strconv.ParseUint(fields[12], 10, 64)
	if uerr != nil || serr != nil {
		return 0, false
	}
	return float64(utime+stime) / 100.0, true
}

func readPlatformPIDSnapshot(pid int) Snapshot {
	return readLinuxPIDSnapshot(pid, true)
}

func readPlatformPIDPerformanceSnapshot(pid int) Snapshot {
	return readLinuxPIDSnapshot(pid, false)
}

func readLinuxPIDSnapshot(pid int, allowRSSFallback bool) Snapshot {
	snap := Snapshot{
		Monotonic:   time.Now(),
		BootElapsed: linuxBootElapsed(),
		CPUStatus:   StatusError,
	}
	base := fmt.Sprintf("/proc/%d/", pid)
	if statBytes, err := readProcBounded(base + "stat"); err == nil {
		if cpuSec, ok := parseLinuxProcStatCPU(statBytes); ok {
			snap.CPUTime = cpuSec
			snap.CPUStatus = StatusOK
		}
	}
	readLinuxProcCommon(base, &snap, allowRSSFallback)
	return snap
}
