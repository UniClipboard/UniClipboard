// Package usecase assembles one running node. It coordinates processes that
// cross module boundaries and serializes commits with public state changes.
package usecase

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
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
	"github.com/uniclipboard/unic/engine/internal/plugins"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/receive"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/startuptrace"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// Node is one running node. All methods are safe for concurrent use.
type Node struct {
	instance ids.Instance
	opts     Options
	res      ResourcePolicy
	log      *slog.Logger

	lock            *lifecycle.Lock
	ident           *identity.Identity // unified device identity
	st              *store.Store
	obs             *observability.Service
	defName         string
	localDeviceInfo DeviceInfo
	// The Engine's baseline sync version is fixed for its lifetime.
	localSyncCompatibilityVersion uint32

	lifetime *lifecycle.Lifetime[Lifecycle, RuntimeState]

	candidates devices.Retries
	events     events.Stream[EventKind, ObjectRef]
	settings   Settings
	pol        *syncpolicy.Store
	host       HostCapabilities
	ops        requestIndex // submission and operation retention, guarded by lifetime.Lock
	dev        *devices.Service
	offers     *devices.Offers
	deliv      *delivery.Service
	sub        *submission.Service
	clip       *clipboard.Service
	recv       *receive.Service

	// Publication lock order: lifetime.Commits, hist.Visibility, hist.Writer, mu.
	cs   *content.Store
	hist *history.Records

	plugins plugins.Registry[syncBackend]
	enrich  enrichmentScheduler
}

