package delivery

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

const MaxOnlineRelaySends = 4

// Backend is one outbound sync transport (peer sessions, object store, or external channel).
type Backend interface {
	ID() ids.Plugin
	Kind() TransportKind
	Submit(ctx context.Context, v BackendView, h DispatchReporter) (queued bool, err *fault.Error)
}

// DispatchRequest carries the immutable submission intent needed by Delivery.
type DispatchRequest struct {
	RequestID           ids.Request
	HistoryID           ids.History
	Origin              operations.Origin
	Restored            bool
	ReconnectCatchup    bool
	LocalOnly           bool
	IsAction            bool
	BackendIDs          []ids.Plugin
	DeviceIDs           []ids.Device
	ExcludeOriginDevice ids.Device
	AuditTrigger        string
}

// DispatchPayload carries the processed content and sequence metadata to offer.
type DispatchPayload struct {
	Content                 *content.Object
	Sync                    bool
	SendSequence            uint64
	ReconnectCatchup        CatchupSend
	DirectoryPreparationErr *fault.Error
	CrossNetworkFileBlocked bool
}

// Service owns outbound dispatch registration, backend selection, peer backends,
// LAN Direct outbound/control, Relay fleet/outbound, send operation transitions,
// history sync recording, and online relay slot accounting.
type Service struct {
	rt                *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	ev                *events.Stream[events.Kind, events.ObjectRef]
	ops               *operations.RequestIndex
	pol               *policy.Store
	st                *store.Store
	ident             *identity.Identity
	cs                *content.Store
	hist              *history.Records
	obs               *observability.Service
	log               *slog.Logger
	dataDir           string
	inboxDir          string
	migrationMode     bool
	hasLANDestination bool
	localDeviceInfo   devices.DeviceInfo
	localCompat       func() uint32
	inbound           PeerInbound
	Relay             *RelayFleet
	plugins           *plugins.Registry[Backend]

	syncBackends        []Backend      // guarded by rt.Lock
	peerProcsMu         sync.RWMutex   // leaf lock guarding peerProcs; never nests rt.Lock
	peerProcs           []*PeerBackend // guarded by peerProcsMu
	peerStateDirty      bool           // guarded by rt.Lock
	peerStateRefreshing bool           // guarded by rt.Lock
	onlineRelaySends    int            // guarded by rt.Lock
	lanSweepTimer       *time.Timer    // guarded by rt.Lock
}

// ServiceConfig supplies the dependencies for delivery.Service.
type ServiceConfig struct {
	Runtime           *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	Events            *events.Stream[events.Kind, events.ObjectRef]
	Ops               *operations.RequestIndex
	Policy            *policy.Store
	Store             *store.Store
	Identity          *identity.Identity
	Content           *content.Store
	History           *history.Records
	Obs               *observability.Service
	Logger            *slog.Logger
	DataDir           string
	InboxDir          string
	MigrationMode     bool
	HasLANDestination bool
	LocalDeviceInfo   devices.DeviceInfo
	LocalCompat       func() uint32
	Inbound           PeerInbound
	Relay             *RelayFleet
	Plugins           *plugins.Registry[Backend]
}

func NewService(cfg ServiceConfig) *Service {
	return &Service{
		rt:                cfg.Runtime,
		ev:                cfg.Events,
		ops:               cfg.Ops,
		pol:               cfg.Policy,
		st:                cfg.Store,
		ident:             cfg.Identity,
		cs:                cfg.Content,
		hist:              cfg.History,
		obs:               cfg.Obs,
		log:               cfg.Logger,
		dataDir:           cfg.DataDir,
		inboxDir:          cfg.InboxDir,
		migrationMode:     cfg.MigrationMode,
		hasLANDestination: cfg.HasLANDestination,
		localDeviceInfo:   cfg.LocalDeviceInfo,
		localCompat:       cfg.LocalCompat,
		inbound:           cfg.Inbound,
		Relay:             cfg.Relay,
		plugins:           cfg.Plugins,
	}
}

func (s *Service) SetInbound(in PeerInbound) { s.inbound = in }

