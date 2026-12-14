package receive

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
	"github.com/uniclipboard/unic/sourceapp"
)

const receiveProgressEventMinInterval = 200 * time.Millisecond

// ReceivedContent is content that arrived from a paired device or channel.
type ReceivedContent struct {
	ReceiptID           ids.Receipt             `json:"receipt_id"`
	Content             content.Descriptor      `json:"content"`
	PeerID              ids.Device              `json:"peer_id,omitempty"`
	ChannelID           string                  `json:"channel_id,omitempty"`
	AutoApply           bool                    `json:"auto_apply,omitempty"`
	ReceivedAtMs        int64                   `json:"received_at_ms"`
	ExpiresAtMs         int64                   `json:"expires_at_ms"`
	ApplyState          clipboard.ApplyState    `json:"apply_state"`
	DeliveryMode        operations.DeliveryMode `json:"delivery_mode"`
	SendSeq             uint64                  `json:"send_seq,omitempty"`
	SendIntent          string                  `json:"send_intent,omitempty"`
	AutoApplySuperseded bool                    `json:"auto_apply_superseded,omitempty"`
	HistoryID           ids.History             `json:"history_id,omitempty"`
}

// Receipt is an entry of the received inbox; it holds a reference on its content.
type Receipt struct {
	ReceivedContent
	ContentObj          *content.Object
	Backend             ids.Plugin
	TraceCtx            context.Context
	Expires             time.Time
	AuditGen            int64
	AuditTraceID        string
	Catchup             bool
	CatchupClipboard    operations.CatchupClipboard
	CatchupManualReason string
}

func (r *Receipt) ref() events.ObjectRef {
	return events.ObjectRef{Type: "received", ID: string(r.ReceiptID)}
}

func (r *Receipt) Expiry() time.Time { return r.Expires }

// ReceiveRequest is what a transport announces before any bytes are read.
type ReceiveRequest struct {
	Ctx               context.Context
	LAN               *lanReceiveCommit
	HedgeView         string
	HedgeRoute        uint8
	Relay             *relayReceiveCommit
	DeliveryMode      operations.DeliveryMode
	CatchupID         string
	AuditTransfer     *audit.ReceiveTransfer
	SendSeq           uint64
	SendIntent        string
	SourceApplication *sourceapp.Application
	TraceParent       string
	Backend           ids.Plugin
	Source            ids.Device
	Channel           string
	Ephemeral         bool
	Origin            string
	Transfer          string
	View              string
	Total             int64
	Parts             []ReceivePart
}

type ReceivePart struct {
	File bool
	Size int64
	MIME string
}

type relayReceiveCommit struct {
	route     *Route
	signature string
	auditGen  int64
}

type lanReceiveCommit struct {
	bindingID string
	revision  uint64
}

type receiveResult uint8

const (
	receiveRejected receiveResult = iota
	receiveAdmitted
	receiveInFlight
	receiveAlreadyProcessed
	receiveAlreadyCommittedHistory
	receiveExplicitlyDiscarded
	receiveConflictingView
	receiveSuperseded
	receiveLogicalDuplicate
)

type receiveOp struct {
	op                 operations.Operation
	markReceiveDiscard *Route
	discardReceive     func()
	lastProgressEvent  time.Time
}

func (r *receiveOp) Retention() (ids.Request, int64, bool) {
	return r.op.RequestID, r.op.UpdatedAtMs, r.op.Done()
}
func (r *receiveOp) Published() bool                { return true }
func (r *receiveOp) Snapshot() operations.Operation { return r.op.Clone() }

type rxState struct {
	mu sync.Mutex
	m  map[string]*pendingRecv
}

