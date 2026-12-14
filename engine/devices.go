package engine

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/usecase"
)

// Candidate is a device that could be paired. Name is what the introducers
// call it and is not verified; the fingerprint is only known after contact.
type Candidate struct {
	DeviceID    string       `json:"device_id"`
	BackendID   PluginID     `json:"backend_id"`
	Name        string       `json:"name"`
	Introducers []Introducer `json:"introducers"`
	LastSeenMs  int64        `json:"last_seen_ms"` // when it was last vouched for
	Ignored     bool         `json:"ignored"`
	// Requested: the user asked to pair and the Engine keeps trying until
	// RequestedUntilMs.
	Requested        bool  `json:"requested"`
	RequestedUntilMs int64 `json:"requested_until_ms,omitempty"`
}

// Introducer is a trusted device that vouched for a candidate.
type Introducer struct {
	DeviceID string `json:"device_id"`
	Name     string `json:"name"`
}

type PairCandidateRequest struct {
	RequestID RequestID
	DeviceID  string
	BackendID PluginID
}

// Channel is one external channel. It carries no address, credential or
// remote context.
type Channel struct {
	ID           string         `json:"id"`
	BackendID    PluginID       `json:"backend_id"`
	TargetKind   SyncTargetKind `json:"target_kind"`
	Name         string         `json:"name,omitempty"`          // set by the user
	ReportedName string         `json:"reported_name,omitempty"` // what the backend calls it; untrusted text
	Enabled      bool           `json:"enabled"`
	AutoApply    bool           `json:"auto_apply"` // received content is written to the clipboard
	// RemoteRevocation says removing the channel also leaves the remote group.
	// When false, removal is local only and the UI must say so.
	RemoteRevocation bool   `json:"remote_revocation"`
	Revision         int64  `json:"revision"`
	UpdatedMs        int64  `json:"updated_ms"`
	LastActiveMs     int64  `json:"last_active_ms,omitempty"`
	LastError        string `json:"last_error,omitempty"` // a stable class, never raw backend text
}

const (
	PeerDevice  = devices.PeerDevice
	PeerChannel = devices.PeerChannel
)

// Peer is one entry of the list users see: a device or an external channel.
type Peer struct {
	Kind    string   `json:"kind"`
	Device  *Device  `json:"device,omitempty"`
	Channel *Channel `json:"channel,omitempty"`
}

// AddChannelRequest enables a channel after the user paired with the remote
// service natively. RemoteContext identifies the group/account (a secret);
// adding the same context twice returns the existing channel.
type AddChannelRequest struct {
	BackendID     PluginID
	RemoteContext []byte
	ReportedName  string
}

type RenameChannelRequest struct {
	ID               string
	ExpectedRevision int64
	Name             string
}

type SetChannelEnabledRequest struct {
	ID               string
	ExpectedRevision int64
	Enabled          bool
}

type SetChannelAutoApplyRequest struct {
	ID               string
	ExpectedRevision int64
	AutoApply        bool
}

type RemoveChannelRequest struct {
	ID               string
	ExpectedRevision int64
}

// PairChannelRequest chooses a provider instance and its six-digit code.
// An empty code explicitly resumes the instance's existing provider pairing.
type PairChannelRequest struct {
	BackendID PluginID
	Code      string
}

const (
	DeviceTrustPending = devices.TrustPending
	DeviceTrustTrusted = devices.TrustTrusted
	BindingPending     = devices.BindingPending
	BindingAuthorized  = devices.BindingAuthorized
)

// SyncDirection controls automatic send and receive permission for one content
// category on a device-to-backend binding, from the local device's perspective.
type SyncDirection string

const (
	SyncDirectionBidirectional = SyncDirection(devices.SyncDirectionBidirectional)
	SyncDirectionSendOnly      = SyncDirection(devices.SyncDirectionSendOnly)
	SyncDirectionReceiveOnly   = SyncDirection(devices.SyncDirectionReceiveOnly)
	SyncDirectionDisabled      = SyncDirection(devices.SyncDirectionDisabled)
)

// BindingSyncPolicy configures per-content-type direction on one binding.
// It can only narrow the parent backend instance policy, governs automatic
// sends and receives, and is bypassed by explicit manual sends.
type BindingSyncPolicy struct {
	Text   SyncDirection `json:"text"`
	Images SyncDirection `json:"images"`
	Files  SyncDirection `json:"files"`
}