func (s *Service) recvDir() string     { return filepath.Join(s.inboxDir, "recv") }
func (s *Service) lanStateDir() string { return filepath.Join(s.dataDir, "lan-resume") }

func (s *Service) historyChanged(id string) {
	s.rt.Lock()
	s.ev.Publish([]events.ObjectRef{{Type: "history", ID: id}}, events.History)
	s.rt.Unlock()
}

func (s *Service) deviceChanged(id string) {
	s.rt.Lock()
	s.ev.Publish([]events.ObjectRef{{Type: "device", ID: id}}, events.Devices)
	s.rt.Unlock()
}

// SetBackendsLocked replaces the active sync backends list. Caller holds rt.Lock.
func (s *Service) SetBackendsLocked(backends []Backend) {
	s.syncBackends = backends
}

// BackendsLocked returns the active sync backends slice. Caller holds rt.Lock.
func (s *Service) BackendsLocked() []Backend {
	return s.syncBackends
}

// ChannelBackend returns the active external-channel PluginBackend for id, if any.
func (s *Service) ChannelBackend(id ids.Plugin) *PluginBackend {
	s.rt.Lock()
	defer s.rt.Unlock()
	for _, b := range s.syncBackends {
		if pb, ok := b.(*PluginBackend); ok && pb.ID() == id && pb.Spec().ExternalChannels {
			return pb
		}
	}
	return nil
}

// WantsClipboardFileImage reports whether an automatic clipboard copy can use
// an optional PNG alternative for a file.
func (s *Service) WantsClipboardFileImage(ctx context.Context) (bool, error) {
	release, err := s.rt.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return false, err
	}
	defer release()
	return s.WantsClipboardFileImageNow(), nil
}

func (s *Service) WantsClipboardFileImageNow() bool {
	s.rt.Lock()
	if !s.rt.Active() || !s.pol.Settings.Sync.Enabled || !s.pol.Settings.Sync.Automatic {
		s.rt.Unlock()
		return false
	}
	var eligible []*PluginBackend
	for _, b := range s.syncBackends {
		if p, ok := b.(*PluginBackend); ok && p.ImageFilesAsImages() &&
			!p.Preparing() && s.pol.BackendPolicyLocked(p.ID()).Images {
			eligible = append(eligible, p)
		}
	}
	s.rt.Unlock()
	for _, p := range eligible {
		if !p.Preparing() && len(p.EnabledChannels()) > 0 {
			return true
		}
	}
	return false
}

// StartOnlineRelaySend claims one online relay/hedge concurrency slot and holds c.
func (s *Service) StartOnlineRelaySend(c *content.Object) bool {
	s.rt.Lock()
	defer s.rt.Unlock()
	if s.onlineRelaySends >= MaxOnlineRelaySends {
		return false
	}
	s.onlineRelaySends++
	s.cs.Hold(c)
	return true
}

// OnlineRelaySendsLocked returns the active online relay/hedge concurrency count.
func (s *Service) OnlineRelaySendsLocked() int { return s.onlineRelaySends }

// FinishOnlineRelaySend releases one online relay/hedge concurrency slot and drops c.
func (s *Service) FinishOnlineRelaySend(c *content.Object) {
	s.cs.Drop(c)
	s.rt.Lock()
	s.onlineRelaySends--
	s.rt.Unlock()
}

