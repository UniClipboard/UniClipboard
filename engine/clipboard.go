package engine

import (
	"context"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/clipboard"
)

// RestoreSyncResult separates a successful local restore from network work.
type RestoreSyncResult struct {
	LocalApplied    bool                `json:"local_applied"`
	SyncDisposition api.SyncDisposition `json:"sync_disposition"`
	OperationID     api.OperationID     `json:"operation_id,omitempty"`
	SyncError       *Error              `json:"sync_error,omitempty"`
}

// ObserveClipboard tells the engine what the host's clipboard holds. See
// api.Observation for the protocol. Changes are sent (or not) according to the
// sync settings; the baseline moves in every case that is not an error.
func (e *Engine) ObserveClipboard(ctx context.Context, o api.Observation) (api.ObservationResult, error) {
	result, err := e.clip.ObserveClipboard(ctx, o)
	return result, publicError(err)
}

// BeginApply starts putting received content on the host's clipboard. It
// checks the receipt, the sync settings, the host's abilities and that the
// clipboard did not move on since the host's last observation. Only one
// application can be under way; the receipt cannot be evicted meanwhile.
func (e *Engine) BeginApply(ctx context.Context, req api.ApplyRequest) (api.ApplyTicket, error) {
	result, err := e.clip.BeginApply(ctx, req)
	return result, publicError(err)
}

// ReportApplyResult closes an application. Applied moves the observation
// baseline to what the host read back, so the write is not mistaken for a
// local copy. It conflicts if the clipboard changed meanwhile (the host then
// re-reads the clipboard and observes it as it is) or if the engine voided the
// ticket (suspend, stop, abilities gone). Failed and deferred never move the
// baseline. Reporting the same result again succeeds.
func (e *Engine) ReportApplyResult(ctx context.Context, r api.ApplyResult) error {
	return publicError(e.clip.ReportApplyResult(ctx, r))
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
func (e *Engine) SyncRestoredHistory(ctx context.Context, token api.ApplyToken, lease api.LeaseID) (RestoreSyncResult, error) {
	result, err := e.clip.SyncRestoredHistory(ctx, token, lease)
	return outRestoreSyncResult(result), publicError(err)
}

func outRestoreSyncResult(v clipboard.RestoreSyncResult) RestoreSyncResult {
	return RestoreSyncResult{LocalApplied: v.LocalApplied, SyncDisposition: v.SyncDisposition, OperationID: v.OperationID, SyncError: outError(v.SyncError)}
}
