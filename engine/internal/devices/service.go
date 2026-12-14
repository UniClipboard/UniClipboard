package devices

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Hooks connects Devices to transport, runtime, and sibling cleanup without cycles.
type Hooks struct {
	PeerLinks              func() map[ids.Plugin]map[string]rpc.PeerLinkStatus
	PeerConnected          func(instanceID, deviceID string) bool
	HasLivePeerVersion     func(binding store.Binding, d store.Device) bool
	RelayRouteReady        func(deviceID string) bool
	SyncPeerStates         func()
	StopLANBinding         func(instanceID, deviceID string, syncEnabled, unpair bool)
	StopLANPeer            func(deviceID string)
	RevokeRelayPeer        func(deviceID string, remove bool)
	RefreshLANDirect       func(b store.Binding)
	OnBindingRemovedLocked func(b store.Binding)
	OnDeviceRevokedLocked  func(deviceID string)
	OnDeviceChanged        func(id string)
	OnCandidateChanged     func(id string)
	OnChannelChanged       func(id string)
	ChannelBackend         func(id ids.Plugin) (exists, remoteRevocation bool, leaver plugin.ChannelLeaver)
}

// Service owns persisted device trust, bindings, channels, pairing offers,
// and candidate projections/retries.
type Service struct {
	st          *store.Store
	ident       *identity.Identity
	instance    ids.Instance
	localCompat func() uint32
	obs         *observability.Service
	mu          *sync.Mutex
	hooks       Hooks

	rt            *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	ev            *events.Stream[events.Kind, events.ObjectRef]
	ops           *operations.RequestIndex
	pol           *syncpolicy.Store
	offers        *Offers
	transport     PairingTransport
	pluginChanges *sync.Mutex
	retries       Retries
}

func NewService(st *store.Store, ident *identity.Identity, instance ids.Instance, localCompat func() uint32, obs *observability.Service, mu *sync.Mutex, hooks Hooks) *Service {
	return &Service{
		st: st, ident: ident, instance: instance, localCompat: localCompat,
		obs: obs, mu: mu, hooks: hooks,
	}
}

func (s *Service) peerLinks() map[ids.Plugin]map[string]rpc.PeerLinkStatus {
	if s.hooks.PeerLinks == nil {
		return nil
	}
	return s.hooks.PeerLinks()
}

func (s *Service) peerSyncCompatibility(d store.Device, bindings []store.Binding) *SyncCompatibility {
	localVer := SyncCompatibilityVersion
	if s.localCompat != nil {
		localVer = s.localCompat()
	}
	compatibility := &SyncCompatibility{
		LocalVersion: localVer, PeerVersion: d.PeerSyncCompatVersion,
		PeerVersionObservedMS: d.PeerSyncVersionObservedMS, Status: SyncCompatibilityUnknown,
	}
	if compatibility.PeerVersion == 0 && compatibility.PeerVersionObservedMS == 0 {
		return compatibility
	}
	switch {
	case compatibility.PeerVersion == compatibility.LocalVersion:
		compatibility.Status = SyncCompatibilityMatch
	case compatibility.PeerVersion < compatibility.LocalVersion:
		compatibility.Status = SyncCompatibilityUpdatePeer
	default:
		compatibility.Status = SyncCompatibilityUpdateLocal
	}
	live := false
	if s.hooks.HasLivePeerVersion != nil {
		for _, binding := range bindings {
			if binding.State == store.BindingAuthorized && s.hooks.HasLivePeerVersion(binding, d) {
				live = true
				break
			}
		}
	}
	compatibility.PeerVersionCached = !live
	return compatibility
}

func (s *Service) ProjectBinding(b store.Binding) DeviceBinding {
	return s.projectBinding(b, s.peerLinks())
}

