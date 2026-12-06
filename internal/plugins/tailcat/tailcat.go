// Package tailcat is the built-in peer-to-peer sync backend
// (builtin.tailcat). It owns the tailcat transport and the session layer; the
// engine knows neither. The host assembles it explicitly and lists it in
// engine.Options.Plugins as a Builtin instance: nothing registers itself.
//
// It is an ordinary in-process peer_sessions plugin: the Engine drives it
// through the same plugin.PeerBackend path as an out-of-process backend.
package tailcat

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/managedderp"
	"github.com/uniclipboard/unic/internal/session"
	"github.com/uniclipboard/unic/internal/syncdiag"
	"github.com/uniclipboard/unic/internal/tcnet"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// ID is the plugin ID of the built-in backend.
const ID = "builtin.tailcat"

// Plugin is the built-in backend.
type Plugin struct {
	observer            syncdiag.Observer
	transportMu         sync.Mutex
	tr                  session.Transport // nil: the tailcat transport, created in Init
	opts                tcnet.Options
	discoverManagedDERP func(context.Context, string, string) (*managedderp.Client, error)
	dir                 string
	b                   *session.Backend
}

// New builds the production backend (tailcat transport).
func New() *Plugin { return &Plugin{} }

// NewWithOptions builds the production backend with explicit tcnet options.
func NewWithOptions(opts tcnet.Options) *Plugin { return &Plugin{opts: opts} }

// NewOn builds the backend on tr. It is how tests supply loopback or
// fault-injecting networks.
func NewOn(tr session.Transport) *Plugin { return &Plugin{tr: tr} }

// ConfigureManagedDERP selects the self-hosted origin before Init. An empty
// origin leaves automatic discovery disabled.
func (p *Plugin) ConfigureManagedDERP(origin, accessKey string, changed func()) {
	p.opts.DERPStatusChanged = changed
	p.opts.DiscoverManagedDERP = nil
	if origin != "" {
		p.opts.DiscoverManagedDERP = func(ctx context.Context) (*managedderp.Client, error) {
			if p.discoverManagedDERP == nil {
				return nil, errors.New("managed DERP enrollment authority unavailable")
			}
			return p.discoverManagedDERP(ctx, origin, accessKey)
		}
	}
}

// SetManagedDERPDiscovery installs the Engine-owned enrollment authority before Init.
func (p *Plugin) SetManagedDERPDiscovery(discover func(context.Context, string, string) (*managedderp.Client, error)) {
	p.discoverManagedDERP = discover
}

// DERPStatus reports safe categories from the current Tailcat transport.
func (p *Plugin) DERPStatus() tcnet.DERPStatus {
	p.transportMu.Lock()
	tr, ok := p.tr.(*tcnet.Transport)
	p.transportMu.Unlock()
	if ok {
		return tr.DERPStatus()
	}
	return tcnet.DERPStatus{EffectiveMode: "public", EnrollmentState: "disabled", MigrationState: "none"}
}

// SupportsPeerRuntimeGeneration enables signed runtime generations through the
// in-process handshake authority.
func (*Plugin) SupportsPeerRuntimeGeneration() bool { return true }

// SupportsSendSequence opts the built-in backend into sequenced clip metadata.
func (*Plugin) SupportsSendSequence() bool { return true }

func (p *Plugin) Spec() plugin.Spec {
	return plugin.Spec{ID: ID, Version: "1", APIVersion: 1, Capabilities: []string{plugin.CapSyncBackend}, TransportKind: plugin.TransportPeerSessions}
}

// SetDir gives the backend its private directory (plugin.DirAware).
func (p *Plugin) SetDir(dir string) { p.dir = dir }

func (p *Plugin) Init(context.Context, plugin.Host, plugin.Config) error {
	if p.tr == nil {
		t, err := tcnet.NewWithOptions(p.dir, func(string, ...any) {}, p.opts) // tailcat's logs may name addresses
		if err != nil {
			why := "unavailable"
			if errors.Is(err, tcnet.ErrBadCredentials) {
				why = "unusable_credentials"
			}
			record := syncdiag.Record{Kind: "connection", Phase: "network_start", Direction: "none", Result: "failed", Reason: why}
			syncdiag.LogConnection(p.observer, record)
			if p.observer != nil {
				func() {
					defer func() { _ = recover() }()
					record.Epoch = p.observer.SyncEpoch()
					p.observer.RecordSync(record)
				}()
			}
			if errors.Is(err, tcnet.ErrBadCredentials) {
				return rpc.NewError("bad_credentials") // a damaged file is reported, never replaced
			}
			return errors.New("cannot prepare the network")
		}
		p.transportMu.Lock()
		p.tr = t
		p.transportMu.Unlock()
	}
	p.b = session.New(session.Config{Transport: p.tr, Observer: p.observer})
	return nil
}

