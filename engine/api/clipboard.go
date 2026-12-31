package api

// ObserveMode is what an observation reports.
type ObserveMode string

const (
	ObserveBaseline ObserveMode = "baseline"
	ObserveChange   ObserveMode = "change"
)

// Observation reports the host's clipboard to the engine. A host starts
// observing with a fresh random Epoch and a baseline at Sequence 1, then
// counts up. LeaseID leases the current clipboard content (ImportContent);
// empty means an empty clipboard. The host releases the lease afterwards.
type Observation struct {
	Epoch    string
	Sequence uint64
	Mode     ObserveMode
	LeaseID  LeaseID
	// CopyID identifies a stable native clipboard snapshot within Epoch. Leave
	// it empty if the host cannot distinguish copies from repeated reads.
	CopyID string `json:",omitempty"`
	// AppleHandoff indicates a macOS Universal Clipboard change. It is a
	// source hint only and grants no trust or synchronization permission.
	AppleHandoff bool `json:",omitempty"`
	// LocalOnly retains an ambiguous post-write change under the ordinary
	// history policy without dispatching it to a sync backend.
	LocalOnly bool `json:",omitempty"`
	// UserInitiated skips recent peer content matching for an explicit
	// clipboard read and retries a baseline kept local by that comparison.
	UserInitiated bool `json:",omitempty"`
	// CancelOnContext binds new submission work to the host's cancellation
	// context. A duplicate observation does not acquire work it did not start.
	CancelOnContext bool `json:",omitempty"`
	// AppliedToken marks an observation the host knows is the echo of its own
	// write for that apply ticket. Never set it just because the time fits.
	AppliedToken ApplyToken
}

// Disposition tells what the engine did with an observation.
type Disposition string

const (
	DispBaseline  Disposition = "baseline"
	DispUnchanged Disposition = "unchanged"
	DispEmpty     Disposition = "empty"
	DispEcho      Disposition = "echo"
	DispSubmitted Disposition = "submitted"
	DispLocalOnly Disposition = "local_only"
	DispPreparing Disposition = "preparing"
	DispDisabled  Disposition = "disabled"
	DispNoTargets Disposition = "no_targets"
	DispTooLarge  Disposition = "too_large"
)

// ObservationResult is the answer to an observation. Every disposition other
// than an error advances the observation. Preparing admits asynchronous
// directory work; its baseline completes with that work. No reconnect replay occurs.
type ObservationResult struct {
	Disposition Disposition
	OperationID OperationID // set for DispSubmitted
	HistoryID   HistoryID   `json:",omitempty"` // set for a persisted observation
}

// ApplyToken identifies one application of received content.
type ApplyToken string

// ApplyRequest asks to put received content to use. ExpectedEpoch and
// ExpectedSequence are the host's latest observation: if the clipboard moved
// on since, the request conflicts instead of overwriting a newer copy.
type ApplyRequest struct {
	ReceiptID        ReceiptID
	ExpectedEpoch    string
	ExpectedSequence uint64
	Automatic        bool // enforce peer send ordering for this automatic write
}

// ApplyTicket entitles the host to write the content. LeaseID keeps it
// readable (and its files in place) until the host releases it; a host that
// put files on the clipboard keeps the lease until they are replaced.
type ApplyTicket struct {
	Token     ApplyToken
	ContentID ContentID
	LeaseID   LeaseID
	DerivePNG bool `json:"derive_png,omitempty"` // Render a local PNG. The lease still identifies the original.
}

// ActiveApply names the received content a host is writing to the system.
type ActiveApply struct {
	Kind      ApplyKind `json:"kind"`
	HistoryID HistoryID `json:"history_id,omitempty"` // only for Kind history; may be deleted meanwhile
	ReceiptID ReceiptID `json:"receipt_id"`
	ContentID ContentID `json:"content_id"`
}

// ApplyState is whether this device has put received content to use.
type ApplyState string

const (
	ApplyAvailable ApplyState = "available"
	ApplyApplying  ApplyState = "applying"
	ApplyApplied   ApplyState = "applied"
	ApplyFailed    ApplyState = "failed"
	ApplyDeferred  ApplyState = "deferred"
)

// ApplyResult closes a ticket. For applied, BaselineLeaseID leases what the
// host read back from the clipboard after writing (empty if it reads empty),
// and Epoch/Sequence is the observation number this baseline takes.
type ApplyResult struct {
	Token           ApplyToken
	Outcome         ApplyOutcome
	BaselineLeaseID LeaseID
	Epoch           string
	Sequence        uint64
	CopyID          string `json:",omitempty"` // verified native copy ID of the read-back baseline
	ErrorCode       string // a stable code from the host, for failed; no platform text
}

// ApplyOutcome is how an application ended.
type ApplyOutcome string

const (
	ApplyOutcomeApplied  ApplyOutcome = "applied"
	ApplyOutcomeFailed   ApplyOutcome = "failed"
	ApplyOutcomeDeferred ApplyOutcome = "deferred"
)

// RestoreSyncResult separates a successful local restore from network work.
type RestoreSyncResult struct {
	LocalApplied    bool            `json:"local_applied"`
	SyncDisposition SyncDisposition `json:"sync_disposition"`
	OperationID     OperationID     `json:"operation_id,omitempty"`
	SyncError       *SyncError      `json:"sync_error,omitempty"`
}

// SyncError is a redacted snapshot of a sync failure after a local restore.
// It carries no underlying error.
type SyncError struct {
	Code         Code   `json:"code"`
	Message      string `json:"message"`
	Retryable    bool   `json:"retryable,omitempty"`
	RetryAfterMs int64  `json:"retry_after_ms,omitempty"`
}
