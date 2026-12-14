package operations

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// OperationKind is what an operation does.
type OperationKind string

const (
	OperationPairing OperationKind = "pairing"
	OperationSend    OperationKind = "send"
	OperationReceive OperationKind = "receive"
)

// Phase is how far an operation is.
type Phase string

const (
	PhaseResolving   Phase = "resolving"
	PhaseConnecting  Phase = "connecting"
	PhaseHandshaking Phase = "handshaking"
	PhaseSucceeded   Phase = "succeeded"
	PhaseFailed      Phase = "failed"
	PhaseQueued      Phase = "queued"
	PhaseSending     Phase = "sending"
	PhaseReceiving   Phase = "receiving"
	PhaseCompleted   Phase = "completed"
)

// PairingResult is the outcome of a successful pairing operation.
type PairingResult struct {
	PeerID                 ids.Device `json:"peer_id"`
	Fingerprint            string     `json:"fingerprint"`
	AwaitingLocalApproval  bool       `json:"awaiting_local_approval"`
	AwaitingRemoteApproval bool       `json:"awaiting_remote_approval"`
}

// TargetState is how far content got towards one device.
type TargetState string

const (
	TargetQueued      TargetState = "queued"
	TargetSending     TargetState = "sending"
	TargetSent        TargetState = "sent"
	TargetDiscarded   TargetState = "discarded"
	TargetFailed      TargetState = "failed"
	TargetSuperseded  TargetState = "superseded"
	TargetInterrupted TargetState = "interrupted"
)

func (t TargetState) Final() bool {
	return t == TargetSent || t == TargetDiscarded || t == TargetFailed || t == TargetSuperseded || t == TargetInterrupted
}

// ReceiptStage records the highest verified delivery stage for one target.
type ReceiptStage string

const (
	ReceiptStageLocalWritten    ReceiptStage = rpc.ReceiptLocalWritten
	ReceiptStageRelayStored     ReceiptStage = "relay_stored"
	ReceiptStageRemoteReceived  ReceiptStage = rpc.ReceiptRemoteReceived
	ReceiptStageRemoteDiscarded ReceiptStage = rpc.ReceiptRemoteDiscarded
)

// TransportRoute identifies which transport path carried a target transfer.
type TransportRoute string

const (
	RouteP2P       TransportRoute = "p2p"
	RouteRelay     TransportRoute = "relay"
	RouteHybrid    TransportRoute = "hybrid"
	RouteLANDirect TransportRoute = "lan_direct"
)

// TransferProgress is the in-memory byte/part progress of one target transfer.
type TransferProgress struct {
	BytesSent  int64 `json:"bytes_sent"`
	TotalBytes int64 `json:"total_bytes"`
	PartIndex  int   `json:"part_index,omitempty"`
	PartCount  int   `json:"part_count,omitempty"`
}

// SyncTargetKind classifies a sync destination.
type SyncTargetKind string

const (
	TargetDevice     SyncTargetKind = "device"
	TargetRepository SyncTargetKind = "repository"
	TargetGroup      SyncTargetKind = "group"
)

// BackendDisposition is one backend's disposition for a commit.
type BackendDisposition string

const (
	BackendNotRequested     BackendDisposition = "not_requested"
	BackendDisabled         BackendDisposition = "disabled"
	BackendPolicyFiltered   BackendDisposition = "policy_filtered"
	BackendAutoFileTooLarge BackendDisposition = "auto_file_too_large"
	BackendNoTargets        BackendDisposition = "no_targets"
	BackendQueued           BackendDisposition = "queued"
	BackendFailed           BackendDisposition = "failed"
)

// BackendSubmissionResult is one backend's decision for a commit.
type BackendSubmissionResult struct {
	BackendID   ids.Plugin         `json:"backend_id"`
	Disposition BackendDisposition `json:"disposition"`
	Error       *fault.Error       `json:"error,omitempty"`
}

// TargetStatus is the progress towards one device.
type TargetStatus struct {
	BackendID      ids.Plugin        `json:"backend_id,omitempty"`
	TargetKind     SyncTargetKind    `json:"target_kind,omitempty"`
	TargetID       string            `json:"target_id,omitempty"`
	PeerID         ids.Device        `json:"peer_id,omitempty"`
	State          TargetState       `json:"state"`
	TransportRoute TransportRoute    `json:"transport_route,omitempty"`
	ReceiptStage   ReceiptStage      `json:"receipt_stage,omitempty"`
	Progress       *TransferProgress `json:"progress,omitempty"`
	Error          *fault.Error      `json:"error,omitempty"`
}

// Outcome summarizes a finished send.
type Outcome string

const (
	OutcomeSuccess    Outcome = "success"
	OutcomePartial    Outcome = "partial"
	OutcomeFailed     Outcome = "failed"
	OutcomeSuperseded Outcome = "superseded"
)

// ReceiveState is the lifecycle state of an inbound transfer operation.
type ReceiveState string

const (
	ReceiveReceiving ReceiveState = "receiving"
	ReceiveCommitted ReceiveState = "committed"
	ReceiveDiscarded ReceiveState = "discarded"
	ReceiveFailed    ReceiveState = "failed"
)

