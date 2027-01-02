package devices

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Hooks connects Devices to transport, runtime, and sibling cleanup without cycles.
type Hooks struct {
	ServeInvite            func(*LANSession)
	PeerLinks              func() map[api.PluginID]map[string]rpc.PeerLinkStatus
	PeerConnected          func(instanceID, deviceID string) bool
	HasLivePeerVersion     func(binding store.Binding, d store.Device) bool
	RelayRouteReady        func(deviceID string) bool
	SyncPeerStates         func()
	ResetDeviceSessions    func(deviceID string)
	StopLANPeer            func(deviceID string)
	RevokeRelayPeer        func(deviceID string, remove bool)
	OnBindingRemovedLocked func(b store.Binding)
	OnDeviceRevokedLocked  func(deviceID string)
	OnDeviceChanged        func(id string)
	OnCandidateChanged     func(id string)
	OnChannelChanged       func(id string)
	ChannelBackend         func(id api.PluginID) (exists, remoteRevocation bool, leaver plugin.ChannelLeaver)
}

// Service owns persisted device trust, bindings, channels, pairing offers,
// and candidate projections/retries.
type Service struct {
	invite      inviteRuntime
	lanMu       sync.Mutex
	lanPending  map[string]*lanRequest
	st          *store.Store
	ident       *identity.Identity
	instance    ids.Instance
	localCompat func() uint32
	obs         *observability.Service
	mu          *sync.Mutex
	hooks       Hooks

	rt                  *lifecycle.Lifetime
	ev                  *events.Stream
	ops                 *operations.Index
	pol                 *syncpolicy.Store
	offers              *Offers
	transport           PairingTransport
	pluginChanges       *sync.Mutex
	retries             Retries
	candidateRetryTimer *time.Timer // guarded by rt.Lock
}

func NewService(st *store.Store, ident *identity.Identity, instance ids.Instance, localCompat func() uint32, obs *observability.Service, mu *sync.Mutex, hooks Hooks) *Service {
	return &Service{
		st: st, ident: ident, instance: instance, localCompat: localCompat,
		obs: obs, mu: mu, hooks: hooks,
	}
}

func (s *Service) peerLinks() map[api.PluginID]map[string]rpc.PeerLinkStatus {
	return s.hooks.PeerLinks()
}

func (s *Service) peerSyncCompatibility(d store.Device, bindings []store.Binding) *api.SyncCompatibility {
	compatibility := &api.SyncCompatibility{
		LocalVersion: s.localCompat(), PeerVersion: d.PeerSyncCompatVersion,
		PeerVersionObservedMS: d.PeerSyncVersionObservedMS, Status: api.SyncCompatibilityUnknown,
	}
	if compatibility.PeerVersion == 0 && compatibility.PeerVersionObservedMS == 0 {
		return compatibility
	}
	switch {
	case compatibility.PeerVersion == compatibility.LocalVersion:
		compatibility.Status = api.SyncCompatibilityMatch
	case compatibility.PeerVersion < compatibility.LocalVersion:
		compatibility.Status = api.SyncCompatibilityUpdatePeer
	default:
		compatibility.Status = api.SyncCompatibilityUpdateLocal
	}
	live := false
	for _, binding := range bindings {
		if binding.State == store.BindingAuthorized && s.hooks.HasLivePeerVersion(binding, d) {
			live = true
			break
		}
	}
	compatibility.PeerVersionCached = !live
	return compatibility
}

func (s *Service) ProjectBinding(b store.Binding) api.DeviceBinding {
	return s.projectBinding(b, s.peerLinks())
}

func (s *Service) projectBinding(b store.Binding, links map[api.PluginID]map[string]rpc.PeerLinkStatus) api.DeviceBinding {
	conn := api.Disconnected
	var path string
	var latencyMs, checkedMs int64
	connected := s.hooks.PeerConnected(b.InstanceID, b.DeviceID)
	var st rpc.PeerLinkStatus
	var hasSt bool
	if snaps := links[api.PluginID(b.InstanceID)]; snaps != nil {
		st, hasSt = snaps[b.DeviceID]
	}
	validSt := hasSt && st.Validate() == nil
	if connected {
		conn = api.Connected
		if validSt {
			path, latencyMs, checkedMs = st.Path, st.LatencyMs, st.LastCheckedMs
		}
	} else if validSt {
		if st.State == rpc.LinkStateConnecting && b.State == api.BindingAuthorized {
			conn = api.Connecting
		}
		checkedMs = st.LastCheckedMs
	}
	relayReady := b.InstanceID != store.LANInstance && b.State == store.BindingAuthorized && b.SyncEnabled && s.hooks.RelayRouteReady(b.DeviceID)
	return api.DeviceBinding{
		ID: b.ID, InstanceID: b.InstanceID, State: b.State, SyncEnabled: b.SyncEnabled,
		Policy: b.Policy, Revision: b.Revision, LastActiveMs: b.LastActiveMs,
		LastError: b.LastError, Connection: conn, ConnectionPath: path, LatencyMs: latencyMs,
		LastCheckedMs: checkedMs, Ticket: b.Ticket, RelayRouteReady: relayReady,
	}
}

