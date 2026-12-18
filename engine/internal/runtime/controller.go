package runtime

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// ControllerHooks connects Runtime's lifecycle transitions to domain owners
// without Runtime importing any sibling domain package.
type ControllerHooks struct {
	Store                *store.Store
	Logger               *slog.Logger
	Lock                 *Lock
	MigrationMode        bool
	SyncEnabledLocked    func() bool
	RetireNearbyLocked   func() bool
	NetworkChangedLocked func() bool
	// Locked operations run under Lifetime.Lock. Reconciliation and worker
	// waits run after unlocking. PluginChanges spans final teardown.
	Peers interface {
		HasPeerProcsLocked() bool
		SupportsRuntimeGenerationLocked() bool
		BeginLANStartupLocked()
		SetLANActiveLocked(bool)
		SyncPeerStates()
		ScheduleLANSweepLocked()
		StopLANSweepLocked()
	}
	Relay interface {
		Reconcile()
		Stop()
	}
	History interface {
		ScheduleSweepLocked()
		StopSweepLocked()
	}
	Enrichment interface {
		Start(context.Context)
		Stop()
	}
	Pairing interface {
		ScheduleCandidateRetryLocked()
		StopPairingTimersLocked()
	}
	Clipboard interface {
		ResetEchoesLocked()
		InvalidateApplyLocked(syncPaused bool)
		SuspendLocked()
		EmitCancelledApply(context.Context)
	}
	Receive interface {
		DeferCatchupApplicationsLocked()
		StopInboxLocked()
		ClearInboxLocked()
		RemoveRecvDir()
	}
	Events interface {
		Publish([]api.ObjectRef, ...api.EventKind)
		Close()
	}
	Plugins interface {
		NotifyObservers(string, ...string)
		CloseAll(context.Context)
		ReleaseDirsLocked() error
	}
	PluginChanges sync.Locker
	Observation   interface {
		Stop()
		Close() error
	}
	CloseContent func()
}

// Controller owns Engine's lifecycle transitions (Start, Stop, Close,
// SetRuntimeState, NotifyNetworkChanged) and coordinates graceful teardown.
type Controller struct {
	rt    *Lifetime
	hooks ControllerHooks
}

// NewController constructs a lifecycle controller bound to rt.
func NewController(rt *Lifetime, hooks ControllerHooks) *Controller {
	return &Controller{rt: rt, hooks: hooks}
}

var lifecycleLogNames = map[string]string{
	"engine created":                      "engine.created",
	"engine started":                      "engine.started",
	"engine stopped":                      "engine.stopped",
	"engine closed":                       "engine.closed",
	"peer runtime generation unavailable": "sync.runtime_generation_unavailable",
}

// Logf writes a redacted lifecycle log message when a logger is configured.
func (c *Controller) Logf(level slog.Level, msg string, args ...any) {
	if c == nil || c.hooks.Logger == nil {
		return
	}
	c.hooks.Logger.Log(context.Background(), level, cmp.Or(lifecycleLogNames[msg], "pipeline.failed"), args...)
}

