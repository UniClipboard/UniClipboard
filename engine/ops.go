package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"sort"
	"time"
)

const receiveProgressEventMinInterval = 200 * time.Millisecond

// opEntry is one retained operation and the fingerprint of the request that
// made it. Only a hash of sensitive parameters is kept, never the parameters.
type opEntry struct {
	cancel             func()      // release the submission context after all targets finish
	markReceiveDiscard func() bool // called with Engine.mu
	discardReceive     func()      // cancel an in-flight inbound peer receive
	unpublished        bool        // submission preparation has reserved this operation
	op                 Operation
	hash               [sha256.Size]byte
	content            *contentObj // a send holds its content until every target is final
	open               bool        // backends may still register targets; guarded by Engine.mu
	// A published HistoryID can precede the summary inputs. A completed
	// operation writes a final summary only after those inputs are linked.
	summaryLinked     bool
	results           []BackendSubmissionResult
	manual            bool
	productRecorded   bool
	kind              DiagnosticContentKind
	recorded          bool // the final summary was written
	auditRecorded     bool // the final audit op summary was written
	traceID           string
	attemptID         string
	lastProgressEvent time.Time
	targetPaths       map[targetKey]string
}

// setHistory records the operation's history association under Engine.mu.
func (o *opEntry) setHistory(id HistoryID) bool {
	changed := o.op.HistoryID != id
	o.op.HistoryID = id
	return changed
}

// opTable owns the retained operation and request indexes, including operations
// awaiting submission publication. Callers hold Engine.mu.
type opTable struct {
	byID map[OperationID]*opEntry
	reqs map[RequestID]*opEntry
}

func newOpTable() opTable {
	return opTable{byID: map[OperationID]*opEntry{}, reqs: map[RequestID]*opEntry{}}
}

// admit makes room by evicting the oldest finished operation. An unfinished
// or unpublished operation always keeps its slot.
func (t *opTable) admit(o *opEntry, maxOperations int, newID func() string) bool {
	if len(t.byID) >= maxOperations {
		var oldest *opEntry
		for _, candidate := range t.byID {
			if !candidate.unpublished && candidate.op.Done() && (oldest == nil || candidate.op.UpdatedAtMs < oldest.op.UpdatedAtMs) {
				oldest = candidate
			}
		}
		if oldest == nil {
			return false
		}
		t.drop(oldest)
	}
	o.op.ID = OperationID(newID())
	t.byID[o.op.ID] = o
	if o.op.RequestID != "" {
		t.reqs[o.op.RequestID] = o
	}
	return true
}

func (t *opTable) matchRequest(id RequestID, kind OperationKind, hash [sha256.Size]byte) (*opEntry, *Error) {
	o := t.reqs[id]
	if o != nil && (o.op.Kind != kind || o.hash != hash) {
		return nil, newErr(CodeConflict, "this RequestID was used for a different request")
	}
	return o, nil
}

// resolveReservation publishes a reserved operation after its submission
// commits, or drops both indexes if the submission fails.
func (t *opTable) resolveReservation(id RequestID, history HistoryID, committed bool) *opEntry {
	o := t.reqs[id]
	if o == nil || !o.unpublished {
		return nil
	}
	if !committed {
		t.drop(o)
		return nil
	}
	o.setHistory(history)
	o.unpublished = false
	return o
}

func (t *opTable) drop(o *opEntry) {
	delete(t.byID, o.op.ID)
	if t.reqs[o.op.RequestID] == o {
		delete(t.reqs, o.op.RequestID)
	}
}

// prune removes finished operations older than ttl; they stop being queryable
// and their RequestIDs are forgotten.
func (t *opTable) prune(now time.Time, ttl time.Duration) {
	for _, o := range t.byID {
		if !o.unpublished && o.op.Done() && now.UnixMilli()-o.op.UpdatedAtMs > ttl.Milliseconds() {
			t.drop(o)
		}
	}
}