// DeviceKind classifies the hardware form factor of a peer device.
type DeviceKind string

const (
	DeviceKindComputer = DeviceKind(devices.DeviceKindComputer)
	DeviceKindPhone    = DeviceKind(devices.DeviceKindPhone)
	DeviceKindTablet   = DeviceKind(devices.DeviceKindTablet)
	DeviceKindUnknown  = DeviceKind(devices.DeviceKindUnknown)
)

// DeviceOS classifies the operating system family of a peer device.
type DeviceOS string

const (
	DeviceOSWindows = DeviceOS(devices.DeviceOSWindows)
	DeviceOSMacOS   = DeviceOS(devices.DeviceOSMacOS)
	DeviceOSLinux   = DeviceOS(devices.DeviceOSLinux)
	DeviceOSiOS     = DeviceOS(devices.DeviceOSiOS)
	DeviceOSAndroid = DeviceOS(devices.DeviceOSAndroid)
	DeviceOSUnknown = DeviceOS(devices.DeviceOSUnknown)
)

// DeviceInfo carries optional, peer-reported display classification for a
// trusted device. It participates in no identity, trust, or sync decision.
type DeviceInfo struct {
	Kind DeviceKind `json:"kind"`
	OS   DeviceOS   `json:"os"`
}

const (
	SyncCompatibilityVersion = devices.SyncCompatibilityVersion
)

// SyncCompatibilityStatus gives upgrade guidance for a trusted peer.
type SyncCompatibilityStatus string

const (
	SyncCompatibilityUnknown     = SyncCompatibilityStatus(devices.SyncCompatibilityUnknown)
	SyncCompatibilityMatch       = SyncCompatibilityStatus(devices.SyncCompatibilityMatch)
	SyncCompatibilityUpdatePeer  = SyncCompatibilityStatus(devices.SyncCompatibilityUpdatePeer)
	SyncCompatibilityUpdateLocal = SyncCompatibilityStatus(devices.SyncCompatibilityUpdateLocal)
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

// ApproveDeviceRequest binds approval to the device and every pending path shown.
type ApproveDeviceRequest struct {
	ID                  string
	ExpectedRevision    int64
	ExpectedFingerprint string
	Bindings            []BindingRequest
}

// ListCandidates lists the devices vouched for, ignored ones included (marked).
func (e *Engine) ListCandidates(ctx context.Context) ([]Candidate, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() ([]Candidate, error) {
		res, err := e.dev.ListCandidates()
		return convertList(res, outCandidate), err
	})
}

// IgnoreCandidate hides a candidate for good (until restored). Restoring is
// ignored=false.
func (e *Engine) IgnoreCandidate(ctx context.Context, deviceID string, ignored bool) error {
	return e.admitErr(ctx, lifecycle.AdmitHistoryMutate, func() error {
		return e.dev.IgnoreCandidate(deviceID, ignored)
	})
}

// PairCandidate asks to pair with a candidate: one attempt now, and while the
// device is away more attempts for 24 hours. The device is not trusted by this;
// it shows up as any new device would and both sides still approve it.
func (e *Engine) PairCandidate(ctx context.Context, req PairCandidateRequest) (OperationID, error) {
	result, err := e.instance().PairCandidate(ctx, inPairCandidateRequest(req))
	return OperationID(result), publicError(err)
}

// DisplayName is the user's name for the channel, else what the backend reports.
func (c Channel) DisplayName() string {
	return devices.Channel{Name: c.Name, ReportedName: c.ReportedName}.DisplayName()
}

// PairChannel pairs through the selected provider and records its private group
// context. Retrying an existing group preserves the user's channel settings.
func (e *Engine) PairChannel(ctx context.Context, req PairChannelRequest) (Channel, error) {
	result, err := e.instance().PairChannel(ctx, inPairChannelRequest(req))
	return outChannel(result), publicError(err)
}

func (e *Engine) AddChannel(ctx context.Context, req AddChannelRequest) (Channel, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (Channel, error) {
		res, err := e.dev.AddChannel(inAddChannelRequest(req), e.obs.Generation(), false)
		return outChannel(res), err
	})
}

