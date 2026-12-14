package usecase

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"

	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// ---- unified devices (docs/architecture/identity-and-trust.md, device contract) ----
//
// A Device is one authenticated peer, listed once however many sync backends
// reach it. Each way in is a DeviceBinding to one backend instance with its own
// authorization and sync switch. Effective permission needs both: a trusted
// device and an authorized binding. Devices enter the list only after a
// backend has carried an identity proof that the engine verified; discovery
// alone never creates a trusted device.

// Device trust values.
const (
	DeviceTrustPending = "pending" // verified, waiting for the user
	DeviceTrustTrusted = "trusted"
)

// Binding states.
const (
	BindingPending    = "pending"
	BindingAuthorized = "authorized"
)

// SyncDirection controls automatic send and receive permission for one content
// category on a device-to-backend binding, from the local device's perspective.
type SyncDirection string

const (
	SyncDirectionBidirectional SyncDirection = "bidirectional"
	SyncDirectionSendOnly      SyncDirection = "send_only"
	SyncDirectionReceiveOnly   SyncDirection = "receive_only"
	SyncDirectionDisabled      SyncDirection = "disabled"
)

// Valid reports whether d is a known SyncDirection value.
func (d SyncDirection) Valid() bool {
	return store.ValidSyncDirection(string(d))
}

// AllowsSend reports whether automatic sends to the peer are permitted.
func (d SyncDirection) AllowsSend() bool {
	return syncpolicy.Send.Permitted(string(d))
}

// AllowsReceive reports whether receives from the peer are permitted.
func (d SyncDirection) AllowsReceive() bool {
	return syncpolicy.Receive.Permitted(string(d))
}

// BindingSyncPolicy configures per-content-type direction on one binding.
// It can only narrow the parent backend instance policy, governs automatic
// sends and receives, and is bypassed by explicit manual sends.
type BindingSyncPolicy struct {
	Text   SyncDirection `json:"text"`
	Images SyncDirection `json:"images"`
	Files  SyncDirection `json:"files"`
}

// DefaultBindingSyncPolicy returns bidirectional policy for all content types.
func DefaultBindingSyncPolicy() BindingSyncPolicy {
	return fromStoreBindingPolicy(store.DefaultBindingPolicy())
}

// Valid reports whether every field carries a valid SyncDirection.
func (p BindingSyncPolicy) Valid() bool {
	return toStoreBindingPolicy(p).Valid()
}

// Normalized replaces empty fields with bidirectional.
func (p BindingSyncPolicy) Normalized() BindingSyncPolicy {
	return fromStoreBindingPolicy(toStoreBindingPolicy(p))
}

func fromStoreBindingPolicy(p store.BindingPolicy) BindingSyncPolicy {
	p = p.Normalized()
	return BindingSyncPolicy{
		Text:   SyncDirection(p.Text),
		Images: SyncDirection(p.Images),
		Files:  SyncDirection(p.Files),
	}
}

func toStoreBindingPolicy(p BindingSyncPolicy) store.BindingPolicy {
	return store.BindingPolicy{
		Text:   string(p.Text),
		Images: string(p.Images),
		Files:  string(p.Files),
	}
}

func (p BackendSyncPolicy) forBinding(f syncpolicy.Flow, binding store.BindingPolicy) BackendSyncPolicy {
	return BackendSyncPolicy(syncpolicy.Rules(p).Restrict(f, binding))
}

// DeviceKind classifies the hardware form factor of a peer device.
type DeviceKind string

const (
	DeviceKindComputer DeviceKind = "computer"
	DeviceKindPhone    DeviceKind = "phone"
	DeviceKindTablet   DeviceKind = "tablet"
	DeviceKindUnknown  DeviceKind = "unknown"
)

// DeviceOS classifies the operating system family of a peer device.
type DeviceOS string

const (
	DeviceOSWindows DeviceOS = "windows"
	DeviceOSMacOS   DeviceOS = "macos"
	DeviceOSLinux   DeviceOS = "linux"
	DeviceOSiOS     DeviceOS = "ios"
	DeviceOSAndroid DeviceOS = "android"
	DeviceOSUnknown DeviceOS = "unknown"
)

// DeviceInfo carries optional, peer-reported display classification for a
// trusted device. It participates in no identity, trust, or sync decision.
type DeviceInfo struct {
	Kind DeviceKind `json:"kind"`
	OS   DeviceOS   `json:"os"`
}

