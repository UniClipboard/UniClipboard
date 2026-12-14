package engine

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/ids"
)

// ObserveMode is what an observation reports.
type ObserveMode string

const (
	ObserveBaseline = ObserveMode(clipboard.Baseline)
	ObserveChange   = ObserveMode(clipboard.Change)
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
	DispBaseline  = Disposition(clipboard.SetBaseline)
	DispUnchanged = Disposition(clipboard.Unchanged)
	DispEmpty     = Disposition(clipboard.Empty)
	DispEcho      = Disposition(clipboard.Echo)
	DispSubmitted = Disposition(clipboard.Submitted)
	DispLocalOnly = Disposition(clipboard.LocalOnly)
	DispPreparing = Disposition(clipboard.Preparing)
	DispDisabled  = Disposition(clipboard.Disabled)
	DispNoTargets = Disposition(clipboard.NoTargets)
	DispTooLarge  = Disposition(clipboard.TooLarge)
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
}

// ApplyOutcome is how an application ended.
type ApplyOutcome string

const (
	ApplyOutcomeApplied  = ApplyOutcome(clipboard.Applied)
	ApplyOutcomeFailed   = ApplyOutcome(clipboard.Failed)
	ApplyOutcomeDeferred = ApplyOutcome(clipboard.Deferred)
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

// RestoreSyncResult separates a successful local restore from network work.
type RestoreSyncResult struct {
	LocalApplied    bool            `json:"local_applied"`
	SyncDisposition SyncDisposition `json:"sync_disposition"`
	OperationID     OperationID     `json:"operation_id,omitempty"`
	SyncError       *Error          `json:"sync_error,omitempty"`
}

// ObserveClipboard tells the engine what the host's clipboard holds. See
// Observation for the protocol. Changes are sent (or not) according to the
// sync settings; the baseline moves in every case that is not an error.
func (e *Engine) ObserveClipboard(ctx context.Context, o Observation) (ObservationResult, error) {
	result, err := e.clip.ObserveClipboard(ctx, inObservation(o))
	return outObservationResult(result), publicError(err)
}

// BeginApply starts putting received content on the host's clipboard. It
// checks the receipt, the sync settings, the host's abilities and that the
// clipboard did not move on since the host's last observation. Only one
// application can be under way; the receipt cannot be evicted meanwhile.
func (e *Engine) BeginApply(ctx context.Context, req ApplyRequest) (ApplyTicket, error) {
	result, err := e.clip.BeginApply(ctx, inApplyRequest(req))
	return outApplyTicket(result), publicError(err)
}

// ReportApplyResult closes an application. Applied moves the observation
// baseline to what the host read back, so the write is not mistaken for a
// local copy. It conflicts if the clipboard changed meanwhile (the host then
// re-reads the clipboard and observes it as it is) or if the engine voided the
// ticket (suspend, stop, abilities gone). Failed and deferred never move the
// baseline. Reporting the same result again succeeds.
func (e *Engine) ReportApplyResult(ctx context.Context, r ApplyResult) error {
	return publicError(e.clip.ReportApplyResult(ctx, inApplyResult(r)))
}

// WantsClipboardFileImage reports whether an automatic clipboard copy can use
// an optional PNG alternative for a file. The host calls it before reading
// the additional image data.
func (e *Engine) WantsClipboardFileImage(ctx context.Context) (bool, error) {
	result, err := e.deliv.WantsClipboardFileImage(ctx)
	return result, publicError(err)
}

// SyncRestoredHistory sends the content of the last successful history apply.
// The apply token authorizes one dispatch, without a new commit or processors.
func (e *Engine) SyncRestoredHistory(ctx context.Context, token ApplyToken, lease LeaseID) (RestoreSyncResult, error) {
	result, err := e.clip.SyncRestoredHistory(ctx, clipboard.ApplyToken(token), content.LeaseID(lease))
	return outRestoreSyncResult(result), publicError(err)
}

func inApplyRequest(v ApplyRequest) clipboard.ApplyRequest {
	return clipboard.ApplyRequest{ReceiptID: ids.Receipt(v.ReceiptID), ExpectedEpoch: v.ExpectedEpoch, ExpectedSequence: v.ExpectedSequence, Automatic: v.Automatic}
}

func inApplyResult(v ApplyResult) clipboard.ApplyResult[content.LeaseID] {
	return clipboard.ApplyResult[content.LeaseID]{
		Token:           clipboard.ApplyToken(v.Token),
		Outcome:         clipboard.ApplyState(v.Outcome),
		BaselineLeaseID: content.LeaseID(v.BaselineLeaseID),
		Epoch:           v.Epoch,
		Sequence:        v.Sequence,
		CopyID:          v.CopyID,
		ErrorCode:       v.ErrorCode,
	}
}

func inObservation(v Observation) clipboard.Observation[content.LeaseID] {
	return clipboard.Observation[content.LeaseID]{
		Epoch:           v.Epoch,
		Sequence:        v.Sequence,
		Mode:            clipboard.ObserveMode(v.Mode),
		LeaseID:         content.LeaseID(v.LeaseID),
		CopyID:          v.CopyID,
		LocalOnly:       v.LocalOnly,
		UserInitiated:   v.UserInitiated,
		CancelOnContext: v.CancelOnContext,
		AppliedToken:    clipboard.ApplyToken(v.AppliedToken),
	}
}

func outApplyTicket(v clipboard.ApplyTicket) ApplyTicket {
	return ApplyTicket{Token: ApplyToken(v.Token), ContentID: ContentID(v.ContentID), LeaseID: LeaseID(v.LeaseID)}
}

func outObservationResult(v clipboard.ObservationResult) ObservationResult {
	return ObservationResult{Disposition: Disposition(v.Disposition), OperationID: OperationID(v.OperationID), HistoryID: HistoryID(v.HistoryID)}
}

func outRestoreSyncResult(v clipboard.RestoreSyncResult) RestoreSyncResult {
	return RestoreSyncResult{LocalApplied: v.LocalApplied, SyncDisposition: SyncDisposition(v.SyncDisposition), OperationID: OperationID(v.OperationID), SyncError: outError(v.SyncError)}
}
