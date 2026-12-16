package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// The process fixture uses real unicd and Desktop role processes. It replaces
// native event loops, so the receipt makes no native-window claim.
func scenarioAuditPerfCueBackground(t *testing.T) {
	root, err := filepath.Abs("../../..")
	must(t, err)
	private := os.Getenv("UNIC_DESKTOP_E2E_CASE_PRIVATE")
	if private == "" {
		private = t.TempDir()
	}
	must(t, os.MkdirAll(private, 0o700))
	base, err := os.MkdirTemp("", "uc-audit-perf-")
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
		"sample_interval_ms": 5000, "fixture": "real unicd and nonvisual Desktop role processes",
		"not_run": []string{"native_gui_window", "native_cue_pill_window", "native_quick_panel_window", "cross_os_vm", "service_restart_while_gui_running"},
	}
	checks := []string{}
	snapshots := map[string]engineapi.AuditPluginPerfResult{}
	profiles := []*auditPerfProfile{}
	defer func() {
		clean := true
		for _, p := range profiles {
			if err := p.close(); err != nil {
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
		{"unicd", "", "./app/service/cmd/unicd"},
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
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("build %s: %v\n%s", spec.name, err, out)
		}
		binaries[spec.name] = hash(t, path)
	}
	receipt["binary_sha256"] = binaries

	normal := newAuditPerfProfile(t, base, private, bin, suffix, "normal", binaries["unic-desktop"])
	profiles = append(profiles, normal)
	normal.initialize()
	normal.startService()
	beforeGUI := normal.snapshot()
	snapshots["service_started_before_first_gui"] = beforeGUI
	if beforeGUI.BackgroundWindow != nil {
		t.Fatal("fresh service created a background window before its first GUI registration")
	}
	normal.startDesktop()
	gui := normal.waitRole("gui")
	helper := normal.waitRole("helper")
	panel := normal.startPanelFixture()
	servicePID := normal.servicePID()
	if gui.PID == helper.PID || gui.PID == panel.PID || gui.PID == servicePID || helper.PID == panel.PID || helper.PID == servicePID || panel.PID == servicePID {
		t.Fatal("normal roles do not have independent process identities")
	}
	normal.waitPerfRoles("system.gui", "system.helper", "system.quick_panel")
	firstGUI := normal.snapshot()
	snapshots["first_gui_registered"] = firstGUI
	if firstGUI.BackgroundWindow != nil {
		t.Fatal("first GUI registration completed a false background window")
	}
	checks = append(checks,
		"fresh service has no background period before or after its first GUI registration",
		"normal mode has separate unicd, GUI, Helper and hidden Quick Panel process identities",
	)

	shortCueStarted := time.Now()
	shortCue := normal.launch("unic-desktop", "--role", "cue")
	cueID := normal.waitRole("cue")
	if cueID.PID != shortCue.cmd.Process.Pid {
		t.Fatalf("Cue role PID differs from launched process: %d != %d", cueID.PID, shortCue.cmd.Process.Pid)
	}
	normal.command("cue", "burn-cpu")
	active := normal.snapshot()
	snapshots["normal_cue_active"] = active
	activeCue := findPerfRole(t, active, "system.cue")
	if !activeCue.Running || activeCue.PID != cueID.PID || !activeCue.MemorySupported || activeCue.CurrentMemoryBytes == 0 {
		t.Fatalf("active short Cue has no live OS memory sample: %+v", activeCue)
	}
	normal.command("cue", "quit")
	normal.waitGone("cue", cueID.PID)
	if lived := time.Since(shortCueStarted); lived >= 5*time.Second {
		t.Fatalf("short Cue lived %s, outside the sub-five-second scenario", lived)
	}
	exitedCue := normal.snapshot()
	snapshots["normal_cue_exited"] = exitedCue
	stopped := findPerfRole(t, exitedCue, "system.cue")
	if stopped.Running || stopped.PID != 0 || stopped.CurrentCPUPercent != 0 || stopped.CurrentMemoryBytes != 0 || stopped.PeakCPUPercent <= 0 || stopped.PeakMemoryBytes == 0 {
		t.Fatalf("short Cue exit did not retain peak and clear current usage: %+v", stopped)
	}
	checks = append(checks, "sub-five-second Cue has live memory and CPU peak, then exits with zero current usage")
	initialCueSeries := findPerfRole(t, exitedCue, "system.cue")
	exitBoundaryIndex := -1
	for i := 1; i < len(exitedCue.TimestampsMs) && i < len(initialCueSeries.MemorySeries); i++ {
		if initialCueSeries.MemorySeries[i-1] > 0 && initialCueSeries.MemorySeries[i] == 0 {
			exitBoundaryIndex = i
		}
	}
	if exitBoundaryIndex < 1 {
		t.Fatal("short Cue exit has no zero-memory position in exact timeline")
	}
	timelineStart := time.Now()
	fullTimeline := exitedCue
	for len(fullTimeline.TimestampsMs) < 36 && time.Since(timelineStart) < 90*time.Second {
		time.Sleep(2100 * time.Millisecond)
		fullTimeline = normal.snapshot()
	}
	snapshots["cue_exit_after_36_timestamps"] = fullTimeline
	if len(fullTimeline.TimestampsMs) < 36 {
		t.Fatalf("did not receive 36 exact service positions: got=%d after %s", len(fullTimeline.TimestampsMs), time.Since(timelineStart))
	}
	for i := 1; i < len(fullTimeline.TimestampsMs); i++ {
		if fullTimeline.TimestampsMs[i] < fullTimeline.TimestampsMs[i-1] {
			t.Fatalf("exact timeline moves backward at position %d", i)
		}
	}
	if fullTimeline.TimestampsMs[len(fullTimeline.TimestampsMs)-1] > fullTimeline.GeneratedMs {
		t.Fatal("exact timeline timestamp is later than the GET generation time")
	}
	fullCue := findPerfRole(t, fullTimeline, "system.cue")
	if len(fullCue.CPUSeries) != len(fullTimeline.TimestampsMs) || len(fullCue.MemorySeries) != len(fullTimeline.TimestampsMs) {
		t.Fatalf("exact Cue series lengths do not match timestamps: cpu=%d memory=%d timestamps=%d", len(fullCue.CPUSeries), len(fullCue.MemorySeries), len(fullTimeline.TimestampsMs))
	}
	if !slices.Equal(fullCue.CPUSeries[:len(initialCueSeries.CPUSeries)], initialCueSeries.CPUSeries) ||
		!slices.Equal(fullCue.MemorySeries[:len(initialCueSeries.MemorySeries)], initialCueSeries.MemorySeries) {
		t.Fatal("exact timeline changed the initial Cue event-order prefix")
	}
	if fullCue.MemorySeries[exitBoundaryIndex-1] == 0 {
		t.Fatal("exact Cue timeline lost the active memory point before exit")
	}
	for i := exitBoundaryIndex; i < len(fullTimeline.TimestampsMs); i++ {
		if fullCue.CPUSeries[i] != 0 || fullCue.MemorySeries[i] != 0 {
			t.Fatalf("Cue usage continued after its exact exit boundary at index %d: cpu=%.2f memory=%d", i, fullCue.CPUSeries[i], fullCue.MemorySeries[i])
		}
	}
	receipt["exact_timeline_probe"] = map[string]any{
		"initial_positions":       len(exitedCue.TimestampsMs),
		"returned_positions":      len(fullTimeline.TimestampsMs),
		"cue_exit_boundary_ms":    exitedCue.TimestampsMs[exitBoundaryIndex],
		"cue_exit_boundary_index": exitBoundaryIndex,
		"duration_ms":             time.Since(timelineStart).Milliseconds(),
	}
	checks = append(checks, "after at least 36 real service positions, the exact timeline preserves event order and Cue's active-to-zero exit position")

	normal.command("gui", "close")
	normal.waitGone("gui", gui.PID)
	normal.waitRole("helper")
	normal.waitRole("quick-panel")
	time.Sleep(1300 * time.Millisecond) // Stay clear of the GUI-exit sample boundary.
	backgroundCueStarted := time.Now()
	backgroundCue := normal.launch("unic-desktop", "--role", "cue")
	backgroundCueID := normal.waitRole("cue")
	if backgroundCueID.PID != backgroundCue.cmd.Process.Pid {
		t.Fatal("background Cue PID does not match launched process")
	}
	normal.command("cue", "burn-cpu")
	normal.command("cue", "quit")
	normal.waitGone("cue", backgroundCueID.PID)
	if lived := time.Since(backgroundCueStarted); lived >= 5*time.Second {
		t.Fatalf("background Cue lived %s, outside the sub-five-second scenario", lived)
	}
	whileClosed := normal.waitActiveBackground()
	snapshots["normal_gui_closed"] = whileClosed
	assertBackgroundRoles(t, whileClosed.BackgroundWindow, "active", []string{"system.unicd", "system.helper", "system.quick_panel"}, []string{"system.cue"})
	shortStackStarted := time.Now()
	shortStack := normal.launch("unic-desktop", "--role", "stack")
	stackID := normal.waitRole("stack")
	if stackID.PID != shortStack.cmd.Process.Pid || stackID.PID == servicePID || stackID.PID == helper.PID || stackID.PID == panel.PID {
		t.Fatal("Stack role does not have an independent process identity")
	}
	normal.command("stack", "burn-cpu")
	time.Sleep(2100 * time.Millisecond)
	activeStackSnapshot := normal.snapshot()
	snapshots["normal_stack_active"] = activeStackSnapshot
	activeStack := findPerfRole(t, activeStackSnapshot, "system.stack")
	if !activeStack.Running || activeStack.PID != stackID.PID || !activeStack.MemorySupported || activeStack.CurrentMemoryBytes == 0 || activeStack.PeakCPUPercent <= 0 {
		t.Fatalf("active short Stack has no OS CPU peak and memory sample: %+v", activeStack)
	}
	normal.command("stack", "quit")
	normal.waitGone("stack", stackID.PID)
	stackLifetime := time.Since(shortStackStarted)
	receipt["stack_lifetime_ms"] = stackLifetime.Milliseconds()
	if stackLifetime >= 10*time.Second {
		t.Fatalf("short Stack lived %s, outside the two-sample-interval scenario", stackLifetime)
	}
	exitedStackSnapshot := normal.snapshot()
	snapshots["normal_stack_exited"] = exitedStackSnapshot
	exitedStack := findPerfRole(t, exitedStackSnapshot, "system.stack")
	if exitedStack.Running || exitedStack.PID != 0 || exitedStack.CurrentCPUPercent != 0 || exitedStack.CurrentMemoryBytes != 0 || exitedStack.PeakCPUPercent <= 0 || exitedStack.PeakMemoryBytes == 0 {
		t.Fatalf("short Stack exit did not retain peaks and clear current usage: %+v", exitedStack)
	}
	stackExitIndex := -1
	for i := 1; i < len(exitedStack.MemorySeries); i++ {
		if exitedStack.MemorySeries[i-1] > 0 && exitedStack.MemorySeries[i] == 0 {
			stackExitIndex = i
		}
	}
	if stackExitIndex < 1 {
		t.Fatal("Stack exact timeline has no active-to-zero exit boundary")
	}
	for i := stackExitIndex; i < len(exitedStackSnapshot.TimestampsMs); i++ {
		if exitedStack.CPUSeries[i] != 0 || exitedStack.MemorySeries[i] != 0 {
			t.Fatalf("Stack exact timeline has nonzero idle interval at index %d", i)
		}
	}
	receipt["stack_exit_boundary_ms"] = exitedStackSnapshot.TimestampsMs[stackExitIndex]
	assertBackgroundRoles(t, exitedStackSnapshot.BackgroundWindow, "active", []string{"system.unicd", "system.helper", "system.quick_panel"}, []string{"system.cue", "system.stack"})
	checks = append(checks, "short Stack has independent PID and live CPU/memory, then exits within two sample intervals with zero current usage and retained peaks")
	normal.command("helper", "open-gui")
	newGUI := normal.waitRole("gui")
	if newGUI.PID == gui.PID {
		t.Fatal("reopened GUI reused exited PID")
	}
	normalCompleted := normal.snapshot()
	snapshots["normal_gui_closed_reopened"] = normalCompleted
	assertBackgroundRoles(t, normalCompleted.BackgroundWindow, "completed", []string{"system.unicd", "system.helper", "system.quick_panel"}, []string{"system.cue", "system.stack"})
	checks = append(checks, "normal GUI-free interval captures unicd, Helper and hidden Quick Panel; short Cue and Stack are separate")

	normal.command("gui", "close")
	normal.waitGone("gui", newGUI.PID)
	normal.command("helper", "open-gui")
	normal.waitRole("gui")
	shortReopen := normal.snapshot()
	snapshots["short_reopen_preserved"] = shortReopen
	if shortReopen.BackgroundWindow == nil || shortReopen.BackgroundWindow.Status != "completed" ||
		shortReopen.BackgroundWindow.DurationMs != normalCompleted.BackgroundWindow.DurationMs ||
		shortReopen.BackgroundWindow.SampleCount != normalCompleted.BackgroundWindow.SampleCount {
		t.Fatal("zero-sample GUI-free interval overwrote the last completed background period")
	}
	checks = append(checks, "quick GUI close and reopen preserves the previous complete background period")

	light := newAuditPerfProfile(t, base, private, bin, suffix, "lightweight", binaries["unic-desktop"])
	profiles = append(profiles, light)
	light.initialize()
	light.startService()
	light.startDesktop()
	lightGUI := light.waitRole("gui")
	lightHelper := light.waitRole("helper")
	light.command("helper", "open-quick-panel")
	lightPanel := light.waitRole("quick-panel")
	light.waitPerfRoles("system.gui", "system.helper", "system.quick_panel")
	light.command("gui", "close")
	light.waitGone("gui", lightGUI.PID)
	light.waitGone("helper", lightHelper.PID)
	light.waitGone("quick-panel", lightPanel.PID)
	lightClosed := light.waitActiveBackground()
	snapshots["lightweight_gui_closed"] = lightClosed
	assertBackgroundRoles(t, lightClosed.BackgroundWindow, "active", []string{"system.unicd"}, nil)
	light.startDesktop()
	light.waitRole("gui")
	lightCompleted := light.snapshot()
	snapshots["lightweight_gui_closed_reopened"] = lightCompleted
	assertBackgroundRoles(t, lightCompleted.BackgroundWindow, "completed", []string{"system.unicd"}, nil)
	checks = append(checks, "lightweight GUI-free interval captures only the independently retained unicd")

	normal.run("unic", "config", "set", "audit.enabled", "false")
	if _, err := normal.client.GetAuditPluginPerf(t.Context(), engineapi.AuditPluginPerfQuery{Window: "15m"}); err == nil {
		t.Fatal("performance still available after disabling local audit")
	}
	for _, role := range []string{"cue", "stack"} {
		normal.launch("unic-desktop", "--role", role)
		normal.waitRole(role)
	}
	normal.run("unic", "config", "set", "audit.enabled", "true")
	normal.waitPerfRoles("system.gui", "system.helper", "system.quick_panel", "system.cue", "system.stack")
	resumed := normal.snapshot()
	snapshots["normal_hot_enable"] = resumed
	if normal.servicePID() != servicePID || findPerfRole(t, resumed, "system.helper").PID != helper.PID ||
		findPerfRole(t, resumed, "system.quick_panel").PID != panel.PID {
		t.Fatal("audit toggle replaced a resident process")
	}
	checks = append(checks, "hot enable restores all five roles including Cue and Stack started with audit off")
	normal.command("cue", "quit")
	normal.command("stack", "quit")
}

