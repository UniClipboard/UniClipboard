//go:build bench_probe

package benchstartup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

var directory = os.Getenv(DirectoryEnv)

func Now() time.Time {
	if directory == "" {
		return time.Time{}
	}
	return time.Now()
}

func Mark(stage Stage) {
	Record(stage, Now())
}

func Record(stage Stage, at time.Time) {
	if at.IsZero() {
		return
	}
	// A round records the first milestone only. The runner treats missing
	// or invalid timestamps as a failed measurement.
	f, err := os.OpenFile(filepath.Join(directory, string(stage)+".json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_ = json.NewEncoder(f).Encode(Event{PID: os.Getpid(), UnixNano: at.UnixNano()})
}
