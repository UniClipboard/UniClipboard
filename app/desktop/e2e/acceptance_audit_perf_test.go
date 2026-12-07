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

	"github.com/uniclipboard/unic/engine"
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
	snapshots := map[string]engine.AuditPluginPerfResult{}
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
	panel := normal.waitRole("quick-panel")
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
	exitBoundary := int64(0)
	for i := 1; i < len(exitedCue.TimestampsMs) && i < len(initialCueSeries.MemorySeries); i++ {
		if initialCueSeries.MemorySeries[i-1] > 0 && initialCueSeries.MemorySeries[i] == 0 {
			exitBoundary = exitedCue.TimestampsMs[i]
		}
	}
	if exitBoundary == 0 {
		t.Fatal("short Cue exit has no zero-memory timestamp before compression")
	}
	observed := make(map[int64]struct{}, 40)
	for _, ts := range exitedCue.TimestampsMs {
		observed[ts] = struct{}{}
	}
	compressionStart := time.Now()
	var compressed engine.AuditPluginPerfResult
	for len(observed) < 36 && time.Since(compressionStart) < 90*time.Second {
		time.Sleep(2100 * time.Millisecond)
		compressed = normal.snapshot()
		for _, ts := range compressed.TimestampsMs {
			observed[ts] = struct{}{}
		}
	}
	if len(observed) < 36 {
		t.Fatalf("did not observe more than 24 service timestamps: observed=%d after %s", len(observed), time.Since(compressionStart))
	}
	snapshots["cue_exit_after_36_timestamps"] = compressed
	if len(compressed.TimestampsMs) != 24 {
		t.Fatalf("expected compressed 24-point timeline, got %d", len(compressed.TimestampsMs))
	}
	boundaryIndex := slices.Index(compressed.TimestampsMs, exitBoundary)
	if boundaryIndex < 1 || boundaryIndex >= len(compressed.TimestampsMs)-1 {
		t.Fatalf("Cue exit boundary %d was not retained inside compressed timeline: %v", exitBoundary, compressed.TimestampsMs)
	}
	compressedCue := findPerfRole(t, compressed, "system.cue")
	if len(compressedCue.CPUSeries) != len(compressed.TimestampsMs) || len(compressedCue.MemorySeries) != len(compressed.TimestampsMs) {
		t.Fatalf("compressed Cue series lengths do not match timestamps: cpu=%d memory=%d timestamps=%d", len(compressedCue.CPUSeries), len(compressedCue.MemorySeries), len(compressed.TimestampsMs))
	}
	if compressedCue.MemorySeries[boundaryIndex-1] == 0 {
		t.Fatal("compressed Cue timeline lost the active memory point before exit")
	}
	for i := boundaryIndex; i < len(compressed.TimestampsMs); i++ {
		if compressedCue.CPUSeries[i] != 0 || compressedCue.MemorySeries[i] != 0 {
			t.Fatalf("Cue usage continued after its retained exit boundary at index %d: cpu=%.2f memory=%d", i, compressedCue.CPUSeries[i], compressedCue.MemorySeries[i])
		}
	}
	observedTimestamps := make([]int64, 0, len(observed))
	for ts := range observed {
		observedTimestamps = append(observedTimestamps, ts)
	}
	slices.Sort(observedTimestamps)
	receipt["compression_probe"] = map[string]any{
		"observed_unique_service_timestamps": len(observed),
		"observed_timestamps_ms":             observedTimestamps,
		"cue_exit_boundary_ms":               exitBoundary,
		"retained_boundary_index":            boundaryIndex,
		"duration_ms":                        time.Since(compressionStart).Milliseconds(),
	}
	checks = append(checks, "after at least 36 real service timestamps, the 24-point timeline retains Cue's active-to-zero exit boundary")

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
	assertBackgroundRoles(t, whileClosed.BackgroundWindow, "active", []string{"system.unicd", "system.helper", "system.quick_panel"}, true)
	normal.command("helper", "open-gui")
	newGUI := normal.waitRole("gui")
	if newGUI.PID == gui.PID {
		t.Fatal("reopened GUI reused exited PID")
	}
	normalCompleted := normal.snapshot()
	snapshots["normal_gui_closed_reopened"] = normalCompleted
	assertBackgroundRoles(t, normalCompleted.BackgroundWindow, "completed", []string{"system.unicd", "system.helper", "system.quick_panel"}, true)
	checks = append(checks, "normal GUI-free interval captures unicd, Helper and hidden Quick Panel; short Cue is separate")

	normal.command("gui", "close")
	normal.waitGone("gui", newGUI.PID)
	normal.command("helper", "open-gui")
	normal.waitRole("gui")
	shortReopen := normal.snapshot()
	snapshots["short_reopen_preserved"] = shortReopen
	if shortReopen.BackgroundWindow == nil || shortReopen.BackgroundWindow.StartedAtMs != normalCompleted.BackgroundWindow.StartedAtMs {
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
	assertBackgroundRoles(t, lightClosed.BackgroundWindow, "active", []string{"system.unicd"}, false)
	light.startDesktop()
	light.waitRole("gui")
	lightCompleted := light.snapshot()
	snapshots["lightweight_gui_closed_reopened"] = lightCompleted
	assertBackgroundRoles(t, lightCompleted.BackgroundWindow, "completed", []string{"system.unicd"}, false)
	checks = append(checks, "lightweight GUI-free interval captures only the independently retained unicd")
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
	config := fmt.Sprintf("[desktop]\nmode=%q\nstart_in_background=true\nquick_panel_shortcut=\"\"\n[telemetry]\nenabled=false\n[sync]\nenabled=false\n", p.name)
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
		p.waitRole("quick-panel")
		p.command("helper", "open-gui")
	}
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

