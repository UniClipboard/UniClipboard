//go:build !unic_e2e

package observability

import (
	"time"

	"github.com/uniclipboard/unic/internal/procmetrics"
)

func perfWallOffsetMs() int64 { return 0 }

func perfBootElapsed() time.Duration { return procmetrics.BootElapsed() }
