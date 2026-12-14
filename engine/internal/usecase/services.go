package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/receive"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/internal/store"
)

const (
	BackendTailcat        = delivery.BackendTailcat
	tailcatInstance       = string(delivery.BackendTailcat)
	TransferBackendID     = receive.TransferBackendID
	TransportPeerSessions = delivery.TransportPeerSessions
	TransportObjectStore  = delivery.TransportObjectStore

	OriginalImageUpgradeMessage = delivery.OriginalImageUpgradeMessage

	ObserveBaseline = clipboard.Baseline
	ObserveChange   = clipboard.Change
	DispBaseline    = clipboard.SetBaseline
	DispUnchanged   = clipboard.Unchanged
	DispEmpty       = clipboard.Empty
	DispEcho        = clipboard.Echo
	DispSubmitted   = clipboard.Submitted
	DispLocalOnly   = clipboard.LocalOnly
	DispPreparing   = clipboard.Preparing
	DispDisabled    = clipboard.Disabled
	DispNoTargets   = clipboard.NoTargets
	DispTooLarge    = clipboard.TooLarge

	ApplyOutcomeApplied  = clipboard.Applied
	ApplyOutcomeFailed   = clipboard.Failed
	ApplyOutcomeDeferred = clipboard.Deferred

	pipelineCaptured = submission.PipelineCaptured
	pipelineReceived = submission.PipelineReceived
)

type (
	TransportKind   = delivery.TransportKind
	sendSet         = delivery.SendSet
	backendView     = delivery.BackendView
	syncBackend     = delivery.Backend
	peerProcBackend = delivery.PeerBackend

	ObserveMode         = clipboard.ObserveMode
	Observation         = clipboard.Observation[content.LeaseID]
	Disposition         = clipboard.Disposition
	ObservationResult   = clipboard.ObservationResult
	ApplyToken          = clipboard.ApplyToken
	ApplyRequest        = clipboard.ApplyRequest
	ApplyHistoryRequest = clipboard.ApplyHistoryRequest
	ApplyTicket         = clipboard.ApplyTicket
	ApplyOutcome        = clipboard.ApplyState
	ApplyResult         = clipboard.ApplyResult[content.LeaseID]
	RestoreSyncResult   = clipboard.RestoreSyncResult
	ActiveApply         = clipboard.ActiveApply

	ActionInfo           = submission.ActionInfo
	ActionExportFile     = operations.ActionExportFile
	ActionEffect         = operations.ActionEffect
	CueAction            = submission.CueAction
	CueMatch             = submission.CueMatch
	CueMatchInput        = submission.CueMatchInput
	RunActionRequest     = submission.RunActionRequest
	ActionResult         = submission.ActionResult
	SubmitRequest        = submission.SubmitRequest
	CommitRequest        = submission.CommitRequest
	AutomaticTextRequest = submission.AutomaticTextRequest
	SendHistoryRequest   = submission.SendHistoryRequest

	TransferPart           = receive.TransferPart
	TransferOffer          = receive.TransferOffer
	TransferRepresentation = receive.TransferRepresentation
	TransferFile           = receive.TransferFile
	TransferContent        = receive.TransferContent
	TransferInbox          = receive.TransferInbox
	receiveRequest         = receive.ReceiveRequest
	receivePart            = receive.ReceivePart
	receipt                = receive.Receipt

	pipelineOrigin = submission.PipelineOrigin
)

func buildSendSet(c *content.Object, sy BackendSyncPolicy) sendSet {
	return delivery.BuildSendSet(c, sy)
}

func diagnosticKind(c *content.Object) DiagnosticContentKind {
	return observability.DiagnosticKind(c)
}

func (e *Node) Submission() *submission.Service { return e.sub }
func (e *Node) Clipboard() *clipboard.Service   { return e.clip }
func (e *Node) Receive() *receive.Service       { return e.recv }

