package api

// LANInstance identifies the built-in LAN Direct path, outside the plugin ID grammar.
const LANInstance = "engine:lan"

const (
	DeviceTrustPending = "pending"
	DeviceTrustTrusted = "trusted"

	BindingPending    = "pending"
	BindingAuthorized = "authorized"

	PeerDevice  = "device"
	PeerChannel = "channel"

	SyncCompatibilityVersion uint32 = 1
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

// SyncDirection controls automatic send and receive permission for one content
// category on a device-to-backend binding, from the local device's perspective.
type SyncDirection string

const (
	SyncDirectionBidirectional SyncDirection = "bidirectional"
	SyncDirectionSendOnly      SyncDirection = "send_only"
	SyncDirectionReceiveOnly   SyncDirection = "receive_only"
	SyncDirectionDisabled      SyncDirection = "disabled"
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

// LANDecision targets a live review, a waiting card (reject only), or a local rearm token.
type LANDecision struct {
	RequestID string
	Action    string
	Approval  ApproveDeviceRequest
}

// Device is one entry of the unified device list. The ID is derived from the
// device's public key and is not the legacy DeviceID of the tailcat session
// layer.
type Device struct {
	LANRequestID        string `json:"lan_request_id,omitempty"`
	LANRequestExpiresMS int64  `json:"lan_request_expires_ms,omitempty"`
	LANRearmID          string `json:"lan_rearm_id,omitempty"`
	LANRequestRestore   bool   `json:"lan_request_restore,omitempty"`
	LANRequestAutomatic bool   `json:"lan_request_automatic,omitempty"`
	LANRequestSent      bool   `json:"lan_request_sent,omitempty"`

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

// BindingRequest names a binding at a revision.
type BindingRequest struct {
	ID               string
	ExpectedRevision int64
}

// ApproveDeviceRequest binds approval to the device and every pending path shown.
type ApproveDeviceRequest struct {
	// PairingScope explicitly includes LAN for a new built-in peer.
	// "both" enables both paths, "lan" pauses cross-network sync.
	// Empty preserves approval of the displayed pending paths only.
	PairingScope        string
	ID                  string
	ExpectedRevision    int64
	ExpectedFingerprint string
	Bindings            []BindingRequest
}

// Connection is the link to a paired device.
type Connection string

const (
	Disconnected Connection = "disconnected"
	Connecting   Connection = "connecting"
	Connected    Connection = "connected"
)

// PairingCode is a code this device shows. It is sensitive: only the explicit
// methods return it, never State or events.
type PairingCode struct {
	Code        string `json:"code"` // "NNN-NNN"
	ExpiresAtMs int64  `json:"expires_at_ms"`
}

// PairingCodeState says whether a code is showing, without revealing it.
type PairingCodeState struct {
	Active      bool  `json:"active"`
	ExpiresAtMs int64 `json:"expires_at_ms,omitempty"`
}

// SensitiveTicket is a full pairing ticket as text. Whoever holds it can
// start pairing with this device (which still needs the user's approval on
// both sides); treat it like a password.
type SensitiveTicket struct {
	Ticket      string `json:"ticket"`
	ExpiresAtMs int64  `json:"expires_at_ms"`
}

// DisplayName is the user's name for the channel, else what the backend reports.
func (c Channel) DisplayName() string {
	if c.Name != "" {
		return c.Name
	}
	return c.ReportedName
}

// DisplayName is the user's name for the device, else what it reports.
func (d Device) DisplayName() string {
	if d.Name != "" {
		return d.Name
	}
	return d.ReportedName
}

// Valid reports whether d is a known SyncDirection value.
func (d SyncDirection) Valid() bool {
	switch d {
	case SyncDirectionBidirectional, SyncDirectionSendOnly, SyncDirectionReceiveOnly, SyncDirectionDisabled:
		return true
	}
	return false
}

// AllowsSend reports whether automatic sends to the peer are permitted.
func (d SyncDirection) AllowsSend() bool {
	return d == SyncDirectionBidirectional || d == SyncDirectionSendOnly
}

// AllowsReceive reports whether receives from the peer are permitted.
func (d SyncDirection) AllowsReceive() bool {
	return d == SyncDirectionBidirectional || d == SyncDirectionReceiveOnly
}

// Valid reports whether every field carries a valid SyncDirection.
func (p BindingSyncPolicy) Valid() bool {
	return p.Text.Valid() && p.Images.Valid() && p.Files.Valid()
}

// Normalized replaces empty fields with bidirectional.
func (p BindingSyncPolicy) Normalized() BindingSyncPolicy {
	if p.Text == "" {
		p.Text = SyncDirectionBidirectional
	}
	if p.Images == "" {
		p.Images = SyncDirectionBidirectional
	}
	if p.Files == "" {
		p.Files = SyncDirectionBidirectional
	}
	return p
}

type PairCandidateRequest struct {
	RequestID RequestID
	DeviceID  string
	BackendID PluginID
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

// JoinRequest pairs with the device showing Code.
type JoinRequest struct {
	BackendID PluginID
	RequestID RequestID
	Code      string
}

// JoinTicketRequest pairs with the device that issued Ticket.
type JoinTicketRequest struct {
	BackendID PluginID
	RequestID RequestID
	Ticket    string
}
