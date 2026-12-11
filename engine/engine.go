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
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/rendezvous"
	"github.com/uniclipboard/unic/internal/startuptrace"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// Engine is one running node. All methods are safe for concurrent use.
type Engine struct {
	directoryProbe directoryProbe
	instance       InstanceID
	opts           Options
	res            ResourcePolicy
	storageLimit   atomic.Int64
	storageFloor   int64 // imported history capacity, preserved across startup
	log            *slog.Logger

	lock              *dirLock
	ident             *identity.Identity // unified device identity
	st                *store.Store
	audit             *audit.Recorder
	perf              *pluginPerfTracker
	auditLastNotifyMs atomic.Int64
	instLocks         map[PluginID]*dirLock // runtime.lock of each backend instance
	defName           string
	localDeviceInfo   DeviceInfo

	use           sync.RWMutex  // held (read) by every call; Close takes it to free the store
	ctl           chan struct{} // serializes suspend/resume
	pluginStartMu sync.Mutex    // serializes runtime plugin activation

	// Published under mu, read by the session authority without taking mu
	// while it holds its own lock. Zero means inactive or v1 fallback.
	runtimeGeneration atomic.Uint64

	mu                  sync.Mutex // guards everything below
	life                Lifecycle
	closing             bool
	closeBegun          bool
	stopReq             bool
	runtime             RuntimeState
	netGen              uint64 // bumped by NotifyNetworkChanged; guarded by mu
	netUp               bool   // the engine runs and the host allows the network; backends see "active" only then
	peerProcs           []*peerProcBackend
	peerStateDirty      bool                 // callback-triggered state refresh is pending; guarded by mu
	peerStateRefreshing bool                 // at most one refresh worker; guarded by mu
	candRetry           map[string]*candWait // retry timing of requested candidates; guarded by mu
	rev                 uint64
	settings            SettingsState
	host                HostCapabilities
	subs                map[*Subscription]struct{}
	ops                 opTable
	code                codeTimer
	tix                 *liveTicket // the pairing ticket on offer
	rvDefault           *rendezvous.Client
	rvCache             *rendezvous.Client

	startCancel context.CancelFunc
	startDone   chan struct{} // closed when Start has fully returned
	runCtx      context.Context
	runCancel   context.CancelFunc
	runDone     chan struct{}
	sendCtx     context.Context // bounds transfers; cancelled while sync.enabled is off
	sendCancel  context.CancelFunc
	opWG        sync.WaitGroup
	// commitGate orders commits against Stop/suspend: a commit holds it shared
	// from its last context check to the end of persist+dispatch; stopRun
	// cancels, then takes it exclusively, so nothing commits after it returns.
	commitGate sync.RWMutex

	stopped      chan struct{} // closed when teardown is complete
	closedCh     chan struct{} // publishes closeFailure when finalization finishes
	closeFailure string        // written once before closedCh is closed

	cs                 *contentStore
	cache              *fileCache
	hist               *history
	syncBackends       []syncBackend
	hedgeReceives      map[hedgeIdentity]*hedgeReceive
	onlineRelaySends   int                         // guarded by mu
	dedupInflight      map[store.DedupKey]struct{} // receives being read right now; guarded by mu
	catchupInFlight    map[catchupReceiveKey]struct{}
	catchupPending     map[DeviceID]catchupPending
	receiveGeneration  uint64                 // advances when another receipt can take precedence over a catch-up
	syncMu             sync.Mutex             // orders writes of a record's sync summary
	recv               []*receipt             // the received list, oldest first
	clipboardEcho      []clipboardEchoReceipt // recent paired peer fingerprints, oldest first
	recvReserved       int                    // list slots set aside for receives being stored; guarded by mu
	recvTimer          *time.Timer
	histTimer          *time.Timer // next expiry sweep; guarded by mu
	obsMu              sync.Mutex  // serializes observation and application
	obs                observation
	ticket             *applyTicket
	lastApply          applyDone
	lastAutoAppliedSeq map[DeviceID]uint64 // per-peer successful automatic application, guarded by mu

	processors      []*pipelineProcessor // private adapters, fixed before Start
	actions         []*pipelineAction    // header guarded by mu; published elements are immutable
	enrichers       []*pipelineEnricher
	enrich          *enrichmentScheduler
	relay           *relayCoordinator
	observers       []*pipelineObserver // likewise
	pluginInstances map[PluginID]plugin.Plugin
	plugins         []plugin.Plugin // closed with the engine
	submissions     map[RequestID]*submissionEntry
}

