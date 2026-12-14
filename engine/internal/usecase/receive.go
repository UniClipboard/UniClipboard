package usecase

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"time"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"

	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/receive"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/sourceapp"
)

func (e *Node) recvDir() string { return filepath.Join(e.opts.InboxDir, content.ReceiveDir) }

// receipt is an entry of the received list; it holds a reference on its content.
type receipt struct {
	ReceivedContent
	c                   *content.Object
	backend             ids.Plugin      // the backend it came through; its policy decides what can be applied
	traceCtx            context.Context // optional local trace parent from unic.sync.receive
	expires             time.Time
	auditGen            int64
	auditTraceID        string
	catchup             bool
	catchupClipboard    catchupClipboard
	catchupManualReason string
}

// receiveRequest is what a backend tells Engine about an incoming clip before
// any content is read. source is the authenticated sender; origin is what the
// sender claims and must equal it, since nothing is forwarded.
type receiveRequest struct {
	ctx               context.Context // optional transport receive lifetime
	lan               *lanReceiveCommit
	hedgeView         string
	hedgeRoute        uint8
	relay             *relayReceiveCommit
	deliveryMode      DeliveryMode
	catchupID         string
	auditTransfer     *AuditReceiveTransfer
	sendSeq           uint64
	sendIntent        string
	sourceApplication *sourceapp.Application
	traceParent       string
	backend           ids.Plugin
	source            ids.Device
	channel           string // set instead of a device when the clip came from an external channel
	// ephemeral marks a temporary transfer: its channel is not stored and needs no authorization.
	ephemeral bool
	origin    string
	transfer  string // sender-chosen transfer identity, shared by every backend of one commit
	view      string // hash of the exact view that is sent
	total     int64
	parts     []receivePart
}

type receivePart struct {
	file bool
	size int64
	mime string // formats only
}

// Relay starts downloading before the authenticated inner header is available.
type relayReceiveCommit struct {
	route     *receive.Route
	signature string
	auditGen  int64
}

type lanReceiveCommit struct {
	bindingID string
	revision  uint64
}

// receiveResult describes admission only. A reservation proves no delivery.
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

// One admission owns a route, its claims and its byte reservations until
// completion. Expiry, transport failure and success consume it exactly once.
type receiveAdmission struct {
	engine  *Node
	ticket  receiveTicket
	once    sync.Once
	outcome receive.Outcome
}

// receiveTicket follows one admitted receive until it ends.
type receiveTicket struct {
	route             *receive.Route
	claim             receiveClaim
	relaySignature    string
	lan               *lanReceiveCommit
	workCtx           context.Context
	runCtx            context.Context
	sourceApplication *sourceapp.Application
	traceCtx          context.Context
	endTrace          func(TraceSpanFinish)
	started           time.Time
	kind              DiagnosticContentKind
	backend           ids.Plugin
	source            ids.Device
	channel           string
	deliveryMode      DeliveryMode
	catchup           bool
	catchupText       bool
	sendView          string
	catchupTraceID    string
	sendSeq           uint64
	sendIntent        string
	ephemeral         bool
	reservation       *content.Incoming
	originalSizes     map[string]int64
	backendPolicy     BackendSyncPolicy
	admittedPolicy    BackendSyncPolicy
	auditGen          int64
	auditTransfer     *AuditReceiveTransfer
}

func (e *Node) dedupRecord(k store.DedupKey) store.Dedup {
	return store.Dedup{Key: k, NowMs: time.Now().UnixMilli(), TTLMs: e.res.SyncDedupTTL.Milliseconds(), Max: e.res.MaxSyncDedupEntries}
}

// A file batch is indivisible, even when it also includes text or images.
// A directory manifest counts as a file for policy, but not for cache bytes.
func allowsAny(parts []receivePart, pol BackendSyncPolicy) bool {
	allowed := false
	for _, p := range parts {
		if p.file || p.mime == directory.MIME {
			return pol.Files
		}
		allowed = allowed || syncpolicy.Rules(pol).Allows(syncpolicy.Receive, p.file, p.mime)
	}
	return allowed
}

func receivePartsKind(parts []receivePart) DiagnosticContentKind {
	kind := DiagnosticContentKind("unknown")
	for _, p := range parts {
		k := DiagnosticContentKind("text")
		if p.file {
			k = "files"
		} else if strings.HasPrefix(p.mime, "image/") {
			k = "image"
		}
		if kind == "unknown" {
			kind = k
		} else if kind != k {
			kind = "mixed"
		}
	}
	return kind
}

