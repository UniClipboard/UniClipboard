// Package tailcat is the built-in peer-to-peer sync backend
// (builtin.tailcat). It owns the tailcat transport and the session layer; the
// engine knows neither. The host assembles it explicitly and lists it in
// engine.Options.Plugins as a Builtin instance: nothing registers itself.
//
// It is an ordinary in-process peer_sessions plugin: the Engine drives it
// through the same plugin.PeerBackend path as an out-of-process backend.
package tailcat

import (
	"context"
	"errors"
	"time"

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
	observer syncdiag.Observer
	tr       session.Transport // nil: the tailcat transport, created in Init
	opts     tcnet.Options
	dir      string
	b        *session.Backend
}

// New builds the production backend (tailcat transport).
func New() *Plugin { return &Plugin{} }

// NewWithOptions builds the production backend with explicit tcnet options.
func NewWithOptions(opts tcnet.Options) *Plugin { return &Plugin{opts: opts} }

// NewOn builds the backend on tr. It is how tests supply loopback or
// fault-injecting networks.
func NewOn(tr session.Transport) *Plugin { return &Plugin{tr: tr} }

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
		p.tr = t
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
func (p *Plugin) CheckSendSession(ctx context.Context, peerID, connID string, fresh bool) error {
	if p.b == nil {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	return p.b.CheckSendSession(ctx, peerID, connID, fresh)
}
func (p *Plugin) ProbeSendPath(ctx context.Context, peerID, connID string) bool {
	return p.b != nil && p.b.ProbeSendPath(ctx, peerID, connID)
}
func (p *Plugin) SendSessionEvidence(peerID, connID string) (string, string) {
	if p.b == nil {
		return rpc.LinkPathUnknown, ""
	}
	return p.b.SendSessionEvidence(peerID, connID)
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
func (p *Plugin) SetRelayFleetCallbacks(
	provide func(peerID string, multiOrigin bool) (plugin.RelayProfile, bool),
	onPeerProfile func(peerID string, profile plugin.RelayProfile, multiOrigin bool),
) {
	if p.b != nil {
		p.b.SetRelayFleetCallbacks(provide, onPeerProfile)
	}
}
func (p *Plugin) SetRelayWithdrawalCallbacks(disabled func() bool, withdraw func(string)) {
	if p.b != nil {
		p.b.SetRelayWithdrawalCallbacks(disabled, withdraw)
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

func (p *Plugin) SupportsOriginalImages(peerID string) bool {
	return p.b != nil && p.b.SupportsOriginalImages(peerID)
}

func (p *Plugin) SupportsOriginalImagesV2(peerID string) bool {
	return p.b != nil && p.b.SupportsOriginalImagesV2(peerID)
}

func (p *Plugin) SupportsLargeFiles(peerID string) bool {
	return p.b != nil && p.b.SupportsLargeFiles(peerID)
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
func (p *Plugin) SetInviteHandler(f func(wire.InviteLink)) {
	if p.b != nil {
		p.b.SetInviteHandler(f)
	}
}

func (p *Plugin) SetDeviceInfoCallbacks(
	provide func() plugin.DeviceInfo,
	onPeerDeviceInfo func(connID, sessionToken string, info plugin.DeviceInfo),
) {
	if p.b != nil {
		p.b.SetDeviceInfoCallbacks(provide, onPeerDeviceInfo)
	}
}

func (p *Plugin) SetPeerCatchupCallbacks(callbacks plugin.PeerCatchupCallbacks) {
	if p.b != nil {
		p.b.SetPeerCatchupCallbacks(callbacks)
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

// OfflinePairingAddress returns a dial hint without waiting for session startup.
func (p *Plugin) OfflinePairingAddress() string {
	if offline, ok := p.tr.(interface{ OfflinePairingAddress() string }); ok {
		return offline.OfflinePairingAddress()
	}
	return p.tr.Addr()
}

func (p *Plugin) PairingAddress(ctx context.Context, purpose string) (string, error) {
	return p.b.PairingAddress(ctx, purpose)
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