func (s *Service) projectBinding(b store.Binding, links map[ids.Plugin]map[string]rpc.PeerLinkStatus) DeviceBinding {
	conn := Disconnected
	var path string
	var latencyMs, checkedMs int64
	connected := s.hooks.PeerConnected != nil && s.hooks.PeerConnected(b.InstanceID, b.DeviceID)
	var st rpc.PeerLinkStatus
	var hasSt bool
	if snaps := links[ids.Plugin(b.InstanceID)]; snaps != nil {
		st, hasSt = snaps[b.DeviceID]
	}
	if connected {
		conn = Connected
		if hasSt && st.Validate() == nil {
			if st.Path != "" {
				path = st.Path
			}
			latencyMs = st.LatencyMs
			checkedMs = st.LastCheckedMs
		}
	} else if hasSt && st.Validate() == nil {
		if st.State == rpc.LinkStateConnecting && b.State == BindingAuthorized {
			conn = Connecting
		}
		checkedMs = st.LastCheckedMs
	}
	relayReady := b.State == store.BindingAuthorized && b.SyncEnabled && s.hooks.RelayRouteReady != nil && s.hooks.RelayRouteReady(b.DeviceID)
	return DeviceBinding{
		ID: b.ID, InstanceID: b.InstanceID, State: b.State, SyncEnabled: b.SyncEnabled,
		Policy: FromStoreBindingPolicy(b.Policy), Revision: b.Revision, LastActiveMs: b.LastActiveMs,
		LastError: b.LastError, Connection: conn, ConnectionPath: path, LatencyMs: latencyMs,
		LastCheckedMs: checkedMs, Ticket: b.Ticket, RelayRouteReady: relayReady,
	}
}

func (s *Service) projectDevice(d store.Device, bs []store.Binding, links map[ids.Plugin]map[string]rpc.PeerLinkStatus) Device {
	out := Device{
		ID: d.ID, Name: d.Name, ReportedName: d.ReportedName, Trust: d.Trust,
		Revision: d.Revision, UpdatedMs: d.UpdatedMs,
		Fingerprint: identity.Fingerprint(s.ident.Public(), d.PublicKey),
	}
	if d.Trust == store.TrustTrusted {
		if d.DeviceKind != "" || d.DeviceOS != "" {
			info := NormalizeDeviceInfo(DeviceInfo{Kind: DeviceKind(d.DeviceKind), OS: DeviceOS(d.DeviceOS)})
			out.Info = &info
		}
		out.SyncCompatibility = s.peerSyncCompatibility(d, bs)
	}
	for _, b := range bs {
		out.Bindings = append(out.Bindings, s.projectBinding(b, links))
	}
	return out
}

func (s *Service) ListDevices() ([]Device, *fault.Error) {
	ds, err := s.st.Devices()
	if err != nil {
		return nil, StoreError(err)
	}
	links := s.peerLinks()
	out := make([]Device, 0, len(ds))
	for _, d := range ds {
		if d.Trust == store.TrustRevoked {
			continue
		}
		bs, err := s.st.Bindings(d.ID)
		if err != nil {
			return nil, StoreError(err)
		}
		out = append(out, s.projectDevice(d, bs, links))
	}
	return out, nil
}

func (s *Service) GetDevice(id string) (Device, *fault.Error) {
	d, err := s.st.Device(id)
	if err != nil || d.Trust == store.TrustRevoked {
		if err == nil {
			err = store.ErrDeviceNotFound
		}
		return Device{}, StoreError(err)
	}
	bs, err := s.st.Bindings(id)
	if err != nil {
		return Device{}, StoreError(err)
	}
	return s.projectDevice(d, bs, s.peerLinks()), nil
}

func (s *Service) RenameDevice(req RenameDeviceRequest) (Device, *fault.Error) {
	if req.ID == "" || req.ExpectedRevision == 0 || !ValidDeviceName(req.Name) {
		return Device{}, fault.New(fault.InvalidArgument, "ID, a non-zero ExpectedRevision and a valid name (at most 64 bytes, no control characters) are required")
	}
	if _, err := s.st.SetDeviceName(req.ID, req.ExpectedRevision, req.Name); err != nil {
		return Device{}, StoreError(err)
	}
	s.hooks.OnDeviceChanged(req.ID)
	return s.GetDevice(req.ID)
}