type auditPerfProfile struct {
	t       *testing.T
	base    string
	name    string
	home    string
	private string
	bin     string
	suffix  string
	hash    string
	env     []string
	client  *api.Client
	owned   []*child
}

func newAuditPerfProfile(t *testing.T, base, private, bin, suffix, mode, desktopHash string) *auditPerfProfile {
	home := filepath.Join(base, mode)
	must(t, os.MkdirAll(home, 0o700))
	discovery := filepath.Join(base, "discovery")
	must(t, os.MkdirAll(discovery, 0o700))
	env := []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "UNIC_") && !strings.HasPrefix(entry, "MYGO_") {
			env = append(env, entry)
		}
	}
	env = append(env,
		"UNIC_HOME="+home, "UNIC_SOCK="+filepath.Join(home, "unic.sock"),
		"UNIC_DESKTOP_E2E_PROFILE="+home, "UNIC_DESKTOP_E2E_PROCESS_FIXTURE=1",
		// Audit cases drive panel exits explicitly. The process lifecycle case exercises idle retirement.
		"UNIC_DESKTOP_E2E_PANEL_IDLE_TIMEOUT=10m",
		// Do not charge the race runtime's exit delay on each control process
		// to the short-lived role's wall-clock acceptance bound.
		"GORACE=atexit_sleep_ms=0",
		"UNIC_RENDEZVOUS_URL=http://127.0.0.1:1", "MYGO_AUTOMATION=",
		"HOME="+discovery, "USERPROFILE="+discovery,
		"APPDATA="+filepath.Join(discovery, "roaming"), "LOCALAPPDATA="+filepath.Join(discovery, "local"),
		"XDG_CONFIG_HOME="+filepath.Join(discovery, "config"), "XDG_DATA_HOME="+filepath.Join(discovery, "data"),
	)
	return &auditPerfProfile{t: t, base: base, name: mode, home: home, private: private, bin: bin, suffix: suffix, hash: desktopHash, env: env, client: api.NewClient(filepath.Join(home, "unic.sock"))}
}

