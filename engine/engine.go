// Package engine is unic's public SDK: pairing, trust, sessions and sync
// policy behind typed methods, independent of any UI or system clipboard.
//
// Import github.com/uniclipboard/unic/engine/api for shared data types and constants.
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
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/engine/api"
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
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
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

	rt     *lifecycle.Lifetime
	ctrl   *lifecycle.Controller
	ev     *events.Stream
	ops    *operations.Index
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
	plugs  *plugins.Manager[delivery.Backend, api.BackendSyncPolicy]
	_      [0]func() // A running Engine is a handle, never a comparable value.
}

// Subscription delivers events after an initial snapshot. Close it when done.
type Subscription struct {
	instanceID api.InstanceID
	sub        *events.Subscription[State]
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
		return nil, publicError(fault.New(api.CodeInvalidArgument, "nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, publicError(fault.Context(err))
	}
	if opts.DataDir == "" {
		return nil, publicError(fault.New(api.CodeInvalidArgument, "DataDir is required"))
	}
	extraIDs := make([]api.PluginID, len(opts.extraBackends))
	for i, b := range opts.extraBackends {
		extraIDs[i] = b.ID()
	}
	launches, backendIDs, lerr := plugins.Configure[delivery.Backend](
		opts.Plugins,
		opts.LuaPlugins,
		opts.PluginOrder, extraIDs,
	)
	if lerr != nil {
		return nil, publicError(lerr)
	}
	settings, res, host, perr := syncpolicy.PrepareStartup(syncpolicy.Settings(opts.Settings), backendIDs, opts.Resources, opts.HostCapabilities)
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
		return nil, publicError(fault.New(api.CodeUnavailable, "cannot clear temporary content"))
	}
	endStore := startuptrace.Phase(ctx, "store_open")
	var err error
	st, err = store.Open(filepath.Join(opts.DataDir, "unic.db"))
	endStore(err)
	if err != nil {
		return nil, publicError(fault.New(api.CodeUnavailable, "cannot open the database"))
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
		return nil, publicError(fault.New(api.CodeUnavailable, "cannot prepare the history"))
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
	cacheDir := cmp.Or(opts.CacheDir, filepath.Join(opts.DataDir, "inbox", "file-cache"))
	endCache := startuptrace.Phase(ctx, "cache_open")
	deferred := opts.DeferFileCleanup || opts.MigrationMode
	cacheErr := e.cs.OpenCache(cacheDir, st, deferred)
	endCache(cacheErr)
	if cacheErr != nil {
		_ = e.Close(context.WithoutCancel(ctx))
		return nil, publicError(fault.New(api.CodeUnavailable, "cannot open default file cache"))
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
	inboxDir = cmp.Or(inboxDir, filepath.Join(dataDir, "inbox"))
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
	res api.ResourcePolicy,
	host api.HostCapabilities,
	expiredHistory []string,
) *Engine {
	rt := lifecycle.New()
	ev := &events.Stream{}
	ev.Configure(res.MaxSubscriptions, res.EventBuffer)
	ops := &operations.Index{
		Instance: instance, MaxResults: res.MaxSubmissions, ResultTTL: res.SubmissionTTL,
		MaxOperations: res.MaxOperations, OperationTTL: res.OperationTTL,
	}
	pol := &syncpolicy.Store{Settings: settings, Host: host, DefName: defName, Resources: res, MigrationMode: opts.MigrationMode}
	cs := content.NewStore(instance, inboxDir, content.NewBlobs(hist.Dir), &hist.Bytes, res.MaxStoredBytes, storedFloor)
	cs.SetLimit(settings.Storage.MaxBytes)
	hist.AttachContent(cs)

	auditOpts := opts.Audit
	if opts.MigrationMode {
		auditOpts = &api.AuditOptions{Disabled: true}
	}
	obs, aerr := observability.Open(observability.Config{
		DataDir: opts.DataDir, Audit: auditOpts, Logger: opts.Logger,
		Diagnostics:    opts.Diagnostics,
		ProductEvents:  opts.ProductEvents,
		Tracer:         opts.Tracer,
		OnAuditChanged: func() { rt.Lock(); ev.Publish(nil, api.EventAudit); rt.Unlock() },
	})
	if aerr != nil && opts.Logger != nil {
		opts.Logger.Warn("audit store unavailable; continuing without local audit log")
	}
	obs.RecordExpiredHistory(obs.Generation(), expiredHistory)

	reg := &plugins.Registry[delivery.Backend]{}
	e := &Engine{
		instanceID: instance, dataDir: opts.DataDir, ident: ident, st: st,
		localSyncCompatibilityVersion: api.SyncCompatibilityVersion,
		rt:                            rt, ev: ev, ops: ops, pol: pol, obs: obs, cs: cs, hist: hist,
	}
	commitObj := func(typ, id string, kind api.EventKind) {
		rt.Lock()
		ev.Publish([]api.ObjectRef{{Type: typ, ID: id}}, kind)
		rt.Unlock()
	}
	e.offers = devices.NewOffers(rt.Mutex(), opts.rendezvous, func() { ev.Publish(nil, api.EventPairingCode) })
	e.enrich = history.NewEnricher(history.EnricherConfig{
		Runtime: rt, Store: st, Records: hist, Content: cs, Obs: obs,
		Enrichers:    func() []*plugins.Enricher { return e.plugs.Enrichers() },
		FindEnricher: func(id api.PluginID) *plugins.Enricher { return e.plugs.FindEnricher(id) },
	})
	e.maint = history.NewMaintainer(history.MaintainerConfig{
		Runtime: rt, Events: ev, Policy: pol, Records: hist, Obs: obs, Enricher: e.enrich,
		OnObserver: reg.Chain.Notify,
	})
	pipeline := &plugins.Pipeline{
		Instance: instance, Content: cs, Chain: &reg.Chain, Obs: obs, NoPersistDefault: opts.noPersistDefault,
		CueEnabled: opts.CueEnabled, OnCueMatch: opts.OnCueMatch, MatchCueActions: e.MatchCueActions,
	}
	peers := &delivery.PeerSet{}
	active := &relay.Active{}
	e.recv = receive.NewService(receive.ServiceConfig{
		Links: peers.Links, Relay: active,
		Instance: instance, Runtime: rt, Events: ev, Ops: ops, Policy: pol, Store: st, Identity: ident,
		Content: cs, History: hist, Obs: obs, Logger: opts.Logger, DataDir: opts.DataDir, InboxDir: inboxDir,
		StoreReceivedFile:      wrapStoreReceivedFile(opts.StoreReceivedFile),
		StoreReceivedDirectory: wrapStoreReceivedDirectory(opts.StoreReceivedDirectory),
		LANDirectDestination:   wrapLANDirectDestination(opts.LANDirectDestination),

		Maintainer: e.maint, Pipeline: pipeline,
	})
	fleet := relay.NewManager(relay.ManagerConfig{
		Active: active, Store: st, Identity: ident, Logger: opts.Logger,
		Auth: opts.RelayAuth, Client: opts.relayClient, Configure: opts.configureRelayClient,
		Hooks: relay.ManagerHooks{
			Snapshot: func() (context.Context, api.RelaySyncSettings, bool) {
				rt.Lock()
				defer rt.Unlock()
				syncSettings := pol.Settings.Sync
				return rt.Run(), syncSettings.Relay, rt.NetworkUp() && !rt.Stopping() && syncSettings.Enabled && syncSettings.Relay.Enabled
			},
			Receiver: e.recv, WaitAssemblies: e.recv.WaitAssemblies, CancelAssembly: e.recv.CancelAssemblyForPeer,
			ResetBackoff: e.recv.ResetReceiptsBackoff, PushProfiles: peers.PushRelayProfiles,
			OnDeviceChanged: func(id string) { commitObj("device", id, api.EventDevices) },
		},
	})
	e.deliv = delivery.NewService(delivery.ServiceConfig{
		Peers: peers,
		Introduce: func(b *delivery.PeerBackend, r rpc.Introduce) error {
			return delivery.AuthenticateIntroduce(b, r, e.dev.RecordIntroductions)
		},
		PairUsedBy: func(backend api.PluginID, transcript [32]byte, proof []byte) bool {
			return e.dev.PairUsedBy(backend, transcript, proof)
		},

		Runtime: rt, Events: ev, Ops: ops, Policy: pol, Store: st, Identity: ident, Content: cs, History: hist,
		Obs: obs, Logger: opts.Logger, DataDir: opts.DataDir, InboxDir: inboxDir, MigrationMode: opts.MigrationMode,
		HasLANDestination: opts.LANDirectDestination != nil,
		LocalDeviceInfo:   devices.NormalizeDeviceInfo(opts.LocalDeviceInfo),
		LocalCompat:       func() uint32 { return e.localSyncCompatibilityVersion },
		Inbound:           e.recv, Relay: fleet, Plugins: reg,
	})

	e.dev = devices.NewService(st, ident, instance, func() uint32 { return e.localSyncCompatibilityVersion }, obs, rt.Mutex(), devices.Hooks{
		PeerLinks: e.deliv.PeerLinkSnapshots, PeerConnected: e.deliv.PeerConnected,
		HasLivePeerVersion: e.deliv.HasLivePeerVersion, RelayRouteReady: e.deliv.Relay.RouteReady,
		SyncPeerStates: e.deliv.SyncPeerStates, StopLANBinding: e.deliv.StopLANBinding,
		StopLANPeer: e.deliv.StopLANPeer, RevokeRelayPeer: e.deliv.Relay.RevokePeer, RefreshLANDirect: e.deliv.RefreshLANDirect,
		OnBindingRemovedLocked: func(b store.Binding) {
			if b.InstanceID == string(api.BackendTailcat) {
				e.recv.ForgetCatchupLocked(api.DeviceID(b.DeviceID))
			}
		},
		OnDeviceRevokedLocked: func(deviceID string) {
			e.clip.ForgetPeerLocked(deviceID)
			e.recv.ForgetCatchupLocked(api.DeviceID(deviceID))
		},
		OnDeviceChanged:    func(id string) { commitObj("device", id, api.EventDevices) },
		OnCandidateChanged: func(id string) { commitObj("candidate", id, api.EventDevices) },
		OnChannelChanged:   func(id string) { commitObj("channel", id, api.EventDevices) },
		ChannelBackend:     e.deliv.ChannelBackendInfo,
	})
	e.dev.ConfigurePairing(devices.PairingConfig{
		Runtime: rt, Events: ev, Ops: ops, Policy: pol, Offers: e.offers,
		Transport: e.deliv, PluginChangeLock: &reg.Changes,
	})
	e.sub = submission.NewService(submission.ServiceConfig{
		Instance: instance, Runtime: rt, Events: ev, Ops: ops, Policy: pol, Content: cs, History: hist,
		Devices: e.dev, Delivery: e.deliv, Plugins: reg, Obs: obs, Logger: opts.Logger,

		Maintainer: e.maint, Pipeline: pipeline,
	})
	e.clip = clipboard.NewService(clipboard.ServiceConfig{
		Instance: instance, Runtime: rt, Events: ev, Policy: pol, Store: st, Content: cs,
		History: hist, Submission: e.sub, Obs: obs, Logger: opts.Logger, Receipts: e.recv,
	})
	e.sub.SetSuppressEcho(e.clip.SuppressEcho)

	e.recv.SetClipboard(e.clip)
	hist.Configure(history.Hooks{
		ResolveFileRef: wrapResolveFileRef(opts.ResolveFileRef), MigrationMode: opts.MigrationMode,
		OnChanged:  e.maint.Changed,
		OnObserver: reg.Chain.Notify,
		OnDeletedAudit: func(id string) {
			obs.RecordHistoryRemoval(obs.HistoryTrace(obs.Generation(), api.HistoryID(id), nil), "")
		},
	})
	e.deliv.SetBackendsLocked(append([]delivery.Backend(nil), opts.extraBackends...))
	e.plugs = plugins.NewManager(plugins.ManagerConfig[delivery.Backend, api.BackendSyncPolicy]{
		Runtime: rt, Registry: reg, Store: st, DataDir: opts.DataDir, MaxSyncBackends: res.MaxSyncBackends,
		Notify: opts.PluginNotify,
		Host: e.deliv.PluginBackendHost(opts.extraBackends, e.dev, e.recv.ReceiveFromChannel,
			func(hasBackend bool) {
				if !hasBackend {
					ev.Publish(nil, api.EventCapabilities)
					return
				}
				rt.AdvanceSettingsRevision()
				ev.Publish(nil, api.EventSettings, api.EventCapabilities, api.EventDevices)
			},
			func() { ev.Publish(nil, api.EventCapabilities, api.EventDevices) },
		),
	})
	e.ctrl = lifecycle.NewController(rt, lifecycle.ControllerHooks{
		Store: st, Logger: opts.Logger, Lock: lock, MigrationMode: opts.MigrationMode,
		SyncEnabledLocked:             func() bool { return pol.Settings.Sync.Enabled },
		HasPeerProcsLocked:            e.deliv.HasPeerProcsLocked,
		SupportsRuntimeGenerationLock: e.deliv.SupportsRuntimeGenerationLocked,
		ScheduleSweepLocked: func() {
			hist.Schedule(e.maint.SweepTick)
			e.deliv.ScheduleLANSweepLocked()
			e.dev.ScheduleCandidateRetryLocked()
		},
		StopSweepLocked: func() {
			hist.StopSweep()
			e.deliv.StopLANSweepLocked()
			e.dev.StopCandidateRetryLocked()
		},
		StartEnrichment:         e.enrich.Start,
		StopEnrichment:          e.enrich.Stop,
		ReconcileLAN:            e.deliv.ReconcileLAN,
		StopAllLANLocked:        e.deliv.StopAllLANLocked,
		SyncPeerStates:          e.deliv.SyncPeerStates,
		ReconcileRelay:          e.deliv.Relay.Reconcile,
		StopRelay:               e.deliv.Relay.Stop,
		ResetEchoesLocked:       e.clip.ResetEchoesLocked,
		InvalidateApplyLocked:   e.clip.InvalidateApplyLocked,
		ResetObservationsLocked: e.clip.ResetObservationsLocked,
		DeferCatchupLocked:      e.recv.DeferCatchupApplicationsLocked,
		EmitCancelledApply:      e.clip.EmitCancelledApply,
		StopOffersTimerLocked:   e.offers.StopTimerLocked,
		StopInboxLocked:         e.recv.StopInboxLocked,
		ClearInboxLocked:        e.recv.ClearInboxLocked,
		CommitLifecycleLocked:   func() { ev.Publish(nil, api.EventLifecycle) },
		CommitRuntimeLocked:     func() { ev.Publish(nil, api.EventRuntime, api.EventCapabilities) },
		NotifyAppStarted:        func() { e.plugs.NotifyObservers(plugin.EventAppStarted, "") },
		NotifyAppShutdown:       func() { e.plugs.NotifyObservers(plugin.EventAppShutdown, "") },
		AcquirePluginChangeLock: reg.Changes.Lock,
		ReleasePluginChangeLock: reg.Changes.Unlock,
		CloseEventsLocked:       ev.Close,
		StopObs:                 obs.Stop,
		ClosePlugins:            e.plugs.CloseAll,
		CloseContent:            cs.Close,
		RemoveRecvDir:           func() { _ = os.RemoveAll(e.recv.RecvDir()) },
		CloseStorage:            func() error { return errors.Join(obs.Close(), st.Close()) },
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
func (e *Engine) SetRuntimeState(ctx context.Context, state api.RuntimeState) error {
	return publicError(e.ctrl.SetRuntimeState(ctx, state))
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
func (e *Engine) RefreshConnections(ctx context.Context, deviceID string) ([]api.Device, error) {
	result, err := e.dev.RefreshConnections(ctx, deviceID)
	return result, publicError(err)
}

func (e *Engine) capsLocked() api.Capabilities {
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
		return State{}, fault.Retryable(fault.New(api.CodeUnavailable, "the history database failed"))
	}
	st := State{
		HistoryRevision: hrev,
		InstanceID:      api.InstanceID(e.instanceID),
		Revision:        e.ev.Revision(),
		Lifecycle:       e.rt.Phase(),
		Runtime:         e.rt.Mode(),
		Self:            api.Self{ID: api.DeviceID(e.ident.DeviceID()), Name: e.pol.SelfNameLocked()},
		Settings:        SettingsState{Revision: e.rt.SettingsRevision(), Value: Settings(e.pol.SettingsLocked())},
		Capabilities:    e.capsLocked(),
		Devices:         devs,
		Operations:      convertList(operations.ListOperationsOldest(e.ops, now), outOperation),
		Received:        e.recv.ReceivedLocked(now),
		ActiveApply:     e.clip.ActiveApplyLocked(),
	}
	if c := e.offers.CodeLocked(now); c.Code != "" {
		st.PairingCode = api.PairingCodeState{Active: true, ExpiresAtMs: c.Expires.UnixMilli()}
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
	return &Subscription{instanceID: api.InstanceID(e.instanceID), sub: sub}, nil
}

// Snapshot is the state this subscription continues from.
func (s *Subscription) Snapshot() State { return s.sub.Snapshot() }

// Next returns the next event. When the consumer fell behind it returns one
// resync_required error and the subscription ends: subscribe again and use the
// new Snapshot. After Close it returns io.EOF. One Next at a time.
func (s *Subscription) Next(ctx context.Context) (api.Event, error) {
	change, err := s.sub.Next(ctx)
	if err != nil {
		return api.Event{}, publicError(err)
	}
	return api.Event{
		InstanceID: s.instanceID,
		Revision:   change.Revision,
		AtMs:       change.AtMs,
		Kind:       change.Kind,
		Objects:    change.Objects,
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
func (e *Engine) SubmitContent(ctx context.Context, req api.SubmitRequest) (api.OperationID, error) {
	result, err := e.sub.SubmitContent(ctx, inSubmitRequest(req))
	return result, publicError(err)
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
func (e *Engine) GetCapabilities(ctx context.Context) (api.Capabilities, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (api.Capabilities, error) {
		e.rt.Lock()
		defer e.rt.Unlock()
		return e.capsLocked(), nil
	})
}

// UpdateHostCapabilities replaces the host's declaration, for example after
// the user grants a permission. It changes no trust and starts no clipboard
// access.
func (e *Engine) UpdateHostCapabilities(ctx context.Context, caps api.HostCapabilities) error {
	return publicError(e.pol.UpdateHostCapabilities(ctx, e.rt, caps, syncpolicy.UpdateHostHooks{
		EmitCancelledApply:    e.clip.EmitCancelledApply,
		InvalidateApplyLocked: e.clip.InvalidateApplyLocked,
		CommitCapabilities:    func() { e.ev.Publish(nil, api.EventCapabilities) },
	}))
}

// UpdateSettings replaces the settings as a whole after validating all of
// them; on any error nothing changes. A name change reaches other devices on
// their next connection, a limit change applies to transfers that start
// afterwards.
func (e *Engine) UpdateSettings(ctx context.Context, req UpdateSettingsRequest) (SettingsState, error) {
	value, revision, err := e.pol.UpdateSettings(ctx, e.rt, req.ExpectedRevision, syncpolicy.Settings(req.Value), syncpolicy.UpdateSettingsHooks{
		EmitCancelledApply:    e.clip.EmitCancelledApply,
		LockHistoryWriter:     e.hist.Writer.Lock,
		UnlockHistoryWriter:   e.hist.Writer.Unlock,
		BackendIDsLocked:      e.deliv.BackendIDsLocked,
		SetStorageLimit:       e.cs.SetLimit,
		StopLANOnPolicyLocked: e.deliv.StopLANOnPolicyChangeLocked,
		InvalidateApplyLocked: e.clip.InvalidateApplyLocked,
		CommitSettingsLocked:  func() { e.ev.Publish(nil, api.EventSettings, api.EventCapabilities) },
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
	return SettingsState{Revision: revision, Value: Settings(value)}, publicError(err)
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
