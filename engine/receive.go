package engine

import (
	"context"
	"os"
	"path/filepath"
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

func (e *Engine) recvDir() string { return filepath.Join(e.opts.InboxDir, recvDirName) }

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

// lanReceiveCommit orders a local clipboard discard against publication.
// Engine.mu protects both flags.
type lanReceiveCommit struct {
	bindingID string
	revision  uint64
	discarded bool
	committed bool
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

// allowsAny reports whether the policy lets at least one of the parts through.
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
	ok := e.life == LifecycleRunning && e.runtime == RuntimeActive && e.settings.Value.Sync.Enabled
	runCtx := e.runCtx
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
		e.mu.Lock()
		_, inflight := e.dedupInflight[key]
		if inflight || e.hedgeReceives[id] != nil {
			e.mu.Unlock()
			outcome, code = "duplicate", ""
			return receiveAdmission{}, receiveInFlight
		}
		seen, historyCommitted, conflictingHedge, err := e.st.LookupOrdinaryReceiveDedup(key, time.Now().UnixMilli(), e.res.SyncDedupTTL.Milliseconds())
		if err != nil || seen || conflictingHedge {
			e.mu.Unlock()
			if err != nil {
				outcome, code = "failed", CodeInternal
				return receiveAdmission{}, receiveRejected
			}
			outcome, code = "duplicate", ""
			if conflictingHedge {
				return receiveAdmission{}, receiveRejected
			}
			if historyCommitted {
				return receiveAdmission{}, receiveAlreadyCommittedHistory
			}
			return receiveAdmission{}, receiveAlreadyProcessed
		}
		e.dedupInflight[key] = struct{}{}
		auditGen = e.auditGeneration()
		e.mu.Unlock()
		release = func() {
			e.mu.Lock()
			delete(e.dedupInflight, key)
			e.mu.Unlock()
		}
	}
	sequencedText := req.catchupVersionedText()
	logicalRelease, logicalResult := e.claimCatchupReceive(req, sequencedText)
	if logicalResult != receiveAdmitted {
		release()
		if logicalResult != receiveRejected {
			outcome, code = "duplicate", ""
			if logicalResult == receiveLogicalDuplicate || req.catchupID != "" && logicalResult == receiveInFlight {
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
	var hasFileParts bool
	for _, p := range req.parts {
		if p.file {
			fileBytes += p.size
		}
		hasFileParts = hasFileParts || p.file || p.mime == directory.MIME
	}
	if req.relay != nil {
		auditGen = min(auditGen, req.relay.auditGen)
	}
	cacheBytes := int64(0)
	if e.opts.StoreReceivedFile == nil && fileBytes > 0 {
		fits := e.reserveCachedFiles(fileBytes)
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
			e.cache.cancel(cacheBytes)
		}
		release()
		e.commit(EventResourceWarning)
		return receiveAdmission{}, receiveRejected
	}
	workCtx := req.ctx
	if workCtx == nil {
		workCtx = runCtx
	}
	t := receiveTicket{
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
	if req.lan != nil || shared != nil || len(originalSizes) != 0 || hasFileParts && e.opts.StoreReceivedFile != nil {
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
	}
	if req.lan != nil {
		admission.MarkDiscard = func() bool {
			if req.lan.committed {
				return false
			}
			req.lan.discarded = true
			return true
		}
	}
	if shared != nil {
		admission.SharedContext = shared.ctx
		admission.MarkDiscard = func() bool {
			if shared.committed.Load() {
				return false
			}
			shared.discarded.Store(true)
			return true
		}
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
	for i, rc := range e.recv {
		if needSpace {
			e.cs.mu.Lock()
			shared := rc.c.refs > 1
			e.cs.mu.Unlock()
			if shared {
				continue
			}
		}
		if !rc.locked {
			victim = rc
			e.recv = append(e.recv[:i:i], e.recv[i+1:]...)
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
	peer, reserved := t.source, t.reserved
	cacheRemaining := t.cacheReserved
	if t.cacheReserved > 0 {
		defer func() { e.cache.cancel(cacheRemaining) }()
	}
	if t.channel != "" {
		peer = "" // a channel is not a device
	}
	giveBack := func(n int64) {
		e.cs.mu.Lock()
		e.cs.stored -= n
		e.cs.mu.Unlock()
	}
	e.mu.Lock()
	enabled := e.settings.Value.Sync.Enabled
	sy := t.admittedPolicy
	workCtx := t.workCtx
	running := e.life == LifecycleRunning && e.runtime == RuntimeActive && e.runCtx == t.runCtx && workCtx.Err() == nil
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

	// A list slot is reserved before anything is stored, so that a full list
	// cannot be discovered after the history record and dedup entry exist.
	live := func() bool {
		return e.life == LifecycleRunning && e.runtime == RuntimeActive && e.settings.Value.Sync.Enabled &&
			e.runCtx == t.runCtx && e.policyLocked(t.backend) == t.backendPolicy && workCtx.Err() == nil &&
			(t.hedge == nil || !t.hedge.discarded.Load()) && (t.relay == nil || !t.relay.discarded.Load()) && (t.lan == nil || !t.lan.discarded)
	}
	allowed := func() (bool, error) {
		if t.lan != nil {
			return e.lanReceiveAuthorized(t)
		}
		ok, err := e.allowedPeerOn(string(t.backend), string(peer))
		if !ok || err != nil || (t.hedge == nil && t.relay == nil) {
			return ok, err
		}
		binding, err := e.st.InstanceBinding(string(peer), string(t.backend))
		return err == nil && binding.SyncEnabled, err
	}
	autoApply := false
	switch {
	case t.ephemeral:
		allowed = func() (bool, error) { return true, nil }
	case t.channel != "":
		allowed = func() (bool, error) { return e.channelAllowed(t.backend, t.channel) }
		if ch, cerr := e.st.Channel(t.channel); cerr == nil {
			autoApply = ch.AutoApply
		}
	}
	e.commitGate.RLock()
	defer e.commitGate.RUnlock()
	if !e.reserveRecvSlot(live, allowed) {
		outcome, code = "rejected", CodeResourceExhausted
		e.mu.Lock()
		if t.lan != nil && t.lan.discarded {
			result = receiveExplicitlyDiscarded
		}
		e.mu.Unlock()
		return
	}
	slot := true // a reserved slot is given back unless it is published
	defer func() {
		if slot {
			e.mu.Lock()
			e.recvReserved--
			e.mu.Unlock()
		}
	}()

	var hid HistoryID
	dedup := e.dedupRecord(t.key)
	if t.backend == BackendTailcat && t.channel == "" && !t.ephemeral {
		dedup.SendSeq = t.sendSeq
		dedup.SendView = t.sendView
	}
	if t.relay != nil && t.hedge == nil {
		dedup.RelaySignature = t.relay.signature
	}
	if processed.policy.Persist {
		var perr *Error
		if hid, perr = e.persistHistoryAndDetachBlobs(workCtx, processed, &dedup, t.auditGen); perr != nil {
			outcome, code = diagnosticOutcome(perr)
			e.auditRecordReceive(t, c, processed.auditRecs, processed.policy, "", perr)
			return // no half-published entry; the receive fails without a record
		}
		c.pruneReceiveStaging(nil)
	} else if err := e.st.PutDedup(dedup); err != nil {
		return // the receive is not recorded as done, so it is not delivered either
	}
	now := time.Now()
	deliveryMode := t.deliveryMode
	if deliveryMode == "" {
		deliveryMode = DeliveryLive
	}
	rc := &receipt{c: c, backend: t.backend, traceCtx: t.traceCtx, expires: now.Add(e.res.ReceivedTTL), auditGen: t.auditGen, ReceivedContent: ReceivedContent{
		ReceiptID: ReceiptID(e.newID()), Content: desc, PeerID: peer, ChannelID: t.channel, AutoApply: autoApply, ReceivedAtMs: now.UnixMilli(),
		ExpiresAtMs: now.Add(e.res.ReceivedTTL).UnixMilli(), ApplyState: ApplyAvailable, HistoryID: hid, DeliveryMode: deliveryMode,
		SendSeq: t.sendSeq, SendIntent: t.sendIntent,
	}}
	// The commit point: state and trust may have moved on while the record was
	// written, in which case the record and the dedup entry are taken back.
	e.mu.Lock()
	trusted, trustErr := allowed()
	var commitFailure *Error
	switch {
	case !live() || trustErr != nil || !trusted:
		commitFailure = newErr(CodePermissionDenied, "receive authorization changed")
	case dedup.SendSeq != 0:
		if err := e.st.ConfirmPeerReceiveSequence(string(peer), dedup.SendSeq); err != nil {
			commitFailure = historyStoreErr(err)
		}
	}
	if commitFailure != nil {
		outcome, code = diagnosticOutcome(commitFailure)
		if t.lan != nil && t.lan.discarded {
			result = receiveExplicitlyDiscarded
		}
		e.mu.Unlock()
		if hid != "" {
			e.rollbackReceivedHistory(hid, t.key)
		} else {
			_ = e.st.DeleteDedup(t.key)
		}
		e.auditRecordReceive(t, c, processed.auditRecs, processed.policy, "", commitFailure)
		return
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
	e.cs.mu.Lock()
	c.refs++ // Received has its own reference before processing ends
	e.cs.mu.Unlock()
	e.recvReserved--
	slot = false
	e.recv = append(e.recv, rc)
	e.rememberClipboardEchoLocked(clipboardEcho, time.Now())
	if t.hedge != nil {
		t.hedge.committed.Store(true)
	}
	if t.relay != nil {
		t.relay.committed = true
	}
	if t.lan != nil {
		t.lan.committed = true
	}
	e.commitObjsLocked([]ObjectRef{{Type: "received", ID: string(rc.ReceiptID)}}, EventReceived)
	e.rescheduleRecvLocked()
	e.mu.Unlock()
	if hid != "" {
		e.enqueueCommitEnrichment(t.auditGen, string(hid), string(historyKindOf(processed.item.Type)), processed.policy.Tags)
		e.notifyObservers(plugin.EventCommitted, string(hid))
		e.publishCue(hid, processed)
	}
	outcome, code = "succeeded", ""
	if hid != "" {
		return receiveCommittedHistory
	}
	return receiveCommittedTemporary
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
	return uint64(d.Revision+b.AuthRevision) == t.lan.revision && policy == t.admittedPolicy && e.settings.Value.Sync.LanDirect.Enabled, nil
}

// reserveRecvSlot sets one place in the received list aside, making room by
// dropping the oldest entry nobody is applying. It fails, without side
// effects, if the engine moved on, the sender is no longer trusted or every
// entry is in use.
func (e *Engine) reserveRecvSlot(live func() bool, allowed func() (bool, error)) bool {
	for {
		e.mu.Lock()
		trusted, err := allowed()
		if !live() || err != nil || !trusted {
			e.mu.Unlock()
			return false
		}
		if len(e.recv)+e.recvReserved < e.res.MaxReceived {
			e.recvReserved++
			e.mu.Unlock()
			return true
		}
		e.mu.Unlock()
		if !e.evictOldest(false) {
			e.commit(EventResourceWarning)
			return false
		}
	}
}

// rescheduleRecvLocked arms the timer for the next expiry. e.mu must be held.
func (e *Engine) rescheduleRecvLocked() {
	if e.recvTimer != nil {
		e.recvTimer.Stop()
		e.recvTimer = nil
	}
	if len(e.recv) == 0 {
		return
	}
	next := e.recv[0].expires
	for _, r := range e.recv {
		if r.expires.Before(next) {
			next = r.expires
		}
	}
	e.recvTimer = time.AfterFunc(time.Until(next), e.expireReceived)
}

func (e *Engine) expireReceived() {
	now := time.Now()
	e.mu.Lock()
	var gone []*receipt
	keep := e.recv[:0:0]
	for _, r := range e.recv {
		if !r.locked && !now.Before(r.expires) {
			gone = append(gone, r)
		} else {
			keep = append(keep, r)
		}
	}
	e.recv = keep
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
	if r.SendSeq < e.lastAutoAppliedSeq[r.PeerID] {
		return true
	}
	for _, newer := range e.recv {
		if newer.PeerID == r.PeerID && newer.SendSeq > r.SendSeq &&
			newer.ApplyState == ApplyAvailable && now.Before(newer.expires) &&
			e.appliable(newer.c, e.policyLocked(newer.backend)) {
			return true
		}
	}
	return false
}

// receivedLocked lists the entries that have not expired, newest first.
func (e *Engine) receivedLocked(now time.Time) []ReceivedContent {
	out := make([]ReceivedContent, 0, len(e.recv))
	for i := len(e.recv) - 1; i >= 0; i-- {
		if r := e.recv[i]; r.locked || now.Before(r.expires) { // being applied keeps an entry listed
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
		rs[i].Content.Parts = append([]PartDescriptor{}, rs[i].Content.Parts...)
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
	var gone *receipt
	for i, r := range e.recv {
		if r.ReceiptID == id {
			if r.locked {
				e.mu.Unlock()
				return newErr(CodeInUse, "the content is being applied")
			}
			gone = r
			e.recv = append(e.recv[:i:i], e.recv[i+1:]...)
			break
		}
	}
	if gone != nil {
		e.commitObjsLocked([]ObjectRef{{Type: "received", ID: string(id)}}, EventReceived)
		e.rescheduleRecvLocked()
	}
	e.mu.Unlock()
	if gone != nil {
		e.cs.unref(gone.c)
	}
	return nil
}
