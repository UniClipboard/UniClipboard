// Package engine is unic's public SDK: pairing, trust, sessions and sync
// policy behind typed methods, independent of any UI or system clipboard.
//
// A host (desktop daemon, mobile app) creates one Engine per data directory,
// tells it what the platform can do, and drives it through the methods below.
// The engine never touches the system clipboard or a UI; it does not promise
// to keep running in the background.
//
// The behaviour of every method is specified in docs/contracts/engine-contract.md;
// change that document together with the code.
package engine

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/receive"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/startuptrace"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Engine is one running node. All methods are safe for concurrent use.
type Engine struct {
	instanceID                    ids.Instance
	dataDir                       string
	ident                         *identity.Identity
	st                            *store.Store
	localSyncCompatibilityVersion uint32

	rt     *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	ctrl   *lifecycle.Controller
	ev     *events.Stream[events.Kind, events.ObjectRef]
	ops    *operations.RequestIndex
	pol    *syncpolicy.Store
	obs    *observability.Service
	cs     *content.Store
	hist   *history.Records
	maint  *history.Maintainer
	enrich *history.Enricher
	dev    *devices.Service
	offers *devices.Offers
	deliv  *delivery.Service
	sub    *submission.Service
	clip   *clipboard.Service
	recv   *receive.Service
	plugs  *plugins.Manager[delivery.Backend, syncpolicy.BackendSyncPolicy]
	_      [0]func() // A running Engine is a handle, never a comparable value.
}

// Subscription delivers events after an initial snapshot. Close it when done.
type Subscription struct {
	instanceID InstanceID
	sub        *events.Subscription[State, events.Kind, events.ObjectRef]
}

const (
	OriginalImageUpgradeMessage = delivery.OriginalImageUpgradeMessage
)

var (
	textCapabilityFormats  = []string{content.MimeText, content.MimeHTML}
	imageCapabilityFormats = []string{content.MimePNG, content.MimeTIFF, content.MimeJPEG, content.MimeWebP, content.MimeGIF, content.MimeHEIC, content.MimeHEIF}
)