// list returns the retained operations, oldest first.
func (t *opTable) list() []Operation {
	out := make([]Operation, 0, len(t.byID))
	for _, o := range t.byID {
		if !o.unpublished {
			out = append(out, o.op.clone())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAtMs != out[j].CreatedAtMs {
			return out[i].CreatedAtMs < out[j].CreatedAtMs
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// newOpLocked registers an operation for req, or finds the one already made
// for the same request. e.mu must be held. existing is true when no new work
// should start.
func (e *Engine) newOpLocked(kind OperationKind, req RequestID, hash [sha256.Size]byte, phase Phase) (o *opEntry, existing bool, err *Error) {
	now := time.Now()
	e.ops.prune(now, e.res.OperationTTL)
	e.submissions.prune(now, e.res.SubmissionTTL)
	submission := e.submissions.get(req)
	if submission != nil && (kind != OperationSend || submission.hash != hash) {
		return nil, false, newErr(CodeConflict, "this RequestID was used for a different request")
	}
	if old, lookupErr := e.ops.matchRequest(req, kind, hash); old != nil || lookupErr != nil {
		return old, old != nil, lookupErr
	}
	ms := now.UnixMilli()
	o = &opEntry{
		hash:        hash,
		unpublished: kind == OperationSend && submission != nil,
		op:          Operation{RequestID: req, Kind: kind, CreatedAtMs: ms, UpdatedAtMs: ms, Phase: phase},
	}
	if !e.ops.admit(o, e.res.MaxOperations, e.newID) {
		return nil, false, retryable(newErr(CodeResourceExhausted, "too many operations in progress"))
	}
	e.operationChangedLocked(o)
	return o, false, nil
}

func (e *Engine) operationChangedLocked(o *opEntry) {
	if !o.unpublished {
		e.commitObjsLocked([]ObjectRef{{Type: "operation", ID: string(o.op.ID)}}, EventOperations)
	}
}

// updateOp changes an operation and announces it.
func (e *Engine) updateOp(id OperationID, f func(*Operation)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.ops.byID[id]
	if o == nil {
		return
	}
	f(&o.op)
	o.op.UpdatedAtMs = time.Now().UnixMilli()
	e.operationChangedLocked(o)
}

// receiveOperationHooks lets a transport report an admitted receive without
// reading operation state or controlling its publication.
type receiveOperationHooks struct {
	start        func(ReceiveOperation, func()) OperationID
	guardDiscard func(OperationID, func() bool)
	progress     func(OperationID, int64, int)
	finish       func(OperationID, ReceiveState, error)
}

func (e *Engine) receiveOperationHooks() receiveOperationHooks {
	return receiveOperationHooks{
		start:        e.startReceiveOp,
		guardDiscard: e.receiveDiscardGuard,
		progress:     e.updateReceiveProgress,
		finish:       e.finishReceiveOp,
	}
}

// startReceiveOp registers an in-memory receive operation for an admitted peer
// transfer. If the operations table is full of unfinished operations, it returns
// an empty ID so the receive still succeeds without blocking sync.
func (e *Engine) startReceiveOp(recv ReceiveOperation, discard func()) OperationID {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	e.ops.prune(now, e.res.OperationTTL)
	ms := now.UnixMilli()
	r := recv
	o := &opEntry{
		discardReceive: discard,
		op: Operation{
			Kind:        OperationReceive,
			CreatedAtMs: ms,
			UpdatedAtMs: ms,
			Phase:       PhaseReceiving,
			Receive:     &r,
		},
	}
	if !e.ops.admit(o, e.res.MaxOperations, e.newID) {
		return ""
	}
	e.operationChangedLocked(o)
	return o.op.ID
}

// updateReceiveProgress updates received bytes for an active inbound transfer
// and coalesces EventOperations notifications to avoid event buffer pressure.
func (e *Engine) updateReceiveProgress(id OperationID, bytesReceived int64, partIndex int) {
	if id == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.ops.byID[id]
	if o == nil || o.op.Receive == nil || o.op.Receive.State != ReceiveReceiving {
		return
	}
	if bytesReceived < o.op.Receive.Progress.BytesReceived {
		return
	}
	if o.op.Receive.Progress.TotalBytes > 0 && bytesReceived > o.op.Receive.Progress.TotalBytes {
		bytesReceived = o.op.Receive.Progress.TotalBytes
	}
	o.op.Receive.Progress.BytesReceived = bytesReceived
	o.op.Receive.Progress.PartIndex = partIndex
	now := time.Now()
	o.op.UpdatedAtMs = now.UnixMilli()
	if o.lastProgressEvent.IsZero() || now.Sub(o.lastProgressEvent) >= receiveProgressEventMinInterval || (o.op.Receive.Progress.TotalBytes > 0 && bytesReceived >= o.op.Receive.Progress.TotalBytes) {
		o.lastProgressEvent = now
		e.operationChangedLocked(o)
	}
}

// finishReceiveOp transitions a receive operation to its terminal state.
func (e *Engine) finishReceiveOp(id OperationID, state ReceiveState, cause error) {
	if id == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.ops.byID[id]
	if o == nil || o.op.Receive == nil {
		return
	}
	o.discardReceive = nil
	if o.op.Receive.State == ReceiveDiscarded {
		return
	}
	o.op.Receive.State = state
	o.op.Phase = PhaseCompleted
	if state == ReceiveCommitted && o.op.Receive.Progress.TotalBytes > 0 {
		o.op.Receive.Progress.BytesReceived = o.op.Receive.Progress.TotalBytes
	}
	if state == ReceiveFailed && cause != nil {
		var ee *Error
		if errors.As(cause, &ee) {
			o.op.Error = cloneError(ee)
		} else {
			o.op.Error = newErr(CodeUnavailable, "receive failed")
		}
	}
	o.op.UpdatedAtMs = time.Now().UnixMilli()
	e.operationChangedLocked(o)
}

// DiscardReceive cancels an in-flight inbound peer receive operation. The
// receiver immediately stops writing to disk, deletes unpublished staging files,
// releases reservations, and returns outcome=discarded to the backend so the
// session stays synchronized and notifies the sender with clip_ack(discarded).
func (e *Engine) DiscardReceive(ctx context.Context, id OperationID) error {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	e.mu.Lock()
	e.ops.prune(time.Now(), e.res.OperationTTL)
	o := e.ops.byID[id]
	if o == nil {
		foreign := e.foreign(string(id))
		e.mu.Unlock()
		if foreign {
			return newErr(CodeResourceExpired, "the operation belongs to an earlier instance")
		}
		return newErr(CodeNotFound, "no such operation (it may have expired)")
	}
	if o.op.Kind != OperationReceive || o.op.Receive == nil {
		e.mu.Unlock()
		return newErr(CodeInvalidArgument, "operation is not a receive transfer")
	}
	switch o.op.Receive.State {
	case ReceiveDiscarded:
		e.mu.Unlock()
		return nil
	case ReceiveCommitted, ReceiveFailed:
		e.mu.Unlock()
		return newErr(CodeConflict, "receive operation already finished")
	}
	if o.markReceiveDiscard != nil && !o.markReceiveDiscard() {
		e.mu.Unlock()
		return newErr(CodeConflict, "delivery already committed")
	}
	o.op.Receive.State = ReceiveDiscarded
	o.op.Phase = PhaseCompleted
	o.op.UpdatedAtMs = time.Now().UnixMilli()
	fn := o.discardReceive
	o.discardReceive = nil
	e.operationChangedLocked(o)
	e.mu.Unlock()
	if fn != nil {
		fn()
	}
	return nil
}

func (e *Engine) receiveDiscardGuard(id OperationID, mark func() bool) {
	if mark == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if op := e.ops.byID[id]; op != nil {
		op.markReceiveDiscard = mark
		if op.op.Receive.State == ReceiveDiscarded {
			mark()
		}
	}
}
