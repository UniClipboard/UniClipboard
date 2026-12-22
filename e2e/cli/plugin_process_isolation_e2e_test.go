package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

const (
	isolatedActor  = "example.callbacks"
	isolatedSender = "example.sender"
	isolatedAlias  = "example.sender.alias"
)

type isolationLab struct {
	*lab
	c        *api.Client
	counters string
}

func (l isolationLab) counts() map[string]int64 {
	l.t.Helper()
	files, err := os.ReadDir(l.counters)
	if err != nil {
		l.t.Fatal(err)
	}
	m := map[string]int64{}
	for _, f := range files {
		if !strings.HasPrefix(f.Name(), "example.") {
			continue
		}
		v, err := f.Info()
		if err != nil {
			l.t.Fatal(err)
		}
		m[f.Name()] = v.Size()
	}
	return m
}

func (l isolationLab) waitCount(event string, want int64) {
	l.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; {
		m := l.counts()
		if m[event] == want {
			return
		}
		if time.Now().After(deadline) || m[event] > want {
			l.t.Fatalf("missing barrier %s=%d, counts=%v", event, want, m)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Use the marketplace suite's fixture archive format and the real installer.
// One executable selects its declared role by its private instance directory.
func (l isolationLab) repository(ctx context.Context) {
	t := l.t
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(l.counters, "fixture")
	build := exec.CommandContext(ctx, "go", "build", "-ldflags", "-X main.counters="+l.counters, "-o", exe, "./e2e/cli/fixtures/pluginisolation")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build isolation fixture: %v\n%s", err, out)
	}
	bin, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	l.rec.event("fixture", map[string]any{"sha256": fmt.Sprintf("%x", sha256.Sum256(bin))})
	asset := pluginArchive(t, map[string][]byte{"plugin": bin})
	responses := map[string][]byte{}
	for _, repo := range []string{"callbacks", "restart", "processor", "sender", "disabled"} {
		caps := `capabilities = ["action","observer","enricher"]
events = ["clipboard.committed"]
[[management]]
id = "probe"
label = "Probe"
[[actions]]
id = "probe"
title = "Probe"
accepts = ["text"]
placements = ["history.item_menu"]
post_actions = ["none"]
[enricher]
accepts = ["text"]
triggers = ["manual"]`
		switch repo {
		case "processor":
			caps = `capabilities = ["processor"]`
		case "sender":
			caps = `capabilities = ["sync_backend"]
external_channels = true
transport_kind = "object_store"`
		}
		manifest := fmt.Sprintf(`manifest_version = 1
id = "example.%s"
version = "1.0.0"
api_version = 1
kind = "go"
module = "example.com/%s"
package = "."
min_desktop_version = "2.7.0"
%s
[[artifacts]]
goos = %q
goarch = %q
release = "1.0.0"
asset = "plugin.tar.gz"
executable = "plugin"
sha256 = "%x"
`, repo, repo, caps, runtime.GOOS, runtime.GOARCH, sha256.Sum256(asset))
		commit := strings.Repeat("a", 40)
		responses["/api.github.com/repos/example/"+repo+"/commits/"+commit] = fmt.Appendf(nil, `{"sha":%q}`, commit)
		responses["/codeload.github.com/example/"+repo+"/tar.gz/"+commit] = pluginArchive(t, map[string][]byte{"repo/spec.toml": []byte(manifest)})
		if repo == "sender" {
			next := strings.Repeat("b", 40)
			responses["/api.github.com/repos/example/sender/commits/"+next] = fmt.Appendf(nil, `{"sha":%q}`, next)
			responses["/codeload.github.com/example/sender/tar.gz/"+next] = pluginArchive(t, map[string][]byte{"repo/spec.toml": []byte(manifest)})
		}
		responses["/github.com/example/"+repo+"/releases/download/1.0.0/plugin.tar.gz"] = asset
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if data := responses[r.URL.Path]; data != nil {
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	l.env = append(l.env, "UNIC_E2E_GITHUB="+server.URL, "UNIC_PLUGIN_MIRROR_URL=off")
}

func (l isolationLab) install(ctx context.Context) {
	t := l.t
	l.repository(ctx)
	isolationFile(t, filepath.Join(l.home, "config.toml"), `[telemetry]
enabled = false
[plugins]
on_error = "block_sync"
[plugins.instances.'builtin.tailcat']
enabled = false
`)
	d, pipe, v := l.desktopOwner()
	l.measureOptional(ctx, "absent")
	for _, repo := range []string{"disabled", "callbacks", "restart", "processor", "sender"} {
		_, err := l.c.InstallPlugin(ctx, api.PluginInstallRequest{Repository: "https://github.com/example/" + repo, Ref: strings.Repeat("a", 40), Enable: repo != "disabled"})
		if err != nil {
			t.Fatalf("install %s: %v", repo, err)
		}
		if repo == "disabled" {
			l.measureOptional(ctx, "disabled")
		}
	}
	_ = pipe.Close()
	d.wait(t, 15*time.Second)
	l.assertStopped(v.PID, 5*time.Second)
	if len(l.counts()) != 0 {
		t.Fatal("install unexpectedly launched an instance")
	}
}

func (l isolationLab) measureOptional(ctx context.Context, state string) {
	l.t.Helper()
	var commits, status []int64
	for i := range 5 {
		begin := time.Now()
		l.submitProbe(ctx, fmt.Sprintf("%s-probe-%d", state, i))
		commits = append(commits, time.Since(begin).Microseconds())
		begin = time.Now()
		if _, err := l.instance(); err != nil {
			l.t.Fatal(err)
		}
		status = append(status, time.Since(begin).Microseconds())
	}
	l.rec.event("optional_plugin", map[string]any{"state": state, "commit_us": commits, "status_us": status, "launches": len(l.counts())})
}

func (l isolationLab) channels(ctx context.Context) {
	t := l.t
	cfg, err := l.c.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = l.c.CreatePluginInstance(ctx, api.PluginInstanceCreate{ID: isolatedAlias, ImplementationID: isolatedSender, Revision: cfg.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = l.c.StartPlugin(ctx, isolatedAlias); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{isolatedSender, isolatedAlias} {
		if _, err = l.c.PairChannel(ctx, api.ChannelPairRequest{BackendID: id, Code: "012345"}); err != nil {
			t.Fatal(err)
		}
	}
}

func (l isolationLab) snapshot() map[string][32]byte {
	l.t.Helper()
	out := map[string][32]byte{}
	for _, path := range []string{"config.toml", "plugins/installed/installed.lock", "plugins/data/example.callbacks/marker", "plugin-data/example.sender.alias/marker"} {
		raw, err := os.ReadFile(filepath.Join(l.home, path))
		if err != nil {
			l.t.Fatal(err)
		}
		out[path] = sha256.Sum256(raw)
	}
	return out
}

func (l isolationLab) targets(ctx context.Context, id string, want engineapi.TargetState) {
	l.t.Helper()
	v, err := l.c.Operation(ctx, id)
	if err != nil || len(v.Targets) != 2 {
		l.t.Fatalf("expected two channel targets: %v", err)
	}
	for _, target := range v.Targets {
		if target.State != want {
			l.t.Fatalf("got target state %s, want %s", target.State, want)
		}
	}
}

func (l isolationLab) send(ctx context.Context, req string) (string, string) {
	l.t.Helper()
	r, err := l.c.Submit(ctx, api.SubmitInput{RequestID: req, Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte(req)}}}})
	if err != nil || r.HistoryID == "" || r.OperationID == "" {
		l.t.Fatalf("channel submit: %v", err)
	}
	l.targets(ctx, string(r.OperationID), engineapi.TargetQueued)
	return string(r.HistoryID), string(r.OperationID)
}

func (l isolationLab) describe(ctx context.Context) error {
	cmd := engineapi.ManagementCommand{Instance: isolatedActor, Profile: "instance-display-wait-v1", Authorization: strings.Repeat("x", 32), Method: "describe"}
	_, err := l.c.ManagePlugin(ctx, cmd)
	return err
}

func (l isolationLab) holdCalls(ctx context.Context, source string) <-chan error {
	t := l.t
	isolationFile(t, filepath.Join(l.counters, "hold"), "")
	result := make(chan error, 2)
	go func() {
		_, err := l.c.RunAction(ctx, source, isolatedActor+"/probe")
		result <- err
	}()
	go func() { result <- l.describe(ctx) }()
	if err := l.c.EnrichHistory(ctx, source, api.HistoryEnrichInput{PluginID: isolatedActor, Force: true}); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"action", "manage", "enrich", "observe"} {
		l.waitCount(isolatedActor+"."+event, 1)
	}
	return result
}

func (l isolationLab) checkDetached(ctx context.Context, source string) {
	t := l.t
	list, err := l.c.Plugins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{isolatedActor, "example.restart", "example.processor", isolatedSender, isolatedAlias} {
		if !slices.ContainsFunc(list, func(p api.PluginInfo) bool {
			return p.ID == id && p.Incompatible != "" && p.RunningVersion == "" && p.Configured
		}) {
			t.Errorf("stale membership for %s", id)
		}
	}
	if _, err := l.c.RunAction(ctx, source, isolatedActor+"/probe"); err == nil {
		t.Error("action admitted after release")
	}
	if err := l.describe(ctx); err == nil {
		t.Error("management admitted after release")
	}
	if err := l.c.EnrichHistory(ctx, source, api.HistoryEnrichInput{PluginID: isolatedActor, Force: true}); err == nil {
		t.Error("enricher admitted after release")
	}
	if _, err := l.c.StartPlugin(ctx, isolatedSender); err == nil {
		t.Error("backend restarted after release")
	}
	backends, err := l.c.SyncBackends(ctx)
	if err != nil || slices.ContainsFunc(backends, func(b api.SyncBackendInfo) bool { return b.ID == isolatedSender || b.ID == isolatedAlias }) {
		t.Errorf("backend membership: %v", err)
	}
	// Retry the same history item. There must be no dispatch to the old channels.
	retry, err := l.c.Submit(ctx, api.SubmitInput{RequestID: "retry-isolated", HistoryID: source})
	if err != nil {
		t.Fatalf("retry could not read the original item: %v", err)
	}
	if retry.OperationID != "" {
		op, err := l.c.Operation(ctx, string(retry.OperationID))
		if err != nil || len(op.Targets) != 0 {
			t.Errorf("unexpected dispatch on retry: %v", err)
		}
	}
}

func (l isolationLab) blockedRelease(ctx context.Context) {
	t := l.t
	d, owner, v := l.desktopOwner()
	l.channels(ctx)
	isolationFile(t, filepath.Join(l.home, "plugins", "data", isolatedActor, "marker"), "preserve")
	isolationFile(t, filepath.Join(l.home, "plugin-data", isolatedAlias, "marker"), "preserve")
	disk := l.snapshot()
	initial, err := l.c.ListHistory(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	armed := filepath.Join(l.counters, "crash-armed")
	isolationFile(t, armed, "")
	source, op := l.send(ctx, "before-handoff")
	if item, err := l.c.GetHistory(ctx, source); err != nil || !slices.Contains(item.Tags, "processor-ready") {
		t.Fatal("processor did not publish a patch before handoff")
	}
	l.waitCount(isolatedActor+".observe", 1)
	pending := l.holdCalls(ctx, source)
	// A second commit queues an observer behind the actor's shared gate.
	l.submitProbe(ctx, "queued-observer")
	if _, err := l.c.RunAction(ctx, source, "example.restart/probe"); err == nil {
		t.Fatal("crashing process returned success")
	}
	l.waitCount("example.restart.crash", 1)
	if err := os.Remove(armed); err != nil {
		t.Fatal(err)
	}
	l.waitCount(isolatedSender+".crash", 1)
	hold := filepath.Join(l.counters, "hold-processor")
	isolationFile(t, hold, "")
	committed := make(chan engine.SubmissionResult, 1)
	go func() {
		r, err := l.c.Submit(ctx, api.SubmitInput{RequestID: "blocked-processor",
			Snapshot: clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte("processed")}}}})
		if err != nil {
			t.Errorf("blocked processor submission: %v", err)
		}
		committed <- r
	}()
	l.waitCount("example.processor.holding", 1)
	before := l.counts()
	l.rec.event("process_before", map[string]any{"counts": before})
	l.releaseDesktop(owner, v)
	started := time.Now()
	for range 2 {
		select {
		case err := <-pending:
			if err == nil {
				t.Error("released callback reported success")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("released callback did not return")
		}
	}
	l.targets(ctx, op, engineapi.TargetFailed)
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	result := <-committed
	l.rec.event("processor_cancel", map[string]any{"sync": result.SyncDisposition, "operation": result.OperationID != ""})
	if result.SyncDisposition != engineapi.SyncNotRequested || result.OperationID != "" {
		t.Fatalf("cancelled block_sync processor allowed dispatch: %s", result.SyncDisposition)
	}
	if item, err := l.c.GetHistory(ctx, string(result.HistoryID)); err != nil || slices.Contains(item.Tags, "late-processor") {
		t.Fatalf("lost the in-flight commit or applied a cancelled patch: %v", err)
	}
	l.waitCount("example.processor.cancelled", 1)
	if page, err := l.c.ListHistory(ctx, "", ""); err != nil || len(page.Items) != len(initial.Items)+3 {
		t.Fatalf("unexpected history after cancelling the in-flight action: %v", err)
	}
	l.checkDetached(ctx, source)
	closed := l.counts()
	l.rec.event("process_detached", map[string]any{"counts": closed})
	for _, id := range []string{isolatedActor, "example.processor", isolatedAlias} {
		if closed[id+".close"] != 1 || closed[id+".start"] != 1 {
			t.Errorf("expected one start and one close for %s", id)
		}
	}
	for _, event := range []string{"action", "manage", "enrich"} {
		if closed[isolatedActor+"."+event+"-cancelled"] != 1 {
			t.Errorf("missing cancellation for %s", event)
		}
	}
	if closed["example.disabled.launch"] != 0 || closed["example.restart.launch"] != 1 ||
		closed[isolatedSender+".launch"] != 1 || closed[isolatedActor+".observe"] != 1 {
		t.Error("unexpected launch, restart or delivery of queued event")
	}
	for i := 0; time.Since(started) < 8*time.Second; i++ {
		l.submitProbe(ctx, fmt.Sprintf("after-handoff-%d", i))
		time.Sleep(250 * time.Millisecond)
	}
	after := l.counts()
	l.rec.event("process_window", map[string]any{"counts": after, "observed_ms": time.Since(started).Milliseconds()})
	if !maps.Equal(closed, after) || !maps.Equal(disk, l.snapshot()) {
		t.Error("callback, restart or durable mutation after release")
	}
	item, err := l.c.GetHistory(ctx, source)
	if err != nil || slices.Contains(item.Tags, "late-enrichment") {
		t.Errorf("lost history or published late enrichment: %v", err)
	}
	l.signal(d, syscall.SIGTERM)
	d.wait(t, 15*time.Second)
	l.assertStopped(v.PID, 5*time.Second)
	if !maps.Equal(closed, l.counts()) {
		t.Error("final shutdown repeated plugin cleanup")
	}
	if err := os.Remove(filepath.Join(l.counters, "hold")); err != nil {
		t.Fatal(err)
	}
}

func (l isolationLab) recovery(ctx context.Context) {
	t := l.t
	d, owner, v := l.desktopOwner()
	source, _ := l.send(ctx, "after-compatible-restart")
	if _, err := l.c.RunAction(ctx, source, isolatedActor+"/probe"); err != nil {
		t.Fatal(err)
	}
	if err := l.describe(ctx); err != nil {
		t.Fatal(err)
	}
	if err := l.c.EnrichHistory(ctx, source, api.HistoryEnrichInput{PluginID: isolatedActor, Force: true}); err != nil {
		t.Fatal(err)
	}
	l.waitCount(isolatedActor+".enrich", 2)
	l.waitCount(isolatedActor+".launch", 2)
	l.waitCount(isolatedActor+".action", 2)
	l.waitCount(isolatedActor+".manage", 2)
	l.rec.event("process_recovery", map[string]any{"counts": l.counts()})
	l.releaseDuringUpdate(ctx, owner, v)
	l.signal(d, syscall.SIGTERM)
	d.wait(t, 15*time.Second)
	l.assertStopped(v.PID, 5*time.Second)
}

func (l isolationLab) releaseDuringUpdate(ctx context.Context, owner *os.File, v servicelifecycle.Instance) {
	t := l.t
	hold := filepath.Join(l.counters, "hold-update")
	isolationFile(t, hold, "")
	done := make(chan error, 1)
	go func() {
		_, err := l.c.InstallPlugin(ctx, api.PluginInstallRequest{
			Repository: "https://github.com/example/sender", Ref: strings.Repeat("b", 40), Replace: true,
		})
		done <- err
	}()
	l.waitCount(isolatedSender+".updating", 1)
	if _, err := owner.WriteString(servicelifecycle.OwnerReleaseMarker); err != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("live replacement lost the installation lock: %v", err)
	}
	l.waitInstance(10*time.Second, func(cur servicelifecycle.Instance) bool {
		return cur.ID == v.ID && cur.Mode == servicelifecycle.ModeStandalone
	})
	for _, id := range []string{isolatedSender, isolatedAlias} {
		l.waitCount(id+".start", 3)
	}
	l.waitCount(isolatedSender+".close", 2) // The first process crashed.
	l.waitCount(isolatedAlias+".close", 3)
	l.rec.event("release_during_update", map[string]any{"counts": l.counts()})
}

