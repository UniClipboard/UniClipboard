package delivery

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// DispatchReporter is the narrow registration/progress sink passed to a
// backend during Submit.
type DispatchReporter interface {
	Register(keys []Target) *fault.Error
	Report(key Target, u Update)
}

// ChannelReceiveFunc handles an authorized inbound payload from an external channel.
type ChannelReceiveFunc func(ctx context.Context, backendID api.PluginID, channelID string, r plugin.Received) error

// PluginBackend adapts an in-process plugin.SyncBackend to Delivery.
// The plugin never sees engine types, policies or other backends; what it
// reports is mapped to stable states, and its error text is dropped.
type PluginBackend struct {
	rt                 *lifecycle.Lifetime
	st                 *store.Store
	dev                *devices.Service
	obs                *observability.Service
	settings           func() policy.Settings
	onReceive          ChannelReceiveFunc
	id                 api.PluginID
	kind               api.TransportKind
	sb                 plugin.SyncBackend
	spec               plugin.Spec
	imageFilesAsImages bool
	preparing          atomic.Bool
}

// PluginBackendDeps holds the domain services needed by a PluginBackend.
type PluginBackendDeps struct {
	Runtime   *lifecycle.Lifetime
	Store     *store.Store
	Devices   *devices.Service
	Obs       *observability.Service
	Settings  func() policy.Settings
	OnReceive ChannelReceiveFunc
}

func NewPluginBackend(deps PluginBackendDeps, id api.PluginID, kind api.TransportKind, sb plugin.SyncBackend, spec plugin.Spec, imageFilesAsImages bool) *PluginBackend {
	return &PluginBackend{
		rt:                 deps.Runtime,
		st:                 deps.Store,
		dev:                deps.Devices,
		obs:                deps.Obs,
		settings:           deps.Settings,
		onReceive:          deps.OnReceive,
		id:                 id,
		kind:               kind,
		sb:                 sb,
		spec:               spec,
		imageFilesAsImages: imageFilesAsImages,
	}
}

func (b *PluginBackend) ID() api.PluginID                { return b.id }
func (b *PluginBackend) Kind() api.TransportKind         { return b.kind }
func (b *PluginBackend) SyncBackend() plugin.SyncBackend { return b.sb }
func (b *PluginBackend) Spec() plugin.Spec               { return b.spec }

// Channel conversion is host-configured independently of a plugin's spec.
func (b *PluginBackend) externalChannels() bool   { return b.spec.ExternalChannels }
func (b *PluginBackend) ImageFilesAsImages() bool { return b.imageFilesAsImages }
func (b *PluginBackend) Preparing() bool          { return b.preparing.Load() }
func (b *PluginBackend) SetPreparing(v bool)      { b.preparing.Store(v) }

// EnabledChannels returns IDs of currently enabled channels for this backend.
func (b *PluginBackend) EnabledChannels() []string {
	cs, err := b.st.Channels()
	if err != nil {
		return nil
	}
	var out []string
	for _, c := range cs {
		if c.Enabled && api.PluginID(c.InstanceID) == b.id {
			out = append(out, c.ID)
		}
	}
	return out
}

func (b *PluginBackend) ResolveChannel(ctx context.Context, remote []byte) (string, error) {
	if b.preparing.Load() {
		return "", nil
	}
	release, err := b.rt.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return "", err
	}
	defer release()
	b.rt.Lock()
	enabled := b.rt.Active() && b.settings().Sync.Enabled
	b.rt.Unlock()
	if !enabled {
		return "", nil
	}
	c, lookupErr := b.st.ChannelByContext(string(b.id), remote)
	switch {
	case errors.Is(lookupErr, store.ErrChannelNotFound):
		return "", nil
	case lookupErr != nil:
		return "", devices.ChannelStoreError(lookupErr)
	case !c.Enabled:
		return "", nil
	default:
		return c.ID, nil
	}
}

func (b *PluginBackend) allowsOriginalImage(mime string) bool {
	return b.spec.ExternalChannels && slices.Contains(b.spec.Capabilities, plugin.CapOriginalSend+mime)
}

func (b *PluginBackend) allowsInbound(mime string) bool {
	return !clip.IsOriginalImage(mime) || (b.spec.ExternalChannels && slices.Contains(b.spec.Capabilities, plugin.CapOriginalReceive+mime))
}

func (b *PluginBackend) AuthorizeChannel(ctx context.Context, channelID, mime string) (bool, error) {
	if b.preparing.Load() {
		return false, nil
	}
	release, gateErr := b.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gateErr != nil {
		return false, gateErr
	}
	defer release()
	allowed, err := b.dev.ChannelAllowed(b.id, channelID)
	if err != nil || !allowed {
		return false, err
	}
	b.rt.Lock()
	defer b.rt.Unlock()
	s := b.settings()
	rules := policy.Rules(s.BackendPolicy(b.id))
	return b.rt.Active() && s.Sync.Enabled &&
		(mime == "" || rules.Allows(policy.Receive, false, mime) && (!clip.IsOriginalImage(mime) || b.allowsOriginalImage(mime))), nil
}

func (b *PluginBackend) Receive(ctx context.Context, channelID string, r plugin.Received) error {
	declined := fault.New(api.CodeUnavailable, "the content was declined")
	if b.preparing.Load() || b.onReceive == nil {
		return declined
	}
	if ok, err := b.dev.ChannelAllowed(b.id, channelID); err != nil || !ok || len(r.Parts) == 0 || len(r.Parts) > 16 {
		return declined
	}
	for _, p := range r.Parts {
		if !b.allowsInbound(p.MIME) {
			return declined
		}
	}
	return b.onReceive(ctx, b.id, channelID, r)
}

