package engine_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type stoppingBarrierBackend struct {
	id        string
	entered   chan struct{}
	enterOnce sync.Once
	release   chan struct{}
	armStop   chan struct{}
	armed     bool
	mu        sync.Mutex
}

func newStoppingBarrierBackend(id string) *stoppingBarrierBackend {
	return &stoppingBarrierBackend{
		id:      id,
		entered: make(chan struct{}),
		release: make(chan struct{}),
		armStop: make(chan struct{}),
	}
}

func (b *stoppingBarrierBackend) arm() {
	b.mu.Lock()
	b.armed = true
	b.mu.Unlock()
}

func (b *stoppingBarrierBackend) Spec() plugin.Spec {
	return plugin.Spec{
		ID:            b.id,
		Version:       "1.0.0",
		APIVersion:    1,
		Capabilities:  []string{plugin.CapSyncBackend},
		TransportKind: plugin.TransportPeerSessions,
	}
}

func (b *stoppingBarrierBackend) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (b *stoppingBarrierBackend) Start(context.Context) error                            { return nil }
func (b *stoppingBarrierBackend) Close(context.Context) error                            { return nil }
func (b *stoppingBarrierBackend) Bind(context.Context, rpc.Bind) error                   { return nil }

func (b *stoppingBarrierBackend) ApplyState(_ context.Context, s rpc.SyncState) error {
	b.mu.Lock()
	armed := b.armed
	b.mu.Unlock()
	if armed && s.Runtime != "active" {
		b.enterOnce.Do(func() { close(b.entered) })
		<-b.release
	}
	return nil
}

func assertCode(t *testing.T, label string, err error, want engineapi.Code) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("%s: unexpected error %v", label, err)
		}
		return
	}
	var ee *engine.Error
	if !errors.As(err, &ee) || ee == nil || ee.Code != want {
		t.Fatalf("%s: got %v, want code %q", label, err, want)
	}
}

