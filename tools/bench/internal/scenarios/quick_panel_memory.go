package scenarios

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

const (
	panelCycles   = 11 // First opening and ten reopens in the same process.
	panelSamples  = 5
	panelReopens  = 25
	panelShortcut = "Ctrl+Alt+V"
)

type panelCycle struct {
	Original probeEventRow   `json:"original"`
	Open     probeRuntimeRow `json:"open"`
	Hidden   probeRuntimeRow `json:"hidden"`
}

type panelWindow struct {
	OpenBytes   []uint64 `json:"open_private_ws_bytes"`
	HiddenBytes []uint64 `json:"hidden_private_ws_bytes"`
}

type panelReceipt struct {
	Binaries        map[string]report.BinaryInfo `json:"binaries"`
	Fixture         string                       `json:"fixture_sha256"`
	ClipboardIntact bool                         `json:"clipboard_intact"`
	Cycles          []panelCycle                 `json:"cycles"`
	Windows         []panelWindow                `json:"production_windows"`
	ProductionPID   int                          `json:"production_pid"`
	Reopens         []float64                    `json:"hotkey_to_visible_ms"`
	Observations    []sample.Metric              `json:"observations,omitempty"`
}

// QuickPanelMemory separates weak-reference observation from production shortcut timing.
func QuickPanelMemory(ctx context.Context, root, output string) (metrics []sample.Metric, err error) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" || os.Getenv("UNIC_E2E_GUI") != "1" {
		return nil, errors.New("quick panel requires an authorized interactive Windows amd64 desktop")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Minute)
	defer cancel()
	var r panelReceipt
	defer func() {
		data, e := json.MarshalIndent(r, "", "  ")
		if e == nil {
			e = os.WriteFile(filepath.Join(output, "report.json"), data, 0o600)
		}
		err = errors.Join(err, e)
	}()
	tmp, err := os.MkdirTemp("", "panel-memory-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	opts := Options{RepoRoot: root, Track: TrackBoth, OutputDir: tmp}
	r.Binaries, err = PrepareBinaries(ctx, &opts)
	if err != nil {
		return nil, err
	}
	corpus := filepath.Join(tmp, "corpus")
	manifest, err := fixture.Generate(corpus, fixture.PresetStandard)
	if err != nil {
		return nil, err
	}
	r.Fixture = manifest.ManifestSHA256
	before, err := sampler.ClipboardSequence()
	if err != nil {
		return nil, err
	}
	defer func() {
		after, e := sampler.ClipboardSequence()
		r.ClipboardIntact = e == nil && before == after
		if !r.ClipboardIntact {
			err = errors.Join(err, e, errors.New("quick panel clipboard integrity check failed"))
		}
	}()
	b := opts.Binaries
	probe := filepath.Join(output, "probe")
	if err := r.runPanel(ctx, b.Unic, b.UnicdProbe, b.DesktopE2EProbe, corpus, manifest, probe); err != nil {
		return nil, fmt.Errorf("panel bitmap check: %w", err)
	}
	err = r.runPanel(ctx, b.Unic, b.Unicd, b.Desktop, corpus, manifest, "")
	// Preserve completed memory observations in report.json even if focus
	// changes during timing. Only a complete run can produce samples.json.
	var measureErr error
	r.Observations, measureErr = r.metrics()
	if err != nil {
		return nil, fmt.Errorf("production panel check: %w", err)
	}
	return r.Observations, measureErr
}