func (b *PluginBackend) Submit(ctx context.Context, v BackendView, h DispatchReporter) (bool, *fault.Error) {
	if b.preparing.Load() {
		return false, fault.New(api.CodeUnavailable, "the backend is changing versions")
	}
	if len(v.Devices) > 0 {
		return false, nil
	}
	view := plugin.SyncView{SourceApplication: v.Set.Content.Source.Clone(), ID: v.ID, TimestampMs: v.TsMs}
	for _, p := range v.Set.Parts {
		view.Parts = append(view.Parts, plugin.SyncPart{
			MIME: p.Desc.MIME, File: p.Desc.Kind == api.PartFile, Name: p.Desc.Name, Size: p.Desc.Size,
			Open: func(ctx context.Context) (io.ReadCloser, error) {
				rc, err := content.OpenPart(ctx, p)
				if err != nil {
					return nil, err
				}
				return rc, nil
			},
		})
	}
	tk := api.TargetDevice
	switch {
	case b.spec.ExternalChannels:
		tk = api.TargetGroup
		view.Targets = b.EnabledChannels()
		if len(view.Targets) == 0 {
			return false, nil
		}
	case b.kind == api.TransportObjectStore:
		tk = api.TargetRepository
	}
	syncHost := pluginSyncHost{
		b:           b,
		h:           h,
		kind:        tk,
		traceCtx:    v.TraceCtx,
		contentKind: observability.DiagnosticKind(v.Set.Content),
		mu:          &sync.Mutex{},
		spans:       map[string]func(api.TraceSpanFinish){},
	}
	queued, err := b.sb.Submit(ctx, view, syncHost)
	switch {
	case ctx.Err() != nil && err != nil:
		syncHost.finishRemaining("cancelled", api.CodeCancelled)
		return false, fault.Context(ctx.Err())
	case err != nil:
		syncHost.finishRemaining("failed", api.CodeUnavailable)
		return false, fault.New(api.CodeUnavailable, "the sync backend failed")
	}
	return queued, nil
}

type pluginSyncHost struct {
	b           *PluginBackend
	h           DispatchReporter
	kind        api.SyncTargetKind
	traceCtx    context.Context
	contentKind api.DiagnosticContentKind
	mu          *sync.Mutex
	spans       map[string]func(api.TraceSpanFinish)
}

func (s pluginSyncHost) key(t string) Target {
	return Target{Backend: s.b.id, Kind: s.kind, ID: t, ProviderOwnedID: s.kind != api.TargetGroup}
}

func (s pluginSyncHost) diagBackend() api.DiagnosticBackend {
	return observability.DiagnosticBackendFor(string(s.b.id), s.b.id == api.BackendTailcat)
}

func (s pluginSyncHost) finishRemaining(result api.DiagnosticResult, code api.Code) {
	s.mu.Lock()
	remaining := make([]func(api.TraceSpanFinish), 0, len(s.spans))
	for k, end := range s.spans {
		remaining = append(remaining, end)
		delete(s.spans, k)
	}
	s.mu.Unlock()
	backend := s.diagBackend()
	for _, end := range remaining {
		end(api.TraceSpanFinish{Result: result, Code: code, Backend: backend, ContentKind: s.contentKind})
	}
}

func (s pluginSyncHost) Register(targets []string) error {
	if s.b.Preparing() {
		return fault.New(api.CodeUnavailable, "the sync backend is inactive")
	}
	if s.b.spec.ExternalChannels {
		allowed := s.b.EnabledChannels()
		for _, t := range targets {
			if !slices.Contains(allowed, t) {
				return fault.New(api.CodeInvalidArgument, "target is not an enabled channel of this backend")
			}
		}
	}
	if len(targets) == 0 || len(targets) > 1024 {
		return fault.New(api.CodeInvalidArgument, "a backend registers between 1 and 1024 targets")
	}
	keys := make([]Target, len(targets))
	for i, t := range targets {
		if t == "" || len(t) > 128 {
			return fault.New(api.CodeInvalidArgument, "invalid target ID")
		}
		keys[i] = s.key(t)
	}
	if err := s.h.Register(keys); err != nil {
		return err
	}
	backend := s.diagBackend()
	parent := s.traceCtx
	if parent == nil {
		parent = context.Background()
	}
	for _, t := range targets {
		_, end := s.b.obs.StartSpan(parent, api.TraceSpanSpec{
			Name:        "unic.sync.send",
			Kind:        api.TraceSpanClient,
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

var pluginSyncStateSpecs = map[plugin.SyncState]struct {
	state       api.TargetState
	traceResult api.DiagnosticResult
	traceCode   api.Code
	terminal    bool
}{
	plugin.SyncSending:    {api.TargetSending, "", "", false},
	plugin.SyncSent:       {api.TargetSent, "succeeded", "", true},
	plugin.SyncSuperseded: {api.TargetSuperseded, "superseded", "", true},
	plugin.SyncFailed:     {api.TargetFailed, "failed", api.CodeUnavailable, true},
}

func (s pluginSyncHost) Report(target string, st plugin.SyncState, cause error) {
	if s.b.Preparing() {
		st = plugin.SyncFailed
	}
	spec, ok := pluginSyncStateSpecs[st]
	if !ok {
		spec.state = api.TargetQueued
	}
	if spec.terminal {
		s.mu.Lock()
		end := s.spans[target]
		delete(s.spans, target)
		s.mu.Unlock()
		if end != nil {
			end(api.TraceSpanFinish{Result: spec.traceResult, Code: spec.traceCode, Backend: s.diagBackend(), ContentKind: s.contentKind})
		}
	}
	s.h.Report(s.key(target), Update{State: spec.state, Cause: cause})
}
