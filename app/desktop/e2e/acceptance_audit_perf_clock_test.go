package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

// Failure inventory: rollback projects old points into the future, drops the
// first Cue's exit from the query window, merges two Cue sessions, reverses
// background duration, loses same-millisecond ordering, or leaks the offset
// outside the tagged isolated service. No host clock is changed.
func scenarioAuditPerfClockRollback(t *testing.T) {
	root, err := filepath.Abs("../../..")
	must(t, err)
	private := os.Getenv("UNIC_DESKTOP_E2E_CASE_PRIVATE")
	if private == "" {
		private = t.TempDir()
	}
	must(t, os.MkdirAll(private, 0o700))
	base, err := os.MkdirTemp("", "uc-audit-perf-clock-")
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
		"method":                    "private wall-offset simulation in isolated unic_e2e service; host clock unchanged",
		"offset_after_first_cue_ms": -60000,
		"not_run":                   []string{"host_clock_change", "native_gui_window", "native_cue_pill_window", "browser", "cross_os_vm"},
	}
	snapshots := map[string]engineapi.AuditPluginPerfResult{}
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

	builds := map[string]string{}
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
		builds[spec.name] = hash(t, path)
	}
	receipt["binary_sha256"] = builds
	offsetFile := filepath.Join(base, "private-perf-wall-offset-ms")
	must(t, os.WriteFile(offsetFile, []byte("0\n"), 0o600))
	bootFile := filepath.Join(base, "private-perf-boot-unavailable")
	must(t, os.WriteFile(bootFile, []byte("0\n"), 0o600))
	profile = newAuditPerfProfile(t, base, private, bin, suffix, "normal", builds["unic-desktop"])
	profile.env = append(profile.env, "UNIC_E2E_PERF_WALL_OFFSET_FILE="+offsetFile, "UNIC_E2E_PERF_BOOT_UNAVAILABLE_FILE="+bootFile)
	profile.initialize()
	profile.startService()
	profile.startDesktop()
	gui := profile.waitRole("gui")
	profile.waitRole("helper")
	profile.startPanelFixture()
	profile.waitPerfRoles("system.gui", "system.helper", "system.quick_panel")
	profile.command("gui", "close")
	profile.waitGone("gui", gui.PID)
	backgroundReady := profile.waitActiveBackground()
	snapshots["background_before_first_cue"] = backgroundReady
	assertBackgroundRoles(t, backgroundReady.BackgroundWindow, "active", []string{"system.unicd", "system.helper", "system.quick_panel"}, nil)

	active1, exited1, pid1 := auditPerfClockCuePulse(t, profile)
	snapshots["cue_1_active_before_offset"] = active1
	snapshots["cue_1_exited_before_offset"] = exited1
	assertAuditPerfClockSnapshot(t, exited1)
	starts1, exits1 := auditPerfCuePulsePositions(t, exited1)
	if len(starts1) != 1 || len(exits1) != 1 {
		t.Fatalf("first Cue has %d starts and %d exits before offset", len(starts1), len(exits1))
	}
	assertBackgroundRoles(t, exited1.BackgroundWindow, "active", []string{"system.unicd", "system.helper", "system.quick_panel"}, []string{"system.cue"})
	must(t, os.WriteFile(bootFile, []byte("1\n"), 0o600))
	receipt["boot_clock_unavailable_after_first_cue"] = true

	// Rename within the isolated profile so every tagged read sees a complete
	// decimal value. This never touches the host clock.
	nextOffset := offsetFile + ".next"
	must(t, os.WriteFile(nextOffset, []byte("-60000\n"), 0o600))
	must(t, os.Rename(nextOffset, offsetFile))
	afterOffset := profile.snapshot()
	snapshots["after_offset_before_cue_2"] = afterOffset
	assertAuditPerfClockSnapshot(t, afterOffset)
	startsAfterOffset, exitsAfterOffset := auditPerfCuePulsePositions(t, afterOffset)
	if len(startsAfterOffset) != 1 || len(exitsAfterOffset) != 1 || exitsAfterOffset[0] != exits1[0] {
		t.Fatal("wall rollback filtered or moved the first Cue exit position")
	}

	active2, exited2, pid2 := auditPerfClockCuePulse(t, profile)
	snapshots["cue_2_active_after_offset"] = active2
	snapshots["cue_2_exited_after_offset"] = exited2
	if pid2 == pid1 {
		t.Fatal("second Cue reused the first process PID")
	}
	assertAuditPerfClockSnapshot(t, exited2)
	starts2, exits2 := auditPerfCuePulsePositions(t, exited2)
	if len(starts2) != 2 || len(exits2) != 2 || exits2[0] != exits1[0] || starts2[0] >= exits2[0] || exits2[0] >= starts2[1] || starts2[1] >= exits2[1] {
		t.Fatalf("two Cue pulses merged or lost around rollback: starts=%v exits=%v", starts2, exits2)
	}
	row := findPerfRole(t, exited2, "system.cue")
	for i := exits2[0]; i < starts2[1]; i++ {
		if row.CPUSeries[i] != 0 || row.MemorySeries[i] != 0 {
			t.Fatalf("Cue has false usage in rollback idle gap at position %d", i)
		}
	}
	for i := exits2[1]; i < len(exited2.TimestampsMs); i++ {
		if row.CPUSeries[i] != 0 || row.MemorySeries[i] != 0 {
			t.Fatalf("Cue has false usage after second exit at position %d", i)
		}
	}
	assertBackgroundRoles(t, exited2.BackgroundWindow, "active", []string{"system.unicd", "system.helper", "system.quick_panel"}, []string{"system.cue"})
	if exited2.BackgroundWindow.OnDemand[0].Activations != 2 {
		t.Fatalf("background Cue activations after rollback = %d, want 2", exited2.BackgroundWindow.OnDemand[0].Activations)
	}
	profile.command("helper", "open-gui")
	profile.waitRole("gui")
	completed := profile.snapshot()
	snapshots["gui_reopened_after_offset"] = completed
	assertAuditPerfClockSnapshot(t, completed)
	assertBackgroundRoles(t, completed.BackgroundWindow, "completed", []string{"system.unicd", "system.helper", "system.quick_panel"}, []string{"system.cue"})
	bg := completed.BackgroundWindow
	wallDurationDifference := bg.DurationMs - (bg.EndedAtMs - bg.StartedAtMs)
	if bg.StartedAtMs > bg.EndedAtMs || bg.EndedAtMs > completed.GeneratedMs || bg.DurationMs <= 0 ||
		wallDurationDifference < -1 || wallDurationDifference > 1 || bg.SampleCount < 1 || bg.OnDemand[0].Activations != 2 {
		t.Fatalf("background duration or on-demand count inverted by rollback: %+v", bg)
	}
	receipt["cue_pulse_positions_after_offset"] = map[string]any{"starts": starts2, "exits": exits2}
	receipt["background_duration_ms"] = bg.DurationMs
	receipt["background_sample_count"] = bg.SampleCount
}

