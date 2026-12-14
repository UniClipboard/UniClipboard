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

type Dispatch struct {
	Service            *Service
	Req                DispatchRequest
	Content            *content.Object
	TraceID, AttemptID string
	Op                 *SendOp
	PendingAudit       []Target
}

type DispatchHost struct {
	*Dispatch
	preparation *SubmissionDispatch
	ready       chan backendReadiness
	registered  []Target
	returned    bool
}

func NewDispatchHost(s *Service, req DispatchRequest, c *content.Object, traceID, attemptID string, op *SendOp) *DispatchHost {
	return &DispatchHost{
		Dispatch: &Dispatch{Service: s, Req: req, Content: c, TraceID: traceID, AttemptID: attemptID, Op: op},
	}
}

func (h *DispatchHost) registerLocked(keys []Target) *fault.Error {
	if h.returned {
		return fault.New(fault.InvalidState, "backend registration has ended")
	}
	if len(keys) == 0 {
		return fault.New(fault.InvalidArgument, "a backend must register at least one target")
	}
	if h.Op == nil {
		o, err := h.Service.ReserveSendLocked(h.Req.RequestID, h.preparation != nil)
		if err != nil {
			return err
		}
		if h.Req.Origin == operations.OriginExplicit && !h.Req.IsAction && !h.Req.Restored {
			o.Send.ManualKind = string(observability.DiagnosticKind(h.Content))
		}
		o.Send.TraceID, o.Send.AttemptID = h.TraceID, h.AttemptID
		o.Op.HistoryID = h.Req.HistoryID
		h.Op = o
	}
	for _, k := range keys {
		if !h.Op.Send.Register(k) {
			continue
		}
		h.registered = append(h.registered, k)
	}
	return nil
}

func (h *DispatchHost) Register(keys []Target) *fault.Error {
	s := h.Service
	s.rt.Lock()
	before := len(h.registered)
	if err := h.registerLocked(keys); err != nil {
		s.rt.Unlock()
		return err
	}
	added := h.registered[before:]
	if len(added) == 0 {
		s.rt.Unlock()
		return fault.New(fault.Conflict, "targets already registered")
	}
	unpublished := h.Op.Unpublished
	if unpublished && h.TraceID != "" {
		h.PendingAudit = append(h.PendingAudit, added...)
	}
	s.SendChangedLocked(h.Op)
	if before == 0 && h.ready != nil {
		h.ready <- backendReadiness{queued: true}
	}
	s.rt.Unlock()
	if !unpublished {
		h.RecordRegistration(added)
	}
	return h.preparation.Wait()
}

func auditTarget(k Target) audit.TargetRecord {
	return observability.AuditTarget(k.Backend, k.Kind, k.ID, k.ProviderOwnedID)
}