// Service owns all inbound content reception across P2P peer sessions,
// LAN Direct, Relay/hybrid handoff, external channels, and temporary transfers.
type Service struct {
	instance ids.Instance
	rt       *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	ev       *events.Stream[events.Kind, events.ObjectRef]
	ops      *operations.RequestIndex
	pol      *policy.Store
	st       *store.Store
	ident    *identity.Identity
	cs       *content.Store
	hist     *history.Records
	sub      *submission.Service
	clip     *clipboard.Service
	deliv    *delivery.Service
	obs      *observability.Service
	log      *slog.Logger

	dataDir                string
	inboxDir               string
	storeReceivedFile      func(context.Context, content.ReceivedFile) (content.PersistentFileSource, error)
	storeReceivedDirectory func(context.Context, content.ReceivedDirectory) (content.StoredDirectory, error)
	lanDirectDestination   func() (content.LANDirectDestination, error)
	evictHistory           func(int64) bool
	recordHistoryEvictions func(int64, []history.Eviction)
	enqueueEnrichment      func(int64, string, string, []string)
	introduceFn            func(context.Context, *delivery.PeerBackend, rpc.Introduce) error
	pairUsedByFn           func(ids.Plugin, [32]byte, []byte) bool

	rx            rxState
	hedgeReceives map[hedgeIdentity]*hedgeReceive
	dedupInflight map[store.DedupKey]struct{}
	catchup       catchupState
	inbox         Inbox[*Receipt]

	relayMu       sync.Mutex
	relayWG       sync.WaitGroup
	relayAssembly *relayAssembly
	relayReceipts RelayReceipts
}

// ServiceConfig wires dependencies for receive.Service.
type ServiceConfig struct {
	Instance               ids.Instance
	Runtime                *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	Events                 *events.Stream[events.Kind, events.ObjectRef]
	Ops                    *operations.RequestIndex
	Policy                 *policy.Store
	Store                  *store.Store
	Identity               *identity.Identity
	Content                *content.Store
	History                *history.Records
	Submission             *submission.Service
	Clipboard              *clipboard.Service
	Delivery               *delivery.Service
	Obs                    *observability.Service
	Logger                 *slog.Logger
	DataDir                string
	InboxDir               string
	StoreReceivedFile      func(context.Context, content.ReceivedFile) (content.PersistentFileSource, error)
	StoreReceivedDirectory func(context.Context, content.ReceivedDirectory) (content.StoredDirectory, error)
	LANDirectDestination   func() (content.LANDirectDestination, error)
	EvictHistory           func(int64) bool
	RecordHistoryEvictions func(int64, []history.Eviction)
	EnqueueEnrichment      func(int64, string, string, []string)
	Introduce              func(context.Context, *delivery.PeerBackend, rpc.Introduce) error
	PairUsedBy             func(ids.Plugin, [32]byte, []byte) bool
}

func NewService(cfg ServiceConfig) *Service {
	s := &Service{
		instance:               cfg.Instance,
		rt:                     cfg.Runtime,
		ev:                     cfg.Events,
		ops:                    cfg.Ops,
		pol:                    cfg.Policy,
		st:                     cfg.Store,
		ident:                  cfg.Identity,
		cs:                     cfg.Content,
		hist:                   cfg.History,
		sub:                    cfg.Submission,
		clip:                   cfg.Clipboard,
		deliv:                  cfg.Delivery,
		obs:                    cfg.Obs,
		log:                    cfg.Logger,
		dataDir:                cfg.DataDir,
		inboxDir:               cfg.InboxDir,
		storeReceivedFile:      cfg.StoreReceivedFile,
		storeReceivedDirectory: cfg.StoreReceivedDirectory,
		lanDirectDestination:   cfg.LANDirectDestination,
		evictHistory:           cfg.EvictHistory,
		recordHistoryEvictions: cfg.RecordHistoryEvictions,
		enqueueEnrichment:      cfg.EnqueueEnrichment,
		introduceFn:            cfg.Introduce,
		pairUsedByFn:           cfg.PairUsedBy,
		dedupInflight:          map[store.DedupKey]struct{}{},
		relayReceipts:          NewRelayReceipts(cfg.Store, cfg.Policy.Resources.SyncDedupTTL),
	}
	s.inbox = NewInbox[*Receipt](s.expireReceived, func(rc *Receipt) bool {
		return s.clip != nil && s.clip.IsPinnedLocked(rc)
	})
	return s
}