// ReserveSendLocked reserves a new send operation in ops. Caller holds rt.Lock.
func (s *Service) ReserveSendLocked(req ids.Request, prepared bool) (*SendOp, *fault.Error) {
	now := time.Now()
	ms := now.UnixMilli()
	if !prepared {
		key := operations.Key{Kind: string(operations.OperationSend), Digest: sha256.Sum256([]byte(req))}
		entry, id, err := s.ops.Match(req, key, now)
		if err != nil {
			return nil, err
		}
		if entry != nil || id != "" {
			return nil, fault.New(fault.Conflict, "the send operation already exists")
		}
		o := &SendOp{
			Send: &Task{},
			Op: operations.Operation{
				ID: s.ops.NextID(), RequestID: req, Kind: operations.OperationSend,
				CreatedAtMs: ms, UpdatedAtMs: ms, Phase: operations.PhaseQueued,
			},
		}
		if !s.ops.Reserve(o.Op.ID, o) {
			return nil, fault.Retryable(fault.New(fault.ResourceExhausted, "too many operations in progress"))
		}
		s.ops.BindOperation(req, key, o.Op.ID)
		s.SendChangedLocked(o)
		return o, nil
	}
	o := &SendOp{
		Send:        &Task{},
		Unpublished: true,
		Op: operations.Operation{
			ID: s.ops.NextID(), RequestID: req, Kind: operations.OperationSend,
			CreatedAtMs: ms, UpdatedAtMs: ms, Phase: operations.PhaseQueued,
		},
	}
	if !s.ops.Reserve(o.Op.ID, o) {
		return nil, fault.Retryable(fault.New(fault.ResourceExhausted, "too many operations in progress"))
	}
	o.Send.Cancel = s.ops.Result(req).Cancel
	return o, nil
}

func (s *Service) SendChangedLocked(o *SendOp) {
	if !o.Unpublished {
		s.ev.Publish([]events.ObjectRef{{Type: "operation", ID: string(o.Op.ID)}}, events.Operations)
	}
}

func (s *Service) LookupSendLocked(id ids.Operation) *SendOp {
	o, _ := s.ops.Lookup(id).(*SendOp)
	return o
}

func (s *Service) EnvironmentLocked() Environment {
	return Environment{SyncEnabled: s.pol.Settings.Sync.Enabled, Suspended: s.rt.Mode() == lifecycle.RuntimeSuspended}
}

// PublishSendLocked commits a transition and transfers ownership on completion.
func (s *Service) PublishSendLocked(o *SendOp, result Result) *Task {
	phase, outcome := PhaseAndOutcome(result)
	o.Op.Phase, o.Op.Outcome = operations.Phase(phase), outcome
	o.Op.UpdatedAtMs = time.Now().UnixMilli()
	if o.Op.Phase == operations.PhaseCompleted {
		o.Op.Targets = o.Send.Targets()
	}
	s.SendChangedLocked(o)
	if o.Op.Phase != operations.PhaseCompleted {
		return nil
	}
	done := o.Send
	o.Send = nil
	return done
}

// FinishSend performs post-lock cleanup, history summary recording, audit
// completion, and telemetry after a send operation finishes.
func (s *Service) FinishSend(o *SendOp, done *Task) {
	if done == nil {
		return
	}
	op := &o.Op
	s.cs.Drop(done.Content)
	if done.Cancel != nil {
		defer done.Cancel()
	}
	if op.HistoryID != "" && done.Results != nil {
		RecordSync(s.hist, op.HistoryID, done.Results, op.Targets, s.historyChanged)
	}
	s.obs.RecordOpFinished(done.TraceID, done.AttemptID, *op)
	if done.ManualKind != "" {
		result := string(op.Outcome)
		if op.Outcome == OutcomeSuccess {
			result = "succeeded"
		}
		event := observability.ProductEvent{Name: "manual_send_completed", Result: result, ContentKind: observability.DiagnosticContentKind(done.ManualKind)}
		for _, t := range op.Targets {
			if t.Error != nil {
				event.Code = t.Error.Code
				break
			}
		}
		s.obs.ProductEvent(context.Background(), event)
	}
}

// LinkHistory writes the initial summary under History's single Writer lock.
func (s *Service) LinkHistory(id ids.History, opID ids.Operation, results []BackendSubmissionResult) {
	if opID == "" {
		if slices.ContainsFunc(results, func(r BackendSubmissionResult) bool { return r.Disposition == BackendFailed }) {
			RecordSync(s.hist, id, results, nil, s.historyChanged)
		}
		return
	}
	s.rt.Lock()
	o := s.LookupSendLocked(opID)
	if o == nil || o.Send == nil {
		s.rt.Unlock()
		return
	}
	nowMs := history.Now().UnixMilli()
	updates := SyncTargetUpdates(o.Send.Targets(), nowMs)
	s.rt.Unlock()
	WriteSyncSummary(s.hist, id, results, updates, nowMs, s.historyChanged)
}