// Start brings the engine up. Success means local services are running.
func (c *Controller) Start(ctx context.Context) error {
	release, gerr := c.rt.Admit(ctx, AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	if c.hooks.MigrationMode {
		return fault.New(api.CodeInvalidState, "an offline migration session cannot start")
	}
	if err := c.rt.Acquire(ctx); err != nil {
		return fault.Context(err)
	}
	c.rt.Lock()
	sctx := c.rt.BeginStart(ctx)
	if sctx == nil {
		c.rt.Unlock()
		c.rt.Release()
		return fault.New(api.CodeInvalidState, "the engine was already started")
	}
	c.hooks.Peers.BeginLANStartupLocked()
	c.hooks.Events.Publish(nil, api.EventLifecycle)
	active := c.rt.Mode() == api.RuntimeActive
	c.rt.Unlock()

	var err error
	if active {
		err = c.startRun(sctx)
	}
	c.rt.Lock()
	if c.rt.FinishStart(err == nil) {
		c.hooks.Events.Publish(nil, api.EventLifecycle)
		c.hooks.History.ScheduleSweepLocked()
		c.hooks.Peers.ScheduleLANSweepLocked()
		c.hooks.Pairing.ScheduleCandidateRetryLocked()
	} else if err == nil {
		err = fault.New(api.CodeCancelled, "the engine was stopped while starting")
	}
	c.rt.Unlock()
	c.rt.Release()

	if err != nil {
		c.beginStop()
		failure := fault.As(err)
		c.Logf(slog.LevelWarn, "start failed", "code", string(failure.Code))
		if failure.Code != api.CodeCancelled && failure.Code != api.CodeTimeout {
			waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			select {
			case <-c.rt.Stopped():
			case <-waitCtx.Done():
			}
		}
		return failure
	}
	c.hooks.Plugins.NotifyObservers(plugin.EventAppStarted, "")
	c.Logf(slog.LevelInfo, "engine started")
	return nil
}

func (c *Controller) startRun(ctx context.Context) error {
	c.rt.Lock()
	if c.rt.Stopping() || c.rt.Mode() != api.RuntimeActive {
		c.rt.Unlock()
		return fault.New(api.CodeInvalidState, "the engine cannot run now")
	}
	var generation uint64
	var generationErr error
	if c.hooks.Peers.SupportsRuntimeGenerationLocked() {
		generation, generationErr = AdvanceGeneration(ctx, c.hooks.Store)
	}
	runCtx := c.rt.Activate(generation, c.hooks.SyncEnabledLocked())
	c.hooks.Peers.SetLANActiveLocked(true)
	c.rt.Unlock()
	if generationErr != nil {
		c.Logf(slog.LevelWarn, "peer runtime generation unavailable")
	}
	c.hooks.Enrichment.Start(runCtx)
	c.hooks.Peers.SyncPeerStates()
	c.hooks.Relay.Reconcile()
	return nil
}

func (c *Controller) stopRun() {
	c.rt.Lock()
	// Snapshot the authenticated primaries before retiring their network.
	c.hooks.Peers.SetLANActiveLocked(false)
	cancel := c.rt.Retire()
	if c.hooks.RetireNearbyLocked != nil {
		c.hooks.RetireNearbyLocked()
	}
	c.hooks.Clipboard.ResetEchoesLocked()
	c.rt.Unlock()
	if cancel != nil {
		cancel()
		c.rt.DrainCommits()
	}
	c.hooks.Relay.Stop()
	c.hooks.Enrichment.Stop()
}

func (c *Controller) beginStop() {
	defer c.hooks.Clipboard.EmitCancelledApply(context.Background())
	c.rt.Lock()
	defer c.rt.Unlock()
	if !c.rt.BeginStop() {
		return
	}
	if c.rt.Phase() == api.LifecycleStopping {
		c.hooks.Clipboard.InvalidateApplyLocked(false)
		go c.teardown()
	}
	c.hooks.Events.Publish(nil, api.EventLifecycle)
}

func (c *Controller) stopTimersLocked() {
	c.hooks.History.StopSweepLocked()
	c.hooks.Peers.StopLANSweepLocked()
	c.hooks.Pairing.StopPairingTimersLocked()
}

func (c *Controller) teardown() {
	_ = c.rt.Acquire(context.Background())
	c.stopRun()
	c.rt.Release()
	c.rt.Workers.Wait()
	c.rt.Lock()
	c.hooks.Receive.StopInboxLocked()
	c.stopTimersLocked()
	c.rt.Unlock()
	c.hooks.Peers.SyncPeerStates()
	c.rt.Lock()
	c.rt.FinishStop()
	c.hooks.Events.Publish(nil, api.EventLifecycle)
	c.rt.Unlock()
	c.Logf(slog.LevelInfo, "engine stopped")
}

// Stop shuts the network down and waits until teardown completes or ctx ends.
func (c *Controller) Stop(ctx context.Context) error {
	if ctx == nil {
		return fault.New(api.CodeInvalidArgument, "nil context")
	}
	c.beginStop()
	select {
	case <-c.rt.Stopped():
		return nil
	case <-ctx.Done():
		return fault.Context(ctx.Err())
	}
}

// Close stops the engine and releases storage, locks, plugins, and subscriptions.
func (c *Controller) Close(ctx context.Context) error {
	if ctx == nil {
		return fault.New(api.CodeInvalidArgument, "nil context")
	}
	if c.rt.BeginClose() {
		c.beginStop()
		go c.finalize()
	}
	failure, err := c.rt.WaitClosed(ctx)
	if err != nil {
		return fault.Context(err)
	}
	if failure != "" {
		return fault.New(api.CodeUnavailable, failure)
	}
	return nil
}

func (c *Controller) finalize() {
	<-c.rt.Stopped()
	c.hooks.Plugins.NotifyObservers(plugin.EventAppShutdown, "")
	c.rt.DrainCalls()
	c.hooks.PluginChanges.Lock()
	defer c.hooks.PluginChanges.Unlock()
	c.rt.Lock()
	c.hooks.Events.Close()
	c.rt.MarkClosed()
	c.hooks.Receive.ClearInboxLocked()
	c.stopTimersLocked()
	c.rt.Unlock()
	c.hooks.Observation.Stop()
	c.hooks.Plugins.CloseAll(context.Background())
	c.hooks.CloseContent()
	c.hooks.Receive.RemoveRecvDir()
	storageErr := errors.Join(c.hooks.Observation.Close(), c.hooks.Store.Close())
	c.rt.Lock()
	pluginDirErr := c.hooks.Plugins.ReleaseDirsLocked()
	c.rt.Unlock()
	lockErr := errors.Join(pluginDirErr, c.hooks.Lock.Release())
	if storageErr == nil && lockErr == nil {
		c.Logf(slog.LevelInfo, "engine closed")
	}
	c.rt.FinishClose(storageErr, lockErr)
}

// SetRuntimeState switches between active and suspended network mode.
func (c *Controller) SetRuntimeState(ctx context.Context, state api.RuntimeState) error {
	defer c.hooks.Clipboard.EmitCancelledApply(ctx)
	release, gerr := c.rt.Admit(ctx, AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	if state != api.RuntimeActive && state != api.RuntimeSuspended {
		return fault.New(api.CodeInvalidArgument, "unknown runtime state")
	}
	if err := c.rt.Acquire(ctx); err != nil {
		return fault.Context(err)
	}
	defer c.rt.Release()
	c.rt.Lock()
	if err := c.rt.CheckMutationLocked(); err != nil {
		c.rt.Unlock()
		return err
	}
	if !c.rt.SetMode(state) {
		c.rt.Unlock()
		return nil
	}
	if state == api.RuntimeSuspended {
		c.hooks.Clipboard.SuspendLocked()
		c.hooks.Receive.DeferCatchupApplicationsLocked()
	}
	c.hooks.Events.Publish(nil, api.EventRuntime, api.EventCapabilities)
	running := c.rt.Phase() == api.LifecycleRunning
	c.rt.Unlock()
	if !running {
		c.hooks.Peers.SyncPeerStates()
		return nil
	}
	if state == api.RuntimeSuspended {
		c.stopRun()
		c.hooks.Peers.SyncPeerStates()
		return nil
	}
	var err error
	if rerr := c.startRun(ctx); rerr != nil {
		err = fault.As(rerr)
	}
	c.hooks.Peers.SyncPeerStates()
	return err
}

// NotifyNetworkChanged bumps the network generation and reconciles LAN and peer states.
func (c *Controller) NotifyNetworkChanged(ctx context.Context) error {
	release, gerr := c.rt.Admit(ctx, AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	c.rt.Lock()
	if err := c.rt.NeedRunningLocked(); err != nil {
		c.rt.Unlock()
		return err
	}
	nearby := c.hooks.NetworkChangedLocked != nil && c.hooks.NetworkChangedLocked()
	if !nearby && !c.hooks.Peers.HasPeerProcsLocked() {
		c.rt.Unlock()
		return fault.New(api.CodeUnsupported, "no peer-to-peer backend is installed")
	}
	c.rt.BumpNetworkGeneration()
	c.rt.Unlock()
	c.hooks.Peers.SyncPeerStates()
	return nil
}
