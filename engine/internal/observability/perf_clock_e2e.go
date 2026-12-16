//go:build unic_e2e

package observability

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/procmetrics"
)

var perfFixtureBootStart = time.Now()

func perfFixtureBootElapsed() time.Duration {
	return time.Second + time.Since(perfFixtureBootStart)
}

var perfFixtureFrozenBootElapsed = sync.OnceValue(perfFixtureBootElapsed)

// perfWallOffsetMs is an end-to-end fixture hook. Production builds do not
// read an offset file or expose a clock-control setting.
func perfWallOffsetMs() int64 {
	path := os.Getenv("UNIC_E2E_PERF_WALL_OFFSET_FILE")
	if path == "" {
		return 0
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	offset, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0
	}
	return offset
}

func perfBootElapsed() time.Duration {
	// The FIFO fixture freezes this process's elapsed clock once. Removing
	// the marker resumes from a later elapsed time without a clock rollback.
	if path := os.Getenv("UNIC_E2E_PERF_BOOT_FREEZE_FILE"); path != "" {
		if _, err := os.Stat(path); err == nil {
			return perfFixtureFrozenBootElapsed()
		}
		return perfFixtureBootElapsed()
	}
	if path := os.Getenv("UNIC_E2E_PERF_BOOT_UNAVAILABLE_FILE"); path != "" {
		if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) == "1" {
			return 0
		}
	}
	return procmetrics.BootElapsed()
}
