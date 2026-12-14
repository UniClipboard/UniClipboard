package engine

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/receive"
	"github.com/uniclipboard/unic/engine/internal/usecase"
)

const (
	BackendTailcat = PluginID(usecase.BackendTailcat)
)

type TransportKind string

const (
	TransportPeerSessions = TransportKind(usecase.TransportPeerSessions)
	TransportObjectStore  = TransportKind(usecase.TransportObjectStore)
)

type SyncTargetKind string

const (
	TargetDevice     = SyncTargetKind(delivery.TargetDevice)
	TargetRepository = SyncTargetKind(delivery.TargetRepository)
	TargetGroup      = SyncTargetKind(delivery.TargetGroup)
)

type BackendDisposition string

const (
	BackendNotRequested     = BackendDisposition(delivery.BackendNotRequested)
	BackendDisabled         = BackendDisposition(delivery.BackendDisabled)
	BackendPolicyFiltered   = BackendDisposition(delivery.BackendPolicyFiltered)
	BackendAutoFileTooLarge = BackendDisposition(delivery.BackendAutoFileTooLarge)
	BackendNoTargets        = BackendDisposition(delivery.BackendNoTargets)
	BackendQueued           = BackendDisposition(delivery.BackendQueued)
	BackendFailed           = BackendDisposition(delivery.BackendFailed)
)

// BackendSubmissionResult is one backend's decision for a commit.
type BackendSubmissionResult struct {
	BackendID   PluginID           `json:"backend_id"`
	Disposition BackendDisposition `json:"disposition"`
	Error       *Error             `json:"error,omitempty"`
}

// SyncBackendInfo describes a local runtime without secret transport addresses.
// State reports process/lifecycle availability, not remote connectivity.
type SyncBackendInfo struct {
	ID               PluginID      `json:"id"`
	ImplementationID string        `json:"implementation_id"`
	TransportKind    TransportKind `json:"transport_kind"`
	Pairing          bool          `json:"pairing"`
	ExternalChannels bool          `json:"external_channels"`
	State            string        `json:"state"`
}

const (
	TransferBackendID = PluginID(receive.TransferBackendID)
)

// TransferPart announces one part of an incoming transfer before any byte of it
// is read. Representations have a MIME type; files have a name.
type TransferPart struct {
	File bool
	MIME string
	Name string
	Size int64
}

// TransferOffer is what a temporary-transfer peer offers.
type TransferOffer struct {
	// TransferID and View identify the offer for duplicate detection.
	TransferID, View string
	Parts            []TransferPart
}

// TransferRepresentation is one fully received format.
type TransferRepresentation struct {
	MIME string
	Data []byte
}

// TransferFile is a received file written under TransferInbox.Dir.
type TransferFile struct {
	Name string
	Path string
	Size int64
}

// TransferContent is everything received, in offer order.
type TransferContent struct {
	Representations []TransferRepresentation
	Files           []TransferFile
}

// TransferInbox is an admitted transfer. The caller writes received files
// below Dir and then calls exactly one of Complete or Abort.
type TransferInbox receive.TransferInbox

func (e *Engine) ListSyncBackends(ctx context.Context) ([]SyncBackendInfo, error) {
	result, err := e.instance().ListSyncBackends(ctx)
	return convertList(result, outSyncBackendInfo), publicError(err)
}

// DiscardReceive cancels an in-flight inbound peer receive operation. The
// receiver immediately stops writing to disk, deletes unpublished staging files,
// releases reservations, and returns outcome=discarded to the backend so the
// session stays synchronized and notifies the sender with clip_ack(discarded).
func (e *Engine) DiscardReceive(ctx context.Context, id OperationID) error {
	return publicError(e.recv.DiscardReceive(ctx, ids.Operation(id)))
}

// ListReceived returns what arrived and is still listed, newest first.
func (e *Engine) ListReceived(ctx context.Context) ([]ReceivedContent, error) {
	result, err := e.recv.ListReceived(ctx)
	return convertList(result, outReceivedContent), publicError(err)
}

