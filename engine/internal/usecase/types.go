package usecase

import (
	"context"
	"maps"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifetime "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/store"
)

type (
	// OperationID names an asynchronous operation of one instance.
	OperationID string
	// RequestID is chosen by the caller to make a request idempotent.
	RequestID string
)

// Lifecycle is where an instance is in its life.
type Lifecycle string

const (
	LifecycleCreated  Lifecycle = lifetime.Created
	LifecycleStarting Lifecycle = lifetime.Starting
	LifecycleRunning  Lifecycle = lifetime.Running
	LifecycleStopping Lifecycle = lifetime.Stopping
	LifecycleStopped  Lifecycle = lifetime.Stopped
	LifecycleClosed   Lifecycle = lifetime.Closed
)

// RuntimeState tells the engine whether the host lets it use the network.
type RuntimeState string

const (
	RuntimeActive    RuntimeState = lifetime.Active
	RuntimeSuspended RuntimeState = lifetime.Suspended
)

// ---- settings ----

// Limits retains additional SDK limits within the 4 GiB protocol total.
// A zero MaxFileBytes removes the separate SDK limit on each file.
// The cross-network file budget belongs to SyncSettings.
type Limits struct {
	MaxFileBytes  int64 `json:"max_file_bytes"`
	MaxTotalBytes int64 `json:"max_total_bytes"`
}

func (lim Limits) fileByteLimit() int64 {
	if lim.MaxFileBytes == 0 {
		return lim.MaxTotalBytes
	}
	return lim.MaxFileBytes
}

type DirectorySyncSettings struct {
	Automatic bool `json:"automatic"`
}

// RelaySyncSettings configures the optional zero-knowledge E2EE HTTP relay
// fallback used when a target peer's P2P session is offline (0036).
type RelaySyncSettings struct {
	Enabled      bool   `json:"enabled"`
	URL          string `json:"url,omitempty"`
	AccessKey    string `json:"-"`                        // secret: never serialized in State snapshots
	HasAccessKey bool   `json:"has_access_key,omitempty"` // output-only indicator set in State snapshots
	MaxBytes     int64  `json:"max_bytes,omitempty"`      // 0: default 25 MiB
}

// LanDirectSettings configures explicit transfers over the local network.
type LanDirectSettings struct {
	Enabled bool `json:"enabled"`
}

// SyncSettings holds host sync policy. With Enabled=false the engine keeps
// connections without sending or applying content. Individual backend
// permissions are in Settings.BackendPolicies.
type SyncSettings struct {
	CrossNetworkFileMaxBytes int64                 `json:"cross_network_file_max_bytes"` // 0 disables file transfer
	LanDirect                LanDirectSettings     `json:"lan_direct"`
	Directories              DirectorySyncSettings `json:"directories"`
	Relay                    RelaySyncSettings     `json:"relay"`
	Enabled                  bool                  `json:"enabled"`
	Automatic                bool                  `json:"automatic"`
	OnRestore                bool                  `json:"on_restore"`
	Files                    bool                  `json:"files"`
	// Introductions: tell connected devices which others this one vouches for,
	// and accept theirs as candidates (see docs/architecture/identity-and-trust.md).
	Introductions bool `json:"introductions"`
}

// BackendSyncPolicy is the standard per-backend policy Engine enforces for
// both sending and receiving. Text includes HTML and other non-image
// formats. AutoFileMaxBytes limits automatically sent files only: if any file
// is larger, that backend skips the whole automatic commit; 0 means no
// extra threshold. Manual (explicit) sends ignore it.
type BackendSyncPolicy struct {
	Text             bool  `json:"text"`
	Images           bool  `json:"images"`
	Files            bool  `json:"files"`
	AutoFileMaxBytes int64 `json:"auto_file_max_bytes"`
}

// DefaultBackendPolicy allows everything.
func DefaultBackendPolicy() BackendSyncPolicy {
	return BackendSyncPolicy{Text: true, Images: true, Files: true}
}

// Settings is the complete typed configuration. Parsing files and watching
// them is the host's job.
// FileCacheSettings is retained for compatibility with older SDK callers.
// Use StorageSettings for the shared application-managed storage budget.
type FileCacheSettings struct {
	MaxBytes int64 `json:"max_bytes"`
}

