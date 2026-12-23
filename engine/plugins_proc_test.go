package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugins/examples/loopback"
)

// procHelper is the plugin side of the process tests: the test binary
// re-executes itself with UNIC_TEST_PLUGIN set.
type procHelper struct{}

func procHelperSpec() plugin.Spec {
	return plugin.Spec{ID: "example.helper", Version: "1.0.0", APIVersion: 1,
		Capabilities: []string{plugin.CapProcessor, plugin.CapAction},
		Actions: []plugin.ActionSpec{{
			ID: "upper", Title: "Upper", Accepts: []string{"text"},
			Placements:  []string{plugin.ActionPlacementHistoryItemMenu, plugin.ActionPlacementHistoryToolbar},
			PostActions: []string{plugin.ActionPostCopy, plugin.ActionPostNotify},
		}}}
}

func (procHelper) Spec() plugin.Spec {
	spec := procHelperSpec()
	if os.Getenv("UNIC_TEST_PLUGIN") == "action" {
		spec.Capabilities = []string{plugin.CapAction}
	}
	return spec
}
func (procHelper) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (procHelper) Start(context.Context) error                            { return nil }
func (procHelper) Close(context.Context) error                            { return nil }
func (procHelper) Process(_ context.Context, pc plugin.ProcessContext) error {
	it := pc.Item()
	text := it.Text
	if strings.Contains(text, "crash") {
		os.Exit(3)
	}
	if strings.Contains(text, "hang") {
		time.Sleep(time.Hour)
	}
	if strings.Contains(text, "secret-drop") {
		if err := pc.SetPersist(false); err != nil {
			return err
		}
		return pc.SetSync(false)
	}
	if it.Origin.Kind == "external" && it.Origin.PluginID != "" {
		if err := pc.AddTag("ext:" + it.Origin.PluginID); err != nil {
			return err
		}
	}
	if strings.Contains(text, "@") {
		return pc.AddTag("email")
	}
	return nil
}
func (procHelper) Run(_ context.Context, ac plugin.ActionContext) error {
	return ac.SetText(strings.ToUpper(ac.Item().Text))
}

func TestMain(m *testing.M) {
	if v := os.Getenv("UNIC_TEST_PLUGIN"); v != "" {
		if s := os.Getenv("UNIC_TEST_STDERR"); s != "" {
			fmt.Fprintln(os.Stderr, s) // a plugin that chatters: the host must not forward it
		}
		if v == "tcppeer" {
			_ = plugin.Serve(&loopback.Peer{})
			os.Exit(0)
		}
		if v == "channel" {
			_ = plugin.Serve(&chanHelper{})
			os.Exit(0)
		}
		_ = plugin.Serve(procHelper{})
		os.Exit(0)
	}
	os.Exit(m.Run())
}

