package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifetime "github.com/uniclipboard/unic/engine/internal/runtime"
)

type (
	OperationID = ids.Operation
	RequestID   = ids.Request
	ItemID      = ids.Item
	HistoryID   = ids.History
	ReceiptID   = ids.Receipt

	Lifecycle        = lifetime.Lifecycle
	RuntimeState     = lifetime.RuntimeState
	Ability          = lifetime.Ability
	HostCapabilities = lifetime.HostCapabilities
	Capabilities     = lifetime.Capabilities

	Limits                 = syncpolicy.TransferLimits
	DirectorySyncSettings  = syncpolicy.DirectorySyncSettings
	RelaySyncSettings      = syncpolicy.RelaySyncSettings
	LanDirectSettings      = syncpolicy.LanDirectSettings
	SyncSettings           = syncpolicy.SyncSettings
	BackendSyncPolicy      = syncpolicy.BackendSyncPolicy
	FileCacheSettings      = syncpolicy.FileCacheSettings
	StorageSettings        = syncpolicy.StorageSettings
	HistoryCleanupSettings = syncpolicy.HistoryCleanupSettings
	Settings               = syncpolicy.Settings
	SettingsState          = syncpolicy.SettingsState
	UpdateSettingsRequest  = syncpolicy.UpdateSettingsRequest
	HistoryOptions         = syncpolicy.HistoryOptions
	ResourcePolicy         = syncpolicy.ResourcePolicy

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

	OperationKind    = operations.OperationKind
	Phase            = operations.Phase
	PairingResult    = operations.PairingResult
	Operation        = operations.Operation
	Origin           = operations.Origin
	ReceiveState     = operations.ReceiveState
	ReceiveProgress  = operations.ReceiveProgress
	ReceiveOperation = operations.ReceiveOperation
	ApplyKind        = operations.ApplyKind
	DeliveryMode     = operations.DeliveryMode
	SubmissionPhase  = operations.SubmissionPhase
	SyncDisposition  = operations.SyncDisposition
	WritebackGuard   = operations.WritebackGuard
	SubmissionResult = operations.SubmissionResult

	ApplyState = clipboard.ApplyState

	EventKind = events.Kind
	ObjectRef = events.ObjectRef
)

const (
	LifecycleCreated  = lifetime.LifecycleCreated
	LifecycleStarting = lifetime.LifecycleStarting
	LifecycleRunning  = lifetime.LifecycleRunning
	LifecycleStopping = lifetime.LifecycleStopping
	LifecycleStopped  = lifetime.LifecycleStopped
	LifecycleClosed   = lifetime.LifecycleClosed

	RuntimeActive    = lifetime.RuntimeActive
	RuntimeSuspended = lifetime.RuntimeSuspended

	AbilityAvailable          = lifetime.AbilityAvailable
	AbilityPermissionRequired = lifetime.AbilityPermissionRequired
	AbilityUnavailable        = lifetime.AbilityUnavailable
	AbilityUnsupported        = lifetime.AbilityUnsupported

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

	OperationPairing = operations.OperationPairing
	OperationSend    = operations.OperationSend
	OperationReceive = operations.OperationReceive

	PhaseResolving   = operations.PhaseResolving
	PhaseConnecting  = operations.PhaseConnecting
	PhaseHandshaking = operations.PhaseHandshaking
	PhaseSucceeded   = operations.PhaseSucceeded
	PhaseFailed      = operations.PhaseFailed
	PhaseQueued      = operations.PhaseQueued
	PhaseSending     = operations.PhaseSending
	PhaseReceiving   = operations.PhaseReceiving
	PhaseCompleted   = operations.PhaseCompleted

	OriginExplicit  = operations.OriginExplicit
	OriginClipboard = operations.OriginClipboard
	originAutomatic = operations.OriginAutomatic

	ReceiveReceiving = operations.ReceiveReceiving
	ReceiveCommitted = operations.ReceiveCommitted
	ReceiveDiscarded = operations.ReceiveDiscarded
	ReceiveFailed    = operations.ReceiveFailed

	ApplyKindReceived = operations.ApplyKindReceived
	ApplyKindHistory  = operations.ApplyKindHistory

	ApplyAvailable = clipboard.Available
	ApplyApplying  = clipboard.Applying
	ApplyApplied   = clipboard.Applied
	ApplyFailed    = clipboard.Failed
	ApplyDeferred  = clipboard.Deferred

	DeliveryLive    = operations.DeliveryLive
	DeliveryCatchup = operations.DeliveryCatchup

	EventLifecycle       = events.Lifecycle
	EventRuntime         = events.Runtime
	EventSettings        = events.Settings
	EventCapabilities    = events.Capabilities
	EventPairingCode     = events.PairingCode
	EventOperations      = events.Operations
	EventSubmissions     = events.Submissions
	EventReceived        = events.Received
	EventApply           = events.Apply
	EventHistory         = events.History
	EventDevices         = events.Devices
	EventAudit           = events.Audit
	EventResourceWarning = events.ResourceWarning

	SubmissionProcessing = operations.SubmissionProcessing
	SubmissionCommitted  = operations.SubmissionCommitted
	SubmissionFailed     = operations.SubmissionFailed

	SyncNotRequested = operations.SyncNotRequested
	SyncDisabled     = operations.SyncDisabled
	SyncPolicyFilter = operations.SyncPolicyFilter
	SyncNoTargets    = operations.SyncNoTargets
	SyncNoBackend    = operations.SyncNoBackend
	SyncQueued       = operations.SyncQueued
	SyncFailed       = operations.SyncFailed
)