func (s *Service) SetDelivery(d *delivery.Service)   { s.deliv = d }
func (s *Service) SetClipboard(c *clipboard.Service) { s.clip = c }
func (s *Service) SetSubmission(sub *submission.Service) {
	s.sub = sub
}

func (s *Service) RecvDir() string     { return filepath.Join(s.inboxDir, content.ReceiveDir) }
func (s *Service) lanStateDir() string { return filepath.Join(s.dataDir, "lan-resume") }

func (s *Service) Inbox() *Inbox[*Receipt] { return &s.inbox }

// StopInboxLocked stops the receipt expiry timer under Runtime.Lock.
func (s *Service) StopInboxLocked() { s.inbox.Stop() }

// ClearInboxLocked clears the inbox on close under Runtime.Lock.
func (s *Service) ClearInboxLocked() { s.inbox.Clear() }

// ForgetCatchupLocked removes pending catch-up state for peer under Runtime.Lock.
func (s *Service) ForgetCatchupLocked(peer ids.Device) { s.catchup.forget(peer) }

// Diagnostic/test inspection helpers.
func (s *Service) PendingCount() int {
	s.rx.mu.Lock()
	defer s.rx.mu.Unlock()
	return len(s.rx.m)
}

func (s *Service) HedgeReceiveCountLocked() int { return len(s.hedgeReceives) }

func (s *Service) HasActiveAssembly() bool {
	s.relayMu.Lock()
	defer s.relayMu.Unlock()
	return s.relayAssembly != nil
}

// ActiveDiscardableReceiveLocked returns the first in-flight receive op that has a route discard handle.
func (s *Service) ActiveDiscardableReceiveLocked() ids.Operation {
	all, _ := s.ops.All(time.Now())
	for key, rec := range all {
		if op, ok := rec.(*receiveOp); ok && op.op.Receive.State == operations.ReceiveReceiving && op.markReceiveDiscard != nil {
			return key
		}
	}
	return ""
}

// ReceiveFromChannel admits and delivers content pushed by an external-channel plugin.
func (s *Service) ReceiveFromChannel(_ context.Context, backendID ids.Plugin, channelID string, r plugin.Received) error {
	declined := fault.New(fault.Unavailable, "the content was declined")
	req := ReceiveRequest{
		SourceApplication: r.SourceApplication,
		Backend:           backendID,
		Channel:           channelID,
		Source:            ids.Device(channelID),
		Origin:            channelID,
		Transfer:          r.Transfer,
		View:              r.View,
	}
	var snap clip.Snapshot
	for _, p := range r.Parts {
		if p.MIME == "" || len(p.Data) == 0 {
			return declined
		}
		req.Total += int64(len(p.Data))
		req.Parts = append(req.Parts, ReceivePart{MIME: p.MIME, Size: int64(len(p.Data))})
		snap.Parts = append(snap.Parts, clip.Part{Format: p.MIME, Data: p.Data})
	}
	adm, ok := s.AdmitReceive(req)
	if !ok {
		return declined
	}
	adm.Done(snap, "", true)
	return nil
}

// ---- Inbox & clipboard.ReceiptSource ----

func (s *Service) dismissReceiptLocked(index int) *Receipt {
	r := s.inbox.Dismiss(index)
	s.ev.Publish([]events.ObjectRef{r.ref()}, events.Received)
	return r
}

func (s *Service) reclaimReceipt() bool {
	s.rt.Lock()
	index := s.inbox.Oldest(func(r *Receipt) bool { return !s.cs.Shared(r.ContentObj) })
	if index < 0 {
		s.rt.Unlock()
		return false
	}
	victim := s.dismissReceiptLocked(index)
	s.rt.Unlock()
	s.cs.Drop(victim.ContentObj)
	return true
}

func (s *Service) expireReceived() {
	s.rt.Lock()
	gone := s.inbox.Expire(time.Now())
	if len(gone) > 0 {
		refs := make([]events.ObjectRef, len(gone))
		for i, r := range gone {
			refs[i] = r.ref()
		}
		s.ev.Publish(refs, events.Received)
	}
	s.rt.Unlock()
	for _, r := range gone {
		s.cs.Drop(r.ContentObj)
	}
}

