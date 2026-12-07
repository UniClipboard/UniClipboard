//go:build unic_e2e

package engine

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/procmetrics"
)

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
	if path := os.Getenv("UNIC_E2E_PERF_BOOT_UNAVAILABLE_FILE"); path != "" {
		if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) == "1" {
			return 0
		}
	}
	return procmetrics.BootElapsed()
}