// EnsureDefaultChannel registers a manifest default unless explicitly removed.
// A previously disabled channel is left unchanged.
func (e *Engine) EnsureDefaultChannel(ctx context.Context, req AddChannelRequest) error {
	return e.admitErr(ctx, lifecycle.AdmitHistoryMutate, func() error {
		_, err := e.dev.AddChannel(inAddChannelRequest(req), e.obs.Generation(), true)
		return err
	})
}

func (e *Engine) ListChannels(ctx context.Context) ([]Channel, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() ([]Channel, error) {
		res, err := e.dev.ListChannels()
		return convertList(res, outChannel), err
	})
}

func (e *Engine) GetChannel(ctx context.Context, id string) (Channel, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (Channel, error) {
		res, err := e.dev.GetChannel(id)
		return outChannel(res), err
	})
}

// ListPeers is the mixed list users see: devices first, then channels, each
// oldest first. Callers that need the difference read Kind.
func (e *Engine) ListPeers(ctx context.Context) ([]Peer, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() ([]Peer, error) {
		res, err := e.dev.ListPeers()
		return convertList(res, outPeer), err
	})
}

func (e *Engine) RenameChannel(ctx context.Context, req RenameChannelRequest) (Channel, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (Channel, error) {
		res, err := e.dev.RenameChannel(devices.RenameChannelRequest(req))
		return outChannel(res), err
	})
}

// SetChannelEnabled pauses or resumes the channel. Once it returns, the
// channel is no longer offered to the backend.
func (e *Engine) SetChannelEnabled(ctx context.Context, req SetChannelEnabledRequest) (Channel, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (Channel, error) {
		res, err := e.dev.SetChannelEnabled(devices.SetChannelEnabledRequest(req))
		return outChannel(res), err
	})
}

func (e *Engine) SetChannelAutoApply(ctx context.Context, req SetChannelAutoApplyRequest) (Channel, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (Channel, error) {
		res, err := e.dev.SetChannelAutoApply(devices.SetChannelAutoApplyRequest(req))
		return outChannel(res), err
	})
}

// RemoveChannel removes the channel. The channel is disabled first, so nothing
// more is sent. If the backend can leave the remote group it does so before
// the record is deleted; a failure keeps the record, so a later retry still
// can. Without remote revocation, removal is local only.
func (e *Engine) RemoveChannel(ctx context.Context, req RemoveChannelRequest) error {
	return e.admitErr(ctx, lifecycle.AdmitHistoryMutate, func() error {
		return e.dev.RemoveChannel(ctx, devices.RemoveChannelRequest(req))
	})
}

// Valid reports whether d is a known SyncDirection value.
func (d SyncDirection) Valid() bool {
	return devices.SyncDirection(d).Valid()
}

// AllowsSend reports whether automatic sends to the peer are permitted.
func (d SyncDirection) AllowsSend() bool {
	return devices.SyncDirection(d).AllowsSend()
}

// AllowsReceive reports whether receives from the peer are permitted.
func (d SyncDirection) AllowsReceive() bool {
	return devices.SyncDirection(d).AllowsReceive()
}

// DefaultBindingSyncPolicy returns bidirectional policy for all content types.
func DefaultBindingSyncPolicy() BindingSyncPolicy {
	return outBindingSyncPolicy(devices.DefaultBindingSyncPolicy())
}

// Valid reports whether every field carries a valid SyncDirection.
func (p BindingSyncPolicy) Valid() bool {
	return inBindingSyncPolicy(p).Valid()
}

// Normalized replaces empty fields with bidirectional.
func (p BindingSyncPolicy) Normalized() BindingSyncPolicy {
	return outBindingSyncPolicy(inBindingSyncPolicy(p).Normalized())
}

// NormalizeDeviceInfo maps missing or unrecognized values to "unknown".
func NormalizeDeviceInfo(info DeviceInfo) DeviceInfo {
	return outDeviceInfo(devices.NormalizeDeviceInfo(inDeviceInfo(info)))
}

// DisplayName is the user's name for the device, else what it reports.
func (d Device) DisplayName() string {
	return devices.Device{Name: d.Name, ReportedName: d.ReportedName}.DisplayName()
}

// ListDevices returns every device with its paths, oldest first. Unpaired
// devices are not listed.
func (e *Engine) ListDevices(ctx context.Context) ([]Device, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() ([]Device, error) {
		res, err := e.dev.ListDevices()
		return convertList(res, outDevice), err
	})
}

