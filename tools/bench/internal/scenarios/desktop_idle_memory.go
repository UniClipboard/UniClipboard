package scenarios

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

const (
	guiIdleMemoryLimit = report.DesktopLimit
	guiIdleWarmup      = 24 * time.Second
	guiIdleQuiet       = 12 * time.Second
	guiIdleObservation = 108 * time.Second
	guiIdleSamples     = 42
)

type desktopIdleMemoryReceipt struct {
	Passed           bool                         `json:"passed"`
	Revision         string                       `json:"revision"`
	WorkingTree      bool                         `json:"working_tree"`
	GOOS             string                       `json:"goos"`
	GOARCH           string                       `json:"goarch"`
	OSVersion        string                       `json:"os_version"`
	GoVersion        string                       `json:"go_version"`
	Binaries         map[string]report.BinaryInfo `json:"binaries"`
	FixtureSHA256    string                       `json:"fixture_sha256"`
	LimitBytes       uint64                       `json:"limit_bytes"`
	ProbeDir         string                       `json:"probe_dir"`
	Window           autoWindow                   `json:"window"`
	HistoryVisible   bool                         `json:"history_visible"`
	ClipboardIntact  bool                         `json:"clipboard_intact"`
	StartupPeakBytes uint64                       `json:"startup_peak_bytes"`
	PostWarmupPeak   uint64                       `json:"post_warmup_peak_bytes"`
	IdleMaxBytes     uint64                       `json:"idle_max_bytes"`
	IdleSamples      int                          `json:"idle_samples"`
	LongestIdleRun   int                          `json:"longest_idle_run_samples"`
	Samples          []sampler.ProcessSample      `json:"samples"`
	Runtime          probeRuntimeRow              `json:"gui_runtime"`
	SelectedOriginal probeEventRow                `json:"selected_original"`
	Attribution      *sampler.AttributionSnapshot `json:"attribution,omitempty"`
}

type historyPaintInterval struct {
	from, settledAt int64
}

