package usecase

import (
	"context"
	"log/slog"

	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// Serialize configuration changes with suspension. Never wait for a worker
// while holding the Node or receive lock.
func (r *relayCoordinator) reconcile() {
	r.runMu.Lock()
	defer r.runMu.Unlock()
	e := r.e
	e.lifetime.Lock()
	ctx, settings := e.lifetime.Run(), e.settings.Sync
	up := e.lifetime.NetworkUp() && !e.lifetime.Stopping() && settings.Enabled && settings.Relay.Enabled
	e.lifetime.Unlock()
	if !up {
		r.drain()
		r.pushDisabledProfile()
		return
	}
	current := r.fleet.Load()
	next, advertise, err := relay.Connect(ctx, relay.Config{
		URL: settings.Relay.URL, AccessKey: settings.Relay.AccessKey, Limit: relayMaxBytes(settings.Relay),
		Owner: e.ident, Log: e.log, Auth: e.opts.RelayAuth, Routes: &r.routes, Receiver: r,
		Client: e.opts.relayClient, Configure: e.opts.ConfigureRelayClient,
	}, current)
	if err != nil {
		r.drain()
		return
	}
	if next != current {
		r.drain()
		r.mu.Lock()
		r.receipts.ResetBackoff()
		r.fleet.Store(next)
		r.mu.Unlock()
		next.Start(r.directoryChanged)
	}
	if advertise {
		r.pushProfiles()
	}
}

func (r *relayCoordinator) stop() {
	r.runMu.Lock()
	defer r.runMu.Unlock()
	r.drain()
}

func (r *relayCoordinator) drain() {
	// Close admission before waiting. Every assembly inherits its mailbox
	// context, including assemblies admitted by a peer handoff.
	r.mu.Lock()
	current := r.fleet.Swap(nil)
	r.mu.Unlock()
	if current != nil {
		current.Close()
		r.wg.Wait()
	}
}

func (r *relayCoordinator) directoryChanged(promoted []string, advertise bool) {
	for _, peer := range promoted {
		r.e.deviceChanged(peer)
	}
	if advertise {
		r.pushProfiles()
	}
}

func (r *relayCoordinator) provideRelayProfile(peerID string) (plugin.RelayProfile, bool) {
	return r.provideFleetRelayProfile(peerID, false)
}

func (r *relayCoordinator) provideFleetRelayProfile(peerID string, multiOrigin bool) (plugin.RelayProfile, bool) {
	profile, ok, err := r.fleet.Load().Profile(peerID, multiOrigin)
	if err != nil {
		r.e.logf(slog.LevelWarn, "relay sender registration failed")
	}
	return profile, ok
}

func (r *relayCoordinator) onPeerRelayProfile(peerID string, prof plugin.RelayProfile) {
	r.onFleetRelayProfile(peerID, prof, false)
}

func (r *relayCoordinator) onFleetRelayProfile(peerID string, prof plugin.RelayProfile, multiOrigin bool) {
	saved, mismatch := r.fleet.Load().Accept(peerID, prof, multiOrigin)
	if mismatch {
		r.e.logf(slog.LevelWarn, "relay peer profile origin mismatch")
	}
	if saved {
		r.e.deviceChanged(peerID)
	}
}

func (r *relayCoordinator) withdrawPeerProfile(peerID string) {
	if r.routes.Withdraw(peerID) {
		r.e.deviceChanged(peerID)
	}
}

func (r *relayCoordinator) routeReady(peerID string) bool {
	return r.fleet.Load().Ready(peerID)
}

func (r *relayCoordinator) snapshotClient() (*relayclient.Client, string, int64, bool) {
	f := r.fleet.Load()
	if f == nil {
		return nil, "", 0, false
	}
	limit, ok := f.LimitFor(f.Primary.Client)
	return f.Primary.Client, f.Primary.ID, limit, ok
}

func (r *relayCoordinator) directory(ctx context.Context, refresh bool) (string, []string, bool) {
	return r.fleet.Load().Directory(ctx, refresh)
}

func relayRouteCanRefresh(primary *relayclient.Client, route store.RelayRoute, trusted []string, official bool) bool {
	return relay.CheckRoute(primary, route, trusted, official) != relay.Denied
}

func (r *relayCoordinator) outboundClient(ctx context.Context, route store.RelayRoute, refresh bool) (*relayclient.Client, int64, bool) {
	return r.fleet.Load().Outbound(ctx, route, refresh)
}