func (p *auditPerfProfile) snapshot() engine.AuditPluginPerfResult {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result, err := p.client.GetAuditPluginPerf(ctx, engine.AuditPluginPerfQuery{Window: "15m", Runtime: "all"})
	must(p.t, err)
	return result
}

func (p *auditPerfProfile) waitActiveBackground() engine.AuditPluginPerfResult {
	p.t.Helper()
	deadline := time.Now().Add(18 * time.Second)
	var last engine.AuditPluginPerfResult
	var lastErr error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		last, lastErr = p.client.GetAuditPluginPerf(ctx, engine.AuditPluginPerfQuery{Window: "15m", Runtime: "all"})
		cancel()
		if lastErr == nil && last.BackgroundWindow != nil && last.BackgroundWindow.Status == "active" && last.BackgroundWindow.SampleCount >= 1 {
			return last
		}
		time.Sleep(250 * time.Millisecond)
	}
	p.t.Fatalf("GUI-free background sample did not arrive: last=%+v, err=%v", last.BackgroundWindow, lastErr)
	return engine.AuditPluginPerfResult{}
}

func (p *auditPerfProfile) waitPerfRoles(ids ...string) {
	p.t.Helper()
	eventually(p.t, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		result, err := p.client.GetAuditPluginPerf(ctx, engine.AuditPluginPerfQuery{Window: "15m", Runtime: "core"})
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
	for _, role := range []string{"cue", "gui", "quick-panel", "helper"} {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		cmd := exec.CommandContext(ctx, p.executable("unic-desktop"), "--role", role, "--command", "quit")
		cmd.Env = p.env
		_ = cmd.Run()
		cancel()
	}
	var failures []string
	for _, role := range []string{"cue", "gui", "quick-panel", "helper"} {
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

func findPerfRole(t *testing.T, snapshot engine.AuditPluginPerfResult, id string) engine.AuditPluginPerfSeries {
	t.Helper()
	for _, row := range snapshot.Plugins {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("missing performance role %s", id)
	return engine.AuditPluginPerfSeries{}
}

func assertBackgroundRoles(t *testing.T, bg *engine.AuditBackgroundPerfWindow, status string, want []string, cue bool) {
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
	if cue {
		if len(bg.OnDemand) != 1 || bg.OnDemand[0].ID != "system.cue" || bg.OnDemand[0].Activations < 1 || bg.OnDemand[0].PeakMemoryBytes == 0 || bg.OnDemand[0].PeakCPUPercent <= 0 {
			t.Fatalf("background Cue is not separately attributed: %+v", bg.OnDemand)
		}
	} else if len(bg.OnDemand) != 0 {
		t.Fatalf("unexpected on-demand background process: %+v", bg.OnDemand)
	}
}
