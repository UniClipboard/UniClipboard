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
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/syncdiag"
)

// AppliedReceipt is the narrow handle Receive hands to Clipboard for one
// received item being applied to the system clipboard.
type AppliedReceipt struct {
	Relay        syncdiag.RelaySpan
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

// PeerState owns the clipboard checkpoint, echo history and application slot.
// Receive uses it before the host-facing service exists.
type PeerState struct {
	rt    *lifecycle.Lifetime
	pol   *policy.Store
	st    *store.Store
	state State
}

func NewPeerState(rt *lifecycle.Lifetime, pol *policy.Store, st *store.Store) *PeerState {
	return &PeerState{rt: rt, pol: pol, st: st}
}

// Service owns clipboard observation state, apply-slot serialization, echo
// suppression, and history restore sync authorization.
type Service struct {
	*PeerState
	notify   func(string, ...string)
	instance ids.Instance
	ev       *events.Stream
	cs       *content.Store
	hist     *history.Records
	sub      *submission.Service
	obs      *observability.Service
	log      *slog.Logger
	receipts ReceiptSource
}

// ServiceConfig wires dependencies for clipboard.Service.
type ServiceConfig struct {
	Peers      *PeerState
	OnObserver func(string, ...string)
	Instance   ids.Instance
	Events     *events.Stream
	Content    *content.Store
	History    *history.Records
	Submission *submission.Service
	Obs        *observability.Service
	Logger     *slog.Logger
	Receipts   ReceiptSource
}

func NewService(cfg ServiceConfig) *Service {
	return &Service{
		PeerState: cfg.Peers, notify: cfg.OnObserver,
		instance: cfg.Instance,
		ev:       cfg.Events,
		cs:       cfg.Content,
		hist:     cfg.History,
		sub:      cfg.Submission,
		obs:      cfg.Obs,
		log:      cfg.Logger,
		receipts: cfg.Receipts,
	}
}

// State returns the underlying clipboard state machine (for tests).
func (s *Service) State() *State { return &s.state }

func (s *PeerState) CheckpointLocked() (string, uint64) { return s.state.Checkpoint() }
func (s *PeerState) ForgetPeerLocked(peer string)       { s.state.ForgetPeer(peer) }
func (s *Service) ResetEchoesLocked()                   { s.state.ResetEchoes() }

// SuspendLocked retires pending writes and observations before catch-up is deferred.
func (s *Service) SuspendLocked() {
	s.InvalidateApplyLocked(false)
	s.state.ResetObservations()
}

func (s *PeerState) RememberEchoLocked(r Receipt, id api.HistoryID, now time.Time) *Capture {
	r.historyID = id
	return s.state.remember(r, now)
}
func (s *PeerState) AppliedAfterLocked(peer string, seq uint64) bool {
	return s.state.AppliedAfter(peer, seq)
}

// IsPinnedLocked reports whether opaque is the receipt currently being applied.
func (s *PeerState) IsPinnedLocked(opaque any) bool {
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
	var echo, explicitImage bool
	if c != nil && o.UserInitiated {
		for _, p := range c.Parts {
			if p.Desc.MIME == clip.PNG || clip.IsOriginalImage(p.Desc.MIME) || (len(c.Parts) == 1 && p.Desc.Kind == api.PartFile && clip.ImageExtension(p.Desc.Name)) {
				explicitImage = true
				break
			}
		}
	}
	if w := s.state.imageWrite; w != nil && c != nil && w.marker == imageWriteMarker(o.CopyID) && !o.UserInitiated && !o.LocalOnly && o.AppliedToken == "" && o.Mode == api.ObserveChange {
		echo = w.matches(c)
	}
	key := content.ObservationKey(c)
	a, err := s.state.Admit(o, key, echo, explicitImage, func(record *Record) *fault.Error {
		if !o.LocalOnly && s.pol.Settings.Sync.Enabled && s.pol.Settings.Sync.Automatic {
			local := textFingerprint(c)
			if local.valid {
				local.committedAt = time.Now()
				record.local, record.capture = local, &Capture{}
				if !o.UserInitiated {
					if peer := s.matchingPeerLocked(s.state.recent, local, o.CopyID != ""); peer != nil {
						o.LocalOnly = true
						if local.key.plainOnly && !peer.key.plainOnly {
							record.local.historyID = peer.historyID
						}
					}
				}
			} else if o.CopyID != "" && len(s.state.recent) != 0 && (!o.AppleHandoff || o.UserInitiated) {
				// This independent copy retires earlier receipts at admission.
				// Only automatic Handoff needs a staged key before it can claim them.
				record.local.committedAt, record.capture = time.Now(), &Capture{}
			}
		}
		return s.startObservationLocked(ctx, o, c, record)
	})
	if a.Diagnostic == "loop_prevented" {
		s.obs.RecordClipboardEcho(c)
	}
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
	if o.AppleHandoff {
		req.Handoff = &submission.Handoff{Duplicate: o.LocalOnly && !record.localOnly}
		if !o.LocalOnly && !o.UserInitiated && record.capture == nil && len(s.state.recent) != 0 &&
			s.pol.Settings.Sync.Enabled && s.pol.Settings.Sync.Automatic {
			req.Handoff.MatchBinary = s.handoffMatcher(record)
		}
	}
	if record.local.historyID != "" {
		req.RichEcho = &history.RichEcho{ID: record.local.historyID, Plain: record.local.key.plain}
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
		s.rt.Lock()
		s.state.Complete(record, s.rt.Active(), entry)
		if c := record.capture; c != nil && c.crossed && c.failed && s.rt.Active() {
			s.ev.Publish(nil, api.EventReceived)
		}
		s.rt.Unlock()
	})
	return nil
}
