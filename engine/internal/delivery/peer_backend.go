package delivery

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	maxStateName           = rpc.MaxPeerNameBytes
	pushTimeout            = 30 * time.Second
	unknownReceiveDuration = time.Duration(-1)
)

// Session is an authenticated peer session with reconnect catch-up baseline.
type Session = devices.Session[operations.CatchupClipboard]

// PeerInbound is the narrow transport-ingress interface implemented by Receive
// and Devices for inbound frames arriving on a peer backend.
type PeerInbound interface {
	OpenReceive(ctx context.Context, b *PeerBackend, o rpc.ReceiveOpen) (rpc.ReceiveGrant, error)
	Receive(ctx context.Context, b *PeerBackend, receiveID string, parts plugin.ReceiveParts) (string, error)
	Introduce(ctx context.Context, b *PeerBackend, r rpc.Introduce) error
	HedgeResult(peer, id, view string) string
	OpenLANClip(ctx context.Context, b *PeerBackend, c *lan.Conn, clip rpc.Clip) (rpc.ReceiveGrant, error)
	LANClipReceived(peer, transfer, view string) bool
	LANFile(b *PeerBackend, peer, transfer string) lan.Inbox
	OnRelayHandoffOffer(peerID string, offer plugin.RelayHandoffOffer) plugin.RelayHandoffAck
	OnRelayHandoffChunk(peerID, transferID string, index int, ciphertext []byte, duration time.Duration) plugin.RelayChunkAck
	CatchupBaseline() operations.CatchupClipboard
	RememberCatchup(peer ids.Device, candidateID string, sourceSeq uint64, baseline operations.CatchupClipboard, traceID string, expiresAt time.Time)
	PairUsedBy(id ids.Plugin, token [32]byte, proof []byte) bool
}

// PeerBackend is an out-of-process peer_sessions sync backend driven by Delivery.
type PeerBackend struct {
	controls       Controls
	s              *Service
	implementation string
	id             ids.Plugin
	pb             plugin.PeerBackend
	bindingID      string
	lan            *LANCoordinator

	supportsRuntimeGeneration bool
	supportsSendSequence      bool
	checkSendSession          func(context.Context, string, string) error

	pm sync.Mutex // serializes ApplyState
	devices.Authority[operations.CatchupClipboard]
	scheduler *Scheduler[relaySharedBatch]

	p2pSlow sync.Map // peer ID -> p2pSlowEntry
}

type p2pSlowEntry struct {
	conn  string
	until time.Time
}

func (b *PeerBackend) ID() ids.Plugin                  { return b.id }
func (b *PeerBackend) ImplementationID() string        { return b.implementation }
func (b *PeerBackend) Kind() TransportKind             { return TransportPeerSessions }
func (b *PeerBackend) PeerPlugin() plugin.PeerBackend  { return b.pb }
func (b *PeerBackend) LAN() *LANCoordinator            { return b.lan }
func (b *PeerBackend) SupportsRuntimeGeneration() bool { return b.supportsRuntimeGeneration }
func (b *PeerBackend) SupportsSendSequence() bool      { return b.supportsSendSequence }

// NewPeerBackendForTest constructs a minimal PeerBackend for white-box tests.
func NewPeerBackendForTest(s *Service, id ids.Plugin, pb plugin.PeerBackend) *PeerBackend {
	b := &PeerBackend{s: s, id: id, pb: pb}
	if s != nil {
		b.Authority = s.authority(id)
		b.scheduler = NewScheduler[relaySharedBatch](s.rt.AdmitWorkers, &s.rt.Workers)
	}
	return b
}

// WakePeer asks the underlying peer relay bridge to wake peerID.
func (b *PeerBackend) WakePeer(peerID string) { b.wakePeer(peerID) }

// LockPush serializes with ApplyState pushes (used by concurrency tests).
func (b *PeerBackend) LockPush() func() {
	b.pm.Lock()
	return b.pm.Unlock
}

// SetPeerPluginForTest swaps the underlying PeerBackend plugin in tests.
func (b *PeerBackend) SetPeerPluginForTest(pb plugin.PeerBackend) { b.pb = pb }

