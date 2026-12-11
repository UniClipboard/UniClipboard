package scenarios

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

const (
	guiIdleMemoryLimit = 100_000_000
	guiIdleWarmup      = 24 * time.Second
	guiIdleQuiet       = 12 * time.Second
	guiIdleObservation = 108 * time.Second
	guiIdleSamples     = 42
)

type desktopIdleMemoryReceipt struct {
	Passed           bool                         `json:"passed"`
	Revision         string                       `json:"revision"`
	Dirty            bool                         `json:"dirty"`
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

// TestNativeDesktopIdleMemory starts a real GUI over an isolated service and
// verifies the loaded image workload before enforcing the idle budget.
func TestNativeDesktopIdleMemory(t *testing.T) {
	output := os.Getenv("UNIC_DESKTOP_IDLE_MEMORY_OUT")
	if output == "" {
		t.Skip("run make bench-desktop-idle-memory")
	}
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Fatal("native Desktop memory gate requires macOS ARM64")
	}
	if err := os.MkdirAll(output, 0o700); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	root, err := FindRepoRoot("")
	if err != nil {
		t.Fatal(err)
	}
	revision, dirty := collectGitInfo(root)
	receipt := desktopIdleMemoryReceipt{
		Revision: revision, Dirty: dirty, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		OSVersion: sampler.CollectHostInfo(ctx).OSVersion, GoVersion: runtime.Version(),
		LimitBytes: guiIdleMemoryLimit,
	}
	defer func() {
		receipt.Passed = !t.Failed()
		data, err := json.MarshalIndent(receipt, "", "  ")
		if err == nil {
			err = os.WriteFile(filepath.Join(output, "report.json"), data, 0o600)
		}
		if err != nil {
			t.Error(err)
		}
	}()
	opts := Options{RepoRoot: root, Track: TrackInteractive, OutputDir: t.TempDir(), Logf: t.Logf}
	receipt.Binaries, err = PrepareBinaries(ctx, &opts)
	if err != nil {
		t.Fatal(err)
	}
	corpus := t.TempDir()
	manifest, err := fixture.Generate(corpus, fixture.PresetStandard)
	if err != nil {
		t.Fatal(err)
	}
	receipt.FixtureSHA256 = manifest.ManifestSHA256

	clipboard, err := sampler.ClipboardSequence()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		after, err := sampler.ClipboardSequence()
		receipt.ClipboardIntact = err == nil && clipboard == after
		if !receipt.ClipboardIntact {
			t.Errorf("clipboard integrity check failed: %v", err)
		}
	}()
	probeDir, err := os.MkdirTemp(output, "probe-")
	if err != nil {
		t.Fatal(err)
	}
	receipt.ProbeDir = filepath.Base(probeDir)
	session, err := newBenchSession(ctx, opts.Binaries.Unic, opts.Binaries.UnicdProbe,
		opts.Binaries.DesktopE2EProbe, "normal", true, probeDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		probe, stop := context.WithTimeout(context.Background(), 4*time.Second)
		defer stop()
		for _, role := range []string{"gui", "tray", "quick-panel"} {
			_, _ = session.roleProbe(probe, role)
		}
		if err := session.teardown(false); err != nil {
			t.Error(err)
		}
	}()
	if err := session.seed(ctx, corpus, manifest); err != nil {
		t.Fatal(err)
	}
	if err := session.requireStopped(ctx); err != nil {
		t.Fatal(err)
	}

	launched := time.Now()
	if _, err := session.runDesktop(ctx); err != nil {
		t.Fatal(err)
	}
	gui, status, err := session.waitRoleReady(ctx, "gui", true)
	if err != nil || status.SetupRequired {
		t.Fatalf("main window not ready: setup=%t error=%v", status.SetupRequired, err)
	}
	auto := &automationClient{socket: filepath.Join(session.profile.HomeDir, "automation.sock")}
	receipt.Window, err = waitVisibleHistoryItem(ctx, auto)
	if err != nil {
		t.Fatal(err)
	}
	receipt.HistoryVisible = true

	ready := time.Now()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		sample, err := sampler.SampleProcess(gui.PID)
		if err != nil || sample.PhysFootprintBytes == 0 {
			t.Fatalf("GUI memory sample unavailable for PID %d: %v", gui.PID, err)
		}
		sample.ElapsedSec = time.Since(launched).Seconds()
		sample.UTCMillis = time.Now().UnixMilli()
		receipt.Samples = append(receipt.Samples, sample)
		if time.Since(ready) < guiIdleWarmup {
			receipt.StartupPeakBytes = max(receipt.StartupPeakBytes, sample.LifetimeMaxPhysFootprintBytes)
		}
		if time.Since(ready) >= guiIdleObservation {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
	}

	probe, err := os.ReadFile(filepath.Join(probeDir, "gui-"+strconv.Itoa(gui.PID)+".runtime.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var paintIntervals []historyPaintInterval
	var previousProbe, lastPaint int64
	for line := range bytes.SplitSeq(probe, []byte("\n")) {
		var sample probeRuntimeRow
		if json.Unmarshal(line, &sample) == nil && sample.PID == gui.PID && sample.Cache != nil {
			receipt.Runtime = sample
			if sample.Cache.LastHistoryPaint > lastPaint {
				lastPaint = sample.Cache.LastHistoryPaint
				// A runtime sample reports the latest completed paint. Other
				// frames may have started since the previous runtime sample.
				paintIntervals = append(paintIntervals, historyPaintInterval{
					from: previousProbe, settledAt: lastPaint + guiIdleQuiet.Milliseconds(),
				})
			}
			previousProbe = sample.UTCMillis
		}
	}
	if len(paintIntervals) == 0 {
		t.Fatal("no History paint was recorded")
	}
	receipt.measureQuietSamples(ready.Add(guiIdleWarmup), paintIntervals)
	cache := receipt.Runtime.Cache
	if receipt.Runtime.PID != gui.PID || receipt.Runtime.UTCMillis < ready.Add(guiIdleWarmup).UnixMilli() ||
		cache == nil || cache.Entries != 50 ||
		cache.ImageOwners != manifest.ImageCount || cache.DetailReads != 0 || cache.SelectedOriginals != 1 {
		t.Fatalf("history image workload incomplete: %+v", receipt.Runtime)
	}
	events, err := ReadOriginalReadyEvents(probeDir, "gui", gui.PID, launched.UnixMilli())
	if err != nil || len(events) == 0 {
		t.Fatalf("selected original was not decoded: %v", err)
	}
	receipt.SelectedOriginal = events[len(events)-1]
	if receipt.SelectedOriginal.Width != manifest.Images[0].Width || receipt.SelectedOriginal.Height != manifest.Images[0].Height {
		t.Fatalf("selected preview dimensions changed: %+v", receipt.SelectedOriginal)
	}
	after, status, err := session.waitRoleReady(ctx, "gui", true)
	if err != nil || after.PID != gui.PID || status.SetupRequired {
		t.Fatalf("measured GUI stopped showing History: %v", err)
	}
	receipt.Attribution, _ = sampler.CaptureAttribution(ctx, "visible-history-idle", map[string]int{"gui": gui.PID})
	t.Logf("GUI idle max %d bytes over %d samples, longest idle run %d, startup peak %d bytes",
		receipt.IdleMaxBytes, receipt.IdleSamples, receipt.LongestIdleRun, receipt.StartupPeakBytes)
	if receipt.LongestIdleRun < guiIdleSamples {
		t.Errorf("GUI did not provide %d consecutive idle samples", guiIdleSamples)
	}
	if receipt.IdleMaxBytes >= receipt.LimitBytes {
		t.Errorf("GUI idle footprint exceeds budget by %d bytes", receipt.IdleMaxBytes-receipt.LimitBytes)
	}
}

func (r *desktopIdleMemoryReceipt) measureQuietSamples(warmupEnd time.Time, paints []historyPaintInterval) {
	streak := 0
	for i := range r.Samples {
		sample := &r.Samples[i]
		for len(paints) > 0 && paints[0].settledAt <= sample.UTCMillis {
			paints = paints[1:]
		}
		if sample.UTCMillis < warmupEnd.UnixMilli() {
			sample.Phase = "startup"
			continue
		}
		r.PostWarmupPeak = max(r.PostWarmupPeak, sample.PhysFootprintBytes)
		if sample.UTCMillis > r.Runtime.UTCMillis || len(paints) > 0 && paints[0].from <= sample.UTCMillis {
			sample.Phase = "settling"
			streak = 0
			continue
		}
		sample.Phase = "idle"
		r.IdleSamples++
		streak++
		r.LongestIdleRun = max(r.LongestIdleRun, streak)
		r.IdleMaxBytes = max(r.IdleMaxBytes, sample.PhysFootprintBytes)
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