// New validates opts, takes the data directory, opens the database and the
// device identity. It does not touch the network: Start does.
func New(ctx context.Context, opts Options) (*Node, error) {
	if ctx == nil {
		return nil, fault.New(fault.InvalidArgument, "nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, fault.Context(err)
	}
	launches, configErr := opts.prepare()
	if configErr != nil {
		return nil, configErr
	}
	lock, err := lifecycle.LockProfile(opts.DataDir)
	switch {
	case errors.Is(err, lifecycle.ErrDirectory):
		return nil, fault.New(fault.Unavailable, "cannot create the data directory")
	case errors.Is(err, lifecycle.ErrLocked):
		return nil, fault.New(fault.InUse, "the data directory is used by another instance")
	case err != nil:
		return nil, fault.New(fault.Unavailable, "cannot lock the data directory")
	}
	var st *store.Store
	// Until assembly succeeds, the opening scope owns both resources.
	defer func() {
		if lock != nil {
			if st != nil {
				_ = st.Close()
			}
			_ = lock.Release()
		}
	}()
	if err := content.ClearTransientInbox(opts.InboxDir); err != nil {
		return nil, fault.New(fault.Unavailable, "cannot clear temporary content")
	}

	endStore := startuptrace.Phase(ctx, "store_open")
	st, err = store.Open(filepath.Join(opts.DataDir, "unic.db"))
	endStore(err)
	if err != nil {
		return nil, fault.New(fault.Unavailable, "cannot open the database")
	}
	maxStored, histMax, storedFloor, historyErr := history.Capacity(st, opts.Resources.MaxStoredBytes, opts.History.MaxBytes)
	if historyErr != nil {
		return nil, historyErr
	}
	opts.Resources.MaxStoredBytes, opts.History.MaxBytes = maxStored, histMax
	endHistory := startuptrace.Phase(ctx, "history_open")
	instance := ids.Instance(ids.Hex(8))
	hist, expiredHistory, err := history.Open(opts.DataDir, string(instance), st, opts.History.MaxBytes)
	if err != nil {
		endHistory(err)
		return nil, fault.New(fault.Unavailable, "cannot prepare the history")
	}
	endHistory(nil)

	endIdentity := startuptrace.Phase(ctx, "identity_open")
	ident, err := devices.OpenIdentity(opts.DataDir, st)
	if errors.Is(err, devices.ErrIdentityMismatch) {
		failure := fault.New(fault.IdentityMismatch, "the device identity does not match this data directory")
		endIdentity(failure)
		return nil, failure
	} else if err != nil {
		endIdentity(err)
		return nil, fault.New(fault.Unavailable, "cannot open the device identity")
	}
	defName, err := devices.DefaultName(st, ident.DeviceID())
	endIdentity(err)
	if err != nil {
		return nil, fault.New(fault.Unavailable, "cannot read the device identity")
	}
	e := &Node{
		instance: instance, opts: opts, res: opts.Resources, log: opts.Logger,
		lock: lock, st: st, ident: ident, defName: defName,
		localDeviceInfo:               NormalizeDeviceInfo(opts.LocalDeviceInfo),
		localSyncCompatibilityVersion: SyncCompatibilityVersion,
		settings:                      opts.Settings,
		pol:                           &syncpolicy.Store{Settings: opts.Settings, Host: opts.HostCapabilities, DefName: defName, Resources: opts.Resources, MigrationMode: opts.MigrationMode},
		host:                          opts.HostCapabilities,
		ops: requestIndex{
			Instance:   instance,
			MaxResults: opts.Resources.MaxSubmissions, ResultTTL: opts.Resources.SubmissionTTL,
			MaxOperations: opts.Resources.MaxOperations, OperationTTL: opts.Resources.OperationTTL,
		},
		cs:   content.NewStore(instance, opts.InboxDir, content.NewBlobs(hist.Dir), &hist.Bytes, opts.Resources.MaxStoredBytes, storedFloor),
		hist: hist,
	}
	lock = nil // finalize owns the profile from here onward
	e.hist.AttachContent(e.cs)
	e.hist.Configure(history.Hooks{
		ResolveFileRef: opts.ResolveFileRef,
		MigrationMode:  opts.MigrationMode,
		OnChanged:      e.historyChanged,
		OnObserver:     e.notifyObservers,
		OnDeletedAudit: func(id string) {
			e.auditHistoryRemoval(e.sub.AuditHistoryTrace(e.auditGeneration(), HistoryID(id), nil), "")
		},
	})
	e.lifetime = lifecycle.New[Lifecycle, RuntimeState]()
	e.events.Configure(opts.Resources.MaxSubscriptions, opts.Resources.EventBuffer)
	e.cs.SetLimit(opts.Settings.Storage.MaxBytes)
	auditOpts := opts.Audit
	if opts.MigrationMode {
		auditOpts = &observability.AuditOptions{Disabled: true}
	}
	obs, aerr := observability.Open(observability.Config{
		DataDir:        opts.DataDir,
		Audit:          auditOpts,
		Logger:         opts.Logger,
		Diagnostics:    opts.Diagnostics,
		ProductEvents:  opts.ProductEvents,
		Tracer:         opts.Tracer,
		OnAuditChanged: func() { e.commit(EventAudit) },
	})
	if aerr != nil && e.log != nil {
		e.log.Warn("audit store unavailable; continuing without local audit log")
	}
	e.obs = obs
	e.auditExpiredHistory(e.auditGeneration(), expiredHistory)
	e.recv = receive.NewService(receive.ServiceConfig{
		Instance:               instance,
		Runtime:                e.lifetime,
		Events:                 &e.events,
		Ops:                    &e.ops,
		Policy:                 e.pol,
		Store:                  st,
		Identity:               ident,
		Content:                e.cs,
		History:                e.hist,
		Obs:                    obs,
		Logger:                 opts.Logger,
		DataDir:                opts.DataDir,
		InboxDir:               opts.InboxDir,
		StoreReceivedFile:      opts.StoreReceivedFile,
		StoreReceivedDirectory: opts.StoreReceivedDirectory,
		LANDirectDestination:   opts.LANDirectDestination,
		EvictHistory:           e.evictHistory,
		RecordHistoryEvictions: e.recordHistoryEvictions,
		EnqueueEnrichment:      e.enqueueCommitEnrichment,
		Introduce:              e.peerIntroduce,
		PairUsedBy:             e.pairUsedBy,
	})
	fleet := delivery.NewRelayFleet(delivery.RelayFleetConfig{
		Runtime:   e.lifetime,
		Policy:    e.pol,
		Store:     st,
		Identity:  ident,
		Logger:    opts.Logger,
		Auth:      opts.RelayAuth,
		Client:    opts.relayClient,
		Configure: opts.ConfigureRelayClient,
		Hooks: delivery.RelayFleetHooks{
			Receiver:        e.recv,
			WaitAssemblies:  e.recv.WaitAssemblies,
			CancelAssembly:  e.recv.CancelAssemblyForPeer,
			ResetBackoff:    e.recv.ResetReceiptsBackoff,
			PushProfiles:    func() { e.deliv.PushRelayProfiles() },
			OnDeviceChanged: e.deviceChanged,
		},
	})
	e.deliv = delivery.NewService(delivery.ServiceConfig{
		Runtime:           e.lifetime,
		Events:            &e.events,
		Ops:               &e.ops,
		Policy:            e.pol,
		Store:             st,
		Identity:          ident,
		Content:           e.cs,
		History:           e.hist,
		Obs:               obs,
		Logger:            opts.Logger,
		DataDir:           opts.DataDir,
		InboxDir:          opts.InboxDir,
		MigrationMode:     opts.MigrationMode,
		HasLANDestination: opts.LANDirectDestination != nil,
		LocalDeviceInfo:   e.localDeviceInfo,
		LocalCompat:       func() uint32 { return e.localSyncCompatibilityVersion },
		Inbound:           e.recv,
		Relay:             fleet,
	})
	e.recv.SetDelivery(e.deliv)
	e.dev = devices.NewService(st, ident, instance, func() uint32 { return e.localSyncCompatibilityVersion }, obs, e.lifetime.Mutex(), devices.Hooks{
		PeerLinks:          e.deliv.PeerLinkSnapshots,
		PeerConnected:      e.deliv.PeerConnected,
		HasLivePeerVersion: e.deliv.HasLivePeerVersion,
		RelayRouteReady:    e.deliv.Relay.RouteReady,
		SyncPeerStates:     e.deliv.SyncPeerStates,
		StopLANBinding:     e.deliv.StopLANBinding,
		StopLANPeer:        e.deliv.StopLANPeer,
		RevokeRelayPeer:    e.deliv.Relay.RevokePeer,
		RefreshLANDirect:   e.deliv.RefreshLANDirect,
		OnBindingRemovedLocked: func(b store.Binding) {
			if b.InstanceID == string(BackendTailcat) {
				e.recv.ForgetCatchupLocked(ids.Device(b.DeviceID))
			}
		},
		OnDeviceRevokedLocked: func(deviceID string) {
			e.clip.ForgetPeerLocked(deviceID)
			e.recv.ForgetCatchupLocked(ids.Device(deviceID))
		},
		OnDeviceChanged:    e.deviceChanged,
		OnCandidateChanged: e.candidatesChanged,
		OnChannelChanged:   e.channelChanged,
		ChannelBackend:     e.deliv.ChannelBackendInfo,
	})
	e.sub = submission.NewService(submission.ServiceConfig{
		Instance:               instance,
		Runtime:                e.lifetime,
		Events:                 &e.events,
		Ops:                    &e.ops,
		Policy:                 e.pol,
		Content:                e.cs,
		History:                e.hist,
		Devices:                e.dev,
		Delivery:               e.deliv,
		Plugins:                &e.plugins,
		Obs:                    obs,
		Logger:                 opts.Logger,
		NoPersistDefault:       opts.noPersistDefault,
		CueEnabled:             opts.CueEnabled,
		OnCueMatch:             opts.OnCueMatch,
		EvictHistory:           e.evictHistory,
		RecordHistoryEvictions: e.recordHistoryEvictions,
		EnqueueEnrichment:      e.enqueueCommitEnrichment,
	})
	e.clip = clipboard.NewService(clipboard.ServiceConfig{
		Instance:   instance,
		Runtime:    e.lifetime,
		Events:     &e.events,
		Policy:     e.pol,
		Store:      st,
		Content:    e.cs,
		History:    e.hist,
		Submission: e.sub,
		Obs:        obs,
		Logger:     opts.Logger,
		Receipts:   e.recv,
	})
	e.sub.SetSuppressEcho(e.clip.SuppressEcho)
	e.recv.SetSubmission(e.sub)
	e.recv.SetClipboard(e.clip)
	e.offers = devices.NewOffers(e.lifetime.Mutex(), opts.rendezvous, func() { e.commitLocked(EventPairingCode) })
	e.deliv.SetBackendsLocked(append([]syncBackend(nil), opts.extraBackends...))
	endPlugins := startuptrace.Phase(ctx, "plugins_load")
	if perr := e.loadPlugins(ctx, launches); perr != nil {
		endPlugins(perr)
		e.plugins.Chain.Drain() // An incomplete assembly has no shutdown event.
		_ = e.Close(context.WithoutCancel(ctx))
		return nil, perr
	}
	endPlugins(nil)
	e.obs.Start(string(e.instance), e.pluginSnapshotStrings)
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
		return nil, fault.New(fault.Unavailable, "cannot open default file cache")
	}
	e.deliv.SweepLAN()
	if !deferred {
		endCleanup := startuptrace.Phase(ctx, "startup_cleanup")
		e.cleanupHistory()
		e.cs.ReserveWithReclaim(0, e.evictHistory)
		e.cs.Cache.Reap()
		endCleanup(nil)
	}
	e.logf(slog.LevelInfo, "engine created")
	return e, nil
}