func (s *Service) projectDevice(d store.Device, bs []store.Binding, links map[api.PluginID]map[string]rpc.PeerLinkStatus) api.Device {
	out := api.Device{
		ID: d.ID, Name: d.Name, ReportedName: d.ReportedName, Trust: d.Trust,
		Revision: d.Revision, UpdatedMs: d.UpdatedMs,
		Fingerprint: identity.Fingerprint(s.ident.Public(), d.PublicKey),
	}
	s.lanMu.Lock()
	if req := s.lanPending[d.ID]; req != nil && !req.cancelled && d.Revision == req.device.Revision && time.Now().Before(req.until) {
		for _, b := range bs {
			if b.ID == req.binding.ID && b.Revision == req.binding.Revision {
				out.LANRequestID = req.id
				out.LANRequestExpiresMS = req.until.UnixMilli()
				out.LANRequestSent = req.voted
				out.LANRequestRestore = req.restore
				out.LANRequestAutomatic = req.automatic
				if req.proposal.ID != "" && !slices.ContainsFunc(bs, func(path store.Binding) bool { return path.InstanceID == req.proposal.InstanceID }) {
					bs = append(bs, req.proposal)
				}
				break
			}
		}
	}
	s.lanMu.Unlock()
	if d.Trust == store.TrustTrusted {
		if d.DeviceKind != "" || d.DeviceOS != "" {
			info := NormalizeDeviceInfo(api.DeviceInfo{Kind: api.DeviceKind(d.DeviceKind), OS: api.DeviceOS(d.DeviceOS)})
			out.Info = &info
		}
		out.SyncCompatibility = s.peerSyncCompatibility(d, bs)
	}
	for _, b := range bs {
		// A sealed pending row belongs only to the proof protocol.
		if b.InstanceID == store.LANInstance && b.State == store.BindingPending && out.LANRequestExpiresMS == 0 && d.Trust == store.TrustTrusted {
			continue
		}
		if out.LANRequestID == "" && b.InstanceID == string(api.BackendTailcat) && b.State == store.BindingAuthorized && b.SyncEnabled && d.Trust == store.TrustTrusted {
			if b.LANCardID != "" {
				out.LANRequestID = "waiting:" + b.LANCardID
				out.LANRequestRestore = true
				out.LANRequestAutomatic = true
			}
			out.LANRearmID = b.LANRearmID
		}
		out.Bindings = append(out.Bindings, s.projectBinding(b, links))
	}
	return out
}

func (s *Service) ListDevices() ([]api.Device, *fault.Error) {
	return s.ListDevicesContext(context.Background())
}

func (s *Service) ListDevicesContext(ctx context.Context) ([]api.Device, *fault.Error) {
	ds, bindings, err := s.st.DevicesWithBindingsContext(ctx)
	if err != nil {
		return nil, StoreError(err)
	}
	links := s.peerLinks()
	out := make([]api.Device, 0, len(ds))
	for _, d := range ds {
		out = append(out, s.projectDevice(d, bindings[d.ID], links))
	}
	s.lanMu.Lock()
	var revoked []string
	for id, r := range s.lanPending {
		if r.device.Trust == store.TrustRevoked {
			revoked = append(revoked, id)
		}
	}
	s.lanMu.Unlock()
	for _, id := range revoked {
		if _, exists := bindings[id]; exists {
			continue
		}
		if proposed, e := s.getDevice(ctx, id); e == nil && proposed.LANRequestID != "" {
			out = append(out, proposed)
		}
	}
	return out, nil
}