// DismissReceived removes an entry from the list. Dismissing one that is gone
// succeeds. Content a host has retained stays available to it.
func (e *Engine) DismissReceived(ctx context.Context, id ReceiptID) error {
	return publicError(e.recv.DismissReceived(ctx, ids.Receipt(id)))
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
	return publicError(e.deliv.Relay.Refresh(ctx))
}

// CommitContent processes leased content and reports the commit and the sync
// decision separately. Without devices, backends or sync, the content is
// still processed and committed; only SyncDisposition says nothing was sent.
// A caller timeout says nothing about the work: retry with the same RequestID.
func (e *Engine) CommitContent(ctx context.Context, req CommitRequest) (SubmissionResult, error) {
	result, err := e.sub.CommitContent(ctx, inCommitRequest(req))
	return outSubmissionResult(result), publicError(err)
}

// CommitAutomaticText processes a host capture without changing clipboard state.
// Automatic sync, processing and history policy apply to the leased text.
func (e *Engine) CommitAutomaticText(ctx context.Context, req AutomaticTextRequest) (SubmissionResult, error) {
	result, err := e.sub.CommitAutomaticText(ctx, inAutomaticTextRequest(req))
	return outSubmissionResult(result), publicError(err)
}

// SendHistory sends an existing history record without creating another record
// or running its processors again. Normal sync policy and target checks apply.
func (e *Engine) SendHistory(ctx context.Context, req SendHistoryRequest) (SubmissionResult, error) {
	result, err := e.sub.SendHistory(ctx, inSendHistoryRequest(req))
	return outSubmissionResult(result), publicError(err)
}

// GetSubmission returns the retained result of an accepted request. Unknown
// or evicted requests are not_found; it never starts or retries work.
func (e *Engine) GetSubmission(ctx context.Context, id RequestID) (SubmissionResult, error) {
	result, err := e.sub.GetSubmission(ctx, ids.Request(id))
	return outSubmissionResult(result), publicError(err)
}

func (e *Engine) CancelSubmission(ctx context.Context, id RequestID) error {
	return publicError(e.sub.CancelSubmission(ctx, ids.Request(id)))
}

// AdmitTransfer decides, before any byte is read, whether the engine takes the
// offered content: it must be running, sync on, the content type allowed by the
// transfer backend's policy, the offer new, and storage available. A refusal is
// returned as an error; nothing stays reserved. An accepted offer reserves
// storage until Complete or Abort.
func (e *Engine) AdmitTransfer(ctx context.Context, offer TransferOffer) (*TransferInbox, error) {
	result, err := e.recv.AdmitTransfer(ctx, inTransferOffer(offer))
	return (*TransferInbox)(result), publicError(err)
}

// Complete hands the received content to the pipeline: processors, history and
// the received list, exactly as for content from a device.
func (in *TransferInbox) Complete(c TransferContent) {
	(*receive.TransferInbox)(in).Complete(inTransferContent(c))
}

// Abort drops the transfer and releases what admission reserved.
func (in *TransferInbox) Abort() {
	(*receive.TransferInbox)(in).Abort()
}

func inTransferContent(v TransferContent) receive.TransferContent {
	return receive.TransferContent{Representations: convertList(v.Representations, func(v TransferRepresentation) receive.TransferRepresentation {
		return receive.TransferRepresentation(v)
	}), Files: convertList(v.Files, func(v TransferFile) receive.TransferFile { return receive.TransferFile(v) })}
}

func inTransferOffer(v TransferOffer) receive.TransferOffer {
	return receive.TransferOffer{TransferID: v.TransferID, View: v.View, Parts: convertList(v.Parts, func(v TransferPart) receive.TransferPart { return receive.TransferPart(v) })}
}

func outBackendSubmissionResult(v delivery.BackendSubmissionResult) BackendSubmissionResult {
	return BackendSubmissionResult{BackendID: PluginID(v.BackendID), Disposition: BackendDisposition(v.Disposition), Error: outError(v.Error)}
}

func outSyncBackendInfo(v usecase.SyncBackendInfo) SyncBackendInfo {
	return SyncBackendInfo{
		ID:               PluginID(v.ID),
		ImplementationID: v.ImplementationID,
		TransportKind:    TransportKind(v.TransportKind),
		Pairing:          v.Pairing,
		ExternalChannels: v.ExternalChannels,
		State:            v.State,
	}
}
