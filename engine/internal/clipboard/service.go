package clipboard

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/internal/store"
)

// ObservationResult is the answer to an observation.
type ObservationResult struct {
	Disposition Disposition
	OperationID ids.Operation
	HistoryID   ids.History `json:",omitempty"`
}

// ApplyRequest asks to put received content to use.
type ApplyRequest struct {
	ReceiptID        ids.Receipt
	ExpectedEpoch    string
	ExpectedSequence uint64
	Automatic        bool
}

// ApplyHistoryRequest names a stored history record to write to the clipboard.
type ApplyHistoryRequest struct {
	UserRestore      bool
	HistoryID        ids.History
	ExpectedEpoch    string
	ExpectedSequence uint64
}

// ApplyTicket entitles the host to write the content.
type ApplyTicket struct {
	Token     ApplyToken
	ContentID content.ID
	LeaseID   content.LeaseID
}

// ActiveApply reports the in-flight clipboard application in State snapshots.
type ActiveApply struct {
	Kind      operations.ApplyKind `json:"kind"`
	ContentID content.ID           `json:"content_id"`
	ReceiptID ids.Receipt          `json:"receipt_id,omitempty"`
	HistoryID ids.History          `json:"history_id,omitempty"`
}

// RestoreSyncResult separates a successful local restore from network work.
type RestoreSyncResult struct {
	LocalApplied    bool                       `json:"local_applied"`
	SyncDisposition operations.SyncDisposition `json:"sync_disposition"`
	OperationID     ids.Operation              `json:"operation_id,omitempty"`
	SyncError       *fault.Error               `json:"sync_error,omitempty"`
}

// AppliedReceipt is the narrow handle Receive hands to Clipboard for one
// received item being applied to the system clipboard.
type AppliedReceipt struct {
	ID           ids.Receipt
	Content      *content.Object
	Backend      ids.Plugin
	PeerID       ids.Device
	ChannelID    string
	SendSeq      uint64
	HistoryID    ids.History
	AuditGen     int64
	AuditTraceID string
	TraceCtx     context.Context
	SetState     func(ApplyState) // called under Runtime.Lock
	Opaque       any              // identity pointer for inbox pinning
}

// ReceiptSource is the narrow Layer-7 Receive port needed by Clipboard.
type ReceiptSource interface {
	ReceiptForApplyLocked(req ApplyRequest) (*AppliedReceipt, *fault.Error)
	ScheduleInbox()
	DeferCatchupApplicationsLocked()
}

// ApplyDetails holds host-local receipt and instrumentation references for one write.
type ApplyDetails struct {
	ContentID          content.ID
	Receipt            *AppliedReceipt
	Started            time.Time
	Kind               observability.DiagnosticContentKind
	DiagnosticRecorded bool
	TraceEnd           func(observability.TraceSpanFinish)
	UserRestore        bool
	SourceKind         string
	AuditTraceID       string
	AuditAttemptID     string
}

type applyTicket = Write[ApplyDetails]

// Service owns clipboard observation state, apply-slot serialization, echo
// suppression, and history restore sync authorization.
type Service struct {
	instance ids.Instance
	rt       *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	ev       *events.Stream[events.Kind, events.ObjectRef]
	pol      *policy.Store
	st       *store.Store
	cs       *content.Store
	hist     *history.Records
	sub      *submission.Service
	obs      *observability.Service
	log      *slog.Logger
	receipts ReceiptSource

	state State[content.LeaseID, ApplyDetails]
}

// ServiceConfig wires dependencies for clipboard.Service.
type ServiceConfig struct {
	Instance   ids.Instance
	Runtime    *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	Events     *events.Stream[events.Kind, events.ObjectRef]
	Policy     *policy.Store
	Store      *store.Store
	Content    *content.Store
	History    *history.Records
	Submission *submission.Service
	Obs        *observability.Service
	Logger     *slog.Logger
	Receipts   ReceiptSource
}

func NewService(cfg ServiceConfig) *Service {
	return &Service{
		instance: cfg.Instance,
		rt:       cfg.Runtime,
		ev:       cfg.Events,
		pol:      cfg.Policy,
		st:       cfg.Store,
		cs:       cfg.Content,
		hist:     cfg.History,
		sub:      cfg.Submission,
		obs:      cfg.Obs,
		log:      cfg.Logger,
		receipts: cfg.Receipts,
	}
}

func (s *Service) SetReceipts(r ReceiptSource) { s.receipts = r }

// State returns the underlying clipboard state machine (for tests).
func (s *Service) State() *State[content.LeaseID, ApplyDetails] { return &s.state }