// NormalizeDeviceInfo maps missing or unrecognized values to "unknown".
func NormalizeDeviceInfo(info DeviceInfo) DeviceInfo {
	switch info.Kind {
	case DeviceKindComputer, DeviceKindPhone, DeviceKindTablet, DeviceKindUnknown:
	default:
		info.Kind = DeviceKindUnknown
	}
	switch info.OS {
	case DeviceOSWindows, DeviceOSMacOS, DeviceOSLinux, DeviceOSiOS, DeviceOSAndroid, DeviceOSUnknown:
	default:
		info.OS = DeviceOSUnknown
	}
	return info
}

// SyncCompatibilityVersion identifies the baseline sync behavior of this Engine.
// Increase it only when a baseline change requires both peers to upgrade.
const SyncCompatibilityVersion uint32 = 1

// SyncCompatibilityStatus gives upgrade guidance for a trusted peer.
type SyncCompatibilityStatus string

const (
	SyncCompatibilityUnknown     SyncCompatibilityStatus = "unknown"
	SyncCompatibilityMatch       SyncCompatibilityStatus = "match"
	SyncCompatibilityUpdatePeer  SyncCompatibilityStatus = "update_peer"
	SyncCompatibilityUpdateLocal SyncCompatibilityStatus = "update_local"
)

// SyncCompatibility compares the running Engine with one trusted peer's latest
// observation. It does not affect pairing, transfer authorization, or sync.
type SyncCompatibility struct {
	LocalVersion          uint32                  `json:"local_version"`
	PeerVersion           uint32                  `json:"peer_version,omitempty"`
	PeerVersionObservedMS int64                   `json:"peer_version_observed_ms,omitempty"`
	PeerVersionCached     bool                    `json:"peer_version_cached,omitempty"`
	Status                SyncCompatibilityStatus `json:"status"`
}

// Device is one entry of the unified device list. The ID is derived from the
// device's public key and is not the legacy DeviceID of the tailcat session
// layer.
type Device struct {
	ID                string             `json:"id"`
	Name              string             `json:"name,omitempty"`          // set by the user
	ReportedName      string             `json:"reported_name,omitempty"` // what the device calls itself; untrusted text
	Fingerprint       string             `json:"fingerprint"`             // to check against the other device's screen
	Trust             string             `json:"trust"`
	Info              *DeviceInfo        `json:"device_info,omitempty"`
	SyncCompatibility *SyncCompatibility `json:"sync_compatibility,omitempty"`
	Revision          int64              `json:"revision"`
	UpdatedMs         int64              `json:"updated_ms"`
	Bindings          []DeviceBinding    `json:"bindings,omitempty"`
}

// DisplayName is the user's name for the device, else what it reports.
func (d Device) DisplayName() string {
	if d.Name != "" {
		return d.Name
	}
	return d.ReportedName
}

// DeviceBinding is one device-to-backend-instance path. It carries no address,
// credential or remote context.
type DeviceBinding struct {
	ID           string            `json:"id"`
	InstanceID   string            `json:"instance_id"`
	State        string            `json:"state"`
	SyncEnabled  bool              `json:"sync_enabled"`
	Policy       BindingSyncPolicy `json:"policy"`
	Revision     int64             `json:"revision"`
	LastActiveMs int64             `json:"last_active_ms,omitempty"`
	LastError    string            `json:"last_error,omitempty"` // a stable class, never raw backend text
	// Connection is the live link on this path right now.
	Connection Connection `json:"connection"`
	// ConnectionPath is the finite transport path classification when known:
	// "direct", "derp", "peer_relay", or "unknown". Never carries raw endpoints.
	ConnectionPath string `json:"connection_path,omitempty"`
	// LatencyMs is the last measured application round-trip time in milliseconds.
	LatencyMs int64 `json:"latency_ms,omitempty"`
	// LastCheckedMs is the Unix millisecond timestamp of the last link check.
	LastCheckedMs int64 `json:"last_checked_ms,omitempty"`
	// Ticket says the device proved it held a pairing ticket for this path.
	// It explains how the request arose; it grants nothing.
	Ticket bool `json:"ticket,omitempty"`
	// RelayRouteReady reports whether this device has a verified E2EE HTTP relay
	// fallback route ready while P2P is disconnected (contains no mailbox/token).
	RelayRouteReady bool `json:"relay_route_ready,omitempty"`
}