// StorageSettings controls the budget shared by application-managed storage.
type StorageSettings struct {
	MaxBytes int64 `json:"max_bytes"` // 0 selects the default
}

type HistoryCleanupSettings = history.CleanupSettings

type Settings struct {
	Storage       StorageSettings        `json:"storage"`
	History       HistoryCleanupSettings `json:"history"`
	FileCache     FileCacheSettings      `json:"file_cache"`
	DeviceName    string                 `json:"device_name"` // empty: the default name chosen at first start
	RendezvousURL string                 `json:"rendezvous_url"`
	Limits        Limits                 `json:"limits"`
	Sync          SyncSettings           `json:"sync"`
	// BackendPolicies has one entry per assembled sync backend. Missing
	// entries take DefaultBackendPolicy; an unknown ID is invalid_argument.
	// Reads return the complete effective map.
	BackendPolicies map[ids.Plugin]BackendSyncPolicy `json:"backend_policies"`
}

func (s Settings) clone() Settings {
	m := make(map[ids.Plugin]BackendSyncPolicy, len(s.BackendPolicies))
	maps.Copy(m, s.BackendPolicies)
	s.BackendPolicies = m
	s.History.ExcludedTags = append([]string{}, s.History.ExcludedTags...)
	return s
}

// SettingsState is the effective settings and their revision.
type SettingsState struct {
	Revision uint64   `json:"revision,string"`
	Value    Settings `json:"value"`
}

// UpdateSettingsRequest replaces the settings as a whole. ExpectedRevision
// must be the revision the caller based Value on.
type UpdateSettingsRequest struct {
	ExpectedRevision uint64
	Value            Settings
}

// ---- capabilities ----

// Ability is the availability of a host function.
type Ability string

const (
	AbilityAvailable          Ability = "available"
	AbilityPermissionRequired Ability = "permission_required"
	AbilityUnavailable        Ability = "unavailable"
	AbilityUnsupported        Ability = "unsupported"
)

// HostCapabilities is what the host can do right now. By default nothing.
type HostCapabilities struct {
	ReadFormats  []string `json:"read_formats"`  // MIME types the host can read from the clipboard
	WriteFormats []string `json:"write_formats"` // MIME types the host can write
	ReadFiles    bool     `json:"read_files"`
	WriteFiles   bool     `json:"write_files"`
	Observe      Ability  `json:"observe"` // watching the clipboard for changes
	Apply        Ability  `json:"apply"`   // writing received content
}

// Capabilities is what the engine will actually do: the host's declaration,
// the formats the core supports, and their intersection.
type Capabilities struct {
	Host        HostCapabilities `json:"host"`
	CoreFormats []string         `json:"core_formats"`
	Effective   HostCapabilities `json:"effective"`
	// Restrictions explains why something is unavailable though the host could
	// do it: "not_running", "suspended", "sync_disabled".
	Restrictions []string `json:"restrictions,omitempty"`
}

// ---- pairing and devices ----

// Connection is the link to a paired device.
type (
	Connection                 = devices.Connection
	SyncDirection              = devices.SyncDirection
	BindingSyncPolicy          = devices.BindingSyncPolicy
	DeviceKind                 = devices.DeviceKind
	DeviceOS                   = devices.DeviceOS
	DeviceInfo                 = devices.DeviceInfo
	SyncCompatibilityStatus    = devices.SyncCompatibilityStatus
	SyncCompatibility          = devices.SyncCompatibility
	Device                     = devices.Device
	DeviceBinding              = devices.DeviceBinding
	Channel                    = devices.Channel
	Peer                       = devices.Peer
	Candidate                  = devices.Candidate
	Introducer                 = devices.Introducer
	RenameDeviceRequest        = devices.RenameDeviceRequest
	TrustDeviceRequest         = devices.TrustDeviceRequest
	ApproveDeviceRequest       = devices.ApproveDeviceRequest
	BindingRequest             = devices.BindingRequest
	SetBindingSyncRequest      = devices.SetBindingSyncRequest
	SetBindingPolicyRequest    = devices.SetBindingPolicyRequest
	UpdateBindingRequest       = devices.UpdateBindingRequest
	UnpairDeviceRequest        = devices.UnpairDeviceRequest
	AddChannelRequest          = devices.AddChannelRequest
	RenameChannelRequest       = devices.RenameChannelRequest
	SetChannelEnabledRequest   = devices.SetChannelEnabledRequest
	SetChannelAutoApplyRequest = devices.SetChannelAutoApplyRequest
	RemoveChannelRequest       = devices.RemoveChannelRequest
)

