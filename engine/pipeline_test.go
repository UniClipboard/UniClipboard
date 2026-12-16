package engine

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

type pipelineProcessor struct {
	fakePlugin
	events  []string
	process func(context.Context, plugin.ProcessContext) error
}

func newPipelineProcessor(id string, events []string, fn func(context.Context, plugin.ProcessContext) error) *pipelineProcessor {
	if !strings.Contains(id, ".") {
		id = "test." + id
	}
	p := &pipelineProcessor{
		events:  events,
		process: fn,
	}
	p.spec = plugin.Spec{ID: id, Version: "1", APIVersion: 1, Capabilities: []string{plugin.CapProcessor}}
	p.closed = new([]string)
	return p
}

func (p *pipelineProcessor) Process(ctx context.Context, c plugin.ProcessContext) error {
	return p.process(ctx, c)
}

func withTestProcessors(steps ...*pipelineProcessor) func(*Options) {
	return func(o *Options) {
		for _, p := range steps {
			o.Plugins = append(o.Plugins, api.PluginInstance{Plugin: p, Events: p.events})
		}
	}
}

func composeOptions(fns ...func(*Options)) func(*Options) {
	return func(o *Options) {
		for _, fn := range fns {
			if fn != nil {
				fn(o)
			}
		}
	}
}

func TestPipelineIngressesProcessBeforeDispatch(t *testing.T) {
	var captured, receivedCalls atomic.Int32
	var a, b node
	a = newContentNode(t, composeOptions(withHost, withTestProcessors(
		newPipelineProcessor("example.capture", []string{plugin.EventCaptured}, func(_ context.Context, c plugin.ProcessContext) error {
			captured.Add(1)
			return c.AddTag("captured")
		}),
	)))
	b = newContentNode(t, withTestProcessors(
		newPipelineProcessor("example.receive", []string{plugin.EventReceived}, func(_ context.Context, c plugin.ProcessContext) error {
			receivedCalls.Add(1)
			if c.Item().Origin.Kind != "remote_device" || c.Item().Origin.DeviceID != a.e.ident.DeviceID() {
				t.Error("unauthenticated receive origin")
			}
			return c.AddTag("received")
		}),
	))
	start(t, a)
	start(t, b)
	pairTwo(t, a, b)
	h := importText(t, a.e, "explicit")
	id := commitQueued(t, a.e, h)
	waitSend(t, a.e, id)
	r := waitReceived(t, b.e, 1)
	if textOf(t, b.e, r[0]) != "explicit" {
		t.Fatal("explicit ingress bypassed processing")
	}
	host := newHost(t, a.e)
	host.must(api.ObserveBaseline, "baseline")
	host.must(api.ObserveChange, "observed")
	r = waitReceived(t, b.e, 2)
	if textOf(t, b.e, r[0]) != "observed" {
		t.Fatal("observation ingress bypassed processing")
	}
	if captured.Load() != 2 || receivedCalls.Load() != 2 || len(received(a.e)) != 0 {
		t.Fatal("duplicate processing or remote forwarding")
	}
	if err := a.e.ReleaseContent(bg, h.LeaseID); err != nil {
		t.Fatal(err)
	}
}

func TestPipelineProcessesLocalChangesWithSyncDisabled(t *testing.T) {
	var calls atomic.Int32
	n := newContentNode(t, composeOptions(withHost, withTestProcessors(
		newPipelineProcessor("example.local", []string{plugin.EventCaptured}, func(_ context.Context, c plugin.ProcessContext) error {
			calls.Add(1)
			return c.AddTag("local")
		}),
	)))
	start(t, n)
	updateSettings(t, n.e, func(s *Settings) { s.Sync.Enabled = false })
	h := newHost(t, n.e)
	h.must(api.ObserveBaseline, "baseline")
	if h.must(api.ObserveChange, "local") != api.DispDisabled || calls.Load() != 1 {
		t.Fatal("sync disabled skipped local processing")
	}
	h.must(api.ObserveChange, "local")
	if calls.Load() != 1 {
		t.Fatal("unchanged observation reran processors")
	}
	if stored(n.e) != 0 {
		t.Fatal("local-only processing retained content")
	}
}

