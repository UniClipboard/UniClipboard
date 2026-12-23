package receive

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/engine/internal/transport"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/syncdiag"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
	"github.com/uniclipboard/unic/sourceapp"
)

const receiveProgressEventMinInterval = 200 * time.Millisecond

// Receipt is an entry of the received inbox; it holds a reference on its content.
type Receipt struct {
	quality  syncdiag.RelaySpan
	returnOf *clipboard.Capture
	api.ReceivedContent
	ContentObj          *content.Object
	Backend             api.PluginID
	TraceCtx            context.Context
	Expires             time.Time
	AuditGen            int64
	AuditTraceID        string
	Catchup             bool
	CatchupClipboard    operations.CatchupClipboard
	CatchupManualReason string
}

func (r *Receipt) ref() api.ObjectRef {
	return api.ObjectRef{Type: "received", ID: string(r.ReceiptID)}
}

func (r *Receipt) Expiry() time.Time { return r.Expires }

// ReceiveRequest is what a transport announces before any bytes are read.
type ReceiveRequest struct {
	authorizedChannel bool // Set only after per-format authorization in PluginBackend.Receive.
	Ctx               context.Context
	LAN               *lanReceiveCommit
	HedgeView         string
	HedgeRoute        uint8
	Relay             *relayReceiveCommit
	DeliveryMode      api.DeliveryMode
	CatchupID         string
	AuditTransfer     *api.AuditReceiveTransfer
	SendSeq           uint64
	SendIntent        string
	SourceApplication *sourceapp.Application
	TraceParent       string
	Backend           api.PluginID
	Source            api.DeviceID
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
	quality   syncdiag.RelaySpan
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

func (r *receiveOp) Retention() (api.RequestID, int64, bool) {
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
	rt       *lifecycle.Lifetime
	ev       *events.Stream
	ops      *operations.Index
	pol      *policy.Store
	st       *store.Store
	ident    *identity.Identity
	cs       *content.Store
	hist     *history.Records
	pipeline *plugins.Pipeline
	clip     *clipboard.PeerState
	links    transport.Links
	relay    *relay.Active
	obs      *observability.Service
	log      *slog.Logger

	dataDir                string
	inboxDir               string
	storeReceivedFile      func(context.Context, api.ReceivedFile) (api.PersistentFileSource, error)
	storeReceivedDirectory func(context.Context, api.ReceivedDirectory) (api.StoredDirectory, error)
	lanDirectDestination   func() (api.LANDirectDestination, error)
	maint                  *history.Maintainer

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
	Runtime                *lifecycle.Lifetime
	Events                 *events.Stream
	Ops                    *operations.Index
	Policy                 *policy.Store
	Store                  *store.Store
	Identity               *identity.Identity
	Content                *content.Store
	History                *history.Records
	Pipeline               *plugins.Pipeline
	Clipboard              *clipboard.PeerState
	Links                  transport.Links
	Relay                  *relay.Active
	Obs                    *observability.Service
	Logger                 *slog.Logger
	DataDir                string
	InboxDir               string
	StoreReceivedFile      func(context.Context, api.ReceivedFile) (api.PersistentFileSource, error)
	StoreReceivedDirectory func(context.Context, api.ReceivedDirectory) (api.StoredDirectory, error)
	LANDirectDestination   func() (api.LANDirectDestination, error)
	Maintainer             *history.Maintainer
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
		pipeline:               cfg.Pipeline,
		clip:                   cfg.Clipboard,
		links:                  cfg.Links,
		relay:                  cfg.Relay,
		obs:                    cfg.Obs,
		log:                    cfg.Logger,
		dataDir:                cfg.DataDir,
		inboxDir:               cfg.InboxDir,
		storeReceivedFile:      cfg.StoreReceivedFile,
		storeReceivedDirectory: cfg.StoreReceivedDirectory,
		lanDirectDestination:   cfg.LANDirectDestination,
		maint:                  cfg.Maintainer,

		dedupInflight: map[store.DedupKey]struct{}{},
		relayReceipts: NewRelayReceipts(cfg.Store, cfg.Policy.Resources.SyncDedupTTL),
	}
	s.inbox = NewInbox[*Receipt](s.expireReceived, func(rc *Receipt) bool {
		return s.clip != nil && s.clip.IsPinnedLocked(rc)
	})
	return s
}

func (s *Service) RecvDir() string     { return filepath.Join(s.inboxDir, content.ReceiveDir) }
func (s *Service) lanStateDir() string { return filepath.Join(s.dataDir, "lan-resume") }

func (s *Service) Inbox() *Inbox[*Receipt] { return &s.inbox }

// RemoveRecvDir removes transfer staging after workers and content handles close.
func (s *Service) RemoveRecvDir() { _ = os.RemoveAll(s.RecvDir()) }

// StopInboxLocked stops the receipt expiry timer under Runtime.Lock.
func (s *Service) StopInboxLocked() { s.inbox.Stop() }