const (
	Disconnected                 = devices.Disconnected
	Connecting                   = devices.Connecting
	Connected                    = devices.Connected
	DeviceTrustPending           = devices.TrustPending
	DeviceTrustTrusted           = devices.TrustTrusted
	BindingPending               = devices.BindingPending
	BindingAuthorized            = devices.BindingAuthorized
	PeerDevice                   = devices.PeerDevice
	PeerChannel                  = devices.PeerChannel
	SyncDirectionBidirectional   = devices.SyncDirectionBidirectional
	SyncDirectionSendOnly        = devices.SyncDirectionSendOnly
	SyncDirectionReceiveOnly     = devices.SyncDirectionReceiveOnly
	SyncDirectionDisabled        = devices.SyncDirectionDisabled
	DeviceKindComputer           = devices.DeviceKindComputer
	DeviceKindPhone              = devices.DeviceKindPhone
	DeviceKindTablet             = devices.DeviceKindTablet
	DeviceKindUnknown            = devices.DeviceKindUnknown
	DeviceOSWindows              = devices.DeviceOSWindows
	DeviceOSMacOS                = devices.DeviceOSMacOS
	DeviceOSLinux                = devices.DeviceOSLinux
	DeviceOSiOS                  = devices.DeviceOSiOS
	DeviceOSAndroid              = devices.DeviceOSAndroid
	DeviceOSUnknown              = devices.DeviceOSUnknown
	SyncCompatibilityVersion     = devices.SyncCompatibilityVersion
	SyncCompatibilityUnknown     = devices.SyncCompatibilityUnknown
	SyncCompatibilityMatch       = devices.SyncCompatibilityMatch
	SyncCompatibilityUpdatePeer  = devices.SyncCompatibilityUpdatePeer
	SyncCompatibilityUpdateLocal = devices.SyncCompatibilityUpdateLocal
)

func NormalizeDeviceInfo(info DeviceInfo) DeviceInfo { return devices.NormalizeDeviceInfo(info) }
func DefaultBindingSyncPolicy() BindingSyncPolicy    { return devices.DefaultBindingSyncPolicy() }

func (p BackendSyncPolicy) forBinding(f syncpolicy.Flow, binding store.BindingPolicy) BackendSyncPolicy {
	return BackendSyncPolicy(syncpolicy.Rules(p).Restrict(f, binding))
}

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

// JoinRequest pairs with the device showing Code.
type JoinRequest struct {
	BackendID ids.Plugin
	RequestID RequestID
	Code      string
}

// JoinTicketRequest pairs with the device that issued Ticket.
type JoinTicketRequest struct {
	BackendID ids.Plugin
	RequestID RequestID
	Ticket    string
}

// ---- operations ----

// OperationKind is what an operation does.
type OperationKind string

const (
	OperationPairing OperationKind = "pairing"
	OperationSend    OperationKind = "send"
	OperationReceive OperationKind = "receive"
)

// Phase is how far an operation is.
type Phase string

const (
	PhaseResolving   Phase = "resolving"
	PhaseConnecting  Phase = "connecting"
	PhaseHandshaking Phase = "handshaking"
	PhaseSucceeded   Phase = "succeeded"
	PhaseFailed      Phase = "failed"
	PhaseQueued      Phase = "queued"
	PhaseSending     Phase = "sending"
	PhaseReceiving   Phase = "receiving"
	PhaseCompleted   Phase = "completed"
)

// PairingResult is the outcome of a successful pairing operation. The device
// is now in the device list as pending: the user compares Fingerprint with the
// other screen, then calls TrustDevice and AuthorizeBinding. Waiting for the
// other side's approval is a success; the path connects once both agree.
type PairingResult struct {
	PeerID                 ids.Device `json:"peer_id"`
	Fingerprint            string     `json:"fingerprint"`
	AwaitingLocalApproval  bool       `json:"awaiting_local_approval"`
	AwaitingRemoteApproval bool       `json:"awaiting_remote_approval"`
}

