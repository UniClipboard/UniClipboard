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

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/transport"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const MaxOnlineRelaySends = 4

// Backend is one outbound sync transport (peer sessions, object store, or external channel).
type Backend interface {
	ID() api.PluginID
	Kind() api.TransportKind
	Submit(ctx context.Context, v BackendView, h DispatchReporter) (queued bool, err *fault.Error)
}

// Only host adapters implement these private capabilities. A plugin cannot
// grant itself original-image access by advertising a format.
type imageChannels interface {
	externalChannels() bool
	ImageFilesAsImages() bool
	Preparing() bool
	EnabledChannels() []string
}

// DispatchRequest carries the immutable submission intent needed by Delivery.
type DispatchRequest struct {
	SystemShare         bool
	RequestID           api.RequestID
	HistoryID           api.HistoryID
	Origin              api.Origin
	UserInitiated       bool
	Restored            bool
	ReconnectCatchup    bool
	LocalOnly           bool
	IsAction            bool
	BackendIDs          []api.PluginID
	DeviceIDs           []api.DeviceID
	ExcludeOriginDevice api.DeviceID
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
	rt                *lifecycle.Lifetime
	ev                *events.Stream
	ops               *operations.Index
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
	invite            func(wire.InviteLink)
	localDeviceInfo   api.DeviceInfo
	localCompat       func() uint32
	inbound           PeerInbound
	Relay             *relay.Manager
	plugins           *plugins.Registry[Backend]

	Nearby       lan.Sessions
	lanBackend   *LANCoordinator // Initialized under the runtime lock before file admission or session publication.
	syncBackends []Backend       // guarded by rt.Lock
	*PeerSet
	introduce           func(*PeerBackend, rpc.Introduce) error
	pairUsedBy          func(api.PluginID, [32]byte, []byte) bool
	peerStateDirty      bool                           // guarded by rt.Lock
	peerStateRefreshing bool                           // guarded by rt.Lock
	onlineRelaySends    int                            // guarded by rt.Lock
	lanSweepTimer       *time.Timer                    // guarded by rt.Lock
	syncOwners          map[historyTarget]summaryOwner // guarded by rt.Lock
}

// ServiceConfig supplies the dependencies for delivery.Service.
type ServiceConfig struct {
	Peers             *PeerSet
	Introduce         func(*PeerBackend, rpc.Introduce) error
	PairUsedBy        func(api.PluginID, [32]byte, []byte) bool
	Runtime           *lifecycle.Lifetime
	Events            *events.Stream
	Ops               *operations.Index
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
	Invite            func(wire.InviteLink)
	LocalDeviceInfo   api.DeviceInfo
	LocalCompat       func() uint32
	Inbound           PeerInbound
	Relay             *relay.Manager
	Plugins           *plugins.Registry[Backend]
}

func NewService(cfg ServiceConfig) *Service {
	return &Service{
		PeerSet:           cfg.Peers,
		introduce:         cfg.Introduce,
		pairUsedBy:        cfg.PairUsedBy,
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
		invite:            cfg.Invite,
		localDeviceInfo:   cfg.LocalDeviceInfo,
		localCompat:       cfg.LocalCompat,
		inbound:           cfg.Inbound,
		Relay:             cfg.Relay,
		plugins:           cfg.Plugins,
	}
}

func (s *Service) recvDir() string     { return filepath.Join(s.inboxDir, "recv") }
func (s *Service) lanStateDir() string { return filepath.Join(s.dataDir, "lan-resume") }

func (s *Service) historyChanged(id string) {
	s.rt.Lock()
	s.ev.Publish([]api.ObjectRef{{Type: "history", ID: id}}, api.EventHistory)
	s.rt.Unlock()
}

func (s *Service) deviceChanged(id string) {
	s.rt.Lock()
	s.ev.Publish([]api.ObjectRef{{Type: "device", ID: id}}, api.EventDevices)
	s.rt.Unlock()
}

// SetBackendsLocked replaces the active sync backends list. Caller holds rt.Lock.
func (s *Service) SetBackendsLocked(backends []Backend) {
	// Peer dispatch also has readers outside the runtime lock. Derive both
	// views from the same membership, including after a group is detached.
	var peers []*PeerBackend
	for _, b := range backends {
		if peer, ok := b.(*PeerBackend); ok {
			peers = append(peers, peer)
		}
	}
	s.peerProcsMu.Lock()
	s.peerProcs = peers
	s.syncBackends = backends
	s.peerProcsMu.Unlock()
}

