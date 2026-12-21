package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"

	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

func (l *lab) desktopOwner() (*proc, *os.File, servicelifecycle.Instance) {
	l.t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(func() { _ = writer.Close() })
	d := l.spawn("unicd", reader, "--desktop-owned")
	_ = reader.Close()
	v := l.waitInstance(20*time.Second, func(v servicelifecycle.Instance) bool {
		return v.Mode == servicelifecycle.ModeDesktop && v.DesktopVersion == "2.7.0" && v.PID == d.cmd.Process.Pid
	})
	return d, writer, v
}

func (l *lab) releaseDesktop(w *os.File, original servicelifecycle.Instance) {
	l.t.Helper()
	start := time.Now()
	if _, err := w.WriteString(servicelifecycle.OwnerReleaseMarker); err != nil {
		l.t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		l.t.Fatal(err)
	}
	v := l.waitInstance(5*time.Second, func(v servicelifecycle.Instance) bool { return v.Mode == servicelifecycle.ModeStandalone })
	if v.ID != original.ID || v.PID != original.PID || v.Directory != original.Directory || v.StartedAtMs != original.StartedAtMs ||
		v.Retiring || v.DesktopVersion != "" || v.Leases != original.Leases {
		l.t.Fatal("handoff changed service identity, dropped a lease or retained Desktop")
	}
	l.rec.event("standalone", map[string]any{"lab": l.name, "leases": v.Leases, "observed_us": time.Since(start).Microseconds()})
}

func isolationFile(t *testing.T, name, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (l *lab) luaCounter(name, prefix string, restricted bool) {
	l.t.Helper()
	root := filepath.Join(l.home, "plugins", "lua", name)
	manifest := fmt.Sprintf(`manifest_version = 1
id = "example.%s"
version = "1.0.0"
api_version = 1
kind = "lua"
entry = "main.lua"
capabilities = ["processor"]
`, name)
	if restricted {
		manifest += "min_desktop_version = \"2.7.0\"\n"
	}
	isolationFile(l.t, filepath.Join(root, "spec.toml"), manifest)
	isolationFile(l.t, filepath.Join(root, "main.lua"), fmt.Sprintf(`local calls = 0
return {id = "example.%s", version = "1.0.0", api_version = 1, capabilities = {"processor"},
  process = function(ctx)
    calls = calls + 1
    ctx:add_tag("%s-" .. calls)
  end
}
`, name, prefix))
}

func (l *lab) submitProbe(ctx context.Context, key string) api.HistoryItem {
	l.t.Helper()
	c := api.NewClient(l.sock)
	r, err := c.Submit(ctx, api.SubmitInput{RequestID: key, LocalOnly: true,
		Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte(key)}}}})
	if err != nil || r.HistoryID == "" {
		l.t.Fatalf("probe did not commit: %v", err)
	}
	item, err := c.GetHistory(ctx, string(r.HistoryID))
	if err != nil {
		l.t.Fatal(err)
	}
	return item
}

