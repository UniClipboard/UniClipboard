package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type sendSet = delivery.SendSet

func buildSendSet(c *content.Object, sy BackendSyncPolicy) sendSet {
	return delivery.BuildSendSet(c, sy)
}

func policyParts(parts []*content.Part) []syncpolicy.PartInfo {
	return delivery.PolicyParts(parts)
}

func policyLimits(lim Limits, crossNetworkMax int64) syncpolicy.Limits {
	return delivery.PolicyLimits(lim, crossNetworkMax)
}

func buildBackendSendSet(c *content.Object, sy BackendSyncPolicy, originalImages bool) sendSet {
	return delivery.BuildBackendSendSet(c, sy, originalImages)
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

func crossNetworkFilesTooLarge(parts []*content.Part, maxBytes int64) bool {
	return delivery.CrossNetworkFilesTooLarge(parts, maxBytes)
}

func (e *Node) sendEnvironmentLocked() delivery.Environment {
	return delivery.Environment{SyncEnabled: e.settings.Sync.Enabled, Suspended: e.lifetime.Mode() == RuntimeSuspended}
}

// publishSendLocked commits a transition and transfers ownership on completion.
// The caller runs all I/O and callbacks after releasing Runtime.Lock.
func (e *Node) publishSendLocked(o *sendOp, result delivery.Result) *delivery.Task {
	phase, outcome := delivery.PhaseAndOutcome(result)
	o.Op.Phase, o.Op.Outcome = Phase(phase), outcome
	o.Op.UpdatedAtMs = time.Now().UnixMilli()
	if o.Op.Phase == PhaseCompleted {
		o.Op.Targets = o.Send.Targets()
	}
	e.sendChangedLocked(o)
	if o.Op.Phase != PhaseCompleted {
		return nil
	}
	done := o.Send
	o.Send = nil
	return done
}

func (e *Node) finishSend(o *sendOp, done *delivery.Task) {
	if done == nil {
		return
	}
	op := &o.Op // immutable after detachment, independent of retention
	e.cs.Drop(done.Content)
	if done.Cancel != nil {
		defer done.Cancel()
	}
	if op.HistoryID != "" && done.Results != nil {
		e.recordSync(op.HistoryID, done.Results, op.Targets)
	}
	e.auditRecordOpFinished(done.TraceID, done.AttemptID, *op)
	if done.ManualKind != "" {
		result := string(op.Outcome)
		if op.Outcome == delivery.OutcomeSuccess {
			result = "succeeded"
		}
		event := ProductEvent{Name: "manual_send_completed", Result: result, ContentKind: DiagnosticContentKind(done.ManualKind)}
		for _, t := range op.Targets {
			if t.Error != nil {
				event.Code = t.Error.Code
				break
			}
		}
		e.productEvent(context.Background(), event)
	}
}

// Report serializes all backend facts with registration, publication and
// eviction. The operation pointer remains stable even after its ID expires.
func (h *dispatchHost) Report(k delivery.Target, u delivery.Update) {
	e := h.e
	e.lifetime.Lock()
	o := h.op
	if o == nil || o.Send == nil || o.Unpublished {
		e.lifetime.Unlock()
		return
	}
	task, now := o.Send, time.Now()
	change := task.Apply(k, u, now, e.sendEnvironmentLocked())
	if change.Status.State == "" {
		e.lifetime.Unlock()
		return
	}
	var done *delivery.Task
	if u.State != "" {
		done = e.publishSendLocked(o, change.Result)
	} else {
		o.Op.UpdatedAtMs = now.UnixMilli()
		if change.Notify {
			e.sendChangedLocked(o)
		}
	}
	e.lifetime.Unlock()

	switch {
	case u.Route != "":
		resolved := e.auditRecordTargetRoute(task.TraceID, task.AttemptID, k, u.Route, change.Path)
		if change.Path == "" && isKnownTransportPath(resolved) {
			e.lifetime.Lock()
			task.ResolvePath(k, u.Route, resolved)
			e.lifetime.Unlock()
		}
	case change.ReceiptChanged:
		e.auditRecordTargetProgress(task.TraceID, task.AttemptID, k, change.Status.TransportRoute, u.Receipt)
	case change.Status.State.Final():
		e.auditRecordTargetFinal(task.TraceID, task.AttemptID, o.Op.ID, k, change.Status, change.Path)
	}
	e.finishSend(o, done)
}

// isRPCCode reports whether err is a plugin RPC error with the given code.
func isRPCCode(err error, code string) bool {
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == code
}