// ---- dispatch ----

// Dispatch owns one outbound send operation's target registration, publication
// gate, target updates, and body-hold lifetime across all selected backends.
type Dispatch struct {
	svc              *Service
	req              DispatchRequest
	content          *content.Object
	traceID          string
	attemptID        string
	Settings         policy.Settings
	op               *SendOp
	pendingAudit     []Target
	publishedTargets []Target
	staged           bool
	published        chan struct{}
	failure          *fault.Error
	workers          sync.WaitGroup
	held             bool
}

// NewDispatch constructs a Dispatch attached to an existing or pending send op.
func NewDispatch(s *Service, req DispatchRequest, c *content.Object, traceID, attemptID string, op *SendOp) *Dispatch {
	return &Dispatch{svc: s, req: req, content: c, traceID: traceID, attemptID: attemptID, op: op}
}

func (d *Dispatch) holdContent() {
	if !d.held && d.content != nil {
		d.svc.cs.Hold(d.content)
		d.held = true
	}
}

func (d *Dispatch) waitPublished() *fault.Error {
	if !d.staged {
		return nil
	}
	<-d.published
	return cloneFault(d.failure)
}

func (d *Dispatch) registerLocked(keys []Target) ([]Target, *fault.Error) {
	if len(keys) == 0 {
		return nil, fault.New(fault.InvalidArgument, "a backend must register at least one target")
	}
	if d.op == nil {
		o, err := d.svc.ReserveSendLocked(d.req.RequestID, d.staged)
		if err != nil {
			return nil, err
		}
		if d.req.Origin == operations.OriginExplicit && !d.req.IsAction && !d.req.Restored {
			o.Send.ManualKind = string(observability.DiagnosticKind(d.content))
		}
		o.Send.TraceID, o.Send.AttemptID = d.traceID, d.attemptID
		o.Op.HistoryID = d.req.HistoryID
		d.op = o
	}
	var added []Target
	for _, k := range keys {
		if d.op.Send.Register(k) {
			added = append(added, k)
		}
	}
	if len(added) == 0 {
		return nil, fault.New(fault.Conflict, "targets already registered")
	}
	if d.op.Unpublished && d.traceID != "" {
		d.pendingAudit = append(d.pendingAudit, added...)
	}
	d.svc.SendChangedLocked(d.op)
	return added, nil
}

func auditTarget(k Target) audit.TargetRecord {
	return observability.AuditTarget(k.Backend, k.Kind, k.ID, k.ProviderOwnedID)
}

func (d *Dispatch) recordRegistration(keys []Target) {
	if len(keys) == 0 || d.op == nil {
		return
	}
	recs := make([]audit.TargetRecord, len(keys))
	for i, k := range keys {
		recs[i] = auditTarget(k)
	}
	d.svc.obs.RecordOpRegistered(d.traceID, d.attemptID, d.req.AuditTrigger, d.op.Op.ID, recs)
}

// IsKnownTransportPath reports whether path is one of the canonical P2P link paths.
func IsKnownTransportPath(path string) bool {
	return path == "direct" || path == "derp" || path == "peer_relay"
}

func (s *Service) auditTransportPath(k Target, effectiveRoute, cached string) string {
	if effectiveRoute != string(RouteP2P) || k.Kind != TargetDevice {
		return ""
	}
	if cached != "" {
		return cached
	}
	return s.PeerTransportPath(k.Backend, k.ID)
}