func (l *lab) checkLuaReload(ctx context.Context) {
	l.t.Helper()
	l.luaCounter("desktop", "restricted-reloaded", true)
	l.luaCounter("control", "control-reloaded", false)
	deadline := time.Now().Add(5 * time.Second)
	for i := 0; time.Now().Before(deadline); i++ {
		item := l.submitProbe(ctx, fmt.Sprintf("reload-probe-%d", i))
		if slices.ContainsFunc(item.Tags, func(tag string) bool { return strings.HasPrefix(tag, "restricted-") }) {
			l.t.Fatal("edit reactivated a detached Lua processor")
		}
		if slices.Contains(item.Tags, "control-reloaded-1") {
			l.rec.event("lua_reload", map[string]any{"control": 1, "restricted": 0})
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	l.t.Fatal("control Lua processor did not reload")
}

func (l *lab) desktopPluginRelease() {
	t := l.t
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	l.luaCounter("desktop", "restricted", true)
	l.luaCounter("control", "control", false)
	config := filepath.Join(l.home, "config.toml")
	const settings = `[telemetry]
enabled = false
[plugins]
lua = ["example.desktop", "example.control"]
`
	isolationFile(t, config, settings)
	d, owner, v := l.desktopOwner()
	c := api.NewClient(l.sock)
	held := l.unic("dev", "watch")
	v = l.waitInstance(10*time.Second, func(i servicelifecycle.Instance) bool { return i.ID == v.ID && i.Leases == 1 })
	before := l.submitProbe(ctx, "isolation-before")
	if !slices.Contains(before.Tags, "restricted-1") || !slices.Contains(before.Tags, "control-1") {
		t.Fatal("both processors must run before release")
	}
	l.releaseDesktop(owner, v)
	lease, err := c.AcquireLease(ctx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if cur, err := l.instance(); err != nil || cur.Leases != 2 || held.exited() {
		t.Fatal("original and new leases did not coexist")
	}
	if last, err := lease.Release(ctx); err != nil || last {
		t.Fatal("new lease release failed or retired the service")
	}
	after := l.submitProbe(ctx, "isolation-after")
	restricted := slices.ContainsFunc(after.Tags, func(tag string) bool { return strings.HasPrefix(tag, "restricted-") })
	control := slices.Contains(after.Tags, "control-2")
	l.rec.event("lua_counters", map[string]any{"before_restricted": 1, "before_control": 1,
		"after_restricted_2": slices.Contains(after.Tags, "restricted-2"), "after_control_2": control})
	if restricted || !control {
		t.Errorf("processor after release: restricted=%t control_2=%t", restricted, control)
	}
	plugins, err := c.Plugins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(plugins, func(p api.PluginInfo) bool {
		return p.ID == "example.desktop" && p.Incompatible != "" && p.RunningVersion == "" && p.Configured
	}) {
		t.Error("restricted instance must remain configured, incompatible and stopped")
	}
	if _, err := c.GetHistory(ctx, before.ID); err != nil {
		t.Fatal("history lost during release")
	}
	l.checkLuaReload(ctx)
	l.signal(held, syscall.SIGINT)
	held.wait(t, 10*time.Second)
	l.waitInstance(5*time.Second, func(i servicelifecycle.Instance) bool { return i.ID == v.ID && i.Leases == 0 })
	l.signal(d, syscall.SIGTERM)
	d.wait(t, 15*time.Second)
	l.assertStopped(v.PID, 5*time.Second)
	if b, err := os.ReadFile(config); err != nil || string(b) != settings {
		t.Fatal("release rewrote plugin configuration")
	}
	next, pipe, restarted := l.desktopOwner()
	if restarted.ID == v.ID {
		t.Fatal("expected a fresh Desktop generation")
	}
	if _, err := c.GetHistory(ctx, after.ID); err != nil {
		t.Fatal("history lost across restart")
	}
	resumed := l.submitProbe(ctx, "isolation-restarted")
	if !slices.Contains(resumed.Tags, "restricted-reloaded-1") || !slices.Contains(resumed.Tags, "control-reloaded-1") {
		t.Fatal("compatible restart did not restore both processors")
	}
	_ = pipe.Close() // Unexpected EOF must still retire the generation.
	next.wait(t, 15*time.Second)
	l.assertStopped(restarted.PID, 5*time.Second)
	l.releaseWithPendingManifests(ctx)
	l.stopDuringRelease(ctx)
}

func (l *lab) releaseWithPendingManifests(ctx context.Context) {
	t := l.t
	d, pipe, v := l.desktopOwner()
	// Reverse the requirements on disk without changing the running VMs.
	l.luaCounter("desktop", "pending-desktop", false)
	l.luaCounter("control", "pending-control", true)
	l.releaseDesktop(pipe, v)
	list, err := api.NewClient(l.sock).Plugins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"example.desktop", "example.control"} {
		control := id == "example.control"
		if !slices.ContainsFunc(list, func(p api.PluginInfo) bool {
			return p.ID == id && p.Restart && (p.Incompatible != "") == control && (p.RunningVersion != "") == control
		}) {
			t.Fatalf("wrong running or selected requirements for %s", id)
		}
	}
	item := l.submitProbe(ctx, "pending-manifests")
	if !slices.Contains(item.Tags, "control-reloaded-1") ||
		slices.ContainsFunc(item.Tags, func(tag string) bool {
			return strings.HasPrefix(tag, "restricted-") || strings.HasPrefix(tag, "pending-")
		}) {
		t.Fatal("disk requirements replaced running requirements")
	}
	l.rec.event("pending_manifests", map[string]any{"control": 1, "restricted": 0})
	l.signal(d, syscall.SIGTERM)
	d.wait(t, 15*time.Second)
	l.assertStopped(v.PID, 5*time.Second)
}

func (l *lab) stopDuringRelease(ctx context.Context) {
	t := l.t
	d, pipe, v := l.desktopOwner()
	// Hold release at the same lock used by an installation. Admit Stop
	// while the exact marker and EOF are already on the pipe.
	unlock, err := lockedfile.MutexAt(filepath.Join(l.home, "plugins", "installed", ".lock")).Lock()
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := pipe.WriteString(servicelifecycle.OwnerReleaseMarker)
	closeErr := pipe.Close()
	stopErr := api.NewClient(l.sock).StopService(ctx, v.ID)
	unlock()
	if writeErr != nil || closeErr != nil || stopErr != nil {
		t.Fatal("could not race owner release with service retirement")
	}
	d.wait(t, 15*time.Second)
	l.assertStopped(v.PID, 5*time.Second)
	l.rec.event("retirement_won", map[string]any{"lab": l.name})
}
