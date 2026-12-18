package delivery

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/transport"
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

// PeerInbound is the narrow transport-ingress interface implemented by Receive
// and Devices for inbound frames arriving on a peer backend.
type PeerInbound interface {
	OpenReceive(ctx context.Context, b devices.ReceiveSource, o rpc.ReceiveOpen) (rpc.ReceiveGrant, error)
	Receive(ctx context.Context, id api.PluginID, receiveID string, parts plugin.ReceiveParts) (string, error)

	HedgeResult(peer, id, view string) string
	OpenLANClip(ctx context.Context, b devices.ReceiveSource, c *lan.Conn, clip rpc.Clip) (rpc.ReceiveGrant, error)
	LANClipReceived(peer, transfer, view string) bool
	LANFile(id api.PluginID, policyLocked func(string, bool) lan.Failure, peer, transfer string) lan.Inbox
	OnRelayHandoffOffer(peerID string, offer plugin.RelayHandoffOffer) plugin.RelayHandoffAck
	OnRelayHandoffChunk(peerID, transferID string, index int, ciphertext []byte, duration time.Duration) plugin.RelayChunkAck
	CatchupBaseline() operations.CatchupClipboard
	RememberCatchup(peer api.DeviceID, candidateID string, sourceSeq uint64, baseline operations.CatchupClipboard, traceID string, expiresAt time.Time)
}

// PeerBackend is an out-of-process peer_sessions sync backend driven by Delivery.
type PeerBackend struct {
	controls       Controls
	s              *Service
	implementation string
	id             api.PluginID
	pb             plugin.PeerBackend
	bindingID      string
	lan            *LANCoordinator

	originalImages            bool // Only the trusted built-in transport can negotiate these formats.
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

func (b *PeerBackend) allowsOriginalImages() bool      { return b.originalImages }
func (b *PeerBackend) ID() api.PluginID                { return b.id }
func (b *PeerBackend) ImplementationID() string        { return b.implementation }
func (b *PeerBackend) Kind() api.TransportKind         { return api.TransportPeerSessions }
func (b *PeerBackend) PeerPlugin() plugin.PeerBackend  { return b.pb }
func (b *PeerBackend) LAN() *LANCoordinator            { return b.lan }
func (b *PeerBackend) SupportsRuntimeGeneration() bool { return b.supportsRuntimeGeneration }
func (b *PeerBackend) SupportsSendSequence() bool      { return b.supportsSendSequence }

// WakePeer asks the underlying peer relay bridge to wake peerID.
func (b *PeerBackend) WakePeer(peerID string) { b.wakePeer(peerID) }

// LockPush serializes with ApplyState pushes (used by concurrency tests).
func (b *PeerBackend) LockPush() func() {
	b.pm.Lock()
	return b.pm.Unlock
}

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
	path, _ := b.sendSessionEvidence(peerID, connID)
	return path
}

func (b *PeerBackend) sendSessionEvidence(peerID, connID string) (string, string) {
	if paths, ok := b.pb.(interface {
		SendSessionEvidence(string, string) (string, string)
	}); ok {
		return paths.SendSessionEvidence(peerID, connID)
	}
	if paths, ok := b.pb.(interface{ SendSessionPath(string, string) string }); ok {
		return paths.SendSessionPath(peerID, connID), ""
	}
	return b.PeerTransportPath(peerID), ""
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
		WireVersion: rpc.WireVersion, BackendID: string(b.id), TransportKind: string(api.TransportPeerSessions),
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
		Limits:            rpc.StateLimits{MaxFileBytes: rpc.U64(max(policy.FileByteLimit(set.Limits), 0)), MaxTotalBytes: rpc.U64(max(set.Limits.MaxTotalBytes, 0))},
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
			ID: d.ID, Name: clipName(api.Device{Name: d.Name, ReportedName: d.ReportedName}.DisplayName(), maxStateName),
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
	return b.s.inbound.Receive(ctx, b.id, receiveID, parts)
}

func (b *PeerBackend) Introduce(ctx context.Context, r rpc.Introduce) error {
	return b.s.introduce(b, r)
}