func (r *panelReceipt) runPanel(ctx context.Context, unic, daemon, desktop, corpus string, manifest *fixture.Manifest, probe string) (err error) {
	s, err := newBenchSession(ctx, unic, daemon, desktop, "normal", probe != "", probe)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.teardown(false)) }()
	if err := s.seed(ctx, corpus, manifest); err != nil {
		return err
	}
	if probe == "" {
		if err := s.profile.EnablePanelShortcut(panelShortcut); err != nil {
			return err
		}
	}
	if _, err = s.startNormalBackground(ctx); err != nil {
		return err
	}
	if probe == "" {
		status, e := s.roleStatus(ctx, "tray")
		if e != nil {
			return e
		}
		if !strings.EqualFold(status.Shortcut.Effective, panelShortcut) {
			return errors.New("private tray did not register the benchmark shortcut")
		}
		if err := r.measureProduction(ctx, s); err != nil {
			return err
		}
		return r.timeHotkeys(ctx, s)
	}
	auto := &automationClient{socket: filepath.Join(s.profile.HomeDir, "automation-panel.sock")}
	var prev probeEventRow
	for i := range panelCycles {
		r.Cycles = append(r.Cycles, panelCycle{})
		cycle := &r.Cycles[i]
		if err := cycle.observe(ctx, s, auto, prev); err != nil {
			return fmt.Errorf("cycle %d: %w", i+1, err)
		}
		prev = cycle.Original
	}
	return nil
}

// Use the production pair for absolute memory. The automation tree and
// benchmark callbacks belong only to the separate bitmap lifetime check.
func (r *panelReceipt) measureProduction(ctx context.Context, s *benchSession) error {
	for i := range panelCycles {
		pid, _, err := s.openQuickPanelWarm(ctx)
		if err != nil {
			return err
		}
		if i == 0 {
			r.ProductionPID = pid
		}
		if pid != r.ProductionPID {
			return errors.New("production panel changed process")
		}
		r.Windows = append(r.Windows, panelWindow{})
		w := &r.Windows[i]
		if err := sleepWindow(ctx, time.Second); err != nil {
			return err
		}
		w.OpenBytes, err = panelWorkingSet(ctx, pid, true)
		if err != nil {
			return err
		}
		if err := s.closeQuickPanel(ctx); err != nil {
			return err
		}
		if err := sleepWindow(ctx, 2*time.Second); err != nil {
			return err
		}
		w.HiddenBytes, err = panelWorkingSet(ctx, pid, false)
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *panelCycle) observe(ctx context.Context, s *benchSession, auto *automationClient, prev probeEventRow) error {
	start := time.Now().UnixMilli()
	pid, _, err := s.openQuickPanelWarm(ctx)
	if err != nil {
		return err
	}
	if prev.PID != 0 && pid != prev.PID {
		return errors.New("warm panel changed process")
	}
	win, err := auto.WaitSearchReady(ctx, "unic E2E")
	if err != nil {
		return err
	}
	c.Original, err = waitNextOriginalReadyEvent(ctx, s.metricsDir, "quick-panel", pid, prev.Seq, prev.SelectionSeq, start, 8*time.Second, auto, win)
	if err != nil {
		return err
	}
	if c.Original.Width != 2048 || c.Original.Height != 1536 || c.Original.Seq <= prev.Seq || c.Original.SelectionSeq <= prev.SelectionSeq {
		return errors.New("missing fresh standard original")
	}
	c.Open, err = panelSnapshot(ctx, s.metricsDir, pid, time.Now())
	if err != nil {
		return err
	}
	if !*c.Open.Cache.ViewAlive || *c.Open.Cache.LiveBitmaps <= 0 || c.Open.Cache.SelectedOriginals < 1 {
		return errors.New("probe did not observe a decoded original")
	}
	if err := s.closeQuickPanel(ctx); err != nil {
		return err
	}
	// The panel schedules reclamation one second after releasing the view.
	c.Hidden, err = panelSnapshot(ctx, s.metricsDir, pid, time.Now().Add(2*time.Second))
	if err != nil {
		return err
	}
	ps, err := sampler.SampleProcess(pid)
	if err != nil {
		return err
	}
	if !ps.Alive || ps.VisibleWindows != 0 {
		return errors.New("expected hidden panel at bitmap observation")
	}
	return nil
}

// Consume the first post-settle record. Waiting for a zero count would hide a leak.
func panelSnapshot(ctx context.Context, dir string, pid int, after time.Time) (probeRuntimeRow, error) {
	path := filepath.Join(dir, fmt.Sprintf("quick-panel-%d.runtime.jsonl", pid))
	var row probeRuntimeRow
	err := waitUntil(ctx, max(0, time.Until(after))+7*time.Second, func() (bool, error) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		for line := range bytes.Lines(raw) {
			if line[len(line)-1] != '\n' {
				break
			} // The writer may be appending the last record.
			var next probeRuntimeRow
			if err := json.Unmarshal(line, &next); err != nil {
				return false, err
			}
			if next.UTCMillis <= after.UnixMilli() {
				continue
			}
			row = next
			if row.Role != "quick-panel" || row.PID != pid || row.Cache == nil || row.Cache.ViewAlive == nil || row.Cache.LiveBitmaps == nil || *row.Cache.LiveBitmaps < 0 {
				return false, errors.New("invalid Quick Panel bitmap probe")
			}
			return true, nil
		}
		return false, nil
	})
	return row, err
}