// New validates opts, takes the data directory, opens the database and the
// device identity. It does not touch the network: Start does.
func New(ctx context.Context, opts Options) (*Engine, error) {
	if ctx == nil {
		return nil, publicError(fault.New(fault.InvalidArgument, "nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, publicError(fault.Context(err))
	}
	if opts.DataDir == "" {
		return nil, publicError(fault.New(fault.InvalidArgument, "DataDir is required"))
	}
	extraIDs := make([]ids.Plugin, len(opts.extraBackends))
	for i, b := range opts.extraBackends {
		extraIDs[i] = b.ID()
	}
	launches, backendIDs, lerr := plugins.Configure[delivery.Backend](
		convertList(opts.Plugins, inPluginInstance),
		convertList(opts.LuaPlugins, func(v LuaPluginSpec) plugins.LuaSpec { return plugins.LuaSpec(v) }),
		opts.PluginOrder, extraIDs,
	)
	if lerr != nil {
		return nil, publicError(lerr)
	}
	settings, res, host, perr := syncpolicy.PrepareStartup(inSettings(opts.Settings), backendIDs, syncpolicy.ResourcePolicy(opts.Resources), inHostCapabilities(opts.HostCapabilities))
	if perr != nil {
		return nil, publicError(perr)
	}
	inboxDir := resolveInboxDir(opts.DataDir, opts.InboxDir)
	lock, lockErr := lifecycle.OpenProfileLock(opts.DataDir)
	if lockErr != nil {
		return nil, publicError(lockErr)
	}
	var st *store.Store
	defer func() {
		if lock != nil {
			if st != nil {
				_ = st.Close()
			}
			_ = lock.Release()
		}
	}()
	if err := content.ClearTransientInbox(inboxDir); err != nil {
		return nil, publicError(fault.New(fault.Unavailable, "cannot clear temporary content"))
	}
	endStore := startuptrace.Phase(ctx, "store_open")
	var err error
	st, err = store.Open(filepath.Join(opts.DataDir, "unic.db"))
	endStore(err)
	if err != nil {
		return nil, publicError(fault.New(fault.Unavailable, "cannot open the database"))
	}
	maxStored, histMax, storedFloor, historyErr := history.Capacity(st, res.MaxStoredBytes, opts.History.MaxBytes)
	if historyErr != nil {
		return nil, publicError(historyErr)
	}
	res.MaxStoredBytes = maxStored
	endHistory := startuptrace.Phase(ctx, "history_open")
	instance := ids.Instance(ids.Hex(8))
	hist, expiredHistory, err := history.Open(opts.DataDir, string(instance), st, histMax)
	endHistory(err)
	if err != nil {
		return nil, publicError(fault.New(fault.Unavailable, "cannot prepare the history"))
	}
	endIdentity := startuptrace.Phase(ctx, "identity_open")
	ident, defName, ierr := devices.OpenLocalIdentity(opts.DataDir, st)
	endIdentity(ierr)
	if ierr != nil {
		return nil, publicError(ierr)
	}
	e := assembleEngine(opts, instance, inboxDir, storedFloor, lock, st, hist, ident, defName, settings, res, host, expiredHistory)
	lock = nil // controller finalize owns the profile lock from here onward
	endPlugins := startuptrace.Phase(ctx, "plugins_load")
	if perr := e.plugs.Load(ctx, launches); perr != nil {
		endPlugins(perr)
		e.plugs.Registry().Chain.Drain()
		_ = e.Close(context.WithoutCancel(ctx))
		return nil, publicError(perr)
	}
	endPlugins(nil)
	e.obs.Start(string(e.instanceID), e.plugs.SnapshotStrings)
	cacheDir := opts.CacheDir
	if cacheDir == "" {
		cacheDir = filepath.Join(opts.DataDir, "inbox", "file-cache")
	}
	endCache := startuptrace.Phase(ctx, "cache_open")
	deferred := opts.DeferFileCleanup || opts.MigrationMode
	cacheErr := e.cs.OpenCache(cacheDir, st, deferred)
	endCache(cacheErr)
	if cacheErr != nil {
		_ = e.Close(context.WithoutCancel(ctx))
		return nil, publicError(fault.New(fault.Unavailable, "cannot open default file cache"))
	}
	e.deliv.SweepLAN()
	if !deferred {
		endCleanup := startuptrace.Phase(ctx, "startup_cleanup")
		e.maint.Cleanup()
		e.cs.ReserveWithReclaim(0, e.maint.Evict)
		e.cs.Cache.Reap()
		endCleanup(nil)
	}
	e.ctrl.Logf(slog.LevelInfo, "engine created")
	return e, nil
}

func resolveInboxDir(dataDir, inboxDir string) string {
	if inboxDir == "" {
		inboxDir = filepath.Join(dataDir, "inbox")
	}
	if abs, err := filepath.Abs(inboxDir); err == nil {
		return abs
	}
	return inboxDir
}

func assembleEngine(
	opts Options,
	instance ids.Instance,
	inboxDir string,
	storedFloor int64,
	lock *lifecycle.Lock,
	st *store.Store,
	hist *history.Records,
	ident *identity.Identity,
	defName string,
	settings syncpolicy.Settings,
	res syncpolicy.ResourcePolicy,
	host lifecycle.HostCapabilities,
	expiredHistory []string,
) *Engine {
	rt := lifecycle.New[lifecycle.Lifecycle, lifecycle.RuntimeState]()
	ev := &events.Stream[events.Kind, events.ObjectRef]{}
	ev.Configure(res.MaxSubscriptions, res.EventBuffer)
	ops := &operations.RequestIndex{
		Instance: instance, MaxResults: res.MaxSubmissions, ResultTTL: res.SubmissionTTL,
		MaxOperations: res.MaxOperations, OperationTTL: res.OperationTTL,
	}
	pol := &syncpolicy.Store{Settings: settings, Host: host, DefName: defName, Resources: res, MigrationMode: opts.MigrationMode}
	cs := content.NewStore(instance, inboxDir, content.NewBlobs(hist.Dir), &hist.Bytes, res.MaxStoredBytes, storedFloor)
	cs.SetLimit(settings.Storage.MaxBytes)
	hist.AttachContent(cs)

	auditOpts := (*observability.AuditOptions)(opts.Audit)
	if opts.MigrationMode {
		auditOpts = &observability.AuditOptions{Disabled: true}
	}
	obs, aerr := observability.Open(observability.Config{
		DataDir: opts.DataDir, Audit: auditOpts, Logger: opts.Logger,
		Diagnostics:    wrapDiagnostics(opts.Diagnostics),
		ProductEvents:  wrapProductEvents(opts.ProductEvents),
		Tracer:         wrapTracer(opts.Tracer),
		OnAuditChanged: func() { rt.Lock(); ev.Publish(nil, events.Audit); rt.Unlock() },
	})
	if aerr != nil && opts.Logger != nil {
		opts.Logger.Warn("audit store unavailable; continuing without local audit log")
	}
	obs.RecordExpiredHistory(obs.Generation(), expiredHistory)

	reg := &plugins.Registry[delivery.Backend]{}
	e := &Engine{
		instanceID: instance, dataDir: opts.DataDir, ident: ident, st: st,
		localSyncCompatibilityVersion: SyncCompatibilityVersion,
		rt:                            rt, ev: ev, ops: ops, pol: pol, obs: obs, cs: cs, hist: hist,
	}
	commitObj := func(typ, id string, kind events.Kind) {
		rt.Lock()
		ev.Publish([]events.ObjectRef{{Type: typ, ID: id}}, kind)
		rt.Unlock()
	}
	e.offers = devices.NewOffers(rt.Mutex(), opts.rendezvous, func() { ev.Publish(nil, events.PairingCode) })
	e.enrich = history.NewEnricher(history.EnricherConfig{
		Runtime: rt, Store: st, Records: hist, Content: cs, Obs: obs,
		Enrichers:    func() []*plugins.Enricher { return e.plugs.Enrichers() },
		FindEnricher: func(id ids.Plugin) *plugins.Enricher { return e.plugs.FindEnricher(id) },
	})
	e.maint = history.NewMaintainer(history.MaintainerConfig{
		Runtime: rt, Events: ev, Policy: pol, Records: hist, Obs: obs,
		OnObserver:      func(event string, objectIDs ...string) { reg.Chain.Notify(event, objectIDs...) },
		SweepLAN:        func() { e.deliv.SweepLAN() },
		RetryCandidates: func() { e.dev.RetryCandidates() },
	})
	e.recv = receive.NewService(receive.ServiceConfig{
		Instance: instance, Runtime: rt, Events: ev, Ops: ops, Policy: pol, Store: st, Identity: ident,
		Content: cs, History: hist, Obs: obs, Logger: opts.Logger, DataDir: opts.DataDir, InboxDir: inboxDir,
		StoreReceivedFile:      wrapStoreReceivedFile(opts.StoreReceivedFile),
		StoreReceivedDirectory: wrapStoreReceivedDirectory(opts.StoreReceivedDirectory),
		LANDirectDestination:   wrapLANDirectDestination(opts.LANDirectDestination),
		EvictHistory:           e.maint.Evict,
		RecordHistoryEvictions: e.maint.RecordEvictions,
		EnqueueEnrichment:      e.enrich.EnqueueCommit,
		Introduce: func(_ context.Context, b *delivery.PeerBackend, r rpc.Introduce) error {
			return delivery.AuthenticateIntroduce(b, r, e.dev.RecordIntroductions)
		},
		PairUsedBy: func(backend ids.Plugin, transcript [32]byte, proof []byte) bool {
			return e.dev.PairUsedBy(backend, transcript, proof)
		},
	})
	fleet := delivery.NewRelayFleet(delivery.RelayFleetConfig{
		Runtime: rt, Policy: pol, Store: st, Identity: ident, Logger: opts.Logger,
		Auth: opts.RelayAuth, Client: opts.relayClient, Configure: opts.configureRelayClient,
		Hooks: delivery.RelayFleetHooks{
			Receiver: e.recv, WaitAssemblies: e.recv.WaitAssemblies, CancelAssembly: e.recv.CancelAssemblyForPeer,
			ResetBackoff: e.recv.ResetReceiptsBackoff, PushProfiles: func() { e.deliv.PushRelayProfiles() },
			OnDeviceChanged: func(id string) { commitObj("device", id, events.Devices) },
		},
	})
	e.deliv = delivery.NewService(delivery.ServiceConfig{
		Runtime: rt, Events: ev, Ops: ops, Policy: pol, Store: st, Identity: ident, Content: cs, History: hist,
		Obs: obs, Logger: opts.Logger, DataDir: opts.DataDir, InboxDir: inboxDir, MigrationMode: opts.MigrationMode,
		HasLANDestination: opts.LANDirectDestination != nil,
		LocalDeviceInfo:   devices.NormalizeDeviceInfo(inDeviceInfo(opts.LocalDeviceInfo)),
		LocalCompat:       func() uint32 { return e.localSyncCompatibilityVersion },
		Inbound:           e.recv, Relay: fleet, Plugins: reg,
	})
	e.recv.SetDelivery(e.deliv)
	e.dev = devices.NewService(st, ident, instance, func() uint32 { return e.localSyncCompatibilityVersion }, obs, rt.Mutex(), devices.Hooks{
		PeerLinks: e.deliv.PeerLinkSnapshots, PeerConnected: e.deliv.PeerConnected,
		HasLivePeerVersion: e.deliv.HasLivePeerVersion, RelayRouteReady: e.deliv.Relay.RouteReady,
		SyncPeerStates: e.deliv.SyncPeerStates, StopLANBinding: e.deliv.StopLANBinding,
		StopLANPeer: e.deliv.StopLANPeer, RevokeRelayPeer: e.deliv.Relay.RevokePeer, RefreshLANDirect: e.deliv.RefreshLANDirect,
		OnBindingRemovedLocked: func(b store.Binding) {
			if b.InstanceID == string(BackendTailcat) {
				e.recv.ForgetCatchupLocked(ids.Device(b.DeviceID))
			}
		},
		OnDeviceRevokedLocked: func(deviceID string) {
			e.clip.ForgetPeerLocked(deviceID)
			e.recv.ForgetCatchupLocked(ids.Device(deviceID))
		},
		OnDeviceChanged:    func(id string) { commitObj("device", id, events.Devices) },
		OnCandidateChanged: func(id string) { commitObj("candidate", id, events.Devices) },
		OnChannelChanged:   func(id string) { commitObj("channel", id, events.Devices) },
		ChannelBackend:     e.deliv.ChannelBackendInfo,
	})
	e.dev.ConfigurePairing(devices.PairingConfig{
		Runtime: rt, Events: ev, Ops: ops, Policy: pol, Offers: e.offers,
		Transport: e.deliv, PluginChangeLock: &reg.Changes,
	})
	e.sub = submission.NewService(submission.ServiceConfig{
		Instance: instance, Runtime: rt, Events: ev, Ops: ops, Policy: pol, Content: cs, History: hist,
		Devices: e.dev, Delivery: e.deliv, Plugins: reg, Obs: obs, Logger: opts.Logger,
		NoPersistDefault: opts.noPersistDefault, CueEnabled: opts.CueEnabled, OnCueMatch: wrapCueMatch(opts.OnCueMatch),
		EvictHistory: e.maint.Evict, RecordHistoryEvictions: e.maint.RecordEvictions, EnqueueEnrichment: e.enrich.EnqueueCommit,
	})
	e.clip = clipboard.NewService(clipboard.ServiceConfig{
		Instance: instance, Runtime: rt, Events: ev, Policy: pol, Store: st, Content: cs,
		History: hist, Submission: e.sub, Obs: obs, Logger: opts.Logger, Receipts: e.recv,
	})
	e.sub.SetSuppressEcho(e.clip.SuppressEcho)
	e.recv.SetSubmission(e.sub)
	e.recv.SetClipboard(e.clip)
	hist.Configure(history.Hooks{
		ResolveFileRef: wrapResolveFileRef(opts.ResolveFileRef), MigrationMode: opts.MigrationMode,
		OnChanged:  e.maint.Changed,
		OnObserver: func(event string, objectIDs ...string) { reg.Chain.Notify(event, objectIDs...) },
		OnDeletedAudit: func(id string) {
			obs.RecordHistoryRemoval(e.sub.AuditHistoryTrace(obs.Generation(), ids.History(id), nil), "")
		},
	})
	e.deliv.SetBackendsLocked(append([]delivery.Backend(nil), opts.extraBackends...))
	e.plugs = plugins.NewManager(plugins.ManagerConfig[delivery.Backend, syncpolicy.BackendSyncPolicy]{
		Runtime: rt, Registry: reg, Store: st, DataDir: opts.DataDir, MaxSyncBackends: res.MaxSyncBackends,
		Notify: wrapPluginNotify(opts.PluginNotify),
		Host: e.deliv.PluginBackendHost(opts.extraBackends, e.dev, e.recv.ReceiveFromChannel,
			func(hasBackend bool) {
				if !hasBackend {
					ev.Publish(nil, events.Capabilities)
					return
				}
				rt.AdvanceSettingsRevision()
				ev.Publish(nil, events.Settings, events.Capabilities, events.Devices)
			},
			func() { ev.Publish(nil, events.Capabilities, events.Devices) },
		),
	})
	e.ctrl = lifecycle.NewController(rt, lifecycle.ControllerHooks{
		Store: st, Logger: opts.Logger, Lock: lock, MigrationMode: opts.MigrationMode,
		SyncEnabledLocked:             func() bool { return pol.Settings.Sync.Enabled },
		HasPeerProcsLocked:            e.deliv.HasPeerProcsLocked,
		SupportsRuntimeGenerationLock: e.deliv.SupportsRuntimeGenerationLocked,
		ScheduleSweepLocked:           func() { hist.Schedule(e.maint.SweepTick) },
		StopSweepLocked:               hist.StopSweep,
		StartEnrichment:               e.enrich.Start,
		StopEnrichment:                e.enrich.Stop,
		ReconcileLAN:                  e.deliv.ReconcileLAN,
		StopAllLANLocked:              e.deliv.StopAllLANLocked,
		SyncPeerStates:                e.deliv.SyncPeerStates,
		ReconcileRelay:                e.deliv.Relay.Reconcile,
		StopRelay:                     e.deliv.Relay.Stop,
		ResetEchoesLocked:             e.clip.ResetEchoesLocked,
		InvalidateApplyLocked:         e.clip.InvalidateApplyLocked,
		ResetObservationsLocked:       e.clip.ResetObservationsLocked,
		DeferCatchupLocked:            e.recv.DeferCatchupApplicationsLocked,
		EmitCancelledApply:            e.clip.EmitCancelledApply,
		StopOffersTimerLocked:         e.offers.StopTimerLocked,
		StopInboxLocked:               e.recv.StopInboxLocked,
		ClearInboxLocked:              e.recv.ClearInboxLocked,
		CommitLifecycleLocked:         func() { ev.Publish(nil, events.Lifecycle) },
		CommitRuntimeLocked:           func() { ev.Publish(nil, events.Runtime, events.Capabilities) },
		NotifyAppStarted:              func() { e.plugs.NotifyObservers(plugin.EventAppStarted, "") },
		NotifyAppShutdown:             func() { e.plugs.NotifyObservers(plugin.EventAppShutdown, "") },
		AcquirePluginChangeLock:       reg.Changes.Lock,
		ReleasePluginChangeLock:       reg.Changes.Unlock,
		CloseEventsLocked:             ev.Close,
		StopObs:                       obs.Stop,
		ClosePlugins:                  e.plugs.CloseAll,
		CloseContent:                  cs.Close,
		RemoveRecvDir:                 func() { _ = os.RemoveAll(e.recv.RecvDir()) },
		CloseStorage:                  func() error { return errors.Join(obs.Close(), st.Close()) },
		ReleasePluginDirsLocked: func() error {
			closed := reg.Ordered
			reg.Ordered, reg.Index = nil, nil
			return closed.ReleaseDirs()
		},
	})
	return e
}

func admitVal[T any](ctx context.Context, e *Engine, class lifecycle.AdmissionClass, fn func() (T, error)) (T, error) {
	var zero T
	release, gerr := e.rt.Admit(ctx, class)
	if gerr != nil {
		return zero, publicError(gerr)
	}
	defer release()
	v, err := fn()
	return v, publicError(err)
}

func (e *Engine) admitErr(ctx context.Context, class lifecycle.AdmissionClass, fn func() error) error {
	release, gerr := e.rt.Admit(ctx, class)
	if gerr != nil {
		return publicError(gerr)
	}
	defer release()
	return publicError(fn())
}

// Start brings the engine up. Success means the local services are running,
// not that any other device is reachable.
func (e *Engine) Start(ctx context.Context) error {
	return publicError(e.ctrl.Start(ctx))
}

// Stop shuts the network down and waits until nothing is running. Once Stop
// has begun it always runs to completion; if ctx ends first the engine stays
// in stopping and a later call can wait again. The database stays open, so
// queries still work. Stop is idempotent.
func (e *Engine) Stop(ctx context.Context) error {
	return publicError(e.ctrl.Stop(ctx))
}

// Close stops the engine and releases the database, the data directory lock
// and every subscription. Calls made after Close has begun fail with closed.
// Close is idempotent; if ctx ends first, call it again to keep waiting.
// Every completed wait reports the same storage and lock release result.
func (e *Engine) Close(ctx context.Context) error {
	return publicError(e.ctrl.Close(ctx))
}

// SetRuntimeState tells the engine whether the host lets it use the network.
// Suspended closes all sessions and fails transfers in flight; active listens
// and reconnects again. It does not grant OS permissions and is unrelated to
// the sync.enabled setting, which keeps connections up.
func (e *Engine) SetRuntimeState(ctx context.Context, state RuntimeState) error {
	return publicError(e.ctrl.SetRuntimeState(ctx, lifecycle.RuntimeState(state)))
}

// NotifyNetworkChanged tells the engine the host's network changed. It
// triggers a fresh look (resetting backoff for disconnected peers and running
// bounded liveness/warmup probes on live peer sessions): it does not mean the
// network works. A subsequent authenticated session can query for catch-up.
func (e *Engine) NotifyNetworkChanged(ctx context.Context) error {
	return publicError(e.ctrl.NotifyNetworkChanged(ctx))
}

// RefreshConnections explicitly checks peer sessions (measuring RTT and
// transport path where supported, tearing down half-open links, and resetting
// backoff for disconnected targets). Empty deviceID refreshes all trusted
// devices; a non-empty deviceID targets only that device.
func (e *Engine) RefreshConnections(ctx context.Context, deviceID string) ([]Device, error) {
	result, err := e.dev.RefreshConnections(ctx, deviceID)
	return convertList(result, outDevice), publicError(err)
}

func (e *Engine) capsLocked() lifecycle.Capabilities {
	return e.pol.CapsLocked(e.rt.Phase(), e.rt.Mode(), e.deliv.BackendIDsLocked(), content.CoreFormats, textCapabilityFormats, imageCapabilityFormats)
}

func (e *Engine) stateSnapshotLocked() (State, error) {
	devs, err := e.dev.ListDevices()
	if err != nil {
		return State{}, err
	}
	now := time.Now()
	hrev, herr := e.st.HistoryRevision()
	if herr != nil {
		return State{}, fault.Retryable(fault.New(fault.Unavailable, "the history database failed"))
	}
	st := State{
		HistoryRevision: hrev,
		InstanceID:      InstanceID(e.instanceID),
		Revision:        e.ev.Revision(),
		Lifecycle:       Lifecycle(e.rt.Phase()),
		Runtime:         RuntimeState(e.rt.Mode()),
		Self:            Self{ID: DeviceID(e.ident.DeviceID()), Name: e.pol.SelfNameLocked()},
		Settings:        outSettingsState(e.pol.SettingsLocked(e.rt.SettingsRevision())),
		Capabilities:    outCapabilities(e.capsLocked()),
		Devices:         convertList(devs, outDevice),
		Operations:      convertList(operations.ListOperationsOldest(e.ops, now), outOperation),
		Received:        convertList(e.recv.ReceivedLocked(now), outReceivedContent),
		ActiveApply:     convertPtr(e.clip.ActiveApplyLocked(), outActiveApply),
	}
	if c := e.offers.CodeLocked(now); c.Code != "" {
		st.PairingCode = PairingCodeState{Active: true, ExpiresAtMs: c.Expires.UnixMilli()}
	}
	return st, nil
}

// SubscribeEvents registers for events and returns, atomically with that, the
// state they continue from: Next only returns changes after Snapshot, so
// nothing falls between a query and a subscription. ctx only bounds this call.
func (e *Engine) SubscribeEvents(ctx context.Context) (*Subscription, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, publicError(gerr)
	}
	defer release()
	e.rt.Lock()
	defer e.rt.Unlock()
	sub, err := events.SubscribeWithSnapshot(e.ev, e.stateSnapshotLocked, cloneState)
	if err != nil {
		return nil, publicError(err)
	}
	return &Subscription{instanceID: sub.Snapshot().InstanceID, sub: sub}, nil
}

// Snapshot is the state this subscription continues from.
func (s *Subscription) Snapshot() State { return s.sub.Snapshot() }

// Next returns the next event. When the consumer fell behind it returns one
// resync_required error and the subscription ends: subscribe again and use the
// new Snapshot. After Close it returns io.EOF. One Next at a time.
func (s *Subscription) Next(ctx context.Context) (Event, error) {
	change, err := s.sub.Next(ctx)
	if err != nil {
		return Event{}, publicError(err)
	}
	return Event{
		InstanceID: s.instanceID,
		Revision:   change.Revision,
		AtMs:       change.AtMs,
		Kind:       EventKind(change.Kind),
		Objects:    convertList(change.Objects, func(v events.ObjectRef) ObjectRef { return ObjectRef(v) }),
	}, nil
}

// Close ends the subscription and wakes a waiting Next. It is idempotent.
func (s *Subscription) Close() error { return publicError(s.sub.Close()) }

// SubmitContent sends leased content to the devices connected right now.
// Accepting the request only means the engine took it over: the operation
// tells, per device, whether it was sent, failed, or replaced by newer
// content. "Sent" means every byte was written to the connection, nothing
// more. Nothing is queued for devices that are offline, and nothing is
// resent after a reconnect.
func (e *Engine) SubmitContent(ctx context.Context, req SubmitRequest) (OperationID, error) {
	result, err := e.sub.SubmitContent(ctx, inSubmitRequest(req))
	return OperationID(result), publicError(err)
}

// GetState returns a consistent snapshot without secrets (no pairing code, no
// address, no clipboard content).
func (e *Engine) GetState(ctx context.Context) (State, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (State, error) {
		e.rt.Lock()
		defer e.rt.Unlock()
		return e.stateSnapshotLocked()
	})
}

