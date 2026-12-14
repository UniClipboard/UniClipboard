package engine

import (
	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/receive"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/submission"
)

// Identifiers are opaque, case-sensitive strings.
type (
	// DeviceID is stable across processes and restarts.
	DeviceID string
	// InstanceID changes with every New.
	InstanceID string
	// OperationID names an asynchronous operation of one instance.
	OperationID string
	// RequestID is chosen by the caller to make a request idempotent.
	RequestID string
)

// Lifecycle is where an instance is in its life.
type Lifecycle string

const (
	LifecycleCreated  = Lifecycle(lifecycle.LifecycleCreated)
	LifecycleStarting = Lifecycle(lifecycle.LifecycleStarting)
	LifecycleRunning  = Lifecycle(lifecycle.LifecycleRunning)
	LifecycleStopping = Lifecycle(lifecycle.LifecycleStopping)
	LifecycleStopped  = Lifecycle(lifecycle.LifecycleStopped)
	LifecycleClosed   = Lifecycle(lifecycle.LifecycleClosed)
)

// RuntimeState tells the engine whether the host lets it use the network.
type RuntimeState string

const (
	RuntimeActive    = RuntimeState(lifecycle.RuntimeActive)
	RuntimeSuspended = RuntimeState(lifecycle.RuntimeSuspended)
)

