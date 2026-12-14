package usecase

import (
	"cmp"
	"crypto/sha256"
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
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

type requestIndex = operations.RequestIndex

// pairingOp is Devices' typed operation record for a pairing attempt.
// Once settled (PhaseSucceeded or PhaseFailed), its projection is immutable.
type pairingOp struct {
	op Operation
}

func (p *pairingOp) Retention() (RequestID, int64, bool) {
	return p.op.RequestID, p.op.UpdatedAtMs, p.op.Done()
}

func (p *pairingOp) Published() bool     { return true }
func (p *pairingOp) Snapshot() Operation { return p.op.Clone() }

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

type sendOp = delivery.SendOp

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

func (e *Node) operationIDChangedLocked(id OperationID) {
	e.commitObjsLocked([]ObjectRef{{Type: "operation", ID: string(id)}}, EventOperations)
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

// Delivery returns the Delivery owner handle for direct SDK wiring.
func (e *Node) Delivery() *delivery.Service {
	if e == nil {
		return nil
	}
	return e.deliv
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
