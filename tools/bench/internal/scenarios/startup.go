package scenarios

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/internal/benchstartup"
	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
)

// The tray requests the GUI while service acquisition waits for native
// readiness. Each interval starts at its own prerequisite on that branch.
var startupMilestones = [...]struct {
	stage, from benchstartup.Stage
	metric      string
	note        string
}{
	{benchstartup.TrayEntered, "", "launch_to_tray_entry_ms", "Launcher preparation and tray process startup through entry to the tray role."},
	{benchstartup.TrayReady, benchstartup.TrayEntered, "tray_entry_to_native_ready_ms", "Tray role and native runtime initialization through opening the native readiness gate."},
	{benchstartup.ServiceStart, benchstartup.TrayReady, "tray_ready_to_service_start_ms", "Startup command dispatch and profile admission before service acquisition, after the tray readiness gate."},
	{benchstartup.ServiceReady, benchstartup.ServiceStart, "service_start_to_ready_ms", "Service acquisition, including Engine startup and the readiness probe."},
	{benchstartup.GUIRequested, benchstartup.TrayEntered, "tray_entry_to_gui_request_ms", "Tray entry to the main window request. This branch can overlap native initialization and service acquisition."},
	{benchstartup.HistoryStart, benchstartup.GUIRequested, "gui_request_to_history_start_ms", "Main window startup, including any wait for service readiness before the successful initial history load."},
	{benchstartup.QueryStart, benchstartup.HistoryStart, "history_start_to_query_ms", "Initial service status and history revision reads."},
	{benchstartup.QueryReady, benchstartup.QueryStart, "history_query_ms", "First history page request and response decoding."},
	{benchstartup.MetadataReady, benchstartup.QueryReady, "history_query_to_metadata_ready_ms", "Row projection and auxiliary configuration, tag and device reads."},
	{benchstartup.HistoryApplied, benchstartup.MetadataReady, "metadata_ready_to_history_applied_ms", "Dispatch to the UI thread and application of the history page."},
}

const (
	startupDisplayMetric = "history_applied_to_visible_ms"
	startupTotalMetric   = "launch_to_home_ready_ms"
)

func configureStartupScenario(opts *Options) error {
	if !slices.Contains(opts.Suite, ScenarioFgStartup) {
		if slices.Contains(opts.Datasets, fixture.PresetStartup10K) {
			return fmt.Errorf("dataset %s requires --suite %s", fixture.PresetStartup10K, ScenarioFgStartup)
		}
		return nil
	}
	if len(opts.Suite) != 1 {
		return fmt.Errorf("run %s separately from other scenarios", ScenarioFgStartup)
	}
	if opts.Track == TrackProduction {
		return fmt.Errorf("%s requires the interactive track", ScenarioFgStartup)
	}
	opts.Track = TrackInteractive
	if len(opts.Datasets) == 0 {
		opts.Datasets = []fixture.Preset{fixture.PresetStartup10K}
	}
	if len(opts.Datasets) != 1 || opts.Datasets[0] != fixture.PresetStartup10K {
		return fmt.Errorf("%s requires --dataset %s", ScenarioFgStartup, fixture.PresetStartup10K)
	}
	return nil
}

func (r *runner) runFgStartup(ctx context.Context) (res report.ScenarioResult) {
	dataset := fixture.PresetStartup10K
	res = report.ScenarioResult{
		ID:      ScenarioFgStartup,
		Dataset: string(dataset),
		Track:   string(TrackInteractive),
		Preset:  string(r.opts.Profile),
		Status:  "PASS",
	}
	sess, err := newBenchSession(ctx, r.opts.Binaries.Unic, r.opts.Binaries.UnicdProbe, r.opts.Binaries.DesktopE2EProbe, "normal", true, "")
	if err != nil {
		res.Status, res.Error = "FAIL", err.Error()
		return res
	}
	defer func() {
		if err := sess.teardown(r.opts.KeepProfile); err != nil {
			res.Status = "FAIL"
			res.Error = strings.TrimSpace(res.Error + "\n" + err.Error())
		}
	}()
	r.logf("seeding %s history outside the startup timer", dataset)
	if err := sess.seed(ctx, r.fixtureDirs[dataset], r.manifests[dataset]); err != nil {
		res.Status, res.Error = "FAIL", err.Error()
		return res
	}

	samples := make(map[string][]float64)
	for round := 1; round <= r.opts.Repetitions; round++ {
		r.logf("running %s [round=%d/%d]", ScenarioFgStartup, round, r.opts.Repetitions)
		res.Rounds = round
		metrics, err := sess.measureColdStartup(ctx)
		if metrics != nil {
			for name, ms := range metrics {
				samples[name] = append(samples[name], ms)
			}
			r.logf("cold startup history ready in %.1f ms", metrics[startupTotalMetric])
		}
		if err != nil {
			res.Status, res.Error = "FAIL", fmt.Sprintf("round %d: %v", round, err)
			break
		}
	}
	if len(samples) > 0 {
		res.Latencies = make(map[string]report.LatencyMetric, len(samples))
		for _, milestone := range startupMilestones {
			name := milestone.metric
			res.Latencies[name] = summarizeLatency(name, samples[name], milestone.note)
		}
		res.Latencies[startupDisplayMetric] = summarizeLatency(startupDisplayMetric, samples[startupDisplayMetric], "Applied history page to its seeded row visible to window automation; includes polling.")
		res.Latencies[startupTotalMetric] = summarizeLatency(startupTotalMetric, samples[startupTotalMetric], "Process-cold launcher start to its seeded row visible to window automation; excludes display scanout.")
	}
	return res
}