// ValidateTargets checks trust at submission admission. Delivery still checks
// binding authorization and connection state when it sends.
func (s *Service) ValidateTargets(targets []api.DeviceID) *fault.Error {
	for _, id := range targets {
		d, err := s.st.Device(string(id))
		if err != nil || d.Trust == store.TrustRevoked {
			return fault.New(api.CodeInvalidArgument, "unknown device")
		}
		if d.Trust != store.TrustTrusted {
			return fault.New(api.CodeInvalidArgument, "device is not paired")
		}
	}
	return nil
}

func (s *Service) GetDevice(id string) (api.Device, *fault.Error) {
	return s.getDevice(context.Background(), id)
}

func (s *Service) getDevice(ctx context.Context, id string) (api.Device, *fault.Error) {
	d, err := s.st.DeviceContext(ctx, id)
	if err != nil {
		return api.Device{}, StoreError(err)
	}
	if d.Trust == store.TrustRevoked {
		if peer, b, ok := s.repairProposal(id); ok && peer.Revision == d.Revision {
			proposed := s.projectDevice(peer, []store.Binding{b}, s.peerLinks())
			if proposed.LANRequestID != "" {
				return proposed, nil
			}
		}
		return api.Device{}, StoreError(store.ErrDeviceNotFound)
	}
	bs, err := s.st.BindingsContext(ctx, id)
	if err != nil {
		return api.Device{}, StoreError(err)
	}
	return s.projectDevice(d, bs, s.peerLinks()), nil
}

func (s *Service) RenameDevice(id string, expectedRevision int64, name string) (api.Device, *fault.Error) {
	if id == "" || expectedRevision == 0 || !ValidDeviceName(name) {
		return api.Device{}, fault.New(api.CodeInvalidArgument, "ID, a non-zero ExpectedRevision and a valid name (at most 64 bytes, no control characters) are required")
	}
	d, err := s.st.SetDeviceName(id, expectedRevision, name)
	if err != nil {
		return api.Device{}, StoreError(err)
	}
	return s.refreshDeviceSessions(d)
}

func (s *Service) ReconnectDevice(id string, expected int64) (api.Device, *fault.Error) {
	if id == "" || expected <= 0 {
		return api.Device{}, fault.New(api.CodeInvalidArgument, "device ID and revision required")
	}
	d, err := s.st.Device(id)
	if err != nil {
		return api.Device{}, StoreError(err)
	}
	if d.Trust != store.TrustTrusted || d.Revision != expected {
		return api.Device{}, fault.New(api.CodeConflict, "expected a current trusted device")
	}
	d, err = s.st.AdvanceDeviceRevision(id, expected)
	if err != nil {
		return api.Device{}, StoreError(err)
	}
	return s.refreshDeviceSessions(d)
}

func (s *Service) refreshDeviceSessions(d store.Device) (api.Device, *fault.Error) {
	id := d.ID
	// Even a local alias bumps the device revision used by live sessions.
	if d.Trust == store.TrustTrusted {
		s.hooks.ResetDeviceSessions(id)
		s.wakeRestore()
	}
	s.hooks.OnDeviceChanged(id)
	return s.GetDevice(id)
}

func (s *Service) TrustDevice(id string, expectedRevision int64, expectedFingerprint string) (api.Device, *fault.Error) {
	if id == "" || expectedRevision == 0 || expectedFingerprint == "" {
		return api.Device{}, fault.New(api.CodeInvalidArgument, "ID, a non-zero ExpectedRevision and ExpectedFingerprint are required")
	}
	d, err := s.st.Device(id)
	if err != nil {
		return api.Device{}, StoreError(err)
	}
	want := identity.Fingerprint(s.ident.Public(), d.PublicKey)
	if NormFingerprint(expectedFingerprint) != NormFingerprint(want) {
		return api.Device{}, fault.New(api.CodeIdentityMismatch, "the fingerprint does not match this device")
	}
	generation := s.obs.Generation()
	if _, err := s.st.TrustDevice(id, expectedRevision); err != nil {
		return api.Device{}, StoreError(err)
	}
	if d.Trust != store.TrustTrusted {
		s.obs.RecordDeviceChange(generation, audit.StepDeviceTrusted, id, "", "")
	}
	s.hooks.SyncPeerStates()
	s.hooks.OnDeviceChanged(id)
	return s.GetDevice(id)
}