// Report serializes all backend facts with registration, publication and eviction.
func (d *Dispatch) Report(k Target, u Update) {
	s := d.svc
	s.rt.Lock()
	o := d.op
	if o == nil || o.Send == nil || o.Unpublished {
		s.rt.Unlock()
		return
	}
	task, now := o.Send, time.Now()
	change := task.Apply(k, u, now, s.EnvironmentLocked())
	if change.Status.State == "" {
		s.rt.Unlock()
		return
	}
	var done *Task
	if u.State != "" {
		done = s.PublishSendLocked(o, change.Result)
	} else {
		o.Op.UpdatedAtMs = now.UnixMilli()
		if change.Notify {
			s.SendChangedLocked(o)
		}
	}
	s.rt.Unlock()

	rec := auditTarget(k)
	switch {
	case u.Route != "":
		resolved := s.obs.RecordTargetRoute(task.TraceID, task.AttemptID, rec, u.Route, func(effective string) string {
			return s.auditTransportPath(k, effective, change.Path)
		})
		if change.Path == "" && IsKnownTransportPath(resolved) {
			s.rt.Lock()
			task.ResolvePath(k, u.Route, resolved)
			s.rt.Unlock()
		}
	case change.ReceiptChanged:
		s.obs.RecordTargetProgress(task.TraceID, task.AttemptID, rec, change.Status.TransportRoute, u.Receipt)
	case change.Status.State.Final():
		s.obs.RecordTargetFinal(task.TraceID, task.AttemptID, o.Op.ID, rec, change.Status, func(effective string) string {
			return s.auditTransportPath(k, effective, change.Path)
		})
	}
	s.FinishSend(o, done)
}

// PublishLocked makes a staged dispatch visible under rt.Lock once submission commits.
func (d *Dispatch) PublishLocked(historyID ids.History) {
	if d == nil || d.op == nil {
		return
	}
	d.op.Op.HistoryID = historyID
	d.publishedTargets = d.pendingAudit
	d.pendingAudit = nil
	d.op.Unpublished = false
	d.svc.SendChangedLocked(d.op)
}

// AbandonLocked drops an unpublished operation under rt.Lock when submission fails or policy changed.
func (d *Dispatch) AbandonLocked() {
	if d == nil || d.op == nil {
		return
	}
	d.svc.ops.Drop(d.op.Op.ID)
}

// Release unblocks staged backends and seals or drops the dispatch body hold.
func (d *Dispatch) Release(failure *fault.Error) {
	if d == nil {
		return
	}
	if d.staged {
		if failure == nil && len(d.publishedTargets) > 0 {
			d.recordRegistration(d.publishedTargets)
		}
		d.failure = failure
		close(d.published)
		d.workers.Wait()
	}
	d.seal(failure)
}

func (d *Dispatch) seal(failure *fault.Error) {
	if d.op == nil || failure != nil {
		if d.held {
			d.svc.cs.Drop(d.content)
			d.held = false
		}
		d.content = nil
		return
	}
	s := d.svc
	s.rt.Lock()
	if d.op.Send == nil {
		s.rt.Unlock()
		return
	}
	if d.held {
		d.op.Send.Content, d.content, d.held = d.content, nil, false
	}
	done := s.PublishSendLocked(d.op, d.op.Send.Seal())
	s.rt.Unlock()
	s.FinishSend(d.op, done)
}

func cloneFault(err *fault.Error) *fault.Error {
	if err == nil {
		return nil
	}
	cp := *err
	return &cp
}

type offerSink struct {
	d          *Dispatch
	ready      chan *fault.Error
	registered []Target
	returned   bool
}

func (o *offerSink) Report(k Target, u Update) { o.d.Report(k, u) }

func (o *offerSink) Register(keys []Target) *fault.Error {
	d := o.d
	d.svc.rt.Lock()
	if o.returned {
		d.svc.rt.Unlock()
		return fault.New(fault.InvalidState, "backend registration has ended")
	}
	before := len(o.registered)
	added, err := d.registerLocked(keys)
	if err != nil {
		d.svc.rt.Unlock()
		return err
	}
	o.registered = append(o.registered, added...)
	unpublished := d.op.Unpublished
	if before == 0 && o.ready != nil {
		o.ready <- nil
	}
	d.svc.rt.Unlock()
	if !unpublished {
		d.recordRegistration(added)
	}
	return d.waitPublished()
}