// RenameDeviceRequest sets the user's name for a device; "" clears it.
type RenameDeviceRequest struct {
	ID               string
	ExpectedRevision int64
	Name             string
}

// TrustDeviceRequest approves a pending device. The user must have compared
// the fingerprint on both screens, and the request carries the value they saw:
// if the device changed meanwhile it no longer matches.
type TrustDeviceRequest struct {
	ID                  string
	ExpectedRevision    int64
	ExpectedFingerprint string
}

// BindingRequest names a binding at a revision.
type BindingRequest struct {
	ID               string
	ExpectedRevision int64
}

// SetBindingSyncRequest pauses or resumes content sync on one path.
type SetBindingSyncRequest struct {
	ID               string
	ExpectedRevision int64
	Enabled          bool
}

// SetBindingPolicyRequest updates per-type sync directions on one path.
// It affects only subsequent new automatic sends and receives.
type SetBindingPolicyRequest struct {
	ID               string
	ExpectedRevision int64
	Policy           BindingSyncPolicy
}

// UpdateBindingRequest atomically updates sync_enabled and/or policy on one path.
type UpdateBindingRequest struct {
	ID               string
	ExpectedRevision int64
	Enabled          *bool
	Policy           *BindingSyncPolicy
}

// UnpairDeviceRequest ends trust in a device and removes every path to it.
type UnpairDeviceRequest struct {
	ID               string
	ExpectedRevision int64
}

func deviceStoreErr(err error) *fault.Error {
	switch {
	case errors.Is(err, store.ErrDeviceNotFound), errors.Is(err, store.ErrBindingNotFound):
		return fault.New(fault.NotFound, "no such device or binding")
	case errors.Is(err, store.ErrDeviceConflict), errors.Is(err, store.ErrBindingConflict):
		return fault.New(fault.Conflict, "the device changed; reload it")
	case errors.Is(err, store.ErrIdentityConflict):
		return fault.New(fault.IdentityMismatch, "the device identity conflicts with a registered one")
	}
	return fault.Retryable(fault.New(fault.Unavailable, "the device database failed"))
}

func (e *Node) toDevice(d store.Device, bs []store.Binding, links map[ids.Plugin]map[string]rpc.PeerLinkStatus) Device {
	out := Device{ID: d.ID, Name: d.Name, ReportedName: d.ReportedName, Trust: d.Trust, Revision: d.Revision, UpdatedMs: d.UpdatedMs,
		Fingerprint: identity.Fingerprint(e.ident.Public(), d.PublicKey)}
	if d.Trust == store.TrustTrusted {
		if d.DeviceKind != "" || d.DeviceOS != "" {
			info := NormalizeDeviceInfo(DeviceInfo{Kind: DeviceKind(d.DeviceKind), OS: DeviceOS(d.DeviceOS)})
			out.Info = &info
		}
		out.SyncCompatibility = e.peerSyncCompatibility(d, bs)
	}
	for _, b := range bs {
		out.Bindings = append(out.Bindings, e.toBindingWithLinks(b, links))
	}
	return out
}

func (e *Node) peerSyncCompatibility(d store.Device, bindings []store.Binding) *SyncCompatibility {
	compatibility := &SyncCompatibility{
		LocalVersion: e.localSyncCompatibilityVersion, PeerVersion: d.PeerSyncCompatVersion,
		PeerVersionObservedMS: d.PeerSyncVersionObservedMS, Status: SyncCompatibilityUnknown,
	}
	// A valid report can omit the version. Only an unobserved peer stays unknown.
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
	compatibility.PeerVersionCached = !e.hasLivePeerVersion(d, bindings)
	return compatibility
}

func (e *Node) hasLivePeerVersion(d store.Device, bindings []store.Binding) bool {
	for _, binding := range bindings {
		if binding.State != store.BindingAuthorized {
			continue
		}
		for _, backend := range e.peerProcs {
			if string(backend.id) == binding.InstanceID && backend.HasLivePeerVersion(binding, d) {
				return true
			}
		}
	}
	return false
}

func (e *Node) toBinding(b store.Binding) DeviceBinding {
	return e.toBindingWithLinks(b, e.peerLinkSnapshots())
}