func panelWorkingSet(ctx context.Context, pid int, visible bool) ([]uint64, error) {
	var series []uint64
	for range panelSamples {
		if err := sleepWindow(ctx, 200*time.Millisecond); err != nil {
			return series, err
		}
		ps, err := sampler.SampleProcess(pid)
		if err != nil {
			return series, err
		}
		if !ps.Alive || ps.PID != pid || ps.PrivateWorkingSetBytes == 0 || (ps.VisibleWindows > 0) != visible {
			return series, errors.New("panel private working set unavailable or visibility changed")
		}
		series = append(series, ps.PrivateWorkingSetBytes)
	}
	return series, nil
}

func (r *panelReceipt) metrics() ([]sample.Metric, error) {
	if len(r.Cycles) != panelCycles || len(r.Windows) != panelCycles || r.ProductionPID <= 0 {
		return nil, errors.New("incomplete Quick Panel observations")
	}
	var first, warm, open uint64
	var live int
	var settled []uint64
	for i, c := range r.Windows {
		cache := r.Cycles[i].Hidden.Cache
		if len(c.HiddenBytes) != panelSamples || len(c.OpenBytes) != panelSamples || slices.Min(c.OpenBytes) == 0 || slices.Min(c.HiddenBytes) == 0 || cache == nil || cache.LiveBitmaps == nil || *cache.LiveBitmaps < 0 {
			return nil, errors.New("missing panel samples")
		}
		open = max(open, medianUint64(c.OpenBytes))
		hidden := medianUint64(c.HiddenBytes)
		if i == 0 {
			first = hidden
		} else {
			warm = max(warm, hidden)
			settled = append(settled, hidden)
		}
		live = max(live, *cache.LiveBitmaps)
	}
	// Compare warm windows only. The first opening is separately bounded.
	early, late := medianUint64(settled[:3]), medianUint64(settled[len(settled)-3:])
	metrics := []sample.Metric{
		{Name: "first_hidden_bytes", Unit: "bytes", Value: float64(first)},
		{Name: "warm_hidden_bytes", Unit: "bytes", Value: float64(warm)},
		{Name: "open_bytes", Unit: "bytes", Value: float64(open)},
		{Name: "hidden_growth_bytes", Unit: "bytes", Value: float64(max(early, late) - early)},
		{Name: "hidden_live_bitmaps", Unit: "bitmaps", Value: float64(live)},
	}
	if len(r.Reopens) != panelReopens {
		return metrics, errors.New("incomplete panel hotkey timing")
	}
	times := slices.Clone(r.Reopens)
	for _, ms := range times {
		if !(ms > 0) || math.IsInf(ms, 0) {
			return metrics, errors.New("invalid panel hotkey timing")
		}
	}
	slices.Sort(times)
	p95 := times[(len(times)*95+99)/100-1]
	return append(metrics, sample.Metric{Name: "hotkey_to_visible_p95_ms", Unit: "ms", Value: p95}), nil
}
