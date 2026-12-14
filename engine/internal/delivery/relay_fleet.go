package delivery

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

// RelayFleetHooks connects the Relay fleet to Receive's inbox consumer and peer
// profile pushes.
type RelayFleetHooks struct {
	Receiver        relay.Receiver
	WaitAssemblies  func()
	CancelAssembly  func(deviceID string)
	ResetBackoff    func()
	PushProfiles    func()
	OnDeviceChanged func(peerID string)
}

// RelayFleet owns the active Relay fleet, peer route store, and peer-up wakeups.
type RelayFleet struct {
	rt         *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	pol        *policy.Store
	st         *store.Store
	ident      *identity.Identity
	log        *slog.Logger
	auth       relay.AuthProvider
	client     *relayclient.Client
	configure  func(*relayclient.Config)
	hooks      RelayFleetHooks
	runMu      sync.Mutex
	fleet      atomic.Pointer[relay.Fleet]
	routes     relay.Routes
	wakeMu     sync.Mutex
	peerUpWake map[string]map[chan struct{}]struct{}
}

// RelayFleetConfig supplies the dependencies for RelayFleet.
type RelayFleetConfig struct {
	Runtime   *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	Policy    *policy.Store
	Store     *store.Store
	Identity  *identity.Identity
	Logger    *slog.Logger
	Auth      relay.AuthProvider
	Client    *relayclient.Client
	Configure func(*relayclient.Config)
	Hooks     RelayFleetHooks
}

func NewRelayFleet(cfg RelayFleetConfig) *RelayFleet {
	return &RelayFleet{
		rt:         cfg.Runtime,
		pol:        cfg.Policy,
		st:         cfg.Store,
		ident:      cfg.Identity,
		log:        cfg.Logger,
		auth:       cfg.Auth,
		client:     cfg.Client,
		configure:  cfg.Configure,
		hooks:      cfg.Hooks,
		routes:     relay.Routes{Store: cfg.Store},
		peerUpWake: map[string]map[chan struct{}]struct{}{},
	}
}

func (f *RelayFleet) ConfigureHooks(h RelayFleetHooks) { f.hooks = h }
func (f *RelayFleet) Load() *relay.Fleet               { return f.fleet.Load() }
func (f *RelayFleet) Store(fl *relay.Fleet)            { f.fleet.Store(fl) }
func (f *RelayFleet) Routes() *relay.Routes            { return &f.routes }

func RelayMaxBytes(s policy.RelaySyncSettings) int64 {
	if s.MaxBytes == 0 {
		return wire.DefaultRelayMaxBytes
	}
	return min(s.MaxBytes, int64(wire.HardRelayMaxBytes))
}

func RelayRouteCanRefresh(primary *relayclient.Client, route store.RelayRoute, trusted []string, official bool) bool {
	return relay.CheckRoute(primary, route, trusted, official) != relay.Denied
}

// Reconcile serializes configuration changes with suspension. Never wait for a
// worker while holding Runtime.Lock or the receive lock.
func (f *RelayFleet) Reconcile() {
	f.runMu.Lock()
	defer f.runMu.Unlock()
	f.rt.Lock()
	ctx, settings := f.rt.Run(), f.pol.Settings.Sync
	up := f.rt.NetworkUp() && !f.rt.Stopping() && settings.Enabled && settings.Relay.Enabled
	f.rt.Unlock()
	if !up {
		f.Drain()
		f.PushDisabledProfile()
		return
	}
	current := f.fleet.Load()
	next, advertise, err := relay.Connect(ctx, relay.Config{
		URL: settings.Relay.URL, AccessKey: settings.Relay.AccessKey, Limit: RelayMaxBytes(settings.Relay),
		Owner: f.ident, Log: f.log, Auth: f.auth, Routes: &f.routes, Receiver: f.hooks.Receiver,
		Client: f.client, Configure: f.configure,
	}, current)
	if err != nil {
		f.Drain()
		return
	}
	if next != current {
		f.Drain()
		if f.hooks.ResetBackoff != nil {
			f.hooks.ResetBackoff()
		}
		f.fleet.Store(next)
		next.Start(f.directoryChanged)
	}
	if advertise && f.hooks.PushProfiles != nil {
		f.hooks.PushProfiles()
	}
}

func (f *RelayFleet) Stop() {
	f.runMu.Lock()
	defer f.runMu.Unlock()
	f.Drain()
}

func (f *RelayFleet) Drain() {
	current := f.fleet.Swap(nil)
	if current != nil {
		current.Close()
		if f.hooks.WaitAssemblies != nil {
			f.hooks.WaitAssemblies()
		}
	}
}

func (f *RelayFleet) directoryChanged(promoted []string, advertise bool) {
	if f.hooks.OnDeviceChanged != nil {
		for _, peer := range promoted {
			f.hooks.OnDeviceChanged(peer)
		}
	}
	if advertise && f.hooks.PushProfiles != nil {
		f.hooks.PushProfiles()
	}
}

