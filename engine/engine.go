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
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/startuptrace"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// Engine is one running node. All methods are safe for concurrent use.
type Engine struct {
	directoryProbe   directoryProbe
	instance         InstanceID
	dataDir          string
	migrationMode    bool
	res              ResourcePolicy
	log              *slog.Logger
	observability    observabilityHooks
	cue              cueHooks
	lanDestination   func() (LANDirectDestination, error)
	noPersistDefault bool // pipeline test seam

	lock            *dirLock
	ident           *identity.Identity // unified device identity
	st              *store.Store
	audit           *audit.Recorder
	perf            *pluginPerfTracker
	pluginRegistry  pluginRegistry
	defName         string
	localDeviceInfo DeviceInfo

	mu          sync.Mutex // orders instance state and publication
	lifecycle   lifecycleState
	peerRefresh peerStateRefresh
	pairing     pairingState
	candidates  candidateRetries
	events      eventPublication
	settings    settingsState
	host        HostCapabilities
	ops         opTable

	// Lock order for publication: commitGate (shared), publishMu (history
	// readers), hist.mu (storage writers), then mu (instance state).
	commitGate sync.RWMutex
	publishMu  sync.RWMutex

	cs        *contentStore
	cache     *fileCache
	hist      *history
	receives  receiveState
	catchup   catchupState // guarded by mu
	clipboard clipboardState

	enrich      *enrichmentScheduler
	relay       *relayCoordinator
	submissions submissionRegistry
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
	opts.Settings.History.ExcludedTags = slices.Clone(opts.Settings.History.ExcludedTags)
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
	endHistory := startuptrace.Phase(ctx, "history_open")
	hist, err := openHistory(opts.DataDir, st, hopts, opts.ResolveFileRef)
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
		instance: InstanceID(randHex(8)), dataDir: opts.DataDir, migrationMode: opts.MigrationMode, res: res, log: opts.Logger,
		observability:    observabilityHooks{diagnostics: opts.Diagnostics, productEvents: opts.ProductEvents, tracer: opts.Tracer},
		cue:              cueHooks{enabled: opts.CueEnabled, onMatch: opts.OnCueMatch},
		lanDestination:   opts.LANDirectDestination,
		noPersistDefault: opts.noPersistDefault,
		lock:             lock, st: st, ident: ident, defName: defName,
		localDeviceInfo: NormalizeDeviceInfo(opts.LocalDeviceInfo),
		lifecycle:       newLifecycleState(),
		pairing:         newPairingState(opts.rendezvous),
		settings:        settingsState{revision: 1, value: opts.Settings},
		host:            host,
		ops:             newOpTable(),
		pluginRegistry:  newPluginRegistry(opts.extraBackends, opts.PluginNotify),
		cs: newContentStore(opts.InboxDir, &hist.bytes, res.MaxStoredBytes, storedFloor, opts.Settings.Storage.MaxBytes, receivedFileHooks{
			file: opts.StoreReceivedFile, directory: opts.StoreReceivedDirectory,
		}),
		hist: hist,
	}
	e.relay = newRelayCoordinator(e, opts.RelayAuth, opts.relayClient, opts.configureRelayClient)
	e.enrich = newEnrichmentScheduler(e)
	if !opts.MigrationMode {
		if rec, aerr := openEngineAudit(opts.DataDir, opts.Audit, func() { e.commit(EventAudit) }); aerr != nil {
			if e.log != nil {
				e.log.Warn("audit store unavailable; continuing without local audit log")
			}
		} else {
			e.audit = rec
			e.auditExpiredHistory(e.auditGeneration(), expiredHistory)
		}
	}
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
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lifecycle.admit()
}

// needNetwork reports why network work cannot happen now. e.mu must be held.
func (e *Engine) needNetworkLocked() *Error {
	if err := e.needRunningLocked(); err != nil {
		return err
	}
	if len(e.pluginRegistry.peerBackends) == 0 {
		return newErr(CodeUnsupported, "no peer-to-peer backend is installed")
	}
	return nil
}

// needRunningLocked is needNetworkLocked without the backend requirement: the
// content paths use it, because a local-only engine still commits clips.
func (e *Engine) needRunningLocked() *Error {
	if e.lifecycle.life != LifecycleRunning {
		return newErr(CodeInvalidState, "the engine is not running")
	}
	if e.lifecycle.runtime == RuntimeSuspended {
		return newErr(CodeSuspended, "the host suspended networking")
	}
	return nil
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
	e.lifecycle.networkChanged()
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
	for _, pb := range e.pluginRegistry.peerBackends {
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
		e.lifecycle.networkChanged()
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
	e.lifecycle.resetSendContext(e.settings.value.Sync.Enabled)
}
