package submission

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/plugin"
)

type testPipelineProc struct {
	id        string
	events    []string
	blockSync bool
	fn        func(context.Context, plugin.ProcessContext) error
}

func (p *testPipelineProc) Spec() plugin.Spec {
	return plugin.Spec{ID: p.id, Version: "1", APIVersion: 1, Capabilities: []string{plugin.CapProcessor}}
}
func (*testPipelineProc) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (*testPipelineProc) Start(context.Context) error                            { return nil }
func (*testPipelineProc) Close(context.Context) error                            { return nil }
func (p *testPipelineProc) Process(ctx context.Context, c plugin.ProcessContext) error {
	return p.fn(ctx, c)
}

func newTestPipelineService(t *testing.T, maxBytes int64, procs ...*testPipelineProc) (*Service, *content.Store) {
	t.Helper()
	if maxBytes == 0 {
		maxBytes = 64 << 20
	}
	cs := content.NewStore("test-inst", t.TempDir(), nil, new(atomic.Int64), maxBytes, maxBytes)
	cs.SetLimit(maxBytes)
	obs, err := observability.Open(observability.Config{Audit: &api.AuditOptions{Disabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = obs.Close() })
	reg := &plugins.Registry[delivery.Backend]{}
	for _, p := range procs {
		reg.Chain.Activate(p, p.Spec(), p.events, p.blockSync, nil)
	}
	return &Service{
		instance: "test-inst",
		cs:       cs,
		plugins:  reg,
		obs:      obs,
	}, cs
}

func importTestObject(t *testing.T, cs *content.Store, reps ...api.RepresentationInput) *content.Object {
	t.Helper()
	h, err := cs.Import(context.Background(), api.ContentInput{Representations: reps}, 64<<20, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, ferr := cs.Lookup(h.LeaseID, true)
	if ferr != nil {
		t.Fatal(ferr)
	}
	if ferr := cs.Release(h.LeaseID); ferr != nil {
		t.Fatal(ferr)
	}
	return c
}

func textRep(s string) api.RepresentationInput {
	return api.RepresentationInput{MIME: "text/plain", Size: int64(len(s)), Reader: strings.NewReader(s)}
}

func TestPipelineAtomicPatchesAndOwnership(t *testing.T) {
	var ended plugin.ProcessContext
	svc, cs := newTestPipelineService(t, 0,
		&testPipelineProc{id: "example.first", events: []string{PipelineCaptured}, fn: func(_ context.Context, c plugin.ProcessContext) error {
			ended = c
			if err := c.AddTag("keep"); err != nil {
				return err
			}
			return c.SetExpire(time.Hour)
		}},
		&testPipelineProc{id: "example.broken", events: []string{PipelineCaptured}, blockSync: true, fn: func(_ context.Context, c plugin.ProcessContext) error {
			if err := c.SetPersist(false); err != nil {
				return err
			}
			if err := c.RemoveTag("keep"); err != nil {
				return err
			}
			return errors.New("private body and path must not escape")
		}},
		&testPipelineProc{id: "example.last", events: []string{PipelineCaptured}, fn: func(_ context.Context, c plugin.ProcessContext) error {
			if p := c.Policy(); !p.Persist || p.ExpireAfter != time.Hour || len(p.Tags) != 1 {
				t.Error("failed patch was not rolled back")
			}
			snapshot := c.Policy()
			snapshot.Tags[0] = "outside"
			if err := c.SetSync(true); err != nil {
				return err
			}
			return c.SetExpire(time.Minute)
		}},
	)
	out, err := svc.ProcessContent(context.Background(), PipelineCaptured, importTestObject(t, cs, textRep("original")), plugins.PipelineOrigin{Kind: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Item.Text != "original" || out.Policy.Sync || !out.Policy.Persist || out.Policy.Tags[0] != "keep" || out.Policy.ExpireAfter != time.Minute {
		t.Fatalf("unexpected prepared item/policy: %+v %+v", out.Item, out.Policy)
	}
	if out.Item.Origin.Kind != "explicit" {
		t.Fatalf("wrong provenance: %+v", out.Item)
	}
	if fe := fault.As(ended.AddTag("late")); fe == nil || fe.Code != api.CodeResourceExpired {
		t.Fatalf("ended context accepted mutation: %v", fe)
	}
	if stored, _ := cs.Usage(); stored != int64(len("original")) {
		t.Fatalf("temporary content leaked: %d", stored)
	}
	cs.Drop(out.Content)
	if stored, _ := cs.Usage(); stored != 0 {
		t.Fatal("prepared reference leaked")
	}
}

func TestPipelineIgnoredMethodFailureRollsBackPatch(t *testing.T) {
	svc, cs := newTestPipelineService(t, 0,
		&testPipelineProc{id: "example.invalid", events: []string{PipelineCaptured}, fn: func(_ context.Context, c plugin.ProcessContext) error {
			if err := c.SetPersist(false); err != nil {
				return err
			}
			_ = c.SetExpire(time.Nanosecond)
			return nil
		}},
	)
	out, err := svc.ProcessContent(context.Background(), PipelineCaptured, importTestObject(t, cs, textRep("original")), plugins.PipelineOrigin{Kind: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Drop(out.Content)
	if !out.Policy.Persist || out.Policy.ExpireAfter != 0 {
		t.Fatal("ignored method error committed a partial patch")
	}
}

func TestPipelineCannotChangeContent(t *testing.T) {
	svc, cs := newTestPipelineService(t, 0,
		&testPipelineProc{id: "example.tagger", events: []string{PipelineCaptured}, fn: func(_ context.Context, c plugin.ProcessContext) error {
			if !strings.Contains(c.Item().Text, "@") {
				return nil
			}
			return c.AddTag("email")
		}},
	)
	c := importTestObject(t, cs,
		textRep("me@example.com"),
		api.RepresentationInput{MIME: "text/html", Size: int64(len("<b>me@example.com</b>")), Reader: strings.NewReader("<b>me@example.com</b>")},
	)
	out, err := svc.ProcessContent(context.Background(), PipelineCaptured, c, plugins.PipelineOrigin{Kind: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Drop(out.Content)
	if out.Content != c || len(out.Content.Parts) != 2 || out.Item.Origin.Kind != "explicit" || len(out.Policy.Tags) != 1 || out.Policy.Tags[0] != "email" {
		t.Fatal("annotation changed the content or lost the tag")
	}
}

func TestPipelineFaultsDiscardWholePatch(t *testing.T) {
	for _, mode := range []string{"panic", "timeout", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			svc, cs := newTestPipelineService(t, 64,
				&testPipelineProc{id: "example.fault", events: []string{PipelineCaptured}, blockSync: true, fn: func(ctx context.Context, c plugin.ProcessContext) error {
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
				}},
			)
			out, err := svc.ProcessContent(context.Background(), PipelineCaptured, importTestObject(t, cs, textRep("base")), plugins.PipelineOrigin{Kind: "explicit"})
			if err != nil {
				t.Fatal(err)
			}
			if stored, _ := cs.Usage(); out.Item.Text != "base" || !out.Policy.Persist || out.Policy.Sync || stored != 4 {
				t.Fatal("failed/timed-out patch changed content, policy or quota")
			}
			cs.Drop(out.Content)
			if stored, _ := cs.Usage(); stored != 0 {
				t.Fatal("failed patch leaked content")
			}
		})
	}
}

// A plain SetSync(false) is a default a later processor may override;
// block_sync from a failing processor is a lock nothing can lift.
func TestPipelineSetSyncOverridesButBlockSyncDoesNot(t *testing.T) {
	setSync := func(id string, v, block, fail bool) *testPipelineProc {
		return &testPipelineProc{id: id, events: []string{PipelineCaptured}, blockSync: block, fn: func(_ context.Context, c plugin.ProcessContext) error {
			if err := c.SetSync(v); err != nil {
				return err
			}
			if fail {
				return errors.New("boom")
			}
			return nil
		}}
	}
	svc, cs := newTestPipelineService(t, 0, setSync("example.off", false, false, false), setSync("example.on", true, false, false))
	out, err := svc.ProcessContent(context.Background(), PipelineCaptured, importTestObject(t, cs, textRep("a")), plugins.PipelineOrigin{Kind: "explicit"})
	if err != nil || !out.Policy.Sync {
		t.Fatalf("a later SetSync(true) must win: %+v %v", out, err)
	}
	cs.Drop(out.Content)

	svc, cs = newTestPipelineService(t, 0, setSync("example.lock", false, true, true), setSync("example.on", true, false, false))
	out, err = svc.ProcessContent(context.Background(), PipelineCaptured, importTestObject(t, cs, textRep("b")), plugins.PipelineOrigin{Kind: "explicit"})
	if err != nil || out.Policy.Sync {
		t.Fatalf("block_sync must not be lifted by a later processor: %+v %v", out, err)
	}
	cs.Drop(out.Content)
}