// Limits retains additional SDK limits within the 4 GiB protocol total.
// A zero MaxFileBytes removes the separate SDK limit on each file.
// The cross-network file budget belongs to SyncSettings.
type Limits struct {
	MaxFileBytes  int64 `json:"max_file_bytes"`
	MaxTotalBytes int64 `json:"max_total_bytes"`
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

// HistoryCleanupSettings governs automatic record and managed-payload deletion.
// Zero retention/count mean unlimited. ExcludedTags use exact, case-sensitive matching.
type HistoryCleanupSettings struct {
	AutoCleanup   bool     `json:"auto_cleanup"`
	RetentionDays int      `json:"retention_days"`
	MaxItems      int      `json:"max_items"`
	ExcludedTags  []string `json:"excluded_tags"`
}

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
	BackendPolicies map[PluginID]BackendSyncPolicy `json:"backend_policies"`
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

// Ability is the availability of a host function.
type Ability string

const (
	AbilityAvailable          = Ability(lifecycle.AbilityAvailable)
	AbilityPermissionRequired = Ability(lifecycle.AbilityPermissionRequired)
	AbilityUnavailable        = Ability(lifecycle.AbilityUnavailable)
	AbilityUnsupported        = Ability(lifecycle.AbilityUnsupported)
	MimeText                  = content.MimeText
	MimeHTML                  = content.MimeHTML
	MimePNG                   = content.MimePNG
	MimeTIFF                  = content.MimeTIFF
	MimeJPEG                  = content.MimeJPEG
	MimeWebP                  = content.MimeWebP
	MimeGIF                   = content.MimeGIF
	MimeHEIC                  = content.MimeHEIC
	MimeHEIF                  = content.MimeHEIF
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

// Connection is the link to a paired device.
type Connection string

const (
	Disconnected = Connection(devices.Disconnected)
	Connecting   = Connection(devices.Connecting)
	Connected    = Connection(devices.Connected)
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

// OperationKind is what an operation does.
type OperationKind string

const (
	OperationPairing = OperationKind(operations.OperationPairing)
	OperationSend    = OperationKind(operations.OperationSend)
	OperationReceive = OperationKind(operations.OperationReceive)
)

// Phase is how far an operation is.
type Phase string

const (
	PhaseResolving   = Phase(operations.PhaseResolving)
	PhaseConnecting  = Phase(operations.PhaseConnecting)
	PhaseHandshaking = Phase(operations.PhaseHandshaking)
	PhaseSucceeded   = Phase(operations.PhaseSucceeded)
	PhaseFailed      = Phase(operations.PhaseFailed)
	PhaseQueued      = Phase(operations.PhaseQueued)
	PhaseSending     = Phase(operations.PhaseSending)
	PhaseReceiving   = Phase(operations.PhaseReceiving)
	PhaseCompleted   = Phase(operations.PhaseCompleted)
)

// PairingResult is the outcome of a successful pairing operation. The device
// is now in the device list as pending: the user compares Fingerprint with the
// other screen, then calls TrustDevice and AuthorizeBinding. Waiting for the
// other side's approval is a success; the path connects once both agree.
type PairingResult struct {
	PeerID                 DeviceID `json:"peer_id"`
	Fingerprint            string   `json:"fingerprint"`
	AwaitingLocalApproval  bool     `json:"awaiting_local_approval"`
	AwaitingRemoteApproval bool     `json:"awaiting_remote_approval"`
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
	Error       *Error         `json:"error,omitempty"`
	// Send operations only:
	Targets []TargetStatus `json:"targets,omitempty"`
	Outcome Outcome        `json:"outcome,omitempty"`
	// Receive operations only:
	Receive *ReceiveOperation `json:"receive,omitempty"`
}

// Origin says where submitted content came from.
type Origin string

const (
	OriginExplicit  = Origin(operations.OriginExplicit)
	OriginClipboard = Origin(operations.OriginClipboard)
)

// SubmitRequest asks the engine to send leased content to the devices that are
// connected right now.
type SubmitRequest struct {
	RequestID RequestID
	LeaseID   LeaseID
	Origin    Origin
	// BackendIDs, if non-empty, limits the send to those backends (sorted,
	// validated by CommitContent).
	BackendIDs []PluginID
	// DeviceIDs, if non-empty, limits a peer-session send to those paired
	// devices (sorted, validated by CommitContent). Other backend kinds send nothing.
	DeviceIDs []DeviceID
}

// TargetState is how far content got towards one device.
type TargetState string

const (
	TargetQueued      = TargetState(delivery.TargetQueued)
	TargetSending     = TargetState(delivery.TargetSending)
	TargetSent        = TargetState(delivery.TargetSent)
	TargetDiscarded   = TargetState(delivery.TargetDiscarded)
	TargetFailed      = TargetState(delivery.TargetFailed)
	TargetSuperseded  = TargetState(delivery.TargetSuperseded)
	TargetInterrupted = TargetState(delivery.TargetInterrupted)
)

// ReceiptStage records the highest verified delivery stage for one target.
// It never asserts remote OS clipboard writes or user paste.
type ReceiptStage string

const (
	ReceiptStageLocalWritten    = ReceiptStage(delivery.ReceiptStageLocalWritten)
	ReceiptStageRelayStored     = ReceiptStage(delivery.ReceiptStageRelayStored)
	ReceiptStageRemoteReceived  = ReceiptStage(delivery.ReceiptStageRemoteReceived)
	ReceiptStageRemoteDiscarded = ReceiptStage(delivery.ReceiptStageRemoteDiscarded)
)

// TransportRoute identifies which transport path carried a target transfer.
type TransportRoute string

const (
	RouteP2P       = TransportRoute(delivery.RouteP2P)
	RouteRelay     = TransportRoute(delivery.RouteRelay)
	RouteHybrid    = TransportRoute(delivery.RouteHybrid)
	RouteLANDirect = TransportRoute(delivery.RouteLANDirect)
)

// TransferProgress is the in-memory byte/part progress of one target transfer.
// It is never persisted to SQLite and contains no filenames, paths or content.
type TransferProgress struct {
	BytesSent  int64 `json:"bytes_sent"`
	TotalBytes int64 `json:"total_bytes"`
	PartIndex  int   `json:"part_index,omitempty"`
	PartCount  int   `json:"part_count,omitempty"`
}

// ReceiveState is the lifecycle state of an inbound transfer operation.
type ReceiveState string

const (
	ReceiveReceiving = ReceiveState(operations.ReceiveReceiving)
	ReceiveCommitted = ReceiveState(operations.ReceiveCommitted)
	ReceiveDiscarded = ReceiveState(operations.ReceiveDiscarded)
	ReceiveFailed    = ReceiveState(operations.ReceiveFailed)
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
	BackendID      PluginID        `json:"backend_id"`
	PeerID         DeviceID        `json:"peer_id"`
	State          ReceiveState    `json:"state"`
	ContentKind    string          `json:"content_kind,omitempty"`
	FileCount      int             `json:"file_count,omitempty"`
	TransportRoute TransportRoute  `json:"transport_route,omitempty"`
	Progress       ReceiveProgress `json:"progress"`
}

// TargetStatus is the progress towards one device.
type TargetStatus struct {
	BackendID      PluginID          `json:"backend_id,omitempty"`
	TargetKind     SyncTargetKind    `json:"target_kind,omitempty"`
	TargetID       string            `json:"target_id,omitempty"` // opaque; for a device the DeviceID
	PeerID         DeviceID          `json:"peer_id,omitempty"`   // devices only, kept for older clients
	State          TargetState       `json:"state"`
	TransportRoute TransportRoute    `json:"transport_route,omitempty"`
	ReceiptStage   ReceiptStage      `json:"receipt_stage,omitempty"`
	Progress       *TransferProgress `json:"progress,omitempty"`
	Error          *Error            `json:"error,omitempty"`
}

// Outcome summarizes a finished send.
type Outcome string

const (
	OutcomeSuccess    = Outcome(delivery.OutcomeSuccess)
	OutcomePartial    = Outcome(delivery.OutcomePartial)
	OutcomeFailed     = Outcome(delivery.OutcomeFailed)
	OutcomeSuperseded = Outcome(delivery.OutcomeSuperseded)
)

// Self identifies this device.
type Self struct {
	ID   DeviceID `json:"id"`
	Name string   `json:"name"`
}

// State is a consistent, secret-free snapshot.
type State struct {
	InstanceID   InstanceID        `json:"instance_id"`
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
	ApplyKindReceived = ApplyKind(operations.ApplyKindReceived)
	ApplyKindHistory  = ApplyKind(operations.ApplyKindHistory)
)

// ActiveApply names the received content a host is writing to the system.
type ActiveApply struct {
	Kind      ApplyKind `json:"kind"`
	HistoryID HistoryID `json:"history_id,omitempty"` // only for Kind history; may be deleted meanwhile
	ReceiptID ReceiptID `json:"receipt_id"`
	ContentID ContentID `json:"content_id"`
}

// ReceiptID names an entry of the received list.
type ReceiptID string

// ApplyState is whether this device has put received content to use.
type ApplyState string

const (
	ApplyAvailable = ApplyState(clipboard.Available)
	ApplyApplying  = ApplyState(clipboard.Applying)
	ApplyApplied   = ApplyState(clipboard.Applied)
	ApplyFailed    = ApplyState(clipboard.Failed)
	ApplyDeferred  = ApplyState(clipboard.Deferred)
)

// DeliveryMode describes how the receiver first admitted a delivery.
type DeliveryMode string

const (
	DeliveryLive    = DeliveryMode(operations.DeliveryLive)
	DeliveryCatchup = DeliveryMode(operations.DeliveryCatchup)
)

// ReceivedContent is content that arrived from a paired device. It is listed
// for a limited time and count; it is not a history and does not survive a
// restart. Read it through RetainContent and ReadContent.
type ReceivedContent struct {
	ReceiptID ReceiptID         `json:"receipt_id"`
	Content   ContentDescriptor `json:"content"`
	PeerID    DeviceID          `json:"peer_id,omitempty"` // empty for external channels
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
	EventLifecycle    = EventKind(events.Lifecycle)
	EventRuntime      = EventKind(events.Runtime)
	EventSettings     = EventKind(events.Settings)
	EventCapabilities = EventKind(events.Capabilities)
	EventPairingCode  = EventKind(events.PairingCode)
	EventOperations   = EventKind(events.Operations)
	EventSubmissions  = EventKind(events.Submissions)
	EventReceived     = EventKind(events.Received)
	EventApply        = EventKind(events.Apply)
	EventHistory      = EventKind(events.History)
	EventDevices      = EventKind(events.Devices)
	EventAudit        = EventKind(events.Audit)
	// EventResourceWarning is a hint that something was refused for lack of
	// room. It is not a task: losing it loses nothing.
	EventResourceWarning = EventKind(events.ResourceWarning)
)

// ObjectRef points at something that changed; fetch details with a query.
type ObjectRef struct {
	Type string `json:"type"` // "operation"
	ID   string `json:"id"`
}

// Event announces one change. It carries no content and no secrets. Events are
// hints: the State is the truth, so a consumer that misses one just re-reads.
type Event struct {
	InstanceID InstanceID  `json:"instance_id"`
	Revision   uint64      `json:"revision,string"`
	AtMs       int64       `json:"at_ms"`
	Kind       EventKind   `json:"kind"`
	Objects    []ObjectRef `json:"objects,omitempty"`
}

// ItemID names one processed item inside this Engine instance. It differs
// from ContentID and from the future persistent HistoryID.
type ItemID string

// HistoryID is reserved for persistent history; it stays empty until then.
type HistoryID string

type SubmissionPhase string

const (
	SubmissionProcessing = SubmissionPhase(operations.SubmissionProcessing)
	SubmissionCommitted  = SubmissionPhase(operations.SubmissionCommitted)
	SubmissionFailed     = SubmissionPhase(operations.SubmissionFailed)
)

// SyncDisposition is the sync decision taken at commit.
type SyncDisposition string

const (
	SyncNotRequested = SyncDisposition(operations.SyncNotRequested)
	SyncDisabled     = SyncDisposition(operations.SyncDisabled)
	SyncPolicyFilter = SyncDisposition(operations.SyncPolicyFilter)
	SyncNoTargets    = SyncDisposition(operations.SyncNoTargets)
	SyncNoBackend    = SyncDisposition(operations.SyncNoBackend)
	SyncQueued       = SyncDisposition(operations.SyncQueued)
	SyncFailed       = SyncDisposition(operations.SyncFailed)
)

// CommitRequest is an explicit submission. BackendIDs and WritebackGuard are
// reserved: non-nil values are rejected until multiple backends and automatic
// writeback exist.
type CommitRequest struct {
	CancelOnContext bool // opt in to cancel work when the supplied context ends
	RequestID       RequestID
	LeaseID         LeaseID
	WritebackGuard  *WritebackGuard
	BackendIDs      []PluginID
	// DeviceIDs limits the send to these paired devices. nil means every device;
	// an empty list, an unknown device or a repeated ID is invalid_argument.
	DeviceIDs []DeviceID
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
	DeviceIDs       []DeviceID // nonempty selection of paired devices
	BackendIDs      []PluginID
	CancelOnContext bool
}

type PluginID string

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
	BackendResults []BackendSubmissionResult `json:"backend_results,omitempty"`
	SyncError      *Error                    `json:"sync_error,omitempty"`
	Error          *Error                    `json:"error,omitempty"`
}

// DefaultBackendPolicy allows everything.
func DefaultBackendPolicy() BackendSyncPolicy {
	return BackendSyncPolicy(syncpolicy.DefaultBackendPolicy())
}

// Done reports whether the operation reached a final phase.
func (o Operation) Done() bool {
	return operations.Operation{Phase: operations.Phase(o.Phase)}.Done()
}

func cloneState(s State) State {
	s.Settings.Value.BackendPolicies = convertPolicies[PluginID, BackendSyncPolicy](s.Settings.Value.BackendPolicies)
	s.Settings.Value.History.ExcludedTags = append([]string(nil), s.Settings.Value.History.ExcludedTags...)
	s.Capabilities.CoreFormats = append([]string(nil), s.Capabilities.CoreFormats...)
	s.Capabilities.Restrictions = append([]string(nil), s.Capabilities.Restrictions...)
	s.Capabilities.Host.ReadFormats = append([]string(nil), s.Capabilities.Host.ReadFormats...)
	s.Capabilities.Host.WriteFormats = append([]string(nil), s.Capabilities.Host.WriteFormats...)
	s.Capabilities.Effective.ReadFormats = append([]string(nil), s.Capabilities.Effective.ReadFormats...)
	s.Capabilities.Effective.WriteFormats = append([]string(nil), s.Capabilities.Effective.WriteFormats...)
	s.Devices = convertList(s.Devices, func(d Device) Device {
		d.Bindings = append([]DeviceBinding(nil), d.Bindings...)
		d.Info = convertPtr(d.Info, func(v DeviceInfo) DeviceInfo { return v })
		d.SyncCompatibility = convertPtr(d.SyncCompatibility, func(v SyncCompatibility) SyncCompatibility { return v })
		return d
	})
	s.ActiveApply = convertPtr(s.ActiveApply, func(v ActiveApply) ActiveApply { return v })
	s.Received = convertList(s.Received, func(r ReceivedContent) ReceivedContent {
		r.Content.SourceApplication = r.Content.SourceApplication.Clone()
		r.Content.Parts = append([]PartDescriptor(nil), r.Content.Parts...)
		return r
	})
	s.Operations = convertList(s.Operations, func(o Operation) Operation {
		o.Pairing = convertPtr(o.Pairing, func(v PairingResult) PairingResult { return v })
		o.Error = convertPtr(o.Error, func(v Error) Error { return v })
		o.Receive = convertPtr(o.Receive, func(v ReceiveOperation) ReceiveOperation { return v })
		o.Targets = convertList(o.Targets, func(t TargetStatus) TargetStatus {
			t.Progress = convertPtr(t.Progress, func(v TransferProgress) TransferProgress { return v })
			t.Error = convertPtr(t.Error, func(v Error) Error { return v })
			return t
		})
		return o
	})
	return s
}

func inAutomaticTextRequest(v AutomaticTextRequest) submission.AutomaticTextRequest {
	return submission.AutomaticTextRequest{RequestID: ids.Request(v.RequestID), Text: v.Text}
}

func inCommitRequest(v CommitRequest) submission.CommitRequest {
	return submission.CommitRequest{
		CancelOnContext: v.CancelOnContext,
		RequestID:       ids.Request(v.RequestID),
		LeaseID:         content.LeaseID(v.LeaseID),
		WritebackGuard:  (*operations.WritebackGuard)(v.WritebackGuard),
		BackendIDs:      values[ids.Plugin](v.BackendIDs),
		DeviceIDs:       values[ids.Device](v.DeviceIDs),
		LocalOnly:       v.LocalOnly,
		SuppressCue:     v.SuppressCue,
	}
}

func inHostCapabilities(v HostCapabilities) lifecycle.HostCapabilities {
	return lifecycle.HostCapabilities{
		ReadFormats:  v.ReadFormats,
		WriteFormats: v.WriteFormats,
		ReadFiles:    v.ReadFiles,
		WriteFiles:   v.WriteFiles,
		Observe:      lifecycle.Ability(v.Observe),
		Apply:        lifecycle.Ability(v.Apply),
	}
}

func inJoinRequest(v JoinRequest) devices.JoinRequest {
	return devices.JoinRequest{BackendID: ids.Plugin(v.BackendID), RequestID: ids.Request(v.RequestID), Code: v.Code}
}

func inJoinTicketRequest(v JoinTicketRequest) devices.JoinTicketRequest {
	return devices.JoinTicketRequest{BackendID: ids.Plugin(v.BackendID), RequestID: ids.Request(v.RequestID), Ticket: v.Ticket}
}

func inSendHistoryRequest(v SendHistoryRequest) submission.SendHistoryRequest {
	return submission.SendHistoryRequest{
		RequestID:       ids.Request(v.RequestID),
		HistoryID:       ids.History(v.HistoryID),
		DeviceIDs:       values[ids.Device](v.DeviceIDs),
		BackendIDs:      values[ids.Plugin](v.BackendIDs),
		CancelOnContext: v.CancelOnContext,
	}
}

func inSettings(v Settings) syncpolicy.Settings {
	return syncpolicy.Settings{
		Storage:         syncpolicy.StorageSettings(v.Storage),
		History:         syncpolicy.HistoryCleanupSettings(v.History),
		FileCache:       syncpolicy.FileCacheSettings(v.FileCache),
		DeviceName:      v.DeviceName,
		RendezvousURL:   v.RendezvousURL,
		Limits:          syncpolicy.TransferLimits(v.Limits),
		Sync:            inSyncSettings(v.Sync),
		BackendPolicies: convertPolicies[ids.Plugin, syncpolicy.BackendSyncPolicy](v.BackendPolicies),
	}
}

func inSubmitRequest(v SubmitRequest) submission.SubmitRequest {
	return submission.SubmitRequest{
		RequestID:  ids.Request(v.RequestID),
		LeaseID:    content.LeaseID(v.LeaseID),
		Origin:     operations.Origin(v.Origin),
		BackendIDs: values[ids.Plugin](v.BackendIDs),
		DeviceIDs:  values[ids.Device](v.DeviceIDs),
	}
}

func inSyncSettings(v SyncSettings) syncpolicy.SyncSettings {
	return syncpolicy.SyncSettings{
		CrossNetworkFileMaxBytes: v.CrossNetworkFileMaxBytes,
		LanDirect:                syncpolicy.LanDirectSettings(v.LanDirect),
		Directories:              syncpolicy.DirectorySyncSettings(v.Directories),
		Relay:                    syncpolicy.RelaySyncSettings(v.Relay),
		Enabled:                  v.Enabled,
		Automatic:                v.Automatic,
		OnRestore:                v.OnRestore,
		Files:                    v.Files,
		Introductions:            v.Introductions,
	}
}

func inUpdateSettingsRequest(v UpdateSettingsRequest) syncpolicy.UpdateSettingsRequest {
	return syncpolicy.UpdateSettingsRequest{ExpectedRevision: v.ExpectedRevision, Value: inSettings(v.Value)}
}

func outActiveApply(v clipboard.ActiveApply) ActiveApply {
	return ActiveApply{Kind: ApplyKind(v.Kind), HistoryID: HistoryID(v.HistoryID), ReceiptID: ReceiptID(v.ReceiptID), ContentID: ContentID(v.ContentID)}
}

func outCapabilities(v lifecycle.Capabilities) Capabilities {
	return Capabilities{Host: outHostCapabilities(v.Host), CoreFormats: v.CoreFormats, Effective: outHostCapabilities(v.Effective), Restrictions: v.Restrictions}
}

func outHostCapabilities(v lifecycle.HostCapabilities) HostCapabilities {
	return HostCapabilities{
		ReadFormats:  v.ReadFormats,
		WriteFormats: v.WriteFormats,
		ReadFiles:    v.ReadFiles,
		WriteFiles:   v.WriteFiles,
		Observe:      Ability(v.Observe),
		Apply:        Ability(v.Apply),
	}
}

func outOperation(v operations.Operation) Operation {
	return Operation{
		ID:          OperationID(v.ID),
		RequestID:   RequestID(v.RequestID),
		Kind:        OperationKind(v.Kind),
		HistoryID:   HistoryID(v.HistoryID),
		CreatedAtMs: v.CreatedAtMs,
		UpdatedAtMs: v.UpdatedAtMs,
		Phase:       Phase(v.Phase),
		Pairing:     convertPtr(v.Pairing, outPairingResult),
		Error:       outError(v.Error),
		Targets:     convertList(v.Targets, outTargetStatus),
		Outcome:     Outcome(v.Outcome),
		Receive:     convertPtr(v.Receive, outReceiveOperation),
	}
}

func outPairingResult(v operations.PairingResult) PairingResult {
	return PairingResult{PeerID: DeviceID(v.PeerID), Fingerprint: v.Fingerprint, AwaitingLocalApproval: v.AwaitingLocalApproval, AwaitingRemoteApproval: v.AwaitingRemoteApproval}
}

func outReceiveOperation(v operations.ReceiveOperation) ReceiveOperation {
	return ReceiveOperation{
		BackendID:      PluginID(v.BackendID),
		PeerID:         DeviceID(v.PeerID),
		State:          ReceiveState(v.State),
		ContentKind:    v.ContentKind,
		FileCount:      v.FileCount,
		TransportRoute: TransportRoute(v.TransportRoute),
		Progress:       ReceiveProgress(v.Progress),
	}
}

func outReceivedContent(v receive.ReceivedContent) ReceivedContent {
	return ReceivedContent{
		ReceiptID:           ReceiptID(v.ReceiptID),
		Content:             outContentDescriptor(v.Content),
		PeerID:              DeviceID(v.PeerID),
		ChannelID:           v.ChannelID,
		AutoApply:           v.AutoApply,
		ReceivedAtMs:        v.ReceivedAtMs,
		ExpiresAtMs:         v.ExpiresAtMs,
		ApplyState:          ApplyState(v.ApplyState),
		DeliveryMode:        DeliveryMode(v.DeliveryMode),
		SendSeq:             v.SendSeq,
		SendIntent:          v.SendIntent,
		AutoApplySuperseded: v.AutoApplySuperseded,
		HistoryID:           HistoryID(v.HistoryID),
	}
}

func outSettings(v syncpolicy.Settings) Settings {
	return Settings{
		Storage:         StorageSettings(v.Storage),
		History:         HistoryCleanupSettings(v.History),
		FileCache:       FileCacheSettings(v.FileCache),
		DeviceName:      v.DeviceName,
		RendezvousURL:   v.RendezvousURL,
		Limits:          Limits(v.Limits),
		Sync:            outSyncSettings(v.Sync),
		BackendPolicies: convertPolicies[PluginID, BackendSyncPolicy](v.BackendPolicies),
	}
}

func outSettingsState(v syncpolicy.SettingsState) SettingsState {
	return SettingsState{Revision: v.Revision, Value: outSettings(v.Value)}
}

func outSubmissionResult(v operations.SubmissionResult) SubmissionResult {
	return SubmissionResult{
		Stage:           v.Stage,
		RequestID:       RequestID(v.RequestID),
		Phase:           SubmissionPhase(v.Phase),
		ItemID:          ItemID(v.ItemID),
		HistoryID:       HistoryID(v.HistoryID),
		SyncDisposition: SyncDisposition(v.SyncDisposition),
		OperationID:     OperationID(v.OperationID),
		BackendResults:  convertList(v.BackendResults, outBackendSubmissionResult),
		SyncError:       outError(v.SyncError),
		Error:           outError(v.Error),
	}
}

func outSyncSettings(v syncpolicy.SyncSettings) SyncSettings {
	return SyncSettings{
		CrossNetworkFileMaxBytes: v.CrossNetworkFileMaxBytes,
		LanDirect:                LanDirectSettings(v.LanDirect),
		Directories:              DirectorySyncSettings(v.Directories),
		Relay:                    RelaySyncSettings(v.Relay),
		Enabled:                  v.Enabled,
		Automatic:                v.Automatic,
		OnRestore:                v.OnRestore,
		Files:                    v.Files,
		Introductions:            v.Introductions,
	}
}

func outTargetStatus(v delivery.TargetStatus) TargetStatus {
	return TargetStatus{
		BackendID:      PluginID(v.BackendID),
		TargetKind:     SyncTargetKind(v.TargetKind),
		TargetID:       v.TargetID,
		PeerID:         DeviceID(v.PeerID),
		State:          TargetState(v.State),
		TransportRoute: TransportRoute(v.TransportRoute),
		ReceiptStage:   ReceiptStage(v.ReceiptStage),
		Progress:       (*TransferProgress)(v.Progress),
		Error:          outError(v.Error),
	}
}
