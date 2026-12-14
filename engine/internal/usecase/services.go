package usecase

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/submission"
)

const (
	BackendTailcat        = delivery.BackendTailcat
	TransportPeerSessions = delivery.TransportPeerSessions
	TransportObjectStore  = delivery.TransportObjectStore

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
	TransportKind = delivery.TransportKind
	sendSet       = delivery.SendSet
	backendView   = delivery.BackendView
	syncBackend   = delivery.Backend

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

	pipelineOrigin       = submission.PipelineOrigin
	processedContent     = submission.ProcessedContent
	auditProcessorRecord = submission.AuditProcessorRecord
)

func buildSendSet(c *content.Object, sy BackendSyncPolicy) sendSet {
	return delivery.BuildSendSet(c, sy)
}

func describeContent(c *content.Object, kindOnly bool) observability.Content {
	return observability.DescribeContent(c, kindOnly)
}

func diagnosticKind(c *content.Object) DiagnosticContentKind {
	return observability.DiagnosticKind(c)
}

func (e *Node) Submission() *submission.Service { return e.sub }
func (e *Node) Clipboard() *clipboard.Service   { return e.clip }

// Thin forwarding methods for remaining white-box tests in package usecase
// (removed completely when usecase is deleted in Slice H).
func (e *Node) WantsClipboardFileImage(ctx context.Context) (bool, error) {
	return e.deliv.WantsClipboardFileImage(ctx)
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
func (e *Node) channelBackend(id ids.Plugin) *delivery.PluginBackend {
	return e.deliv.ChannelBackend(id)
}

// Temporary clipboard.ReceiptSource implementation on Node (moves to receive.Service in Slice G).
func (e *Node) ReceiptForApplyLocked(req clipboard.ApplyRequest) (*clipboard.AppliedReceipt, *fault.Error) {
	for _, rc := range e.inbox.Items() {
		if rc.ReceiptID != req.ReceiptID || !time.Now().Before(rc.expires) {
			continue
		}
		if req.Automatic && e.deferCatchupApplicationLocked(rc) {
			return nil, fault.New(fault.Conflict, "reconnect catch-up cannot replace the current clipboard")
		}
		if req.Automatic && e.autoApplySupersededLocked(rc, time.Now()) {
			return nil, fault.New(fault.Conflict, "a newer send from this device takes precedence")
		}
		receipt := rc
		return &clipboard.AppliedReceipt{
			ID:           receipt.ReceiptID,
			Content:      receipt.c,
			Backend:      receipt.backend,
			PeerID:       receipt.PeerID,
			ChannelID:    receipt.ChannelID,
			SendSeq:      receipt.SendSeq,
			HistoryID:    receipt.HistoryID,
			AuditGen:     receipt.auditGen,
			AuditTraceID: receipt.auditTraceID,
			TraceCtx:     receipt.traceCtx,
			SetState:     func(st clipboard.ApplyState) { receipt.ApplyState = st },
			Opaque:       receipt,
		}, nil
	}
	return nil, fault.New(fault.NotFound, "no such received content (it may have expired)")
}

func (e *Node) ScheduleInbox() { e.inbox.Schedule() }

func (e *Node) DeferCatchupApplicationsLocked() { e.deferCatchupApplicationsLocked() }