func (s *Service) authority(id api.PluginID) devices.Authority[operations.CatchupClipboard] {
	return devices.Authority[operations.CatchupClipboard]{
		Instance: string(id), Identity: s.ident, Store: s.st, Generation: s.rt.Generation,
		TrackReconnect: id == api.BackendTailcat,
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
			return s.pairUsedBy != nil && s.pairUsedBy(id, t, proof)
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

	normalized := devices.NormalizeDeviceInfo(api.DeviceInfo{Kind: api.DeviceKind(raw.Kind), OS: api.DeviceOS(raw.OS)})
	s.rt.Lock()
	defer s.rt.Unlock()
	if !s.rt.NetworkUp() {
		return
	}
	if peerID := b.RecordVersion(connID, sessionToken, s.rt.NetworkGeneration(), string(normalized.Kind), string(normalized.OS), raw.SyncCompatVersion); peerID != "" {
		s.ev.Publish([]api.ObjectRef{{Type: "device", ID: peerID}}, api.EventDevices)
	}
}

// PeerSet retains the typed backend instances. Links exposes only connection
// capabilities and never holds the registry lock across a plugin call.
type PeerSet struct {
	peerProcsMu sync.RWMutex
	peerProcs   []*PeerBackend
}

func (s *PeerSet) Links(yield func(transport.Peer) bool) {
	for _, b := range s.PeerProcs() {
		if !yield(b) {
			return
		}
	}
}

func (s *PeerSet) PeerProcs() []*PeerBackend {
	s.peerProcsMu.RLock()
	defer s.peerProcsMu.RUnlock()
	return append([]*PeerBackend(nil), s.peerProcs...)
}

func (s *PeerSet) AddPeerProc(b *PeerBackend) {
	s.peerProcsMu.Lock()
	s.peerProcs = append(s.peerProcs, b)
	s.peerProcsMu.Unlock()
}

func (s *PeerSet) HasPeerProcsLocked() bool {
	s.peerProcsMu.RLock()
	defer s.peerProcsMu.RUnlock()
	return len(s.peerProcs) > 0
}

func (s *PeerSet) SupportsRuntimeGenerationLocked() bool {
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

func (s *Service) PeerLinkSnapshots() map[api.PluginID]map[string]rpc.PeerLinkStatus {
	procs := s.PeerProcs()
	if len(procs) == 0 {
		return nil
	}
	out := make(map[api.PluginID]map[string]rpc.PeerLinkStatus, len(procs))
	for _, pb := range procs {
		if snaps := pb.LinkSnapshots(); len(snaps) > 0 {
			out[pb.id] = snaps
		}
	}
	return out
}

func (s *Service) PeerConnected(instanceID, deviceID string) bool {
	if instanceID == api.LANInstance {
		return s.Nearby.Connected(deviceID)
	}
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

func (s *PeerSet) PushRelayProfiles() {
	for _, pp := range s.PeerProcs() {
		if bridge, ok := pp.pb.(plugin.PeerRelayBridge); ok {
			bridge.PushRelayProfiles()
		}
	}
}

func (s *Service) ChannelBackendInfo(id api.PluginID) (bool, bool, plugin.ChannelLeaver) {
	b := s.ChannelBackend(id)
	if b == nil {
		return false, false, nil
	}
	lv, _ := b.SyncBackend().(plugin.ChannelLeaver)
	return true, b.Spec().RemoteRevocation, lv
}

// ConnectPeerPlugin wraps an initialized PeerBackend plugin with Delivery's
// authority, scheduler, Relay callbacks, device info, catch-up, and LAN Direct.
func (s *Service) ConnectPeerPlugin(id api.PluginID, implID string, builtin bool, raw plugin.Plugin, peerAware plugin.PeerBackend) *PeerBackend {
	pp := &PeerBackend{
		s: s, id: id, implementation: implID, pb: peerAware, bindingID: ids.Hex(32),
		originalImages: builtin && id == api.BackendTailcat,
		Authority:      s.authority(id),
		scheduler:      NewScheduler[relaySharedBatch](s.rt.AdmitWorkers, &s.rt.Workers),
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
	if cb, ok := raw.(plugin.PeerCatchupBridge); ok && builtin && pp.id == api.BackendTailcat {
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
	if s.rt.Phase() != api.LifecycleRunning {
		s.rt.Unlock()
		return
	}
	s.rt.Workers.Add(1)
	s.rt.Unlock()
	defer s.rt.Workers.Done()

	s.SweepLAN()

	s.rt.Lock()
	if s.rt.Phase() == api.LifecycleRunning {
		s.ScheduleLANSweepLocked()
	}
	s.rt.Unlock()
}

func (b *PeerBackend) syncSettings() api.SyncSettings {
	b.s.rt.Lock()
	defer b.s.rt.Unlock()
	return b.s.pol.Settings.Sync
}

func (s *Service) lanEnabledLocked() bool {
	settings := s.pol.Settings.Sync
	return s.rt.Phase() == api.LifecycleRunning && s.rt.NetworkUp() && settings.Enabled && policy.LanListenerEnabled(settings)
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
	s.eachLAN(s.PeerProcs(), func(b *PeerBackend) { b.lan.Bridge.Reconcile(enabled, networkChanged) })
}

func (s *Service) StopLANBinding(backend, peer string, inboundOnly, revoked bool) {
	if backend == api.LANInstance {
		s.Nearby.Stop(peer)
		return
	}
	s.eachLAN(s.PeerProcs(), func(b *PeerBackend) {
		if string(b.id) == backend {
			b.lan.Bridge.StopPeer(peer, inboundOnly, revoked)
		}
	})
}

func (s *Service) StopLANPeer(deviceID string) {
	s.Nearby.Stop(deviceID)
	s.eachLAN(s.PeerProcs(), func(b *PeerBackend) { b.lan.Bridge.StopPeer(deviceID, false, true) })
}

func (s *Service) StopAllLANLocked() {
	s.Nearby.Stop("")
	s.eachLAN(s.PeerProcs(), func(b *PeerBackend) { b.lan.Bridge.Stop(false) })
}

func (s *Service) StopLANOnPolicyChangeLocked(lanDisabled bool) {
	if lanDisabled {
		s.Nearby.Stop("")
	} else if !s.pol.BackendPolicyLocked(api.LANInstance).Files {
		s.Nearby.StopFiles()
	}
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

func (b *PeerBackend) OpenClip(ctx context.Context, c *lan.Conn, msg rpc.Clip) (rpc.ReceiveGrant, error) {
	return b.s.inbound.OpenLANClip(ctx, b, c, msg)
}

func (b *PeerBackend) ClipReceived(peer, transfer, view string) bool {
	return b.s.inbound.LANClipReceived(peer, transfer, view)
}

func (l *LANCoordinator) File(peer, transfer string) lan.Inbox {
	return l.s.inbound.LANFile(l.id, l.FilePolicyLocked, peer, transfer)
}

type localClip interface {
	Peer() string
	Binding() lan.Binding
	Authorized() bool
	SendClip(context.Context, rpc.Send, plugin.SendSource, func() bool) (rpc.SendResult, error)
}

func (d *peerTarget) sendClip(ctx context.Context, c localClip) (Fact, error) {
	d.h.Report(d.key, Update{Route: api.RouteLANDirect})
	d.log.Route(ctx, string(api.RouteLANDirect), "local")
	d.attempt = time.Now()
	v := d.view
	src := &peerSendSource{b: d.b, v: v, local: c, h: d.h, key: d.key, totalBytes: v.Set.Total, partCount: len(v.Set.Parts)}
	defer src.close()
	msg := peerSendMessage(v, d.key.ID, "", "", d.clip, d.b.id)
	result, err := c.SendClip(ctx, msg, src, src.authorized)
	fact := Fact{Route: api.RouteLANDirect, Receipt: api.ReceiptStage(result.ReceiptStage)}
	if _, uncertain := src.evidence(); err != nil && uncertain && ctx.Err() == nil {
		fact.PossibleCommit = true
		return fact, fault.New(api.CodeTimeout, "peer delivery receipt is unconfirmed")
	}
	if err == nil {
		fact.Receipt, fact.Reason = api.ReceiptStage(PeerReceipt(result, true)), result.Reason
	}
	return fact, err
}

func (s *Service) dispatchLAN(ctx context.Context, d *Dispatch, backends []Backend, view BackendView) PreparedDispatch {
	for _, backend := range backends {
		b, ok := backend.(*PeerBackend)
		if !ok || b.lan == nil {
			continue
		}
		res := operations.BackendSubmissionResult{BackendID: b.id, Disposition: api.BackendFailed}
		catalog, err := PlanLANFiles(ctx, d.content)
		if err != nil {
			res.Error = err
			return PreparedDispatch{Disposition: api.SyncFailed, Results: []operations.BackendSubmissionResult{res}, SyncError: err}
		}
		d.holdContent()
		queued, err := d.offer(func(host DispatchReporter) (bool, *fault.Error) {
			err := b.lan.submit(view.WorkContext, d.req.DeviceIDs, catalog, host)
			return err == nil, err
		})
		if queued {
			res.Disposition = api.BackendQueued
		} else {
			res.Error = err
		}
		return s.finishPrepared(d, []operations.BackendSubmissionResult{res})
	}
	return PreparedDispatch{Disposition: api.SyncFailed, SyncError: fault.New(api.CodeUnsupported, "no LAN Direct backend is available")}
}

func (l *LANCoordinator) submit(lifetime context.Context, devs []api.DeviceID, catalog *lan.Catalog, h DispatchReporter) *fault.Error {
	if catalog.Empty() || len(devs) == 0 {
		return fault.New(api.CodeInvalidArgument, "LAN Direct requires files and selected devices")
	}
	selection := make([]Target, 0, len(devs))
	for _, peer := range devs {
		selection = append(selection, Target{Backend: l.id, Kind: api.TargetDevice, ID: string(peer)})
	}
	if err := h.Register(selection); err != nil {
		return err
	}
	for _, target := range selection {
		h.Report(target, Update{Route: api.RouteLANDirect})
		l.Bridge.SendFiles(lifetime, target.ID, catalog, func(p lan.Progress) {
			switch p.Phase {
			case lan.Failed:
				h.Report(target, Update{State: api.TargetFailed, Cause: lan.Reason(p.Failure)})
			case lan.Sending:
				h.Report(target, Update{State: api.TargetSending})
			case lan.Verified, lan.Received:
				h.Report(target, Update{Progress: &api.TransferProgress{BytesSent: p.Bytes, TotalBytes: catalog.Total, PartCount: catalog.Files}})
				if p.Phase == lan.Received {
					h.Report(target, Update{State: api.TargetSent, Receipt: api.ReceiptStageRemoteReceived})
				}
			}
		})
	}
	return nil
}

// ---- Catch-up candidate reservation ----

// PrepareCatchupCandidate runs only for persistent submissions. An empty
// candidate permits ordinary dispatch only when reservation did not fail.
func (s *Service) PrepareCatchupCandidate(ctx context.Context, origin api.Origin, localOnly, hasHistory, hasSelection, syncAllowed bool, c *content.Object) (store.CatchupCandidate, *fault.Error) {
	if origin != api.OriginClipboard || localOnly || hasHistory || hasSelection || !syncAllowed || !catchupText(c) {
		return store.CatchupCandidate{}, nil
	}
	s.rt.Lock()
	set := s.pol.Settings
	enabled := s.rt.NeedRunningLocked() == nil && set.Sync.Enabled && set.Sync.Automatic &&
		s.pol.BackendPolicyLocked(api.BackendTailcat).Text && c.Total <= set.Limits.MaxTotalBytes &&
		slices.ContainsFunc(s.PeerProcs(), func(b *PeerBackend) bool { return b.id == api.BackendTailcat })
	s.rt.Unlock()
	if !enabled {
		return store.CatchupCandidate{}, nil
	}
	seq, err := s.st.NextSendSequence(ctx)
	if err != nil {
		return store.CatchupCandidate{}, history.StoreError(err)
	}
	return store.CatchupCandidate{ID: wire.NewID(), Sequence: seq}, nil
}

func catchupText(c *content.Object) bool {
	return len(c.Parts) == 1 && c.Parts[0].Desc.Kind == api.PartRepresentation && c.Parts[0].Desc.MIME == clip.Text && c.Total <= wire.MaxPartBytes
}

func (s *Service) CatchupCandidate(ctx context.Context, binding store.Binding) (store.CatchupCandidate, error) {
	return s.st.CatchupCandidate(ctx, binding, history.Now().UnixMilli())
}