func (l isolationLab) earlyRelease() {
	t := l.t
	hold := filepath.Join(l.counters, "hold-start")
	isolationFile(t, hold, "")
	isolationFile(t, filepath.Join(l.counters, "stall-close"), "")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	d := l.spawn("unicd", r, "--desktop-owned")
	_ = r.Close()
	l.waitCount(isolatedActor+".starting", 1)
	if _, err := w.WriteString(servicelifecycle.OwnerReleaseMarker); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	v := l.waitInstance(20*time.Second, func(v servicelifecycle.Instance) bool {
		return v.Mode == servicelifecycle.ModeStandalone && v.PID == d.cmd.Process.Pid && v.DesktopVersion == ""
	})
	l.waitCount(isolatedActor+".close", 3)
	l.waitCount(isolatedAlias+".stalled", 1)
	l.submitProbe(t.Context(), "after-stalled-close")
	l.rec.event("release_during_start", map[string]any{"counts": l.counts()})
	l.signal(d, syscall.SIGTERM)
	d.wait(t, 15*time.Second)
	l.assertStopped(v.PID, 5*time.Second)
	segments, err := filepath.Glob(filepath.Join(l.home, "logs", "segment-*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range segments {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for line := range bytes.Lines(data) {
			if bytes.Contains(line, []byte(`"msg":"host.failed"`)) && bytes.Contains(line, []byte(`"code":"incomplete"`)) {
				l.rec.event("cleanup_incomplete", map[string]any{"reported": true})
				return
			}
		}
	}
	t.Fatal("the timed-out close was not reported")
}

func (l *lab) processIsolation() {
	ctx, cancel := context.WithTimeout(l.t.Context(), 120*time.Second)
	defer cancel()
	a := isolationLab{l, api.NewClient(l.sock), shortTemp(l.t)}
	a.install(ctx)
	a.blockedRelease(ctx)
	a.recovery(ctx)
	a.earlyRelease()
}