func (o *offerSink) run(submit func(DispatchReporter) (bool, *fault.Error)) (bool, *fault.Error) {
	queued, err := submit(o)
	o.d.svc.rt.Lock()
	o.returned = true
	keys := o.registered
	o.registered = nil
	o.d.svc.rt.Unlock()
	if len(keys) == 0 {
		if queued && err == nil {
			err = fault.New(fault.Internal, "a backend queued work without registering its targets")
		}
		return false, err
	}
	if (!queued || err != nil) && o.d.waitPublished() == nil {
		if err == nil {
			err = fault.New(fault.Unavailable, "a backend did not start its registered work")
		}
		for _, key := range keys {
			o.d.Report(key, Update{State: TargetFailed, Cause: err})
		}
	}
	return true, nil
}

func (d *Dispatch) offer(submit func(DispatchReporter) (bool, *fault.Error)) (bool, *fault.Error) {
	sink := &offerSink{d: d}
	if !d.staged {
		return sink.run(submit)
	}
	sink.ready = make(chan *fault.Error, 1)
	d.workers.Go(func() {
		if registered, err := sink.run(submit); !registered {
			if err == nil {
				close(sink.ready)
				return
			}
			sink.ready <- err
		}
	})
	err, ok := <-sink.ready
	return ok && err == nil, err
}