// ClearInboxLocked clears the inbox on close under Runtime.Lock.
func (s *Service) ClearInboxLocked() { s.inbox.Clear() }

// ForgetCatchupLocked removes pending catch-up state for peer under Runtime.Lock.
func (s *Service) ForgetCatchupLocked(peer api.DeviceID) { s.catchup.forget(peer) }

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
func (s *Service) ActiveDiscardableReceiveLocked() api.OperationID {
	all, _ := s.ops.All(time.Now())
	for key, rec := range all {
		if op, ok := rec.(*receiveOp); ok && op.op.Receive.State == api.ReceiveReceiving && op.markReceiveDiscard != nil {
			return key
		}
	}
	return ""
}

// ReceiveFromChannel admits and delivers content pushed by an external-channel plugin.
func (s *Service) ReceiveFromChannel(ctx context.Context, backendID api.PluginID, channelID string, r plugin.Received) error {
	declined := fault.New(api.CodeUnavailable, "the content was declined")
	req := ReceiveRequest{
		Ctx:               ctx,
		authorizedChannel: channelID != "",
		SourceApplication: r.SourceApplication,
		Backend:           backendID,
		Channel:           channelID,
		Source:            api.DeviceID(channelID),
		Origin:            channelID,
		Transfer:          r.Transfer,
		View:              r.View,
	}
	for _, p := range r.Parts {
		if p.MIME == "" || len(p.Data) == 0 {
			return declined
		}
		req.Total += int64(len(p.Data))
		req.Parts = append(req.Parts, ReceivePart{MIME: p.MIME, Size: int64(len(p.Data))})
		if req.Total > rpc.MaxSyncBytes {
			return declined
		}
	}
	if s.checkClipLimits(req.Parts, "") != nil {
		return declined
	}
	adm, ok := s.AdmitReceive(req)
	if !ok {
		return declined
	}
	var snap clip.Snapshot
	var dir string
	for _, p := range r.Parts {
		if !clip.IsOriginalImage(p.MIME) {
			snap.Parts = append(snap.Parts, clip.Part{Format: p.MIME, Data: p.Data})
			continue
		}
		if err := s.stageOriginal(&dir, &snap, p.MIME, int64(len(p.Data)), content.ContextReader{Context: ctx, Reader: bytes.NewReader(p.Data)}); err != nil {
			adm.fail(dir, err)
			return declined
		}
	}
	outcome := adm.finish(snap, dir, true, nil)
	if dir != "" && !outcome.Committed() {
		return declined
	}
	return nil
}

// ---- Inbox & clipboard.ReceiptSource ----

func (s *Service) dismissReceiptLocked(index int) *Receipt {
	r := s.inbox.Dismiss(index)
	s.ev.Publish([]api.ObjectRef{r.ref()}, api.EventReceived)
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
		refs := make([]api.ObjectRef, len(gone))
		for i, r := range gone {
			refs[i] = r.ref()
		}
		s.ev.Publish(refs, api.EventReceived)
	}
	s.rt.Unlock()
	for _, r := range gone {
		s.cs.Drop(r.ContentObj)
	}
}

func (s *Service) autoApplySupersededLocked(r *Receipt, now time.Time) bool {
	if r.returnOf.Current() {
		return true
	}
	if r.PeerID == "" || r.SendSeq == 0 {
		return false
	}
	if s.clip.AppliedAfterLocked(string(r.PeerID), r.SendSeq) {
		return true
	}
	for _, newer := range s.inbox.Items() {
		if newer.PeerID == r.PeerID && newer.SendSeq > r.SendSeq &&
			clipboard.ApplyCandidate(newer.ApplyState, newer.Expires, now) &&
			s.clip.AppliableLocked(newer.ContentObj, s.pol.BackendPolicyLocked(newer.Backend)) {
			return true
		}
	}
	return false
}

// ReceivedLocked lists non-expired receipts newest first. Caller holds Runtime.Lock.
func (s *Service) ReceivedLocked(now time.Time) []api.ReceivedContent {
	out := make([]api.ReceivedContent, 0, len(s.inbox.Items()))
	for r := range s.inbox.Visible(now) {
		item := r.ReceivedContent
		item.Content = content.CloneDescriptor(item.Content)
		item.AutoApplySuperseded = s.catchupApplyReasonLocked(r) != "" || s.autoApplySupersededLocked(r, now)
		out = append(out, item)
	}
	return out
}

// ListReceived returns what arrived and is still listed, newest first.
func (s *Service) ListReceived(ctx context.Context) ([]api.ReceivedContent, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	s.rt.Lock()
	rs := s.ReceivedLocked(time.Now())
	s.rt.Unlock()

	return rs, nil
}