// Observe installs the host-owned finite observer before Init.
func (p *Plugin) Observe(o syncdiag.Observer) { p.observer = o }
func (p *Plugin) Collect(epoch uint64) ([]syncdiag.Record, bool) {
	if p.b == nil {
		return nil, false
	}
	return p.b.Collect(epoch)
}

func (p *Plugin) ExpectStop() {
	if p.b != nil {
		p.b.ExpectStop()
	}
}

// Start does nothing: the network comes up with the first active state.
func (p *Plugin) Start(context.Context) error { return nil }

func (p *Plugin) Close(ctx context.Context) error {
	if p.b == nil {
		return nil
	}
	return p.b.Close(ctx)
}

func (p *Plugin) SetPeerAuthority(a plugin.PeerAuthority) { p.b.SetPeerAuthority(a) }
func (p *Plugin) SetPeerReceiver(r plugin.PeerReceiver)   { p.b.SetPeerReceiver(r) }
func (p *Plugin) SetLinkStatusChanged(fn func(peerID string)) {
	if p.b != nil {
		p.b.SetLinkStatusChanged(fn)
	}
}
func (p *Plugin) SetPeerPongHandler(fn func(peerID, connID string)) {
	if p.b != nil {
		p.b.SetPeerPongHandler(fn)
	}
}
func (p *Plugin) CheckSendSession(ctx context.Context, peerID, connID string) error {
	if p.b == nil {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	return p.b.CheckSendSession(ctx, peerID, connID)
}
func (p *Plugin) SetRelayCallbacks(
	provide func(peerID string) (plugin.RelayProfile, bool),
	onPeerProfile func(peerID string, prof plugin.RelayProfile),
) {
	if p.b != nil {
		p.b.SetRelayCallbacks(provide, onPeerProfile)
	}
}
func (p *Plugin) PushRelayProfiles() {
	if p.b != nil {
		p.b.PushRelayProfiles()
	}
}
func (p *Plugin) WakePeer(peerID string) {
	if p.b != nil {
		p.b.WakePeer(peerID)
	}
}
func (p *Plugin) SetRelayHandoffCallbacks(
	onOffer func(peerID string, offer plugin.RelayHandoffOffer) plugin.RelayHandoffAck,
	onChunk func(peerID, transferID string, index int, ciphertext []byte) plugin.RelayChunkAck,
	onPeerConnected func(peerID string, handoffCap, clipAckCap bool),
	onPeerDisconnected func(peerID string),
) {
	if p.b != nil {
		p.b.SetRelayHandoffCallbacks(onOffer, onChunk, onPeerConnected, onPeerDisconnected)
	}
}

// SetTimedRelayHandoffChunkReceiver passes local receive timing to Engine.
// It does not change the plugin or wire protocol.
func (p *Plugin) SetTimedRelayHandoffChunkReceiver(onChunk func(string, string, int, []byte, time.Duration) plugin.RelayChunkAck) {
	if p.b != nil {
		p.b.SetTimedRelayHandoffChunkReceiver(onChunk)
	}
}
func (p *Plugin) PeerHandoffCaps(peerID string) (connected, handoffCap, clipAckCap, chunkAckCap bool) {
	if p.b == nil {
		return false, false, false, false
	}
	return p.b.PeerHandoffCaps(peerID)
}
func (p *Plugin) RegisterRelayClipAckWaiter(peerID, transferID string) (<-chan string, <-chan struct{}, func(), bool) {
	if p.b == nil {
		return nil, nil, func() {}, false
	}
	return p.b.RegisterRelayClipAckWaiter(peerID, transferID)
}
func (p *Plugin) RegisterRelayChunkAckWaiter(peerID, transferID string) (<-chan plugin.RelayChunkAck, <-chan struct{}, func(), bool) {
	if p.b == nil {
		return nil, nil, func() {}, false
	}
	return p.b.RegisterRelayChunkAckWaiter(peerID, transferID)
}
func (p *Plugin) SendRelayHandoffOffer(ctx context.Context, peerID string, offer plugin.RelayHandoffOffer) (plugin.RelayHandoffAck, error) {
	if p.b == nil {
		return plugin.RelayHandoffAck{}, rpc.NewError(rpc.CodeUnavailable)
	}
	return p.b.SendRelayHandoffOffer(ctx, peerID, offer)
}
func (p *Plugin) SendRelayChunk(ctx context.Context, peerID, transferID string, index int, ciphertext []byte) error {
	if p.b == nil {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	return p.b.SendRelayChunk(ctx, peerID, transferID, index, ciphertext)
}
func (p *Plugin) SendRelayClipAck(peerID, transferID, status string) bool {
	if p.b == nil {
		return false
	}
	return p.b.SendRelayClipAck(peerID, transferID, status)
}
func (p *Plugin) SetDeviceInfoCallbacks(
	provide func() plugin.DeviceInfo,
	onPeerDeviceInfo func(connID, sessionToken string, info plugin.DeviceInfo),
) {
	if p.b != nil {
		p.b.SetDeviceInfoCallbacks(provide, onPeerDeviceInfo)
	}
}
func (p *Plugin) LinkSnapshots() map[string]rpc.PeerLinkStatus {
	if p.b == nil {
		return nil
	}
	return p.b.LinkSnapshots()
}
func (p *Plugin) ProbePeers(ctx context.Context, peerIDs []string) ([]rpc.PeerLinkStatus, error) {
	if p.b == nil {
		return nil, rpc.NewError(rpc.CodeUnavailable)
	}
	return p.b.ProbePeers(ctx, peerIDs)
}

func (p *Plugin) Bind(ctx context.Context, b rpc.Bind) error { return p.b.Bind(ctx, b) }
func (p *Plugin) ApplyState(ctx context.Context, s rpc.SyncState) error {
	return p.b.ApplyState(ctx, s)
}
func (p *Plugin) PairingAddress(ctx context.Context, purpose string) (string, error) {
	return p.b.PairingAddress(ctx, purpose)
}

// RequestEndpointTransition starts an explicit staged switch or rollback.
func (p *Plugin) RequestEndpointTransition(ctx context.Context, rollback bool) error {
	if p.b == nil {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	if rollback {
		return p.b.RollbackEndpointTransition(ctx)
	}
	return p.b.BeginEndpointTransition(ctx)
}

func (p *Plugin) EndpointRecoveryCandidate(ctx context.Context) (string, int64, error) {
	if p.b == nil {
		return "", 0, rpc.NewError(rpc.CodeUnavailable)
	}
	return p.b.EndpointRecoveryCandidate(ctx)
}

func (p *Plugin) ExchangeEndpointRecovery(ctx context.Context, ticket wire.EndpointRecoveryTicket, challenge wire.EndpointRecoveryProof) (wire.EndpointRecoveryProof, error) {
	if p.b == nil {
		return wire.EndpointRecoveryProof{}, rpc.NewError(rpc.CodeUnavailable)
	}
	return p.b.ExchangeEndpointRecovery(ctx, ticket, challenge)
}

func (p *Plugin) SameEndpointIdentity(previous, candidate string) bool {
	if p.tr == nil {
		return false
	}
	old, oldErr := p.tr.Binding(previous)
	next, nextErr := p.tr.Binding(candidate)
	return oldErr == nil && nextErr == nil && len(old) > 0 && bytes.Equal(old, next)
}
func (p *Plugin) Connect(ctx context.Context, c rpc.Connect) (rpc.ConnectResult, error) {
	return p.b.Connect(ctx, c)
}
func (p *Plugin) Send(ctx context.Context, s rpc.Send, src plugin.SendSource) (rpc.SendResult, error) {
	return p.b.Send(ctx, s, src)
}

func (p *Plugin) SetHedgeHandler(fn func(string, string, wire.HedgeControl)) { p.b.SetHedgeHandler(fn) }
func (p *Plugin) HedgeAvailable(peer, conn string) bool                      { return p.b.HedgeAvailable(peer, conn) }
func (p *Plugin) SendHedgeControl(peer, conn string, msg wire.HedgeControl) bool {
	return p.b.SendHedgeControl(peer, conn, msg)
}
