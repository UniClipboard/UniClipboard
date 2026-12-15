package operations

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

func Final(t api.TargetState) bool {
	return t == api.TargetSent || t == api.TargetDiscarded || t == api.TargetFailed || t == api.TargetSuperseded || t == api.TargetInterrupted
}

// BackendSubmissionResult is one backend's decision for a commit.
type BackendSubmissionResult struct {
	BackendID   api.PluginID           `json:"backend_id"`
	Disposition api.BackendDisposition `json:"disposition"`
	Error       *fault.Error           `json:"error,omitempty"`
}

// TargetStatus is the progress towards one device.
type TargetStatus struct {
	BackendID      api.PluginID          `json:"backend_id,omitempty"`
	TargetKind     api.SyncTargetKind    `json:"target_kind,omitempty"`
	TargetID       string                `json:"target_id,omitempty"`
	PeerID         api.DeviceID          `json:"peer_id,omitempty"`
	State          api.TargetState       `json:"state"`
	TransportRoute api.TransportRoute    `json:"transport_route,omitempty"`
	ReceiptStage   api.ReceiptStage      `json:"receipt_stage,omitempty"`
	Progress       *api.TransferProgress `json:"progress,omitempty"`
	Error          *fault.Error          `json:"error,omitempty"`
}

// Operation tracks an asynchronous request. It never contains the code or the
// address that started it.
type Operation struct {
	ID          api.OperationID       `json:"id"`
	RequestID   api.RequestID         `json:"request_id"`
	Kind        api.OperationKind     `json:"kind"`
	HistoryID   api.HistoryID         `json:"history_id,omitempty"`
	CreatedAtMs int64                 `json:"created_at_ms"`
	UpdatedAtMs int64                 `json:"updated_at_ms"`
	Phase       api.Phase             `json:"phase"`
	Pairing     *api.PairingResult    `json:"pairing,omitempty"`
	Error       *fault.Error          `json:"error,omitempty"`
	Targets     []TargetStatus        `json:"targets,omitempty"`
	Outcome     api.Outcome           `json:"outcome,omitempty"`
	Receive     *api.ReceiveOperation `json:"receive,omitempty"`
}

// Done reports whether the operation reached a final phase.
func (o Operation) Done() bool {
	return o.Phase == api.PhaseSucceeded || o.Phase == api.PhaseFailed || o.Phase == api.PhaseCompleted
}

// Clone returns a deep copy of o.
func (o Operation) Clone() Operation {
	if o.Pairing != nil {
		p := *o.Pairing
		o.Pairing = &p
	}
	if o.Error != nil {
		e := *o.Error
		o.Error = &e
	}
	if o.Targets != nil {
		ts := make([]TargetStatus, len(o.Targets))
		for i, t := range o.Targets {
			if t.Progress != nil {
				p := *t.Progress
				t.Progress = &p
			}
			if t.Error != nil {
				e := *t.Error
				t.Error = &e
			}
			ts[i] = t
		}
		o.Targets = ts
	}
	if o.Receive != nil {
		r := *o.Receive
		o.Receive = &r
	}
	return o
}

const (
	OriginAutomatic api.Origin = "automatic"
)

// SubmissionResult is a snapshot without content.
type SubmissionResult struct {
	Stage           string                    `json:"stage,omitempty"`
	RequestID       api.RequestID             `json:"request_id"`
	Phase           api.SubmissionPhase       `json:"phase"`
	ItemID          api.ItemID                `json:"item_id"`
	HistoryID       api.HistoryID             `json:"history_id,omitempty"`
	SyncDisposition api.SyncDisposition       `json:"sync_disposition,omitempty"`
	OperationID     api.OperationID           `json:"operation_id,omitempty"`
	BackendResults  []BackendSubmissionResult `json:"backend_results,omitempty"`
	SyncError       *fault.Error              `json:"sync_error,omitempty"`
	Error           *fault.Error              `json:"error,omitempty"`
}