func DefaultBackendPolicy() BackendSyncPolicy        { return syncpolicy.DefaultBackendPolicy() }
func NormalizeDeviceInfo(info DeviceInfo) DeviceInfo { return devices.NormalizeDeviceInfo(info) }
func DefaultBindingSyncPolicy() BindingSyncPolicy    { return devices.DefaultBindingSyncPolicy() }

// PairingCode is a code this device shows.
type PairingCode struct {
	Code        string `json:"code"`
	ExpiresAtMs int64  `json:"expires_at_ms"`
}

// PairingCodeState says whether a code is showing, without revealing it.
type PairingCodeState struct {
	Active      bool  `json:"active"`
	ExpiresAtMs int64 `json:"expires_at_ms,omitempty"`
}

// SensitiveTicket is a full pairing ticket as text.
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

// SubmitRequest asks the engine to send leased content to the devices that are
// connected right now.
type SubmitRequest struct {
	restored            bool
	reconnectCatchup    bool
	localOnly           bool
	userInitiated       bool
	suppressCue         bool
	automaticHash       [32]byte
	history             HistoryID
	RequestID           RequestID
	LeaseID             content.LeaseID
	Origin              Origin
	BackendIDs          []ids.Plugin
	DeviceIDs           []ids.Device
	excludeOriginDevice ids.Device
	action              *actionRun
	traceCtx            context.Context
}

// Self identifies this device.
type Self struct {
	ID   ids.Device `json:"id"`
	Name string     `json:"name"`
}

// State is a consistent, secret-free snapshot.
type State struct {
	InstanceID      ids.Instance      `json:"instance_id"`
	Revision        uint64            `json:"revision,string"`
	Lifecycle       Lifecycle         `json:"lifecycle"`
	Runtime         RuntimeState      `json:"runtime"`
	Self            Self              `json:"self"`
	Settings        SettingsState     `json:"settings"`
	Capabilities    Capabilities      `json:"capabilities"`
	Devices         []Device          `json:"devices"`
	PairingCode     PairingCodeState  `json:"pairing_code"`
	Operations      []Operation       `json:"operations"`
	Received        []ReceivedContent `json:"received"`
	HistoryRevision uint64            `json:"history_revision,string"`
	ActiveApply     *ActiveApply      `json:"active_apply,omitempty"`
}

// ActiveApply names the received content a host is writing to the system.
type ActiveApply struct {
	Kind      ApplyKind  `json:"kind"`
	HistoryID HistoryID  `json:"history_id,omitempty"`
	ReceiptID ReceiptID  `json:"receipt_id"`
	ContentID content.ID `json:"content_id"`
}

// ReceivedContent is content that arrived from a paired device.
type ReceivedContent struct {
	ReceiptID           ReceiptID          `json:"receipt_id"`
	Content             content.Descriptor `json:"content"`
	PeerID              ids.Device         `json:"peer_id,omitempty"`
	ChannelID           string             `json:"channel_id,omitempty"`
	AutoApply           bool               `json:"auto_apply,omitempty"`
	ReceivedAtMs        int64              `json:"received_at_ms"`
	ExpiresAtMs         int64              `json:"expires_at_ms"`
	ApplyState          ApplyState         `json:"apply_state"`
	DeliveryMode        DeliveryMode       `json:"delivery_mode"`
	SendSeq             uint64             `json:"send_seq,omitempty"`
	SendIntent          string             `json:"send_intent,omitempty"`
	AutoApplySuperseded bool               `json:"auto_apply_superseded,omitempty"`
	HistoryID           HistoryID          `json:"history_id,omitempty"`
}

// Event announces one change.
type Event struct {
	InstanceID ids.Instance `json:"instance_id"`
	Revision   uint64       `json:"revision,string"`
	AtMs       int64        `json:"at_ms"`
	Kind       EventKind    `json:"kind"`
	Objects    []ObjectRef  `json:"objects,omitempty"`
}

// CommitRequest is an explicit submission.
type CommitRequest struct {
	CancelOnContext bool
	RequestID       RequestID
	LeaseID         content.LeaseID
	WritebackGuard  *WritebackGuard
	BackendIDs      []ids.Plugin
	DeviceIDs       []ids.Device
	LocalOnly       bool
	SuppressCue     bool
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
	DeviceIDs       []ids.Device
	BackendIDs      []ids.Plugin
	CancelOnContext bool
}
