//go:build darwin && !ios

package procmetrics

import (
	"os"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

const rusageInfoV0 = 0

const performanceMemoryBasis = "phys_footprint"

type rusageInfoV0Data struct {
	UUID             [16]byte
	UserTime         uint64
	SystemTime       uint64
	PkgIdleWkups     uint64
	InterruptWkups   uint64
	Pageins          uint64
	WiredSize        uint64
	ResidentSize     uint64
	PhysFootprint    uint64
	ProcStartAbstime uint64
	ProcExitAbstime  uint64
}

type machTimebaseInfoData struct {
	Numer uint32
	Denom uint32
}

var darwinOnce sync.Once
var (
	darwinProcPIDRusage      func(pid int32, flavor int32, buffer unsafe.Pointer) int32
	darwinMachContinuousTime func() uint64
	darwinTimebase           machTimebaseInfoData
	darwinInitErr            error
)

func initDarwinProbes() {
	darwinOnce.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			darwinInitErr = err
			return
		}
		purego.RegisterLibFunc(&darwinProcPIDRusage, lib, "proc_pid_rusage")
		purego.RegisterLibFunc(&darwinMachContinuousTime, lib, "mach_continuous_time")
		var timebaseFn func(*machTimebaseInfoData) int32
		purego.RegisterLibFunc(&timebaseFn, lib, "mach_timebase_info")
		if timebaseFn(&darwinTimebase) != 0 || darwinTimebase.Denom == 0 {
			darwinTimebase = machTimebaseInfoData{Numer: 1, Denom: 1}
		}
	})
}

func darwinTicksToDuration(ticks uint64) time.Duration {
	if darwinTimebase.Denom == 0 {
		return time.Duration(ticks)
	}
	numer := uint64(darwinTimebase.Numer)
	denom := uint64(darwinTimebase.Denom)
	ns := (ticks/denom)*numer + ((ticks%denom)*numer)/denom
	return time.Duration(ns)
}

func darwinBootElapsed() time.Duration {
	initDarwinProbes()
	if darwinInitErr != nil || darwinMachContinuousTime == nil || darwinTimebase.Denom == 0 {
		return 0
	}
	return darwinTicksToDuration(darwinMachContinuousTime())
}

// BootElapsed returns time since boot, including time spent asleep, when available.
func BootElapsed() time.Duration { return darwinBootElapsed() }

func readDarwinSnapshot(pid int, self, allowResidentFallback bool) Snapshot {
	snap := Snapshot{
		Monotonic:   time.Now(),
		BootElapsed: darwinBootElapsed(),
	}
	if self {
		snap.GoHeapBytes = GoHeapBytes()
		var ru unix.Rusage
		if err := unix.Getrusage(unix.RUSAGE_SELF, &ru); err != nil {
			snap.CPUStatus = StatusError
		} else {
			snap.CPUTime = float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6 +
				float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6
			snap.CPUStatus = StatusOK
		}
	}

	initDarwinProbes()
	if darwinInitErr != nil || darwinProcPIDRusage == nil {
		if !self {
			snap.CPUStatus = StatusError
		}
		snap.MemoryStatus = StatusError
		snap.WakeupsStatus = StatusError
		return snap
	}

	var info rusageInfoV0Data
	if rc := darwinProcPIDRusage(int32(pid), rusageInfoV0, unsafe.Pointer(&info)); rc != 0 {
		if !self {
			snap.CPUStatus = StatusError
		}
		snap.MemoryStatus = StatusError
		snap.WakeupsStatus = StatusError
		return snap
	}
	if !self {
		snap.CPUTime = darwinTicksToDuration(info.UserTime).Seconds() + darwinTicksToDuration(info.SystemTime).Seconds()
		snap.CPUStatus = StatusOK
	}
	mem := info.PhysFootprint
	if allowResidentFallback && !self && mem == 0 {
		mem = info.ResidentSize
	}
	if mem == 0 {
		snap.MemoryStatus = StatusError
	} else {
		snap.MemoryFootprintBytes = mem
		snap.MemoryStatus = StatusOK
	}
	snap.Wakeups = info.InterruptWkups
	snap.WakeupsStatus = StatusOK
	return snap
}

func readPlatformSnapshot() Snapshot {
	return readDarwinSnapshot(os.Getpid(), true, true)
}

func readPlatformPIDSnapshot(pid int) Snapshot {
	return readDarwinSnapshot(pid, false, true)
}

func readPlatformPIDPerformanceSnapshot(pid int) Snapshot {
	return readDarwinSnapshot(pid, false, false)
}