func (s *Service) TrustDevice(req TrustDeviceRequest) (Device, *fault.Error) {
	if req.ID == "" || req.ExpectedRevision == 0 || req.ExpectedFingerprint == "" {
		return Device{}, fault.New(fault.InvalidArgument, "ID, a non-zero ExpectedRevision and ExpectedFingerprint are required")
	}
	d, err := s.st.Device(req.ID)
	if err != nil {
		return Device{}, StoreError(err)
	}
	want := identity.Fingerprint(s.ident.Public(), d.PublicKey)
	if NormFingerprint(req.ExpectedFingerprint) != NormFingerprint(want) {
		return Device{}, fault.New(fault.IdentityMismatch, "the fingerprint does not match this device")
	}
	generation := s.obs.Generation()
	if _, err := s.st.TrustDevice(req.ID, req.ExpectedRevision); err != nil {
		return Device{}, StoreError(err)
	}
	if d.Trust != store.TrustTrusted {
		s.obs.RecordDeviceChange(generation, audit.StepDeviceTrusted, req.ID, "", "")
	}
	s.hooks.SyncPeerStates()
	s.hooks.OnDeviceChanged(req.ID)
	return s.GetDevice(req.ID)
}

func (s *Service) ApproveDevice(ctx context.Context, req ApproveDeviceRequest) (Device, *fault.Error) {
	if req.ID == "" || req.ExpectedRevision <= 0 || strings.TrimSpace(req.ExpectedFingerprint) == "" || len(req.Bindings) == 0 {
		return Device{}, fault.New(fault.InvalidArgument, "device revision, fingerprint and pending binding revisions are required")
	}
	bindings := make(map[string]int64, len(req.Bindings))
	for _, b := range req.Bindings {
		if b.ID == "" || b.ExpectedRevision <= 0 || bindings[b.ID] != 0 {
			return Device{}, fault.New(fault.InvalidArgument, "invalid binding revisions")
		}
		bindings[b.ID] = b.ExpectedRevision
	}
	d, err := s.st.Device(req.ID)
	if err != nil {
		return Device{}, StoreError(err)
	}
	if NormFingerprint(req.ExpectedFingerprint) != NormFingerprint(identity.Fingerprint(s.ident.Public(), d.PublicKey)) {
		return Device{}, fault.New(fault.IdentityMismatch, "the fingerprint does not match this device")
	}
	generation := s.obs.Generation()
	if err := s.st.ApproveDevice(req.ID, req.ExpectedRevision, bindings); err != nil {
		return Device{}, StoreError(err)
	}
	count := len(bindings)
	s.obs.RecordSystem(generation, audit.StepDeviceApproved, req.ID, "", &audit.StepMeta{
		TargetID: req.ID, TargetKind: "device", TargetCount: &count,
	})
	s.hooks.SyncPeerStates()
	s.hooks.OnDeviceChanged(req.ID)
	if d.Trust != store.TrustTrusted {
		s.obs.ProductEvent(ctx, observability.ProductEvent{Name: "pairing_completed", Result: "succeeded"})
	}
	return s.GetDevice(req.ID)
}

func (s *Service) AuthorizeBinding(req BindingRequest) (DeviceBinding, *fault.Error) {
	return s.bindingOp(req.ID, req.ExpectedRevision, audit.StepBindingAuthorized, true, func() (store.Binding, error) {
		return s.st.AuthorizeBinding(req.ID, req.ExpectedRevision)
	})
}

func (s *Service) SetBindingSync(req SetBindingSyncRequest) (DeviceBinding, *fault.Error) {
	return s.UpdateBinding(UpdateBindingRequest{ID: req.ID, ExpectedRevision: req.ExpectedRevision, Enabled: &req.Enabled})
}

func (s *Service) SetBindingPolicy(req SetBindingPolicyRequest) (DeviceBinding, *fault.Error) {
	return s.UpdateBinding(UpdateBindingRequest{ID: req.ID, ExpectedRevision: req.ExpectedRevision, Policy: &req.Policy})
}

func (s *Service) UpdateBinding(req UpdateBindingRequest) (DeviceBinding, *fault.Error) {
	if req.Enabled == nil && req.Policy == nil {
		return DeviceBinding{}, fault.New(fault.InvalidArgument, "enabled or policy is required")
	}
	var sp *store.BindingPolicy
	if req.Policy != nil {
		if !req.Policy.Valid() {
			return DeviceBinding{}, fault.New(fault.InvalidArgument, "valid text, images and files sync directions are required")
		}
		p := ToStoreBindingPolicy(*req.Policy)
		sp = &p
	}
	return s.bindingOp(req.ID, req.ExpectedRevision, audit.StepBindingUpdated, req.Enabled != nil, func() (store.Binding, error) {
		return s.st.UpdateBinding(req.ID, req.ExpectedRevision, req.Enabled, sp)
	})
}