// BackendsLocked returns the active sync backends slice. Caller holds rt.Lock.
func (s *Service) BackendsLocked() []Backend {
	return s.syncBackends
}

// ChannelBackend returns the active external-channel PluginBackend for id, if any.
func (s *Service) ChannelBackend(id api.PluginID) *PluginBackend {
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
	var eligible []imageChannels
	for _, b := range s.syncBackends {
		if p, ok := b.(imageChannels); ok && p.externalChannels() && p.ImageFilesAsImages() &&
			!p.Preparing() && s.pol.BackendPolicyLocked(b.ID()).Images {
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
func (s *Service) ReserveSendLocked(req api.RequestID, prepared bool) (*SendOp, *fault.Error) {
	now := time.Now()
	ms := now.UnixMilli()
	if !prepared {
		key := operations.Key{Kind: string(api.OperationSend), Digest: sha256.Sum256([]byte(req))}
		entry, id, err := s.ops.Match(req, key, now)
		if err != nil {
			return nil, err
		}
		if entry != nil || id != "" {
			return nil, fault.New(api.CodeConflict, "the send operation already exists")
		}
		o := &SendOp{
			Send: &Task{},
			Op: operations.Operation{
				ID: s.ops.NextID(), RequestID: req, Kind: api.OperationSend,
				CreatedAtMs: ms, UpdatedAtMs: ms, Phase: api.PhaseQueued,
			},
		}
		if !s.ops.Reserve(o.Op.ID, o) {
			return nil, fault.Retryable(fault.New(api.CodeResourceExhausted, "too many operations in progress"))
		}
		s.ops.BindOperation(req, key, o.Op.ID)
		s.SendChangedLocked(o)
		return o, nil
	}
	o := &SendOp{
		Send:        &Task{},
		Unpublished: true,
		Op: operations.Operation{
			ID: s.ops.NextID(), RequestID: req, Kind: api.OperationSend,
			CreatedAtMs: ms, UpdatedAtMs: ms, Phase: api.PhaseQueued,
		},
	}
	if !s.ops.Reserve(o.Op.ID, o) {
		return nil, fault.Retryable(fault.New(api.CodeResourceExhausted, "too many operations in progress"))
	}
	o.Send.Cancel = s.ops.Result(req).Cancel
	return o, nil
}

func (s *Service) SendChangedLocked(o *SendOp) {
	if !o.Unpublished {
		s.ev.Publish([]api.ObjectRef{{Type: "operation", ID: string(o.Op.ID)}}, api.EventOperations)
	}
}

func (s *Service) LookupSendLocked(id api.OperationID) *SendOp {
	o, _ := s.ops.Lookup(id).(*SendOp)
	return o
}

func (s *Service) EnvironmentLocked() Environment {
	return Environment{SyncEnabled: s.pol.Settings.Sync.Enabled, Suspended: s.rt.Mode() == api.RuntimeSuspended}
}

// PublishSendLocked commits a transition and transfers ownership on completion.
func (s *Service) PublishSendLocked(o *SendOp, result Result) *Task {
	phase, outcome := PhaseAndOutcome(result)
	o.Op.Phase, o.Op.Outcome = api.Phase(phase), outcome
	o.Op.UpdatedAtMs = time.Now().UnixMilli()
	if o.Op.Phase == api.PhaseCompleted {
		o.Op.Targets = o.Send.Targets()
	}
	s.SendChangedLocked(o)
	if o.Op.Phase != api.PhaseCompleted {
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
		s.RecordSync(op.HistoryID, op.ID, done.Results, op.Targets)
		s.releaseSummary(op.HistoryID, summaryOwner{operation: op.ID}, done, done.Results)
	}
	s.obs.RecordOpFinished(done.TraceID, done.AttemptID, *op)
	if done.ManualKind != "" {
		result := string(op.Outcome)
		if op.Outcome == api.OutcomeSuccess {
			result = "succeeded"
		}
		event := api.ProductEvent{Name: "manual_send_completed", Result: result, ContentKind: api.DiagnosticContentKind(done.ManualKind)}
		for _, t := range op.Targets {
			if t.Error != nil {
				event.Code = t.Error.Code
				break
			}
		}
		s.obs.ProductEvent(context.Background(), event)
	}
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
	setup            map[string]lan.SetupResult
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
	return d.failure.Clone()
}

func (d *Dispatch) registerLocked(keys []Target) ([]Target, *fault.Error) {
	if len(keys) == 0 {
		return nil, fault.New(api.CodeInvalidArgument, "a backend must register at least one target")
	}
	if d.op == nil {
		o, err := d.svc.ReserveSendLocked(d.req.RequestID, d.staged)
		if err != nil {
			return nil, err
		}
		if d.req.Origin == api.OriginExplicit && !d.req.IsAction && !d.req.Restored {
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
			if !d.op.Unpublished {
				d.claimTargetLocked(k.identity())
			}
		}
	}
	if len(added) == 0 {
		return nil, fault.New(api.CodeConflict, "targets already registered")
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
	if d.traceID == "" || len(keys) == 0 || d.op == nil {
		return
	}
	recs := make([]audit.TargetRecord, len(keys))
	for i, k := range keys {
		recs[i] = auditTarget(k)
	}
	d.svc.obs.RecordOpRegistered(d.traceID, d.attemptID, d.req.AuditTrigger, d.op.Op.ID, recs)
}

func (s *Service) auditTransportPath(k Target, effectiveRoute, cached string) string {
	if effectiveRoute != string(api.RouteP2P) || k.Kind != api.TargetDevice {
		return ""
	}
	if cached != "" {
		return cached
	}
	return transport.Links(s.Links).PeerTransportPath(k.Backend, k.ID)
}

// Report serializes all backend facts with registration, publication and eviction.
func (d *Dispatch) Report(k Target, u Update) {
	s := d.svc
	s.rt.Lock()
	// A final response can race detachment after the transport has consumed
	// its pending target. Check the originating instance at publication.
	if u.source != nil && !slices.Contains(s.syncBackends, u.source) {
		u = Update{State: api.TargetFailed, Cause: fault.New(api.CodeUnavailable, "the sync backend is inactive")}
	}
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

	if task.TraceID != "" {
		rec := auditTarget(k)
		switch {
		case u.Route != "":
			rec.ReasonCode = u.routeReason
			resolved := s.obs.RecordTargetRoute(task.TraceID, task.AttemptID, rec, u.Route, func(effective string) string {
				return s.auditTransportPath(k, effective, change.Path)
			})
			if change.Path == "" && transport.IsKnownTransportPath(resolved) {
				s.rt.Lock()
				task.ResolvePath(k, u.Route, resolved)
				s.rt.Unlock()
			}
		case change.ReceiptChanged:
			s.obs.RecordTargetProgress(task.TraceID, task.AttemptID, rec, change.Status.TransportRoute, u.Receipt)
		case operations.Final(change.Status.State):
			s.obs.RecordTargetFinal(task.TraceID, task.AttemptID, o.Op.ID, rec, change.Status, func(effective string) string {
				return s.auditTransportPath(k, effective, change.Path)
			})
		}
	}
	s.FinishSend(o, done)
}

// PublishLocked makes a staged dispatch visible under rt.Lock once submission commits.
func (d *Dispatch) PublishLocked(historyID api.HistoryID) {
	if d == nil || d.op == nil {
		return
	}
	d.req.HistoryID = historyID
	d.op.Op.HistoryID = historyID
	d.publishedTargets = d.pendingAudit
	d.pendingAudit = nil
	d.op.Unpublished = false
	d.claimBackendsLocked()
	for k := range d.op.Send.index {
		d.claimTargetLocked(k)
	}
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

type offerSink struct {
	d          *Dispatch
	source     Backend
	ready      chan *fault.Error
	registered []Target
	returned   bool
}

func (o *offerSink) Report(k Target, u Update) {
	if u.source == nil {
		u.source = o.source
	}
	o.d.Report(k, u)
}

func (o *offerSink) Register(keys []Target) *fault.Error {
	d := o.d
	d.svc.rt.Lock()
	if o.source != nil && !slices.Contains(d.svc.syncBackends, o.source) {
		d.svc.rt.Unlock()
		return fault.New(api.CodeUnavailable, "the sync backend is inactive")
	}
	if o.returned {
		d.svc.rt.Unlock()
		return fault.New(api.CodeInvalidState, "backend registration has ended")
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
			err = fault.New(api.CodeInternal, "a backend queued work without registering its targets")
		}
		return false, err
	}
	if (!queued || err != nil) && o.d.waitPublished() == nil {
		if err == nil {
			err = fault.New(api.CodeUnavailable, "a backend did not start its registered work")
		}
		for _, key := range keys {
			o.d.Report(key, Update{State: api.TargetFailed, Cause: err})
		}
	}
	return true, nil
}

func (d *Dispatch) offer(backend Backend, submit func(DispatchReporter) (bool, *fault.Error)) (bool, *fault.Error) {
	sink := &offerSink{d: d}
	// LAN offers use a host-owned transport outside plugin membership.
	switch backend.(type) {
	case *PluginBackend, *PeerBackend:
		sink.source = backend
	}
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

func (s *Service) SelectBackends(selected []api.PluginID) []Backend {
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

func WantsLAN(req DispatchRequest, settings api.SyncSettings) bool {
	return req.Origin == api.OriginExplicit && !req.Restored && !req.IsAction && len(req.DeviceIDs) > 0 && policy.OutboundLanDirect(settings)
}

func isDir(c *content.Object) bool {
	m, _ := content.Manifest(c)
	return m != nil
}

func initialBackendResults(backends []Backend, disposition api.BackendDisposition) []operations.BackendSubmissionResult {
	results := make([]operations.BackendSubmissionResult, len(backends))
	for i, backend := range backends {
		results[i] = operations.BackendSubmissionResult{BackendID: backend.ID(), Disposition: disposition}
	}
	return results
}

// PreparedDispatch captures the outcome of offering a payload to sync backends.
// When Dispatch is non-nil (staged submission), the caller must publish or
// abandon it under rt.Lock and then call Dispatch.Release.
type PreparedDispatch struct {
	Dispatch    *Dispatch
	OperationID api.OperationID
	Disposition api.SyncDisposition
	Results     []operations.BackendSubmissionResult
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
		return PreparedDispatch{Disposition: api.SyncNotRequested}, nil
	}
	backends := s.SelectBackends(req.BackendIDs)
	var setup map[string]lan.SetupResult
	if !req.ReconnectCatchup && req.BackendIDs == nil && policy.OutboundLanDirect(syncSettings) {
		eligible := syncSettings.Enabled && processed.Sync && (syncSettings.Automatic || req.Origin == api.OriginExplicit)
		var until time.Time
		if eligible {
			setup, until = s.joinNearby(ctx, req)
		}
		links := s.Nearby.Snapshot()
		if !until.IsZero() && len(links) == 0 && len(setup) == 0 && !s.otherPathReady(backends, syncSettings) {
			links = s.Nearby.ResumeSnapshot(ctx, until)
			if err := ctx.Err(); err != nil {
				return PreparedDispatch{}, fault.Context(err)
			}
		}
		if offer := s.nearbySnapshot(links, backends, req, syncSettings); offer != nil {
			backends = append([]Backend{offer}, backends...)
		}
	}
	d := NewDispatch(s, req, processed.Content, traceID, attemptID, nil)
	d.Settings = settings
	d.setup = setup
	if staged {
		d.staged = true
		d.published = make(chan struct{})
	}

	switch {
	case !syncSettings.Enabled:
		return PreparedDispatch{Disposition: api.SyncDisabled, Results: initialBackendResults(backends, api.BackendDisabled)}, nil
	case (req.Origin == api.OriginClipboard || req.Origin == operations.OriginAutomatic) && !syncSettings.Automatic:
		return PreparedDispatch{Disposition: api.SyncNotRequested, Results: initialBackendResults(backends, api.BackendNotRequested)}, nil
	case !processed.Sync:
		return PreparedDispatch{Disposition: api.SyncNotRequested, Results: initialBackendResults(backends, api.BackendNotRequested)}, nil
	}
	wantsLAN := WantsLAN(req, syncSettings)
	// LAN Direct can send the original files when packaging for the network fails.
	needsDirect := processed.DirectoryPreparationErr != nil || len(processed.Content.Parts) > wire.MaxParts
	if wantsLAN && needsDirect {
		return s.dispatchLAN(ctx, d), nil
	}
	var source SendSet
	var oversize bool
	if wantsLAN || req.Origin != api.OriginExplicit {
		source = ContentParts(processed.Content)
		oversize = policy.CrossNetworkFilesTooLarge(source.facts, syncSettings.CrossNetworkFileMaxBytes)
	}
	switch {
	case wantsLAN && oversize:
		return s.dispatchLAN(ctx, d), nil
	case content.DirectoryReference(processed.Content) && !processed.CrossNetworkFileBlocked && processed.DirectoryPreparationErr == nil:
		return PreparedDispatch{Disposition: api.SyncNotRequested, Results: initialBackendResults(backends, api.BackendNotRequested)}, nil
	case req.Origin != api.OriginExplicit && (processed.CrossNetworkFileBlocked || oversize):
		processed.CrossNetworkFileBlocked = true
		return PreparedDispatch{Disposition: api.SyncPolicyFilter, Results: initialBackendResults(backends, api.BackendAutoFileTooLarge)}, nil
	case processed.DirectoryPreparationErr != nil:
		results := initialBackendResults(backends, api.BackendFailed)
		for i := range results {
			results[i].Error = processed.DirectoryPreparationErr.Clone()
		}
		return PreparedDispatch{Disposition: api.SyncFailed, Results: results, SyncError: processed.DirectoryPreparationErr.Clone()}, nil
	case len(processed.Content.Parts) > wire.MaxParts:
		return PreparedDispatch{Disposition: api.SyncPolicyFilter, Results: initialBackendResults(backends, api.BackendPolicyFiltered)}, nil
	case len(backends) == 0:
		return PreparedDispatch{Disposition: api.SyncNoBackend}, nil
	}

	if source.Content == nil {
		source = ContentParts(processed.Content)
	}
	return s.offerProcessed(ctx, workContext, d, processed, backends, settings, source), nil
}

func (s *Service) policyOf(id api.PluginID) api.BackendSyncPolicy {
	s.rt.Lock()
	defer s.rt.Unlock()
	return s.pol.BackendPolicyLocked(id)
}

// FailedDispatch reports a pre-offer failure without creating a send operation.
func FailedDispatch(backends []Backend, failure *fault.Error) PreparedDispatch {
	results := initialBackendResults(backends, api.BackendFailed)
	for i := range results {
		results[i].Error = failure
	}
	return PreparedDispatch{Disposition: api.SyncFailed, Results: results, SyncError: failure}
}

func (s *Service) offerProcessed(ctx, workContext context.Context, d *Dispatch, processed *DispatchPayload, backends []Backend, settings policy.Settings, source SendSet) PreparedDispatch {
	sendSeq := processed.SendSequence
	for _, b := range backends {
		if sendSeq != 0 || b.Kind() != api.TransportPeerSessions {
			continue
		}
		var err error
		sendSeq, err = s.st.NextSendSequence(ctx)
		if err != nil {
			return FailedDispatch(backends, history.StoreError(err))
		}
		break
	}

	d.holdContent()
	var claimed map[string]bool
	if len(backends) > 1 {
		claimed = make(map[string]bool)
	}
	view := BackendView{
		claimed:          claimed,
		setup:            d.setup,
		Set:              source,
		WorkContext:      workContext,
		TraceCtx:         s.obs.InheritTrace(context.Background(), ctx),
		ID:               wire.NewID(),
		TsMs:             time.Now().UnixMilli(),
		SendSeq:          sendSeq,
		ReconnectCatchup: processed.ReconnectCatchup,
		Devices:          d.req.DeviceIDs,
		ExcludeDevice:    d.req.ExcludeOriginDevice,
		SystemShare:      d.req.SystemShare,
		Manual:           d.req.Origin == api.OriginExplicit,
	}
	results := make([]operations.BackendSubmissionResult, 0, len(backends))
	for _, b := range backends {
		if d.staged {
			view.BackendPolicy = settings.BackendPolicy(b.ID())
		} else {
			view.BackendPolicy = s.policyOf(b.ID())
		}
		result := s.offerBackend(ctx, d, b, view, settings)
		results = append(results, result)
	}
	return s.finishPrepared(d, results)
}

func (s *Service) finishPrepared(d *Dispatch, results []operations.BackendSubmissionResult) PreparedDispatch {
	out := s.aggregate(d, results)
	if !d.staged || d.op == nil {
		d.Release(nil)
		return out
	}
	out.Dispatch = d
	return out
}

func (s *Service) offerBackend(ctx context.Context, d *Dispatch, backend Backend, view BackendView, settings policy.Settings) operations.BackendSubmissionResult {
	result := operations.BackendSubmissionResult{BackendID: backend.ID()}
	set, skipped, err := planBackend(ctx, backend, view, settings)
	if err != nil {
		result.Disposition, result.Error = api.BackendFailed, err
		return result
	}
	if skipped != "" {
		result.Disposition = skipped
		return result
	}
	var filtered bool
	view.Set, view.Filtered = set, &filtered
	queued, err := d.offer(backend, func(h DispatchReporter) (bool, *fault.Error) {
		return backend.Submit(ctx, view, h)
	})
	switch {
	case queued:
		result.Disposition = api.BackendQueued
	case err != nil && err.Code == api.CodeSyncDisabled:
		result.Disposition = api.BackendDisabled
	case err != nil:
		result.Disposition, result.Error = api.BackendFailed, err
	case filtered:
		result.Disposition = api.BackendPolicyFiltered
	default:
		result.Disposition = api.BackendNoTargets
	}
	return result
}

func planBackend(ctx context.Context, backend Backend, view BackendView, settings policy.Settings) (SendSet, api.BackendDisposition, *fault.Error) {
	set, skipped, err := prepareBackendSet(ctx, backend, view)
	if err != nil || skipped != "" {
		return SendSet{}, skipped, err
	}
	if len(set.Parts) == 0 {
		return SendSet{}, api.BackendPolicyFiltered, nil
	}
	if !view.Manual && policy.Rules(view.BackendPolicy).AutoFilesTooLarge(set.facts, isDir(set.Content)) {
		return SendSet{}, api.BackendAutoFileTooLarge, nil
	}
	if backend.Kind() == api.TransportPeerSessions && policy.CrossNetworkFilesTooLarge(set.facts, settings.Sync.CrossNetworkFileMaxBytes) {
		return SendSet{}, "", policy.CrossNetworkFileLimitError()
	}
	if err := policy.CheckLimits(set.facts, set.Total, PolicyLimits(settings.Limits, settings.Sync.CrossNetworkFileMaxBytes)); err != nil {
		return SendSet{}, "", err
	}
	return set, "", nil
}

func prepareBackendSet(ctx context.Context, backend Backend, view BackendView) (SendSet, api.BackendDisposition, *fault.Error) {
	files, bp := policy.HasFiles(view.Set.facts), view.BackendPolicy
	if b, ok := backend.(imageChannels); files && ok && b.externalChannels() {
		if !b.ImageFilesAsImages() || !bp.Images || len(view.Devices) != 0 {
			return SendSet{}, api.BackendPolicyFiltered, nil
		}
		if len(b.EnabledChannels()) == 0 {
			return SendSet{}, api.BackendNoTargets, nil
		}
		set, err := ImageFileSendSet(ctx, view.Set.Content)
		return set, "", err
	}
	if files && !bp.Files {
		return SendSet{}, api.BackendPolicyFiltered, nil
	}
	var allow func(string) bool
	if b, ok := backend.(interface{ allowsOriginalImage(string) bool }); ok {
		allow = b.allowsOriginalImage
	}
	return view.Set.selectFormats(bp, allow), "", nil
}

func (s *Service) aggregate(d *Dispatch, results []operations.BackendSubmissionResult) PreparedDispatch {
	if d != nil && d.op != nil {
		s.rt.Lock()
		if d.op.Send != nil && !d.req.ReconnectCatchup {
			d.op.Send.Results = results
			if !d.op.Unpublished {
				d.claimBackendsLocked()
			}
		}
		s.rt.Unlock()
		return PreparedDispatch{OperationID: d.op.Op.ID, Disposition: api.SyncQueued, Results: results}
	}
	disposition := api.SyncPolicyFilter
	for _, r := range results {
		switch r.Disposition {
		case api.BackendFailed:
			return PreparedDispatch{Disposition: api.SyncFailed, Results: results, SyncError: r.Error.Clone()}
		case api.BackendDisabled:
			disposition = api.SyncDisabled
		case api.BackendNoTargets:
			if disposition != api.SyncDisabled {
				disposition = api.SyncNoTargets
			}
		}
	}
	return PreparedDispatch{Disposition: disposition, Results: results}
}