func (s *benchSession) measureColdStartup(ctx context.Context) (metrics map[string]float64, err error) {
	if err := s.requireStopped(ctx); err != nil {
		return nil, err
	}
	s.startupDir, err = os.MkdirTemp(s.profile.HomeDir, "startup-")
	if err != nil {
		return nil, fmt.Errorf("create startup timing directory: %w", err)
	}
	defer func() { s.startupDir = "" }()
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		for _, role := range []string{"gui", "tray", "quick-panel"} {
			_, _ = s.roleProbe(cleanupCtx, role)
		}
		cleanupErr := s.teardown(true)
		err = errors.Join(err, cleanupErr)
		if cleanupErr == nil {
			clear(s.trackedPIDs)
		}
	}()

	startupCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	auto := &automationClient{socket: filepath.Join(s.profile.HomeDir, "automation.sock")}
	started := time.Now()
	if _, err := s.runDesktop(startupCtx); err != nil {
		return nil, err
	}
	if err := auto.waitHistoryRow(startupCtx, fixture.StartupHistoryMarker); err != nil {
		return nil, err
	}
	observed := time.Now()

	gui, status, err := s.waitRoleReady(startupCtx, "gui", true)
	if err != nil {
		return nil, fmt.Errorf("verify startup GUI ownership: %w", err)
	}
	if status.SetupRequired {
		return nil, errors.New("startup opened first-run setup")
	}
	if runtime.GOOS == "windows" {
		if err := waitVisibleWindowsHWND(startupCtx, gui.PID); err != nil {
			return nil, err
		}
	}
	tray, err := s.roleProbe(startupCtx, "tray")
	if err != nil {
		return nil, fmt.Errorf("verify startup tray ownership: %w", err)
	}
	svc, err := s.service(startupCtx)
	if err != nil {
		return nil, fmt.Errorf("verify startup service: %w", err)
	}
	if err := verifyServiceOwnership(svc, s.profile.HomeDir); err != nil {
		return nil, err
	}
	s.trackPID(svc.PID, s.profile.UnicdBin)
	return readStartupTimings(s.startupDir, started, observed, tray.PID, gui.PID)
}

func readStartupTimings(dir string, started, observed time.Time, trayPID, guiPID int) (map[string]float64, error) {
	total := observed.Sub(started)
	first := started.UnixNano()
	last := first + total.Nanoseconds()
	const clockTolerance = int64(5 * time.Millisecond)
	if delta := observed.UnixNano() - last; delta < -clockTolerance || delta > clockTolerance {
		return nil, errors.New("wall clock shifted during startup measurement")
	}
	ms := func(ns int64) float64 { return float64(ns) / float64(time.Millisecond) }
	metrics := make(map[string]float64, len(startupMilestones)+2)
	timestamps := map[benchstartup.Stage]int64{"": first}
	for _, milestone := range startupMilestones {
		data, err := os.ReadFile(filepath.Join(dir, string(milestone.stage)+".json"))
		if err != nil {
			return nil, fmt.Errorf("read startup milestone %s: %w", milestone.stage, err)
		}
		var event benchstartup.Event
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, fmt.Errorf("decode startup milestone %s: %w", milestone.stage, err)
		}
		expectedPID := guiPID
		switch milestone.stage {
		case benchstartup.TrayEntered, benchstartup.TrayReady, benchstartup.ServiceStart, benchstartup.ServiceReady, benchstartup.GUIRequested:
			expectedPID = trayPID
		}
		if event.PID != expectedPID {
			return nil, fmt.Errorf("startup milestone %s has an unexpected process", milestone.stage)
		}
		from, ok := timestamps[milestone.from]
		if !ok || event.UnixNano < from || event.UnixNano > last {
			return nil, fmt.Errorf("startup milestone %s falls outside its interval after %q", milestone.stage, milestone.from)
		}
		metrics[milestone.metric] = ms(event.UnixNano - from)
		timestamps[milestone.stage] = event.UnixNano
	}
	// The GUI waits for the Helper's start-runtime reply before opening History.
	if timestamps[benchstartup.HistoryStart] < timestamps[benchstartup.ServiceReady] {
		return nil, errors.New("startup history load preceded service readiness")
	}
	metrics[startupDisplayMetric] = ms(last - timestamps[benchstartup.HistoryApplied])
	metrics[startupTotalMetric] = ms(total.Nanoseconds())
	return metrics, nil
}

func (s *benchSession) requireStopped(ctx context.Context) error {
	for _, role := range []string{"gui", "tray", "quick-panel"} {
		probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, err := s.roleProbe(probeCtx, role)
		cancel()
		if err == nil {
			return fmt.Errorf("cold startup requires the %s role to be stopped", role)
		}
		if !strings.Contains(err.Error(), "desktop role unavailable") {
			return fmt.Errorf("cannot verify that %s role is stopped: %w", role, err)
		}
	}
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", s.profile.SocketPath)
	if err == nil {
		_ = conn.Close()
		return errors.New("cold startup requires unicd to be stopped")
	}
	if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ECONNREFUSED) &&
		(runtime.GOOS != "windows" || !errors.Is(err, syscall.Errno(10061))) {
		return fmt.Errorf("cannot verify that unicd is stopped: %w", err)
	}
	return nil
}