func (s *Service) SelectBackends(selected []ids.Plugin) []Backend {
	s.rt.Lock()
	var out []Backend
	for _, b := range s.syncBackends {
		if len(selected) == 0 || slices.Contains(selected, b.ID()) {
			out = append(out, b)
		}
	}
	s.rt.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

func WantsLAN(req DispatchRequest, settings policy.SyncSettings) bool {
	return req.Origin == operations.OriginExplicit && !req.Restored && !req.IsAction && len(req.DeviceIDs) > 0 && settings.LanDirect.Enabled
}

func isDir(c *content.Object) bool {
	m, _ := content.Manifest(c)
	return m != nil
}

func hasFiles(c *content.Object) bool {
	return policy.HasFiles(PolicyParts(c.Parts))
}

func initialBackendResults(backends []Backend, disposition BackendDisposition) []BackendSubmissionResult {
	results := make([]BackendSubmissionResult, len(backends))
	for i, backend := range backends {
		results[i] = BackendSubmissionResult{BackendID: backend.ID(), Disposition: disposition}
	}
	return results
}

// PreparedDispatch captures the outcome of offering a payload to sync backends.
// When Dispatch is non-nil (staged submission), the caller must publish or
// abandon it under rt.Lock and then call Dispatch.Release.
type PreparedDispatch struct {
	Dispatch    *Dispatch
	OperationID ids.Operation
	Disposition operations.SyncDisposition
	Results     []BackendSubmissionResult
	SyncError   *fault.Error
}

// PrepareDispatch offers the processed content to the selected backends.
func (s *Service) PrepareDispatch(ctx context.Context, req DispatchRequest, processed *DispatchPayload, traceID, attemptID string, staged bool) (PreparedDispatch, *fault.Error) {
	s.rt.Lock()
	if err := ctx.Err(); err != nil {
		s.rt.Unlock()
		return PreparedDispatch{}, fault.Context(err)
	}
	if err := s.rt.NeedRunningLocked(); err != nil {
		s.rt.Unlock()
		return PreparedDispatch{}, err
	}
	settings := s.pol.Settings
	syncSettings := settings.Sync
	var workContext context.Context
	if staged {
		settings = settings.Clone()
		workContext = ctx
	}
	s.rt.Unlock()

	if req.LocalOnly {
		return PreparedDispatch{Disposition: operations.SyncNotRequested}, nil
	}
	backends := s.SelectBackends(req.BackendIDs)
	d := NewDispatch(s, req, processed.Content, traceID, attemptID, nil)
	d.Settings = settings
	if staged {
		d.staged = true
		d.published = make(chan struct{})
	}

	useLAN := WantsLAN(req, syncSettings) && (processed.DirectoryPreparationErr != nil || len(processed.Content.Parts) > wire.MaxParts || CrossNetworkFilesTooLarge(processed.Content.Parts, syncSettings.CrossNetworkFileMaxBytes))
	switch {
	case !syncSettings.Enabled:
		return PreparedDispatch{Disposition: operations.SyncDisabled, Results: initialBackendResults(backends, BackendDisabled)}, nil
	case (req.Origin == operations.OriginClipboard || req.Origin == operations.OriginAutomatic) && !syncSettings.Automatic:
		return PreparedDispatch{Disposition: operations.SyncNotRequested, Results: initialBackendResults(backends, BackendNotRequested)}, nil
	case !processed.Sync:
		return PreparedDispatch{Disposition: operations.SyncNotRequested, Results: initialBackendResults(backends, BackendNotRequested)}, nil
	case useLAN:
		return s.dispatchLAN(ctx, d, backends, BackendView{WorkContext: workContext}), nil
	case content.DirectoryReference(processed.Content) && !processed.CrossNetworkFileBlocked && processed.DirectoryPreparationErr == nil:
		return PreparedDispatch{Disposition: operations.SyncNotRequested, Results: initialBackendResults(backends, BackendNotRequested)}, nil
	case req.Origin != operations.OriginExplicit && (processed.CrossNetworkFileBlocked || CrossNetworkFilesTooLarge(processed.Content.Parts, syncSettings.CrossNetworkFileMaxBytes)):
		processed.CrossNetworkFileBlocked = true
		return PreparedDispatch{Disposition: operations.SyncPolicyFilter, Results: initialBackendResults(backends, BackendAutoFileTooLarge)}, nil
	case processed.DirectoryPreparationErr != nil:
		results := initialBackendResults(backends, BackendFailed)
		for i := range results {
			results[i].Error = cloneFault(processed.DirectoryPreparationErr)
		}
		return PreparedDispatch{Disposition: operations.SyncFailed, Results: results, SyncError: cloneFault(processed.DirectoryPreparationErr)}, nil
	case len(processed.Content.Parts) > wire.MaxParts:
		return PreparedDispatch{Disposition: operations.SyncPolicyFilter, Results: initialBackendResults(backends, BackendPolicyFiltered)}, nil
	case len(backends) == 0:
		return PreparedDispatch{Disposition: operations.SyncNoBackend}, nil
	}

	return s.offerProcessed(ctx, workContext, d, processed, backends, settings), nil
}

func (s *Service) policyOf(id ids.Plugin) policy.BackendSyncPolicy {
	s.rt.Lock()
	defer s.rt.Unlock()
	return s.pol.BackendPolicyLocked(id)
}

func (s *Service) offerProcessed(ctx, workContext context.Context, d *Dispatch, processed *DispatchPayload, backends []Backend, settings policy.Settings) PreparedDispatch {
	sendSeq := processed.SendSequence
	for _, b := range backends {
		if sendSeq != 0 || b.Kind() != TransportPeerSessions {
			continue
		}
		var err error
		sendSeq, err = s.st.NextSendSequence(ctx)
		if err != nil {
			failure := history.StoreError(err)
			results := initialBackendResults(backends, BackendFailed)
			for i := range results {
				results[i].Error = failure
			}
			return PreparedDispatch{Disposition: operations.SyncFailed, Results: results, SyncError: failure}
		}
		break
	}

	d.holdContent()
	view := BackendView{
		WorkContext:      workContext,
		TraceCtx:         s.obs.InheritTrace(context.Background(), ctx),
		ID:               wire.NewID(),
		TsMs:             time.Now().UnixMilli(),
		SendSeq:          sendSeq,
		ReconnectCatchup: processed.ReconnectCatchup,
		Devices:          d.req.DeviceIDs,
		ExcludeDevice:    d.req.ExcludeOriginDevice,
		Manual:           d.req.Origin == operations.OriginExplicit,
	}
	results := make([]BackendSubmissionResult, 0, len(backends))
	for _, b := range backends {
		view.BackendPolicy = settings.BackendPolicy(b.ID())
		if !d.staged {
			view.BackendPolicy = s.policyOf(b.ID())
		}
		results = append(results, s.offerBackend(ctx, d, b, view, settings))
	}
	return s.finishPrepared(d, results)
}

func (s *Service) finishPrepared(d *Dispatch, results []BackendSubmissionResult) PreparedDispatch {
	out := s.aggregate(d, results)
	if !d.staged || d.op == nil {
		d.Release(nil)
		return out
	}
	out.Dispatch = d
	return out
}

func (s *Service) offerBackend(ctx context.Context, d *Dispatch, backend Backend, view BackendView, settings policy.Settings) BackendSubmissionResult {
	result := BackendSubmissionResult{BackendID: backend.ID()}
	set, skipped, err := s.prepareBackendSet(ctx, d.content, backend, view)
	switch {
	case err != nil:
		result.Disposition, result.Error = BackendFailed, err
	case skipped != "":
		result.Disposition = skipped
	case len(set.Parts) == 0:
		result.Disposition = BackendPolicyFiltered
	case !view.Manual && policy.Rules(view.BackendPolicy).AutoFilesTooLarge(PolicyParts(set.Parts), isDir(set.Content)):
		result.Disposition = BackendAutoFileTooLarge
	case backend.Kind() == TransportPeerSessions && policy.CrossNetworkFilesTooLarge(PolicyParts(set.Parts), settings.Sync.CrossNetworkFileMaxBytes):
		result.Disposition, result.Error = BackendFailed, policy.CrossNetworkFileLimitError()
	default:
		if err := policy.CheckLimits(PolicyParts(set.Parts), set.Total, PolicyLimits(settings.Limits, settings.Sync.CrossNetworkFileMaxBytes)); err != nil {
			result.Disposition, result.Error = BackendFailed, err
			return result
		}
		var filtered bool
		view.Set, view.Filtered = set, &filtered
		queued, err := d.offer(func(h DispatchReporter) (bool, *fault.Error) {
			return backend.Submit(ctx, view, h)
		})
		switch {
		case queued:
			result.Disposition = BackendQueued
		case err != nil && err.Code == fault.SyncDisabled:
			result.Disposition = BackendDisabled
		case err != nil:
			result.Disposition, result.Error = BackendFailed, err
		case filtered:
			result.Disposition = BackendPolicyFiltered
		default:
			result.Disposition = BackendNoTargets
		}
	}
	return result
}

func (s *Service) prepareBackendSet(ctx context.Context, c *content.Object, backend Backend, view BackendView) (SendSet, BackendDisposition, *fault.Error) {
	files, bp := hasFiles(c), view.BackendPolicy
	if b, ok := backend.(*PluginBackend); files && ok && b.Spec().ExternalChannels {
		if !b.ImageFilesAsImages() || !bp.Images || len(view.Devices) != 0 {
			return SendSet{}, BackendPolicyFiltered, nil
		}
		if len(b.EnabledChannels()) == 0 {
			return SendSet{}, BackendNoTargets, nil
		}
		set, err := ImageFileSendSet(ctx, c)
		return set, "", err
	}
	if files && !bp.Files {
		return SendSet{}, BackendPolicyFiltered, nil
	}
	return BuildBackendSendSet(c, bp, backend.ID() == BackendTailcat), "", nil
}

func (s *Service) aggregate(d *Dispatch, results []BackendSubmissionResult) PreparedDispatch {
	if d != nil && d.op != nil {
		s.rt.Lock()
		if d.op.Send != nil && !d.req.ReconnectCatchup {
			d.op.Send.Results = results
		}
		s.rt.Unlock()
		return PreparedDispatch{OperationID: d.op.Op.ID, Disposition: operations.SyncQueued, Results: results}
	}
	disposition := operations.SyncPolicyFilter
	for _, r := range results {
		switch r.Disposition {
		case BackendFailed:
			return PreparedDispatch{Disposition: operations.SyncFailed, Results: results, SyncError: cloneFault(r.Error)}
		case BackendDisabled:
			disposition = operations.SyncDisabled
		case BackendNoTargets:
			if disposition != operations.SyncDisabled {
				disposition = operations.SyncNoTargets
			}
		}
	}
	return PreparedDispatch{Disposition: disposition, Results: results}
}