func (e *Engine) GetDevice(ctx context.Context, id string) (Device, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (Device, error) {
		res, err := e.dev.GetDevice(id)
		return outDevice(res), err
	})
}

// RenameDevice sets the user's own name for a device.
func (e *Engine) RenameDevice(ctx context.Context, req RenameDeviceRequest) (Device, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (Device, error) {
		res, err := e.dev.RenameDevice(devices.RenameDeviceRequest(req))
		return outDevice(res), err
	})
}

// TrustDevice approves a pending device after the user compared fingerprints.
// It grants no path: each binding needs its own AuthorizeBinding.
func (e *Engine) TrustDevice(ctx context.Context, req TrustDeviceRequest) (Device, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (Device, error) {
		res, err := e.dev.TrustDevice(devices.TrustDeviceRequest(req))
		return outDevice(res), err
	})
}

// ApproveDevice atomically trusts a device and authorizes its reviewed paths.
func (e *Engine) ApproveDevice(ctx context.Context, req ApproveDeviceRequest) (Device, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (Device, error) {
		res, err := e.dev.ApproveDevice(ctx, inApproveDeviceRequest(req))
		return outDevice(res), err
	})
}

// AuthorizeBinding lets one path of a trusted device carry content.
func (e *Engine) AuthorizeBinding(ctx context.Context, req BindingRequest) (DeviceBinding, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (DeviceBinding, error) {
		res, err := e.dev.AuthorizeBinding(devices.BindingRequest(req))
		return outDeviceBinding(res), err
	})
}

// SetBindingSync pauses or resumes content sync on one path only.
func (e *Engine) SetBindingSync(ctx context.Context, req SetBindingSyncRequest) (DeviceBinding, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (DeviceBinding, error) {
		res, err := e.dev.SetBindingSync(devices.SetBindingSyncRequest(req))
		return outDeviceBinding(res), err
	})
}

// SetBindingPolicy keeps live sessions while changing per-type directions.
func (e *Engine) SetBindingPolicy(ctx context.Context, req SetBindingPolicyRequest) (DeviceBinding, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (DeviceBinding, error) {
		res, err := e.dev.SetBindingPolicy(inSetBindingPolicyRequest(req))
		return outDeviceBinding(res), err
	})
}

// UpdateBinding atomically updates sync_enabled and/or per-type policy by CAS.
// Live sessions are reconciled only when Enabled is modified.
func (e *Engine) UpdateBinding(ctx context.Context, req UpdateBindingRequest) (DeviceBinding, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (DeviceBinding, error) {
		res, err := e.dev.UpdateBinding(inUpdateBindingRequest(req))
		return outDeviceBinding(res), err
	})
}

// RemoveBinding revokes one path; the device and its other paths stay.
func (e *Engine) RemoveBinding(ctx context.Context, req BindingRequest) error {
	return e.admitErr(ctx, lifecycle.AdmitHistoryMutate, func() error {
		return e.dev.RemoveBinding(devices.BindingRequest(req))
	})
}

// UnpairDevice ends trust in the device and removes all its paths. Once the
// database commit returns, no binding of the device authorizes anything.
func (e *Engine) UnpairDevice(ctx context.Context, req UnpairDeviceRequest) error {
	return e.admitErr(ctx, lifecycle.AdmitHistoryMutate, func() error {
		return e.dev.UnpairDevice(devices.UnpairDeviceRequest(req))
	})
}

// CreatePairingCode shows a new code (replacing the previous ticket only if
// this succeeds). The code finds this device; it grants nobody any trust.
func (e *Engine) CreatePairingCode(ctx context.Context) (PairingCode, error) {
	result, err := e.instance().CreatePairingCode(ctx)
	return PairingCode(result), publicError(err)
}

// CreatePairingCodeVia is CreatePairingCode for a chosen sync backend instance.
func (e *Engine) CreatePairingCodeVia(ctx context.Context, backend PluginID) (PairingCode, error) {
	result, err := e.instance().CreatePairingCodeVia(ctx, ids.Plugin(backend))
	return PairingCode(result), publicError(err)
}