func auditPerfClockCuePulse(t *testing.T, profile *auditPerfProfile) (engineapi.AuditPluginPerfResult, engineapi.AuditPluginPerfResult, int) {
	t.Helper()
	child := profile.launch("unic-desktop", "--role", "cue")
	identity := profile.waitRole("cue")
	if identity.PID != child.cmd.Process.Pid {
		t.Fatal("Cue fixture PID differs from launched process")
	}
	profile.waitPerfRoles("system.cue")
	profile.command("cue", "burn-cpu")
	active := profile.snapshot()
	activeCue := findPerfRole(t, active, "system.cue")
	if !activeCue.Running || activeCue.PID != identity.PID || !activeCue.MemorySupported || activeCue.CurrentMemoryBytes == 0 {
		t.Fatalf("Cue has no active OS sample: %+v", activeCue)
	}
	profile.command("cue", "quit")
	profile.waitGone("cue", identity.PID)
	exited := profile.snapshot()
	exitedCue := findPerfRole(t, exited, "system.cue")
	if exitedCue.Running || exitedCue.PID != 0 || exitedCue.CurrentCPUPercent != 0 || exitedCue.CurrentMemoryBytes != 0 || exitedCue.PeakCPUPercent <= 0 || exitedCue.PeakMemoryBytes == 0 {
		t.Fatalf("Cue did not exit with zero current usage and retained peaks: %+v", exitedCue)
	}
	return active, exited, identity.PID
}

func assertAuditPerfClockSnapshot(t *testing.T, snapshot engineapi.AuditPluginPerfResult) {
	t.Helper()
	if len(snapshot.TimestampsMs) == 0 {
		t.Fatal("performance response has no time positions")
	}
	for i := 1; i < len(snapshot.TimestampsMs); i++ {
		if snapshot.TimestampsMs[i] < snapshot.TimestampsMs[i-1] {
			t.Fatalf("performance response time moves backward at position %d", i)
		}
	}
	if last := snapshot.TimestampsMs[len(snapshot.TimestampsMs)-1]; last > snapshot.GeneratedMs {
		t.Fatalf("performance point %d is later than generated_ms %d", last, snapshot.GeneratedMs)
	}
}

func auditPerfCuePulsePositions(t *testing.T, snapshot engineapi.AuditPluginPerfResult) ([]int, []int) {
	t.Helper()
	row := findPerfRole(t, snapshot, "system.cue")
	if len(row.MemorySeries) != len(snapshot.TimestampsMs) || len(row.CPUSeries) != len(snapshot.TimestampsMs) {
		t.Fatal("Cue series lengths do not match exact timeline")
	}
	var starts, exits []int
	for i, value := range row.MemorySeries {
		if value > 0 && (i == 0 || row.MemorySeries[i-1] == 0) {
			starts = append(starts, i)
		}
		if value == 0 && i > 0 && row.MemorySeries[i-1] > 0 {
			exits = append(exits, i)
		}
	}
	return starts, exits
}
