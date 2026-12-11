package engine

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const opProgressEventInterval = 200 * time.Millisecond

// sendSet is what will go out: the parts of a content that the sync settings
// allow, fixed at submission.
type sendSet struct {
	c     *contentObj
	parts []*partRec
	hash  string
	total int64
}

func (s sendSet) hasLargeFile() bool {
	if s.total <= wire.LegacyMaxFileBytes {
		return false
	}
	for _, part := range s.parts {
		if part.desc.Kind == PartFile && part.desc.Size > wire.LegacyMaxFileBytes {
			return true
		}
	}
	return false
}

func syncAllowsPart(p *partRec, sy BackendSyncPolicy) bool {
	switch {
	case p.desc.Kind == PartFile || p.desc.MIME == directory.MIME:
		return sy.Files
	case isImageRepresentation(p.desc.MIME):
		return sy.Images
	default:
		return sy.Text
	}
}

// buildSendSet applies the sync filters (0002) to a content.
func buildSendSet(c *contentObj, sy BackendSyncPolicy) sendSet {
	return buildBackendSendSet(c, sy, true)
}

func buildBackendSendSet(c *contentObj, sy BackendSyncPolicy, originalImages bool) sendSet {
	set := sendSet{c: c}
	for _, p := range c.parts {
		if !syncAllowsPart(p, sy) || (!originalImages && p.desc.Kind == PartRepresentation && clip.IsOriginalImage(p.desc.MIME)) {
			continue
		}
		set.parts = append(set.parts, p)
		set.total += p.desc.Size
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
func (e *Engine) SubmitContent(ctx context.Context, req SubmitRequest) (OperationID, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if req.Origin != OriginExplicit {
		return "", newErr(CodeInvalidArgument, "only explicit submissions are accepted; the clipboard path goes through ObserveClipboard")
	}
	if !validExternalSubmissionID(req.RequestID) {
		return "", newErr(CodeInvalidArgument, "invalid submission RequestID")
	}
	return e.submit(ctx, submissionCommand{
		requestID:  req.RequestID,
		leaseID:    req.LeaseID,
		origin:     req.Origin,
		backendIDs: slices.Clone(req.BackendIDs),
		deviceIDs:  slices.Clone(req.DeviceIDs),
	})
}

func checkLimits(set sendSet, lim Limits) *Error {
	if set.total > lim.MaxTotalBytes {
		return newErr(CodeLimitExceeded, "the content is over the configured size limit")
	}
	for _, p := range set.parts {
		if p.desc.Kind == PartFile && p.desc.Size > lim.fileByteLimit() {
			return newErr(CodeLimitExceeded, "a file is over the configured size limit")
		}
	}
	return nil
}

func crossNetworkFilesTooLarge(parts []*partRec, maxBytes int64) bool {
	var total int64
	for _, p := range parts {
		if p.desc.Kind == PartFile {
			if maxBytes == 0 || p.desc.Size > maxBytes-total {
				return true
			}
			total += p.desc.Size
		} else if p.desc.MIME == directory.MIME && maxBytes == 0 {
			return true
		}
	}
	return false
}

func crossNetworkFileLimitError() *Error {
	return newErr(CodeLimitExceeded, "files exceed the cross-network file limit")
}

// registerSendTargets opens one shared operation on the first registration.
func (e *Engine) registerSendTargets(d *sendDispatch, keys []targetKey) *Error {
	e.mu.Lock()
	o := d.op.Load()
	if o == nil {
		var err *Error
		o, _, err = e.newOpLocked(OperationSend, d.req.requestID, d.hash, PhaseQueued)
		if err != nil {
			e.mu.Unlock()
			return err
		}
		o.manual = d.req.origin == OriginExplicit && d.req.action == nil && !d.req.restored
		o.kind = diagnosticKind(d.c)
		o.traceID = d.traceID
		o.attemptID = d.attemptID
		if d.req.history != "" {
			o.op.HistoryID = d.req.history
		}
		if entry := e.submissions.get(d.req.requestID); entry != nil {
			o.cancel = entry.cancel
		}
		o.content, o.open = d.c, true // the operation takes over the dispatch reference
		d.op.Store(o)
	}
	for _, k := range keys {
		target := TargetStatus{BackendID: k.backend, TargetKind: k.kind, TargetID: k.id, State: TargetQueued}
		if k.kind == TargetDevice {
			target.PeerID = DeviceID(k.id)
		}
		o.op.Targets = append(o.op.Targets, target)
	}
	unpublished := o.unpublished
	if unpublished {
		d.pendingAudit = append(d.pendingAudit, keys...)
	}
	e.operationChangedLocked(o)
	e.mu.Unlock()
	if !unpublished {
		e.recordSendRegistration(d, o, keys)
	}
	return nil
}

func (e *Engine) recordSendRegistration(d *sendDispatch, o *opEntry, keys []targetKey) {
	e.auditRecordOpRegistered(d.traceID, d.attemptID, d.req, o.op.ID, keys)
}

// finishSendRegistration ends the registration window. From now on an
// operation whose targets are all final may complete.
func (e *Engine) finishSendRegistration(o *opEntry) {
	e.mu.Lock()
	o.open = false
	done := e.refreshOpLocked(o)
	e.mu.Unlock()
	e.releaseCompletedSend(o.op.ID, done)
}

// refreshOpLocked recomputes phase and outcome and returns the content to
// release when the operation just completed. e.mu held.
func (e *Engine) refreshOpLocked(o *opEntry) (done *contentObj) {
	ph := phaseOf(o.op.Targets)
	if o.open && ph == PhaseCompleted {
		ph = PhaseSending // more targets may still register
	}
	o.op.Phase, o.op.Outcome = ph, outcomeOf(o.op.Targets)
	if o.open {
		o.op.Outcome = ""
	}
	o.op.UpdatedAtMs = time.Now().UnixMilli()
	if o.op.Phase == PhaseCompleted && o.content != nil {
		done, o.content = o.content, nil
	}
	e.operationChangedLocked(o)
	return done
}

func (e *Engine) releaseCompletedSend(id OperationID, content *contentObj) {
	if content != nil {
		e.cs.unref(content)
		e.opFinished(id)
	}
}

// reportTargetReceipt records how a send fares towards one target (including
// its verified receipt stage) and finishes the operation when every target is
// final and no backend can still register more.
func (e *Engine) reportTargetReceipt(id OperationID, k targetKey, st TargetState, stage ReceiptStage, cause error) {
	e.mu.Lock()
	o := e.ops.byID[id]
	if o == nil {
		e.mu.Unlock()
		return
	}
	var t *TargetStatus
	for i := range o.op.Targets {
		if x := &o.op.Targets[i]; x.BackendID == k.backend && x.TargetKind == k.kind && x.TargetID == k.id {
			t = x
		}
	}
	if t == nil || t.State.final() {
		e.mu.Unlock()
		return
	}
	t.State = st
	if stage != "" {
		t.ReceiptStage = stage
	}
	if (st == TargetSent || st == TargetDiscarded) && t.Progress != nil {
		t.Progress.BytesSent = t.Progress.TotalBytes
	}
	if st == TargetFailed || (st == TargetDiscarded && cause != nil) {
		t.Error = e.sendFailure(cause)
	}
	traceID, attemptID := o.traceID, o.attemptID
	cachedPath := o.targetPaths[k]
	targetSnap := *t
	done := e.refreshOpLocked(o)
	e.mu.Unlock()
	if st.final() {
		e.auditRecordTargetFinal(traceID, attemptID, id, k, targetSnap, cachedPath)
	}
	e.releaseCompletedSend(id, done)
}

func (e *Engine) reportTargetRoutePath(id OperationID, k targetKey, route TransportRoute, path string) {
	if route == "" {
		return
	}
	e.mu.Lock()
	o := e.ops.byID[id]
	if o == nil {
		e.mu.Unlock()
		return
	}
	var traceID, attemptID string
	changed := false
	for i := range o.op.Targets {
		if x := &o.op.Targets[i]; x.BackendID == k.backend && x.TargetKind == k.kind && x.TargetID == k.id {
			if path != "" {
				if o.targetPaths == nil {
					o.targetPaths = make(map[targetKey]string)
				}
				o.targetPaths[k] = path
			} else if route == RouteRelay || route == RouteLANDirect {
				delete(o.targetPaths, k)
			} else if route == RouteHybrid {
				path = o.targetPaths[k]
			}
			if x.TransportRoute == route {
				e.mu.Unlock()
				return
			}
			x.TransportRoute = route
			o.op.UpdatedAtMs = time.Now().UnixMilli()
			e.operationChangedLocked(o)
			traceID, attemptID = o.traceID, o.attemptID
			changed = true
			break
		}
	}
	e.mu.Unlock()
	if changed {
		tp := e.auditRecordTargetRoute(traceID, attemptID, k, route, path)
		if path == "" && isKnownTransportPath(tp) {
			e.mu.Lock()
			if o := e.ops.byID[id]; o != nil {
				if o.targetPaths == nil {
					o.targetPaths = map[targetKey]string{}
				}
				o.targetPaths[k] = tp
			}
			e.mu.Unlock()
		}
	}
}

// reportTargetProgress updates in-memory byte/part progress for one in-flight
// target and coalesces EventOperations notifications to avoid event-queue floods.
func (e *Engine) reportTargetProgress(id OperationID, k targetKey, stage ReceiptStage, p TransferProgress) {
	e.mu.Lock()
	o := e.ops.byID[id]
	if o == nil {
		e.mu.Unlock()
		return
	}
	var t *TargetStatus
	for i := range o.op.Targets {
		if x := &o.op.Targets[i]; x.BackendID == k.backend && x.TargetKind == k.kind && x.TargetID == k.id {
			t = x
		}
	}
	if t == nil || t.State.final() {
		e.mu.Unlock()
		return
	}
	if p.TotalBytes < 0 || p.BytesSent < 0 || p.BytesSent > p.TotalBytes {
		e.mu.Unlock()
		return
	}
	if t.Progress != nil && p.BytesSent < t.Progress.BytesSent {
		e.mu.Unlock()
		return
	}
	stageChanged := stage != "" && stage != t.ReceiptStage
	if stage != "" {
		t.ReceiptStage = stage
	}
	cp := p
	t.Progress = &cp
	now := time.Now()
	o.op.UpdatedAtMs = now.UnixMilli()
	traceID, attemptID, route := o.traceID, o.attemptID, t.TransportRoute
	if stageChanged || o.lastProgressEvent.IsZero() || now.Sub(o.lastProgressEvent) >= opProgressEventInterval {
		o.lastProgressEvent = now
		e.operationChangedLocked(o)
	}
	e.mu.Unlock()
	if stageChanged {
		e.auditRecordTargetProgress(traceID, attemptID, k, route, stage)
	}
}

// sendFailure classifies why a transfer failed, without forwarding text.
func (e *Engine) sendFailure(cause error) *Error {
	var ee *Error
	switch {
	case errors.As(cause, &ee):
		return ee
	case isRPCCode(cause, string(CodeSyncDisabled)):
		return newErr(CodeSyncDisabled, "local sync policy did not allow this transfer")
	case !e.settings.value.Sync.Enabled:
		return newErr(CodeSyncDisabled, "sync was turned off during the transfer")
	case isRPCCode(cause, string(CodeSourceChanged)):
		return newErr(CodeSourceChanged, "the content changed after it was added")
	case isRPCCode(cause, string(CodeResourceExpired)):
		return newErr(CodeResourceExpired, "the content is no longer available")
	case e.lifecycle.runtime == RuntimeSuspended:
		return newErr(CodeSuspended, "the host suspended networking during the transfer")
	case isRPCCode(cause, string(CodeTimeout)), errors.Is(cause, context.DeadlineExceeded):
		return retryable(newErr(CodeTimeout, "the transfer timed out"))
	case isRPCCode(cause, string(CodeCancelled)), errors.Is(cause, context.Canceled):
		return newErr(CodeCancelled, "the transfer was cancelled")
	case errors.Is(cause, peerbackend.ErrSessionClosed):
		if e.lifecycle.runtime == RuntimeSuspended {
			return newErr(CodeSuspended, "the host suspended networking during the transfer")
		}
		return retryable(newErr(CodeUnavailable, "the connection ended before the content was sent"))
	}
	return retryable(newErr(CodeUnavailable, "the transfer failed"))
}

func phaseOf(ts []TargetStatus) Phase {
	allQueued, allFinal := true, true
	for _, t := range ts {
		allQueued = allQueued && t.State == TargetQueued
		allFinal = allFinal && t.State.final()
	}
	switch {
	case allFinal:
		return PhaseCompleted
	case allQueued:
		return PhaseQueued
	}
	return PhaseSending
}

func outcomeOf(ts []TargetStatus) Outcome {
	if phaseOf(ts) != PhaseCompleted {
		return ""
	}
	var sent, sup int
	for _, t := range ts {
		switch t.State {
		case TargetSent:
			sent++
		case TargetSuperseded:
			sup++
		}
	}
	switch {
	case sent == len(ts):
		return OutcomeSuccess
	case sup == len(ts):
		return OutcomeSuperseded
	case sent > 0:
		return OutcomePartial
	}
	return OutcomeFailed
}

// isRPCCode reports whether err is a plugin RPC error with the given code.
func isRPCCode(err error, code string) bool {
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == code
}