func (e *Node) toBindingWithLinks(b store.Binding, links map[ids.Plugin]map[string]rpc.PeerLinkStatus) DeviceBinding {
	conn := Disconnected
	var path string
	var latencyMs, checkedMs int64
	for _, pb := range e.peerProcs {
		if string(pb.id) != b.InstanceID {
			continue
		}
		var st rpc.PeerLinkStatus
		var hasSt bool
		if snaps := links[pb.id]; snaps != nil {
			st, hasSt = snaps[b.DeviceID]
		}
		if pb.Connected(b.DeviceID) {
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
	}
	relayReady := b.State == store.BindingAuthorized && b.SyncEnabled && e.relay != nil && e.relay.routeReady(b.DeviceID)
	return DeviceBinding{ID: b.ID, InstanceID: b.InstanceID, State: b.State, SyncEnabled: b.SyncEnabled,
		Policy:   fromStoreBindingPolicy(b.Policy),
		Revision: b.Revision, LastActiveMs: b.LastActiveMs, LastError: b.LastError, Connection: conn,
		ConnectionPath: path, LatencyMs: latencyMs, LastCheckedMs: checkedMs, Ticket: b.Ticket,
		RelayRouteReady: relayReady}
}

func (e *Node) peerLinkSnapshots() map[ids.Plugin]map[string]rpc.PeerLinkStatus {
	if len(e.peerProcs) == 0 {
		return nil
	}
	out := make(map[ids.Plugin]map[string]rpc.PeerLinkStatus, len(e.peerProcs))
	for _, pb := range e.peerProcs {
		if snaps := pb.linkSnapshots(); len(snaps) > 0 {
			out[pb.id] = snaps
		}
	}
	return out
}

func (e *Node) deviceChanged(id string) {
	e.lifetime.Lock()
	e.commitObjsLocked([]ObjectRef{{Type: "device", ID: id}}, EventDevices)
	e.lifetime.Unlock()
}

// ListDevices returns every device with its paths, oldest first. Unpaired
// devices are not listed.
func (e *Node) ListDevices(ctx context.Context) ([]Device, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	out, derr := e.deviceList()
	if derr != nil {
		return nil, derr
	}
	return out, nil
}

// deviceList is every listed device with its paths, oldest first.
func (e *Node) deviceList() ([]Device, *fault.Error) {
	ds, err := e.st.Devices()
	if err != nil {
		return nil, deviceStoreErr(err)
	}
	links := e.peerLinkSnapshots()
	out := make([]Device, 0, len(ds))
	for _, d := range ds {
		if d.Trust == store.TrustRevoked {
			continue
		}
		bs, err := e.st.Bindings(d.ID)
		if err != nil {
			return nil, deviceStoreErr(err)
		}
		out = append(out, e.toDevice(d, bs, links))
	}
	return out, nil
}

func (e *Node) GetDevice(ctx context.Context, id string) (Device, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return Device{}, gerr
	}
	defer release()
	return e.loadDevice(id)
}

func (e *Node) loadDevice(id string) (Device, error) {
	d, err := e.st.Device(id)
	if err != nil || d.Trust == store.TrustRevoked {
		if err == nil {
			err = store.ErrDeviceNotFound
		}
		return Device{}, deviceStoreErr(err)
	}
	bs, err := e.st.Bindings(id)
	if err != nil {
		return Device{}, deviceStoreErr(err)
	}
	return e.toDevice(d, bs, e.peerLinkSnapshots()), nil
}

func validDeviceName(s string) bool {
	if len(s) > 64 || !utf8.ValidString(s) || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// RenameDevice sets the user's own name for a device.
func (e *Node) RenameDevice(ctx context.Context, req RenameDeviceRequest) (Device, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Device{}, gerr
	}
	defer release()
	if req.ID == "" || req.ExpectedRevision == 0 || !validDeviceName(req.Name) {
		return Device{}, fault.New(fault.InvalidArgument, "ID, a non-zero ExpectedRevision and a valid name (at most 64 bytes, no control characters) are required")
	}
	if _, err := e.st.SetDeviceName(req.ID, req.ExpectedRevision, req.Name); err != nil {
		return Device{}, deviceStoreErr(err)
	}
	e.deviceChanged(req.ID)
	return e.loadDevice(req.ID)
}