func (s *Service) ApproveDevice(ctx context.Context, req api.ApproveDeviceRequest) (api.Device, *fault.Error) {
	if req.ID == "" || req.ExpectedRevision <= 0 || strings.TrimSpace(req.ExpectedFingerprint) == "" || len(req.Bindings) == 0 {
		return api.Device{}, fault.New(api.CodeInvalidArgument, "device revision, fingerprint and pending binding revisions are required")
	}
	bindings := make(map[string]int64, len(req.Bindings))
	for _, b := range req.Bindings {
		if b.ID == "" || b.ExpectedRevision <= 0 || bindings[b.ID] != 0 {
			return api.Device{}, fault.New(api.CodeInvalidArgument, "invalid binding revisions")
		}
		bindings[b.ID] = b.ExpectedRevision
	}
	d, err := s.st.Device(req.ID)
	if err != nil {
		return api.Device{}, StoreError(err)
	}
	if NormFingerprint(req.ExpectedFingerprint) != NormFingerprint(identity.Fingerprint(s.ident.Public(), d.PublicKey)) {
		return api.Device{}, fault.New(api.CodeIdentityMismatch, "the fingerprint does not match this device")
	}
	generation := s.obs.Generation()
	var lanID string
	var grant []byte
	if req.PairingScope != "" {
		if req.PairingScope != "both" && req.PairingScope != "lan" {
			return api.Device{}, fault.New(api.CodeInvalidArgument, "invalid pairing scope")
		}
		grant, err = s.pairedLANSecret(d)
		if err != nil {
			return api.Device{}, fault.New(api.CodeIdentityMismatch, "invalid peer key")
		}
		lanID = identifier(16)
	}
	if err := s.st.ApprovePairing(req.ID, req.ExpectedRevision, bindings, lanID, grant, req.PairingScope == "lan"); err != nil {
		return api.Device{}, StoreError(err)
	}
	count := len(bindings)
	s.obs.RecordSystem(generation, audit.StepDeviceApproved, req.ID, "", &api.AuditStepMeta{
		TargetID: req.ID, TargetKind: "device", TargetCount: &count,
	})
	s.hooks.SyncPeerStates()
	s.hooks.OnDeviceChanged(req.ID)
	if d.Trust != store.TrustTrusted {
		s.obs.ProductEvent(ctx, api.ProductEvent{Name: "pairing_completed", Result: "succeeded"})
	}
	return s.GetDevice(req.ID)
}

func (s *Service) AuthorizeBinding(req api.BindingRequest) (api.DeviceBinding, *fault.Error) {
	return s.bindingOp(req.ID, req.ExpectedRevision, audit.StepBindingAuthorized, true, func() (store.Binding, error) {
		return s.st.AuthorizeBinding(req.ID, req.ExpectedRevision)
	})
}

func (s *Service) UpdateBinding(id string, expectedRevision int64, enabled *bool, policy *api.BindingSyncPolicy) (api.DeviceBinding, *fault.Error) {
	if enabled == nil && policy == nil {
		return api.DeviceBinding{}, fault.New(api.CodeInvalidArgument, "enabled or policy is required")
	}
	if policy != nil && !policy.Valid() {
		return api.DeviceBinding{}, fault.New(api.CodeInvalidArgument, "valid text, images and files sync directions are required")
	}
	return s.bindingOp(id, expectedRevision, audit.StepBindingUpdated, enabled != nil, func() (store.Binding, error) {
		return s.st.UpdateBinding(id, expectedRevision, enabled, policy)
	})
}