// receiveContent keeps parts admitted by the backend policy and takes
// ownership of the files staged by the trusted peer transport.
func (e *Node) receiveContent(t *receiveTicket, snap clip.Snapshot, dir string) (*content.Object, *fault.Error) {
	c := e.cs.NewObject()
	c.Source, c.Dir = t.sourceApplication.Clone(), dir
	for _, part := range snap.Parts {
		p := &content.Part{Data: part.Data, Desc: content.PartDescriptor{ID: c.NextPart(), Kind: content.PartRepresentation, MIME: part.Format, Size: int64(len(part.Data))}}
		if clip.IsOriginalImage(part.Format) {
			if t.originalSizes[part.Format] == 0 || t.originalSizes[part.Format] != part.Size {
				return nil, fault.New(fault.InvalidArgument, "received image size differs from admission")
			}
			delete(t.originalSizes, part.Format)
			if err := e.cs.ValidateOriginal(t.workCtx, dir, part); err != nil {
				return nil, err
			}
			p.Data, p.Path, p.SHA256, p.Desc.Size = nil, part.Path, part.SHA256, part.Size
		}
		if !syncpolicy.Rules(t.admittedPolicy).Allows(syncpolicy.Receive, false, part.Format) {
			continue
		}
		c.Parts = append(c.Parts, p)
		c.Total += p.Desc.Size
	}
	if len(t.originalSizes) != 0 {
		return nil, fault.New(fault.InvalidArgument, "an admitted original image is missing")
	}
	if t.admittedPolicy.Files {
		for _, f := range snap.Files {
			c.Parts = append(c.Parts, &content.Part{Path: f.Path, Desc: content.PartDescriptor{ID: c.NextPart(), Kind: content.PartFile, MIME: "application/octet-stream", Name: f.Name, Size: f.Size}})
			c.Total += f.Size
		}
	}
	return c, nil
}

func (r *receipt) ref() ObjectRef {
	return ObjectRef{Type: "received", ID: string(r.ReceiptID)}
}

func (r *receipt) Expiry() time.Time { return r.expires }

func (e *Node) dismissReceiptLocked(index int) *receipt {
	r := e.inbox.Dismiss(index)
	e.commitObjsLocked([]ObjectRef{r.ref()}, EventReceived)
	return r
}

func (e *Node) reclaimReceipt() bool {
	e.lifetime.Lock()
	index := e.inbox.Oldest(func(r *receipt) bool { return !e.cs.Shared(r.c) })
	if index < 0 {
		e.lifetime.Unlock()
		return false
	}
	victim := e.dismissReceiptLocked(index)
	e.lifetime.Unlock()
	e.cs.Drop(victim.c)
	return true
}

func (e *Node) expireReceived() {
	e.lifetime.Lock()
	gone := e.inbox.Expire(time.Now())
	if len(gone) > 0 {
		refs := make([]ObjectRef, len(gone))
		for i, r := range gone {
			refs[i] = r.ref()
		}
		e.commitObjsLocked(refs, EventReceived)
	}
	e.lifetime.Unlock()
	for _, r := range gone {
		e.cs.Drop(r.c)
	}
}

// autoApplySupersededLocked checks both completed applications and coalesced
// arrivals from the same device. It does not use the remote clock or affect
// manual use. The received list is bounded by the Engine's resource policy.
func (e *Node) autoApplySupersededLocked(r *receipt, now time.Time) bool {
	if r.PeerID == "" || r.SendSeq == 0 {
		return false
	}
	if e.clip.AppliedAfterLocked(string(r.PeerID), r.SendSeq) {
		return true
	}
	for _, newer := range e.inbox.Items() {
		if newer.PeerID == r.PeerID && newer.SendSeq > r.SendSeq &&
			newer.ApplyState.Candidate(newer.expires, now) &&
			e.clip.AppliableLocked(newer.c, e.policyLocked(newer.backend)) {
			return true
		}
	}
	return false
}

// receivedLocked lists the entries that have not expired, newest first.
func (e *Node) receivedLocked(now time.Time) []ReceivedContent {
	out := make([]ReceivedContent, 0, len(e.inbox.Items()))
	for r := range e.inbox.Visible(now) {
		item := r.ReceivedContent
		item.AutoApplySuperseded = e.catchupApplyReasonLocked(r) != "" || e.autoApplySupersededLocked(r, now)
		out = append(out, item)
	}
	return out
}

// ListReceived returns what arrived and is still listed, newest first.
func (e *Node) ListReceived(ctx context.Context) ([]ReceivedContent, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	e.lifetime.Lock()
	rs := e.receivedLocked(time.Now())
	e.lifetime.Unlock()
	for i := range rs {
		rs[i].Content = rs[i].Content.Clone()
	}
	return rs, nil
}

// DismissReceived removes an entry from the list. Dismissing one that is gone
// succeeds. Content a host has retained stays available to it.
func (e *Node) DismissReceived(ctx context.Context, id ReceiptID) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	e.lifetime.Lock()
	var gone *receipt
	for i, r := range e.inbox.Items() {
		if r.ReceiptID == id {
			if e.inbox.IsPinned(r) {
				e.lifetime.Unlock()
				return fault.New(fault.InUse, "the received item is in use")
			}
			gone = e.dismissReceiptLocked(i)
			break
		}
	}
	e.lifetime.Unlock()
	if gone != nil {
		e.cs.Drop(gone.c)
	}
	return nil
}