// TrustDevice approves a pending device after the user compared fingerprints.
// It grants no path: each binding needs its own AuthorizeBinding.
func (e *Node) TrustDevice(ctx context.Context, req TrustDeviceRequest) (Device, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Device{}, gerr
	}
	defer release()
	if req.ID == "" || req.ExpectedRevision == 0 || req.ExpectedFingerprint == "" {
		return Device{}, fault.New(fault.InvalidArgument, "ID, a non-zero ExpectedRevision and ExpectedFingerprint are required")
	}
	d, err := e.st.Device(req.ID)
	if err != nil {
		return Device{}, deviceStoreErr(err)
	}
	want := identity.Fingerprint(e.ident.Public(), d.PublicKey)
	if normFingerprint(req.ExpectedFingerprint) != normFingerprint(want) {
		return Device{}, fault.New(fault.IdentityMismatch, "the fingerprint does not match this device")
	}
	generation := e.auditGeneration()
	if _, err := e.st.TrustDevice(req.ID, req.ExpectedRevision); err != nil {
		return Device{}, deviceStoreErr(err)
	}
	if d.Trust != store.TrustTrusted {
		e.auditDeviceChange(generation, audit.StepDeviceTrusted, req.ID, "", "")
	}
	e.syncPeerStates()
	e.deviceChanged(req.ID)
	return e.loadDevice(req.ID)
}

// ApproveDeviceRequest binds approval to the device and every pending path shown.
type ApproveDeviceRequest struct {
	ID                  string
	ExpectedRevision    int64
	ExpectedFingerprint string
	Bindings            []BindingRequest
}

// ApproveDevice atomically trusts a device and authorizes its reviewed paths.
func (e *Node) ApproveDevice(ctx context.Context, req ApproveDeviceRequest) (Device, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Device{}, gerr
	}
	defer release()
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
	d, err := e.st.Device(req.ID)
	if err != nil {
		return Device{}, deviceStoreErr(err)
	}
	if normFingerprint(req.ExpectedFingerprint) != normFingerprint(identity.Fingerprint(e.ident.Public(), d.PublicKey)) {
		return Device{}, fault.New(fault.IdentityMismatch, "the fingerprint does not match this device")
	}
	generation := e.auditGeneration()
	if err := e.st.ApproveDevice(req.ID, req.ExpectedRevision, bindings); err != nil {
		return Device{}, deviceStoreErr(err)
	}
	count := len(bindings)
	e.auditRecordSystem(generation, audit.StepDeviceApproved, req.ID, "", &audit.StepMeta{
		TargetID: req.ID, TargetKind: "device", TargetCount: &count,
	})
	e.syncPeerStates()
	e.deviceChanged(req.ID)
	if d.Trust != store.TrustTrusted {
		e.productEvent(ctx, ProductEvent{Name: "pairing_completed", Result: "succeeded"})
	}
	return e.loadDevice(req.ID)
}

func normFingerprint(s string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
}

// AuthorizeBinding lets one path of a trusted device carry content.
func (e *Node) AuthorizeBinding(ctx context.Context, req BindingRequest) (DeviceBinding, error) {
	return e.bindingOp(ctx, req.ID, req.ExpectedRevision, audit.StepBindingAuthorized, true, func() (store.Binding, error) {
		return e.st.AuthorizeBinding(req.ID, req.ExpectedRevision)
	})
}

// SetBindingSync pauses or resumes content sync on one path only.
func (e *Node) SetBindingSync(ctx context.Context, req SetBindingSyncRequest) (DeviceBinding, error) {
	return e.UpdateBinding(ctx, UpdateBindingRequest{ID: req.ID, ExpectedRevision: req.ExpectedRevision, Enabled: &req.Enabled})
}

// SetBindingPolicy keeps live sessions while changing per-type directions.
func (e *Node) SetBindingPolicy(ctx context.Context, req SetBindingPolicyRequest) (DeviceBinding, error) {
	return e.UpdateBinding(ctx, UpdateBindingRequest{ID: req.ID, ExpectedRevision: req.ExpectedRevision, Policy: &req.Policy})
}

// UpdateBinding atomically updates sync_enabled and/or per-type policy by CAS.
// Live sessions are reconciled only when Enabled is modified.
func (e *Node) UpdateBinding(ctx context.Context, req UpdateBindingRequest) (DeviceBinding, error) {
	if req.Enabled == nil && req.Policy == nil {
		return DeviceBinding{}, fault.New(fault.InvalidArgument, "enabled or policy is required")
	}
	var sp *store.BindingPolicy
	if req.Policy != nil {
		if !req.Policy.Valid() {
			return DeviceBinding{}, fault.New(fault.InvalidArgument, "valid text, images and files sync directions are required")
		}
		p := toStoreBindingPolicy(*req.Policy)
		sp = &p
	}
	return e.bindingOp(ctx, req.ID, req.ExpectedRevision, audit.StepBindingUpdated, req.Enabled != nil, func() (store.Binding, error) {
		return e.st.UpdateBinding(req.ID, req.ExpectedRevision, req.Enabled, sp)
	})
}