func (s *Service) bindingOp(id string, rev int64, step audit.StepType, reconcile bool, do func() (store.Binding, error)) (api.DeviceBinding, *fault.Error) {
	if id == "" || rev == 0 {
		return api.DeviceBinding{}, fault.New(api.CodeInvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	generation := s.obs.Generation()
	s.mu.Lock()
	b, err := do()
	s.mu.Unlock()
	if err != nil {
		return api.DeviceBinding{}, StoreError(err)
	}
	s.obs.RecordDeviceChange(generation, step, b.DeviceID, b.ID, b.InstanceID)
	if b.InstanceID == store.LANInstance && (!b.SyncEnabled || !b.Policy.Normalized().Files.AllowsReceive()) {
		s.hooks.StopLANPeer(b.DeviceID)
		s.wakeRestore()
	}
	if reconcile && b.InstanceID != store.LANInstance {
		s.hooks.SyncPeerStates()
		if !b.SyncEnabled {
			if b.InstanceID == string(api.BackendTailcat) {
				s.cancelAutomatic(b.DeviceID)
			}
			s.hooks.RevokeRelayPeer(b.DeviceID, false)
		}
	}
	s.hooks.OnDeviceChanged(b.DeviceID)
	return s.projectBinding(b, s.peerLinks()), nil
}

func (s *Service) RemoveBinding(req api.BindingRequest) *fault.Error {
	if req.ID == "" || req.ExpectedRevision == 0 {
		return fault.New(api.CodeInvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	b, err := s.st.Binding(req.ID)
	if err != nil {
		return StoreError(err)
	}
	generation := s.obs.Generation()
	s.mu.Lock()
	err = s.st.RemoveBinding(req.ID, req.ExpectedRevision)
	if err == nil {
		if b.InstanceID == store.LANInstance {
			s.cancelLAN(b.DeviceID)
		} else if b.InstanceID == string(api.BackendTailcat) {
			s.cancelAutomatic(b.DeviceID)
		}
		s.hooks.OnBindingRemovedLocked(b)
	}
	s.mu.Unlock()
	if err != nil {
		return StoreError(err)
	}
	s.obs.RecordDeviceChange(generation, audit.StepBindingRemoved, b.DeviceID, b.ID, b.InstanceID)
	if b.InstanceID == store.LANInstance {
		s.hooks.StopLANPeer(b.DeviceID)
		s.wakeRestore()
	} else {
		s.hooks.RevokeRelayPeer(b.DeviceID, true)
	}
	s.hooks.SyncPeerStates()
	s.hooks.OnDeviceChanged(b.DeviceID)
	return nil
}

func (s *Service) UnpairDevice(id string, expectedRevision int64) *fault.Error {
	if id == "" || expectedRevision == 0 {
		return fault.New(api.CodeInvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	generation := s.obs.Generation()
	s.mu.Lock()
	err := s.st.RevokeDevice(id, expectedRevision)
	if err == nil {
		s.cancelLAN(id)
		s.hooks.OnDeviceRevokedLocked(id)
	}
	s.mu.Unlock()
	if err != nil {
		return StoreError(err)
	}
	s.obs.RecordDeviceChange(generation, audit.StepDeviceRevoked, id, "", "")
	s.hooks.StopLANPeer(id)
	_ = s.st.DropIntroducer(id)
	s.hooks.RevokeRelayPeer(id, true)
	s.hooks.SyncPeerStates()
	s.hooks.OnDeviceChanged(id)
	s.hooks.OnCandidateChanged(id)
	return nil
}

// ---- Channels ----

func (s *Service) projectChannel(c store.Channel) api.Channel {
	out := api.Channel{
		ID: c.ID, BackendID: api.PluginID(c.InstanceID), TargetKind: api.TargetGroup,
		Name: c.Name, ReportedName: c.ReportedName, Enabled: c.Enabled, AutoApply: c.AutoApply,
		Revision: c.Revision, UpdatedMs: c.UpdatedMs, LastActiveMs: c.LastActiveMs, LastError: c.LastError,
	}
	if exists, remoteRevocation, _ := s.hooks.ChannelBackend(api.PluginID(c.InstanceID)); exists {
		out.RemoteRevocation = remoteRevocation
	}
	return out
}

func (s *Service) AddChannel(req api.AddChannelRequest, generation int64, automatic bool) (api.Channel, *fault.Error) {
	if exists, _, _ := s.hooks.ChannelBackend(req.BackendID); !exists {
		return api.Channel{}, fault.New(api.CodeNotFound, "no such external-channel backend")
	}
	if len(req.RemoteContext) == 0 || len(req.RemoteContext) > 256 || !ValidDeviceName(req.ReportedName) {
		return api.Channel{}, fault.New(api.CodeInvalidArgument, "invalid remote context or name")
	}
	id := s.instance.Next()
	add := s.st.AddChannel
	if automatic {
		add = s.st.EnsureChannel
	}
	c, err := add(id, string(req.BackendID), req.RemoteContext, req.ReportedName)
	if err != nil {
		return api.Channel{}, ChannelStoreError(err)
	}
	if c.ID == "" {
		return api.Channel{}, nil
	}
	if c.ID == id {
		s.obs.RecordChannelChange(generation, audit.StepChannelAdded, c.ID, c.InstanceID)
	}
	s.hooks.OnChannelChanged(c.ID)
	return s.projectChannel(c), nil
}

func (s *Service) ListChannels() ([]api.Channel, *fault.Error) {
	cs, err := s.st.Channels()
	if err != nil {
		return nil, ChannelStoreError(err)
	}
	out := make([]api.Channel, len(cs))
	for i, c := range cs {
		out[i] = s.projectChannel(c)
	}
	return out, nil
}

func (s *Service) GetChannel(id string) (api.Channel, *fault.Error) {
	c, err := s.st.Channel(id)
	if err != nil {
		return api.Channel{}, ChannelStoreError(err)
	}
	return s.projectChannel(c), nil
}

func (s *Service) ListPeers() ([]api.Peer, *fault.Error) {
	ds, derr := s.ListDevices()
	if derr != nil {
		return nil, derr
	}
	cs, cerr := s.ListChannels()
	if cerr != nil {
		return nil, cerr
	}
	out := make([]api.Peer, 0, len(ds)+len(cs))
	for i := range ds {
		out = append(out, api.Peer{Kind: api.PeerDevice, Device: &ds[i]})
	}
	for i := range cs {
		out = append(out, api.Peer{Kind: api.PeerChannel, Channel: &cs[i]})
	}
	return out, nil
}

func (s *Service) channelOp(id string, rev int64, step audit.StepType, do func() (store.Channel, error)) (api.Channel, *fault.Error) {
	if id == "" || rev == 0 {
		return api.Channel{}, fault.New(api.CodeInvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	generation := s.obs.Generation()
	s.mu.Lock()
	c, err := do()
	s.mu.Unlock()
	if err != nil {
		return api.Channel{}, ChannelStoreError(err)
	}
	s.obs.RecordChannelChange(generation, step, c.ID, c.InstanceID)
	s.hooks.OnChannelChanged(c.ID)
	return s.projectChannel(c), nil
}

func (s *Service) RenameChannel(id string, expectedRevision int64, name string) (api.Channel, *fault.Error) {
	if !ValidDeviceName(name) {
		return api.Channel{}, fault.New(api.CodeInvalidArgument, "name: at most 64 characters, one line")
	}
	return s.channelOp(id, expectedRevision, audit.StepChannelUpdated, func() (store.Channel, error) {
		return s.st.SetChannelName(id, expectedRevision, name)
	})
}

func (s *Service) SetChannelEnabled(id string, expectedRevision int64, enabled bool) (api.Channel, *fault.Error) {
	step := audit.StepChannelDisabled
	if enabled {
		step = audit.StepChannelEnabled
	}
	return s.channelOp(id, expectedRevision, step, func() (store.Channel, error) {
		return s.st.SetChannelEnabled(id, expectedRevision, enabled)
	})
}

func (s *Service) SetChannelAutoApply(id string, expectedRevision int64, autoApply bool) (api.Channel, *fault.Error) {
	step := audit.StepChannelAutoApplyOff
	if autoApply {
		step = audit.StepChannelAutoApplyOn
	}
	return s.channelOp(id, expectedRevision, step, func() (store.Channel, error) {
		return s.st.SetChannelAutoApply(id, expectedRevision, autoApply)
	})
}

func (s *Service) RemoveChannel(ctx context.Context, id string, expectedRevision int64) *fault.Error {
	if id == "" || expectedRevision == 0 {
		return fault.New(api.CodeInvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	c, err := s.st.Channel(id)
	if err != nil {
		return ChannelStoreError(err)
	}
	if c.Revision != expectedRevision {
		return ChannelStoreError(store.ErrChannelConflict)
	}
	generation := s.obs.Generation()
	if exists, remoteRevocation, leaver := s.hooks.ChannelBackend(api.PluginID(c.InstanceID)); exists && remoteRevocation {
		var rerr *fault.Error
		c, rerr = s.leaveRemoteChannel(ctx, generation, leaver, c)
		if rerr != nil {
			return rerr
		}
	}
	s.mu.Lock()
	err = s.st.RemoveChannel(c.ID, c.Revision)
	s.mu.Unlock()
	if err != nil {
		return ChannelStoreError(err)
	}
	s.obs.RecordChannelChange(generation, audit.StepChannelRemoved, c.ID, c.InstanceID)
	s.hooks.OnChannelChanged(c.ID)
	return nil
}

func (s *Service) leaveRemoteChannel(ctx context.Context, generation int64, leaver plugin.ChannelLeaver, c store.Channel) (store.Channel, *fault.Error) {
	if c.Enabled {
		s.mu.Lock()
		nc, err := s.st.SetChannelEnabled(c.ID, c.Revision, false)
		s.mu.Unlock()
		if err != nil {
			return c, ChannelStoreError(err)
		}
		c = nc
		s.obs.RecordChannelChange(generation, audit.StepChannelDisabled, c.ID, c.InstanceID)
		s.hooks.OnChannelChanged(c.ID)
	}
	if leaver != nil {
		if lerr := leaver.LeaveChannel(ctx, c.ID); lerr != nil {
			_ = s.st.ReportChannel(c.ID, c.LastActiveMs, "remove_failed")
			s.hooks.OnChannelChanged(c.ID)
			return c, fault.Retryable(fault.New(api.CodeUnavailable, "the backend could not leave the remote group"))
		}
	}
	return c, nil
}

func (s *Service) ChannelAllowed(backend api.PluginID, id string) (bool, error) {
	c, err := s.st.Channel(id)
	if errors.Is(err, store.ErrChannelNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return c.Enabled && api.PluginID(c.InstanceID) == backend, nil
}

// ---- Candidates ----

func (s *Service) ListCandidates() ([]api.Candidate, *fault.Error) {
	now := time.Now()
	rows, err := s.st.Candidates(now.UnixMilli(), VouchTTL.Milliseconds())
	if err != nil {
		return nil, fault.New(api.CodeInternal, "could not read candidates")
	}
	ign, err := s.st.IgnoredCandidates()
	if err != nil {
		return nil, fault.New(api.CodeInternal, "could not read candidates")
	}
	reqs, err := s.st.CandidateRequests(now.UnixMilli(), RequestTTL.Milliseconds())
	if err != nil {
		return nil, fault.New(api.CodeInternal, "could not read candidates")
	}
	asked := make(map[string]store.CandidateRequest, len(reqs))
	for _, r := range reqs {
		asked[r.DeviceID] = r
	}
	byKey := map[string]*api.Candidate{}
	var order []string
	for _, r := range rows {
		key := r.DeviceID + "\x00" + r.InstanceID
		c := byKey[key]
		if c == nil {
			c = &api.Candidate{DeviceID: r.DeviceID, BackendID: api.PluginID(r.InstanceID), Name: r.Name, LastSeenMs: r.SeenMs, Ignored: ign[r.DeviceID]}
			if q, ok := asked[r.DeviceID]; ok && q.InstanceID == r.InstanceID {
				c.Requested, c.RequestedUntilMs = true, q.RequestedMs+RequestTTL.Milliseconds()
			}
			byKey[key] = c
			order = append(order, key)
		}
		name := ""
		if d, derr := s.st.Device(r.IntroducerID); derr == nil {
			name = api.Device{Name: d.Name, ReportedName: d.ReportedName}.DisplayName()
		}
		c.Introducers = append(c.Introducers, api.Introducer{DeviceID: r.IntroducerID, Name: name})
	}
	out := make([]api.Candidate, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastSeenMs > out[j].LastSeenMs })
	return out, nil
}

func (s *Service) IgnoreCandidate(deviceID string, ignored bool) *fault.Error {
	if !ValidDeviceID(deviceID) {
		return fault.New(api.CodeInvalidArgument, "that is not a device ID")
	}
	if err := s.st.SetCandidateIgnored(deviceID, ignored, time.Now().UnixMilli()); err != nil {
		return fault.New(api.CodeInternal, "could not save the choice")
	}
	s.hooks.OnCandidateChanged(deviceID)
	return nil
}

// pairedLANSecret binds recognition to both verified identity keys. Keep
// this domain separate from relay encryption and the LAN socket transcript.
func (s *Service) pairedLANSecret(peer store.Device) ([]byte, error) {
	key, err := s.ident.RelayX25519Key()
	if err != nil {
		return nil, err
	}
	other, err := relaycrypto.Ed25519PublicToX25519(peer.PublicKey)
	if err != nil {
		return nil, err
	}
	shared, err := key.ECDH(other)
	if err != nil {
		return nil, err
	}
	local := s.ident.DeviceID()
	return hkdf.Key(sha256.New, shared, nil, "unic/lan/paired/v1\x00"+min(local, peer.ID)+"\x00"+max(local, peer.ID), 32)
}
