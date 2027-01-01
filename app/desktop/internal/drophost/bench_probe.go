//go:build bench_probe

package drophost

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
)

func observeFirstFrame() {
	dir := os.Getenv("UNIC_BENCH_METRICS_DIR")
	if dir == "" {
		return
	}
	recorded := false
	ui.AfterFrame(func() {
		if recorded {
			return
		}
		recorded = true
		at := time.Now().UnixNano()
		path := filepath.Join(dir, fmt.Sprintf("drop-%d.frame", os.Getpid()))
		_ = os.WriteFile(path, fmt.Appendf(nil, "%d", at), 0600)
	})
}