func (e *Node) logf(level slog.Level, msg string, args ...any) {
	if e.log != nil {
		switch msg {
		case "engine created":
			msg = "engine.created"
		case "engine started":
			msg = "engine.started"
		case "engine stopped":
			msg = "engine.stopped"
		case "engine closed":
			msg = "engine.closed"
		case "peer runtime generation unavailable":
			msg = "sync.runtime_generation_unavailable"
		default:
			msg = "pipeline.failed"
		}
		e.log.Log(context.Background(), level, msg, args...)
	}
}

// ---- gating ----

// needNetworkLocked reports why network work cannot happen now. Runtime.Lock must be held.
func (e *Node) needNetworkLocked() *fault.Error {
	if err := e.lifetime.NeedRunningLocked(); err != nil {
		return err
	}
	if !e.deliv.HasPeerProcsLocked() {
		return fault.New(fault.Unsupported, "no peer-to-peer backend is installed")
	}
	return nil
}

// needRunningLocked delegates to Runtime.
func (e *Node) needRunningLocked() *fault.Error {
	return e.lifetime.NeedRunningLocked()
}

// ---- lifecycle ----

// Start brings the engine up. Success means the local services are running,
// not that any other device is reachable.
func (e *Node) Start(ctx context.Context) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	if e.opts.MigrationMode {
		return fault.New(fault.InvalidState, "an offline migration session cannot start")
	}
	if err := e.lifetime.Acquire(ctx); err != nil {
		return fault.Context(err)
	}
	e.lifetime.Lock()
	sctx := e.lifetime.BeginStart(ctx)
	if sctx == nil {
		e.lifetime.Unlock()
		e.lifetime.Release()
		return fault.New(fault.InvalidState, "the engine was already started")
	}
	e.commitLocked(EventLifecycle)
	active := e.lifetime.Mode() == RuntimeActive
	e.lifetime.Unlock()
	var err error
	if active {
		err = e.startRun(sctx)
	}
	e.lifetime.Lock()
	if e.lifetime.FinishStart(err == nil) {
		e.commitLocked(EventLifecycle)
		e.hist.Schedule(e.sweepTick)
	} else if err == nil {
		err = fault.New(fault.Cancelled, "the engine was stopped while starting")
	}
	e.lifetime.Unlock()
	e.lifetime.Release()
	if err != nil {
		e.beginStop()
		failure := fault.As(err)
		e.logf(slog.LevelWarn, "start failed", "code", string(failure.Code))
		// Recovery continues in the background when ctx ran out or the start was
		// cancelled by Stop; otherwise wait (bounded) so the caller sees stopped.
		if failure.Code != fault.Cancelled && failure.Code != fault.Timeout {
			waitCtx, c := context.WithTimeout(ctx, 10*time.Second)
			defer c()
			select {
			case <-e.lifetime.Stopped():
			case <-waitCtx.Done():
			}
		}
		return failure
	}
	e.deliv.ReconcileLAN(false)
	e.notifyObservers(plugin.EventAppStarted, "")
	e.logf(slog.LevelInfo, "engine started")
	return nil
}