// ReceiveProgress is the in-memory byte/part progress of one inbound transfer.
type ReceiveProgress struct {
	BytesReceived int64 `json:"bytes_received"`
	TotalBytes    int64 `json:"total_bytes"`
	PartIndex     int   `json:"part_index,omitempty"`
	PartCount     int   `json:"part_count,omitempty"`
}

// ReceiveOperation tracks an in-flight or recently completed inbound peer transfer.
type ReceiveOperation struct {
	BackendID      ids.Plugin      `json:"backend_id"`
	PeerID         ids.Device      `json:"peer_id"`
	State          ReceiveState    `json:"state"`
	ContentKind    string          `json:"content_kind,omitempty"`
	FileCount      int             `json:"file_count,omitempty"`
	TransportRoute TransportRoute  `json:"transport_route,omitempty"`
	Progress       ReceiveProgress `json:"progress"`
}

// Operation tracks an asynchronous request. It never contains the code or the
// address that started it.
type Operation struct {
	ID          ids.Operation     `json:"id"`
	RequestID   ids.Request       `json:"request_id"`
	Kind        OperationKind     `json:"kind"`
	HistoryID   ids.History       `json:"history_id,omitempty"`
	CreatedAtMs int64             `json:"created_at_ms"`
	UpdatedAtMs int64             `json:"updated_at_ms"`
	Phase       Phase             `json:"phase"`
	Pairing     *PairingResult    `json:"pairing,omitempty"`
	Error       *fault.Error      `json:"error,omitempty"`
	Targets     []TargetStatus    `json:"targets,omitempty"`
	Outcome     Outcome           `json:"outcome,omitempty"`
	Receive     *ReceiveOperation `json:"receive,omitempty"`
}

// Done reports whether the operation reached a final phase.
func (o Operation) Done() bool {
	return o.Phase == PhaseSucceeded || o.Phase == PhaseFailed || o.Phase == PhaseCompleted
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

// Origin says where submitted content came from.
type Origin string

const (
	OriginExplicit  Origin = "explicit"
	OriginClipboard Origin = "clipboard"
	OriginAutomatic Origin = "automatic"
)

type SubmissionPhase string

const (
	SubmissionProcessing SubmissionPhase = "processing"
	SubmissionCommitted  SubmissionPhase = "committed"
	SubmissionFailed     SubmissionPhase = "failed"
)

// SyncDisposition is the sync decision taken at commit.
type SyncDisposition string

const (
	SyncNotRequested SyncDisposition = "not_requested"
	SyncDisabled     SyncDisposition = "disabled"
	SyncPolicyFilter SyncDisposition = "policy_filtered"
	SyncNoTargets    SyncDisposition = "no_targets"
	SyncNoBackend    SyncDisposition = "no_backend"
	SyncQueued       SyncDisposition = "queued"
	SyncFailed       SyncDisposition = "failed"
)

// SubmissionResult is a snapshot without content.
type SubmissionResult struct {
	Stage           string                    `json:"stage,omitempty"`
	RequestID       ids.Request               `json:"request_id"`
	Phase           SubmissionPhase           `json:"phase"`
	ItemID          ids.Item                  `json:"item_id"`
	HistoryID       ids.History               `json:"history_id,omitempty"`
	SyncDisposition SyncDisposition           `json:"sync_disposition,omitempty"`
	OperationID     ids.Operation             `json:"operation_id,omitempty"`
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

// ActionExportFile describes a validated host-owned file export intent for one
// source history part (effect="export_file").
type ActionExportFile struct {
	HistoryID     ids.History `json:"history_id"`
	PartIndex     int         `json:"part_index"`
	SuggestedName string      `json:"suggested_name"`
	MIME          string      `json:"mime"`
}

// ActionEffect carries a bounded non-history result returned by RunAction.
type ActionEffect struct {
	Kind   string            `json:"kind"`
	URL    string            `json:"url,omitempty"`
	Notice string            `json:"notice,omitempty"`
	Export *ActionExportFile `json:"export,omitempty"`
}

// Clone returns a deep copy of e.
func (e *ActionEffect) Clone() *ActionEffect {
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
	Effect    *ActionEffect
	LocalOnly bool
}

// RequestIndex is the concrete passive request/operation lookup table shared
// across domains under Runtime's publication lock.
type RequestIndex = Index[ids.Request, ids.Operation, SubmissionEntry, Operation]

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
	case s.SyncDisposition == SyncQueued || s.SyncDisposition == "":
		return nil
	case s.SyncDisposition == SyncNoTargets:
		return fault.New(fault.NoTargets, "no paired device is connected")
	case s.SyncDisposition == SyncFailed:
		return cloneFault(s.SyncError)
	}
	return fault.New(fault.SyncDisabled, "sync is disabled for this content")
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

// WritebackGuard names the observation a future automatic writeback is bound to.
type WritebackGuard struct {
	Epoch    string
	Sequence uint64
}

// ApplyKind says what an ActiveApply writes.
type ApplyKind string

const (
	ApplyKindReceived ApplyKind = "received"
	ApplyKindHistory  ApplyKind = "history"
)

// DeliveryMode describes how the receiver first admitted a delivery.
type DeliveryMode string

const (
	DeliveryLive    DeliveryMode = "live"
	DeliveryCatchup DeliveryMode = "catchup"
)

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