func (b *PeerBackend) LinkSnapshots() map[string]rpc.PeerLinkStatus {
	insp, ok := b.pb.(plugin.PeerLinkInspector)
	if !ok {
		return nil
	}
	return insp.LinkSnapshots()
}

func (b *PeerBackend) PeerTransportPath(peerID string) string {
	insp, ok := b.pb.(plugin.PeerLinkInspector)
	if !ok {
		return ""
	}
	snaps := insp.LinkSnapshots()
	if st, found := snaps[peerID]; found && rpc.ValidLinkPath(st.Path) {
		return st.Path
	}
	return rpc.LinkPathUnknown
}

func (b *PeerBackend) SendSessionPath(peerID, connID string) string {
	if paths, ok := b.pb.(interface{ SendSessionPath(string, string) string }); ok {
		return paths.SendSessionPath(peerID, connID)
	}
	return b.PeerTransportPath(peerID)
}

func (b *PeerBackend) ProbePeers(ctx context.Context, peerIDs []string) ([]rpc.PeerLinkStatus, bool, error) {
	insp, ok := b.pb.(plugin.PeerLinkInspector)
	if !ok {
		return nil, false, nil
	}
	res, err := insp.ProbePeers(ctx, peerIDs)
	return res, true, err
}

func clipName(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func (s *Service) selfName() string {
	s.rt.Lock()
	defer s.rt.Unlock()
	return s.pol.SelfNameLocked()
}

func (b *PeerBackend) BindMsg() rpc.Bind {
	return rpc.Bind{
		BindingID: b.bindingID, SelfID: b.s.ident.DeviceID(), SelfName: clipName(b.s.selfName(), maxStateName),
		WireVersion: rpc.WireVersion, BackendID: string(b.id), TransportKind: string(TransportPeerSessions),
	}
}

func (b *PeerBackend) snapshot() (rpc.SyncState, error) {
	s := b.s
	s.rt.Lock()
	set := s.pol.Settings.Clone()
	up := s.rt.NetworkUp()
	gen := s.rt.NetworkGeneration()
	name := s.pol.SelfNameLocked()
	s.rt.Unlock()

	pol := set.BackendPolicy(b.id)
	st := rpc.SyncState{
		BackendID: string(b.id), BindingID: b.bindingID, Runtime: "active", DeviceName: clipName(name, maxStateName),
		SyncEnabled:       set.Sync.Enabled,
		Introduce:         set.Sync.Introductions,
		Policy:            rpc.BackendPolicy{Text: pol.Text, Images: pol.Images, Files: pol.Files, AutoFileMaxBytes: rpc.U64(max(pol.AutoFileMaxBytes, 0))},
		Limits:            rpc.StateLimits{MaxFileBytes: rpc.U64(max(set.Limits.FileByteLimit(), 0)), MaxTotalBytes: rpc.U64(max(set.Limits.MaxTotalBytes, 0))},
		NetworkGeneration: rpc.U64(gen),
		Peers:             []rpc.StatePeer{}, Rejected: []rpc.StateRejected{},
	}
	if !up {
		st.Runtime = "suspended"
	}
	ds, err := s.st.Devices()
	if err != nil {
		return st, err
	}
	for _, d := range ds {
		if d.Trust != store.TrustTrusted {
			continue
		}
		bd, berr := s.st.InstanceBinding(d.ID, string(b.id))
		if berr != nil || bd.State != store.BindingAuthorized || len(bd.Endpoint) == 0 || len(bd.Endpoint) > rpc.MaxPeerAddress {
			continue
		}
		st.Peers = append(st.Peers, rpc.StatePeer{
			ID: d.ID, Name: clipName(devices.Device{Name: d.Name, ReportedName: d.ReportedName}.DisplayName(), maxStateName),
			Address: string(bd.Endpoint), TrustRevision: rpc.U64(devices.Revision(d, bd)),
		})
	}
	rs, err := s.st.RevokedDevices()
	if err != nil {
		return st, err
	}
	for _, d := range rs {
		if len(st.Rejected) >= rpc.MaxStateRejected {
			break
		}
		st.Rejected = append(st.Rejected, rpc.StateRejected{ID: d.ID, RequestRevision: rpc.U64(d.Revision)})
	}
	sort.Slice(st.Peers, func(i, j int) bool { return st.Peers[i].ID < st.Peers[j].ID })
	sort.Slice(st.Rejected, func(i, j int) bool { return st.Rejected[i].ID < st.Rejected[j].ID })
	return st, nil
}

// Push delivers the current state if it differs from the confirmed one.
func (b *PeerBackend) Push(ctx context.Context) error {
	b.pm.Lock()
	defer b.pm.Unlock()
	st, err := b.snapshot()
	if err != nil {
		return err
	}
	if !b.Next(&st) {
		return nil
	}
	if err := b.pb.ApplyState(ctx, st); err != nil {
		return err
	}
	b.Confirm(st)
	return nil
}

// Inbound delegation to Receive / Devices:
func (b *PeerBackend) OpenReceive(ctx context.Context, o rpc.ReceiveOpen) (rpc.ReceiveGrant, error) {
	return b.s.inbound.OpenReceive(ctx, b, o)
}

func (b *PeerBackend) Receive(ctx context.Context, receiveID string, parts plugin.ReceiveParts) (string, error) {
	return b.s.inbound.Receive(ctx, b, receiveID, parts)
}

func (b *PeerBackend) Introduce(ctx context.Context, r rpc.Introduce) error {
	return b.s.inbound.Introduce(ctx, b, r)
}

func (s *Service) authority(id ids.Plugin) devices.Authority[operations.CatchupClipboard] {
	return devices.Authority[operations.CatchupClipboard]{
		Instance: string(id), Identity: s.ident, Store: s.st, Generation: s.rt.Generation,
		TrackReconnect: id == BackendTailcat,
		Network: func() (uint64, operations.CatchupClipboard) {
			s.rt.Lock()
			gen := s.rt.NetworkGeneration()
			s.rt.Unlock()
			var base operations.CatchupClipboard
			if s.inbound != nil {
				base = s.inbound.CatchupBaseline()
			}
			return gen, base
		},
		Redeem: func(t [32]byte, proof []byte) bool {
			return s.inbound != nil && s.inbound.PairUsedBy(id, t, proof)
		},
		Changed: s.deviceChanged, Refresh: s.RefreshPeerStates,
	}
}

func (b *PeerBackend) IdentityHelloWithRuntime(_ context.Context, r rpc.IdentityHello) (rpc.IdentityHelloResult, error) {
	if !b.supportsRuntimeGeneration {
		return b.Begin(r, 0)
	}
	b.s.rt.Lock()
	up, generation := b.s.rt.NetworkUp(), b.s.rt.Generation()
	b.s.rt.Unlock()
	if !up {
		return rpc.IdentityHelloResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	return b.Begin(r, generation)
}

func (s *Service) provideLocalDeviceInfo() plugin.DeviceInfo {
	var compat uint32
	if s.localCompat != nil {
		compat = s.localCompat()
	}
	return plugin.DeviceInfo{
		Kind:              string(s.localDeviceInfo.Kind),
		OS:                string(s.localDeviceInfo.OS),
		SyncCompatVersion: compat,
	}
}

func (b *PeerBackend) reportPeerDeviceInfo(connID, sessionToken string, raw plugin.DeviceInfo) {
	s := b.s
	release, gerr := s.rt.Admit(context.Background(), lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return
	}
	defer release()

	normalized := devices.NormalizeDeviceInfo(devices.DeviceInfo{Kind: devices.DeviceKind(raw.Kind), OS: devices.DeviceOS(raw.OS)})
	s.rt.Lock()
	defer s.rt.Unlock()
	if !s.rt.NetworkUp() {
		return
	}
	if peerID := b.RecordVersion(connID, sessionToken, s.rt.NetworkGeneration(), string(normalized.Kind), string(normalized.OS), raw.SyncCompatVersion); peerID != "" {
		s.ev.Publish([]events.ObjectRef{{Type: "device", ID: peerID}}, events.Devices)
	}
}

// ---- Service peer backend management ----

func (s *Service) PeerProcs() []*PeerBackend {
	s.peerProcsMu.RLock()
	defer s.peerProcsMu.RUnlock()
	return append([]*PeerBackend(nil), s.peerProcs...)
}

func (s *Service) AddPeerProc(b *PeerBackend) {
	s.peerProcsMu.Lock()
	s.peerProcs = append(s.peerProcs, b)
	s.peerProcsMu.Unlock()
}

func (s *Service) HasPeerProcsLocked() bool {
	s.peerProcsMu.RLock()
	defer s.peerProcsMu.RUnlock()
	return len(s.peerProcs) > 0
}

func (s *Service) SupportsRuntimeGenerationLocked() bool {
	s.peerProcsMu.RLock()
	defer s.peerProcsMu.RUnlock()
	return slices.ContainsFunc(s.peerProcs, func(b *PeerBackend) bool { return b.supportsRuntimeGeneration })
}

func (s *Service) SyncPeerStates() {
	for _, b := range s.PeerProcs() {
		ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
		if err := b.Push(ctx); err != nil && s.log != nil {
			s.log.Warn("pipeline.failed", "backend", string(b.id), "code", string(fault.As(err).Code))
		}
		cancel()
	}
}

func (s *Service) RefreshPeerStates() {
	s.rt.Lock()
	defer s.rt.Unlock()
	if s.rt.Stopping() || s.rt.Closing() {
		return
	}
	s.peerStateDirty = true
	if s.peerStateRefreshing {
		return
	}
	s.peerStateRefreshing = true
	s.rt.Workers.Go(func() {
		for {
			s.rt.Lock()
			if s.rt.Stopping() || !s.peerStateDirty {
				s.peerStateDirty, s.peerStateRefreshing = false, false
				s.rt.Unlock()
				return
			}
			s.peerStateDirty = false
			s.rt.Unlock()
			s.SyncPeerStates()
		}
	})
}

func (s *Service) PeerLinkSnapshots() map[ids.Plugin]map[string]rpc.PeerLinkStatus {
	procs := s.PeerProcs()
	if len(procs) == 0 {
		return nil
	}
	out := make(map[ids.Plugin]map[string]rpc.PeerLinkStatus, len(procs))
	for _, pb := range procs {
		if snaps := pb.LinkSnapshots(); len(snaps) > 0 {
			out[pb.id] = snaps
		}
	}
	return out
}

func (s *Service) PeerConnected(instanceID, deviceID string) bool {
	for _, pb := range s.PeerProcs() {
		if (instanceID == "" || string(pb.id) == instanceID) && pb.Connected(deviceID) {
			return true
		}
	}
	return false
}

func (s *Service) HasLivePeerVersion(binding store.Binding, d store.Device) bool {
	for _, pb := range s.PeerProcs() {
		if string(pb.id) == binding.InstanceID && pb.HasLivePeerVersion(binding, d) {
			return true
		}
	}
	return false
}

func (s *Service) PeerTransportPath(backendID ids.Plugin, peerID string) string {
	procs := s.PeerProcs()
	if peerID == "" || len(procs) == 0 {
		return ""
	}
	var fallback string
	for _, pb := range procs {
		if backendID != "" && pb.id != backendID {
			continue
		}
		tp := pb.PeerTransportPath(peerID)
		if IsKnownTransportPath(tp) {
			return tp
		}
		if tp != "" && fallback == "" {
			fallback = tp
		}
	}
	return fallback
}

func (s *Service) PushRelayProfiles() {
	for _, pp := range s.PeerProcs() {
		if bridge, ok := pp.pb.(plugin.PeerRelayBridge); ok {
			bridge.PushRelayProfiles()
		}
	}
}

func (s *Service) HandoffBridge(backendID ids.Plugin) plugin.PeerRelayHandoffBridge {
	for _, pp := range s.PeerProcs() {
		if backendID != "" && pp.id != backendID {
			continue
		}
		if hb, ok := pp.pb.(plugin.PeerRelayHandoffBridge); ok {
			return hb
		}
	}
	return nil
}

func (s *Service) SendClipAck(backendID ids.Plugin, peerID, transferID, status string) {
	if hb := s.HandoffBridge(backendID); hb != nil {
		hb.SendRelayClipAck(peerID, transferID, status)
	}
}

func (s *Service) ChannelBackendInfo(id ids.Plugin) (bool, bool, plugin.ChannelLeaver) {
	b := s.ChannelBackend(id)
	if b == nil {
		return false, false, nil
	}
	lv, _ := b.SyncBackend().(plugin.ChannelLeaver)
	return true, b.Spec().RemoteRevocation, lv
}

// ConnectPeerPlugin wraps an initialized PeerBackend plugin with Delivery's
// authority, scheduler, Relay callbacks, device info, catch-up, and LAN Direct.
func (s *Service) ConnectPeerPlugin(id ids.Plugin, implID string, builtin bool, raw plugin.Plugin, peerAware plugin.PeerBackend) *PeerBackend {
	pp := &PeerBackend{
		s: s, id: id, implementation: implID, pb: peerAware, bindingID: ids.Hex(32),
		Authority: s.authority(id),
		scheduler: NewScheduler[relaySharedBatch](s.rt.AdmitWorkers, &s.rt.Workers),
	}
	if generations, ok := raw.(interface{ SupportsPeerRuntimeGeneration() bool }); ok && builtin {
		pp.supportsRuntimeGeneration = generations.SupportsPeerRuntimeGeneration()
	}
	if sequencing, ok := raw.(interface{ SupportsSendSequence() bool }); ok && builtin {
		pp.supportsSendSequence = sequencing.SupportsSendSequence()
	}
	if probe, ok := raw.(interface {
		CheckSendSession(context.Context, string, string) error
		SetPeerPongHandler(func(string, string))
	}); ok && builtin {
		pp.checkSendSession = probe.CheckSendSession
		probe.SetPeerPongHandler(pp.clearP2PSlow)
	}
	if aa, ok := raw.(plugin.PeerAuthorityAware); ok {
		aa.SetPeerAuthority(pp)
	}
	if ra, ok := raw.(plugin.PeerReceiverAware); ok {
		ra.SetPeerReceiver(pp)
	}
	if la, ok := raw.(plugin.PeerLinkCallbackAware); ok {
		la.SetLinkStatusChanged(func(peerID string) {
			if peerID != "" {
				s.deviceChanged(peerID)
			}
		})
	}
	if s.Relay != nil {
		s.connectPluginRelay(raw, builtin, pp)
	}
	if db, ok := raw.(plugin.PeerDeviceInfoBridge); ok && builtin {
		db.SetDeviceInfoCallbacks(s.provideLocalDeviceInfo, pp.reportPeerDeviceInfo)
	}
	if cb, ok := raw.(plugin.PeerCatchupBridge); ok && builtin && pp.id == BackendTailcat {
		cb.SetPeerCatchupCallbacks(plugin.PeerCatchupCallbacks{
			CanQuery: pp.canQueryCatchup, Offer: pp.offerCatchup, Request: pp.requestCatchup,
			Resend: pp.resendCatchup, Report: s.reportCatchupLookup,
		})
	}
	if bridge, ok := raw.(lan.Bridge); ok && builtin {
		pp.lan = newLANCoordinator(pp, bridge)
	}
	return pp
}

func (s *Service) connectPluginRelay(raw plugin.Plugin, builtin bool, pp *PeerBackend) {
	if rb, ok := raw.(plugin.PeerRelayBridge); ok {
		rb.SetRelayCallbacks(s.Relay.ProvideProfile, s.Relay.OnPeerProfile)
		if fleet, ok := raw.(plugin.PeerRelayFleetBridge); ok {
			fleet.SetRelayFleetCallbacks(s.Relay.ProvideFleetProfile, s.Relay.OnFleetProfile)
		}
		if bridge, ok := raw.(interface {
			SetRelayWithdrawalCallbacks(disabled func() bool, withdraw func(string))
		}); ok && builtin {
			bridge.SetRelayWithdrawalCallbacks(s.Relay.ProfileDisabled, s.Relay.WithdrawPeerProfile)
		}
	}
	if hb, ok := raw.(plugin.PeerRelayHandoffBridge); ok {
		hb.SetRelayHandoffCallbacks(
			func(peerID string, offer plugin.RelayHandoffOffer) plugin.RelayHandoffAck {
				return s.inbound.OnRelayHandoffOffer(peerID, offer)
			},
			func(peerID, transferID string, index int, ciphertext []byte) plugin.RelayChunkAck {
				return s.inbound.OnRelayHandoffChunk(peerID, transferID, index, ciphertext, unknownReceiveDuration)
			},
			s.Relay.OnPeerConnected,
			nil,
		)
		if timed, ok := raw.(interface {
			SetTimedRelayHandoffChunkReceiver(func(string, string, int, []byte, time.Duration) plugin.RelayChunkAck)
		}); ok && builtin {
			timed.SetTimedRelayHandoffChunkReceiver(func(peerID, transferID string, index int, ciphertext []byte, d time.Duration) plugin.RelayChunkAck {
				return s.inbound.OnRelayHandoffChunk(peerID, transferID, index, ciphertext, d)
			})
		}
	}
	if bridge, ok := raw.(hedgeBridge); ok && builtin {
		bridge.SetHedgeHandler(pp.handleHedgeControl)
	}
}

// ---- LAN Direct coordinator & Service controls ----

type LANCoordinator struct {
	*PeerBackend
	Bridge *lan.Transport
}

func newLANCoordinator(b *PeerBackend, bridge lan.Bridge) *LANCoordinator {
	l := &LANCoordinator{PeerBackend: b}
	l.Bridge = lan.New(bridge, l, l, l.admitWork, &b.s.rt.Workers)
	return l
}

func (l *LANCoordinator) admitWork(lifetime context.Context) (context.Context, context.CancelFunc) {
	s := l.s
	if !s.rt.AdmitWorkers(1) {
		return nil, nil
	}
	s.rt.Lock()
	runtime := s.rt.Transfers()
	s.rt.Unlock()
	if runtime == nil {
		s.rt.Workers.Done()
		return nil, nil
	}
	return lifecycle.DeriveContext(runtime, lifetime)
}

// LANSweepEvery controls Delivery's independent LAN temporary-state cleanup cadence.
var LANSweepEvery = 30 * time.Second

func (s *Service) SweepLAN() {
	if s.hasLANDestination && !s.migrationMode {
		_ = landirect.Sweep(s.lanStateDir())
	}
}

// ScheduleLANSweepLocked arms Delivery's own periodic LAN sweep timer under rt.Lock.
func (s *Service) ScheduleLANSweepLocked() {
	s.StopLANSweepLocked()
	s.lanSweepTimer = time.AfterFunc(LANSweepEvery, s.lanSweepTick)
}

// StopLANSweepLocked stops Delivery's periodic LAN sweep timer under rt.Lock.
func (s *Service) StopLANSweepLocked() {
	if s.lanSweepTimer != nil {
		s.lanSweepTimer.Stop()
		s.lanSweepTimer = nil
	}
}

func (s *Service) lanSweepTick() {
	s.rt.Lock()
	if s.rt.Phase() != lifecycle.LifecycleRunning {
		s.rt.Unlock()
		return
	}
	s.rt.Workers.Add(1)
	s.rt.Unlock()
	defer s.rt.Workers.Done()

	s.SweepLAN()

	s.rt.Lock()
	if s.rt.Phase() == lifecycle.LifecycleRunning {
		s.ScheduleLANSweepLocked()
	}
	s.rt.Unlock()
}

func (s *Service) lanEnabledLocked() bool {
	settings := s.pol.Settings.Sync
	return s.rt.Phase() == lifecycle.LifecycleRunning && s.rt.NetworkUp() && settings.Enabled && settings.LanDirect.Enabled
}

func (s *Service) eachLAN(procs []*PeerBackend, fn func(*PeerBackend)) {
	for _, b := range procs {
		if b.lan != nil {
			fn(b)
		}
	}
}

func (s *Service) ReconcileLAN(networkChanged bool) {
	s.rt.Lock()
	defer s.rt.Unlock()
	enabled := s.lanEnabledLocked()
	s.eachLAN(s.peerProcs, func(b *PeerBackend) { b.lan.Bridge.Reconcile(enabled, networkChanged) })
}

func (s *Service) StopLANBinding(backend, peer string, inboundOnly, revoked bool) {
	s.eachLAN(s.PeerProcs(), func(b *PeerBackend) {
		if string(b.id) == backend {
			b.lan.Bridge.StopPeer(peer, inboundOnly, revoked)
		}
	})
}

func (s *Service) StopLANPeer(deviceID string) {
	s.eachLAN(s.PeerProcs(), func(b *PeerBackend) { b.lan.Bridge.StopPeer(deviceID, false, true) })
}

func (s *Service) StopAllLANLocked(keepAvailable bool) {
	s.eachLAN(s.PeerProcs(), func(b *PeerBackend) { b.lan.Bridge.Stop(keepAvailable) })
}

func (s *Service) StopLANOnPolicyChangeLocked(lanDisabled bool) {
	s.eachLAN(s.PeerProcs(), func(b *PeerBackend) {
		if lanDisabled || !s.pol.BackendPolicyLocked(b.id).Files {
			b.lan.Bridge.Stop(!lanDisabled)
		}
	})
}

func (s *Service) RefreshLANDirect(b store.Binding) {
	for _, backend := range s.PeerProcs() {
		if backend.lan == nil || string(backend.id) != b.InstanceID {
			continue
		}
		if conn, ok := backend.lan.Bridge.LANDirectSession(b.DeviceID); ok {
			backend.lan.Bridge.Announce(nil, b.DeviceID, conn)
		}
	}
}

func (l *LANCoordinator) Sessions() map[string]string {
	sessions := make(map[string]string)
	for _, s := range l.LiveTargets() {
		sessions[s.Peer] = s.Connection
	}
	return sessions
}

func (l *LANCoordinator) Introduction(peer, session string, revision uint64) string {
	if s, _ := l.Snapshot(session); s.Connection != "" && s.Peer == peer && s.Trust == revision {
		return s.Binding
	}
	return ""
}

func (l *LANCoordinator) Trusted(peer string) (lan.Binding, bool) {
	binding, revision, ok := l.TrustedBinding(peer)
	return lan.Binding{ID: binding.ID, Revision: revision}, ok && binding.SyncEnabled
}

func (l *LANCoordinator) FilePolicy(peer string, inbound bool) lan.Failure {
	l.s.rt.Lock()
	defer l.s.rt.Unlock()
	return l.FilePolicyLocked(peer, inbound)
}

func (l *LANCoordinator) FilePolicyLocked(peer string, inbound bool) lan.Failure {
	if !l.s.lanEnabledLocked() {
		return lan.SyncDisabled
	}
	b, err := l.s.st.InstanceBinding(peer, string(l.id))
	if err != nil || !b.SyncEnabled {
		return lan.SyncDisabled
	}
	rules := policy.Rules(l.s.pol.BackendPolicyLocked(l.id))
	if inbound {
		rules = rules.Restrict(policy.Receive, b.Policy)
	}
	if !rules.Files {
		return lan.FilesDisabled
	}
	return ""
}

func (s *Service) LANFilePolicyLocked(backendID ids.Plugin, peer string, inbound bool) lan.Failure {
	for _, pb := range s.PeerProcs() {
		if pb.id == backendID && pb.lan != nil {
			return pb.lan.FilePolicyLocked(peer, inbound)
		}
	}
	return lan.SyncDisabled
}

func (l *LANCoordinator) OpenClip(ctx context.Context, c *lan.Conn, msg rpc.Clip) (rpc.ReceiveGrant, error) {
	return l.s.inbound.OpenLANClip(ctx, l.PeerBackend, c, msg)
}

func (l *LANCoordinator) ClipReceived(peer, transfer, view string) bool {
	return l.s.inbound.LANClipReceived(peer, transfer, view)
}

func (l *LANCoordinator) File(peer, transfer string) lan.Inbox {
	return l.s.inbound.LANFile(l.PeerBackend, peer, transfer)
}

func (l *LANCoordinator) sendClip(ctx context.Context, c *lan.Conn, v BackendView, k Target, msgClip rpc.Clip, h DispatchReporter) (transferFact, error) {
	src := &peerSendSource{b: l.PeerBackend, v: v, local: c, h: h, key: k, totalBytes: v.Set.Total, partCount: len(v.Set.Parts)}
	defer src.close()
	msg := peerSendMessage(v, k.ID, "", "", msgClip, l.id)
	result, err := c.SendClip(ctx, msg, src, src.authorized)
	if err != nil {
		return transferFact{Receipt: ReceiptStage(result.ReceiptStage)}, err
	}
	return transferFact{Receipt: ReceiptStage(PeerReceipt(result, true)), Reason: result.Reason}, nil
}

func (s *Service) dispatchLAN(ctx context.Context, h *DispatchHost, backends []Backend, view BackendView, preparation *SubmissionDispatch) (ids.Operation, operations.SyncDisposition, []BackendSubmissionResult, *fault.Error, *fault.Error) {
	for _, backend := range backends {
		b, ok := backend.(*PeerBackend)
		if !ok || b.lan == nil {
			continue
		}
		res := BackendSubmissionResult{BackendID: b.id, Disposition: BackendFailed}
		catalog, err := PlanLANFiles(ctx, h.Content)
		if err != nil {
			res.Error = err
			return "", operations.SyncFailed, []BackendSubmissionResult{res}, err, nil
		}
		s.cs.Hold(h.Content)
		queued, err := preparation.Offer(h, func(host *DispatchHost) (bool, *fault.Error) {
			err := b.lan.submit(view.WorkContext, h.Req.DeviceIDs, catalog, host)
			return err == nil, err
		})
		if queued {
			res.Disposition = BackendQueued
		} else {
			res.Error = err
		}
		if preparation == nil {
			h.EndDispatch(nil)
		}
		return s.Aggregate(h, []BackendSubmissionResult{res})
	}
	return "", operations.SyncFailed, nil, fault.New(fault.Unsupported, "no LAN Direct backend is available"), nil
}

func (l *LANCoordinator) submit(lifetime context.Context, devs []ids.Device, catalog *lan.Catalog, h *DispatchHost) *fault.Error {
	if catalog.Empty() || len(devs) == 0 {
		return fault.New(fault.InvalidArgument, "LAN Direct requires files and selected devices")
	}
	selection := make([]Target, 0, len(devs))
	for _, peer := range devs {
		selection = append(selection, Target{Backend: l.id, Kind: TargetDevice, ID: string(peer)})
	}
	if err := h.Register(selection); err != nil {
		return err
	}
	for _, target := range selection {
		h.Report(target, Update{Route: RouteLANDirect})
		l.Bridge.SendFiles(lifetime, target.ID, catalog, func(p lan.Progress) {
			switch p.Phase {
			case lan.Failed:
				h.Report(target, Update{State: TargetFailed, Cause: LANReason(p.Failure)})
			case lan.Sending:
				h.Report(target, Update{State: TargetSending})
			case lan.Verified, lan.Received:
				h.Report(target, Update{Progress: &TransferProgress{BytesSent: p.Bytes, TotalBytes: catalog.Total, PartCount: catalog.Files}})
				if p.Phase == lan.Received {
					h.Report(target, Update{State: TargetSent, Receipt: ReceiptStageRemoteReceived})
				}
			}
		})
	}
	return nil
}

// ---- Catch-up candidate reservation ----

func (s *Service) PrepareCatchupCandidate(ctx context.Context, origin operations.Origin, localOnly, hasHistory, hasSelection, persist, syncAllowed bool, c *content.Object) (uint64, store.CatchupCandidate) {
	if origin != operations.OriginClipboard || localOnly || hasHistory || hasSelection || !persist || !syncAllowed || !catchupText(c) {
		return 0, store.CatchupCandidate{}
	}
	s.rt.Lock()
	set := s.pol.Settings
	enabled := s.rt.NeedRunningLocked() == nil && set.Sync.Enabled && set.Sync.Automatic &&
		s.pol.BackendPolicyLocked(BackendTailcat).Text && c.Total <= set.Limits.MaxTotalBytes &&
		slices.ContainsFunc(s.PeerProcs(), func(b *PeerBackend) bool { return b.id == BackendTailcat })
	s.rt.Unlock()
	if !enabled {
		return 0, store.CatchupCandidate{}
	}
	seq, err := s.st.NextSendSequence(ctx)
	if err != nil {
		return 0, store.CatchupCandidate{}
	}
	return seq, store.CatchupCandidate{ID: wire.NewID(), Sequence: seq}
}

func catchupText(c *content.Object) bool {
	return len(c.Parts) == 1 && c.Parts[0].Desc.Kind == content.PartRepresentation && c.Parts[0].Desc.MIME == clip.Text && c.Total <= wire.MaxPartBytes
}

func (s *Service) CatchupCandidate(ctx context.Context, binding store.Binding) (store.CatchupCandidate, error) {
	return s.st.CatchupCandidate(ctx, binding, history.Now().UnixMilli())
}
