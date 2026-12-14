package usecase

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/receive"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

const receiveProgressEventMinInterval = 200 * time.Millisecond

type requestIndex = operations.Index[RequestID, OperationID, submissionEntry, Operation]

// pairingOp is Devices' typed operation record for a pairing attempt.
// Once settled (PhaseSucceeded or PhaseFailed), its projection is immutable.
type pairingOp struct {
	op Operation
}

func (p *pairingOp) Retention() (RequestID, int64, bool) {
	return p.op.RequestID, p.op.UpdatedAtMs, p.op.Done()
}

func (p *pairingOp) Published() bool     { return true }
func (p *pairingOp) Snapshot() Operation { return p.op.clone() }

func (p *pairingOp) markConnecting(now time.Time) bool {
	if p.op.Done() {
		return false
	}
	p.op.Phase = PhaseConnecting
	p.op.UpdatedAtMs = now.UnixMilli()
	return true
}

func (p *pairingOp) fail(ee *fault.Error, now time.Time) bool {
	if p.op.Done() {
		return false
	}
	p.op.Phase = PhaseFailed
	p.op.Error = ee
	p.op.UpdatedAtMs = now.UnixMilli()
	return true
}

func (p *pairingOp) succeed(res PairingResult, now time.Time) bool {
	if p.op.Done() {
		return false
	}
	p.op.Phase = PhaseSucceeded
	p.op.Pairing = &res
	p.op.UpdatedAtMs = now.UnixMilli()
	return true
}

// sendOp is Delivery's typed operation record for an outbound dispatch.
type sendOp struct {
	send        *delivery.Task // detached at completion; guarded by Runtime.Lock
	unpublished bool           // submission preparation has reserved this operation
	op          Operation
}

func (s *sendOp) Retention() (RequestID, int64, bool) {
	return s.op.RequestID, s.op.UpdatedAtMs, !s.unpublished && s.op.Done()
}

func (s *sendOp) Published() bool { return !s.unpublished }
func (s *sendOp) Snapshot() Operation {
	out := s.op.clone()
	if s.send != nil {
		out.Targets = s.send.Targets()
	}
	return out
}

// receiveOp is Receive's typed operation record for an inbound transfer.
type receiveOp struct {
	markReceiveDiscard *receive.Route // ordered with installation by Runtime.Lock
	discardReceive     func()         // cancel an in-flight inbound peer receive
	lastProgressEvent  time.Time
	op                 Operation
}

func (r *receiveOp) Retention() (RequestID, int64, bool) {
	return r.op.RequestID, r.op.UpdatedAtMs, r.op.Done()
}

func (r *receiveOp) Published() bool     { return true }
func (r *receiveOp) Snapshot() Operation { return r.op.clone() }