func (p *auditPerfProfile) initialize() {
	p.t.Helper()
	must(p.t, os.WriteFile(filepath.Join(p.home, "e2e-owner"), []byte("desktop-e2e"), 0o600))
	config := fmt.Sprintf("[desktop]\nmode=%q\nstart_in_background=true\nquick_panel_shortcut=\"\"\n[audit]\nenabled=true\n[telemetry]\nenabled=false\n[sync]\nenabled=false\n", p.name)
	must(p.t, os.WriteFile(filepath.Join(p.home, "config.toml"), []byte(config), 0o600))
	p.run("unic", "migrate", "--initialize-empty", "--json")
	must(p.t, os.WriteFile(filepath.Join(p.home, "desktop-setup.json"), []byte(`{"complete":true}`), 0o600))
}

func (p *auditPerfProfile) executable(name string) string { return filepath.Join(p.bin, name+p.suffix) }

func (p *auditPerfProfile) run(name string, args ...string) []byte {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.executable(name), args...)
	cmd.Env = p.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		p.t.Fatalf("%s %v failed: %v\n%s", name, args, err, out)
	}
	return out
}

func (p *auditPerfProfile) launch(name string, args ...string) *child {
	p.t.Helper()
	logPath := filepath.Join(p.private, fmt.Sprintf("%s-%s-%d.log", p.name, name, len(p.owned)))
	log, err := os.Create(logPath)
	must(p.t, err)
	cmd := exec.Command(p.executable(name), args...)
	cmd.Env = p.env
	cmd.Stdout, cmd.Stderr = log, log
	p.t.Logf("start %s %v for %s", name, args, p.name)
	must(p.t, cmd.Start())
	c := &child{cmd: cmd, done: make(chan struct{}), log: logPath}
	go func() { c.err = cmd.Wait(); _ = log.Close(); close(c.done) }()
	p.owned = append(p.owned, c)
	return c
}

