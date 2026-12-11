package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/directory"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/sourceapp"
)

// recvDirName is where incoming files are written, inside InboxDir. The engine
// owns the whole directory and empties it at startup and at Close.
const recvDirName = "unic-recv"

func (e *Engine) recvDir() string { return filepath.Join(e.cs.inboxDir, recvDirName) }

// receiveState owns the received list, its expiry timer, and in-flight wire
// claims. Engine.mu orders their changes with the receive commit and apply.
type receiveState struct {
	items    []*receipt // oldest first
	timer    *time.Timer
	ordinary map[store.DedupKey]struct{}
	hedged   map[hedgeIdentity]*hedgeReceive
}

func (s *receiveState) find(id ReceiptID) (int, *receipt) {
	for i, r := range s.items {
		if r.ReceiptID == id {
			return i, r
		}
	}
	return -1, nil
}

func (s *receiveState) remove(index int) *receipt {
	r := s.items[index]
	s.items = append(s.items[:index:index], s.items[index+1:]...)
	return r
}

func (s *receiveState) publish(r *receipt, victimIndex int) *receipt {
	var victim *receipt
	if victimIndex >= 0 {
		victim = s.remove(victimIndex)
	}
	s.items = append(s.items, r)
	return victim
}

func (s *receiveState) availableSlot(maxItems int) (int, bool) {
	if len(s.items) < maxItems {
		return -1, true
	}
	for index, item := range s.items {
		if !item.locked {
			return index, true
		}
	}
	return -1, false
}

func (s *receiveState) stopExpiry() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

func (s *receiveState) clear() {
	s.items = nil
	s.stopExpiry()
}

func (s *receiveState) scheduleExpiry(expire func()) {
	s.stopExpiry()
	var next time.Time
	for _, r := range s.items {
		if !r.locked && (next.IsZero() || r.expires.Before(next)) {
			next = r.expires
		}
	}
	if !next.IsZero() {
		s.timer = time.AfterFunc(time.Until(next), expire)
	}
}

func (s *receiveState) expire(now time.Time) []*receipt {
	var gone []*receipt
	keep := s.items[:0:0]
	for _, r := range s.items {
		if !r.locked && !now.Before(r.expires) {
			gone = append(gone, r)
		} else {
			keep = append(keep, r)
		}
	}
	s.items = keep
	return gone
}

// receipt is an entry of the received list; it holds a reference on its content.
type receipt struct {
	ReceivedContent
	c                   *contentObj
	backend             PluginID        // the backend it came through; its policy decides what can be applied
	traceCtx            context.Context // optional local trace parent from unic.sync.receive
	expires             time.Time
	locked              bool // being applied: must not be evicted (set by the apply flow)
	auditGen            int64
	auditTraceID        string
	catchup             bool
	catchupClipboard    catchupClipboard
	catchupManualReason string
}