// startRun opens the run context and lets the backends bring the network up.
func (e *Node) startRun(ctx context.Context) error {
	e.lifetime.Lock()
	if e.lifetime.Stopping() || e.lifetime.Mode() != RuntimeActive {
		e.lifetime.Unlock()
		return fault.New(fault.InvalidState, "the engine cannot run now")
	}
	var generation uint64
	var generationErr error
	if e.deliv.SupportsRuntimeGenerationLocked() {
		generation, generationErr = lifecycle.AdvanceGeneration(ctx, e.st)
	}
	runCtx := e.lifetime.Activate(generation, e.settings.Sync.Enabled)
	e.lifetime.Unlock()
	if generationErr != nil {
		e.logf(slog.LevelWarn, "peer runtime generation unavailable")
	}
	e.enrich.start(runCtx)
	e.deliv.ReconcileLAN(false)
	e.deliv.SyncPeerStates()
	e.deliv.Relay.Reconcile()
	return nil
}

// stopRun holds exclusive control. Any prior activation has completed.
func (e *Node) stopRun() {
	e.lifetime.Lock()
	cancel := e.lifetime.Retire()
	e.clip.ResetEchoesLocked()
	e.deliv.StopAllLANLocked(false)
	e.lifetime.Unlock()
	if cancel != nil {
		cancel()
		e.lifetime.DrainCommits()
	}
	e.deliv.Relay.Stop()
	e.enrich.stop()
}