func (e *Node) bindingOp(ctx context.Context, id string, rev int64, step audit.StepType, reconcile bool, do func() (store.Binding, error)) (DeviceBinding, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return DeviceBinding{}, gerr
	}
	defer release()
	if id == "" || rev == 0 {
		return DeviceBinding{}, fault.New(fault.InvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	generation := e.auditGeneration()
	e.lifetime.Lock()
	b, err := do()
	e.lifetime.Unlock()
	if err != nil {
		return DeviceBinding{}, deviceStoreErr(err)
	}
	e.auditDeviceChange(generation, step, b.DeviceID, b.ID, b.InstanceID)
	if !b.SyncEnabled || !syncpolicy.Receive.Permitted(b.Policy.Normalized().Files) {
		e.stopLANBinding(b.InstanceID, b.DeviceID, b.SyncEnabled, false)
	}
	if reconcile {
		e.syncPeerStates()
		e.refreshBindingRoute(b)
	}
	e.deviceChanged(b.DeviceID)
	return e.toBinding(b), nil
}

func (e *Node) refreshBindingRoute(b store.Binding) {
	if !b.SyncEnabled {
		if e.relay != nil {
			e.relay.revokePeer(b.DeviceID, false)
		}
		return
	}
	for _, backend := range e.peerProcs {
		if backend.lan == nil || string(backend.id) != b.InstanceID {
			continue
		}
		bridge := backend.lan.bridge
		if conn, ok := bridge.LANDirectSession(b.DeviceID); ok {
			bridge.Announce(nil, b.DeviceID, conn)
		}
	}
}

// RemoveBinding revokes one path; the device and its other paths stay.
func (e *Node) RemoveBinding(ctx context.Context, req BindingRequest) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	if req.ID == "" || req.ExpectedRevision == 0 {
		return fault.New(fault.InvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	b, err := e.st.Binding(req.ID)
	if err != nil {
		return deviceStoreErr(err)
	}
	generation := e.auditGeneration()
	e.lifetime.Lock()
	err = e.st.RemoveBinding(req.ID, req.ExpectedRevision)
	if err == nil && b.InstanceID == string(BackendTailcat) {
		e.catchup.forget(ids.Device(b.DeviceID))
	}
	e.lifetime.Unlock()
	if err != nil {
		return deviceStoreErr(err)
	}
	e.auditDeviceChange(generation, audit.StepBindingRemoved, b.DeviceID, b.ID, b.InstanceID)
	e.stopLANBinding(b.InstanceID, b.DeviceID, false, true)
	if e.relay != nil {
		e.relay.revokePeer(b.DeviceID, true)
	}
	e.syncPeerStates()
	e.deviceChanged(b.DeviceID)
	return nil
}

// UnpairDevice ends trust in the device and removes all its paths. Once the
// database commit returns, no binding of the device authorizes anything.
func (e *Node) UnpairDevice(ctx context.Context, req UnpairDeviceRequest) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	if req.ID == "" || req.ExpectedRevision == 0 {
		return fault.New(fault.InvalidArgument, "ID and a non-zero ExpectedRevision are required")
	}
	generation := e.auditGeneration()
	e.lifetime.Lock()
	err := e.st.RevokeDevice(req.ID, req.ExpectedRevision)
	if err == nil {
		e.clipboardLifecycle.ForgetPeer(req.ID)
		e.catchup.forget(ids.Device(req.ID))
	}
	e.lifetime.Unlock()
	if err != nil {
		return deviceStoreErr(err)
	}
	e.auditDeviceChange(generation, audit.StepDeviceRevoked, req.ID, "", "")
	for _, b := range e.peerProcs {
		if b.lan != nil {
			b.lan.bridge.StopPeer(req.ID, false, true)
		}
	}
	_ = e.st.DropIntroducer(req.ID) // what a removed device vouched for no longer counts
	if e.relay != nil {
		e.relay.revokePeer(req.ID, true)
	}
	e.syncPeerStates()
	e.deviceChanged(req.ID)
	e.candidatesChanged(req.ID)
	return nil
}
