package relay

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/syncdiag"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

// ManagerHooks connects the Relay fleet to Receive's inbox consumer and peer
// profile pushes.
type ManagerHooks struct {
	// Snapshot reads configuration and network availability under the runtime lock.
	Snapshot        func() (context.Context, api.RelaySyncSettings, bool)
	Receiver        Receiver
	WaitAssemblies  func()
	CancelAssembly  func(deviceID string)
	ResetBackoff    func()
	PushProfiles    func()
	OnDeviceChanged func(peerID string)
}

// Active identifies the current relay fleet shared by the manager and receiver.
// Admission must reject a mailbox from a retired fleet, even for the same origin.
type Active struct{ fleet atomic.Pointer[Fleet] }

func (f *Active) Current(origin string, mb *Mailbox) bool {
	return mb != nil && f.Load().Mailbox(origin) == mb && mb.Context.Err() == nil
}

// Manager owns the active Relay fleet, peer route store, and peer-up wakeups.
type Manager struct {
	observer  syncdiag.RelayObserver
	st        *store.Store
	ident     *identity.Identity
	log       *slog.Logger
	auth      api.RelayAuthProvider
	client    *relayclient.Client
	configure func(*relayclient.Config)
	hooks     ManagerHooks
	runMu     sync.Mutex
	*Active
	routes     Routes
	wakeMu     sync.Mutex
	peerUpWake map[string]map[chan struct{}]struct{}
}

// ManagerConfig supplies the dependencies for Manager.
type ManagerConfig struct {
	Observer syncdiag.RelayObserver
	Active   *Active

	Store     *store.Store
	Identity  *identity.Identity
	Logger    *slog.Logger
	Auth      api.RelayAuthProvider
	Client    *relayclient.Client
	Configure func(*relayclient.Config)
	Hooks     ManagerHooks
}

func NewManager(cfg ManagerConfig) *Manager {
	return &Manager{
		observer: cfg.Observer,
		Active:   cfg.Active,

		st:         cfg.Store,
		ident:      cfg.Identity,
		log:        cfg.Logger,
		auth:       cfg.Auth,
		client:     cfg.Client,
		configure:  cfg.Configure,
		hooks:      cfg.Hooks,
		routes:     Routes{Store: cfg.Store},
		peerUpWake: map[string]map[chan struct{}]struct{}{},
	}
}

func (f *Active) Load() *Fleet     { return f.fleet.Load() }
func (f *Manager) Store(fl *Fleet) { f.fleet.Store(fl) }
func (f *Manager) Routes() *Routes { return &f.routes }

func MaxBytes(s api.RelaySyncSettings) int64 {
	if s.MaxBytes == 0 {
		return wire.DefaultRelayMaxBytes
	}
	return min(s.MaxBytes, int64(wire.HardRelayMaxBytes))
}

func RouteCanRefresh(primary *relayclient.Client, route store.RelayRoute, trusted []string, official bool) bool {
	return CheckRoute(primary, route, trusted, official) != Denied
}

// Reconcile serializes configuration changes with suspension. Never wait for a
// worker while holding Runtime.Lock or the receive lock.
func (f *Manager) Reconcile() {
	f.runMu.Lock()
	defer f.runMu.Unlock()
	ctx, settings, up := f.hooks.Snapshot()
	if !up {
		f.Drain()
		f.PushDisabledProfile()
		return
	}
	current := f.fleet.Load()
	next, advertise, err := Connect(ctx, Config{
		Observer: f.observer,
		URL:      settings.URL, AccessKey: settings.AccessKey, Limit: MaxBytes(settings),
		Owner: f.ident, Log: f.log, Auth: f.auth, Routes: &f.routes, Receiver: f.hooks.Receiver,
		Client: f.client, Configure: f.configure, PushProfiles: f.hooks.PushProfiles,
	}, current)
	if err != nil {
		f.Drain()
		return
	}
	if next != current {
		f.Drain()
		f.hooks.ResetBackoff()
		f.fleet.Store(next)
		next.Start(f.directoryChanged)
	}
	if advertise {
		f.hooks.PushProfiles()
	}
}

func (f *Manager) Stop() {
	f.runMu.Lock()
	defer f.runMu.Unlock()
	f.Drain()
}

func (f *Manager) Drain() {
	if current := f.fleet.Swap(nil); current != nil {
		current.Close()
		f.hooks.WaitAssemblies()
	}
}

func (f *Manager) directoryChanged(promoted []string, advertise bool) {
	for _, peer := range promoted {
		f.hooks.OnDeviceChanged(peer)
	}
	if advertise {
		f.hooks.PushProfiles()
	}
}

func (f *Manager) ProfileDisabled() bool {
	if auth, ok := f.auth.(interface{ RelayConfiguredEnabled() bool }); ok {
		return !auth.RelayConfiguredEnabled()
	}
	_, settings, _ := f.hooks.Snapshot()
	return !settings.Enabled
}

