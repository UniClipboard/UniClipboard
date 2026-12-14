package usecase

import (
	"context"
	"io"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/plugin"
)

// pluginBackend adapts an in-process plugin.SyncBackend to the engine's
// syncBackend. The plugin never sees engine types, policies or other
// backends; what it reports is mapped to stable states, and its error text is
// dropped because it could carry addresses or tokens.
type pluginBackend struct {
	e                  *Node
	id                 ids.Plugin
	kind               TransportKind
	sb                 plugin.SyncBackend
	spec               plugin.Spec
	imageFilesAsImages bool
	preparing          atomic.Bool // reject channel callbacks until live publication
}

func (b *pluginBackend) ID() ids.Plugin      { return b.id }
func (b *pluginBackend) Kind() TransportKind { return b.kind }

func (b *pluginBackend) Submit(ctx context.Context, v backendView, h *dispatchHost) (bool, *fault.Error) {
	if b.preparing.Load() {
		return false, fault.New(fault.Unavailable, "the backend is changing versions")
	}
	if len(v.devices) > 0 {
		return false, nil // a device selection addresses peer sessions only
	}
	view := plugin.SyncView{SourceApplication: v.set.c.Source.Clone(), ID: v.id, TimestampMs: v.tsMs}
	for _, p := range v.set.parts {
		p := p
		view.Parts = append(view.Parts, plugin.SyncPart{
			MIME: p.Desc.MIME, File: p.Desc.Kind == content.PartFile, Name: p.Desc.Name, Size: p.Desc.Size,
			Open: func(ctx context.Context) (io.ReadCloser, error) {
				rc, err := content.OpenPart(ctx, p)
				if err != nil {
					return nil, err
				}
				return rc, nil
			},
		})
	}
	tk := delivery.TargetDevice
	switch {
	case b.spec.ExternalChannels:
		tk = delivery.TargetGroup
		view.Targets = b.enabledChannels()
		if len(view.Targets) == 0 {
			return false, nil // nobody enabled: nothing to send, nothing to call
		}
	case b.kind == TransportObjectStore:
		tk = delivery.TargetRepository
	}
	syncHost := pluginSyncHost{
		b:           b,
		h:           h,
		kind:        tk,
		traceCtx:    v.traceCtx,
		contentKind: diagnosticKind(v.set.c),
		mu:          &sync.Mutex{},
		spans:       map[string]func(TraceSpanFinish){},
	}
	queued, err := b.sb.Submit(ctx, view, syncHost)
	switch {
	case ctx.Err() != nil && err != nil:
		syncHost.finishRemaining("cancelled", fault.Cancelled)
		return false, fault.Context(ctx.Err())
	case err != nil:
		syncHost.finishRemaining("failed", fault.Unavailable)
		return false, fault.New(fault.Unavailable, "the sync backend failed")
	}
	return queued, nil
}

type pluginSyncHost struct {
	b           *pluginBackend
	h           *dispatchHost
	kind        delivery.SyncTargetKind
	traceCtx    context.Context
	contentKind DiagnosticContentKind
	mu          *sync.Mutex
	spans       map[string]func(TraceSpanFinish)
}

func (s pluginSyncHost) key(t string) delivery.Target {
	return delivery.Target{Backend: s.b.id, Kind: s.kind, ID: t, ProviderOwnedID: s.kind != delivery.TargetGroup}
}

func (s pluginSyncHost) finishRemaining(result DiagnosticResult, code fault.Code) {
	s.mu.Lock()
	remaining := make([]func(TraceSpanFinish), 0, len(s.spans))
	for k, end := range s.spans {
		remaining = append(remaining, end)
		delete(s.spans, k)
	}
	s.mu.Unlock()
	backend := diagnosticBackend(s.b.id)
	for _, end := range remaining {
		end(TraceSpanFinish{Result: result, Code: code, Backend: backend, ContentKind: s.contentKind})
	}
}

func (s pluginSyncHost) Register(targets []string) error {
	if s.b.spec.ExternalChannels {
		allowed := s.b.enabledChannels()
		for _, t := range targets {
			if !slices.Contains(allowed, t) {
				return fault.New(fault.InvalidArgument, "target is not an enabled channel of this backend")
			}
		}
	}
	if len(targets) == 0 || len(targets) > 1024 {
		return fault.New(fault.InvalidArgument, "a backend registers between 1 and 1024 targets")
	}
	keys := make([]delivery.Target, len(targets))
	for i, t := range targets {
		if t == "" || len(t) > 128 {
			return fault.New(fault.InvalidArgument, "invalid target ID")
		}
		keys[i] = s.key(t)
	}
	if err := s.h.Register(keys); err != nil {
		return err
	}
	backend := diagnosticBackend(s.b.id)
	parent := s.traceCtx
	if parent == nil {
		parent = context.Background()
	}
	for _, t := range targets {
		_, end := s.b.e.startSpan(parent, TraceSpanSpec{
			Name:        "unic.sync.send",
			Kind:        TraceSpanClient,
			Backend:     backend,
			ContentKind: s.contentKind,
		})
		s.mu.Lock()
		if _, exists := s.spans[t]; !exists {
			s.spans[t] = end
		}
		s.mu.Unlock()
	}
	return nil
}

func (s pluginSyncHost) Report(target string, st plugin.SyncState, cause error) {
	var ts delivery.TargetState
	var traceResult DiagnosticResult
	var traceCode fault.Code
	terminal := false
	switch st {
	case plugin.SyncSending:
		ts = delivery.TargetSending
	case plugin.SyncSent:
		ts = delivery.TargetSent
		traceResult, terminal = "succeeded", true
	case plugin.SyncSuperseded:
		ts = delivery.TargetSuperseded
		traceResult, terminal = "superseded", true
	case plugin.SyncFailed:
		ts = delivery.TargetFailed
		traceResult, traceCode, terminal = "failed", fault.Unavailable, true
	default:
		ts = delivery.TargetQueued
	}
	if terminal {
		s.mu.Lock()
		end := s.spans[target]
		delete(s.spans, target)
		s.mu.Unlock()
		if end != nil {
			end(TraceSpanFinish{Result: traceResult, Code: traceCode, Backend: diagnosticBackend(s.b.id), ContentKind: s.contentKind})
		}
	}
	s.h.Report(s.key(target), delivery.Update{State: ts, Cause: cause})
}
