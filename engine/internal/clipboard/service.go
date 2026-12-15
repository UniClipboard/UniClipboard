package clipboard

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/internal/store"
)

// RestoreSyncResult separates a successful local restore from network work.
type RestoreSyncResult struct {
	LocalApplied    bool                `json:"local_applied"`
	SyncDisposition api.SyncDisposition `json:"sync_disposition"`
	OperationID     api.OperationID     `json:"operation_id,omitempty"`
	SyncError       *fault.Error        `json:"sync_error,omitempty"`
}

// AppliedReceipt is the narrow handle Receive hands to Clipboard for one
// received item being applied to the system clipboard.
type AppliedReceipt struct {
	ID           api.ReceiptID
	Content      *content.Object
	Backend      api.PluginID
	PeerID       api.DeviceID
	ChannelID    string
	SendSeq      uint64
	HistoryID    api.HistoryID
	AuditGen     int64
	AuditTraceID string
	TraceCtx     context.Context
	SetState     func(api.ApplyState) // called under Runtime.Lock
	Opaque       any                  // identity pointer for inbox pinning
}

// ReceiptSource is the narrow Layer-7 Receive port needed by Clipboard.
type ReceiptSource interface {
	ReceiptForApplyLocked(req api.ApplyRequest) (*AppliedReceipt, *fault.Error)
	ScheduleInbox()
	DeferCatchupApplicationsLocked()
}

// ApplyDetails holds host-local receipt and instrumentation references for one write.
type ApplyDetails struct {
	ContentID          api.ContentID
	Receipt            *AppliedReceipt
	Started            time.Time
	Kind               api.DiagnosticContentKind
	DiagnosticRecorded bool
	TraceEnd           func(api.TraceSpanFinish)
	UserRestore        bool
	SourceKind         string
	AuditTraceID       string
	AuditAttemptID     string
}

// Service owns clipboard observation state, apply-slot serialization, echo
// suppression, and history restore sync authorization.
type Service struct {
	instance ids.Instance
	rt       *lifecycle.Lifetime
	ev       *events.Stream
	pol      *policy.Store
	st       *store.Store
	cs       *content.Store
	hist     *history.Records
	sub      *submission.Service
	obs      *observability.Service
	log      *slog.Logger
	receipts ReceiptSource

	state State
}

// ServiceConfig wires dependencies for clipboard.Service.
type ServiceConfig struct {
	Instance   ids.Instance
	Runtime    *lifecycle.Lifetime
	Events     *events.Stream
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
func (s *Service) State() *State { return &s.state }

func (s *Service) CurrentWrite() *Write               { return s.state.Current() }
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
func (s *Service) ActiveApplyLocked() *api.ActiveApply {
	t := s.state.Current()
	if t == nil {
		return nil
	}
	if r := t.Host.Receipt; r != nil {
		return &api.ActiveApply{Kind: api.ApplyKindReceived, ContentID: t.Host.ContentID, ReceiptID: r.ID}
	}
	return &api.ActiveApply{Kind: api.ApplyKindHistory, ContentID: t.Host.ContentID, HistoryID: api.HistoryID(t.HistoryID)}
}

// ObserveClipboard tells the engine what the host's clipboard holds.
func (s *Service) ObserveClipboard(ctx context.Context, o api.Observation) (api.ObservationResult, error) {
	defer s.EmitCancelledApply(ctx)
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return api.ObservationResult{}, gerr
	}
	defer release()
	if err := validateObservation(o); err != nil {
		return api.ObservationResult{}, err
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
		return api.ObservationResult{}, err
	}
	if admission.Diagnostic != "" {
		s.obs.Diagnostic(ctx, api.DiagnosticRecord{
			Stage: "observe", Result: api.DiagnosticResult(admission.Diagnostic),
			Backend: "none", ContentKind: "unknown",
		})
	}
	result, waitErr := admission.Wait(ctx)
	return api.ObservationResult{
		Disposition: result.Disposition, OperationID: api.OperationID(result.OperationID), HistoryID: api.HistoryID(result.HistoryID),
	}, waitErr
}

func (s *Service) admitObservationLocked(ctx context.Context, o api.Observation) (Admission, *fault.Error) {
	replay, err := s.state.Check(o, s.rt.Phase() == api.LifecycleRunning, s.rt.Mode() == api.RuntimeSuspended)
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

func (s *Service) startObservationLocked(ctx context.Context, o api.Observation, c *content.Object, record *Record) *fault.Error {
	req := submission.SubmitRequest{
		RequestID:     api.RequestID("obs:" + string(s.instance) + ":" + o.Epoch + ":" + strconv.FormatUint(o.Sequence, 10)),
		LeaseID:       o.LeaseID,
		Origin:        api.OriginClipboard,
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