// Thin forwarding methods for remaining white-box tests in package usecase
// (removed completely when usecase is deleted in Slice H).
func (e *Node) WantsClipboardFileImage(ctx context.Context) (bool, error) {
	return e.deliv.WantsClipboardFileImage(ctx)
}
func (e *Node) NotifyRelayAuthChanged()                { e.deliv.Relay.NotifyAuthChanged() }
func (e *Node) RefreshRelay(ctx context.Context) error { return e.deliv.Relay.Refresh(ctx) }
func (e *Node) RelayRoute(peerID string) (store.RelayRoute, error) {
	return e.deliv.Relay.RelayRoute(peerID)
}
func (e *Node) ImportContent(ctx context.Context, in content.Input) (content.Handle, error) {
	return e.sub.ImportContent(ctx, in)
}
func (e *Node) SubmitContent(ctx context.Context, req SubmitRequest) (OperationID, error) {
	return e.sub.SubmitContent(ctx, req)
}
func (e *Node) CommitContent(ctx context.Context, req CommitRequest) (SubmissionResult, error) {
	return e.sub.CommitContent(ctx, req)
}
func (e *Node) CommitAutomaticText(ctx context.Context, req AutomaticTextRequest) (SubmissionResult, error) {
	return e.sub.CommitAutomaticText(ctx, req)
}
func (e *Node) SendHistory(ctx context.Context, req SendHistoryRequest) (SubmissionResult, error) {
	return e.sub.SendHistory(ctx, req)
}
func (e *Node) GetSubmission(ctx context.Context, id RequestID) (SubmissionResult, error) {
	return e.sub.GetSubmission(ctx, id)
}
func (e *Node) CancelSubmission(ctx context.Context, id RequestID) error {
	return e.sub.CancelSubmission(ctx, id)
}
func (e *Node) MatchCueActions(in CueMatchInput) []CueAction { return e.sub.MatchCueActions(in) }
func (e *Node) ListActions(ctx context.Context) ([]ActionInfo, error) {
	return e.sub.ListActions(ctx)
}
func (e *Node) RunAction(ctx context.Context, req RunActionRequest) (ActionResult, error) {
	return e.sub.RunAction(ctx, req)
}
func (e *Node) PreparePlainTextHistory(ctx context.Context, req RequestID, src HistoryID) (HistoryID, error) {
	return e.sub.PreparePlainTextHistory(ctx, req, src)
}
func (e *Node) ResolveHistoryOpenPath(ctx context.Context, id HistoryID) (string, error) {
	return e.sub.ResolveHistoryOpenPath(ctx, id)
}
func (e *Node) ObserveClipboard(ctx context.Context, o Observation) (ObservationResult, error) {
	return e.clip.ObserveClipboard(ctx, o)
}
func (e *Node) BeginApply(ctx context.Context, req ApplyRequest) (ApplyTicket, error) {
	return e.clip.BeginApply(ctx, req)
}
func (e *Node) BeginApplyHistory(ctx context.Context, req ApplyHistoryRequest) (ApplyTicket, error) {
	return e.clip.BeginApplyHistory(ctx, req)
}
func (e *Node) ReportApplyResult(ctx context.Context, r ApplyResult) error {
	return e.clip.ReportApplyResult(ctx, r)
}
func (e *Node) SyncRestoredHistory(ctx context.Context, token ApplyToken, lease content.LeaseID) (RestoreSyncResult, error) {
	return e.clip.SyncRestoredHistory(ctx, token, lease)
}
func (e *Node) ListReceived(ctx context.Context) ([]ReceivedContent, error) {
	return e.recv.ListReceived(ctx)
}
func (e *Node) DismissReceived(ctx context.Context, id ReceiptID) error {
	return e.recv.DismissReceived(ctx, id)
}
func (e *Node) DiscardReceive(ctx context.Context, id OperationID) error {
	return e.recv.DiscardReceive(ctx, id)
}
func (e *Node) AdmitTransfer(ctx context.Context, offer TransferOffer) (*TransferInbox, error) {
	return e.recv.AdmitTransfer(ctx, offer)
}
func (e *Node) channelBackend(id ids.Plugin) *delivery.PluginBackend {
	return e.deliv.ChannelBackend(id)
}