// beginStop commits to stopping. Teardown then runs to completion whatever the
// callers do.
func (e *Node) beginStop() {
	defer e.clip.EmitCancelledApply(context.Background())
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if !e.lifetime.BeginStop() {
		return
	}
	if e.lifetime.Phase() == LifecycleStopping {
		e.clip.InvalidateApplyLocked(false)
		go e.teardown()
	}
	e.commitLocked(EventLifecycle)
}

func (e *Node) teardown() {
	// Startup and suspension release control only after their final publication.
	_ = e.lifetime.Acquire(context.Background())
	e.stopRun()
	e.lifetime.Release()
	e.lifetime.Workers.Wait()
	e.lifetime.Lock()
	e.offers.StopTimerLocked()
	e.recv.StopInboxLocked()
	e.hist.StopSweep()
	e.lifetime.Unlock()
	e.deliv.SyncPeerStates() // backends drop their sessions; the plugins close with the engine
	e.lifetime.Lock()
	e.lifetime.FinishStop()
	e.commitLocked(EventLifecycle)
	e.lifetime.Unlock()
	e.logf(slog.LevelInfo, "engine stopped")
}

// Stop shuts the network down and waits until nothing is running. Once Stop
// has begun it always runs to completion; if ctx ends first the engine stays
// in stopping and a later call can wait again. The database stays open, so
// queries still work. Stop is idempotent.
func (e *Node) Stop(ctx context.Context) error {
	if ctx == nil {
		return fault.New(fault.InvalidArgument, "nil context")
	}
	e.beginStop()
	select {
	case <-e.lifetime.Stopped():
		return nil
	case <-ctx.Done():
		return fault.Context(ctx.Err())
	}
}

// Close stops the engine and releases the database, the data directory lock
// and every subscription. Calls made after Close has begun fail with closed.
// Close is idempotent; if ctx ends first, call it again to keep waiting.
// Every completed wait reports the same storage and lock release result.
func (e *Node) Close(ctx context.Context) error {
	if ctx == nil {
		return fault.New(fault.InvalidArgument, "nil context")
	}
	if e.lifetime.BeginClose() {
		e.beginStop()
		go e.finalize()
	}
	failure, err := e.lifetime.WaitClosed(ctx)
	if err != nil {
		return fault.Context(err)
	}
	if failure != "" {
		return fault.New(fault.Unavailable, failure)
	}
	return nil
}

func (e *Node) finalize() {
	<-e.lifetime.Stopped()
	e.notifyObservers(plugin.EventAppShutdown, "") // delivered while observers are drained below
	e.lifetime.DrainCalls()                        // pairing may still need the plugin change lock
	e.plugins.Changes.Lock()
	defer e.plugins.Changes.Unlock()
	e.lifetime.Lock()
	e.events.Close()
	e.lifetime.MarkClosed()
	e.recv.ClearInboxLocked() // the content store drains their references
	e.hist.StopSweep()
	e.lifetime.Unlock()
	e.obs.Stop()
	e.plugins.Close(context.Background(), prepareCloseBackend)
	e.cs.Close()
	_ = os.RemoveAll(e.recv.RecvDir())
	storageErr := errors.Join(e.obs.Close(), e.st.Close())
	e.lifetime.Lock()
	closed := e.plugins.Ordered
	e.plugins.Ordered, e.plugins.Index = nil, nil
	e.lifetime.Unlock()
	lockErr := errors.Join(closed.ReleaseDirs(), e.lock.Release())
	if storageErr == nil && lockErr == nil {
		e.logf(slog.LevelInfo, "engine closed")
	}
	e.lifetime.FinishClose(storageErr, lockErr)
}