func (p *auditPerfProfile) startService() {
	p.t.Helper()
	p.launch("unicd")
	eventually(p.t, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, err := p.client.Service(ctx)
		return err == nil
	})
}

func (p *auditPerfProfile) startDesktop() {
	p.t.Helper()
	if p.name == "lightweight" {
		p.run("unic-desktop")
	} else {
		p.run("unic-desktop", "--background")
		p.waitRole("helper")
		p.command("helper", "open-gui")
	}
}

// startPanelFixture explicitly starts a windowless process in the nonvisual
// audit fixture. Normal Desktop startup does not need a panel to be running.
func (p *auditPerfProfile) startPanelFixture() desktopRoleIdentity {
	p.t.Helper()
	p.launch("unic-desktop", "--role", "quick-panel")
	return p.waitRole("quick-panel")
}

func (p *auditPerfProfile) command(role, verb string) []byte {
	p.t.Helper()
	return p.run("unic-desktop", "--role", role, "--command", verb)
}

func (p *auditPerfProfile) probe(role string) (desktopRoleIdentity, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.executable("unic-desktop"), "--role", role, "--command", "probe")
	cmd.Env = p.env
	out, err := cmd.Output()
	if err != nil {
		return desktopRoleIdentity{}, err
	}
	var info desktopRoleIdentity
	err = json.Unmarshal(out, &info)
	return info, err
}

