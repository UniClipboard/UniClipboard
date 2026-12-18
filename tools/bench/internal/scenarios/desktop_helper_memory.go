package scenarios

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

const (
	HelperWarmup  = 5
	HelperSamples = 20
)

// DesktopHelperMemory uses the signed split Desktop and an isolated service.
// Only the Helper's current physical footprint contributes to the idle peak.
func DesktopHelperMemory(ctx context.Context, root, output string) (metrics []sample.Metric, err error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	tmp, err := os.MkdirTemp("", "helper-memory-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()

	const fixture = "./app/desktop/prototype/helper"
	build := exec.CommandContext(ctx, "go", "run", fixture, "-out", tmp, "-fixture")
	build.Dir, build.Stderr = root, os.Stderr
	if err := build.Run(); err != nil {
		return nil, fmt.Errorf("build signed Helper fixture: %w", err)
	}
	path := filepath.Join(output, "report.json")
	probe := exec.CommandContext(ctx, "python3", "-B", fixture+"/verify.py", filepath.Join(tmp, "Unic Helper Study.app"),
		"configured", "--seconds", strconv.Itoa(HelperWarmup+HelperSamples), "--report", path)
	probe.Dir, probe.Stderr = root, os.Stderr
	// Allow the fixture to stop its own processes and remove the private profile.
	probe.Cancel = func() error { return probe.Process.Signal(os.Interrupt) }
	probe.WaitDelay = 15 * time.Second
	if err := probe.Run(); err != nil {
		return nil, fmt.Errorf("measure resident Helper: %w", err)
	}
	return helperMetrics(path)
}

func helperMetrics(path string) ([]sample.Metric, error) {
	var r struct {
		Case, Dataset, Status, Mode string
		Shortcut                    bool
		ClipboardIntact             bool `json:"clipboard_counter_unchanged"`
		Images                      map[string]string
		Helper                      [2]uint64 // PID and process start time, verified against the signed executable.
		Series                      []struct {
			Offset float64
			H      struct{ Start, Footprint uint64 }
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	if r.Case != "configured" || r.Dataset != "empty" || r.Status != "PASS" || r.Mode != "desktop" ||
		!r.Shortcut || !r.ClipboardIntact || r.Helper[0] == 0 || r.Helper[1] == 0 ||
		r.Images["unic-helper"] == "" || r.Images["unic-desktop"] == "" || r.Images["unic-helper"] == r.Images["unic-desktop"] {
		return nil, errors.New("invalid Helper identity, configuration or clipboard integrity")
	}
	if len(r.Series) != HelperWarmup+HelperSamples {
		return nil, errors.New("incomplete Helper observation window")
	}
	var peak uint64
	for i, row := range r.Series {
		if row.H.Start != r.Helper[1] || row.H.Footprint == 0 || math.Abs(row.Offset-float64(i)) > 0.5 {
			return nil, fmt.Errorf("invalid Helper sample at second %d", i)
		}
		if i >= HelperWarmup {
			peak = max(peak, row.H.Footprint)
		}
	}
	return []sample.Metric{{Name: "idle_peak_bytes", Unit: "bytes", Value: float64(peak)}}, nil
}