// Clone returns a deep copy of r.
func (r SubmissionResult) Clone() SubmissionResult {
	if r.BackendResults != nil {
		br := make([]BackendSubmissionResult, len(r.BackendResults))
		for i, b := range r.BackendResults {
			if b.Error != nil {
				e := *b.Error
				b.Error = &e
			}
			br[i] = b
		}
		r.BackendResults = br
	}
	if r.SyncError != nil {
		e := *r.SyncError
		r.SyncError = &e
	}
	if r.Error != nil {
		e := *r.Error
		r.Error = &e
	}
	return r
}

// CloneEffect returns a deep copy of e.
func CloneEffect(e *api.ActionEffect) *api.ActionEffect {
	if e == nil {
		return nil
	}
	cp := *e
	if e.Export != nil {
		ex := *e.Export
		cp.Export = &ex
	}
	return &cp
}

// SubmissionEntry retains an in-flight or completed submission result.
type SubmissionEntry struct {
	SubmissionResult
	Done      chan struct{}
	Cancel    context.CancelFunc
	Effect    *api.ActionEffect
	LocalOnly bool
}

// RequestIndex is the concrete passive request/operation lookup table shared
// across domains under Runtime's publication lock.
type RequestIndex = Index[api.RequestID, api.OperationID, SubmissionEntry, Operation]

func cloneFault(err *fault.Error) *fault.Error {
	if err == nil {
		return nil
	}
	cp := *err
	return &cp
}

// Snapshot returns an immutable copy of the retained submission result.
func (s *SubmissionEntry) Snapshot() SubmissionResult {
	r := s.SubmissionResult
	r.Error, r.SyncError = cloneFault(r.Error), cloneFault(r.SyncError)
	r.BackendResults = slices.Clone(r.BackendResults)
	for i := range r.BackendResults {
		r.BackendResults[i].Error = cloneFault(r.BackendResults[i].Error)
	}
	return r
}

// LegacyErr maps a committed result back to the SubmitContent error contract.
func (s *SubmissionEntry) LegacyErr() *fault.Error {
	switch {
	case s.Error != nil:
		return cloneFault(s.Error)
	case s.SyncDisposition == api.SyncQueued || s.SyncDisposition == "":
		return nil
	case s.SyncDisposition == api.SyncNoTargets:
		return fault.New(api.CodeNoTargets, "no paired device is connected")
	case s.SyncDisposition == api.SyncFailed:
		return cloneFault(s.SyncError)
	}
	return fault.New(api.CodeSyncDisabled, "sync is disabled for this content")
}

// Wait blocks until the submission completes or ctx ends.
func (s *SubmissionEntry) Wait(ctx context.Context) *fault.Error {
	select {
	case <-s.Done:
		return nil
	case <-ctx.Done():
		return fault.Context(ctx.Err())
	}
}

// WaitResult waits for completion and returns a snapshot plus any commit error.
func (s *SubmissionEntry) WaitResult(ctx context.Context) (SubmissionResult, error) {
	if err := s.Wait(ctx); err != nil {
		return SubmissionResult{}, err
	}
	r := s.Snapshot()
	if r.Error != nil {
		return r, cloneFault(r.Error)
	}
	return r, nil
}

// CatchupClipboard captures local clipboard epoch/sequence and receive
// generation for reconnect catch-up deferral checks.
type CatchupClipboard struct {
	Epoch             string
	Sequence          uint64
	ReceiveGeneration uint64
}

// ListOperationsOldest returns retained published operations sorted oldest-first.
func ListOperationsOldest(idx *RequestIndex, now time.Time) []Operation {
	out := idx.List(now)
	slices.SortFunc(out, func(a, b Operation) int {
		return cmp.Or(cmp.Compare(a.CreatedAtMs, b.CreatedAtMs), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// ListOperationsNewest returns retained published operations sorted newest-first.
func ListOperationsNewest(idx *RequestIndex, now time.Time) []Operation {
	out := ListOperationsOldest(idx, now)
	slices.Reverse(out)
	return out
}