// Operation tracks an asynchronous request. It never contains the code or the
// address that started it.
type Operation struct {
	ID          OperationID    `json:"id"`
	RequestID   RequestID      `json:"request_id"`
	Kind        OperationKind  `json:"kind"`
	HistoryID   HistoryID      `json:"history_id,omitempty"`
	CreatedAtMs int64          `json:"created_at_ms"`
	UpdatedAtMs int64          `json:"updated_at_ms"`
	Phase       Phase          `json:"phase"`
	Pairing     *PairingResult `json:"pairing,omitempty"`
	Error       *fault.Error   `json:"error,omitempty"`
	// Send operations only:
	Targets []delivery.TargetStatus `json:"targets,omitempty"`
	Outcome delivery.Outcome        `json:"outcome,omitempty"`
	// Receive operations only:
	Receive *ReceiveOperation `json:"receive,omitempty"`
}

// Done reports whether the operation reached a final phase.
func (o Operation) Done() bool {
	return o.Phase == PhaseSucceeded || o.Phase == PhaseFailed || o.Phase == PhaseCompleted
}

// Origin says where submitted content came from.
type Origin string

const (
	OriginExplicit  Origin = "explicit"  // the user asked to send it
	OriginClipboard Origin = "clipboard" // seen by ObserveClipboard; not accepted from outside
	originAutomatic Origin = "automatic" // submitted through CommitAutomaticText
)

// SubmitRequest asks the engine to send leased content to the devices that are
// connected right now.
type SubmitRequest struct {
	restored         bool
	reconnectCatchup bool
	localOnly        bool
	userInitiated    bool
	suppressCue      bool
	automaticHash    [32]byte
	history          HistoryID // set by SendHistory only
	RequestID        RequestID
	LeaseID          content.LeaseID
	Origin           Origin
	// BackendIDs, if non-empty, limits the send to those backends (sorted,
	// validated by CommitContent).
	BackendIDs []ids.Plugin
	// DeviceIDs, if non-empty, limits a peer-session send to those paired
	// devices (sorted, validated by CommitContent). Other backend kinds send nothing.
	DeviceIDs           []ids.Device
	excludeOriginDevice ids.Device // set by SyncRestoredHistory to avoid bouncing back to a remote_device origin

	action   *actionRun      // set by RunAction only
	traceCtx context.Context // optional local trace parent captured before locking
}

// ReceiveState is the lifecycle state of an inbound transfer operation.
type ReceiveState string

const (
	ReceiveReceiving ReceiveState = "receiving"
	ReceiveCommitted ReceiveState = "committed"
	ReceiveDiscarded ReceiveState = "discarded"
	ReceiveFailed    ReceiveState = "failed"
)

// ReceiveProgress is the in-memory byte/part progress of one inbound transfer.
// It is never persisted to SQLite and contains no filenames, paths or content.
type ReceiveProgress struct {
	BytesReceived int64 `json:"bytes_received"`
	TotalBytes    int64 `json:"total_bytes"`
	PartIndex     int   `json:"part_index,omitempty"`
	PartCount     int   `json:"part_count,omitempty"`
}

// ReceiveOperation tracks an in-flight or recently completed inbound peer transfer.
type ReceiveOperation struct {
	BackendID      ids.Plugin              `json:"backend_id"`
	PeerID         ids.Device              `json:"peer_id"`
	State          ReceiveState            `json:"state"`
	ContentKind    string                  `json:"content_kind,omitempty"`
	FileCount      int                     `json:"file_count,omitempty"`
	TransportRoute delivery.TransportRoute `json:"transport_route,omitempty"`
	Progress       ReceiveProgress         `json:"progress"`
}

// ---- state and events ----

// Self identifies this device.
type Self struct {
	ID   ids.Device `json:"id"`
	Name string     `json:"name"`
}

