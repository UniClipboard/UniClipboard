package engine

import (
	"context"
	"slices"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/receive"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

// BackendSubmissionResult is one backend's decision for a commit.
type BackendSubmissionResult struct {
	BackendID   api.PluginID           `json:"backend_id"`
	Disposition api.BackendDisposition `json:"disposition"`
	Error       *Error                 `json:"error,omitempty"`
}

// TransferInbox is an admitted transfer. The caller writes received files
// below Dir and then calls exactly one of Complete or Abort.
type TransferInbox receive.TransferInbox

func (e *Engine) ListSyncBackends(ctx context.Context) ([]api.SyncBackendInfo, error) {
	result, err := e.deliv.ListSyncBackends(ctx)
	return result, publicError(err)
}

// DiscardReceive cancels an in-flight inbound peer receive operation. The
// receiver immediately stops writing to disk, deletes unpublished staging files,
// releases reservations, and returns outcome=discarded to the backend so the
// session stays synchronized and notifies the sender with clip_ack(discarded).
func (e *Engine) DiscardReceive(ctx context.Context, id api.OperationID) error {
	return publicError(e.recv.DiscardReceive(ctx, id))
}

// ListReceived returns what arrived and is still listed, newest first.
func (e *Engine) ListReceived(ctx context.Context) ([]api.ReceivedContent, error) {
	result, err := e.recv.ListReceived(ctx)
	return result, publicError(err)
}

// DismissReceived removes an entry from the list. Dismissing one that is gone
// succeeds. Content a host has retained stays available to it.
func (e *Engine) DismissReceived(ctx context.Context, id api.ReceiptID) error {
	return publicError(e.recv.DismissReceived(ctx, id))
}

// NotifyRelayAuthChanged wakes the relay SSE/catch-up backoff loop immediately
// after host-managed relay credentials appear or change outside config.toml.
func (e *Engine) NotifyRelayAuthChanged() {
	if e != nil && e.deliv != nil {
		e.deliv.Relay.NotifyAuthChanged()
	}
}

// RefreshRelay requests a mailbox scan and skips any active SSE reconnect
// delay. The request returns before network I/O and leaves open streams in use.
func (e *Engine) RefreshRelay(ctx context.Context) error {
	release, err := e.rt.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return publicError(err)
	}
	defer release()
	e.rt.Lock()
	ready := e.rt.Active() && e.rt.NetworkUp() && e.pol.Settings.Sync.Enabled && e.pol.Settings.Sync.Relay.Enabled
	e.rt.Unlock()
	if ready {
		e.deliv.Relay.Load().Wake(false)
	}
	return nil
}

// CommitContent processes leased content and reports the commit and the sync
// decision separately. Without devices, backends or sync, the content is
// still processed and committed; only SyncDisposition says nothing was sent.
// A caller timeout says nothing about the work: retry with the same RequestID.
func (e *Engine) CommitContent(ctx context.Context, req api.CommitRequest) (SubmissionResult, error) {
	req.BackendIDs = slices.Clone(req.BackendIDs)
	req.DeviceIDs = slices.Clone(req.DeviceIDs)
	result, err := e.sub.CommitContent(ctx, req)
	return outSubmissionResult(result), publicError(err)
}

// CommitAutomaticText processes a host capture without changing clipboard state.
// Automatic sync, processing and history policy apply to the leased text.
func (e *Engine) CommitAutomaticText(ctx context.Context, req api.AutomaticTextRequest) (SubmissionResult, error) {
	result, err := e.sub.CommitAutomaticText(ctx, req.RequestID, req.Text)
	return outSubmissionResult(result), publicError(err)
}

// SendHistory sends an existing history record without creating another record
// or running its processors again. Normal sync policy and target checks apply.
func (e *Engine) SendHistory(ctx context.Context, req api.SendHistoryRequest) (SubmissionResult, error) {
	req.BackendIDs = slices.Clone(req.BackendIDs)
	req.DeviceIDs = slices.Clone(req.DeviceIDs)
	result, err := e.sub.SendHistory(ctx, req)
	return outSubmissionResult(result), publicError(err)
}

// GetSubmission returns the retained result of an accepted request. Unknown
// or evicted requests are not_found; it never starts or retries work.
func (e *Engine) GetSubmission(ctx context.Context, id api.RequestID) (SubmissionResult, error) {
	result, err := e.sub.GetSubmission(ctx, id)
	return outSubmissionResult(result), publicError(err)
}

func (e *Engine) CancelSubmission(ctx context.Context, id api.RequestID) error {
	return publicError(e.sub.CancelSubmission(ctx, id))
}

// AdmitTransfer decides, before any byte is read, whether the engine takes the
// offered content: it must be running, sync on, the content type allowed by the
// transfer backend's policy, the offer new, and storage available. A refusal is
// returned as an error; nothing stays reserved. An accepted offer reserves
// storage until Complete or Abort.
func (e *Engine) AdmitTransfer(ctx context.Context, offer api.TransferOffer) (*TransferInbox, error) {
	result, err := e.recv.AdmitTransfer(ctx, offer)
	return (*TransferInbox)(result), publicError(err)
}

// Complete hands the received content to the pipeline: processors, history and
// the received list, exactly as for content from a device. The caller may
// reuse representation buffers once Complete returns.
func (in *TransferInbox) Complete(c api.TransferContent) {
	(*receive.TransferInbox)(in).Complete(c)
}

// Abort drops the transfer and releases what admission reserved.
func (in *TransferInbox) Abort() {
	(*receive.TransferInbox)(in).Abort()
}

func outBackendSubmissionResult(v operations.BackendSubmissionResult) BackendSubmissionResult {
	return BackendSubmissionResult{BackendID: v.BackendID, Disposition: v.Disposition, Error: outError(v.Error)}
}