// GetPairingCode returns the code being shown, if it is still valid.
func (e *Engine) GetPairingCode(ctx context.Context) (PairingCode, bool, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return PairingCode{}, false, publicError(gerr)
	}
	defer release()
	e.rt.Lock()
	c := e.offers.CodeLocked(time.Now())
	e.rt.Unlock()
	if c.Code == "" {
		return PairingCode{}, false, nil
	}
	return PairingCode{Code: c.Code, ExpiresAtMs: c.Expires.UnixMilli()}, true, nil
}

// CancelPairingCode withdraws the code and its ticket. They are invalid
// locally when this returns; telling the code service is best effort.
func (e *Engine) CancelPairingCode(ctx context.Context) error {
	return publicError(e.instance().CancelPairingCode(ctx))
}

// ExportPairingTicket returns the live ticket as text, for pairing without
// the code service (copy, command line, QR). It makes a ticket if none is live.
// The text is a secret equal to a password; show it only when the user asks.
func (e *Engine) ExportPairingTicket(ctx context.Context) (SensitiveTicket, error) {
	result, err := e.instance().ExportPairingTicket(ctx)
	return SensitiveTicket(result), publicError(err)
}

// ExportPairingTicketVia is ExportPairingTicket for a chosen sync backend instance.
func (e *Engine) ExportPairingTicketVia(ctx context.Context, backend PluginID) (SensitiveTicket, error) {
	result, err := e.instance().ExportPairingTicketVia(ctx, ids.Plugin(backend))
	return SensitiveTicket(result), publicError(err)
}

// JoinByCode pairs with the device showing a code. The result arrives through
// the returned operation. Both users must still approve each other.
func (e *Engine) JoinByCode(ctx context.Context, req JoinRequest) (OperationID, error) {
	result, err := e.instance().JoinByCode(ctx, inJoinRequest(req))
	return OperationID(result), publicError(err)
}

// JoinByTicket pairs with the device that issued a full ticket (the way that
// needs no code service). Both users must still approve each other.
func (e *Engine) JoinByTicket(ctx context.Context, req JoinTicketRequest) (OperationID, error) {
	result, err := e.instance().JoinByTicket(ctx, inJoinTicketRequest(req))
	return OperationID(result), publicError(err)
}

// GetOperation returns an operation while it is retained.
func (e *Engine) GetOperation(ctx context.Context, id OperationID) (Operation, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return Operation{}, publicError(gerr)
	}
	defer release()
	e.rt.Lock()
	defer e.rt.Unlock()
	result, err := e.node.GetOperationLocked(usecase.OperationID(id), time.Now())
	if err != nil {
		return Operation{}, publicError(err)
	}
	return outOperation(result), nil
}

// ListOperations returns all operations currently retained by this instance,
// newest first.
func (e *Engine) ListOperations(ctx context.Context) ([]Operation, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, publicError(gerr)
	}
	defer release()
	e.rt.Lock()
	defer e.rt.Unlock()
	return convertList(e.node.ListOperationsLocked(time.Now()), outOperation), nil
}

func inAddChannelRequest(v AddChannelRequest) devices.AddChannelRequest {
	return devices.AddChannelRequest{BackendID: ids.Plugin(v.BackendID), RemoteContext: v.RemoteContext, ReportedName: v.ReportedName}
}

func inApproveDeviceRequest(v ApproveDeviceRequest) devices.ApproveDeviceRequest {
	return devices.ApproveDeviceRequest{ID: v.ID, ExpectedRevision: v.ExpectedRevision, ExpectedFingerprint: v.ExpectedFingerprint, Bindings: convertList(v.Bindings, func(v BindingRequest) devices.BindingRequest { return devices.BindingRequest(v) })}
}

func inBindingSyncPolicy(v BindingSyncPolicy) devices.BindingSyncPolicy {
	return devices.BindingSyncPolicy{Text: devices.SyncDirection(v.Text), Images: devices.SyncDirection(v.Images), Files: devices.SyncDirection(v.Files)}
}

func inDeviceInfo(v DeviceInfo) devices.DeviceInfo {
	return devices.DeviceInfo{Kind: devices.DeviceKind(v.Kind), OS: devices.DeviceOS(v.OS)}
}

func inPairCandidateRequest(v PairCandidateRequest) usecase.PairCandidateRequest {
	return usecase.PairCandidateRequest{RequestID: usecase.RequestID(v.RequestID), DeviceID: v.DeviceID, BackendID: ids.Plugin(v.BackendID)}
}

