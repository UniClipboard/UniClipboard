//go:build windows

package procmetrics

import (
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const performanceMemoryBasis = "private_working_set"

const workingSetSharedBit = 0x100

type processMemoryCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

type processMemoryCountersEx2 struct {
	processMemoryCountersEx
	PrivateWorkingSetSize uintptr
	SharedCommitUsage     uint64
}

var (
	kernel32DLL              = windows.NewLazySystemDLL("kernel32.dll")
	procK32GetProcessMemInfo = kernel32DLL.NewProc("K32GetProcessMemoryInfo")
	procGetTickCount64       = kernel32DLL.NewProc("GetTickCount64")
	procQueryWorkingSet      = windows.NewLazySystemDLL("psapi.dll").NewProc("QueryWorkingSet")
)

func windowsBootElapsed() time.Duration {
	if err := procGetTickCount64.Find(); err != nil {
		return 0
	}
	r1, _, _ := procGetTickCount64.Call()
	return time.Duration(r1) * time.Millisecond
}

// BootElapsed returns time since boot, including time spent asleep, when available.
func BootElapsed() time.Duration { return windowsBootElapsed() }

func fileTimeSeconds(ft windows.Filetime) float64 {
	ticks := (uint64(ft.HighDateTime) << 32) | uint64(ft.LowDateTime)
	return float64(ticks) / 1e7
}

func readWindowsHandleSnapshot(h windows.Handle, self bool) Snapshot {
	snap := Snapshot{
		Monotonic:     time.Now(),
		BootElapsed:   windowsBootElapsed(),
		WakeupsStatus: StatusUnsupported,
	}
	if self {
		snap.GoHeapBytes = GoHeapBytes()
	}

	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		snap.CPUStatus = StatusError
	} else {
		snap.CPUTime = fileTimeSeconds(kernel) + fileTimeSeconds(user)
		snap.CPUStatus = StatusOK
	}

	if err := procK32GetProcessMemInfo.Find(); err != nil {
		snap.MemoryStatus = StatusError
		return snap
	}
	var pmc processMemoryCountersEx
	pmc.CB = uint32(unsafe.Sizeof(pmc))
	r1, _, _ := procK32GetProcessMemInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.CB))
	if r1 == 0 {
		snap.MemoryStatus = StatusError
		return snap
	}
	bytes := uint64(pmc.PrivateUsage)
	if bytes == 0 {
		bytes = uint64(pmc.WorkingSetSize)
	}
	if bytes == 0 {
		snap.MemoryStatus = StatusError
	} else {
		snap.MemoryFootprintBytes = bytes
		snap.MemoryStatus = StatusOK
	}
	return snap
}

func readPlatformSnapshot() Snapshot {
	return readWindowsHandleSnapshot(windows.CurrentProcess(), true)
}

func readPlatformPIDSnapshot(pid int) Snapshot {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return Snapshot{
			Monotonic:     time.Now(),
			BootElapsed:   windowsBootElapsed(),
			CPUStatus:     StatusError,
			MemoryStatus:  StatusError,
			WakeupsStatus: StatusUnsupported,
		}
	}
	defer func() { _ = windows.CloseHandle(h) }()
	return readWindowsHandleSnapshot(h, false)
}

func readPlatformPIDPerformanceSnapshot(pid int) Snapshot {
	access := uint32(windows.PROCESS_QUERY_INFORMATION | windows.PROCESS_VM_READ)
	h, err := windows.OpenProcess(access, false, uint32(pid))
	if err != nil {
		h, err = windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			return Snapshot{
				Monotonic:     time.Now(),
				BootElapsed:   windowsBootElapsed(),
				CPUStatus:     StatusError,
				MemoryStatus:  StatusError,
				WakeupsStatus: StatusUnsupported,
			}
		}
	}
	defer func() { _ = windows.CloseHandle(h) }()
	snap := readWindowsHandleSnapshot(h, false)
	snap.MemoryFootprintBytes = 0
	snap.MemoryStatus = StatusError
	if bytes, ok := readPrivateWorkingSet(h); ok {
		snap.MemoryFootprintBytes = bytes
		snap.MemoryStatus = StatusOK
	}
	return snap
}

func readPrivateWorkingSet(h windows.Handle) (uint64, bool) {
	var counters processMemoryCountersEx2
	counters.CB = uint32(unsafe.Sizeof(counters))
	if r1, _, _ := procK32GetProcessMemInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&counters)), uintptr(counters.CB)); r1 != 0 {
		return uint64(counters.PrivateWorkingSetSize), true
	}
	if err := procQueryWorkingSet.Find(); err != nil {
		return 0, false
	}
	pageSize := uint64(os.Getpagesize())
	nEntries := 65536
	for range 6 {
		buf := make([]uintptr, 1+nEntries)
		byteSize := len(buf) * int(unsafe.Sizeof(uintptr(0)))
		r1, _, callErr := procQueryWorkingSet.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(byteSize))
		if r1 != 0 {
			count := min(int(buf[0]), nEntries)
			var privatePages uint64
			for _, flags := range buf[1 : 1+count] {
				if flags&workingSetSharedBit == 0 {
					privatePages++
				}
			}
			return privatePages * pageSize, true
		}
		if errno, ok := callErr.(windows.Errno); !ok || errno != windows.ERROR_BAD_LENGTH {
			return 0, false
		}
		if int(buf[0]) > nEntries {
			nEntries = int(buf[0]) + 4096
		} else {
			nEntries *= 2
		}
	}
	return 0, false
}