// SetRuntimeState tells the engine whether the host lets it use the network.
// Suspended closes all sessions and fails transfers in flight; active listens
// and reconnects again. It does not grant OS permissions and is unrelated to
// the sync.enabled setting, which keeps connections up.
func (e *Node) SetRuntimeState(ctx context.Context, state RuntimeState) error {
	defer e.clip.EmitCancelledApply(ctx)
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	if state != RuntimeActive && state != RuntimeSuspended {
		return fault.New(fault.InvalidArgument, "unknown runtime state")
	}
	if err := e.lifetime.Acquire(ctx); err != nil {
		return fault.Context(err)
	}
	defer e.lifetime.Release()
	e.lifetime.Lock()
	if !e.lifetime.SetMode(state) {
		e.lifetime.Unlock()
		return nil
	}
	if state == RuntimeSuspended {
		e.clip.InvalidateApplyLocked(false)
		e.clip.ResetObservationsLocked() // content copied while suspended is not sent on resume
		e.recv.DeferCatchupApplicationsLocked()
	}
	e.commitLocked(EventRuntime, EventCapabilities)
	running := e.lifetime.Phase() == LifecycleRunning
	e.lifetime.Unlock()
	if !running {
		e.deliv.SyncPeerStates() // Start applies the rest
		return nil
	}
	if state == RuntimeSuspended {
		e.stopRun()
		e.deliv.SyncPeerStates() // suspended backends must drop their sessions before this returns
		return nil
	}
	err := asErrorOrNil(e.startRun(ctx))
	e.deliv.SyncPeerStates()
	return err
}

func asErrorOrNil(err error) error {
	if err == nil {
		return nil
	}
	return fault.As(err)
}

// NotifyNetworkChanged tells the engine the host's network changed. It
// triggers a fresh look (resetting backoff for disconnected peers and running
// bounded liveness/warmup probes on live peer sessions): it does not mean the
// network works. A subsequent authenticated session can query for catch-up.
func (e *Node) NotifyNetworkChanged(ctx context.Context) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	e.lifetime.Lock()
	err := e.needNetworkLocked()
	e.lifetime.Unlock()
	if err != nil {
		return err
	}
	e.lifetime.Lock()
	e.lifetime.BumpNetworkGeneration()
	e.lifetime.Unlock()
	e.deliv.ReconcileLAN(true)
	e.deliv.SyncPeerStates()
	return nil
}

const refreshConnectionsTimeout = 8 * time.Second

// RefreshConnections explicitly checks peer sessions (measuring RTT and
// transport path where supported, tearing down half-open links, and resetting
// backoff for disconnected targets). Empty deviceID refreshes all trusted
// devices; a non-empty deviceID targets only that device.
func (e *Node) RefreshConnections(ctx context.Context, deviceID string) ([]Device, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	e.lifetime.Lock()
	err := e.needNetworkLocked()
	e.lifetime.Unlock()
	if err != nil {
		return nil, err
	}
	var targetIDs []string
	if deviceID != "" {
		d, derr := e.st.Device(deviceID)
		if derr != nil || d.Trust == store.TrustRevoked {
			if derr == nil {
				derr = store.ErrDeviceNotFound
			}
			return nil, devices.StoreError(derr)
		}
		targetIDs = []string{deviceID}
	}
	pctx, cancel := context.WithTimeout(ctx, refreshConnectionsTimeout)
	defer cancel()
	needNetGen := false
	var wg sync.WaitGroup
	for _, pb := range e.deliv.PeerProcs() {
		wg.Go(func() {
			_, supported, _ := pb.ProbePeers(pctx, targetIDs)
			if !supported {
				e.lifetime.Lock()
				needNetGen = true
				e.lifetime.Unlock()
			}
		})
	}
	wg.Wait()
	if needNetGen {
		e.lifetime.Lock()
		e.lifetime.BumpNetworkGeneration()
		e.lifetime.Unlock()
		e.deliv.SyncPeerStates()
	}
	out, derr := e.dev.ListDevices()
	if derr != nil {
		return nil, derr
	}
	if deviceID != "" {
		e.deviceChanged(deviceID)
	} else {
		for _, d := range out {
			e.deviceChanged(d.ID)
		}
	}
	return out, nil
}

func (e *Node) deviceChanged(id string) {
	e.lifetime.Lock()
	e.commitObjsLocked([]ObjectRef{{Type: "device", ID: id}}, EventDevices)
	e.lifetime.Unlock()
}

func (e *Node) candidatesChanged(id string) {
	e.lifetime.Lock()
	e.commitObjsLocked([]ObjectRef{{Type: "candidate", ID: id}}, EventDevices)
	e.lifetime.Unlock()
}

func (e *Node) channelChanged(id string) {
	e.lifetime.Lock()
	e.commitObjsLocked([]ObjectRef{{Type: "channel", ID: id}}, EventDevices)
	e.lifetime.Unlock()
}