func inPairChannelRequest(v PairChannelRequest) usecase.PairChannelRequest {
	return usecase.PairChannelRequest{BackendID: ids.Plugin(v.BackendID), Code: v.Code}
}

func inSetBindingPolicyRequest(v SetBindingPolicyRequest) devices.SetBindingPolicyRequest {
	return devices.SetBindingPolicyRequest{ID: v.ID, ExpectedRevision: v.ExpectedRevision, Policy: inBindingSyncPolicy(v.Policy)}
}

func inUpdateBindingRequest(v UpdateBindingRequest) devices.UpdateBindingRequest {
	return devices.UpdateBindingRequest{ID: v.ID, ExpectedRevision: v.ExpectedRevision, Enabled: v.Enabled, Policy: convertPtr(v.Policy, inBindingSyncPolicy)}
}

func outBindingSyncPolicy(v devices.BindingSyncPolicy) BindingSyncPolicy {
	return BindingSyncPolicy{Text: SyncDirection(v.Text), Images: SyncDirection(v.Images), Files: SyncDirection(v.Files)}
}

func outCandidate(v devices.Candidate) Candidate {
	return Candidate{
		DeviceID:         v.DeviceID,
		BackendID:        PluginID(v.BackendID),
		Name:             v.Name,
		Introducers:      convertList(v.Introducers, func(v devices.Introducer) Introducer { return Introducer(v) }),
		LastSeenMs:       v.LastSeenMs,
		Ignored:          v.Ignored,
		Requested:        v.Requested,
		RequestedUntilMs: v.RequestedUntilMs,
	}
}

func outChannel(v devices.Channel) Channel {
	return Channel{
		ID:               v.ID,
		BackendID:        PluginID(v.BackendID),
		TargetKind:       SyncTargetKind(v.TargetKind),
		Name:             v.Name,
		ReportedName:     v.ReportedName,
		Enabled:          v.Enabled,
		AutoApply:        v.AutoApply,
		RemoteRevocation: v.RemoteRevocation,
		Revision:         v.Revision,
		UpdatedMs:        v.UpdatedMs,
		LastActiveMs:     v.LastActiveMs,
		LastError:        v.LastError,
	}
}

func outDevice(v devices.Device) Device {
	return Device{
		ID:                v.ID,
		Name:              v.Name,
		ReportedName:      v.ReportedName,
		Fingerprint:       v.Fingerprint,
		Trust:             v.Trust,
		Info:              convertPtr(v.Info, outDeviceInfo),
		SyncCompatibility: convertPtr(v.SyncCompatibility, outSyncCompatibility),
		Revision:          v.Revision,
		UpdatedMs:         v.UpdatedMs,
		Bindings:          convertList(v.Bindings, outDeviceBinding),
	}
}

func outDeviceBinding(v devices.DeviceBinding) DeviceBinding {
	return DeviceBinding{
		ID:              v.ID,
		InstanceID:      v.InstanceID,
		State:           v.State,
		SyncEnabled:     v.SyncEnabled,
		Policy:          outBindingSyncPolicy(v.Policy),
		Revision:        v.Revision,
		LastActiveMs:    v.LastActiveMs,
		LastError:       v.LastError,
		Connection:      Connection(v.Connection),
		ConnectionPath:  v.ConnectionPath,
		LatencyMs:       v.LatencyMs,
		LastCheckedMs:   v.LastCheckedMs,
		Ticket:          v.Ticket,
		RelayRouteReady: v.RelayRouteReady,
	}
}

func outDeviceInfo(v devices.DeviceInfo) DeviceInfo {
	return DeviceInfo{Kind: DeviceKind(v.Kind), OS: DeviceOS(v.OS)}
}

func outPeer(v devices.Peer) Peer {
	return Peer{Kind: v.Kind, Device: convertPtr(v.Device, outDevice), Channel: convertPtr(v.Channel, outChannel)}
}

func outSyncCompatibility(v devices.SyncCompatibility) SyncCompatibility {
	return SyncCompatibility{
		LocalVersion:          v.LocalVersion,
		PeerVersion:           v.PeerVersion,
		PeerVersionObservedMS: v.PeerVersionObservedMS,
		PeerVersionCached:     v.PeerVersionCached,
		Status:                SyncCompatibilityStatus(v.Status),
	}
}