func (s *Service) autoApplySupersededLocked(r *Receipt, now time.Time) bool {
	if r.PeerID == "" || r.SendSeq == 0 {
		return false
	}
	if s.clip.AppliedAfterLocked(string(r.PeerID), r.SendSeq) {
		return true
	}
	for _, newer := range s.inbox.Items() {
		if newer.PeerID == r.PeerID && newer.SendSeq > r.SendSeq &&
			newer.ApplyState.Candidate(newer.Expires, now) &&
			s.clip.AppliableLocked(newer.ContentObj, s.pol.BackendPolicyLocked(newer.Backend)) {
			return true
		}
	}
	return false
}

// ReceivedLocked lists non-expired receipts newest first. Caller holds Runtime.Lock.
func (s *Service) ReceivedLocked(now time.Time) []ReceivedContent {
	out := make([]ReceivedContent, 0, len(s.inbox.Items()))
	for r := range s.inbox.Visible(now) {
		item := r.ReceivedContent
		item.AutoApplySuperseded = s.catchupApplyReasonLocked(r) != "" || s.autoApplySupersededLocked(r, now)
		out = append(out, item)
	}
	return out
}

// ListReceived returns what arrived and is still listed, newest first.
func (s *Service) ListReceived(ctx context.Context) ([]ReceivedContent, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	s.rt.Lock()
	rs := s.ReceivedLocked(time.Now())
	s.rt.Unlock()
	for i := range rs {
		rs[i].Content = rs[i].Content.Clone()
	}
	return rs, nil
}

// DismissReceived removes an entry from the list.
func (s *Service) DismissReceived(ctx context.Context, id ids.Receipt) error {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	s.rt.Lock()
	var gone *Receipt
	for i, r := range s.inbox.Items() {
		if r.ReceiptID == id {
			if s.inbox.IsPinned(r) {
				s.rt.Unlock()
				return fault.New(fault.InUse, "the received item is in use")
			}
			gone = s.dismissReceiptLocked(i)
			break
		}
	}
	s.rt.Unlock()
	if gone != nil {
		s.cs.Drop(gone.ContentObj)
	}
	return nil
}

// ReceiptForApplyLocked implements clipboard.ReceiptSource.
func (s *Service) ReceiptForApplyLocked(req clipboard.ApplyRequest) (*clipboard.AppliedReceipt, *fault.Error) {
	for _, rc := range s.inbox.Items() {
		if rc.ReceiptID != req.ReceiptID || !time.Now().Before(rc.Expires) {
			continue
		}
		if req.Automatic && s.deferCatchupApplicationLocked(rc) {
			return nil, fault.New(fault.Conflict, "reconnect catch-up cannot replace the current clipboard")
		}
		if req.Automatic && s.autoApplySupersededLocked(rc, time.Now()) {
			return nil, fault.New(fault.Conflict, "a newer send from this device takes precedence")
		}
		rec := rc
		return &clipboard.AppliedReceipt{
			ID:           rec.ReceiptID,
			Content:      rec.ContentObj,
			Backend:      rec.Backend,
			PeerID:       rec.PeerID,
			ChannelID:    rec.ChannelID,
			SendSeq:      rec.SendSeq,
			HistoryID:    rec.HistoryID,
			AuditGen:     rec.AuditGen,
			AuditTraceID: rec.AuditTraceID,
			TraceCtx:     rec.TraceCtx,
			SetState:     func(st clipboard.ApplyState) { rec.ApplyState = st },
			Opaque:       rec,
		}, nil
	}
	return nil, fault.New(fault.NotFound, "no such received content (it may have expired)")
}

// ScheduleInbox implements clipboard.ReceiptSource.
func (s *Service) ScheduleInbox() { s.inbox.Schedule() }

// ---- Receive operation tracking ----

func (s *Service) lookupReceiveLocked(id ids.Operation) *receiveOp {
	o, _ := s.ops.Lookup(id).(*receiveOp)
	return o
}

func (s *Service) operationIDChangedLocked(id ids.Operation) {
	s.ev.Publish([]events.ObjectRef{{Type: "operation", ID: string(id)}}, events.Operations)
}

