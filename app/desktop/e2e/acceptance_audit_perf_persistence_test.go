package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

// Failure inventory is kept in cases/audit-perf-persistence.txtar. The case
// exercises production service processes without opening native windows.
func scenarioAuditPerfPersistence(t *testing.T) {
	root, err := filepath.Abs("../../..")
	must(t, err)
	private := os.Getenv("UNIC_DESKTOP_E2E_CASE_PRIVATE")
	if private == "" {
		private = t.TempDir()
	}
	must(t, os.MkdirAll(private, 0o700))
	base, err := os.MkdirTemp("", "uc-audit-perf-persist-")
	must(t, err)
	base, err = filepath.EvalSymlinks(base)
	must(t, err)
	bin := filepath.Join(private, "bin")
	must(t, os.MkdirAll(bin, 0o700))
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	race := runtime.GOOS != "windows" || runtime.GOARCH != "arm64"
	const diskLimit = 32 << 20
	receipt := map[string]any{
		"status": "FAIL", "source_head": os.Getenv("UNIC_DESKTOP_E2E_SOURCE_HEAD"),
		"os": runtime.GOOS, "arch": runtime.GOARCH, "race_detector": race,
		"disk_limit_bytes": diskLimit,
		"fixture":          "production unicd and nonvisual Desktop roles; private audit disk limit",
		"not_run":          []string{"native_gui_window", "system_clipboard", "physical_power_loss", "cross_os_vm", "external_proc_plugin", "lua_plugin_invocations"},
	}
	checks := []string{}
	snapshots := map[string]any{}
	var profile *auditPerfProfile
	defer func() {
		clean := true
		if profile != nil {
			if t.Failed() {
				for _, child := range profile.owned {
					if !strings.Contains(filepath.Base(child.log), "unicd") {
						continue
					}
					if raw, readErr := os.ReadFile(child.log); readErr == nil && len(raw) > 0 {
						if len(raw) > 6000 {
							raw = raw[len(raw)-6000:]
						}
						t.Logf("private unicd diagnostic tail: %s", raw)
					}
				}
			}
			if err := profile.close(); err != nil {
				t.Error(err)
				clean = false
			}
		}
		if err := os.RemoveAll(base); err != nil {
			t.Error(err)
			clean = false
		}
		receipt["checks"] = checks
		receipt["snapshots"] = snapshots
		receipt["cleanup"] = "PASS"
		if !clean {
			receipt["cleanup"] = "FAIL"
		}
		if !t.Failed() {
			receipt["status"] = "PASS"
		}
		raw, _ := json.MarshalIndent(receipt, "", "  ")
		must(t, os.WriteFile(filepath.Join(private, "manifest.json"), append(raw, '\n'), 0o600))
	}()
	binaries := map[string]string{}
	for _, spec := range []struct{ name, tags, pkg string }{
		{"unic", "", "./app/service/cmd/unic"},
		{"unicd", "unic_e2e", "./app/service/cmd/unicd"},
		{"unic-desktop", "desktop_e2e", "./app/desktop/cmd/unic-desktop"},
	} {
		args := []string{"build"}
		if race {
			args = append(args, "-race")
		}
		if spec.tags != "" {
			args = append(args, "-tags", spec.tags)
		}
		path := filepath.Join(bin, spec.name+suffix)
		args = append(args, "-o", path, spec.pkg)
		cmd := exec.Command("go", args...)
		cmd.Dir = root
		out, buildErr := cmd.CombinedOutput()
		if buildErr != nil {
			t.Fatalf("build %s: %v\n%s", spec.name, buildErr, out)
		}
		binaries[spec.name] = hash(t, path)
	}
	receipt["binary_sha256"] = binaries

	profile = newAuditPerfProfile(t, base, private, bin, suffix, "normal", binaries["unic-desktop"])
	profile.env = append(profile.env, "UNIC_E2E_AUDIT_MAX_DISK_BYTES=33554432")
	profile.initialize()
	startMs := time.Now().Add(-time.Second).UnixMilli()
	profile.startService()
	profile.startDesktop()
	gui := profile.waitRole("gui")
	help := profile.waitRole("helper")
	panel := profile.startPanelFixture()
	profile.waitPerfRoles("system.gui", "system.helper", "system.quick_panel")
	time.Sleep(5100 * time.Millisecond) // Include a regular GUI-present sample.

	pulseRanges := make(map[string][2]int64, 2)
	for _, role := range []string{"cue", "stack"} {
		pulseStart := time.Now().Add(-time.Millisecond).UnixMilli()
		child := profile.launch("unic-desktop", "--role", role)
		identity := profile.waitRole(role)
		if identity.PID != child.cmd.Process.Pid {
			t.Fatalf("%s fixture PID does not match its registration", role)
		}
		profile.command(role, "burn-cpu")
		profile.command(role, "quit")
		profile.waitGone(role, identity.PID)
		pulseRanges[role] = [2]int64{pulseStart, time.Now().Add(time.Millisecond).UnixMilli()}
	}
	profile.command("gui", "close")
	profile.waitGone("gui", gui.PID)
	active := profile.waitActiveBackground()
	snapshots["background_active_before_restart"] = active
	assertBackgroundRoles(t, active.BackgroundWindow, "active", []string{"system.unicd", "system.helper", "system.quick_panel"}, nil)
	// Retiring the panel keeps earlier samples and adds measured zero
	// contribution at subsequent GUI-free ticks.
	profile.command("quick-panel", "quit")
	profile.waitGone("quick-panel", panel.PID)
	panelExited := profile.snapshot()
	snapshots["background_panel_exited"] = panelExited
	exitedPanel := findPerfRole(t, panelExited, "system.quick_panel")
	if exitedPanel.Running || exitedPanel.PID != 0 || exitedPanel.CurrentCPUPercent != 0 || exitedPanel.CurrentMemoryBytes != 0 || exitedPanel.PeakMemoryBytes == 0 {
		t.Fatalf("panel exit did not clear live usage and retain the peak: %+v", exitedPanel)
	}
	beforeIdle := auditPerfBackgroundRole(t, panelExited.BackgroundWindow, "system.quick_panel")
	var panelIdle engineapi.AuditPluginPerfResult
	eventually(t, func() bool {
		panelIdle = profile.snapshot()
		return panelIdle.BackgroundWindow != nil && panelIdle.BackgroundWindow.SampleCount > panelExited.BackgroundWindow.SampleCount
	})
	snapshots["background_panel_absent_at_tick"] = panelIdle
	afterIdle := auditPerfBackgroundRole(t, panelIdle.BackgroundWindow, "system.quick_panel")
	if afterIdle.SampleCount != beforeIdle.SampleCount || afterIdle.PeakMemoryBytes != beforeIdle.PeakMemoryBytes ||
		afterIdle.AvgMemoryBytes >= beforeIdle.AvgMemoryBytes {
		t.Fatalf("absent panel tick did not lower the background average while retaining prior readings: before=%+v after=%+v", beforeIdle, afterIdle)
	}

	replacementPanel := profile.startPanelFixture()
	if replacementPanel.PID == panel.PID {
		t.Fatal("replacement panel reused the retired fixture PID")
	}
	panel = replacementPanel
	profile.waitPerfRoles("system.quick_panel")
	reopenedPanel := findPerfRole(t, profile.snapshot(), "system.quick_panel")
	if !reopenedPanel.Running || reopenedPanel.PID != panel.PID || reopenedPanel.CurrentMemoryBytes == 0 {
		t.Fatalf("replacement panel was not sampled as the live process: %+v", reopenedPanel)
	}
	checks = append(checks, "Quick Panel exit clears current usage, its absent tick lowers the background average, and the new PID registers independently")

	profile.command("helper", "open-gui")
	profile.waitRole("gui")
	completed := profile.snapshot()
	snapshots["completed_before_restart"] = completed
	assertBackgroundRoles(t, completed.BackgroundWindow, "completed", []string{"system.unicd", "system.helper", "system.quick_panel"}, nil)
	for _, id := range []string{"system.gui", "system.cue", "system.stack"} {
		row := findPerfRole(t, completed, id)
		if row.PeakMemoryBytes == 0 {
			t.Fatalf("%s has no pre-restart memory peak", id)
		}
	}
	checks = append(checks, "GUI, Cue, Stack and all resident roles sampled before service restart")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	must(t, profile.client.SetAuditRetention(ctx, 7))
	traceID, captureErr := profile.client.RecordCaptureBlock(ctx, engineapi.CaptureBlockReport{OSMarker: "concealed"})
	must(t, captureErr)
	if traceID == "" {
		t.Fatal("capture block did not create a trace ID")
	}
	beforeList, listErr := profile.client.ListAuditTraces(ctx, engineapi.AuditListQuery{Limit: 1})
	cancel()
	must(t, listErr)
	if beforeList.Availability.DiskLimitBytes != diskLimit || beforeList.Availability.RetentionDays != 7 || beforeList.Availability.DiskBytes <= 0 || beforeList.Availability.DiskBytes > diskLimit {
		t.Fatalf("audit shared retention or disk accounting before restart: %+v", beforeList.Availability)
	}
	receipt["audit_availability_before_restart"] = beforeList.Availability

	// Stop UI owners first. A new zero-sample GUI-free interval must not replace
	// the completed interval that is about to be persisted.
	for _, role := range []struct {
		name string
		pid  int
	}{{"gui", profile.waitRole("gui").PID}, {"quick-panel", panel.PID}, {"helper", help.PID}} {
		profile.command(role.name, "quit")
		profile.waitGone(role.name, role.pid)
	}
	historicUntilMs := time.Now().UnixMilli()
	oldServicePID := profile.servicePID()
	ctx, cancel = context.WithTimeout(context.Background(), 6*time.Second)
	service, serviceErr := profile.client.Service(ctx)
	must(t, serviceErr)
	must(t, profile.client.StopService(ctx, service.ID))
	cancel()
	exited(t, oldServicePID)
	time.Sleep(1200 * time.Millisecond)
	profile.startService()
	newServicePID := profile.servicePID()
	if newServicePID == oldServicePID {
		t.Fatal("restart reused the old service PID")
	}
	receipt["service_pids"] = map[string]int{"before": oldServicePID, "after": newServicePID}
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	crossRestart, crossErr := profile.client.GetAuditPluginPerf(ctx, engineapi.AuditPluginPerfQuery{SinceMs: startMs, UntilMs: time.Now().UnixMilli(), Runtime: "all"})
	cancel()
	must(t, crossErr)
	snapshots["cross_restart_with_gap"] = crossRestart
	if len(crossRestart.ChartGaps) != len(crossRestart.TimestampsMs) {
		t.Fatalf("gap flags and timestamps differ: %d != %d", len(crossRestart.ChartGaps), len(crossRestart.TimestampsMs))
	}
	var hasServiceGap bool
	for _, gap := range crossRestart.ChartGaps {
		if gap {
			hasServiceGap = true
			break
		}
	}
	if !hasServiceGap {
		t.Fatal("cross-restart chart has no explicit observation gap")
	}
	checks = append(checks, "cross-restart chart explicitly marks an observation gap")

	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	historical, historyErr := profile.client.GetAuditPluginPerf(ctx, engineapi.AuditPluginPerfQuery{SinceMs: startMs, UntilMs: historicUntilMs, Runtime: "all"})
	cancel()
	must(t, historyErr)
	snapshots["historical_after_restart"] = historical
	if len(historical.TimestampsMs) == 0 || historical.TimestampsMs[0] < startMs || historical.TimestampsMs[len(historical.TimestampsMs)-1] > historicUntilMs {
		t.Fatalf("historical query lost samples or crossed requested bounds: %+v", historical.TimestampsMs)
	}
	for _, id := range []string{"system.unicd", "system.gui", "system.helper", "system.quick_panel", "system.cue", "system.stack"} {
		row := findPerfRole(t, historical, id)
		if row.Running || row.PID != 0 || row.CurrentCPUPercent != 0 || row.CurrentMemoryBytes != 0 || row.PeakMemoryBytes == 0 {
			t.Fatalf("%s historical row lost peak or retained live state: %+v", id, row)
		}
	}
	builtin := findPerfRole(t, historical, "builtin.classify")
	if builtin.Runtime != "builtin" || builtin.Running || builtin.CurrentCPUPercent != 0 {
		t.Fatalf("built-in plugin history was not restored as historical: %+v", builtin)
	}
	for _, id := range []string{"system.cue", "system.stack"} {
		row := findPerfRole(t, historical, id)
		if !auditPerfHasMemoryExit(row.MemorySeries) {
			t.Fatalf("%s historical series lost its active-to-zero exit", id)
		}
	}
	checks = append(checks, "restart restored exact historical core and built-in samples and on-demand exit boundaries")
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	cueOnly, cueOnlyErr := profile.client.GetAuditPluginPerf(ctx, engineapi.AuditPluginPerfQuery{SinceMs: pulseRanges["cue"][0], UntilMs: pulseRanges["cue"][1], Runtime: "core"})
	cancel()
	must(t, cueOnlyErr)
	snapshots["cue_custom_subrange_after_restart"] = cueOnly
	if len(cueOnly.TimestampsMs) == 0 || cueOnly.TimestampsMs[0] < pulseRanges["cue"][0] || cueOnly.TimestampsMs[len(cueOnly.TimestampsMs)-1] > pulseRanges["cue"][1] {
		t.Fatalf("custom Cue range crossed bounds or lost samples: %+v", cueOnly.TimestampsMs)
	}
	findPerfRole(t, cueOnly, "system.cue")
	carriedService := findPerfRole(t, cueOnly, "system.unicd")
	if !carriedService.MemorySupported || len(carriedService.MemorySeries) != len(cueOnly.TimestampsMs) || carriedService.MemorySeries[0] == 0 {
		t.Fatalf("historical Cue range lost the service memory baseline: %+v", carriedService)
	}
	for i, total := range cueOnly.TotalMemorySeries {
		var sum uint64
		for _, row := range cueOnly.Plugins {
			if row.MemorySupported {
				if len(row.MemorySeries) != len(cueOnly.TimestampsMs) {
					t.Fatalf("%s has an incomplete memory series", row.ID)
				}
				sum += row.MemorySeries[i]
			}
		}
		if total != sum {
			t.Fatalf("historical memory total at %d is %d, want %d", i, total, sum)
		}
	}
	for _, row := range cueOnly.Plugins {
		if row.ID == "system.stack" {
			t.Fatal("custom Cue range included the later Stack pulse")
		}
	}
	checks = append(checks, "custom historical subrange keeps resident memory baselines and excludes the later Stack pulse")
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	_, invalidPerfErr := profile.client.GetAuditPluginPerf(ctx, engineapi.AuditPluginPerfQuery{SinceMs: historicUntilMs + 1, UntilMs: startMs})
	cancel()
	if invalidPerfErr == nil {
		t.Fatal("reversed performance interval was accepted")
	}
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	_, invalidBGErr := profile.client.GetAuditBackgroundPerf(ctx, engineapi.AuditBackgroundPerfQuery{SinceMs: historicUntilMs + 1, UntilMs: startMs})
	cancel()
	if invalidBGErr == nil {
		t.Fatal("reversed background interval was accepted")
	}
	checks = append(checks, "both historical endpoints reject reversed time ranges")
	futureSince := time.Now().Add(2 * time.Second).UnixMilli()
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	future, futureErr := profile.client.GetAuditPluginPerf(ctx, engineapi.AuditPluginPerfQuery{SinceMs: futureSince, UntilMs: futureSince + 1000, Runtime: "core"})
	cancel()
	must(t, futureErr)
	snapshots["future_empty_range_live_hosts"] = future
	if len(future.TimestampsMs) != 0 {
		t.Fatal("future interval unexpectedly contains samples")
	}
	liveService := findPerfRole(t, future, "system.unicd")
	if !liveService.Running || liveService.PID == 0 || liveService.CurrentMemoryBytes == 0 || liveService.AvgCPUPercent != 0 || liveService.PeakCPUPercent != 0 {
		t.Fatalf("current service missing from empty live interval: %+v", liveService)
	}
	checks = append(checks, "empty live range keeps current host row without inventing averages")

	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	background, bgErr := profile.client.GetAuditBackgroundPerf(ctx, engineapi.AuditBackgroundPerfQuery{SinceMs: startMs, UntilMs: historicUntilMs, Limit: 20})
	cancel()
	must(t, bgErr)
	snapshots["background_history_after_restart"] = background
	if len(background.Sessions) == 0 {
		t.Fatal("background session disappeared after restart")
	}
	var matchedPeriod *engineapi.AuditBackgroundPerfWindow
	for i := range background.Sessions {
		period := &background.Sessions[i]
		if period.Status == "completed" &&
			auditPerfNearMillis(period.StartedAtMs, completed.BackgroundWindow.StartedAtMs) &&
			auditPerfNearMillis(period.EndedAtMs, completed.BackgroundWindow.EndedAtMs) &&
			period.SampleCount == completed.BackgroundWindow.SampleCount &&
			auditPerfNearMillis(period.DurationMs, completed.BackgroundWindow.DurationMs) {
			assertBackgroundRoles(t, period, "completed", []string{"system.unicd", "system.helper", "system.quick_panel"}, nil)
			persistedPanel := auditPerfBackgroundRole(t, period, "system.quick_panel")
			completedPanel := auditPerfBackgroundRole(t, completed.BackgroundWindow, "system.quick_panel")
			if persistedPanel.AvgMemoryBytes != completedPanel.AvgMemoryBytes || persistedPanel.PeakMemoryBytes != completedPanel.PeakMemoryBytes {
				t.Fatalf("persisted panel contribution differs from the completed window: persisted=%+v completed=%+v", persistedPanel, completedPanel)
			}

			matchedPeriod = period
		}
	}
	if matchedPeriod == nil {
		t.Fatal("completed GUI-free period was not in historical sessions")
	}
	checks = append(checks, "GUI-free historical session survived restart and excluded GUI")
	if matchedPeriod.EndedAtMs-matchedPeriod.StartedAtMs < 2 {
		t.Fatal("completed GUI-free period is too short for a clipped query")
	}
	clippedUntil := matchedPeriod.EndedAtMs - 1
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	clipped, clippedErr := profile.client.GetAuditBackgroundPerf(ctx, engineapi.AuditBackgroundPerfQuery{
		SinceMs: matchedPeriod.StartedAtMs, UntilMs: clippedUntil, Limit: 20,
	})
	cancel()
	must(t, clippedErr)
	snapshots["completed_background_clipped_before_end"] = clipped
	var clippedPeriod *engineapi.AuditBackgroundPerfWindow
	for i := range clipped.Sessions {
		if clipped.Sessions[i].StartedAtMs == matchedPeriod.StartedAtMs {
			clippedPeriod = &clipped.Sessions[i]
			break
		}
	}
	if clippedPeriod == nil || clippedPeriod.Status != "completed" || clippedPeriod.EndedAtMs != clippedUntil ||
		clippedPeriod.DurationMs != clippedUntil-clippedPeriod.StartedAtMs || clippedPeriod.SampleCount == 0 {
		t.Fatalf("clipped completed background period lost its final status or duration: %+v", clipped)
	}
	if clipped.Summary == nil || clipped.Summary.DurationMs != clippedPeriod.DurationMs {
		t.Fatalf("clipped background summary duration differs from its sole session: %+v", clipped.Summary)
	}
	checks = append(checks, "completed background status remains stable when the selected interval ends before completion")

	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	afterList, listErr := profile.client.ListAuditTraces(ctx, engineapi.AuditListQuery{Limit: 1})
	cancel()
	must(t, listErr)
	if afterList.Availability.DiskLimitBytes != diskLimit || afterList.Availability.RetentionDays != 7 || afterList.Availability.DiskBytes <= 0 || afterList.Availability.DiskBytes > diskLimit {
		t.Fatalf("audit shared retention or disk accounting after restart: %+v", afterList.Availability)
	}
	receipt["audit_availability_after_restart"] = afterList.Availability
	checks = append(checks, "performance and trace records share the durable audit capacity and retention setting")

	var exported bytes.Buffer
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	exportErr := profile.client.ExportAudit(ctx, "jsonl", engineapi.AuditListQuery{}, &exported)
	cancel()
	must(t, exportErr)
	if strings.Contains(exported.String(), "system.cue") || strings.Contains(exported.String(), "audit_perf_samples") {
		t.Fatal("trace export includes performance records")
	}
	if !strings.Contains(exported.String(), traceID) {
		t.Fatal("trace export lost the content-free capture trace")
	}
	receipt["trace_export_bytes"] = exported.Len()
	checks = append(checks, "trace JSONL export excludes performance records")

	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	_, clearErr := profile.client.ClearAudit(ctx)
	cancel()
	must(t, clearErr)
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	cleared, clearQueryErr := profile.client.GetAuditPluginPerf(ctx, engineapi.AuditPluginPerfQuery{SinceMs: startMs, UntilMs: historicUntilMs, Runtime: "all"})
	cancel()
	must(t, clearQueryErr)
	snapshots["historical_after_clear"] = cleared
	if len(cleared.TimestampsMs) != 0 {
		t.Fatalf("ClearAudit left %d old performance samples", len(cleared.TimestampsMs))
	}
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	clearedBG, clearBGErr := profile.client.GetAuditBackgroundPerf(ctx, engineapi.AuditBackgroundPerfQuery{SinceMs: startMs, UntilMs: historicUntilMs, Limit: 20})
	cancel()
	must(t, clearBGErr)
	if len(clearedBG.Sessions) != 0 {
		t.Fatalf("ClearAudit left %d old background sessions", len(clearedBG.Sessions))
	}
	snapshots["background_after_clear"] = clearedBG
	checks = append(checks, "ClearAudit removes prior performance and background history")

	// Crash recovery is a separate interval in the cleared audit generation.
	// The service process is owned by this fixture; no host service is touched.
	profile.startDesktop()
	crashGUI := profile.waitRole("gui")
	crashHelper := profile.waitRole("helper")
	crashPanel := profile.startPanelFixture()
	profile.command("gui", "close")
	profile.waitGone("gui", crashGUI.PID)
	crashActive := profile.waitActiveBackground()
	snapshots["background_active_before_crash"] = crashActive
	var committedActive bool
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		queryCtx, queryCancel := context.WithTimeout(context.Background(), time.Second)
		recent, queryErr := profile.client.GetAuditBackgroundPerf(queryCtx, engineapi.AuditBackgroundPerfQuery{
			SinceMs: crashActive.BackgroundWindow.StartedAtMs,
			UntilMs: time.Now().UnixMilli(), Limit: 20,
		})
		queryCancel()
		if queryErr == nil {
			for _, period := range recent.Sessions {
				if period.Status == "active" && period.SampleCount >= 1 {
					committedActive = true
				}
			}
		}
		if committedActive {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !committedActive {
		t.Fatal("active background interval was not durable before crash")
	}
	profile.command("quick-panel", "quit")
	profile.waitGone("quick-panel", crashPanel.PID)
	profile.command("helper", "quit")
	profile.waitGone("helper", crashHelper.PID)
	crashedPID := profile.servicePID()
	process, findErr := os.FindProcess(crashedPID)
	must(t, findErr)
	must(t, process.Kill())
	exited(t, crashedPID)
	time.Sleep(1200 * time.Millisecond)
	profile.startService()
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	interrupted, interruptedErr := profile.client.GetAuditBackgroundPerf(ctx, engineapi.AuditBackgroundPerfQuery{SinceMs: crashActive.BackgroundWindow.StartedAtMs, UntilMs: time.Now().UnixMilli(), Limit: 20})
	cancel()
	must(t, interruptedErr)
	snapshots["background_interrupted_after_crash"] = interrupted
	var foundInterrupted bool
	for _, period := range interrupted.Sessions {
		if period.Status == "interrupted" && period.SampleCount >= 1 && period.EndedAtMs >= period.StartedAtMs {
			foundInterrupted = true
		}
	}
	if !foundInterrupted {
		t.Fatal("crashed service did not preserve an interrupted background interval")
	}
	checks = append(checks, "crash recovery marks the sampled GUI-free interval interrupted")

	receipt["recorded_time_range_ms"] = map[string]int64{"since": startMs, "until": historicUntilMs}
	receipt["available_disk_bytes"] = fmt.Sprintf("%d -> %d", beforeList.Availability.DiskBytes, afterList.Availability.DiskBytes)
}

func auditPerfHasMemoryExit(points []uint64) bool {
	for i := 1; i < len(points); i++ {
		if points[i-1] > 0 && points[i] == 0 {
			return true
		}
	}
	return false
}

func auditPerfNearMillis(a, b int64) bool {
	delta := a - b
	return delta >= -1000 && delta <= 1000
}

func auditPerfBackgroundRole(t *testing.T, window *engineapi.AuditBackgroundPerfWindow, id string) engineapi.AuditBackgroundPerfProcess {
	t.Helper()
	if window != nil {
		for _, row := range window.Processes {
			if row.ID == id {
				return row
			}
		}
	}
	t.Fatalf("missing background performance role %s", id)
	return engineapi.AuditBackgroundPerfProcess{}
}