// DesktopIdleMemory measures the actual GUI PID over an isolated service.
// The common reporter evaluates its verified peak against the fixed budget.
func DesktopIdleMemory(ctx context.Context, root, output, revision string, workingTree bool) (metrics []sample.Metric, err error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	tmp, err := os.MkdirTemp("", "desktop-memory-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	receipt := desktopIdleMemoryReceipt{Revision: revision, WorkingTree: workingTree, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		OSVersion: sampler.CollectHostInfo(ctx).OSVersion, GoVersion: runtime.Version(), LimitBytes: guiIdleMemoryLimit}
	err = receipt.measure(ctx, root, output, tmp)
	receipt.Passed = err == nil && receipt.IdleMaxBytes < receipt.LimitBytes
	data, writeErr := json.MarshalIndent(receipt, "", "  ")
	if writeErr == nil {
		writeErr = os.WriteFile(filepath.Join(output, "report.json"), data, 0o600)
	}
	if err != nil || writeErr != nil {
		return nil, errors.Join(err, writeErr)
	}
	return []sample.Metric{{Name: "idle_peak_bytes", Unit: "bytes", Value: float64(receipt.IdleMaxBytes)}}, nil
}

func (receipt *desktopIdleMemoryReceipt) measure(ctx context.Context, root, output, tmp string) (err error) {
	opts := Options{RepoRoot: root, Track: TrackInteractive, OutputDir: tmp}
	receipt.Binaries, err = PrepareBinaries(ctx, &opts)
	if err != nil {
		return err
	}
	corpus := filepath.Join(tmp, "corpus")
	manifest, err := fixture.Generate(corpus, fixture.PresetStandard)
	if err != nil {
		return err
	}
	receipt.FixtureSHA256 = manifest.ManifestSHA256

	clipboard, err := sampler.ClipboardSequence()
	if err != nil {
		return err
	}
	defer func() {
		after, readErr := sampler.ClipboardSequence()
		receipt.ClipboardIntact = readErr == nil && clipboard == after
		if !receipt.ClipboardIntact {
			err = errors.Join(err, errors.New("clipboard integrity check failed"))
		}
	}()
	probeDir, err := os.MkdirTemp(output, "probe-")
	if err != nil {
		return err
	}
	receipt.ProbeDir = filepath.Base(probeDir)
	session, err := newBenchSession(ctx, opts.Binaries.Unic, opts.Binaries.UnicdProbe,
		opts.Binaries.DesktopE2EProbe, "normal", true, probeDir)
	if err != nil {
		return err
	}
	defer func() {
		probe, stop := context.WithTimeout(context.Background(), 4*time.Second)
		defer stop()
		for _, role := range []string{"gui", "tray", "quick-panel"} {
			_, _ = session.roleProbe(probe, role)
		}
		err = errors.Join(err, session.teardown(false))
	}()
	if err := session.seed(ctx, corpus, manifest); err != nil {
		return err
	}
	if err := session.requireStopped(ctx); err != nil {
		return err
	}

	// Wait for the measured service independently of the GUI launcher's retries.
	if _, err := session.startDaemon(ctx); err != nil {
		return fmt.Errorf("start isolated service: %w", err)
	}
	launched := time.Now()
	if _, err := session.runDesktop(ctx); err != nil {
		return err
	}
	gui, status, err := session.waitRoleReady(ctx, "gui", true)
	if err != nil {
		return err
	}
	if status.SetupRequired {
		return errors.New("main window requires setup")
	}
	auto := &automationClient{socket: filepath.Join(session.profile.HomeDir, "automation.sock")}
	receipt.Window, err = waitVisibleHistoryItem(ctx, auto)
	if err != nil {
		return fmt.Errorf("wait for visible History: %w", err)
	}
	return receipt.observe(ctx, session, gui.PID, launched, manifest)
}

func (receipt *desktopIdleMemoryReceipt) observe(ctx context.Context, session *benchSession, pid int, launched time.Time, manifest *fixture.Manifest) error {
	probeDir := session.metricsDir
	receipt.HistoryVisible = true

	ready := time.Now()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		row, err := sampler.SampleProcess(pid)
		if err != nil {
			return err
		}
		if row.PhysFootprintBytes == 0 {
			return fmt.Errorf("GUI memory sample unavailable for PID %d", pid)
		}
		row.ElapsedSec = time.Since(launched).Seconds()
		row.UTCMillis = time.Now().UnixMilli()
		receipt.Samples = append(receipt.Samples, row)
		if time.Since(ready) < guiIdleWarmup {
			receipt.StartupPeakBytes = max(receipt.StartupPeakBytes, row.LifetimeMaxPhysFootprintBytes)
		}
		if time.Since(ready) >= guiIdleObservation {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}

	probe, err := os.ReadFile(filepath.Join(probeDir, "gui-"+strconv.Itoa(pid)+".runtime.jsonl"))
	if err != nil {
		return err
	}
	var paintIntervals []historyPaintInterval
	var previousProbe, lastPaint int64
	for line := range bytes.SplitSeq(probe, []byte("\n")) {
		var row probeRuntimeRow
		if json.Unmarshal(line, &row) == nil && row.PID == pid && row.Cache != nil {
			receipt.Runtime = row
			if row.Cache.LastHistoryPaint > lastPaint {
				lastPaint = row.Cache.LastHistoryPaint
				// A runtime sample reports the latest completed paint. Other
				// frames may have started since the previous runtime sample.
				paintIntervals = append(paintIntervals, historyPaintInterval{
					from: previousProbe, settledAt: lastPaint + guiIdleQuiet.Milliseconds(),
				})
			}
			previousProbe = row.UTCMillis
		}
	}
	if len(paintIntervals) == 0 {
		return errors.New("no History paint was recorded")
	}
	receipt.measureQuietSamples(ready.Add(guiIdleWarmup), paintIntervals)
	cache := receipt.Runtime.Cache
	if receipt.Runtime.PID != pid || receipt.Runtime.UTCMillis < ready.Add(guiIdleWarmup).UnixMilli() ||
		cache == nil || cache.Entries != 50 ||
		cache.ImageOwners != manifest.ImageCount || cache.DetailReads != 0 || cache.SelectedOriginals != 1 {
		return errors.New("history image workload incomplete")
	}
	events, err := ReadOriginalReadyEvents(probeDir, "gui", pid, launched.UnixMilli())
	if err != nil || len(events) == 0 {
		return errors.Join(errors.New("selected original was not decoded"), err)
	}
	receipt.SelectedOriginal = events[len(events)-1]
	if receipt.SelectedOriginal.Width != manifest.Images[0].Width || receipt.SelectedOriginal.Height != manifest.Images[0].Height {
		return errors.New("selected preview dimensions changed")
	}
	after, status, err := session.waitRoleReady(ctx, "gui", true)
	if err != nil || after.PID != pid || status.SetupRequired {
		return errors.Join(errors.New("measured GUI stopped showing History"), err)
	}
	receipt.Attribution, _ = sampler.CaptureAttribution(ctx, "visible-history-idle", map[string]int{"gui": pid})
	if receipt.LongestIdleRun < guiIdleSamples {
		return fmt.Errorf("GUI did not provide %d consecutive idle samples", guiIdleSamples)
	}
	return nil
}

func (receipt *desktopIdleMemoryReceipt) measureQuietSamples(warmupEnd time.Time, paints []historyPaintInterval) {
	streak := 0
	for i := range receipt.Samples {
		row := &receipt.Samples[i]
		for len(paints) > 0 && paints[0].settledAt <= row.UTCMillis {
			paints = paints[1:]
		}
		if row.UTCMillis < warmupEnd.UnixMilli() {
			row.Phase = "startup"
			continue
		}
		receipt.PostWarmupPeak = max(receipt.PostWarmupPeak, row.PhysFootprintBytes)
		if row.UTCMillis > receipt.Runtime.UTCMillis || len(paints) > 0 && paints[0].from <= row.UTCMillis {
			row.Phase = "settling"
			streak = 0
			continue
		}
		row.Phase = "idle"
		receipt.IdleSamples++
		streak++
		receipt.LongestIdleRun = max(receipt.LongestIdleRun, streak)
		receipt.IdleMaxBytes = max(receipt.IdleMaxBytes, row.PhysFootprintBytes)
	}
}

func waitVisibleHistoryItem(ctx context.Context, client *automationClient) (autoWindow, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		windows, _ := client.Windows(ctx)
		for _, window := range windows {
			if !window.Visible || window.Kind != "content" {
				continue
			}
			nodes, _ := client.Tree(ctx, window.ID)
			for _, node := range nodes {
				if node.Role == "listItem" && node.Label != "" {
					return window, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return autoWindow{}, ctx.Err()
		case <-ticker.C:
		}
	}
}