// TestRuntimeAdmissionDuringStop verifies the W1 Runtime lifecycle boundary:
// Stop keeps stopping observable at a backend drain barrier, cancelled waiters
// cannot abort teardown, ReleaseContent always succeeds until Close, and
// queries obey Runtime's phase admission rule.
func TestRuntimeAdmissionDuringStop(t *testing.T) {
	ctx := t.Context()
	backend := newStoppingBarrierBackend("test.barrier")
	e, err := engine.New(ctx, engine.Options{
		DataDir:  t.TempDir(),
		Settings: engine.DefaultSettings(),
		Plugins:  []engineapi.PluginInstance{{Plugin: backend, Builtin: true}},
	})
	if err != nil {
		t.Fatalf("engine.New: %v", err)
	}
	defer func() {
		select {
		case <-backend.release:
		default:
			close(backend.release)
		}
		_ = e.Close(context.Background())
	}()

	if err := e.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	lease, err := e.ImportContent(ctx, engineapi.ContentInput{
		Representations: []engineapi.RepresentationInput{{
			MIME: engine.MimeText, Size: 5, Reader: strings.NewReader("hello"),
		}},
	})
	if err != nil {
		t.Fatalf("ImportContent: %v", err)
	}
	_, err = e.CommitContent(ctx, engineapi.CommitRequest{RequestID: "retained", LeaseID: lease.LeaseID, LocalOnly: true})
	assertCode(t, "commit before stopping", err, "")
	sub, err := e.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("SubscribeEvents: %v", err)
	}
	defer func() { _ = sub.Close() }()
	if snap := sub.Snapshot(); snap.Lifecycle != engineapi.LifecycleRunning {
		t.Fatalf("snapshot lifecycle = %q, want running", snap.Lifecycle)
	}

	backend.arm()

	// Start Stop with a short context that expires while blocked at the barrier;
	// teardown must continue unaffected.
	shortCtx, shortCancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer shortCancel()
	stopErrCh := make(chan error, 1)
	go func() { stopErrCh <- e.Stop(shortCtx) }()

	// Wait for BOTH EventLifecycle (entering stopping) and backend worker arrival.
	evCtx, evCancel := context.WithTimeout(ctx, 5*time.Second)
	ev, err := sub.Next(evCtx)
	// The retained submission can publish asynchronous audit notifications.
	for err == nil && ev.Kind == engineapi.EventAudit {
		ev, err = sub.Next(evCtx)
	}
	evCancel()
	if err != nil || ev.Kind != engineapi.EventLifecycle {
		t.Fatalf("waiting for stopping EventLifecycle: ev=%+v err=%v", ev, err)
	}
	select {
	case <-backend.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("backend worker did not arrive at stop barrier")
	}

	// Ensure cancelled Stop waiter returned timeout without aborting teardown.
	assertCode(t, "cancelled Stop waiter", <-stopErrCh, engineapi.CodeTimeout)

	checkMutations := func() {
		t.Helper()
		before, err := e.GetState(ctx)
		assertCode(t, "before rejected mutations", err, "")
		assertCode(t, "runtime change", e.SetRuntimeState(ctx, engineapi.RuntimeSuspended), engineapi.CodeInvalidState)
		assertCode(t, "cancel retained submission", e.CancelSubmission(ctx, "retained"), engineapi.CodeInvalidState)
		assertCode(t, "restart plugin", e.RestartPlugin(ctx, "test.barrier"), engineapi.CodeInvalidState)
		assertCode(t, "reload plugin", e.ReloadLuaPlugin(ctx, "missing", ""), engineapi.CodeInvalidState)
		after, err := e.GetState(ctx)
		assertCode(t, "after rejected mutations", err, "")
		if after.Runtime != before.Runtime || after.Revision != before.Revision {
			t.Fatal("rejected mutation changed runtime or revision")
		}
	}
	checkMutations()
	// While blocked in stopping:
	// Default shipped rule: GetState and ListDevices succeed.
	wantStoppingQueryCode := engineapi.Code("")
	_, stateErr := e.GetState(ctx)
	assertCode(t, "GetState in stopping", stateErr, wantStoppingQueryCode)
	_, devErr := e.ListDevices(ctx)
	assertCode(t, "ListDevices in stopping", devErr, wantStoppingQueryCode)

	// In every variant, ReleaseContent MUST succeed during stopping.
	assertCode(t, "ReleaseContent in stopping", e.ReleaseContent(ctx, lease.LeaseID), "")

	// Release barrier and wait for Stop to finish.
	close(backend.release)
	assertCode(t, "Stop completion", e.Stop(ctx), "")

	// Wait for stopped EventLifecycle.
	ev2Ctx, ev2Cancel := context.WithTimeout(ctx, 5*time.Second)
	ev2, err := sub.Next(ev2Ctx)
	// The retained submission can publish asynchronous audit notifications.
	for err == nil && ev2.Kind == engineapi.EventAudit {
		ev2, err = sub.Next(ev2Ctx)
	}
	ev2Cancel()
	if err != nil || ev2.Kind != engineapi.EventLifecycle {
		t.Fatalf("waiting for stopped EventLifecycle: ev=%+v err=%v", ev2, err)
	}

	// Stopped: both queries must succeed.
	st, err := e.GetState(ctx)
	assertCode(t, "GetState in stopped", err, "")
	if st.Lifecycle != engineapi.LifecycleStopped {
		t.Fatalf("lifecycle after stop = %q, want stopped", st.Lifecycle)
	}
	_, err = e.ListDevices(ctx)
	assertCode(t, "ListDevices in stopped", err, "")

	checkMutations()
	_, err = e.GetSubmission(ctx, "retained")
	assertCode(t, "retained submission after stop", err, "")
	// Close: both queries must return closed.
	assertCode(t, "Close", e.Close(ctx), "")
	assertCode(t, "cancel after close", e.CancelSubmission(ctx, "retained"), engineapi.CodeClosed)
	_, err = e.GetState(ctx)
	assertCode(t, "GetState after Close", err, engineapi.CodeClosed)
	_, err = e.ListDevices(ctx)
	assertCode(t, "ListDevices after Close", err, engineapi.CodeClosed)
}