// New validates opts, takes the data directory, opens the database and the
// device identity. It does not touch the network: Start does.
func New(ctx context.Context, opts Options) (*Engine, error) {
	if ctx == nil {
		return nil, newErr(CodeInvalidArgument, "nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, ctxErr(err)
	}
	if opts.DataDir == "" {
		return nil, newErr(CodeInvalidArgument, "DataDir is required")
	}
	if reflect.DeepEqual(opts.Settings, Settings{}) {
		opts.Settings = DefaultSettings()
	}
	if err := opts.Settings.validate(); err != nil {
		return nil, err
	}
	if opts.Settings.Storage.MaxBytes == 0 {
		opts.Settings.Storage.MaxBytes = DefaultStorageMaxBytes
	}
	luaIn, lerr := luaInstances(opts.LuaPlugins)
	if lerr != nil {
		return nil, lerr
	}
	opts.Plugins = append(slices.Clone(opts.Plugins), luaIn...)
	if len(opts.PluginOrder) != 0 {
		position := func(in PluginInstance) int { return slices.Index(opts.PluginOrder, in.instanceID()) }
		slices.SortStableFunc(opts.Plugins, func(a, b PluginInstance) int { return position(a) - position(b) })
	}

	var backendIDs []PluginID
	for _, b := range opts.extraBackends {
		backendIDs = append(backendIDs, b.ID())
	}
	for _, in := range opts.Plugins {
		var sp plugin.Spec
		switch {
		case in.Plugin != nil:
			sp = in.Plugin.Spec()
		case in.Process != nil:
			sp = in.Process.Spec
		}
		if !in.Disabled && slices.Contains(sp.Capabilities, plugin.CapSyncBackend) {
			backendIDs = append(backendIDs, PluginID(in.instanceID()))
		}
	}
	pol, perr := normalizePolicies(opts.Settings, backendIDs)
	if perr != nil {
		return nil, perr
	}
	opts.Settings = pol
	res, rerr := opts.Resources.withDefaults()
	if rerr != nil {
		return nil, rerr
	}
	if res.MaxStoredBytes < opts.Settings.Limits.MaxTotalBytes {
		return nil, newErr(CodeInvalidArgument, "MaxStoredBytes must hold limits.max_total_bytes")
	}
	host, herr := normalizeHost(opts.HostCapabilities)
	if herr != nil {
		return nil, herr
	}
	opts.Resources = res
	if opts.InboxDir == "" {
		opts.InboxDir = filepath.Join(opts.DataDir, "inbox")
	}
	if abs, err := filepath.Abs(opts.InboxDir); err == nil {
		opts.InboxDir = abs
	}
	if err := os.MkdirAll(opts.DataDir, 0o700); err != nil {
		return nil, newErr(CodeUnavailable, "cannot create the data directory")
	}
	lock, err := lockDir(filepath.Join(opts.DataDir, "unic.lock"))
	if errors.Is(err, errLocked) {
		return nil, newErr(CodeInUse, "the data directory is used by another instance")
	} else if err != nil {
		return nil, newErr(CodeUnavailable, "cannot lock the data directory")
	}
	fail := func(e *Error) error {
		_ = lock.release()
		return e
	}
	if err := clearTransientInbox(opts.InboxDir); err != nil {
		return nil, fail(newErr(CodeUnavailable, "cannot clear temporary content"))
	}

	endStore := startuptrace.Phase(ctx, "store_open")
	st, err := store.Open(filepath.Join(opts.DataDir, "unic.db"))
	endStore(err)
	if err != nil {
		return nil, fail(newErr(CodeUnavailable, "cannot open the database"))
	}
	closeAll := func(e *Error) error {
		_ = st.Close()
		return fail(e)
	}

	_, bytesFloor, storedFloor, floorErr := st.HistoryImportLimits()
	if floorErr != nil {
		return nil, closeAll(newErr(CodeUnavailable, "cannot read history capacity"))
	}
	if storedFloor > 0 {
		res.MaxStoredBytes = max(res.MaxStoredBytes, storedFloor)
		opts.Resources = res
		base, baseErr := opts.History.withDefaults(res.MaxStoredBytes)
		if baseErr != nil {
			return nil, closeAll(baseErr)
		}
		opts.History.MaxBytes = max(base.MaxBytes, bytesFloor)
	}
	hopts, herr2 := opts.History.withDefaults(res.MaxStoredBytes)
	if herr2 != nil {
		return nil, closeAll(herr2)
	}
	opts.History = hopts
	endHistory := startuptrace.Phase(ctx, "history_open")
	hist, err := openHistory(opts.DataDir, st, hopts)
	if err != nil {
		endHistory(err)
		return nil, closeAll(newErr(CodeUnavailable, "cannot prepare the history"))
	}
	hist.cleanup = opts.Settings.History
	expiredHistory := hist.sweep(st)                   // expired records go before anyone can ask for them
	_, _ = st.InterruptPending(time.Now().UnixMilli()) // unfinished sends are not resumed
	endHistory(nil)

	endIdentity := startuptrace.Phase(ctx, "identity_open")
	ident, err := openDeviceIdentity(opts.DataDir, st)
	if errors.Is(err, errIdentityMismatch) {
		endIdentity(newErr(CodeIdentityMismatch, "the device identity does not match this data directory"))
		return nil, closeAll(newErr(CodeIdentityMismatch, "the device identity does not match this data directory"))
	} else if err != nil {
		endIdentity(err)
		return nil, closeAll(newErr(CodeUnavailable, "cannot open the device identity"))
	}
	defName, err := defaultName(st, ident.DeviceID())
	endIdentity(err)
	if err != nil {
		return nil, closeAll(newErr(CodeUnavailable, "cannot read the device identity"))
	}
	e := &Engine{
		instance: InstanceID(randHex(8)), opts: opts, res: res, storageFloor: storedFloor, log: opts.Logger,
		lock: lock, st: st, ident: ident, defName: defName,
		localDeviceInfo: NormalizeDeviceInfo(opts.LocalDeviceInfo),
		ctl:             make(chan struct{}, 1),
		life:            LifecycleCreated,
		runtime:         RuntimeActive,
		settings:        SettingsState{Revision: 1, Value: opts.Settings},
		host:            host,
		subs:            map[*Subscription]struct{}{},
		ops:             newOpTable(),
		stopped:         make(chan struct{}), closedCh: make(chan struct{}),
		cs:            newContentStore(),
		dedupInflight: map[store.DedupKey]struct{}{},
		hist:          hist,
	}
	e.storageLimit.Store(opts.Settings.Storage.MaxBytes)
	e.relay = newRelayCoordinator(e)
	e.enrich = newEnrichmentScheduler(e)
	if !opts.MigrationMode {
		if rec, aerr := openEngineAudit(opts.DataDir, opts.Audit, e.notifyAuditChanged); aerr != nil {
			if e.log != nil {
				e.log.Warn("audit store unavailable; continuing without local audit log")
			}
		} else {
			e.audit = rec
			e.auditExpiredHistory(e.auditGeneration(), expiredHistory)
		}
	}
	rv := opts.rendezvous
	if rv == nil {
		rv = rendezvous.NewWithURL("") // the production service; settings.RendezvousURL overrides it, the environment does not
	}
	e.rvDefault = rv
	e.syncBackends = append(e.syncBackends, opts.extraBackends...)
	e.perf = newPluginPerfTracker()
	endPlugins := startuptrace.Phase(ctx, "plugins_load")
	if perr := e.loadPlugins(ctx, opts.Plugins); perr != nil {
		endPlugins(perr)
		_ = e.Close(context.WithoutCancel(ctx))
		return nil, perr
	}
	endPlugins(nil)
	e.perf.start(e)
	cacheDir := opts.CacheDir
	if cacheDir == "" {
		cacheDir = filepath.Join(opts.DataDir, "inbox", "file-cache")
	}
	endCache := startuptrace.Phase(ctx, "cache_open")
	cache, cacheErr := openFileCache(cacheDir, st)
	endCache(cacheErr)
	if cacheErr != nil {
		_ = e.Close(context.WithoutCancel(ctx))
		return nil, newErr(CodeUnavailable, "cannot open default file cache")
	}
	e.cache, e.cs.cache = cache, cache
	e.sweepLAN()
	if opts.DeferFileCleanup || opts.MigrationMode {
		cache.deferStartup = true
		for id := range cache.files {
			cache.startupHeld[id] = true
		}
	} else {
		endCleanup := startuptrace.Phase(ctx, "startup_cleanup")
		e.cleanupHistory()
		e.reserveStored(0, false)
		e.reapCachedFiles()
		endCleanup(nil)
	}
	e.logf(slog.LevelInfo, "engine created")
	return e, nil
}

func (e *Engine) logf(level slog.Level, msg string, args ...any) {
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

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// defaultName is chosen once and kept, so that the name other devices see does
// not change when the host name does.
func defaultName(st *store.Store, id string) (string, error) {
	if b, err := st.Meta("device.default_name"); err != nil {
		return "", err
	} else if b != nil {
		return string(b), nil
	}
	name, _ := os.Hostname()
	if name == "" || len(name) > 64 {
		name = "device-" + id[:6]
	}
	return name, st.SetMeta("device.default_name", []byte(name))
}

// ---- gating ----

// enter admits a call unless the engine is closing; the returned function must
// be called when the call ends.
func (e *Engine) enter(ctx context.Context) (func(), *Error) {
	if ctx == nil {
		return nil, newErr(CodeInvalidArgument, "nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, ctxErr(err)
	}
	e.use.RLock()
	e.mu.Lock()
	closing := e.closing
	e.mu.Unlock()
	if closing {
		e.use.RUnlock()
		return nil, errClosed
	}
	return e.use.RUnlock, nil
}

// needNetwork reports why network work cannot happen now. e.mu must be held.
func (e *Engine) needNetworkLocked() *Error {
	if err := e.needRunningLocked(); err != nil {
		return err
	}
	if len(e.peerProcs) == 0 {
		return newErr(CodeUnsupported, "no peer-to-peer backend is installed")
	}
	return nil
}

// needRunningLocked is needNetworkLocked without the backend requirement: the
// content paths use it, because a local-only engine still commits clips.
func (e *Engine) needRunningLocked() *Error {
	if e.life != LifecycleRunning {
		return newErr(CodeInvalidState, "the engine is not running")
	}
	if e.runtime == RuntimeSuspended {
		return newErr(CodeSuspended, "the host suspended networking")
	}
	return nil
}

// ---- lifecycle ----

// Start brings the engine up. Success means the local services are running,
// not that any other device is reachable.
func (e *Engine) Start(ctx context.Context) error {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	if e.opts.MigrationMode {
		return newErr(CodeInvalidState, "an offline migration session cannot start")
	}

	e.mu.Lock()
	if e.life != LifecycleCreated {
		e.mu.Unlock()
		return newErr(CodeInvalidState, "the engine was already started")
	}
	sctx, scancel := context.WithCancel(ctx)
	startDone := make(chan struct{})
	e.life, e.startCancel, e.startDone = LifecycleStarting, scancel, startDone
	e.commitLocked(EventLifecycle)
	active := e.runtime == RuntimeActive
	e.mu.Unlock()
	defer scancel()

	var err error
	if active {
		err = e.startRun(sctx)
	}
	if err == nil {
		e.mu.Lock()
		if e.stopReq {
			err = newErr(CodeCancelled, "the engine was stopped while starting")
		} else {
			e.life = LifecycleRunning
			e.commitLocked(EventLifecycle)
			e.scheduleHistorySweepLocked()
		}
		e.mu.Unlock()
	}
	close(startDone) // teardown may now proceed
	if err != nil {
		e.beginStop()
		e.logf(slog.LevelWarn, "start failed", "code", string(asError(err).Code))
		// Recovery continues in the background when ctx ran out or the start was
		// cancelled by Stop; otherwise wait (bounded) so the caller sees stopped.
		if asError(err).Code != CodeCancelled && asError(err).Code != CodeTimeout {
			waitCtx, c := context.WithTimeout(ctx, 10*time.Second)
			defer c()
			select {
			case <-e.stopped:
			case <-waitCtx.Done():
			}
		}
		return asError(err)
	}
	e.reconcileLAN(false)
	e.notifyObservers(plugin.EventAppStarted, "")
	e.logf(slog.LevelInfo, "engine started")
	return nil
}

// startRun opens the run context and lets the backends bring the network up.
func (e *Engine) startRun(ctx context.Context) error {
	e.mu.Lock()
	prev := e.runDone
	e.mu.Unlock()
	if prev != nil {
		select {
		case <-prev:
		case <-ctx.Done():
			return ctxErr(ctx.Err())
		}
	}
	e.mu.Lock()
	if e.stopReq || e.runtime != RuntimeActive {
		e.mu.Unlock()
		return newErr(CodeInvalidState, "the engine cannot run now")
	}
	var generation uint64
	var generationErr error
	if slices.ContainsFunc(e.peerProcs, func(b *peerProcBackend) bool { return b.supportsRuntimeGeneration }) {
		generation, generationErr = advancePeerRuntimeGeneration(ctx, e.st)
	}
	rctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	e.runCtx, e.runCancel, e.runDone = rctx, cancel, done
	e.resetSendCtxLocked()
	e.runtimeGeneration.Store(generation)
	e.netUp = true
	runCtx := e.runCtx
	e.mu.Unlock()
	if generationErr != nil {
		e.logf(slog.LevelWarn, "peer runtime generation unavailable")
	}
	e.enrich.start(runCtx)
	close(done) // the backends own their goroutines; the run context only bounds engine work
	e.reconcileLAN(false)
	e.syncPeerStates()
	e.relay.reconcile()
	return nil
}

// advancePeerRuntimeGeneration runs under the exclusive data-directory lock
// and Engine.mu. A generation is used only after the new value is stored.
func advancePeerRuntimeGeneration(ctx context.Context, st *store.Store) (uint64, error) {
	const key = "identity.runtime_generation"
	raw, err := st.Meta(key)
	if err != nil {
		return 0, err
	}
	generation := uint64(1)
	if raw != nil {
		if len(raw) != 8 {
			return 0, errors.New("invalid stored runtime generation")
		}
		generation = binary.BigEndian.Uint64(raw)
		if generation == 0 {
			return 0, errors.New("invalid stored runtime generation")
		}
		generation++
		if generation == 0 {
			return 0, errors.New("runtime generation exhausted")
		}
	}
	if err := st.SetMetaDurable(ctx, key, binary.BigEndian.AppendUint64(nil, generation)); err != nil {
		return 0, err
	}
	return generation, nil
}

// stopRun stops the session layer and waits for it.
func (e *Engine) stopRun(ctx context.Context) error {
	e.mu.Lock()
	cancel, done := e.runCancel, e.runDone
	e.runCancel = nil
	e.runtimeGeneration.Store(0)
	e.netUp = false
	e.clipboardEcho = nil
	for _, b := range e.peerProcs {
		if b.lan != nil {
			b.lan.stop(false)
		}
	}
	e.mu.Unlock()
	if cancel != nil {
		cancel()
		e.commitGate.Lock()   // drain commits that passed their last check
		e.commitGate.Unlock() //nolint:staticcheck // SA2001: taking and dropping the lock is the barrier
	}
	if e.relay != nil {
		e.relay.stop()
	}
	if e.enrich != nil {
		e.enrich.stop()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctxErr(ctx.Err())
		}
	}
	return nil
}

// beginStop commits to stopping. Teardown then runs to completion whatever the
// callers do.
func (e *Engine) beginStop() {
	defer e.emitCancelledApply(context.Background())
	e.mu.Lock()
	defer e.mu.Unlock()
	switch e.life {
	case LifecycleCreated:
		e.life = LifecycleStopped
		e.stopReq = true
		e.commitLocked(EventLifecycle)
		close(e.stopped)
	case LifecycleStarting, LifecycleRunning:
		e.life = LifecycleStopping
		e.stopReq = true
		e.killTicketLocked()
		e.commitLocked(EventLifecycle)
		go e.teardown()
	}
}

func (e *Engine) teardown() {
	e.mu.Lock()
	if e.startCancel != nil {
		e.startCancel()
	}
	startDone := e.startDone
	e.mu.Unlock()
	if startDone != nil {
		<-startDone // Start may be inside the transport
	}
	_ = e.stopRun(context.Background())
	e.opWG.Wait()
	e.mu.Lock()
	e.code.stop()
	if e.recvTimer != nil {
		e.recvTimer.Stop()
	}
	if e.histTimer != nil {
		e.histTimer.Stop()
	}
	e.mu.Unlock()
	e.syncPeerStates() // backends drop their sessions; the plugins close with the engine
	e.mu.Lock()
	e.life = LifecycleStopped
	e.commitLocked(EventLifecycle)
	close(e.stopped)
	e.mu.Unlock()
	e.logf(slog.LevelInfo, "engine stopped")
}

// Stop shuts the network down and waits until nothing is running. Once Stop
// has begun it always runs to completion; if ctx ends first the engine stays
// in stopping and a later call can wait again. The database stays open, so
// queries still work. Stop is idempotent.
func (e *Engine) Stop(ctx context.Context) error {
	if ctx == nil {
		return newErr(CodeInvalidArgument, "nil context")
	}
	e.beginStop()
	select {
	case <-e.stopped:
		return nil
	case <-ctx.Done():
		return ctxErr(ctx.Err())
	}
}

// Close stops the engine and releases the database, the data directory lock
// and every subscription. Calls made after Close has begun fail with closed.
// Close is idempotent; if ctx ends first, call it again to keep waiting.
// Every completed wait reports the same storage and lock release result.
func (e *Engine) Close(ctx context.Context) error {
	if ctx == nil {
		return newErr(CodeInvalidArgument, "nil context")
	}
	e.mu.Lock()
	e.closing = true
	first := !e.closeBegun
	e.closeBegun = true
	e.mu.Unlock()
	if first {
		e.beginStop()
		go e.finalize()
	}
	select {
	case <-e.closedCh:
		if e.closeFailure != "" {
			return newErr(CodeUnavailable, e.closeFailure)
		}
		return nil
	case <-ctx.Done():
		return ctxErr(ctx.Err())
	}
}

func (e *Engine) finalize() {
	<-e.stopped
	// An activation may enter the Engine again through the host's configuration
	// callback. Let it finish before acquiring the exclusive use lock.
	e.pluginStartMu.Lock()
	defer e.pluginStartMu.Unlock()
	e.notifyObservers(plugin.EventAppShutdown, "") // delivered while observers are drained below
	e.use.Lock()                                   // in-flight calls finish before the store goes away
	e.mu.Lock()
	subs := make([]*Subscription, 0, len(e.subs))
	for s := range e.subs {
		subs = append(subs, s)
	}
	e.subs = map[*Subscription]struct{}{}
	e.life = LifecycleClosed
	e.recv = nil // their content goes with dropContent
	if e.recvTimer != nil {
		e.recvTimer.Stop()
	}
	if e.histTimer != nil {
		e.histTimer.Stop()
	}
	e.mu.Unlock()
	for _, s := range subs {
		s.finish()
	}
	if e.perf != nil {
		e.perf.stop(e)
	}
	e.closePlugins(context.Background())
	e.dropContent()
	if e.cache != nil {
		_ = e.cache.root.Close()
	}
	_ = os.RemoveAll(e.recvDir())
	storageErr := errors.Join(e.audit.Close(), e.st.Close())
	var lockErr error
	for _, l := range e.instLocks {
		lockErr = errors.Join(lockErr, l.release())
	}
	lockErr = errors.Join(lockErr, e.lock.release())
	e.use.Unlock()
	switch {
	case storageErr != nil && lockErr != nil:
		e.closeFailure = "cannot confirm engine storage closure and lock release"
	case storageErr != nil:
		e.closeFailure = "cannot confirm engine storage closure"
	case lockErr != nil:
		e.closeFailure = "cannot confirm engine lock release"
	default:
		e.logf(slog.LevelInfo, "engine closed")
	}
	close(e.closedCh)
}

// SetRuntimeState tells the engine whether the host lets it use the network.
// Suspended closes all sessions and fails transfers in flight; active listens
// and reconnects again. It does not grant OS permissions and is unrelated to
// the sync.enabled setting, which keeps connections up.
func (e *Engine) SetRuntimeState(ctx context.Context, state RuntimeState) error {
	defer e.emitCancelledApply(ctx)
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	if state != RuntimeActive && state != RuntimeSuspended {
		return newErr(CodeInvalidArgument, "unknown runtime state")
	}
	select {
	case e.ctl <- struct{}{}:
		defer func() { <-e.ctl }()
	case <-ctx.Done():
		return ctxErr(ctx.Err())
	}
	e.mu.Lock()
	if e.runtime == state {
		e.mu.Unlock()
		return nil
	}
	e.runtime = state
	if state == RuntimeSuspended {
		e.killTicketLocked()
		e.obs = observation{} // content copied while suspended is not sent on resume
	}
	e.commitLocked(EventRuntime, EventCapabilities)
	running := e.life == LifecycleRunning
	e.mu.Unlock()
	if !running {
		e.syncPeerStates() // Start applies the rest
		return nil
	}
	if state == RuntimeSuspended {
		err := asErrorOrNil(e.stopRun(ctx))
		e.syncPeerStates() // suspended backends must drop their sessions before this returns
		return err
	}
	err := asErrorOrNil(e.startRun(ctx))
	e.syncPeerStates()
	return err
}

func asErrorOrNil(err error) error {
	if err == nil {
		return nil
	}
	return asError(err)
}

// NotifyNetworkChanged tells the engine the host's network changed. It
// triggers a fresh look (resetting backoff for disconnected peers and running
// bounded liveness/warmup probes on live peer sessions): it does not mean the
// network works. A subsequent authenticated session can query for catch-up.
func (e *Engine) NotifyNetworkChanged(ctx context.Context) error {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	e.mu.Lock()
	err := e.needNetworkLocked()
	e.mu.Unlock()
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.netGen++
	e.mu.Unlock()
	e.reconcileLAN(true)
	e.syncPeerStates()
	return nil
}

const refreshConnectionsTimeout = 8 * time.Second

// RefreshConnections explicitly checks peer sessions (measuring RTT and
// transport path where supported, tearing down half-open links, and resetting
// backoff for disconnected targets). Empty deviceID refreshes all trusted
// devices; a non-empty deviceID targets only that device.
func (e *Engine) RefreshConnections(ctx context.Context, deviceID string) ([]Device, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	e.mu.Lock()
	err := e.needNetworkLocked()
	e.mu.Unlock()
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
			return nil, deviceStoreErr(derr)
		}
		targetIDs = []string{deviceID}
	}
	pctx, cancel := context.WithTimeout(ctx, refreshConnectionsTimeout)
	defer cancel()
	needNetGen := false
	var wg sync.WaitGroup
	for _, pb := range e.peerProcs {
		pb := pb
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, supported, _ := pb.probePeers(pctx, targetIDs)
			if !supported {
				e.mu.Lock()
				needNetGen = true
				e.mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if needNetGen {
		e.mu.Lock()
		e.netGen++
		e.mu.Unlock()
		e.syncPeerStates()
	}
	out, derr := e.deviceList()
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

var errIdentityMismatch = errors.New("device identity does not match the registered key")

// openDeviceIdentity loads the unified device identity (DataDir/identity). The
// public key is registered in the database on first use; afterwards the key
// file must match it. A missing, damaged or different key file is an error:
// a registered identity is never replaced by a freshly generated one.
func openDeviceIdentity(dataDir string, st *store.Store) (*identity.Identity, error) {
	dir := filepath.Join(dataDir, "identity")
	reg, err := st.Meta("identity.public")
	if err != nil {
		return nil, err
	}
	if reg == nil {
		id, _, err := identity.LoadOrCreate(dir)
		if err != nil {
			return nil, err
		}
		return id, st.SetMeta("identity.public", id.Public())
	}
	id, err := identity.Load(dir)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(id.Public(), reg) != 1 {
		return nil, errIdentityMismatch
	}
	return id, nil
}

// resetSendCtxLocked ends every transfer in flight and starts a new send
// context: live while sync is enabled, already cancelled while it is not, so
// work still queued behind a cancelled transfer fails fast. e.mu held.
func (e *Engine) resetSendCtxLocked() {
	if e.sendCancel != nil {
		e.sendCancel()
	}
	if e.runCtx == nil {
		return
	}
	e.sendCtx, e.sendCancel = context.WithCancel(e.runCtx)
	if !e.settings.Value.Sync.Enabled {
		e.sendCancel()
	}
}