func (h *DispatchHost) RecordRegistration(keys []Target) {
	recs := make([]audit.TargetRecord, len(keys))
	for i, k := range keys {
		recs[i] = auditTarget(k)
	}
	h.Service.obs.RecordOpRegistered(h.TraceID, h.AttemptID, h.Req.AuditTrigger, h.Op.Op.ID, recs)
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
func (h *DispatchHost) Report(k Target, u Update) {
	s := h.Service
	s.rt.Lock()
	o := h.Op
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

func (h *DispatchHost) Finish() {
	s := h.Service
	s.rt.Lock()
	if h.Op == nil || h.Op.Send == nil {
		s.rt.Unlock()
		return
	}
	h.Op.Send.Content, h.Content = h.Content, nil
	done := s.PublishSendLocked(h.Op, h.Op.Send.Seal())
	s.rt.Unlock()
	s.FinishSend(h.Op, done)
}

func (h *DispatchHost) EndDispatch(failure *fault.Error) {
	if h.Op == nil || failure != nil {
		h.Service.cs.Drop(h.Content)
		h.Content = nil
		return
	}
	h.Finish()
}

// SubmissionDispatch parks the first registration of each backend until publication.
type SubmissionDispatch struct {
	Published chan struct{}
	Failure   *fault.Error
	workers   sync.WaitGroup
	Host      *DispatchHost
	Settings  policy.Settings
	Targets   []Target
}

func cloneFault(err *fault.Error) *fault.Error {
	if err == nil {
		return nil
	}
	cp := *err
	return &cp
}

func (d *SubmissionDispatch) Wait() *fault.Error {
	if d == nil {
		return nil
	}
	<-d.Published
	return cloneFault(d.Failure)
}

type backendReadiness struct {
	queued bool
	err    *fault.Error
}

func (d *SubmissionDispatch) Offer(h *DispatchHost, submit func(*DispatchHost) (bool, *fault.Error)) (bool, *fault.Error) {
	offer := &DispatchHost{Dispatch: h.Dispatch, preparation: d}
	if d == nil {
		return offer.submit(submit)
	}
	d.Host = h
	offer.ready = make(chan backendReadiness, 1)
	d.workers.Go(func() {
		if registered, err := offer.submit(submit); !registered {
			offer.ready <- backendReadiness{err: err}
		}
	})
	result := <-offer.ready
	return result.queued, result.err
}

func (h *DispatchHost) submit(submit func(*DispatchHost) (bool, *fault.Error)) (bool, *fault.Error) {
	queued, err := submit(h)
	h.Service.rt.Lock()
	h.returned = true
	keys := h.registered
	h.registered = nil
	h.Service.rt.Unlock()
	if len(keys) == 0 {
		if queued && err == nil {
			err = fault.New(fault.Internal, "a backend queued work without registering its targets")
		}
		return false, err
	}
	if (!queued || err != nil) && h.preparation.Wait() == nil {
		if err == nil {
			err = fault.New(fault.Unavailable, "a backend did not start its registered work")
		}
		for _, key := range keys {
			h.Report(key, Update{State: TargetFailed, Cause: err})
		}
	}
	return true, nil
}

func (d *SubmissionDispatch) Finish(failure *fault.Error) {
	if failure == nil && len(d.Targets) > 0 {
		d.Host.RecordRegistration(d.Targets)
	}
	d.Failure = failure
	close(d.Published)
	d.workers.Wait()
	if d.Host != nil {
		d.Host.EndDispatch(failure)
	}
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

// PrepareDispatch offers the processed content to the selected backends.
func (s *Service) PrepareDispatch(ctx context.Context, req DispatchRequest, processed *DispatchPayload, traceID, attemptID string, preparation *SubmissionDispatch) (id ids.Operation, disp operations.SyncDisposition, results []BackendSubmissionResult, syncErr, commitFail *fault.Error) {
	s.rt.Lock()
	if err := ctx.Err(); err != nil {
		s.rt.Unlock()
		return "", "", nil, nil, fault.Context(err)
	}
	if err := s.rt.NeedRunningLocked(); err != nil {
		s.rt.Unlock()
		return "", "", nil, nil, err
	}
	settings := s.pol.Settings
	syncSettings := settings.Sync
	var workContext context.Context
	if preparation != nil {
		settings = settings.Clone()
		preparation.Settings = settings
		workContext = ctx
	}
	s.rt.Unlock()

	if req.LocalOnly {
		return "", operations.SyncNotRequested, nil, nil, nil
	}
	backends := s.SelectBackends(req.BackendIDs)
	host := NewDispatchHost(s, req, processed.Content, traceID, attemptID, nil)

	switch {
	case !syncSettings.Enabled:
		return "", operations.SyncDisabled, initialBackendResults(backends, BackendDisabled), nil, nil
	case (req.Origin == operations.OriginClipboard || req.Origin == operations.OriginAutomatic) && !syncSettings.Automatic:
		return "", operations.SyncNotRequested, initialBackendResults(backends, BackendNotRequested), nil, nil
	case !processed.Sync:
		return "", operations.SyncNotRequested, initialBackendResults(backends, BackendNotRequested), nil, nil
	case WantsLAN(req, syncSettings) && (processed.DirectoryPreparationErr != nil || len(processed.Content.Parts) > wire.MaxParts || CrossNetworkFilesTooLarge(processed.Content.Parts, syncSettings.CrossNetworkFileMaxBytes)):
		return s.dispatchLAN(ctx, host, backends, BackendView{WorkContext: workContext}, preparation)
	case content.DirectoryReference(processed.Content) && !processed.CrossNetworkFileBlocked && processed.DirectoryPreparationErr == nil:
		return "", operations.SyncNotRequested, initialBackendResults(backends, BackendNotRequested), nil, nil
	case req.Origin != operations.OriginExplicit && (processed.CrossNetworkFileBlocked || CrossNetworkFilesTooLarge(processed.Content.Parts, syncSettings.CrossNetworkFileMaxBytes)):
		processed.CrossNetworkFileBlocked = true
		return "", operations.SyncPolicyFilter, initialBackendResults(backends, BackendAutoFileTooLarge), nil, nil
	case processed.DirectoryPreparationErr != nil:
		results := initialBackendResults(backends, BackendFailed)
		for i := range results {
			results[i].Error = cloneFault(processed.DirectoryPreparationErr)
		}
		return "", operations.SyncFailed, results, cloneFault(processed.DirectoryPreparationErr), nil
	case len(processed.Content.Parts) > wire.MaxParts:
		return "", operations.SyncPolicyFilter, initialBackendResults(backends, BackendPolicyFiltered), nil, nil
	case len(backends) == 0:
		return "", operations.SyncNoBackend, nil, nil, nil
	}

	return s.offerProcessed(ctx, workContext, host, processed, backends, settings, preparation)
}

func (s *Service) policyOf(id ids.Plugin) policy.BackendSyncPolicy {
	s.rt.Lock()
	defer s.rt.Unlock()
	return s.pol.BackendPolicyLocked(id)
}

func (s *Service) offerProcessed(ctx, workContext context.Context, host *DispatchHost, processed *DispatchPayload, backends []Backend, settings policy.Settings, preparation *SubmissionDispatch) (ids.Operation, operations.SyncDisposition, []BackendSubmissionResult, *fault.Error, *fault.Error) {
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
			return "", operations.SyncFailed, results, failure, nil
		}
		break
	}

	c := host.Content
	s.cs.Hold(c)
	view := BackendView{
		WorkContext:      workContext,
		TraceCtx:         s.obs.InheritTrace(context.Background(), ctx),
		ID:               wire.NewID(),
		TsMs:             time.Now().UnixMilli(),
		SendSeq:          sendSeq,
		ReconnectCatchup: processed.ReconnectCatchup,
		Devices:          host.Req.DeviceIDs,
		ExcludeDevice:    host.Req.ExcludeOriginDevice,
		Manual:           host.Req.Origin == operations.OriginExplicit,
	}
	results := make([]BackendSubmissionResult, 0, len(backends))
	for _, b := range backends {
		view.BackendPolicy = settings.BackendPolicy(b.ID())
		if preparation == nil {
			view.BackendPolicy = s.policyOf(b.ID())
		}
		results = append(results, s.offerBackend(ctx, host, b, view, settings, preparation))
	}
	if preparation == nil || preparation.Host == nil {
		defer host.EndDispatch(nil)
	}
	return s.Aggregate(host, results)
}

func (s *Service) offerBackend(ctx context.Context, host *DispatchHost, backend Backend, view BackendView, settings policy.Settings, preparation *SubmissionDispatch) BackendSubmissionResult {
	result := BackendSubmissionResult{BackendID: backend.ID()}
	set, skipped, err := s.prepareBackendSet(ctx, host.Content, backend, view)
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
		queued, err := preparation.Offer(host, func(h *DispatchHost) (bool, *fault.Error) {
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

func (s *Service) Aggregate(h *DispatchHost, results []BackendSubmissionResult) (ids.Operation, operations.SyncDisposition, []BackendSubmissionResult, *fault.Error, *fault.Error) {
	if h.Op != nil {
		s.rt.Lock()
		if h.Op.Send != nil && !h.Req.ReconnectCatchup {
			h.Op.Send.Results = results
		}
		s.rt.Unlock()
		return h.Op.Op.ID, operations.SyncQueued, results, nil, nil
	}
	disposition := operations.SyncPolicyFilter
	for _, r := range results {
		switch r.Disposition {
		case BackendFailed:
			return "", operations.SyncFailed, results, cloneFault(r.Error), nil
		case BackendDisabled:
			disposition = operations.SyncDisabled
		case BackendNoTargets:
			if disposition != operations.SyncDisabled {
				disposition = operations.SyncNoTargets
			}
		}
	}
	return "", disposition, results, nil, nil
}