// AdmitObservationLocked admits an observation while caller holds State().Serial and Runtime.Lock.
func (s *Service) AdmitObservationLocked(ctx context.Context, o Observation[content.LeaseID]) (Admission, *fault.Error) {
	return s.admitObservationLocked(ctx, o)
}
func (s *Service) CurrentWrite() *Write[ApplyDetails] { return s.state.Current() }
func (s *Service) CheckpointLocked() (string, uint64) { return s.state.Checkpoint() }
func (s *Service) ForgetPeerLocked(peer string)       { s.state.ForgetPeer(peer) }
func (s *Service) ResetEchoesLocked()                 { s.state.ResetEchoes() }
func (s *Service) ResetObservationsLocked()           { s.state.ResetObservations() }
func (s *Service) RememberEchoLocked(r Receipt, now time.Time) {
	s.state.Remember(r, now)
}
func (s *Service) AppliedAfterLocked(peer string, seq uint64) bool {
	return s.state.AppliedAfter(peer, seq)
}

// IsPinnedLocked reports whether opaque is the receipt currently being applied.
func (s *Service) IsPinnedLocked(opaque any) bool {
	cur := s.state.Current()
	return cur != nil && !cur.Invalidated() && cur.Host.Receipt != nil && cur.Host.Receipt.Opaque == opaque
}

// ActiveApplyLocked projects the active write for State snapshots.
func (s *Service) ActiveApplyLocked() *ActiveApply {
	t := s.state.Current()
	if t == nil {
		return nil
	}
	if r := t.Host.Receipt; r != nil {
		return &ActiveApply{Kind: operations.ApplyKindReceived, ContentID: t.Host.ContentID, ReceiptID: r.ID}
	}
	return &ActiveApply{Kind: operations.ApplyKindHistory, ContentID: t.Host.ContentID, HistoryID: ids.History(t.HistoryID)}
}

// ObserveClipboard tells the engine what the host's clipboard holds.
func (s *Service) ObserveClipboard(ctx context.Context, o Observation[content.LeaseID]) (ObservationResult, error) {
	defer s.EmitCancelledApply(ctx)
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return ObservationResult{}, gerr
	}
	defer release()
	if err := o.Validate(); err != nil {
		return ObservationResult{}, err
	}
	s.state.Serial.Lock()
	s.rt.Lock()
	admission, err := s.admitObservationLocked(ctx, o)
	if admission.Advanced && s.receipts != nil {
		s.receipts.DeferCatchupApplicationsLocked()
	}
	if admission.ReusedDirectory() {
		_, leaseErr := s.cs.Lookup(o.LeaseID, false)
		admission.Preparing = leaseErr == nil
	}
	s.rt.Unlock()
	s.state.Serial.Unlock()
	if err != nil {
		return ObservationResult{}, err
	}
	if admission.Diagnostic != "" {
		s.obs.Diagnostic(ctx, observability.DiagnosticRecord{
			Stage: "observe", Result: observability.DiagnosticResult(admission.Diagnostic),
			Backend: "none", ContentKind: "unknown",
		})
	}
	result, waitErr := admission.Wait(ctx)
	return ObservationResult{
		Disposition: result.Disposition, OperationID: ids.Operation(result.OperationID), HistoryID: ids.History(result.HistoryID),
	}, waitErr
}

func (s *Service) admitObservationLocked(ctx context.Context, o Observation[content.LeaseID]) (Admission, *fault.Error) {
	replay, err := s.state.Check(o, s.rt.Phase() == lifecycle.Running, s.rt.Mode() == lifecycle.Suspended)
	if err != nil || replay != nil {
		return Admission{Record: replay}, err
	}
	c, err := s.cs.Lookup(o.LeaseID, true)
	if err != nil {
		return Admission{}, err
	}
	if c != nil {
		defer s.cs.Drop(c)
	}
	a, err := s.state.Admit(o, content.Key(c), func(record *Record) *fault.Error {
		return s.startObservationLocked(ctx, o, c, record)
	})
	if a.Invalidated {
		s.publishInvalidationLocked(s.state.Current())
	}
	return a, err
}

func (s *Service) startObservationLocked(ctx context.Context, o Observation[content.LeaseID], c *content.Object, record *Record) *fault.Error {
	req := submission.SubmitRequest{
		RequestID:     ids.Request("obs:" + string(s.instance) + ":" + o.Epoch + ":" + strconv.FormatUint(o.Sequence, 10)),
		LeaseID:       o.LeaseID,
		Origin:        operations.OriginClipboard,
		LocalOnly:     o.LocalOnly,
		UserInitiated: o.UserInitiated,
	}
	entry, err := s.sub.AdmitObservationLocked(submission.Lifetime(ctx, o.CancelOnContext), req)
	if err != nil {
		return err
	}
	if content.DirectoryReference(c) {
		var cancel context.CancelFunc
		if submission.AutomaticDirectory(o.LocalOnly, s.pol.Settings.Sync) {
			cancel = entry.Cancel
		}
		record.PrepareDirectory(cancel)
	}
	// Stop and admission share rt.Lock. Register the waiter before releasing it.
	s.rt.Workers.Go(func() {
		<-entry.Done
		sub := Submission{
			OperationID: string(entry.OperationID), HistoryID: string(entry.HistoryID),
			LocalOnly: entry.LocalOnly, Committed: entry.Error == nil, Failure: entry.LegacyErr(),
		}
		s.rt.Lock()
		s.state.Complete(record, s.rt.Active(), sub)
		s.rt.Unlock()
	})
	return nil
}
