package usecase

import (
	"context"
	"errors"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const BackendTailcat = delivery.BackendTailcat

type (
	TransportKind      = delivery.TransportKind
	sendSet            = delivery.SendSet
	backendView        = delivery.BackendView
	syncBackend        = delivery.Backend
	dispatchHost       = delivery.DispatchHost
	submissionDispatch = delivery.SubmissionDispatch
)

const (
	TransportPeerSessions = delivery.TransportPeerSessions
	TransportObjectStore  = delivery.TransportObjectStore
)

func buildSendSet(c *content.Object, sy BackendSyncPolicy) sendSet {
	return delivery.BuildSendSet(c, sy)
}

func policyParts(parts []*content.Part) []syncpolicy.PartInfo {
	return delivery.PolicyParts(parts)
}

func policyLimits(lim Limits, crossNetworkMax int64) syncpolicy.Limits {
	return delivery.PolicyLimits(lim, crossNetworkMax)
}

func hasFiles(c *content.Object) bool {
	return syncpolicy.HasFiles(policyParts(c.Parts))
}

func (e *Node) WantsClipboardFileImage(ctx context.Context) (bool, error) {
	return e.deliv.WantsClipboardFileImage(ctx)
}

// SubmitContent sends leased content to the devices connected right now.
func (e *Node) SubmitContent(ctx context.Context, req SubmitRequest) (OperationID, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if req.Origin != OriginExplicit {
		return "", fault.New(fault.InvalidArgument, "only explicit submissions are accepted; the clipboard path goes through ObserveClipboard")
	}
	if !submission.ValidExternalID(string(req.RequestID)) {
		return "", fault.New(fault.InvalidArgument, "invalid submission RequestID")
	}
	return e.submit(ctx, req)
}

func (e *Node) dispatchRequest(req SubmitRequest) delivery.DispatchRequest {
	return delivery.DispatchRequest{
		RequestID:           req.RequestID,
		HistoryID:           req.history,
		Origin:              req.Origin,
		Restored:            req.restored,
		ReconnectCatchup:    req.reconnectCatchup,
		LocalOnly:           req.localOnly,
		IsAction:            req.action != nil,
		BackendIDs:          req.BackendIDs,
		DeviceIDs:           req.DeviceIDs,
		ExcludeOriginDevice: req.excludeOriginDevice,
		AuditTrigger:        auditTriggerForRequest(req),
	}
}

func (e *Node) prepareDispatch(ctx context.Context, req SubmitRequest, processed *processedContent, traceID, attemptID string, preparation *submissionDispatch) (OperationID, SyncDisposition, []delivery.BackendSubmissionResult, *fault.Error, *fault.Error) {
	payload := delivery.DispatchPayload{
		Content:                 processed.c,
		Sync:                    processed.policy.Sync,
		SendSequence:            processed.sendSequence,
		ReconnectCatchup:        processed.reconnectCatchup,
		DirectoryPreparationErr: processed.directoryPreparationErr,
		CrossNetworkFileBlocked: processed.crossNetworkFileBlocked,
	}
	id, disp, res, syncErr, commitFail := e.deliv.PrepareDispatch(ctx, e.dispatchRequest(req), &payload, traceID, attemptID, preparation)
	processed.crossNetworkFileBlocked = payload.CrossNetworkFileBlocked
	return id, disp, res, syncErr, commitFail
}

func (e *Node) linkHistory(id HistoryID, opID OperationID, results []delivery.BackendSubmissionResult) {
	e.deliv.LinkHistory(id, opID, results)
}

func (e *Node) wantsLAN(req SubmitRequest, settings SyncSettings) bool {
	return delivery.WantsLAN(e.dispatchRequest(req), settings)
}

func (e *Node) channelBackend(id ids.Plugin) *delivery.PluginBackend {
	return e.deliv.ChannelBackend(id)
}

func isRPCCode(err error, code string) bool {
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == code
}