func (f *RelayFleet) ProfileDisabled() bool {
	if auth, ok := f.auth.(interface{ RelayConfiguredEnabled() bool }); ok {
		return !auth.RelayConfiguredEnabled()
	}
	f.rt.Lock()
	defer f.rt.Unlock()
	return !f.pol.Settings.Sync.Relay.Enabled
}

func (f *RelayFleet) PushDisabledProfile() {
	if f.ProfileDisabled() && f.hooks.PushProfiles != nil {
		f.hooks.PushProfiles()
	}
}

// NotifyAuthChanged wakes the relay SSE/catch-up backoff loop immediately after
// host-managed relay credentials appear or change outside config.toml.
func (f *RelayFleet) NotifyAuthChanged() {
	if f == nil {
		return
	}
	f.fleet.Load().Wake(true)
	f.PushDisabledProfile()
}

// Refresh requests a mailbox scan and skips any active SSE reconnect delay.
func (f *RelayFleet) Refresh(ctx context.Context) error {
	release, err := f.rt.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return err
	}
	defer release()
	if f == nil {
		return nil
	}
	f.rt.Lock()
	ready := f.rt.Active() && f.rt.NetworkUp() &&
		f.pol.Settings.Sync.Enabled && f.pol.Settings.Sync.Relay.Enabled
	f.rt.Unlock()
	if ready {
		f.fleet.Load().Wake(false)
	}
	return nil
}

func (f *RelayFleet) ProvideProfile(peerID string) (plugin.RelayProfile, bool) {
	return f.ProvideFleetProfile(peerID, false)
}

func (f *RelayFleet) ProvideFleetProfile(peerID string, multiOrigin bool) (plugin.RelayProfile, bool) {
	profile, ok, err := f.fleet.Load().Profile(peerID, multiOrigin)
	if err != nil && f.log != nil {
		f.log.Warn("pipeline.failed")
	}
	return profile, ok
}

func (f *RelayFleet) OnPeerProfile(peerID string, prof plugin.RelayProfile) {
	f.OnFleetProfile(peerID, prof, false)
}

func (f *RelayFleet) OnFleetProfile(peerID string, prof plugin.RelayProfile, multiOrigin bool) {
	saved, mismatch := f.fleet.Load().Accept(peerID, prof, multiOrigin)
	if mismatch && f.log != nil {
		f.log.Warn("pipeline.failed")
	}
	if saved && f.hooks.OnDeviceChanged != nil {
		f.hooks.OnDeviceChanged(peerID)
	}
}

func (f *RelayFleet) WithdrawPeerProfile(peerID string) {
	if f.routes.Withdraw(peerID) && f.hooks.OnDeviceChanged != nil {
		f.hooks.OnDeviceChanged(peerID)
	}
}

func (f *RelayFleet) RouteReady(peerID string) bool {
	if f == nil {
		return false
	}
	return f.fleet.Load().Ready(peerID)
}

func (f *RelayFleet) SnapshotClient() (*relayclient.Client, string, int64, bool) {
	fl := f.fleet.Load()
	if fl == nil {
		return nil, "", 0, false
	}
	limit, ok := fl.LimitFor(fl.Primary.Client)
	return fl.Primary.Client, fl.Primary.ID, limit, ok
}

func (f *RelayFleet) Directory(ctx context.Context, refresh bool) (string, []string, bool) {
	return f.fleet.Load().Directory(ctx, refresh)
}

func (f *RelayFleet) OutboundClient(ctx context.Context, route store.RelayRoute, refresh bool) (*relayclient.Client, int64, bool) {
	return f.fleet.Load().Outbound(ctx, route, refresh)
}

func (f *RelayFleet) RelayRoute(peerID string) (store.RelayRoute, error) {
	return f.st.RelayRoute(peerID)
}

func (f *RelayFleet) CurrentPeerRoute(planned store.RelayRoute) (store.RelayRoute, bool) {
	current, err := f.st.RelayRoute(planned.DeviceID)
	return current, err == nil && current.RelayOrigin == planned.RelayOrigin && current.MailboxID == planned.MailboxID &&
		current.DeliveryToken == planned.DeliveryToken && current.Epoch == planned.Epoch
}

func (f *RelayFleet) RevokePeer(deviceID string, dropToken bool) {
	if f.hooks.CancelAssembly != nil {
		f.hooks.CancelAssembly(deviceID)
	}
	if dropToken {
		f.routes.Revoke(f.fleet.Load(), deviceID)
	}
}

func (f *RelayFleet) WatchPeerUp(peerID string) (<-chan struct{}, func()) {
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

func (f *RelayFleet) OnPeerConnected(peerID string, handoffCap, _ bool) {
	if !handoffCap || peerID == "" {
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
