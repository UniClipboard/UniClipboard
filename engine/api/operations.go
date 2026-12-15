package api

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
	PeerID                 DeviceID `json:"peer_id"`
	Fingerprint            string   `json:"fingerprint"`
	AwaitingLocalApproval  bool     `json:"awaiting_local_approval"`
	AwaitingRemoteApproval bool     `json:"awaiting_remote_approval"`
}

// TargetState is how far content got towards one device.
type TargetState string

const (
	TargetQueued      TargetState = "queued"
	TargetSending     TargetState = "sending"
	TargetSent        TargetState = "sent"
	TargetDiscarded   TargetState = "discarded"
	TargetFailed      TargetState = "failed"
	TargetSuperseded  TargetState = "superseded"
	TargetInterrupted TargetState = "interrupted"
)

// ReceiptStage records the highest verified delivery stage for one target.
// It never asserts remote OS clipboard writes or user paste.
type ReceiptStage string

const (
	ReceiptStageLocalWritten    ReceiptStage = "local_written"
	ReceiptStageRelayStored     ReceiptStage = "relay_stored"
	ReceiptStageRemoteReceived  ReceiptStage = "remote_received"
	ReceiptStageRemoteDiscarded ReceiptStage = "remote_discarded"
)

// TransportRoute identifies which transport path carried a target transfer.
type TransportRoute string

const (
	RouteP2P       TransportRoute = "p2p"
	RouteRelay     TransportRoute = "relay"
	RouteHybrid    TransportRoute = "hybrid"
	RouteLANDirect TransportRoute = "lan_direct"
)

// TransferProgress is the in-memory byte/part progress of one target transfer.
// It is never persisted to SQLite and contains no filenames, paths or content.
type TransferProgress struct {
	BytesSent  int64 `json:"bytes_sent"`
	TotalBytes int64 `json:"total_bytes"`
	PartIndex  int   `json:"part_index,omitempty"`
	PartCount  int   `json:"part_count,omitempty"`
}

// Outcome summarizes a finished send.
type Outcome string

const (
	OutcomeSuccess    Outcome = "success"
	OutcomePartial    Outcome = "partial"
	OutcomeFailed     Outcome = "failed"
	OutcomeSuperseded Outcome = "superseded"
)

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
	BackendID      PluginID        `json:"backend_id"`
	PeerID         DeviceID        `json:"peer_id"`
	State          ReceiveState    `json:"state"`
	ContentKind    string          `json:"content_kind,omitempty"`
	FileCount      int             `json:"file_count,omitempty"`
	TransportRoute TransportRoute  `json:"transport_route,omitempty"`
	Progress       ReceiveProgress `json:"progress"`
}

// Origin says where submitted content came from.
type Origin string

const (
	OriginExplicit  Origin = "explicit"
	OriginClipboard Origin = "clipboard"
)

type SubmissionPhase string

const (
	SubmissionProcessing SubmissionPhase = "processing"
	SubmissionCommitted  SubmissionPhase = "committed"
	SubmissionFailed     SubmissionPhase = "failed"
)

// SyncDisposition is the sync decision taken at commit.
type SyncDisposition string

const (
	SyncNotRequested SyncDisposition = "not_requested"
	SyncDisabled     SyncDisposition = "disabled"
	SyncPolicyFilter SyncDisposition = "policy_filtered"
	SyncNoTargets    SyncDisposition = "no_targets"
	SyncNoBackend    SyncDisposition = "no_backend"
	SyncQueued       SyncDisposition = "queued"
	SyncFailed       SyncDisposition = "failed"
)

// WritebackGuard names the observation a future automatic writeback is bound to.
type WritebackGuard struct {
	Epoch    string
	Sequence uint64
}

// ApplyKind says what an ActiveApply writes.
type ApplyKind string

const (
	ApplyKindReceived ApplyKind = "received"
	ApplyKindHistory  ApplyKind = "history"
)

// DeliveryMode describes how the receiver first admitted a delivery.
type DeliveryMode string

const (
	DeliveryLive    DeliveryMode = "live"
	DeliveryCatchup DeliveryMode = "catchup"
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

// SendHistoryRequest sends an existing record to explicitly selected devices.
type SendHistoryRequest struct {
	RequestID       RequestID
	HistoryID       HistoryID
	DeviceIDs       []DeviceID // nonempty selection of paired devices
	BackendIDs      []PluginID
	CancelOnContext bool
}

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

// AutomaticTextRequest submits one host-observed text value outside the clipboard.
type AutomaticTextRequest struct {
	RequestID RequestID
	Text      string
}