// GetCapabilities returns the declared, supported and effective abilities.
func (e *Engine) GetCapabilities(ctx context.Context) (Capabilities, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (Capabilities, error) {
		e.rt.Lock()
		defer e.rt.Unlock()
		return outCapabilities(e.capsLocked()), nil
	})
}

// UpdateHostCapabilities replaces the host's declaration, for example after
// the user grants a permission. It changes no trust and starts no clipboard
// access.
func (e *Engine) UpdateHostCapabilities(ctx context.Context, caps HostCapabilities) error {
	return publicError(e.pol.UpdateHostCapabilities(ctx, e.rt, inHostCapabilities(caps), syncpolicy.UpdateHostHooks{
		EmitCancelledApply:    e.clip.EmitCancelledApply,
		InvalidateApplyLocked: e.clip.InvalidateApplyLocked,
		CommitCapabilities:    func() { e.ev.Publish(nil, events.Capabilities) },
	}))
}

// UpdateSettings replaces the settings as a whole after validating all of
// them; on any error nothing changes. A name change reaches other devices on
// their next connection, a limit change applies to transfers that start
// afterwards.
func (e *Engine) UpdateSettings(ctx context.Context, req UpdateSettingsRequest) (SettingsState, error) {
	result, err := e.pol.UpdateSettings(ctx, e.rt, inUpdateSettingsRequest(req), syncpolicy.UpdateSettingsHooks{
		EmitCancelledApply:    e.clip.EmitCancelledApply,
		LockHistoryWriter:     e.hist.Writer.Lock,
		UnlockHistoryWriter:   e.hist.Writer.Unlock,
		BackendIDsLocked:      e.deliv.BackendIDsLocked,
		SetStorageLimit:       e.cs.SetLimit,
		StopLANOnPolicyLocked: e.deliv.StopLANOnPolicyChangeLocked,
		InvalidateApplyLocked: e.clip.InvalidateApplyLocked,
		CommitSettingsLocked:  func() { e.ev.Publish(nil, events.Settings, events.Capabilities) },
		AfterStorageChanged: func(storageChanged bool) {
			if e.cs.Cache != nil {
				e.maint.Cleanup()
				if storageChanged {
					e.cs.ReserveWithReclaim(0, e.maint.Evict)
				}
				e.cs.Cache.Reap()
			}
		},
		AfterPublish: func() {
			e.deliv.SyncPeerStates()
			e.deliv.ReconcileLAN(false)
			e.deliv.Relay.Reconcile()
		},
	})
	return outSettingsState(result), publicError(err)
}

// Preserve nil selections. Some calls distinguish an omitted list from
// an explicit empty selection.
func convertList[A, B any](src []A, convert func(A) B) []B {
	if src == nil {
		return nil
	}
	dst := make([]B, len(src))
	for i, v := range src {
		dst[i] = convert(v)
	}
	return dst
}

func values[B, A ~string](src []A) []B {
	return convertList(src, func(v A) B { return B(v) })
}

func convertPtr[A, B any](src *A, convert func(A) B) *B {
	if src == nil {
		return nil
	}
	dst := convert(*src)
	return &dst
}