func (p *auditPerfProfile) waitRole(role string) desktopRoleIdentity {
	p.t.Helper()
	var info desktopRoleIdentity
	var err error
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		info, err = p.probe(role)
		if err == nil {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if err != nil || info.PID <= 0 || info.Role != role || info.Profile != p.home || info.BinarySHA256 != p.hash {
		p.t.Fatalf("unverified %s role: %+v, err=%v", role, info, err)
	}
	return info
}

func (p *auditPerfProfile) waitGone(role string, pid int) {
	p.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		info, err := p.probe(role)
		if err != nil || info.PID != pid {
			exited(p.t, pid)
			return
		}
		time.Sleep(80 * time.Millisecond)
	}
	p.t.Fatalf("%s PID %d outlived close", role, pid)
}

func (p *auditPerfProfile) servicePID() int {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	svc, err := p.client.Service(ctx)
	must(p.t, err)
	return svc.PID
}

func (p *auditPerfProfile) snapshot() engineapi.AuditPluginPerfResult {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result, err := p.client.GetAuditPluginPerf(ctx, engineapi.AuditPluginPerfQuery{Window: "15m", Runtime: "all"})
	must(p.t, err)
	return result
}

func (p *auditPerfProfile) waitActiveBackground() engineapi.AuditPluginPerfResult {
	p.t.Helper()
	deadline := time.Now().Add(18 * time.Second)
	var last engineapi.AuditPluginPerfResult
	var lastErr error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		last, lastErr = p.client.GetAuditPluginPerf(ctx, engineapi.AuditPluginPerfQuery{Window: "15m", Runtime: "all"})
		cancel()
		if lastErr == nil && last.BackgroundWindow != nil && last.BackgroundWindow.Status == "active" && last.BackgroundWindow.SampleCount >= 1 {
			return last
		}
		time.Sleep(250 * time.Millisecond)
	}
	p.t.Fatalf("GUI-free background sample did not arrive: last=%+v, err=%v", last.BackgroundWindow, lastErr)
	return engineapi.AuditPluginPerfResult{}
}