func (f *Manager) PushDisabledProfile() {
	if f.ProfileDisabled() {
		f.hooks.PushProfiles()
	}
}

// NotifyAuthChanged wakes the relay SSE/catch-up backoff loop immediately after
// host-managed relay credentials appear or change outside config.toml.
func (f *Manager) NotifyAuthChanged() {
	f.fleet.Load().Wake(true)
	f.PushDisabledProfile()
}

func (f *Manager) ProvideProfile(peerID string) (plugin.RelayProfile, bool) {
	return f.ProvideFleetProfile(peerID, false)
}

func (f *Manager) ProvideFleetProfile(peerID string, multiOrigin bool) (plugin.RelayProfile, bool) {
	profile, ok, err := f.fleet.Load().Profile(peerID, multiOrigin)
	if err != nil && f.log != nil {
		f.log.Warn("pipeline.failed")
	}
	return profile, ok
}

func (f *Manager) OnPeerProfile(peerID string, prof plugin.RelayProfile) {
	f.OnFleetProfile(peerID, prof, false)
}

func (f *Manager) OnFleetProfile(peerID string, prof plugin.RelayProfile, multiOrigin bool) {
	saved, mismatch := f.fleet.Load().Accept(peerID, prof, multiOrigin)
	if mismatch && f.log != nil {
		f.log.Warn("pipeline.failed")
	}
	if saved {
		f.hooks.OnDeviceChanged(peerID)
	}
}

func (f *Manager) WithdrawPeerProfile(peerID string) {
	if f.routes.Withdraw(peerID) {
		f.hooks.OnDeviceChanged(peerID)
	}
}

func (f *Manager) RouteReady(peerID string) bool {
	return f.fleet.Load().Ready(peerID)
}

func (f *Manager) SnapshotClient() (*relayclient.Client, string, int64, bool) {
	fl := f.fleet.Load()
	if fl == nil {
		return nil, "", 0, false
	}
	limit, ok := fl.LimitFor(fl.Primary.Client)
	return fl.Primary.Client, fl.Primary.ID, limit, ok
}

func (f *Manager) Directory(ctx context.Context, refresh bool) (string, []string, bool) {
	return f.fleet.Load().Directory(ctx, refresh)
}

func (f *Manager) OutboundClient(ctx context.Context, route store.RelayRoute, refresh bool) (*relayclient.Client, int64, bool) {
	fleet := f.fleet.Load()
	wait, _ := ctx.Value(authWaitKey{}).(AuthWait)
	if wait == nil || !refresh || fleet == nil || fleet.official == nil {
		return fleet.Outbound(ctx, route, refresh)
	}
	var cli *relayclient.Client
	var limit int64
	if !wait(ctx, false, func(ctx context.Context) bool {
		var ok bool
		cli, limit, ok = fleet.Outbound(ctx, route, true)
		return ok
	}) {
		return nil, 0, false
	}
	return cli, limit, true
}

func (f *Manager) RelayRoute(peerID string) (store.RelayRoute, error) {
	return f.st.RelayRoute(peerID)
}

func (f *Manager) CurrentPeerRoute(planned store.RelayRoute) (store.RelayRoute, bool) {
	current, err := f.st.RelayRoute(planned.DeviceID)
	return current, err == nil && current.RelayOrigin == planned.RelayOrigin && current.MailboxID == planned.MailboxID &&
		current.DeliveryToken == planned.DeliveryToken && current.Epoch == planned.Epoch
}

func (f *Manager) RevokePeer(deviceID string, dropToken bool) {
	f.hooks.CancelAssembly(deviceID)
	if dropToken {
		f.routes.Revoke(f.fleet.Load(), deviceID)
	}
}

func (f *Manager) WatchPeerUp(peerID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	f.wakeMu.Lock()
	set := f.peerUpWake[peerID]
	if set == nil {
		set = map[chan struct{}]struct{}{}
		f.peerUpWake[peerID] = set
	}
	set[ch] = struct{}{}
	f.wakeMu.Unlock()
	return ch, func() {
		f.wakeMu.Lock()
		if s := f.peerUpWake[peerID]; s != nil {
			delete(s, ch)
			if len(s) == 0 {
				delete(f.peerUpWake, peerID)
			}
		}
		f.wakeMu.Unlock()
	}
}

// A regular stream does not require chunk handoff. Handoff consumers check
// their negotiated capabilities on the current connection after waking.
func (f *Manager) OnPeerConnected(peerID string, _, _ bool) {
	if peerID == "" {
		return
	}
	f.wakeMu.Lock()
	for ch := range f.peerUpWake[peerID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	f.wakeMu.Unlock()
}