// operationsLocked returns published operations sorted oldest-first.
func (e *Node) operationsLocked(now time.Time) []Operation {
	out := e.ops.List(now)
	slices.SortFunc(out, func(a, b Operation) int {
		return cmp.Or(cmp.Compare(a.CreatedAtMs, b.CreatedAtMs), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func operationLimit() *fault.Error {
	return fault.Retryable(fault.New(fault.ResourceExhausted, "too many operations in progress"))
}

func (e *Node) reservePairingLocked(req RequestID, hash [sha256.Size]byte, phase Phase) (*pairingOp, bool, *fault.Error) {
	now := time.Now()
	key := operations.Key{Kind: string(OperationPairing), Digest: hash}
	entry, id, err := e.ops.Match(req, key, now)
	if err != nil {
		return nil, false, err
	}
	if entry != nil || id != "" {
		existing, _ := e.ops.Lookup(id).(*pairingOp)
		return existing, true, nil
	}
	ms := now.UnixMilli()
	p := &pairingOp{op: Operation{
		ID: e.ops.NextID(), RequestID: req, Kind: OperationPairing,
		CreatedAtMs: ms, UpdatedAtMs: ms, Phase: phase,
	}}
	if !e.ops.Reserve(p.op.ID, p) {
		return nil, false, operationLimit()
	}
	e.ops.BindOperation(req, key, p.op.ID)
	e.operationIDChangedLocked(p.op.ID)
	return p, false, nil
}

func (e *Node) reserveSendLocked(req RequestID, prepared bool) (*sendOp, *fault.Error) {
	now := time.Now()
	ms := now.UnixMilli()
	if !prepared {
		key := operations.Key{Kind: string(OperationSend), Digest: sha256.Sum256([]byte(req))}
		entry, id, err := e.ops.Match(req, key, now)
		if err != nil {
			return nil, err
		}
		if entry != nil || id != "" {
			return nil, fault.New(fault.Conflict, "the send operation already exists")
		}
		o := &sendOp{
			send: &delivery.Task{},
			op: Operation{
				ID: e.ops.NextID(), RequestID: req, Kind: OperationSend,
				CreatedAtMs: ms, UpdatedAtMs: ms, Phase: PhaseQueued,
			},
		}
		if !e.ops.Reserve(o.op.ID, o) {
			return nil, operationLimit()
		}
		e.ops.BindOperation(req, key, o.op.ID)
		e.operationIDChangedLocked(o.op.ID)
		return o, nil
	}
	o := &sendOp{
		send:        &delivery.Task{},
		unpublished: true,
		op: Operation{
			ID: e.ops.NextID(), RequestID: req, Kind: OperationSend,
			CreatedAtMs: ms, UpdatedAtMs: ms, Phase: PhaseQueued,
		},
	}
	if !e.ops.Reserve(o.op.ID, o) {
		return nil, operationLimit()
	}
	o.send.Cancel = e.ops.Result(req).cancel
	return o, nil
}

func (e *Node) operationIDChangedLocked(id OperationID) {
	e.commitObjsLocked([]ObjectRef{{Type: "operation", ID: string(id)}}, EventOperations)
}

func (e *Node) sendChangedLocked(o *sendOp) {
	if !o.unpublished {
		e.operationIDChangedLocked(o.op.ID)
	}
}

func (e *Node) lookupSendLocked(id OperationID) *sendOp {
	o, _ := e.ops.Lookup(id).(*sendOp)
	return o
}

func (e *Node) lookupReceiveLocked(id OperationID) *receiveOp {
	o, _ := e.ops.Lookup(id).(*receiveOp)
	return o
}

// startReceiveOp registers an in-memory receive operation for an admitted peer
// transfer. If the operations table is full of unfinished operations, it returns
// an empty ID so the receive still succeeds without blocking sync.
func (e *Node) startReceiveOp(recv ReceiveOperation, discard func()) OperationID {
	return e.startReceiveRoute(recv, nil, discard)
}

// Publish the route and its cancellation together, before the first event.
func (e *Node) startReceiveRoute(recv ReceiveOperation, route *receive.Route, discard func()) OperationID {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	ms := time.Now().UnixMilli()
	o := &receiveOp{
		markReceiveDiscard: route,
		discardReceive:     discard,
		op: Operation{
			ID: e.ops.NextID(), Kind: OperationReceive,
			CreatedAtMs: ms, UpdatedAtMs: ms, Phase: PhaseReceiving,
			Receive: &recv,
		},
	}
	if !e.ops.Reserve(o.op.ID, o) {
		return ""
	}
	e.operationIDChangedLocked(o.op.ID)
	return o.op.ID
}

// updateReceiveProgress updates received bytes for an active inbound transfer
// and coalesces EventOperations notifications to avoid event buffer pressure.
func (e *Node) updateReceiveProgress(id OperationID, bytesReceived int64, partIndex int) {
	if id == "" {
		return
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	o := e.lookupReceiveLocked(id)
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
		e.operationIDChangedLocked(o.op.ID)
	}
}

// finishReceiveOp transitions a receive operation to its terminal state.
func (e *Node) finishReceiveOp(id OperationID, state ReceiveState, cause error) {
	if id == "" {
		return
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	o := e.lookupReceiveLocked(id)
	if o == nil || o.op.Receive == nil || o.op.Receive.State != ReceiveReceiving {
		return
	}
	e.finishReceiveLocked(o, state, cause)
}

func (e *Node) finishReceiveLocked(o *receiveOp, state ReceiveState, cause error) {
	o.markReceiveDiscard, o.discardReceive = nil, nil
	o.op.Receive.State = state
	o.op.Phase = PhaseCompleted
	if state == ReceiveCommitted && o.op.Receive.Progress.TotalBytes > 0 {
		o.op.Receive.Progress.BytesReceived = o.op.Receive.Progress.TotalBytes
	}
	if state == ReceiveFailed && cause != nil {
		if ee, ok := errors.AsType[*fault.Error](cause); ok {
			o.op.Error = cloneError(ee)
		} else {
			o.op.Error = fault.New(fault.Unavailable, "receive failed")
		}
	}
	o.op.UpdatedAtMs = time.Now().UnixMilli()
	e.operationIDChangedLocked(o.op.ID)
}

// DiscardReceive cancels an in-flight inbound peer receive operation. The
// receiver immediately stops writing to disk, deletes unpublished staging files,
// releases reservations, and returns outcome=discarded to the backend so the
// session stays synchronized and notifies the sender with clip_ack(discarded).
func (e *Node) DiscardReceive(ctx context.Context, id OperationID) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	e.lifetime.Lock()
	rec := e.ops.Retained(id, time.Now())
	if rec == nil {
		foreign := e.ops.Foreign(id)
		e.lifetime.Unlock()
		if foreign {
			return fault.New(fault.ResourceExpired, "the operation belongs to an earlier instance")
		}
		return fault.New(fault.NotFound, "no such operation (it may have expired)")
	}
	o, ok := rec.(*receiveOp)
	if !ok || o.op.Receive == nil {
		e.lifetime.Unlock()
		return fault.New(fault.InvalidArgument, "operation is not a receive transfer")
	}
	switch o.op.Receive.State {
	case ReceiveDiscarded:
		e.lifetime.Unlock()
		return nil
	case ReceiveCommitted, ReceiveFailed:
		e.lifetime.Unlock()
		return fault.New(fault.Conflict, "receive operation already finished")
	}
	if o.markReceiveDiscard != nil && !o.markReceiveDiscard.Discard() {
		e.lifetime.Unlock()
		return fault.New(fault.Conflict, "delivery already committed")
	}
	fn := o.discardReceive
	e.finishReceiveLocked(o, ReceiveDiscarded, nil)
	e.lifetime.Unlock()
	if fn != nil {
		fn()
	}
	return nil
}

// Runtime returns the Runtime owner handle for direct SDK wiring.
func (e *Node) Runtime() *lifecycle.Lifetime[Lifecycle, RuntimeState] {
	if e == nil {
		return nil
	}
	return e.lifetime
}

// Events returns the Events owner handle for direct SDK wiring.
func (e *Node) Events() *eventsStream {
	if e == nil {
		return nil
	}
	return &e.events
}

// Observability returns the Observability owner handle for direct SDK wiring.
func (e *Node) Observability() *observability.Service {
	if e == nil {
		return nil
	}
	return e.obs
}

// Content returns the Content owner handle for direct SDK wiring.
func (e *Node) Content() *content.Store {
	if e == nil {
		return nil
	}
	return e.cs
}

// History returns the History owner handle for direct SDK wiring.
func (e *Node) History() *history.Records {
	if e == nil {
		return nil
	}
	return e.hist
}

// Devices returns the Devices owner handle for direct SDK wiring.
func (e *Node) Devices() *devices.Service {
	if e == nil {
		return nil
	}
	return e.dev
}

// Offers returns Devices' pairing offer owner for direct SDK wiring.
func (e *Node) Offers() *devices.Offers {
	if e == nil {
		return nil
	}
	return e.offers
}

// GetOperationLocked reads a retained operation from the passive index.
func (e *Node) GetOperationLocked(id OperationID, now time.Time) (Operation, *fault.Error) {
	return e.ops.Get(id, now)
}

// ListOperationsLocked returns retained operations newest-first from the passive index.
func (e *Node) ListOperationsLocked(now time.Time) []Operation {
	list := e.operationsLocked(now)
	slices.Reverse(list)
	return list
}

// StateSnapshotLocked captures a consistent State snapshot under Runtime.Lock.
func (e *Node) StateSnapshotLocked() (State, error) {
	st, err := e.stateLocked()
	if err != nil {
		return State{}, err
	}
	return st, nil
}

// DataDir returns the configured data directory for direct SDK wiring.
func (e *Node) DataDir() string { return e.opts.DataDir }

// EvictHistory reclaims history space for Content allocations.
func (e *Node) EvictHistory(need int64) bool { return e.evictHistory(need) }

// EnricherPriority returns the active enricher ordering map for annotation queries.
func (e *Node) EnricherPriority() map[ids.Plugin]int {
	_, active := e.pluginSnapshot()
	return active.EnricherPriority()
}