func (p *auditPerfProfile) waitPerfRoles(ids ...string) {
	p.t.Helper()
	eventually(p.t, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		result, err := p.client.GetAuditPluginPerf(ctx, engineapi.AuditPluginPerfQuery{Window: "15m", Runtime: "core"})
		if err != nil {
			return false
		}
		for _, id := range ids {
			found := false
			for _, row := range result.Plugins {
				if row.ID == id && row.Running && row.PID > 0 {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	})
}

func (p *auditPerfProfile) close() error {
	for _, role := range []string{"stack", "cue", "gui", "quick-panel", "helper"} {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		cmd := exec.CommandContext(ctx, p.executable("unic-desktop"), "--role", role, "--command", "quit")
		cmd.Env = p.env
		_ = cmd.Run()
		cancel()
	}
	var failures []string
	for _, role := range []string{"stack", "cue", "gui", "quick-panel", "helper"} {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := p.probe(role); err != nil {
				break
			}
			time.Sleep(80 * time.Millisecond)
		}
		info, err := p.probe(role)
		if err != nil {
			continue
		}
		if info.Profile != p.home || info.BinarySHA256 != p.hash {
			failures = append(failures, "foreign role remained during cleanup")
			continue
		}
		proc, err := os.FindProcess(info.PID)
		if err == nil {
			_ = proc.Kill()
		}
		failures = append(failures, role+" role required fallback kill")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	if svc, err := p.client.Service(ctx); err == nil {
		_ = p.client.StopService(ctx, svc.ID)
	}
	cancel()
	for _, c := range p.owned {
		select {
		case <-c.done:
		case <-time.After(8 * time.Second):
			_ = c.cmd.Process.Kill()
			<-c.done
			failures = append(failures, "owned child did not exit")
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("%s cleanup: %s", p.name, strings.Join(failures, "; "))
	}
	return nil
}

func findPerfRole(t *testing.T, snapshot engineapi.AuditPluginPerfResult, id string) engineapi.AuditPluginPerfSeries {
	t.Helper()
	for _, row := range snapshot.Plugins {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("missing performance role %s", id)
	return engineapi.AuditPluginPerfSeries{}
}

func assertBackgroundRoles(t *testing.T, bg *engineapi.AuditBackgroundPerfWindow, status string, want, onDemand []string) {
	t.Helper()
	if bg == nil || bg.Status != status || bg.SampleCount < 1 || bg.EndedAtMs < bg.StartedAtMs || bg.TotalAvgMemoryBytes == 0 {
		t.Fatalf("invalid background window: %+v", bg)
	}
	got := make([]string, 0, len(bg.Processes))
	for _, row := range bg.Processes {
		if row.ID == "system.gui" || row.SampleCount == 0 || row.PeakMemoryBytes == 0 {
			t.Fatalf("invalid background process: %+v", row)
		}
		got = append(got, row.ID)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("background processes = %v, want %v", got, want)
	}
	gotOnDemand := make([]string, 0, len(bg.OnDemand))
	for _, row := range bg.OnDemand {
		if row.ID == "system.gui" || row.Activations < 1 || row.PeakMemoryBytes == 0 || row.PeakCPUPercent <= 0 {
			t.Fatalf("invalid on-demand background process: %+v", row)
		}
		gotOnDemand = append(gotOnDemand, row.ID)
	}
	slices.Sort(gotOnDemand)
	slices.Sort(onDemand)
	if !slices.Equal(gotOnDemand, onDemand) {
		t.Fatalf("background on-demand processes = %v, want %v", gotOnDemand, onDemand)
	}
}