func (s *Service) bindingOp(id string, rev int64, step audit.StepType, reconcile bool, do func() (store.Binding, error)) (DeviceBinding, *fault.Error) {
	if id == "" || rev == 0 {
		return DeviceBinding{}, fault.New(fault.InvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	generation := s.obs.Generation()
	s.mu.Lock()
	b, err := do()
	s.mu.Unlock()
	if err != nil {
		return DeviceBinding{}, StoreError(err)
	}
	s.obs.RecordDeviceChange(generation, step, b.DeviceID, b.ID, b.InstanceID)
	if !b.SyncEnabled || !syncpolicy.Receive.Permitted(b.Policy.Normalized().Files) {
		s.hooks.StopLANBinding(b.InstanceID, b.DeviceID, b.SyncEnabled, false)
	}
	if reconcile {
		s.hooks.SyncPeerStates()
		if !b.SyncEnabled {
			s.hooks.RevokeRelayPeer(b.DeviceID, false)
		} else if s.hooks.RefreshLANDirect != nil {
			s.hooks.RefreshLANDirect(b)
		}
	}
	s.hooks.OnDeviceChanged(b.DeviceID)
	return s.projectBinding(b, s.peerLinks()), nil
}

func (s *Service) RemoveBinding(req BindingRequest) *fault.Error {
	if req.ID == "" || req.ExpectedRevision == 0 {
		return fault.New(fault.InvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	b, err := s.st.Binding(req.ID)
	if err != nil {
		return StoreError(err)
	}
	generation := s.obs.Generation()
	s.mu.Lock()
	err = s.st.RemoveBinding(req.ID, req.ExpectedRevision)
	if err == nil && s.hooks.OnBindingRemovedLocked != nil {
		s.hooks.OnBindingRemovedLocked(b)
	}
	s.mu.Unlock()
	if err != nil {
		return StoreError(err)
	}
	s.obs.RecordDeviceChange(generation, audit.StepBindingRemoved, b.DeviceID, b.ID, b.InstanceID)
	s.hooks.StopLANBinding(b.InstanceID, b.DeviceID, false, true)
	s.hooks.RevokeRelayPeer(b.DeviceID, true)
	s.hooks.SyncPeerStates()
	s.hooks.OnDeviceChanged(b.DeviceID)
	return nil
}

func (s *Service) UnpairDevice(req UnpairDeviceRequest) *fault.Error {
	if req.ID == "" || req.ExpectedRevision == 0 {
		return fault.New(fault.InvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	generation := s.obs.Generation()
	s.mu.Lock()
	err := s.st.RevokeDevice(req.ID, req.ExpectedRevision)
	if err == nil && s.hooks.OnDeviceRevokedLocked != nil {
		s.hooks.OnDeviceRevokedLocked(req.ID)
	}
	s.mu.Unlock()
	if err != nil {
		return StoreError(err)
	}
	s.obs.RecordDeviceChange(generation, audit.StepDeviceRevoked, req.ID, "", "")
	s.hooks.StopLANPeer(req.ID)
	_ = s.st.DropIntroducer(req.ID)
	s.hooks.RevokeRelayPeer(req.ID, true)
	s.hooks.SyncPeerStates()
	s.hooks.OnDeviceChanged(req.ID)
	s.hooks.OnCandidateChanged(req.ID)
	return nil
}

// ---- Channels ----

func (s *Service) projectChannel(c store.Channel) Channel {
	out := Channel{
		ID: c.ID, BackendID: ids.Plugin(c.InstanceID), TargetKind: "group",
		Name: c.Name, ReportedName: c.ReportedName, Enabled: c.Enabled, AutoApply: c.AutoApply,
		Revision: c.Revision, UpdatedMs: c.UpdatedMs, LastActiveMs: c.LastActiveMs, LastError: c.LastError,
	}
	if s.hooks.ChannelBackend != nil {
		if exists, remoteRevocation, _ := s.hooks.ChannelBackend(ids.Plugin(c.InstanceID)); exists {
			out.RemoteRevocation = remoteRevocation
		}
	}
	return out
}

func (s *Service) AddChannel(req AddChannelRequest, generation int64, automatic bool) (Channel, *fault.Error) {
	if s.hooks.ChannelBackend == nil {
		return Channel{}, fault.New(fault.NotFound, "no such external-channel backend")
	}
	if exists, _, _ := s.hooks.ChannelBackend(req.BackendID); !exists {
		return Channel{}, fault.New(fault.NotFound, "no such external-channel backend")
	}
	if len(req.RemoteContext) == 0 || len(req.RemoteContext) > 256 || !ValidDeviceName(req.ReportedName) {
		return Channel{}, fault.New(fault.InvalidArgument, "invalid remote context or name")
	}
	id := s.instance.Next()
	add := s.st.AddChannel
	if automatic {
		add = s.st.EnsureChannel
	}
	c, err := add(id, string(req.BackendID), req.RemoteContext, req.ReportedName)
	if err != nil {
		return Channel{}, ChannelStoreError(err)
	}
	if c.ID == "" {
		return Channel{}, nil
	}
	if c.ID == id {
		s.obs.RecordChannelChange(generation, audit.StepChannelAdded, c.ID, c.InstanceID)
	}
	s.hooks.OnChannelChanged(c.ID)
	return s.projectChannel(c), nil
}

func (s *Service) ListChannels() ([]Channel, *fault.Error) {
	cs, err := s.st.Channels()
	if err != nil {
		return nil, ChannelStoreError(err)
	}
	out := make([]Channel, len(cs))
	for i, c := range cs {
		out[i] = s.projectChannel(c)
	}
	return out, nil
}

func (s *Service) GetChannel(id string) (Channel, *fault.Error) {
	c, err := s.st.Channel(id)
	if err != nil {
		return Channel{}, ChannelStoreError(err)
	}
	return s.projectChannel(c), nil
}

func (s *Service) ListPeers() ([]Peer, *fault.Error) {
	ds, derr := s.ListDevices()
	if derr != nil {
		return nil, derr
	}
	cs, cerr := s.ListChannels()
	if cerr != nil {
		return nil, cerr
	}
	out := make([]Peer, 0, len(ds)+len(cs))
	for i := range ds {
		out = append(out, Peer{Kind: PeerDevice, Device: &ds[i]})
	}
	for i := range cs {
		out = append(out, Peer{Kind: PeerChannel, Channel: &cs[i]})
	}
	return out, nil
}

func (s *Service) channelOp(id string, rev int64, step audit.StepType, do func() (store.Channel, error)) (Channel, *fault.Error) {
	if id == "" || rev == 0 {
		return Channel{}, fault.New(fault.InvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	generation := s.obs.Generation()
	s.mu.Lock()
	c, err := do()
	s.mu.Unlock()
	if err != nil {
		return Channel{}, ChannelStoreError(err)
	}
	s.obs.RecordChannelChange(generation, step, c.ID, c.InstanceID)
	s.hooks.OnChannelChanged(c.ID)
	return s.projectChannel(c), nil
}

func (s *Service) RenameChannel(req RenameChannelRequest) (Channel, *fault.Error) {
	if !ValidDeviceName(req.Name) {
		return Channel{}, fault.New(fault.InvalidArgument, "name: at most 64 characters, one line")
	}
	return s.channelOp(req.ID, req.ExpectedRevision, audit.StepChannelUpdated, func() (store.Channel, error) {
		return s.st.SetChannelName(req.ID, req.ExpectedRevision, req.Name)
	})
}

func (s *Service) SetChannelEnabled(req SetChannelEnabledRequest) (Channel, *fault.Error) {
	step := audit.StepChannelDisabled
	if req.Enabled {
		step = audit.StepChannelEnabled
	}
	return s.channelOp(req.ID, req.ExpectedRevision, step, func() (store.Channel, error) {
		return s.st.SetChannelEnabled(req.ID, req.ExpectedRevision, req.Enabled)
	})
}

func (s *Service) SetChannelAutoApply(req SetChannelAutoApplyRequest) (Channel, *fault.Error) {
	step := audit.StepChannelAutoApplyOff
	if req.AutoApply {
		step = audit.StepChannelAutoApplyOn
	}
	return s.channelOp(req.ID, req.ExpectedRevision, step, func() (store.Channel, error) {
		return s.st.SetChannelAutoApply(req.ID, req.ExpectedRevision, req.AutoApply)
	})
}

func (s *Service) RemoveChannel(ctx context.Context, req RemoveChannelRequest) *fault.Error {
	if req.ID == "" || req.ExpectedRevision == 0 {
		return fault.New(fault.InvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	c, err := s.st.Channel(req.ID)
	if err != nil {
		return ChannelStoreError(err)
	}
	if c.Revision != req.ExpectedRevision {
		return ChannelStoreError(store.ErrChannelConflict)
	}
	generation := s.obs.Generation()
	if s.hooks.ChannelBackend != nil {
		if exists, remoteRevocation, leaver := s.hooks.ChannelBackend(ids.Plugin(c.InstanceID)); exists && remoteRevocation {
			var rerr *fault.Error
			c, rerr = s.leaveRemoteChannel(ctx, generation, leaver, c)
			if rerr != nil {
				return rerr
			}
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
			return c, fault.Retryable(fault.New(fault.Unavailable, "the backend could not leave the remote group"))
		}
	}
	return c, nil
}

func (s *Service) ChannelAllowed(backend ids.Plugin, id string) (bool, error) {
	c, err := s.st.Channel(id)
	if errors.Is(err, store.ErrChannelNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return c.Enabled && ids.Plugin(c.InstanceID) == backend, nil
}

// ---- Candidates ----

func (s *Service) ListCandidates() ([]Candidate, *fault.Error) {
	now := time.Now()
	rows, err := s.st.Candidates(now.UnixMilli(), VouchTTL.Milliseconds())
	if err != nil {
		return nil, fault.New(fault.Internal, "could not read candidates")
	}
	ign, err := s.st.IgnoredCandidates()
	if err != nil {
		return nil, fault.New(fault.Internal, "could not read candidates")
	}
	reqs, err := s.st.CandidateRequests(now.UnixMilli(), RequestTTL.Milliseconds())
	if err != nil {
		return nil, fault.New(fault.Internal, "could not read candidates")
	}
	asked := make(map[string]store.CandidateRequest, len(reqs))
	for _, r := range reqs {
		asked[r.DeviceID] = r
	}
	byKey := map[string]*Candidate{}
	var order []string
	for _, r := range rows {
		key := r.DeviceID + "\x00" + r.InstanceID
		c := byKey[key]
		if c == nil {
			c = &Candidate{DeviceID: r.DeviceID, BackendID: ids.Plugin(r.InstanceID), Name: r.Name, LastSeenMs: r.SeenMs, Ignored: ign[r.DeviceID]}
			if q, ok := asked[r.DeviceID]; ok && q.InstanceID == r.InstanceID {
				c.Requested, c.RequestedUntilMs = true, q.RequestedMs+RequestTTL.Milliseconds()
			}
			byKey[key] = c
			order = append(order, key)
		}
		name := ""
		if d, derr := s.st.Device(r.IntroducerID); derr == nil {
			name = Device{Name: d.Name, ReportedName: d.ReportedName}.DisplayName()
		}
		c.Introducers = append(c.Introducers, Introducer{DeviceID: r.IntroducerID, Name: name})
	}
	out := make([]Candidate, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastSeenMs > out[j].LastSeenMs })
	return out, nil
}

func (s *Service) IgnoreCandidate(deviceID string, ignored bool) *fault.Error {
	if !ValidDeviceID(deviceID) {
		return fault.New(fault.InvalidArgument, "that is not a device ID")
	}
	if err := s.st.SetCandidateIgnored(deviceID, ignored, time.Now().UnixMilli()); err != nil {
		return fault.New(fault.Internal, "could not save the choice")
	}
	if ignored {
		_ = s.st.ClearCandidateRequest(deviceID)
	}
	s.hooks.OnCandidateChanged(deviceID)
	return nil
}
