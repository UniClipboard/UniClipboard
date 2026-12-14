package usecase

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/plugin"
)

// Private fixtures use the same subscription and execution chain as registered plugins.
type pipelineProcessor struct {
	fakePlugin
	events    []pipelineEvent
	blockSync bool
	process   func(context.Context, *processingContext) error
}

func newPipelineProcessor(id string, events []pipelineEvent, blockSync bool, fn func(context.Context, *processingContext) error) *pipelineProcessor {
	return &pipelineProcessor{spec: plugin.Spec{ID: id}, events: events, blockSync: blockSync, process: fn}
}

func (p *pipelineProcessor) Process(ctx context.Context, c plugin.ProcessContext) error {
	return p.process(ctx, c.(processView).processingContext)
}

func (e *Node) setTestProcessors(steps ...*pipelineProcessor) {
	var chain plugins.Chain
	for _, p := range steps {
		chain.Activate(p, p.Spec(), p.events, p.blockSync, nil)
	}
	e.plugins.chain = chain
}

func (c *processingContext) Item() pipelineItem {
	i := c.item
	i.SourceApplication = i.SourceApplication.Clone()
	i.Formats = slices.Clone(i.Formats)
	i.Files = slices.Clone(i.Files)
	return i
}

func pipelineInput(t *testing.T, e *Node, text string) *content.Object {
	t.Helper()
	h := importText(t, e, text)
	c, err := e.cs.Lookup(h.LeaseID, true)
	if err != nil {
		t.Fatal(err)
	}

	if err := e.ReleaseContent(bg, h.LeaseID); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPipelineAtomicPatchesAndOwnership(t *testing.T) {
	n := newContentNode(t, nil)
	var ended *processingContext
	n.e.setTestProcessors(
		newPipelineProcessor("example.first", []pipelineEvent{pipelineCaptured}, false, func(_ context.Context, c *processingContext) error {
			ended = c
			if err := c.AddTag("keep"); err != nil {
				return err
			}
			return c.SetExpire(time.Hour)
		}),
		newPipelineProcessor("example.broken", []pipelineEvent{pipelineCaptured}, true, func(_ context.Context, c *processingContext) error {
			if err := c.SetPersist(false); err != nil {
				return err
			}
			if err := c.RemoveTag("keep"); err != nil {
				return err
			}
			return errors.New("private body and path must not escape")
		}),
		newPipelineProcessor("example.last", []pipelineEvent{pipelineCaptured}, false, func(_ context.Context, c *processingContext) error {
			if p := c.Policy(); !p.Persist || p.ExpireAfter != time.Hour || len(p.Tags) != 1 {
				t.Error("failed patch was not rolled back")
			}
			snapshot := c.Policy()
			snapshot.Tags[0] = "outside"
			if err := c.SetSync(true); err != nil {
				return err
			}
			return c.SetExpire(time.Minute)
		}),
	)
	out, err := n.e.processContent(bg, pipelineCaptured, pipelineInput(t, n.e, "original"), pipelineOrigin{kind: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	if out.item.Text != "original" || out.policy.Sync || !out.policy.Persist || out.policy.Tags[0] != "keep" || out.policy.ExpireAfter != time.Minute {
		t.Fatalf("unexpected prepared item/policy: %+v %+v", out.item, out.policy)
	}
	if out.item.Origin.kind != "explicit" {
		t.Fatalf("wrong provenance: %+v", out.item)
	}
	if code(ended.AddTag("late")) != fault.ResourceExpired {
		t.Fatal("ended context accepted mutation")
	}
	if stored(n.e) != int64(len("original")) {
		t.Fatalf("temporary content leaked: %d", stored(n.e))
	}
	n.e.cs.Drop(out.c)
	if stored(n.e) != 0 {
		t.Fatal("prepared reference leaked")
	}
}

func TestPipelineIgnoredMethodFailureRollsBackPatch(t *testing.T) {
	n := newContentNode(t, nil)
	n.e.setTestProcessors(
		newPipelineProcessor("example.invalid", []pipelineEvent{pipelineCaptured}, false, func(_ context.Context, c *processingContext) error {
			if err := c.SetPersist(false); err != nil {
				return err
			}
			_ = c.SetExpire(time.Nanosecond)
			return nil
		}),
	)
	out, err := n.e.processContent(bg, pipelineCaptured, pipelineInput(t, n.e, "original"), pipelineOrigin{kind: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	defer n.e.cs.Drop(out.c)
	if !out.policy.Persist || out.policy.ExpireAfter != 0 {
		t.Fatal("ignored method error committed a partial patch")
	}
}

func TestPipelineCannotChangeContent(t *testing.T) {
	n := newContentNode(t, nil)
	n.e.setTestProcessors(
		newPipelineProcessor("example.tagger", []pipelineEvent{pipelineCaptured}, false, func(_ context.Context, c *processingContext) error {
			if !strings.Contains(c.Item().Text, "@") {
				return nil
			}
			return c.AddTag("email")
		}),
	)
	h, importErr := n.e.ImportContent(bg, content.Input{Representations: []content.RepresentationInput{rep(content.MimeText, "me@example.com"), rep(content.MimeHTML, "<b>me@example.com</b>")}})
	if importErr != nil {
		t.Fatal(importErr)
	}
	c, _ := n.e.cs.Lookup(h.LeaseID, true)

	if err := n.e.ReleaseContent(bg, h.LeaseID); err != nil {
		t.Fatal(err)
	}
	out, err := n.e.processContent(bg, pipelineCaptured, c, pipelineOrigin{kind: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	defer n.e.cs.Drop(out.c)
	if out.c != c || len(out.c.Parts) != 2 || out.item.Origin.kind != "explicit" || len(out.policy.Tags) != 1 || out.policy.Tags[0] != "email" {
		t.Fatal("annotation changed the content or lost the tag")
	}
}

func TestPipelineIngressesProcessBeforeDispatch(t *testing.T) {
	a, b := newContentNode(t, withHost), newContentNode(t, nil)
	var captured, receivedCalls atomic.Int32
	a.e.setTestProcessors(newPipelineProcessor("example.capture", []pipelineEvent{pipelineCaptured}, false, func(_ context.Context, c *processingContext) error {
		captured.Add(1)
		return c.AddTag("captured")
	}))
	b.e.setTestProcessors(newPipelineProcessor("example.receive", []pipelineEvent{pipelineReceived}, false, func(_ context.Context, c *processingContext) error {
		receivedCalls.Add(1)
		if c.Item().Origin.kind != "remote_device" || c.Item().Origin.deviceID != ids.Device(a.e.ident.DeviceID()) {
			t.Error("unauthenticated receive origin")
		}
		return c.AddTag("received")
	}))
	start(t, a)
	start(t, b)
	pairTwo(t, a, b)
	h := importText(t, a.e, "explicit")
	id, err := submit(a.e, h)
	if err != nil {
		t.Fatal(err)
	}
	waitSend(t, a.e, id)
	r := waitReceived(t, b.e, 1)
	if textOf(t, b.e, r[0]) != "explicit" {
		t.Fatal("explicit ingress bypassed processing")
	}
	host := newHost(t, a.e)
	host.must(ObserveBaseline, "baseline")
	host.must(ObserveChange, "observed")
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
	n := newContentNode(t, withHost)
	var calls atomic.Int32
	n.e.setTestProcessors(newPipelineProcessor("example.local", []pipelineEvent{pipelineCaptured}, false, func(_ context.Context, c *processingContext) error {
		calls.Add(1)
		return c.AddTag("local")
	}))
	start(t, n)
	updateSettings(t, n.e, func(s *Settings) { s.Sync.Enabled = false })
	h := newHost(t, n.e)
	h.must(ObserveBaseline, "baseline")
	if h.must(ObserveChange, "local") != DispDisabled || calls.Load() != 1 {
		t.Fatal("sync disabled skipped local processing")
	}
	h.must(ObserveChange, "local")
	if calls.Load() != 1 {
		t.Fatal("unchanged observation reran processors")
	}
	if stored(n.e) != 0 {
		t.Fatal("local-only processing retained content")
	}
}

func TestPipelineCoalescesConcurrentSubmissions(t *testing.T) {
	n := newContentNode(t, nil)
	entered, proceed := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	n.e.setTestProcessors(newPipelineProcessor("example.once", []pipelineEvent{pipelineCaptured}, false, func(ctx context.Context, c *processingContext) error {
		if calls.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-proceed:
			return c.AddTag("final")
		case <-ctx.Done():
			return ctx.Err()
		}
	}))
	start(t, n)
	l := newLegacy(t, n)
	h := importText(t, n.e, "original")
	req := SubmitRequest{RequestID: "concurrent", LeaseID: h.LeaseID, Origin: OriginExplicit}
	ids := make(chan OperationID, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := n.e.SubmitContent(bg, req)
			if err != nil {
				t.Error(err)
			}
			ids <- id
		}()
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
	var first OperationID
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
	if _, err := n.e.SubmitContent(bg, req); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("completed retry reran processing")
	}
}

func TestPipelineSuspendDiscardsLatePatch(t *testing.T) {
	n := newContentNode(t, nil)
	entered := make(chan struct{})
	n.e.setTestProcessors(newPipelineProcessor("example.late", []pipelineEvent{pipelineCaptured}, false, func(ctx context.Context, c *processingContext) error {
		close(entered)
		<-ctx.Done()
		return c.AddTag("late")
	}))
	start(t, n)
	h := importText(t, n.e, "original")
	done := make(chan error, 1)
	go func() { _, err := submit(n.e, h); done <- err }()
	<-entered
	if err := n.e.SetRuntimeState(bg, RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	if err := <-done; code(err) != fault.Cancelled {
		t.Fatalf("late patch: %v", err)
	}
	if err := n.e.ReleaseContent(bg, h.LeaseID); err != nil {
		t.Fatal(err)
	}
	if stored(n.e) != 0 || len(state(t, n.e).Operations) != 0 {
		t.Fatal("cancelled processing published or retained content")
	}
}

func TestPipelineFaultsDiscardWholePatch(t *testing.T) {
	for _, mode := range []string{"panic", "timeout", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			n := newContentNode(t, func(o *Options) {
				o.Settings = DefaultSettings()
				o.Settings.Limits = Limits{MaxFileBytes: 64, MaxTotalBytes: 64}
				o.Resources.MaxStoredBytes = 64
			})
			n.e.setTestProcessors(newPipelineProcessor("example.fault", []pipelineEvent{pipelineCaptured}, true, func(ctx context.Context, c *processingContext) error {
				if err := c.SetPersist(false); err != nil {
					return err
				}
				switch mode {
				case "panic":
					panic("private text")
				case "timeout":
					<-ctx.Done()
				}
				return c.AddTag(strings.Repeat("x", 65))
			}))
			out, err := n.e.processContent(bg, pipelineCaptured, pipelineInput(t, n.e, "base"), pipelineOrigin{kind: "explicit"})
			if err != nil {
				t.Fatal(err)
			}
			if out.item.Text != "base" || !out.policy.Persist || out.policy.Sync || stored(n.e) != 4 {
				t.Fatal("failed/timed-out patch changed content, policy or quota")
			}
			n.e.cs.Drop(out.c)
			if stored(n.e) != 0 {
				t.Fatal("failed patch leaked content")
			}
		})
	}
}

func TestPipelineReceiveRechecksAdmissionAfterProcessing(t *testing.T) {
	for _, mode := range []string{"policy", "trust"} {
		t.Run(mode, func(t *testing.T) {
			a, b := newContentNode(t, nil), newContentNode(t, nil)
			entered, proceed, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
			b.e.setTestProcessors(newPipelineProcessor("example.receive", []pipelineEvent{pipelineReceived}, false, func(ctx context.Context, c *processingContext) error {
				close(entered)
				defer close(finished)
				select {
				case <-proceed:
					return c.AddTag("prepared")
				case <-ctx.Done():
					return ctx.Err()
				}
			}))
			start(t, a)
			start(t, b)
			pairTwo(t, a, b)
			h := importText(t, a.e, "original")
			id, err := submit(a.e, h)
			if err != nil {
				t.Fatal(err)
			}
			<-entered
			if mode == "policy" {
				updateSettings(t, b.e, policy(BackendTailcat, func(p *BackendSyncPolicy) { p.Text = false }))
			} else if d, ok := listedDevice(b, a); !ok {
				t.Fatal("a is not listed")
			} else if err := b.e.UnpairDevice(bg, UnpairDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision}); err != nil {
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

// A plain SetSync(false) is a default a later processor may override;
// block_sync from a failing processor is a lock nothing can lift.
func TestPipelineSetSyncOverridesButBlockSyncDoesNot(t *testing.T) {
	n := newContentNode(t, nil)
	setSync := func(id string, v bool, block bool, fail bool) *pipelineProcessor {
		return newPipelineProcessor(id, []pipelineEvent{pipelineCaptured}, block, func(_ context.Context, c *processingContext) error {
			if err := c.SetSync(v); err != nil {
				return err
			}
			if fail {
				return errors.New("boom")
			}
			return nil
		})
	}
	n.e.setTestProcessors(setSync("example.off", false, false, false), setSync("example.on", true, false, false))
	out, err := n.e.processContent(bg, pipelineCaptured, pipelineInput(t, n.e, "a"), pipelineOrigin{kind: "explicit"})
	if err != nil || !out.policy.Sync {
		t.Fatalf("a later SetSync(true) must win: %+v %v", out, err)
	}
	n.e.cs.Drop(out.c)

	n.e.setTestProcessors(setSync("example.lock", false, true, true), setSync("example.on", true, false, false))
	out, err = n.e.processContent(bg, pipelineCaptured, pipelineInput(t, n.e, "b"), pipelineOrigin{kind: "explicit"})
	if err != nil || out.policy.Sync {
		t.Fatalf("block_sync must not be lifted by a later processor: %+v %v", out, err)
	}
	n.e.cs.Drop(out.c)
}