func (r *receipt) setApplication(state ApplyState) {
	r.ApplyState = state
	r.locked = state == ApplyApplying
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
	backend           PluginID
	source            DeviceID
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

// relayReceiveCommit keeps the receipt bound to its verified envelope and
// orders a user discard against the receive commit under Engine.mu.
type relayReceiveCommit struct {
	signature string
	auditGen  int64
	discarded atomic.Bool
	committed bool // guarded by Engine.mu
}

// receiveCommitState orders a user discard against publication under Engine.mu.
type receiveCommitState struct {
	discarded bool
	committed bool
}

func (r *receiveCommitState) markDiscard() bool {
	if r.committed {
		return false
	}
	r.discarded = true
	return true
}

type lanReceiveCommit struct {
	receiveCommitState
	bindingID string
	revision  uint64
}

func (r *relayReceiveCommit) markDiscard() bool {
	if r.committed {
		return false
	}
	r.discarded.Store(true)
	return true
}

type receiveResult uint8

const (
	receiveRejected receiveResult = iota
	receiveAdmitted
	receiveInFlight
	receiveAlreadyProcessed
	receiveAlreadyCommittedHistory
	receiveCommittedTemporary
	receiveCommittedHistory
	receiveExplicitlyDiscarded
	receiveConflictingView
	receiveSuperseded
	receiveLogicalDuplicate
)

type receiveAdmission struct {
	peerbackend.Admission
	finish func(clip.Snapshot, string, bool, error) receiveResult
}

// receiveTicket follows one admitted receive until it ends.
type receiveTicket struct {
	commit            *receiveCommitState
	hedge             *hedgeReceive
	relay             *relayReceiveCommit
	lan               *lanReceiveCommit
	workCtx           context.Context
	runCtx            context.Context
	sourceApplication *sourceapp.Application
	traceCtx          context.Context
	endTrace          func(TraceSpanFinish)
	started           time.Time
	kind              DiagnosticContentKind
	backend           PluginID
	source            DeviceID
	channel           string
	deliveryMode      DeliveryMode
	catchup           bool
	catchupText       bool
	sendView          string
	catchupTraceID    string
	sendSeq           uint64
	sendIntent        string
	ephemeral         bool
	key               store.DedupKey
	reserved          int64
	cacheReserved     int64
	originalSizes     map[string]int64
	backendPolicy     BackendSyncPolicy
	admittedPolicy    BackendSyncPolicy
	auditGen          int64
	auditTransfer     *AuditReceiveTransfer
}

func (e *Engine) dedupRecord(k store.DedupKey) store.Dedup {
	return store.Dedup{Key: k, NowMs: time.Now().UnixMilli(), TTLMs: e.res.SyncDedupTTL.Milliseconds(), Max: e.res.MaxSyncDedupEntries}
}

// claimOrdinary orders persistent dedup and both wire claim types under Engine.mu.
func (s *receiveState) claimOrdinary(st *store.Store, key store.DedupKey, id hedgeIdentity, ttl time.Duration) (receiveResult, error) {
	if s.ordinaryInFlight(key) || s.hedge(id) != nil {
		return receiveInFlight, nil
	}
	seen, historyCommitted, conflictingHedge, err := st.LookupOrdinaryReceiveDedup(key, time.Now().UnixMilli(), ttl.Milliseconds())
	switch {
	case err != nil || conflictingHedge:
		return receiveRejected, err
	case seen && historyCommitted:
		return receiveAlreadyCommittedHistory, nil
	case seen:
		return receiveAlreadyProcessed, nil
	}
	if s.ordinary == nil {
		s.ordinary = make(map[store.DedupKey]struct{})
	}
	s.ordinary[key] = struct{}{}
	return receiveAdmitted, nil
}

func (s *receiveState) ordinaryInFlight(key store.DedupKey) bool {
	_, ok := s.ordinary[key]
	return ok
}

func (s *receiveState) releaseOrdinary(key store.DedupKey) {
	delete(s.ordinary, key)
}

func (e *Engine) claimOrdinaryReceive(key store.DedupKey, id hedgeIdentity) (func(), int64, receiveResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	claimed, err := e.receives.claimOrdinary(e.st, key, id, e.res.SyncDedupTTL)
	if claimed != receiveAdmitted {
		return nil, 0, claimed, err
	}
	release := func() {
		e.mu.Lock()
		e.receives.releaseOrdinary(key)
		e.mu.Unlock()
	}
	return release, e.auditGeneration(), receiveAdmitted, nil
}

func allowsAny(parts []receivePart, pol BackendSyncPolicy) bool {
	for _, p := range parts {
		if receiveAllowsPart(p.file, p.mime, pol) {
			return true
		}
	}
	return false
}

func receiveAllowsPart(file bool, mime string, pol BackendSyncPolicy) bool {
	switch {
	case file || mime == directory.MIME:
		return pol.Files
	case strings.HasPrefix(mime, "image/"):
		return pol.Images
	default:
		return pol.Text
	}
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
func (e *Engine) receiveContent(ctx context.Context, t receiveTicket, snap clip.Snapshot, dir string, sy BackendSyncPolicy) (*contentObj, *Error) {
	c := &contentObj{source: t.sourceApplication.Clone(), id: ContentID(e.newID()), dir: dir, refs: 1}
	next := func() PartID { return PartID("p" + strconv.Itoa(len(c.parts)+1)) }
	for _, part := range snap.Parts {
		p := &partRec{data: part.Data, desc: PartDescriptor{ID: next(), Kind: PartRepresentation, MIME: part.Format, Size: int64(len(part.Data))}}
		if clip.IsOriginalImage(part.Format) {
			if t.originalSizes[part.Format] == 0 || t.originalSizes[part.Format] != part.Size {
				return nil, newErr(CodeInvalidArgument, "received image size differs from admission")
			}
			delete(t.originalSizes, part.Format)
			if err := e.validateReceivedOriginal(ctx, dir, part); err != nil {
				return nil, err
			}
			p.data, p.path, p.sha256, p.desc.Size = nil, part.Path, part.SHA256, part.Size
		}
		if !receiveAllowsPart(false, part.Format, sy) {
			continue
		}
		c.parts = append(c.parts, p)
		c.total += p.desc.Size
	}
	if len(t.originalSizes) != 0 {
		return nil, newErr(CodeInvalidArgument, "an admitted original image is missing")
	}
	if sy.Files {
		for _, f := range snap.Files {
			c.parts = append(c.parts, &partRec{path: f.Path, desc: PartDescriptor{ID: next(), Kind: PartFile, MIME: "application/octet-stream", Name: f.Name, Size: f.Size}})
			c.total += f.Size
		}
	}
	c.owned = c.total + int64(len(c.source.Encode()))
	if c.owned > t.reserved {
		return nil, newErr(CodeLimitExceeded, "received content exceeds its storage reservation")
	}
	return c, nil
}

func (e *Engine) validateReceivedOriginal(ctx context.Context, dir string, part clip.Part) *Error {
	if len(part.Data) != 0 || part.Size == 0 || !validOriginalImageDigest(part.SHA256) {
		return newErr(CodeInvalidArgument, "invalid staged original image")
	}
	if _, ok := receiveChildPath(e.recvDir(), dir); !ok {
		return newErr(CodeInvalidArgument, "invalid received image storage")
	}
	name, ok := receiveChildPath(dir, part.Path)
	if !ok {
		return newErr(CodeInvalidArgument, "invalid received image storage")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return newErr(CodeUnavailable, "cannot open the received image")
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(name)
	if err != nil {
		return newErr(CodeUnavailable, "cannot open the received image")
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != part.Size {
		return newErr(CodeInvalidArgument, "invalid received image storage")
	}
	return validateOriginalImage(ctx, f, part.Format, part.Size)
}

func receiveChildPath(dir, path string) (string, bool) {
	name, err := filepath.Rel(dir, path)
	return name, dir != "" && err == nil && name != "." && filepath.IsLocal(name)
}

// pruneReceiveStaging deletes the receive directory once no part still reads
// from it. A transient original image keeps its own path until lease release.
func (c *contentObj) pruneReceiveStaging(files []clip.File) {
	if c.dir == "" {
		return
	}
	for _, p := range c.parts {
		if p.desc.Kind != PartRepresentation || !clip.IsOriginalImage(p.desc.MIME) {
			continue
		}
		if _, ok := receiveChildPath(c.dir, p.path); ok {
			for _, f := range files {
				if _, ok := receiveChildPath(c.dir, f.Path); ok {
					_ = os.Remove(f.Path)
				}
			}
			return
		}
	}
	_ = os.RemoveAll(c.dir)
	c.dir = ""
}

// admitReceive decides whether an incoming clip is wanted before any byte of
// it is read: the engine must be running, sync on, the sender the clip's own
// origin, the backend's policy must allow some part, the same view must not
// have arrived (or be arriving) through another backend, and room must be
// found. Declining makes the backend read and drop the clip. Making room
// drops the oldest received entries that nobody is using.
func (e *Engine) admitReceive(req receiveRequest) (peerbackend.Admission, bool) {
	adm, result := e.admitReceiveWithResult(req)
	if result != receiveAdmitted {
		return peerbackend.Admission{}, false
	}
	return adm.Admission, true
}

func (e *Engine) admitReceiveWithResult(req receiveRequest) (admission receiveAdmission, result receiveResult) {
	started := time.Now()
	kind := receivePartsKind(req.parts)
	backend := diagnosticBackend(req.backend)
	traceCtx, endTrace := e.startSpan(context.Background(), TraceSpanSpec{
		Name:         "unic.sync.receive",
		Kind:         TraceSpanServer,
		RemoteParent: req.traceParent,
		Backend:      backend,
		ContentKind:  kind,
	})
	outcome, code := DiagnosticResult("rejected"), CodeInvalidArgument
	defer func() {
		if result != receiveAdmitted {
			endTrace(TraceSpanFinish{Result: outcome, Code: code, Backend: backend, ContentKind: kind})
			e.diagnostic(context.Background(), DiagnosticRecord{Stage: "receive", Result: outcome, Code: code, Backend: backend, ContentKind: kind, Duration: time.Since(started)})
			if outcome == "failed" || outcome == "rejected" {
				e.logPipelineFailure(context.Background(), "receive", outcome, backend, kind, code)
			}
		}
	}()
	if req.sourceApplication.Validate() != nil {
		return receiveAdmission{}, receiveRejected
	}
	if req.ctx != nil && req.ctx.Err() != nil {
		outcome, code = "cancelled", CodeCancelled
		return receiveAdmission{}, receiveRejected
	}
	total := req.total
	if total < 0 || len(req.parts) == 0 || req.origin != string(req.source) || req.transfer == "" || req.view == "" {
		return receiveAdmission{}, receiveRejected
	}
	remaining := total
	var originalSizes map[string]int64
	for _, p := range req.parts {
		if p.size < 0 || (!p.file && p.size == 0) || p.size > remaining {
			return receiveAdmission{}, receiveRejected
		}
		remaining -= p.size
		if !p.file && clip.IsOriginalImage(p.mime) {
			if req.backend != BackendTailcat || req.channel != "" || req.ephemeral || p.size > clip.MaxOriginalImageBytes || originalSizes[p.mime] != 0 {
				return receiveAdmission{}, receiveRejected
			}
			if originalSizes == nil {
				originalSizes = make(map[string]int64)
			}
			originalSizes[p.mime] = p.size
		}
	}
	if remaining != 0 {
		return receiveAdmission{}, receiveRejected
	}
	srcKey := string(req.source)
	if req.channel != "" {
		srcKey = "channel:" + req.channel
	}
	key := store.DedupKey{Source: srcKey, Transfer: req.transfer, View: req.view}
	bindingPol := DefaultBindingSyncPolicy()
	if req.channel == "" && !req.ephemeral && req.source != "" {
		if bd, berr := e.st.InstanceBinding(string(req.source), string(req.backend)); berr == nil {
			bindingPol = fromStoreBindingPolicy(bd.Policy)
		}
	}
	e.mu.Lock()
	ok := e.lifecycle.life == LifecycleRunning && e.lifecycle.runtime == RuntimeActive && e.settings.value.Sync.Enabled
	runCtx := e.lifecycle.runCtx
	backendPol := e.policyLocked(req.backend)
	e.mu.Unlock()
	pol := backendPol
	if req.channel == "" && !req.ephemeral && req.source != "" {
		pol = applyBindingReceivePolicy(backendPol, bindingPol)
	}
	filesBlocked := false
	for _, p := range req.parts {
		filesBlocked = filesBlocked || ((p.file || p.mime == directory.MIME) && !pol.Files)
	}
	if !ok || filesBlocked || !allowsAny(req.parts, pol) {
		outcome, code = "policy_filtered", ""
		return receiveAdmission{}, receiveRejected
	}
	id := hedgeIdentity{srcKey, req.transfer}
	var shared *hedgeReceive
	var release func()
	var auditGen int64
	if req.hedgeView != "" {
		var claimed receiveResult
		shared, release, claimed = e.claimHedge(id, req.hedgeView, req.hedgeRoute)
		if claimed != receiveAdmitted {
			return receiveAdmission{}, claimed
		}
		key = hedgeCommitKey(id, req.hedgeView)
		auditGen = shared.auditGen
	} else {
		var claimed receiveResult
		var err error
		release, auditGen, claimed, err = e.claimOrdinaryReceive(key, id)
		if err != nil {
			outcome, code = "failed", CodeInternal
			return receiveAdmission{}, receiveRejected
		}
		if claimed != receiveAdmitted {
			outcome, code = "duplicate", ""
			return receiveAdmission{}, claimed
		}
	}
	sequencedText := req.catchupVersionedText()
	logicalRelease, logicalResult := e.claimCatchupReceive(req, sequencedText)
	if logicalResult != receiveAdmitted {
		release()
		if logicalResult != receiveRejected {
			outcome, code = "duplicate", ""
			if logicalResult == receiveLogicalDuplicate || logicalResult == receiveAlreadyProcessed || req.catchupID != "" && logicalResult == receiveInFlight {
				e.mu.Lock()
				e.auditCatchupReceiveDedup(e.catchup.request(req.source, req.sendSeq, time.Now()).requestTraceID)
				e.mu.Unlock()
			}
		}
		return receiveAdmission{}, logicalResult
	}
	if logicalRelease != nil {
		wireRelease := release
		release = func() {
			wireRelease()
			logicalRelease()
		}
	}
	var fileBytes int64
	for _, p := range req.parts {
		if p.file {
			fileBytes += p.size
		}
	}
	if req.relay != nil {
		auditGen = min(auditGen, req.relay.auditGen)
	}
	cacheBytes := int64(0)
	if e.cs.receivedFiles.file == nil && fileBytes > 0 {
		fits := e.cs.reserveCachedFiles(fileBytes)
		if !fits {
			outcome, code = "rejected", CodeResourceExhausted
			release()
			e.commit(EventResourceWarning)
			return receiveAdmission{}, receiveRejected
		}
		cacheBytes = fileBytes
	}
	reservation := total + int64(len(req.sourceApplication.Encode()))
	if !e.reserveStored(reservation, true) {
		outcome, code = "rejected", CodeResourceExhausted
		if cacheBytes > 0 {
			e.cs.cache.cancel(cacheBytes)
		}
		release()
		e.commit(EventResourceWarning)
		return receiveAdmission{}, receiveRejected
	}
	workCtx := req.ctx
	if workCtx == nil {
		workCtx = runCtx
	}
	commit := &receiveCommitState{}
	if req.lan != nil {
		commit = &req.lan.receiveCommitState
	}
	t := receiveTicket{
		commit:            commit,
		hedge:             shared,
		relay:             req.relay,
		lan:               req.lan,
		workCtx:           workCtx,
		runCtx:            runCtx,
		sourceApplication: req.sourceApplication.Clone(),
		traceCtx:          e.inheritTrace(context.Background(), traceCtx),
		endTrace:          endTrace,
		started:           started,
		kind:              kind,
		backend:           req.backend,
		source:            req.source,
		channel:           req.channel,
		deliveryMode:      req.deliveryMode,
		catchup:           req.catchupID != "",
		catchupText:       sequencedText,
		sendView:          req.view,
		sendSeq:           req.sendSeq,
		sendIntent:        req.sendIntent,
		ephemeral:         req.ephemeral,
		key:               key,
		reserved:          reservation,
		cacheReserved:     cacheBytes,
		originalSizes:     originalSizes,
		backendPolicy:     backendPol,
		admittedPolicy:    pol,
		auditGen:          auditGen,
		auditTransfer:     req.auditTransfer,
	}
	var once sync.Once
	var committed receiveResult
	finish := func(snap clip.Snapshot, dir string, ok bool, cause error) receiveResult {
		once.Do(func() {
			defer release()
			if shared != nil && ok {
				shared.claim.Lock()
				defer shared.claim.Unlock()
				seen, historyCommitted, err := e.st.LookupDedup(key, time.Now().UnixMilli(), e.res.SyncDedupTTL.Milliseconds())
				discarded, discardErr := e.hasRecentDedup(hedgeDiscardKey(id, req.hedgeView))
				switch {
				case shared.discarded.Load() || discarded:
					committed = receiveExplicitlyDiscarded
					e.delivered(t, snap, dir, false, errReceiveDiscarded)
					return
				case err != nil || discardErr != nil:
					e.delivered(t, snap, dir, false, newErr(CodeUnavailable, "receipt unavailable"))
					return
				case seen:
					if allowed, err := e.allowedPeerOn(string(t.backend), string(t.source)); err == nil && allowed {
						if bd, err := e.st.InstanceBinding(string(t.source), string(t.backend)); err == nil && bd.SyncEnabled {
							committed = receiveAlreadyProcessed
							if historyCommitted {
								committed = receiveAlreadyCommittedHistory
							}
						}
					}
					e.delivered(t, snap, dir, false, nil)
					return
				}
			}
			committed = e.delivered(t, snap, dir, ok, cause)
		})
		return committed
	}
	admission = receiveAdmission{
		Admission: peerbackend.Admission{
			Inbox: e.recvDir(),
			Done:  func(snap clip.Snapshot, dir string, ok bool) { finish(snap, dir, ok, nil) },
			Fail:  func(cause error) { finish(clip.Snapshot{}, "", false, cause) },
		},
		finish: finish,
	}
	admission.Complete = func(snap clip.Snapshot, dir string) string {
		switch finish(snap, dir, true, nil) {
		case receiveCommittedHistory, receiveCommittedTemporary, receiveAlreadyCommittedHistory, receiveAlreadyProcessed:
			return "committed"
		case receiveExplicitlyDiscarded:
			return "discarded"
		default:
			return ""
		}
	}
	admission.MarkDiscard = commit.markDiscard
	if shared != nil {
		admission.SharedContext = shared.ctx
		admission.MarkDiscard = shared.markDiscard
		admission.Discard = func() { e.discardHedgeClaim(id, shared, req.backend) }
	}
	return admission, receiveAdmitted
}

// evictOldest drops the oldest received entry that is not in use, reporting
// whether there was one. With needSpace it only considers entries whose
// removal frees storage, i.e. whose content nobody else holds.
func (e *Engine) evictOldest(needSpace bool) bool {
	e.mu.Lock()
	var victim *receipt
	for i, rc := range e.receives.items {
		if needSpace {
			e.cs.mu.Lock()
			shared := rc.c.refs > 1
			e.cs.mu.Unlock()
			if shared {
				continue
			}
		}
		if !rc.locked {
			victim = e.receives.remove(i)
			break
		}
	}
	if victim != nil {
		e.commitObjsLocked([]ObjectRef{{Type: "received", ID: string(victim.ReceiptID)}}, EventReceived)
		e.rescheduleRecvLocked()
	}
	e.mu.Unlock()
	if victim == nil {
		return false
	}
	e.cs.unref(victim.c)
	return true
}

// delivered turns a fully received clip into content and lists it. reserved is
// what Admit set aside.
func (e *Engine) delivered(t receiveTicket, snap clip.Snapshot, dir string, ok bool, cause error) (result receiveResult) {
	outcome, code := DiagnosticResult("failed"), CodeInternal
	defer func() {
		backend := diagnosticBackend(t.backend)
		if t.endTrace != nil {
			t.endTrace(TraceSpanFinish{Result: outcome, Code: code, Backend: backend, ContentKind: t.kind})
		}
		e.diagnostic(context.Background(), DiagnosticRecord{Stage: "receive", Result: outcome, Code: code, Backend: backend, ContentKind: t.kind, Duration: time.Since(t.started)})
		if outcome == "failed" || outcome == "rejected" {
			e.logPipelineFailure(context.Background(), "receive", outcome, backend, t.kind, code)
		}
	}()
	peer, reserved := t.peer(), t.reserved
	cacheRemaining := t.cacheReserved
	if t.cacheReserved > 0 {
		defer func() { e.cs.cache.cancel(cacheRemaining) }()
	}
	giveBack := func(n int64) {
		e.cs.releaseStored(n)
	}
	e.mu.Lock()
	enabled := e.settings.value.Sync.Enabled
	sy := t.admittedPolicy
	workCtx := t.workCtx
	running := e.lifecycle.life == LifecycleRunning && e.lifecycle.runtime == RuntimeActive && e.lifecycle.runCtx == t.runCtx && workCtx.Err() == nil
	e.mu.Unlock()
	if !ok || !running || !enabled {
		if !running {
			outcome, code = "cancelled", CodeCancelled
		} else if !enabled {
			outcome, code = "policy_filtered", ""
		} else {
			outcome, code = receiveFailureOutcome(cause)
		}
		giveBack(reserved)
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
		return
	}

	c, buildErr := e.receiveContent(workCtx, t, snap, dir, sy)
	if buildErr != nil {
		outcome, code = diagnosticOutcome(buildErr)
		giveBack(reserved)
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
		return
	}
	if err := e.verifyDirectory(workCtx, c); err != nil {
		outcome, code = diagnosticOutcome(err)
		giveBack(reserved)
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
		return
	}
	if len(c.parts) == 0 {
		outcome, code = "policy_filtered", ""
		giveBack(reserved)
		if c.dir != "" {
			_ = os.RemoveAll(c.dir)
		}
		return
	}
	giveBack(reserved - c.owned)
	e.cs.mu.Lock()
	e.cs.contents[c.id] = c
	e.cs.mu.Unlock()
	clipboardEcho := e.clipboardEchoFromPeer(workCtx, c, peer, t.ephemeral)
	origin := pipelineOrigin{kind: "remote_device", deviceID: peer}
	if t.channel != "" {
		origin = pipelineOrigin{kind: "external", pluginID: string(t.backend)}
	}
	processed, err := e.processContent(workCtx, pipelineReceived, c, origin)
	if err != nil {
		outcome, code = diagnosticOutcome(err)
		return // processContent released the input and any prepared replacement
	}
	c = processed.c
	defer e.cs.unref(c)
	oldOwned := c.owned
	defer func() {
		for _, p := range c.parts {
			if p.cache != "" {
				cacheRemaining -= p.desc.Size
			}
		}
	}()
	if ferr := e.finalizeReceivedFiles(workCtx, c); ferr != nil {
		outcome, code = diagnosticOutcome(ferr)
		giveBack(oldOwned - c.owned)
		e.auditRecordReceive(t, c, processed.auditRecs, processed.policy, "", ferr)
		return
	}
	giveBack(oldOwned - c.owned)
	c.pruneReceiveStaging(snap.Files)
	e.cs.mu.Lock()
	desc := e.cs.descriptor(c)
	e.cs.mu.Unlock()

	var prepared *preparedHistory
	if processed.policy.Persist {
		var perr *Error
		prepared, perr = e.prepareHistory(workCtx, processed)
		if perr != nil {
			outcome, code = diagnosticOutcome(perr)
			e.auditRecordReceive(t, c, processed.auditRecs, processed.policy, "", perr)
			return
		}
		defer prepared.discard(e.hist.dir)
	}
	result, failure := e.publishReceived(t, processed, prepared, desc, clipboardEcho)
	outcome, code = diagnosticOutcome(failure)
	return result
}

func (t receiveTicket) peer() DeviceID {
	if t.channel != "" {
		return ""
	}
	return t.source
}

// publishReceived orders the final policy check, durable commit and receipt
// publication. Source preparation and host file callbacks have already run.
func (e *Engine) publishReceived(t receiveTicket, processed *processedContent, prepared *preparedHistory, desc ContentDescriptor, clipboardEcho clipboardEchoReceipt) (receiveResult, *Error) {
	c, peer := processed.c, t.peer()
	var hid HistoryID
	if prepared != nil {
		hid = HistoryID(prepared.item.ID)
	}
	dedup := e.dedupRecord(t.key)
	if t.backend == BackendTailcat && t.channel == "" && !t.ephemeral {
		dedup.SendSeq = t.sendSeq
		dedup.SendView = t.sendView
	}
	if t.relay != nil && t.hedge == nil {
		dedup.RelaySignature = t.relay.signature
	}

	now := time.Now()
	deliveryMode := t.deliveryMode
	if deliveryMode == "" {
		deliveryMode = DeliveryLive
	}
	rc := &receipt{c: c, backend: t.backend, traceCtx: t.traceCtx, expires: now.Add(e.res.ReceivedTTL), auditGen: t.auditGen, ReceivedContent: ReceivedContent{
		ReceiptID: ReceiptID(e.newID()), Content: desc, PeerID: peer, ChannelID: t.channel, ReceivedAtMs: now.UnixMilli(),
		ExpiresAtMs: now.Add(e.res.ReceivedTTL).UnixMilli(), ApplyState: ApplyAvailable, HistoryID: hid, DeliveryMode: deliveryMode,
		SendSeq: t.sendSeq, SendIntent: t.sendIntent,
	}}
	// Hold the state lock from the last policy check through receipt publication.
	// The staged files and host-owned output are ready before entering the gate.
	e.commitGate.RLock()
	e.publishMu.Lock()
	if prepared != nil {
		e.hist.mu.Lock()
	}
	e.mu.Lock()
	victimIndex, autoApply, commitFailure := e.selectRecvSlotLocked(t)
	var evictions []historyEviction
	if commitFailure == nil {
		if prepared != nil {
			evictions, commitFailure = e.commitPreparedHistoryLocked(t.workCtx, processed, prepared, &dedup, true)
		} else if err := e.st.CommitReceive(t.workCtx, dedup); err != nil {
			commitFailure = historyStoreErr(err)
		}
	}
	if prepared != nil {
		e.hist.mu.Unlock()
	}
	if commitFailure != nil {
		result := receiveRejected
		if t.commit.discarded {
			result = receiveExplicitlyDiscarded
		}
		e.mu.Unlock()
		e.publishMu.Unlock()
		e.commitGate.RUnlock()
		e.auditRecordReceive(t, c, processed.auditRecs, processed.policy, "", commitFailure)
		return result, commitFailure
	}
	request := e.catchup.request(peer, t.sendSeq, time.Now())
	if t.catchup || t.catchupText && request.candidateID != "" {
		t.catchup = true
		t.catchupTraceID = request.requestTraceID
		rc.catchup, rc.catchupClipboard = true, request.clipboardCheckpoint
	} else {
		e.catchup.advanceReceive()
		e.deferCatchupApplicationsLocked()
	}
	rc.auditTraceID = e.auditRecordReceive(t, c, processed.auditRecs, processed.policy, hid, nil)
	e.deferCatchupApplicationLocked(rc)
	e.cs.retain(c) // Received has its own reference before processing ends
	refs := []ObjectRef{{Type: "received", ID: string(rc.ReceiptID)}}
	rc.AutoApply = autoApply
	victim := e.receives.publish(rc, victimIndex)
	if victim != nil {
		refs = append(refs, ObjectRef{Type: "received", ID: string(victim.ReceiptID)})
	}
	var stagingDir string
	if hid != "" {
		stagingDir, c.dir = c.dir, ""
		e.publishHistoryLocked(hid, evictions)
	}
	e.clipboard.rememberEcho(clipboardEcho, time.Now())
	if t.hedge != nil {
		t.hedge.markCommitted()
	}
	if t.relay != nil {
		t.relay.committed = true
	}
	t.commit.committed = true
	e.commitObjsLocked(refs, EventReceived)
	e.rescheduleRecvLocked()
	e.mu.Unlock()
	e.publishMu.Unlock()
	e.commitGate.RUnlock()
	if victim != nil {
		e.cs.unref(victim.c)
	}
	if stagingDir != "" {
		_ = os.RemoveAll(stagingDir)
	}
	if hid != "" {
		e.recordHistoryEvictions(t.auditGen, evictions)
		e.enqueueCommitEnrichment(t.auditGen, string(hid), string(historyKindOf(processed.item.Type)), processed.policy.Tags)
		e.notifyObservers(plugin.EventCommitted, string(hid))
		e.publishCue(hid, processed)
	}
	if hid != "" {
		return receiveCommittedHistory, nil
	}
	return receiveCommittedTemporary, nil
}

// lanReceiveAuthorized checks the revision from the authenticated
// introduction and the current receive policy before a commit. Engine.mu is
// held by the caller.
func (e *Engine) lanReceiveAuthorized(t receiveTicket) (bool, error) {
	d, err := e.st.Device(string(t.source))
	if err != nil || d.Trust != store.TrustTrusted {
		return false, err
	}
	b, err := e.st.InstanceBinding(string(t.source), string(t.backend))
	if err != nil || b.State != store.BindingAuthorized || !b.SyncEnabled || b.ID != t.lan.bindingID {
		return false, err
	}
	policy := applyBindingReceivePolicy(e.policyLocked(t.backend), fromStoreBindingPolicy(b.Policy))
	return uint64(d.Revision+b.AuthRevision) == t.lan.revision && policy == t.admittedPolicy && e.settings.value.Sync.LanDirect.Enabled, nil
}

// selectRecvSlotLocked checks current authorization and returns the oldest
// replaceable receipt's index or -1 for an empty slot. The caller keeps mu
// held until it publishes the receipt.
func (e *Engine) selectRecvSlotLocked(t receiveTicket) (int, bool, *Error) {
	live := e.lifecycle.life == LifecycleRunning && e.lifecycle.runtime == RuntimeActive && e.settings.value.Sync.Enabled &&
		e.lifecycle.runCtx == t.runCtx && e.policyLocked(t.backend) == t.backendPolicy && t.workCtx.Err() == nil &&
		(t.hedge == nil || !t.hedge.discarded.Load()) && (t.relay == nil || !t.relay.discarded.Load()) && !t.commit.discarded
	if !live {
		return -1, false, newErr(CodePermissionDenied, "receive authorization changed")
	}
	allowed, autoApply := e.receiveRouteAllowedLocked(t)
	if !allowed {
		return -1, false, newErr(CodePermissionDenied, "receive authorization changed")
	}
	if index, ok := e.receives.availableSlot(e.res.MaxReceived); ok {
		return index, autoApply, nil
	}
	e.commitLocked(EventResourceWarning)
	return -1, false, newErr(CodeResourceExhausted, "all received items are in use")
}

func (e *Engine) receiveRouteAllowedLocked(t receiveTicket) (allowed, autoApply bool) {
	switch {
	case t.ephemeral:
		return true, false
	case t.channel != "":
		ch, err := e.st.Channel(t.channel)
		return err == nil && ch.Enabled && PluginID(ch.InstanceID) == t.backend, ch.AutoApply
	case t.lan != nil:
		allowed, err := e.lanReceiveAuthorized(t)
		return err == nil && allowed, false
	}
	device, err := e.st.Device(string(t.source))
	if err != nil || device.Trust != store.TrustTrusted {
		return false, false
	}
	binding, err := e.st.InstanceBinding(string(t.source), string(t.backend))
	if err != nil || binding.State != store.BindingAuthorized || !binding.SyncEnabled {
		return false, false
	}
	current := applyBindingReceivePolicy(t.backendPolicy, fromStoreBindingPolicy(binding.Policy))
	return current == t.admittedPolicy, false
}

// rescheduleRecvLocked arms the timer for the next expiry. e.mu must be held.
func (e *Engine) rescheduleRecvLocked() {
	e.receives.scheduleExpiry(e.expireReceived)
}

func (e *Engine) expireReceived() {
	now := time.Now()
	e.mu.Lock()
	gone := e.receives.expire(now)
	if len(gone) > 0 {
		var refs []ObjectRef
		for _, r := range gone {
			refs = append(refs, ObjectRef{Type: "received", ID: string(r.ReceiptID)})
		}
		e.commitObjsLocked(refs, EventReceived)
	}
	e.rescheduleRecvLocked()
	e.mu.Unlock()
	for _, r := range gone {
		e.cs.unref(r.c)
	}
}

// autoApplySupersededLocked checks both completed applications and coalesced
// arrivals from the same device. It does not use the remote clock or affect
// manual use. The received list is bounded by the Engine's resource policy.
func (e *Engine) autoApplySupersededLocked(r *receipt, now time.Time) bool {
	if r.PeerID == "" || r.SendSeq == 0 {
		return false
	}
	if r.SendSeq < e.clipboard.lastAutoAppliedSeq[r.PeerID] {
		return true
	}
	for _, newer := range e.receives.items {
		if newer.PeerID == r.PeerID && newer.SendSeq > r.SendSeq &&
			newer.ApplyState == ApplyAvailable && now.Before(newer.expires) &&
			e.clipboard.appliable(newer.c, e.policyLocked(newer.backend)) {
			return true
		}
	}
	return false
}

// receivedLocked lists the entries that have not expired, newest first.
func (e *Engine) receivedLocked(now time.Time) []ReceivedContent {
	out := make([]ReceivedContent, 0, len(e.receives.items))
	for _, r := range slices.Backward(e.receives.items) {
		if r.locked || now.Before(r.expires) { // being applied keeps an entry listed
			item := r.ReceivedContent
			item.AutoApplySuperseded = e.catchupApplyReasonLocked(r) != "" || e.autoApplySupersededLocked(r, now)
			out = append(out, item)
		}
	}
	return out
}

// ListReceived returns what arrived and is still listed, newest first.
func (e *Engine) ListReceived(ctx context.Context) ([]ReceivedContent, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	e.mu.Lock()
	rs := e.receivedLocked(time.Now())
	e.mu.Unlock()
	for i := range rs {
		rs[i].Content = rs[i].Content.clone()
	}
	return rs, nil
}

// DismissReceived removes an entry from the list. Dismissing one that is gone
// succeeds. Content a host has retained stays available to it.
func (e *Engine) DismissReceived(ctx context.Context, id ReceiptID) error {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	e.mu.Lock()
	index, gone := e.receives.find(id)
	if gone != nil {
		if gone.locked {
			e.mu.Unlock()
			return newErr(CodeInUse, "the received item is in use")
		}
		e.receives.remove(index)
		e.commitObjsLocked([]ObjectRef{{Type: "received", ID: string(id)}}, EventReceived)
		e.rescheduleRecvLocked()
	}
	e.mu.Unlock()
	if gone != nil {
		e.cs.unref(gone.c)
	}
	return nil
}