// DismissReceived removes an entry from the list.
func (s *Service) DismissReceived(ctx context.Context, id api.ReceiptID) error {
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
				return fault.New(api.CodeInUse, "the received item is in use")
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
func (s *Service) ReceiptForApplyLocked(req api.ApplyRequest) (*clipboard.AppliedReceipt, *fault.Error) {
	for _, rc := range s.inbox.Items() {
		if rc.ReceiptID != req.ReceiptID || !time.Now().Before(rc.Expires) {
			continue
		}
		if req.Automatic && s.deferCatchupApplicationLocked(rc) {
			return nil, fault.New(api.CodeConflict, "reconnect catch-up cannot replace the current clipboard")
		}
		if req.Automatic && s.autoApplySupersededLocked(rc, time.Now()) {
			return nil, fault.New(api.CodeConflict, "the clipboard already has this copy or a newer send")
		}
		rec := rc
		receipt := &clipboard.AppliedReceipt{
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
			SetState:     func(st api.ApplyState) { rec.ApplyState = st },
			Opaque:       rec,
		}
		if req.Automatic {
			receipt.Relay = rec.quality
		}
		return receipt, nil
	}
	return nil, fault.New(api.CodeNotFound, "no such received content (it may have expired)")
}

// ScheduleInbox implements clipboard.ReceiptSource.
func (s *Service) ScheduleInbox() { s.inbox.Schedule() }

// ---- Receive operation tracking ----

func (s *Service) lookupReceiveLocked(id api.OperationID) *receiveOp {
	o, _ := s.ops.Lookup(id).(*receiveOp)
	return o
}

func (s *Service) operationIDChangedLocked(id api.OperationID) {
	s.ev.Publish([]api.ObjectRef{{Type: "operation", ID: string(id)}}, api.EventOperations)
}

func (s *Service) startReceiveRoute(recv api.ReceiveOperation, route *Route, discard func()) api.OperationID {
	s.rt.Lock()
	defer s.rt.Unlock()
	ms := time.Now().UnixMilli()
	o := &receiveOp{
		markReceiveDiscard: route,
		discardReceive:     discard,
		op: operations.Operation{
			ID: s.ops.NextID(), Kind: api.OperationReceive,
			CreatedAtMs: ms, UpdatedAtMs: ms, Phase: api.PhaseReceiving,
			Receive: &recv,
		},
	}
	if !s.ops.Reserve(o.op.ID, o) {
		return ""
	}
	s.operationIDChangedLocked(o.op.ID)
	return o.op.ID
}

func (s *Service) updateReceiveProgress(id api.OperationID, bytesReceived int64, partIndex int) {
	if id == "" {
		return
	}
	s.rt.Lock()
	defer s.rt.Unlock()
	o := s.lookupReceiveLocked(id)
	if o == nil || o.op.Receive == nil || o.op.Receive.State != api.ReceiveReceiving {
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

func (s *Service) finishReceiveOp(id api.OperationID, state api.ReceiveState, cause error) {
	if id == "" {
		return
	}
	s.rt.Lock()
	defer s.rt.Unlock()
	o := s.lookupReceiveLocked(id)
	if o == nil || o.op.Receive == nil || o.op.Receive.State != api.ReceiveReceiving {
		return
	}
	s.finishReceiveLocked(o, state, cause)
}

func (s *Service) finishReceiveLocked(o *receiveOp, state api.ReceiveState, cause error) {
	o.markReceiveDiscard, o.discardReceive = nil, nil
	o.op.Receive.State = state
	o.op.Phase = api.PhaseCompleted
	if state == api.ReceiveCommitted && o.op.Receive.Progress.TotalBytes > 0 {
		o.op.Receive.Progress.BytesReceived = o.op.Receive.Progress.TotalBytes
	}
	if state == api.ReceiveFailed && cause != nil {
		if ee, ok := errors.AsType[*fault.Error](cause); ok {
			cloned := *ee
			o.op.Error = &cloned
		} else {
			o.op.Error = fault.New(api.CodeUnavailable, "receive failed")
		}
	}
	o.op.UpdatedAtMs = time.Now().UnixMilli()
	s.operationIDChangedLocked(o.op.ID)
}

// DiscardReceive cancels an in-flight inbound peer receive operation.
func (s *Service) DiscardReceive(ctx context.Context, id api.OperationID) error {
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
			return fault.New(api.CodeResourceExpired, "the operation belongs to an earlier instance")
		}
		return fault.New(api.CodeNotFound, "no such operation (it may have expired)")
	}
	o, ok := rec.(*receiveOp)
	if !ok || o.op.Receive == nil {
		s.rt.Unlock()
		return fault.New(api.CodeInvalidArgument, "operation is not a receive transfer")
	}
	switch o.op.Receive.State {
	case api.ReceiveDiscarded:
		s.rt.Unlock()
		return nil
	case api.ReceiveCommitted, api.ReceiveFailed:
		s.rt.Unlock()
		return fault.New(api.CodeConflict, "receive operation already finished")
	}
	if o.markReceiveDiscard != nil && !o.markReceiveDiscard.Discard() {
		s.rt.Unlock()
		return fault.New(api.CodeConflict, "delivery already committed")
	}
	fn := o.discardReceive
	s.finishReceiveLocked(o, api.ReceiveDiscarded, nil)
	s.rt.Unlock()
	if fn != nil {
		fn()
	}
	return nil
}