func (s *Service) startReceiveOp(recv operations.ReceiveOperation, discard func()) ids.Operation {
	return s.startReceiveRoute(recv, nil, discard)
}

func (s *Service) startReceiveRoute(recv operations.ReceiveOperation, route *Route, discard func()) ids.Operation {
	s.rt.Lock()
	defer s.rt.Unlock()
	ms := time.Now().UnixMilli()
	o := &receiveOp{
		markReceiveDiscard: route,
		discardReceive:     discard,
		op: operations.Operation{
			ID: s.ops.NextID(), Kind: operations.OperationReceive,
			CreatedAtMs: ms, UpdatedAtMs: ms, Phase: operations.PhaseReceiving,
			Receive: &recv,
		},
	}
	if !s.ops.Reserve(o.op.ID, o) {
		return ""
	}
	s.operationIDChangedLocked(o.op.ID)
	return o.op.ID
}

func (s *Service) updateReceiveProgress(id ids.Operation, bytesReceived int64, partIndex int) {
	if id == "" {
		return
	}
	s.rt.Lock()
	defer s.rt.Unlock()
	o := s.lookupReceiveLocked(id)
	if o == nil || o.op.Receive == nil || o.op.Receive.State != operations.ReceiveReceiving {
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
		s.operationIDChangedLocked(o.op.ID)
	}
}

func (s *Service) finishReceiveOp(id ids.Operation, state operations.ReceiveState, cause error) {
	if id == "" {
		return
	}
	s.rt.Lock()
	defer s.rt.Unlock()
	o := s.lookupReceiveLocked(id)
	if o == nil || o.op.Receive == nil || o.op.Receive.State != operations.ReceiveReceiving {
		return
	}
	s.finishReceiveLocked(o, state, cause)
}

func (s *Service) finishReceiveLocked(o *receiveOp, state operations.ReceiveState, cause error) {
	o.markReceiveDiscard, o.discardReceive = nil, nil
	o.op.Receive.State = state
	o.op.Phase = operations.PhaseCompleted
	if state == operations.ReceiveCommitted && o.op.Receive.Progress.TotalBytes > 0 {
		o.op.Receive.Progress.BytesReceived = o.op.Receive.Progress.TotalBytes
	}
	if state == operations.ReceiveFailed && cause != nil {
		if ee, ok := errors.AsType[*fault.Error](cause); ok {
			cloned := *ee
			o.op.Error = &cloned
		} else {
			o.op.Error = fault.New(fault.Unavailable, "receive failed")
		}
	}
	o.op.UpdatedAtMs = time.Now().UnixMilli()
	s.operationIDChangedLocked(o.op.ID)
}

// DiscardReceive cancels an in-flight inbound peer receive operation.
func (s *Service) DiscardReceive(ctx context.Context, id ids.Operation) error {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	s.rt.Lock()
	rec := s.ops.Retained(id, time.Now())
	if rec == nil {
		foreign := s.ops.Foreign(id)
		s.rt.Unlock()
		if foreign {
			return fault.New(fault.ResourceExpired, "the operation belongs to an earlier instance")
		}
		return fault.New(fault.NotFound, "no such operation (it may have expired)")
	}
	o, ok := rec.(*receiveOp)
	if !ok || o.op.Receive == nil {
		s.rt.Unlock()
		return fault.New(fault.InvalidArgument, "operation is not a receive transfer")
	}
	switch o.op.Receive.State {
	case operations.ReceiveDiscarded:
		s.rt.Unlock()
		return nil
	case operations.ReceiveCommitted, operations.ReceiveFailed:
		s.rt.Unlock()
		return fault.New(fault.Conflict, "receive operation already finished")
	}
	if o.markReceiveDiscard != nil && !o.markReceiveDiscard.Discard() {
		s.rt.Unlock()
		return fault.New(fault.Conflict, "delivery already committed")
	}
	fn := o.discardReceive
	s.finishReceiveLocked(o, operations.ReceiveDiscarded, nil)
	s.rt.Unlock()
	if fn != nil {
		fn()
	}
	return nil
}
