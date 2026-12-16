package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

type auditPerfPulse struct {
	Role              string  `json:"role"`
	PID               int     `json:"pid"`
	StartMs           int64   `json:"start_ms"`
	ExitMs            int64   `json:"exit_ms"`
	StartIndex        int     `json:"start_index"`
	ExitIndex         int     `json:"exit_index"`
	ActiveMemoryBytes uint64  `json:"active_memory_bytes"`
	PeakCPUPercent    float64 `json:"peak_cpu_percent"`
	DurationMs        int64   `json:"duration_ms"`
}

// Twelve processes exercise real role ownership. The later API loop is
// deliberately synthetic: each request targets one still-running Stack PID
// to fill the Engine FIFO quickly without claiming 350 OS process exits.
func scenarioAuditPerfPulsesFIFO(t *testing.T) {
	root, err := filepath.Abs("../../..")
	must(t, err)
	private := os.Getenv("UNIC_DESKTOP_E2E_CASE_PRIVATE")
	if private == "" {
		private = t.TempDir()
	}
	must(t, os.MkdirAll(private, 0o700))
	base, err := os.MkdirTemp("", "uc-audit-perf-fifo-")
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
	receipt := map[string]any{
		"status": "FAIL", "source_head": os.Getenv("UNIC_DESKTOP_E2E_SOURCE_HEAD"),
		"os": runtime.GOOS, "arch": runtime.GOARCH, "race_detector": race,
		"fixture": "12 real nonvisual Cue/Stack processes, then synthetic local API events on one live Stack PID",
		"clock":   "isolated unic_e2e service freezes elapsed time during synthetic events",
		"not_run": []string{"native_gui_window", "native_cue_pill_window", "native_stack_window", "browser", "cross_os_vm"},
	}
	snapshots := map[string]engineapi.AuditPluginPerfResult{}
	pulses := make([]auditPerfPulse, 0, 12)
	var profile *auditPerfProfile
	defer func() {
		clean := true
		if profile != nil {
			if err := profile.close(); err != nil {
				t.Error(err)
				clean = false
			}
		}
		if err := os.RemoveAll(base); err != nil {
			t.Error(err)
			clean = false
		}
		receipt["snapshots"] = snapshots
		receipt["real_process_pulses"] = pulses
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
	profile = newAuditPerfProfile(t, base, private, bin, suffix, "lightweight", binaries["unic-desktop"])
	freezeFile := filepath.Join(base, "private-perf-boot-freeze")
	profile.env = append(profile.env, "UNIC_E2E_PERF_BOOT_FREEZE_FILE="+freezeFile)
	profile.initialize()
	profile.startService()
	snapshots["service_initial"] = profile.snapshot()

	for cycle := range 12 {
		role := "cue"
		if cycle%2 == 1 {
			role = "stack"
		}
		id := "system." + role
		cycleStarted := time.Now()
		child := profile.launch("unic-desktop", "--role", role)
		identity := profile.waitRole(role)
		if identity.PID != child.cmd.Process.Pid {
			t.Fatalf("real %s cycle %d PID mismatch", role, cycle)
		}
		profile.waitPerfRoles(id)
		active := profile.snapshot()
		activeRow := findPerfRole(t, active, id)
		if !activeRow.Running || activeRow.PID != identity.PID || !activeRow.MemorySupported || activeRow.CurrentMemoryBytes == 0 {
			t.Fatalf("real %s cycle %d has no active OS memory: %+v", role, cycle, activeRow)
		}
		profile.command(role, "burn-cpu")
		profile.command(role, "quit")
		profile.waitGone(role, identity.PID)
		cycleDuration := time.Since(cycleStarted).Milliseconds()
		exited := profile.snapshot()
		exitedRow := findPerfRole(t, exited, id)
		if exitedRow.Running || exitedRow.PID != 0 || exitedRow.CurrentCPUPercent != 0 || exitedRow.CurrentMemoryBytes != 0 || exitedRow.PeakCPUPercent <= 0 || exitedRow.PeakMemoryBytes == 0 {
			t.Fatalf("real %s cycle %d did not exit cleanly: %+v", role, cycle, exitedRow)
		}
		startIndex, exitIndex := -1, -1
		for i := 1; i < len(exitedRow.MemorySeries); i++ {
			if exitedRow.MemorySeries[i-1] == 0 && exitedRow.MemorySeries[i] > 0 {
				startIndex = i
			}
			if exitedRow.MemorySeries[i-1] > 0 && exitedRow.MemorySeries[i] == 0 {
				exitIndex = i
			}
		}
		if startIndex < 0 || exitIndex <= startIndex {
			t.Fatalf("real %s cycle %d lost its start or exit edge", role, cycle)
		}
		pulses = append(pulses, auditPerfPulse{
			Role: role, PID: identity.PID,
			StartMs: exited.TimestampsMs[startIndex], ExitMs: exited.TimestampsMs[exitIndex],
			StartIndex: startIndex, ExitIndex: exitIndex,
			ActiveMemoryBytes: activeRow.CurrentMemoryBytes, PeakCPUPercent: exitedRow.PeakCPUPercent,
			DurationMs: cycleDuration,
		})
		if cycle == 0 || cycle == 1 || cycle == 11 {
			snapshots[fmt.Sprintf("real_cycle_%02d_active", cycle)] = active
			snapshots[fmt.Sprintf("real_cycle_%02d_exited", cycle)] = exited
		}
	}
	finalReal := profile.snapshot()
	snapshots["after_12_real_lifecycles"] = finalReal
	if len(finalReal.TimestampsMs) > 1024 {
		t.Fatalf("real lifecycle stage unexpectedly exceeded FIFO: %d", len(finalReal.TimestampsMs))
	}
	for _, role := range []string{"cue", "stack"} {
		row := findPerfRole(t, finalReal, "system."+role)
		if len(row.CPUSeries) != len(finalReal.TimestampsMs) || len(row.MemorySeries) != len(finalReal.TimestampsMs) {
			t.Fatalf("%s real pulse series is not aligned", role)
		}
		segments := 0
		for i, value := range row.MemorySeries {
			if value > 0 && (i == 0 || row.MemorySeries[i-1] == 0) {
				segments++
			}
		}
		if segments != 6 {
			t.Fatalf("%s has %d memory pulses, want 6", role, segments)
		}
		for _, pulse := range pulses {
			if pulse.Role != role {
				continue
			}
			start, exit := pulse.StartIndex, pulse.ExitIndex
			if start < 0 || exit <= start || exit >= len(finalReal.TimestampsMs) ||
				row.MemorySeries[start] == 0 || row.MemorySeries[exit] != 0 || row.CPUSeries[exit] != 0 {
				t.Fatalf("%s real pulse boundary lost: %+v", role, pulse)
			}
			for i := exit; i < nextPulseStartIndex(pulses, role, exit, len(row.MemorySeries)); i++ {
				if row.CPUSeries[i] != 0 || row.MemorySeries[i] != 0 {
					t.Fatalf("%s has false usage in idle gap at index %d", role, i)
				}
			}
		}
	}

	// The Stack process remains alive. These API events are synthetic state
	// transitions on its real PID, solely to exercise the 1,024-point FIFO.
	live := profile.launch("unic-desktop", "--role", "stack")
	identity := profile.waitRole("stack")
	if identity.PID != live.cmd.Process.Pid {
		t.Fatal("synthetic FIFO target is not the live Stack process")
	}
	profile.waitPerfRoles("system.stack")
	beforeFIFO := profile.snapshot()
	snapshots["fifo_before_synthetic_events"] = beforeFIFO
	const pairs = 350
	stressStart := time.Now()
	// Give both boundaries the same elapsed timestamp even if the separate
	// HTTP requests take several milliseconds. Preserve their FIFO positions.
	must(t, os.WriteFile(freezeFile, nil, 0o600))
	stressCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	for i := range pairs {
		if err := profile.client.UnregisterAuditPerfProcess(stressCtx, "stack", identity.PID); err != nil {
			cancel()
			t.Fatalf("synthetic unregister %d: %v", i, err)
		}
		if err := profile.client.RegisterAuditPerfProcess(stressCtx, "stack", identity.PID); err != nil {
			cancel()
			t.Fatalf("synthetic register %d: %v", i, err)
		}
	}
	cancel()
	must(t, os.Remove(freezeFile))
	receipt["synthetic_api_events"] = map[string]any{
		"target_role": "stack", "live_pid": identity.PID,
		"register_unregister_pairs": pairs, "calls": pairs * 2,
		"duration_ms": time.Since(stressStart).Milliseconds(),
		"description": "synthetic registration state changes on one live process, not OS process exits",
	}
	afterFIFO := profile.snapshot()
	snapshots["fifo_after_synthetic_events"] = afterFIFO
	assertAuditPerfFIFO(t, afterFIFO, identity.PID)
	chartCtx, chartCancel := context.WithTimeout(context.Background(), 10*time.Second)
	// Start before the synthetic burst so reprojecting the frozen timestamp
	// against a different response anchor keeps it inside the query.
	narrowSinceMs := finalReal.GeneratedMs
	narrowChart, chartErr := profile.client.GetAuditPluginPerf(chartCtx, engineapi.AuditPluginPerfQuery{
		SinceMs: narrowSinceMs, UntilMs: afterFIFO.GeneratedMs,
	})
	chartCancel()
	must(t, chartErr)
	snapshots["narrow_bucketed_history"] = narrowChart
	if narrowChart.ChartResolutionMs < 1 || len(narrowChart.TimestampsMs) == 0 || len(narrowChart.TimestampsMs) > 1024 || len(narrowChart.ChartGaps) != len(narrowChart.TimestampsMs) {
		t.Fatalf("narrow interval was not bounded and bucketed: resolution=%d points=%d gaps=%d", narrowChart.ChartResolutionMs, len(narrowChart.TimestampsMs), len(narrowChart.ChartGaps))
	}
	for i, atMs := range narrowChart.TimestampsMs {
		if atMs < narrowSinceMs || atMs > afterFIFO.GeneratedMs || i > 0 && atMs < narrowChart.TimestampsMs[i-1] {
			t.Fatalf("narrow bucket %d lies outside the requested ordered interval: %d", i, atMs)
		}
	}
	extraCtx, extraCancel := context.WithTimeout(context.Background(), 5*time.Second)
	must(t, profile.client.UnregisterAuditPerfProcess(extraCtx, "stack", identity.PID))
	must(t, profile.client.RegisterAuditPerfProcess(extraCtx, "stack", identity.PID))
	extraCancel()
	advanced := profile.snapshot()
	snapshots["fifo_after_one_more_pair"] = advanced
	assertAuditPerfFIFO(t, advanced, identity.PID)
	shift := assertAuditPerfFIFOShift(t, afterFIFO, advanced)
	receipt["fifo_shift_positions_after_extra_pair"] = shift
	receipt["fifo_first_timestamp_before_extra_pair_ms"] = afterFIFO.TimestampsMs[0]
	receipt["fifo_first_timestamp_after_extra_pair_ms"] = advanced.TimestampsMs[0]
}

func nextPulseStartIndex(pulses []auditPerfPulse, role string, after, end int) int {
	for _, pulse := range pulses {
		if pulse.Role == role && pulse.StartIndex > after {
			return pulse.StartIndex
		}
	}
	return end
}

func assertAuditPerfFIFO(t *testing.T, result engineapi.AuditPluginPerfResult, stackPID int) {
	t.Helper()
	const limit = 1024
	if len(result.TimestampsMs) != limit || len(result.TotalCPUSeries) != limit || len(result.TotalMemorySeries) != limit {
		t.Fatalf("FIFO lengths are not %d: timestamps=%d total_cpu=%d total_memory=%d", limit, len(result.TimestampsMs), len(result.TotalCPUSeries), len(result.TotalMemorySeries))
	}
	if result.TimestampsMs[limit-1] > result.GeneratedMs {
		t.Fatalf("FIFO timestamp %d is later than generated_ms %d", result.TimestampsMs[limit-1], result.GeneratedMs)
	}
	for i := 1; i < limit; i++ {
		if result.TimestampsMs[i] < result.TimestampsMs[i-1] {
			t.Fatalf("FIFO timestamps move backward at %d", i)
		}
	}
	running := []string{}
	for _, row := range result.Plugins {
		if len(row.CPUSeries) != limit || (row.MemorySupported && len(row.MemorySeries) != limit) {
			t.Fatalf("%s series lengths do not match exact FIFO", row.ID)
		}
		if row.Running && len(row.ID) >= 7 && row.ID[:7] == "system." {
			running = append(running, row.ID)
		}
	}
	slices.Sort(running)
	if !slices.Equal(running, []string{"system.stack", "system.unicd"}) {
		t.Fatalf("current host process list = %v", running)
	}
	stack := findPerfRole(t, result, "system.stack")
	if stack.PID != stackPID || !stack.Running || stack.CurrentMemoryBytes == 0 {
		t.Fatalf("live Stack state lost after FIFO eviction: %+v", stack)
	}
	service := findPerfRole(t, result, "system.unicd")
	if !service.MemorySupported || service.MemorySeries[0] == 0 {
		t.Fatal("running unicd has no left-window memory baseline")
	}
	for _, row := range result.Plugins {
		if row.ID == "system.cue" {
			if row.Running || row.PID != 0 || row.CurrentCPUPercent != 0 || row.CurrentMemoryBytes != 0 {
				t.Fatal("exited Cue appears as a current running process after FIFO eviction")
			}
			for i := range limit {
				if row.CPUSeries[i] != 0 || (row.MemorySupported && row.MemorySeries[i] != 0) {
					t.Fatalf("evicted Cue has false usage at FIFO position %d", i)
				}
			}
		}
	}
	sameMsExit, sameMsStart := 0, 0
	for i := 1; i < limit; i++ {
		if result.TimestampsMs[i] != result.TimestampsMs[i-1] {
			continue
		}
		if stack.MemorySeries[i-1] > 0 && stack.MemorySeries[i] == 0 {
			sameMsExit++
		}
		if stack.MemorySeries[i-1] == 0 && stack.MemorySeries[i] > 0 {
			sameMsStart++
		}
	}
	if sameMsExit == 0 || sameMsStart == 0 {
		t.Fatalf("same-millisecond Stack boundaries missing: exits=%d starts=%d", sameMsExit, sameMsStart)
	}
	for i := range limit {
		cpu := 0.0
		var memory uint64
		for _, row := range result.Plugins {
			cpu += row.CPUSeries[i]
			if row.MemorySupported {
				memory += row.MemorySeries[i]
			}
		}
		if math.Abs(cpu-result.TotalCPUSeries[i]) > 0.03 || memory != result.TotalMemorySeries[i] {
			t.Fatalf("total at FIFO index %d does not equal plugin sum: cpu=%.2f total=%.2f memory=%d total=%d", i, cpu, result.TotalCPUSeries[i], memory, result.TotalMemorySeries[i])
		}
	}
}

func assertAuditPerfFIFOShift(t *testing.T, before, after engineapi.AuditPluginPerfResult) int {
	t.Helper()
	const limit = 1024
	beforeStack := findPerfRole(t, before, "system.stack")
	afterStack := findPerfRole(t, after, "system.stack")
	for shift := 1; shift <= 16; shift++ {
		if slices.Equal(beforeStack.MemorySeries[shift:], afterStack.MemorySeries[:limit-shift]) &&
			slices.Equal(beforeStack.CPUSeries[shift:], afterStack.CPUSeries[:limit-shift]) &&
			slices.Equal(before.TotalMemorySeries[shift:], after.TotalMemorySeries[:limit-shift]) {
			return shift
		}
	}
	t.Fatal("FIFO did not shift its event positions after an additional API pair")
	return 0
}