var procExe = sync.OnceValues(func() (string, string) {
	path, err := os.Executable()
	if err != nil {
		panic(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(b)
	return path, hex.EncodeToString(sum[:])
})

func procInstance(onError string) api.PluginInstance {
	path, digest := procExe()
	return api.PluginInstance{OnError: onError, Process: &api.PluginProcess{
		Path: path, SHA256: digest, Args: []string{"-test.run=^$"}, Env: []string{"UNIC_TEST_PLUGIN=1"}, Spec: procHelperSpec(),
		Options: api.PluginProcessOptions{ProcessTimeout: 150 * time.Millisecond, CancelGrace: 100 * time.Millisecond, Backoff: []time.Duration{20 * time.Millisecond}},
	}}
}

func TestProcessPluginAnnotatesAndRunsActions(t *testing.T) {
	n := newContentNode(t, func(o *Options) { o.Plugins = []api.PluginInstance{procInstance("")} })
	start(t, n)
	r := commitText(t, n.e, "m", "mail me@example.com")
	it, err := n.e.GetItem(bg, r.HistoryID)
	if err != nil || !slices.Equal(it.Tags, []string{"email"}) {
		t.Fatalf("%v %v", it.Tags, err)
	}
	a, err := n.e.RunAction(bg, api.RunActionRequest{RequestID: "a", Key: "example.helper/upper", HistoryID: r.HistoryID})
	if err != nil {
		t.Fatal(err)
	}
	if got := historyText(t, n.e, a.HistoryID); got != "MAIL ME@EXAMPLE.COM" {
		t.Fatalf("got %q", got)
	}
	ai, _ := n.e.GetItem(bg, a.HistoryID)
	if ai.Origin.Kind != api.OriginKindAction || ai.Origin.PluginID != "example.helper" || !slices.Equal(ai.Tags, []string{"email"}) {
		t.Fatalf("%+v", ai)
	}
}

func TestHungProcessPluginDoesNotBlockCommit(t *testing.T) {
	n := newContentNode(t, func(o *Options) { o.Plugins = []api.PluginInstance{procInstance("")} })
	start(t, n)
	begin := time.Now()
	r := commitText(t, n.e, "h", "hang forever me@example.com")
	if d := time.Since(begin); d > 3*time.Second {
		t.Fatalf("commit took %v", d)
	}
	it, err := n.e.GetItem(bg, r.HistoryID)
	if err != nil || len(it.Tags) != 0 {
		t.Fatalf("a failed processor must leave no annotations: %v %v", it.Tags, err)
	}
	// Each recovery probe needs fresh content. A repeat keeps the tags
	// from the first commit even when a later processor succeeds.
	deadline := time.Now().Add(10 * time.Second)
	for i := 0; ; i++ {
		req := fmt.Sprintf("ok%d", i)
		r = commitText(t, n.e, req, "mail "+req+"@example.com")
		if it, _ := n.e.GetItem(bg, r.HistoryID); slices.Contains(it.Tags, "email") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("plugin never recovered")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestProcessPluginRejectedAtStartup(t *testing.T) {
	bad := procInstance("")
	bad.Process.SHA256 = strings.Repeat("0", 64)
	opts, _ := newOpts(t, t.TempDir())
	opts.Plugins = []api.PluginInstance{bad}
	if e, err := New(bg, opts); err == nil {
		_ = e.Close(bg)
		t.Fatal("started with a wrong digest")
	}
	both := procInstance("")
	both.Plugin = procHelper{}
	opts.Plugins = []api.PluginInstance{both}
	if e, err := New(bg, opts); err == nil {
		_ = e.Close(bg)
		t.Fatal("accepted Plugin and Process together")
	}
	opts.Plugins = []api.PluginInstance{procInstance("explode")}
	if e, err := New(bg, opts); err == nil {
		_ = e.Close(bg)
		t.Fatal("accepted an unknown on_error")
	}
}

func TestRestartPluginAfterItGaveUp(t *testing.T) {
	in := procInstance("")
	in.Process.Options.MaxRestarts = 1
	in.Process.Options.RestartWindow = time.Minute
	n := newContentNode(t, func(o *Options) {
		o.Plugins = []api.PluginInstance{in, {Plugin: fakeProcessor{fakePlugin{spec: plugin.Spec{ID: "ok.inproc", Version: "1", APIVersion: 1, Capabilities: []string{plugin.CapProcessor}}, closed: new([]string)}}}}
	})
	start(t, n)
	id := api.PluginID("example.helper")
	if code(n.e.RestartPlugin(bg, id)) != api.CodeInvalidState {
		t.Fatal("restarted a running plugin")
	}
	if code(n.e.RestartPlugin(bg, "no.such")) != api.CodeNotFound {
		t.Fatal("restarted an unknown plugin")
	}
	if code(n.e.RestartPlugin(bg, "ok.inproc")) != api.CodeUnsupported {
		t.Fatal("restarted an in-process plugin")
	}
	tagged := func(req string) bool {
		r := commitText(t, n.e, req, "mail "+req+"@example.com") // unique: identical content is deduplicated
		it, _ := n.e.GetItem(bg, r.HistoryID)
		return slices.Contains(it.Tags, "email")
	}
	for i := 0; i < 2; i++ { // a budget of one restart is exceeded by the second crash
		eventually(t, "plugin working", func() bool { return tagged(fmt.Sprintf("w%d-%d", i, time.Now().UnixNano())) })
		commitText(t, n.e, fmt.Sprintf("c%d", i), fmt.Sprintf("crash now %d", i))
	}
	eventually(t, "the plugin gave up and restarts on request", func() bool { return n.e.RestartPlugin(bg, id) == nil })
	if !tagged("after") {
		t.Fatal("not working after an explicit restart")
	}
}

func TestProcessPluginReceivesExternalChannelOrigin(t *testing.T) {
	b := &storeBackend{id: "test.ext", kind: plugin.TransportObjectStore, chans: true}
	n := newContentNode(t, func(o *Options) {
		o.Plugins = []api.PluginInstance{
			procInstance(""),
			{Plugin: b},
		}
	})
	start(t, n)
	ch := addCh(t, n, "test.ext")

	// Sensitive external-channel content is intercepted by the subprocess processor (SetPersist(false)).
	if err := b.rcv.Receive(bg, ch.ID, plugin.Received{
		Transfer: "ext-t1",
		View:     "ext-v1",
		Parts:    []plugin.ReceivedPart{{MIME: MimeText, Data: []byte("secret-drop payload")}},
	}); err != nil {
		t.Fatalf("Receive secret-drop: %v", err)
	}
	page, err := n.e.ListHistory(bg, api.ListHistoryRequest{Limit: 10})
	if err != nil {
		t.Fatalf("ListHistory: %v", err)
	}
	if len(page.Items) != 0 {
		t.Fatalf("expected external-channel secret-drop not to persist, got %d items", len(page.Items))
	}

	// Normal external-channel content passes through with origin.kind="external" and receives the processor's tag.
	if err := b.rcv.Receive(bg, ch.ID, plugin.Received{
		Transfer: "ext-t2",
		View:     "ext-v2",
		Parts:    []plugin.ReceivedPart{{MIME: MimeText, Data: []byte("hello from external channel")}},
	}); err != nil {
		t.Fatalf("Receive benign: %v", err)
	}
	page, err = n.e.ListHistory(bg, api.ListHistoryRequest{Limit: 10})
	if err != nil {
		t.Fatalf("ListHistory: %v", err)
	}
	if len(page.Items) != 1 || !slices.Contains(page.Items[0].Tags, "ext:test.ext") {
		t.Fatalf("expected 1 persisted item tagged ext:test.ext, got %+v", page.Items)
	}
}

func TestActionReplayAfterPluginStop(t *testing.T) {
	in := procInstance("")
	in.Process.Spec.Capabilities = []string{plugin.CapAction}
	in.Process.Env = []string{"UNIC_TEST_PLUGIN=action"}
	n := newContentNode(t, func(o *Options) { o.Plugins = []api.PluginInstance{in} })
	start(t, n)
	src := commitText(t, n.e, "source", "example")
	req := api.RunActionRequest{RequestID: "once", Key: "example.helper/upper", HistoryID: src.HistoryID}
	first, err := n.e.RunAction(bg, req)
	if err != nil || first.HistoryID == "" {
		t.Fatalf("initial action: %v", err)
	}
	if err := n.e.StopExternalPlugin(bg, "example.helper", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if replay, err := n.e.RunAction(bg, req); err != nil || replay.HistoryID != first.HistoryID {
		t.Fatalf("retained action: %v", err)
	}
	req.Key = "missing/action"
	if _, err := n.e.RunAction(bg, req); code(err) != api.CodeConflict {
		t.Fatalf("changed action: %v", err)
	}
	req.RequestID = "fresh"
	req.Key = "example.helper/upper"
	if _, err := n.e.RunAction(bg, req); code(err) != api.CodeNotFound || historyTotal(t, n.e) != 2 {
		t.Fatalf("new action after stop: %v", err)
	}
}