// State is a consistent, secret-free snapshot.
type State struct {
	InstanceID   ids.Instance      `json:"instance_id"`
	Revision     uint64            `json:"revision,string"`
	Lifecycle    Lifecycle         `json:"lifecycle"`
	Runtime      RuntimeState      `json:"runtime"`
	Self         Self              `json:"self"`
	Settings     SettingsState     `json:"settings"`
	Capabilities Capabilities      `json:"capabilities"`
	Devices      []Device          `json:"devices"`
	PairingCode  PairingCodeState  `json:"pairing_code"`
	Operations   []Operation       `json:"operations"`
	Received     []ReceivedContent `json:"received"`
	// HistoryRevision is the persisted revision of the history collection.
	HistoryRevision uint64 `json:"history_revision,string"`
	// ActiveApply is the application in progress, if any. Only one at a time.
	ActiveApply *ActiveApply `json:"active_apply,omitempty"`
}

// ApplyKind says what an ActiveApply writes.
type ApplyKind string

const (
	ApplyKindReceived ApplyKind = "received"
	ApplyKindHistory  ApplyKind = "history"
)

// ActiveApply names the received content a host is writing to the system.
type ActiveApply struct {
	Kind      ApplyKind  `json:"kind"`
	HistoryID HistoryID  `json:"history_id,omitempty"` // only for Kind history; may be deleted meanwhile
	ReceiptID ReceiptID  `json:"receipt_id"`
	ContentID content.ID `json:"content_id"`
}

// ReceiptID names an entry of the received list.
type ReceiptID string

// ApplyState is whether this device has put received content to use.
type ApplyState = clipboard.ApplyState

const (
	ApplyAvailable = clipboard.Available
	ApplyApplying  = clipboard.Applying
	ApplyApplied   = clipboard.Applied
	ApplyFailed    = clipboard.Failed
	ApplyDeferred  = clipboard.Deferred
)

// DeliveryMode describes how the receiver first admitted a delivery.
type DeliveryMode string

const (
	DeliveryLive    DeliveryMode = "live"
	DeliveryCatchup DeliveryMode = "catchup"
)

// ReceivedContent is content that arrived from a paired device. It is listed
// for a limited time and count; it is not a history and does not survive a
// restart. Read it through RetainContent and ReadContent.
type ReceivedContent struct {
	ReceiptID ReceiptID          `json:"receipt_id"`
	Content   content.Descriptor `json:"content"`
	PeerID    ids.Device         `json:"peer_id,omitempty"` // empty for external channels
	// ChannelID is set instead of PeerID when the content came from an
	// external channel; AutoApply then says the host should write it to the
	// clipboard right away (the channel's setting when it arrived).
	ChannelID    string       `json:"channel_id,omitempty"`
	AutoApply    bool         `json:"auto_apply,omitempty"`
	ReceivedAtMs int64        `json:"received_at_ms"`
	ExpiresAtMs  int64        `json:"expires_at_ms"`
	ApplyState   ApplyState   `json:"apply_state"`
	DeliveryMode DeliveryMode `json:"delivery_mode"`
	SendSeq      uint64       `json:"send_seq,omitempty"` // zero for unsequenced peers
	SendIntent   string       `json:"send_intent,omitempty"`
	// AutoApplySuperseded blocks automatic writes while keeping manual use available.
	AutoApplySuperseded bool `json:"auto_apply_superseded,omitempty"`
	// HistoryID links the persisted record; empty when persist was off. The
	// record may be gone already, so GetItem can return not_found.
	HistoryID HistoryID `json:"history_id,omitempty"`
}

// EventKind says which part of State changed.
type EventKind string

const (
	EventLifecycle    EventKind = "lifecycle"
	EventRuntime      EventKind = "runtime"
	EventSettings     EventKind = "settings"
	EventCapabilities EventKind = "capabilities"
	EventPairingCode  EventKind = "pairing_code"
	EventOperations   EventKind = "operations"
	EventSubmissions  EventKind = "submissions" // Objects: type "submission", ID = RequestID
	EventReceived     EventKind = "received"
	EventApply        EventKind = "apply"
	EventHistory      EventKind = "history" // Objects: type "history", ID = HistoryID
	EventDevices      EventKind = "devices" // Objects: type "device", ID = Device.ID
	EventAudit        EventKind = "audit"   // Content-free refresh hint for local audit log
	// EventResourceWarning is a hint that something was refused for lack of
	// room. It is not a task: losing it loses nothing.
	EventResourceWarning EventKind = "resource_warning"
)