func TestPipelineCoalescesConcurrentSubmissions(t *testing.T) {
	entered, proceed := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	n := newContentNode(t, withTestProcessors(
		newPipelineProcessor("example.once", []string{plugin.EventCaptured}, func(ctx context.Context, c plugin.ProcessContext) error {
			if calls.Add(1) == 1 {
				close(entered)
			}
			select {
			case <-proceed:
				return c.AddTag("final")
			case <-ctx.Done():
				return ctx.Err()
			}
		}),
	))
	start(t, n)
	l := newLegacy(t, n)
	h := importText(t, n.e, "original")
	req := api.CommitRequest{RequestID: "concurrent", LeaseID: h.LeaseID}
	ids := make(chan api.OperationID, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			r, err := n.e.CommitContent(bg, req)
			if err != nil || r.Phase != api.SubmissionCommitted || r.SyncDisposition != api.SyncQueued || r.OperationID == "" {
				t.Errorf("concurrent commit: %+v, %v", r, err)
				return
			}
			ids <- r.OperationID
		})
	}
	<-entered
	// A callback must not monopolize the engine state lock.
	ctx, cancel := context.WithTimeout(bg, time.Second)
	defer cancel()
	if _, err := n.e.GetState(ctx); err != nil {
		t.Fatal(err)
	}
	if l.count() != 0 {
		t.Fatal("content dispatched before processing finished")
	}
	close(proceed)
	wg.Wait()
	close(ids)
	var first api.OperationID
	for id := range ids {
		if first == "" {
			first = id
		}
		if id != first {
			t.Fatal("different operations for one request")
		}
	}
	waitSend(t, n.e, first)
	eventually(t, "sent content", func() bool { return l.text() == "original" })
	if calls.Load() != 1 || l.count() != 1 {
		t.Fatal("concurrent request ran twice")
	}
	if err := n.e.ReleaseContent(bg, h.LeaseID); err != nil {
		t.Fatal(err)
	}
	replay, err := n.e.CommitContent(bg, req)
	requireDisposition(t, replay, err, api.SyncQueued)
	if replay.OperationID != first {
		t.Fatal("replay changed operation")
	}
	if calls.Load() != 1 {
		t.Fatal("completed retry reran processing")
	}
}

func TestPipelineSuspendDiscardsLatePatch(t *testing.T) {
	entered := make(chan struct{})
	n := newContentNode(t, withTestProcessors(
		newPipelineProcessor("example.late", []string{plugin.EventCaptured}, func(ctx context.Context, c plugin.ProcessContext) error {
			close(entered)
			<-ctx.Done()
			return c.AddTag("late")
		}),
	))
	start(t, n)
	h := importText(t, n.e, "original")
	done := make(chan error, 1)
	go func() { _, err := commitHandle(n.e, h); done <- err }()
	<-entered
	if err := n.e.SetRuntimeState(bg, api.RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	if err := <-done; code(err) != api.CodeCancelled {
		t.Fatalf("late patch: %v", err)
	}
	if err := n.e.ReleaseContent(bg, h.LeaseID); err != nil {
		t.Fatal(err)
	}
	if stored(n.e) != 0 || len(state(t, n.e).Operations) != 0 {
		t.Fatal("cancelled processing published or retained content")
	}
}

func TestPipelineReceiveRechecksAdmissionAfterProcessing(t *testing.T) {
	for _, mode := range []string{"policy", "trust"} {
		t.Run(mode, func(t *testing.T) {
			entered, proceed, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
			a := newContentNode(t, nil)
			b := newContentNode(t, withTestProcessors(
				newPipelineProcessor("example.receive", []string{plugin.EventReceived}, func(ctx context.Context, c plugin.ProcessContext) error {
					close(entered)
					defer close(finished)
					select {
					case <-proceed:
						return c.AddTag("prepared")
					case <-ctx.Done():
						return ctx.Err()
					}
				}),
			))
			start(t, a)
			start(t, b)
			pairTwo(t, a, b)
			h := importText(t, a.e, "original")
			id := commitQueued(t, a.e, h)
			<-entered
			if mode == "policy" {
				updateSettings(t, b.e, policy(api.BackendTailcat, func(p *api.BackendSyncPolicy) { p.Text = false }))
			} else if d, ok := listedDevice(b, a); !ok {
				t.Fatal("a is not listed")
			} else if err := b.e.UnpairDevice(bg, api.UnpairDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision}); err != nil {
				t.Fatal(err)
			}
			close(proceed)
			<-finished
			waitSend(t, a.e, id)
			eventually(t, "discarded receive releases its reservation", func() bool { return stored(b.e) == 0 })
			if len(received(b.e)) != 0 {
				t.Fatal("revoked receive was published")
			}
			if err := a.e.ReleaseContent(bg, h.LeaseID); err != nil {
				t.Fatal(err)
			}
		})
	}
}
