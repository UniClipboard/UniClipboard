package usecase

import (
	"context"
	"errors"
	"time"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"

	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/submission"

	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// sendSet is what will go out: the parts of a content that the sync settings
// allow, fixed at submission.
type sendSet struct {
	c     *content.Object
	parts []*content.Part
	hash  string
	total int64
}

func (s sendSet) hasLargeFile() bool {
	if s.total <= wire.LegacyMaxFileBytes {
		return false
	}
	for _, part := range s.parts {
		if part.Desc.Kind == content.PartFile && part.Desc.Size > wire.LegacyMaxFileBytes {
			return true
		}
	}
	return false
}

// buildSendSet applies the sync filters (0002) to a content.
func buildSendSet(c *content.Object, sy BackendSyncPolicy) sendSet {
	return buildBackendSendSet(c, sy, true)
}

func policyParts(parts []*content.Part) []syncpolicy.PartInfo {
	out := make([]syncpolicy.PartInfo, len(parts))
	for i, p := range parts {
		out[i] = syncpolicy.PartInfo{
			IsFile: p.Desc.Kind == content.PartFile,
			MIME:   p.Desc.MIME,
			Size:   p.Desc.Size,
		}
	}
	return out
}

func policyLimits(lim Limits, crossNetworkMax int64) syncpolicy.Limits {
	return syncpolicy.Limits{
		MaxTotalBytes:            lim.MaxTotalBytes,
		MaxFileBytes:             lim.fileByteLimit(),
		CrossNetworkFileMaxBytes: crossNetworkMax,
	}
}

func buildBackendSendSet(c *content.Object, sy BackendSyncPolicy, originalImages bool) sendSet {
	set := sendSet{c: c}
	for _, idx := range syncpolicy.Rules(sy).SelectParts(syncpolicy.Send, policyParts(c.Parts), originalImages) {
		p := c.Parts[idx]
		set.parts = append(set.parts, p)
		set.total += p.Desc.Size
	}
	// Receivers compute this hash from what they get and drop a clip that differs.
	set.hash = hashContentParts(set.parts)
	return set
}

// SubmitContent sends leased content to the devices connected right now.
// Accepting the request only means the engine took it over: the operation
// tells, per device, whether it was sent, failed, or replaced by newer
// content. "Sent" means every byte was written to the connection, nothing
// more. Nothing is queued for devices that are offline, and nothing is
// resent after a reconnect.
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
	return syncpolicy.CrossNetworkFilesTooLarge(policyParts(parts), maxBytes)
}

func (e *Node) sendEnvironmentLocked() delivery.Environment {
	return delivery.Environment{SyncEnabled: e.settings.Sync.Enabled, Suspended: e.lifetime.Mode() == RuntimeSuspended}
}

// publishSendLocked commits a transition and transfers ownership on completion.
// The caller runs all I/O and callbacks after releasing Runtime.Lock.
func (e *Node) publishSendLocked(o *sendOp, result delivery.Result) *delivery.Task {
	phase, outcome := delivery.PhaseAndOutcome(result)
	o.op.Phase, o.op.Outcome = Phase(phase), outcome
	o.op.UpdatedAtMs = time.Now().UnixMilli()
	if o.op.Phase == PhaseCompleted {
		o.op.Targets = o.send.Targets()
	}
	e.sendChangedLocked(o)
	if o.op.Phase != PhaseCompleted {
		return nil
	}
	done := o.send
	o.send = nil
	return done
}

func (e *Node) finishSend(o *sendOp, done *delivery.Task) {
	if done == nil {
		return
	}
	op := &o.op // immutable after detachment, independent of retention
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
	if o == nil || o.send == nil || o.unpublished {
		e.lifetime.Unlock()
		return
	}
	task, now := o.send, time.Now()
	change := task.Apply(k, u, now, e.sendEnvironmentLocked())
	if change.Status.State == "" {
		e.lifetime.Unlock()
		return
	}
	var done *delivery.Task
	if u.State != "" {
		done = e.publishSendLocked(o, change.Result)
	} else {
		o.op.UpdatedAtMs = now.UnixMilli()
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
		e.auditRecordTargetFinal(task.TraceID, task.AttemptID, o.op.ID, k, change.Status, change.Path)
	}
	e.finishSend(o, done)
}

// isRPCCode reports whether err is a plugin RPC error with the given code.
func isRPCCode(err error, code string) bool {
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == code
}