// ObjectRef points at something that changed; fetch details with a query.
type ObjectRef struct {
	Type string `json:"type"` // "operation"
	ID   string `json:"id"`
}

// Event announces one change. It carries no content and no secrets. Events are
// hints: the State is the truth, so a consumer that misses one just re-reads.
type Event struct {
	InstanceID ids.Instance `json:"instance_id"`
	Revision   uint64       `json:"revision,string"`
	AtMs       int64        `json:"at_ms"`
	Kind       EventKind    `json:"kind"`
	Objects    []ObjectRef  `json:"objects,omitempty"`
}

// ItemID names one processed item inside this Engine instance. It differs
// from ContentID and from the future persistent HistoryID.
type ItemID string

// HistoryID is reserved for persistent history; it stays empty until then.
type HistoryID string

type SubmissionPhase string

const (
	SubmissionProcessing SubmissionPhase = "processing"
	SubmissionCommitted  SubmissionPhase = "committed"
	SubmissionFailed     SubmissionPhase = "failed" // failed before commit; nothing was stored or sent
)

// SyncDisposition is the sync decision taken at commit.
type SyncDisposition string

const (
	SyncNotRequested SyncDisposition = "not_requested" // processing set sync=false
	SyncDisabled     SyncDisposition = "disabled"      // sync is off globally
	SyncPolicyFilter SyncDisposition = "policy_filtered"
	SyncNoTargets    SyncDisposition = "no_targets"
	SyncNoBackend    SyncDisposition = "no_backend" // no sync backend is enabled
	SyncQueued       SyncDisposition = "queued"
	SyncFailed       SyncDisposition = "failed"
)

// CommitRequest is an explicit submission. BackendIDs and WritebackGuard are
// reserved: non-nil values are rejected until multiple backends and automatic
// writeback exist.
type CommitRequest struct {
	CancelOnContext bool // opt in to cancel work when the supplied context ends
	RequestID       RequestID
	LeaseID         content.LeaseID
	WritebackGuard  *WritebackGuard
	BackendIDs      []ids.Plugin
	// DeviceIDs limits the send to these paired devices. nil means every device;
	// an empty list, an unknown device or a repeated ID is invalid_argument.
	DeviceIDs []ids.Device
	// LocalOnly skips network dispatch for this commit. Target selections must
	// be nil. Local processing and history policies still apply.
	LocalOnly bool
	// SuppressCue skips Action Cue matching for this commit (e.g. host-owned
	// multi-select merge paste that saves merged output as local history).
	SuppressCue bool
}

// AutomaticTextRequest submits one host-observed text value outside the clipboard.
type AutomaticTextRequest struct {
	RequestID RequestID
	Text      string
}

// SendHistoryRequest sends an existing record to explicitly selected devices.
type SendHistoryRequest struct {
	RequestID       RequestID
	HistoryID       HistoryID
	DeviceIDs       []ids.Device // nonempty selection of paired devices
	BackendIDs      []ids.Plugin
	CancelOnContext bool
}

// WritebackGuard names the observation a future automatic writeback is bound to.
type WritebackGuard struct {
	Epoch    string
	Sequence uint64
}

// SubmissionResult is a snapshot without content. Phase is committed only
// when processing finished and the result was accepted; whether anything was
// sent is SyncDisposition's business, not Error's.
type SubmissionResult struct {
	Stage           string          `json:"stage,omitempty"`
	RequestID       RequestID       `json:"request_id"`
	Phase           SubmissionPhase `json:"phase"`
	ItemID          ItemID          `json:"item_id"`
	HistoryID       HistoryID       `json:"history_id,omitempty"`
	SyncDisposition SyncDisposition `json:"sync_disposition,omitempty"`
	OperationID     OperationID     `json:"operation_id,omitempty"`
	// BackendResults has one entry per backend the commit was offered to,
	// sorted by ID. A queued aggregate does not mean every backend queued.
	BackendResults []delivery.BackendSubmissionResult `json:"backend_results,omitempty"`
	SyncError      *fault.Error                       `json:"sync_error,omitempty"`
	Error          *fault.Error                       `json:"error,omitempty"`
}
