package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/plugin"
)

// ---- DTOs ----

// ObserveMode is what an observation reports.
type ObserveMode string

const (
	ObserveBaseline ObserveMode = "baseline" // the clipboard as it is; nothing is sent
	ObserveChange   ObserveMode = "change"   // the clipboard changed
)

// Observation reports the host's clipboard to the engine. A host starts
// observing with a fresh random Epoch and a baseline at Sequence 1, then
// counts up. LeaseID leases the current clipboard content (ImportContent);
// empty means an empty clipboard. The host releases the lease afterwards.
type Observation struct {
	Epoch    string
	Sequence uint64
	Mode     ObserveMode
	LeaseID  LeaseID
	// CopyID identifies a stable native clipboard snapshot within Epoch. Leave
	// it empty if the host cannot distinguish copies from repeated reads.
	CopyID string `json:",omitempty"`
	// LocalOnly retains an ambiguous post-write change under the ordinary
	// history policy without dispatching it to a sync backend.
	LocalOnly bool `json:",omitempty"`
	// UserInitiated skips recent peer content matching for an explicit
	// clipboard read and retries a baseline kept local by that comparison.
	UserInitiated bool `json:",omitempty"`
	// CancelOnContext binds new submission work to the host's cancellation
	// context. A duplicate observation does not acquire work it did not start.
	CancelOnContext bool `json:",omitempty"`
	// AppliedToken marks an observation the host knows is the echo of its own
	// write for that apply ticket. Never set it just because the time fits.
	AppliedToken ApplyToken
}

// Disposition tells what the engine did with an observation.
type Disposition string

const (
	DispBaseline  Disposition = "baseline"
	DispUnchanged Disposition = "unchanged" // same content as the baseline
	DispEmpty     Disposition = "empty"     // the clipboard was cleared
	DispEcho      Disposition = "echo"      // the write of a remote content
	DispSubmitted Disposition = "submitted"
	DispLocalOnly Disposition = "local_only"
	DispPreparing Disposition = "preparing"
	DispDisabled  Disposition = "disabled" // sync is paused or this content is not enabled
	DispNoTargets Disposition = "no_targets"
	DispTooLarge  Disposition = "too_large" // over the configured limits
)

// ObservationResult is the answer to an observation. Every disposition other
// than an error advances the observation. Preparing admits asynchronous
// directory work; its baseline completes with that work. No reconnect replay occurs.
type ObservationResult struct {
	Disposition Disposition
	OperationID OperationID // set for DispSubmitted
	HistoryID   HistoryID   `json:",omitempty"` // set for a persisted observation
}

// ApplyToken identifies one application of received content.
type ApplyToken string

// ApplyRequest asks to put received content to use. ExpectedEpoch and
// ExpectedSequence are the host's latest observation: if the clipboard moved
// on since, the request conflicts instead of overwriting a newer copy.
type ApplyRequest struct {
	ReceiptID        ReceiptID
	ExpectedEpoch    string
	ExpectedSequence uint64
	Automatic        bool // enforce peer send ordering for this automatic write
}

// ApplyTicket entitles the host to write the content. LeaseID keeps it
// readable (and its files in place) until the host releases it; a host that
// put files on the clipboard keeps the lease until they are replaced.
type ApplyTicket struct {
	Token     ApplyToken
	ContentID ContentID
	LeaseID   LeaseID
}

// ApplyOutcome is how an application ended.
type ApplyOutcome string

const (
	ApplyOutcomeApplied  ApplyOutcome = "applied"
	ApplyOutcomeFailed   ApplyOutcome = "failed"
	ApplyOutcomeDeferred ApplyOutcome = "deferred" // the host will try later (needs a fresh ticket)
)

// ApplyResult closes a ticket. For applied, BaselineLeaseID leases what the
// host read back from the clipboard after writing (empty if it reads empty),
// and Epoch/Sequence is the observation number this baseline takes.
type ApplyResult struct {
	Token           ApplyToken
	Outcome         ApplyOutcome
	BaselineLeaseID LeaseID
	Epoch           string
	Sequence        uint64
	CopyID          string `json:",omitempty"` // verified native copy ID of the read-back baseline
	ErrorCode       string // a stable code from the host, for failed; no platform text
}

// ---- state ----

// clipboardState owns observation, application, peer echo, and automatic
// application ordering. Engine.mu protects its fields. Admission takes
// admissionMu before Engine.mu to serialize observation and application.
type clipboardState struct {
	admissionMu        sync.Mutex
	observation        observation
	application        clipboardApplication
	lastAutoAppliedSeq map[DeviceID]uint64
	echoReceipts       []clipboardEchoReceipt // oldest first
}

func (s *clipboardState) version() (string, uint64) {
	return s.observation.epoch, s.observation.seq
}

func (s *clipboardState) resetObservation() {
	s.observation = observation{}
}

func (s *clipboardState) clearEchoReceipts() {
	s.echoReceipts = nil
}

func (s *clipboardState) forgetPeer(peer DeviceID) {
	delete(s.lastAutoAppliedSeq, peer)
}

func (s *clipboardState) recordAutomaticApply(t *applyTicket) {
	if !t.automatic || t.rc == nil || t.rc.PeerID == "" || t.rc.SendSeq <= s.lastAutoAppliedSeq[t.rc.PeerID] {
		return
	}
	if s.lastAutoAppliedSeq == nil {
		s.lastAutoAppliedSeq = make(map[DeviceID]uint64)
	}
	s.lastAutoAppliedSeq[t.rc.PeerID] = t.rc.SendSeq
}

// clipboardApplication owns the single application slot and the most recent
// completion. Engine.mu protects both.
type clipboardApplication struct {
	active    *applyTicket
	completed applyDone
}

func (a *clipboardApplication) start(t *applyTicket) {
	a.active = t
	if t.rc != nil {
		t.rc.setApplication(ApplyApplying)
	}
}

func (a *clipboardApplication) invalidate() *applyTicket {
	t := a.active
	if t == nil || t.dead {
		return nil
	}
	t.dead = true
	t.ended = time.Now()
	if t.rc != nil {
		t.rc.setApplication(ApplyAvailable)
	}
	return t
}

func (a *clipboardApplication) complete(state ApplyState, params [32]byte) {
	t := a.active
	if t.rc != nil && !t.dead {
		t.rc.setApplication(state)
	}
	a.active = nil
	a.completed = applyDone{token: t.token, params: params}
	if state == ApplyApplied {
		a.completed.history = t.history
	}
}

func (a *clipboardApplication) snapshot() *ActiveApply {
	t := a.active
	if t == nil {
		return nil
	}
	if t.history != "" {
		return &ActiveApply{Kind: ApplyKindHistory, HistoryID: t.history, ContentID: t.content}
	}
	return &ActiveApply{Kind: ApplyKindReceived, ReceiptID: t.receipt, ContentID: t.content}
}

func (a *clipboardApplication) claimRestore(token ApplyToken) HistoryID {
	done := &a.completed
	if done.token != token || done.history == "" || done.resent {
		return ""
	}
	done.resent = true
	return done.history
}

type observation struct {
	epoch            string
	seq              uint64
	baseline         string // content key of the clipboard as last seen; "" is empty
	baselineCopyID   string
	baselinePeerEcho bool // the recent peer comparison kept this baseline local
	last             *obsRecord
}

type obsRecord struct {
	directoryCancel func() // supersede pending automatic directory preparation
	seq             uint64
	params          [sha256.Size]byte
	result          ObservationResult
	err             *Error
	done            chan struct{}
	key             string
	copyID          string
	localOnly       bool
	userInitiated   bool
	finished        bool // guarded by Engine.mu
}

type applyTicket struct {
	started            time.Time
	ended              time.Time
	kind               DiagnosticContentKind
	diagnosticRecorded bool
	traceEnd           func(TraceSpanFinish)
	userRestore        bool
	sourceKind         string
	token              ApplyToken
	receipt            ReceiptID
	history            HistoryID // set instead of receipt when applying a stored record
	content            ContentID
	lease              LeaseID
	rc                 *receipt
	auditTraceID       string
	auditAttemptID     string
	automatic          bool
	dirty              bool // a local change happened since BeginApply
	dead               bool // suspended, stopped, or the abilities went away
}

type applyDone struct {
	token   ApplyToken
	params  [sha256.Size]byte
	history HistoryID
	resent  bool
}

// hashContentParts computes the same SHA-256 digest as clip.Snapshot.Hash
// without loading disk-backed representation blobs into memory.
func hashContentParts(parts []*partRec) string {
	if len(parts) == 0 {
		return ""
	}
	var reps []*partRec
	var files []*partRec
	for _, p := range parts {
		if p.desc.Kind == PartFile {
			files = append(files, p)
		} else {
			reps = append(reps, p)
		}
	}
	sort.Slice(reps, func(i, j int) bool { return reps[i].desc.MIME < reps[j].desc.MIME })
	sort.Slice(files, func(i, j int) bool { return files[i].desc.Name < files[j].desc.Name })
	h := sha256.New()
	for _, p := range reps {
		switch {
		case clip.IsOriginalImage(p.desc.MIME):
			_, _ = fmt.Fprintf(h, "P%d:%s:%d:", len(p.desc.MIME), p.desc.MIME, p.desc.Size)
			digest := clip.ImageDigest(p.data, p.sha256)
			h.Write(digest[:])
		case p.data != nil:
			_, _ = fmt.Fprintf(h, "P%d:%s:%d:", len(p.desc.MIME), p.desc.MIME, len(p.data))
			h.Write(p.data)
		case p.path != "":
			_, _ = fmt.Fprintf(h, "P%d:%s:%d:", len(p.desc.MIME), p.desc.MIME, p.desc.Size)
			if f, err := os.Open(p.path); err == nil {
				_, _ = io.CopyN(h, f, p.desc.Size)
				_ = f.Close()
			}
		default:
			_, _ = fmt.Fprintf(h, "P%d:%s:0:", len(p.desc.MIME), p.desc.MIME)
		}
	}
	for _, f := range files {
		_, _ = fmt.Fprintf(h, "F%d:%s:%d:", len(f.desc.Name), f.desc.Name, f.desc.Size)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// contentKey identifies content for de-duplication: equal content gives an
// equal key on every device. Files count by name and size only.
func contentKey(c *contentObj) string {
	if c == nil {
		return ""
	}
	h := hashContentParts(c.parts)
	if directoryReference(c) {
		return h + "/copy/" + c.copyID
	}
	if len(c.fileImagePNG) > 0 {
		return h + "/image/" + fmt.Sprintf("%x", sha256.Sum256(c.fileImagePNG))
	}
	return h
}

// contentOf finds the content of a lease; an empty lease is an empty clipboard.
func (e *Engine) contentOf(lease LeaseID) (*contentObj, *Error) {
	return e.lookupContent(lease, false)
}

func (e *Engine) lookupContent(lease LeaseID, retain bool) (*contentObj, *Error) {
	if lease == "" {
		return nil, nil
	}
	e.cs.mu.Lock()
	defer e.cs.mu.Unlock()
	l := e.cs.leases[lease]
	if l == nil {
		if e.foreign(string(lease)) || e.cs.gone.has(string(lease)) {
			return nil, newErr(CodeResourceExpired, "the lease is no longer valid")
		}
		return nil, newErr(CodeNotFound, "no such lease")
	}
	if retain {
		e.cs.retainLocked(l.c)
	}
	return l.c, nil
}

// newLease gives the caller a lease on c, which must be alive.
func (e *Engine) newLease(c *contentObj) LeaseID {
	e.cs.mu.Lock()
	defer e.cs.mu.Unlock()
	e.cs.retainLocked(c)
	l := LeaseID(e.newID())
	e.cs.leases[l] = &leaseRec{c: c}
	return l
}

// ---- observation ----

// ObserveClipboard tells the engine what the host's clipboard holds. See
// Observation for the protocol. Changes are sent (or not) according to the
// sync settings; the baseline moves in every case that is not an error.
func (e *Engine) ObserveClipboard(ctx context.Context, o Observation) (ObservationResult, error) {
	defer e.emitCancelledApply(ctx)
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return ObservationResult{}, gerr
	}
	defer release()
	if o.Epoch == "" || len(o.Epoch) > 64 || o.Sequence == 0 || len(o.CopyID) > 128 ||
		(o.Mode != ObserveBaseline && o.Mode != ObserveChange) ||
		(o.Mode != ObserveChange && (o.AppliedToken != "" || o.LocalOnly || o.UserInitiated)) || (o.LocalOnly && o.AppliedToken != "") {
		return ObservationResult{}, newErr(CodeInvalidArgument, "invalid observation")
	}
	// Only admission is serialized with application; processing/waiting is not.
	e.clipboard.admissionMu.Lock()
	e.mu.Lock()
	previous := e.clipboard.observation.last
	previousEpoch, previousSequence := e.clipboard.observation.epoch, e.clipboard.observation.seq
	record, err := e.admitObservationLocked(ctx, o)
	if previousEpoch != e.clipboard.observation.epoch || previousSequence != e.clipboard.observation.seq {
		e.deferCatchupApplicationsLocked()
	}
	fresh := record != nil && record != previous
	observationResult := DiagnosticResult("accepted")
	if record != nil && record.finished {
		switch record.result.Disposition {
		case DispBaseline:
			observationResult = "baseline"
		case DispEcho:
			observationResult = "loop_prevented"
		case DispUnchanged, DispEmpty:
			fresh = false
		}
	}
	isDirectory := false
	if c, err := e.contentOf(o.LeaseID); err == nil && c != nil {
		isDirectory = directoryReference(c)
	}
	pending := record != nil && !record.finished
	e.mu.Unlock()
	e.clipboard.admissionMu.Unlock()
	if fresh {
		e.diagnostic(ctx, DiagnosticRecord{Stage: "observe", Result: observationResult, Backend: "none", ContentKind: "unknown"})
	}
	if err != nil {
		return ObservationResult{}, err
	}
	if pending && isDirectory {
		return ObservationResult{Disposition: DispPreparing}, nil
	}
	return waitObservation(ctx, record)
}

func (e *Engine) admitObservationLocked(ctx context.Context, o Observation) (*obsRecord, *Error) {
	params := sha256.Sum256([]byte(string(o.Mode) + "\x00" + string(o.LeaseID) + "\x00" + string(o.AppliedToken) +
		"\x00" + o.CopyID + "\x00" + strconv.FormatBool(o.LocalOnly) + "\x00" + strconv.FormatBool(o.UserInitiated)))
	ob := &e.clipboard.observation
	if record, err := e.checkObservationLocked(o, params); record != nil || err != nil {
		return record, err
	}
	c, err := e.lookupContent(o.LeaseID, true)
	if err != nil {
		return nil, err
	}
	if c != nil {
		defer e.cs.unref(c)
	}
	key := contentKey(c)
	pending := ob.last != nil && !ob.last.finished
	pendingDifferent := pending && (ob.last.key != key || (o.CopyID != "" && ob.last.copyID != o.CopyID))
	if pendingDifferent && ob.last.directoryCancel != nil {
		ob.last.directoryCancel()
	}
	record := &obsRecord{seq: o.Sequence, params: params, done: make(chan struct{}), key: key, copyID: o.CopyID, localOnly: o.LocalOnly, userInitiated: o.UserInitiated}
	finish := func(d Disposition) (*obsRecord, *Error) {
		record.result = ObservationResult{Disposition: d}
		record.finished = true
		e.clipboard.observation.epoch, e.clipboard.observation.seq, e.clipboard.observation.baseline, e.clipboard.observation.last = o.Epoch, o.Sequence, key, record
		if d != DispUnchanged {
			e.clipboard.observation.baselinePeerEcho = false
		}
		if d != DispUnchanged || o.CopyID != "" {
			e.clipboard.observation.baselineCopyID = o.CopyID
		}
		close(record.done)
		return record, nil
	}
	if o.Mode == ObserveBaseline {
		e.killTicketLocked()
		return finish(DispBaseline)
	}
	if o.AppliedToken != "" {
		t := e.clipboard.application.active
		if t == nil || t.token != o.AppliedToken || t.dead {
			return nil, newErr(CodeConflict, "that apply token is not current")
		}
		return finish(DispEcho)
	}
	// Another report of the same native snapshot shares in-flight work. The
	// latest sequence is the one retained for idempotent observation retries.
	if pending && !pendingDifferent && o.CopyID != "" {
		if o.LocalOnly != ob.last.localOnly || o.UserInitiated != ob.last.userInitiated {
			return nil, newErr(CodeConflict, "that copy is already being observed under another policy")
		}
		ob.seq, ob.last.seq, ob.last.params = o.Sequence, o.Sequence, params
		return ob.last, nil
	}
	// A new copy or return from an intervening observation can have the same
	// bytes as the baseline. A local-only change without identity is retained.
	newCopy := o.CopyID != "" && o.CopyID != ob.baselineCopyID
	userRetriesPeerEcho := o.UserInitiated && ob.baselinePeerEcho
	if key == ob.baseline && !pendingDifferent && !newCopy && !userRetriesPeerEcho && (!o.LocalOnly || o.CopyID != "") {
		return finish(DispUnchanged)
	}
	if c == nil {
		if t := e.clipboard.application.active; t != nil {
			t.dirty = true
		}
		return finish(DispEmpty)
	}
	return e.startObservationSubmissionLocked(ctx, o, c, record)
}

func (e *Engine) checkObservationLocked(o Observation, params [32]byte) (*obsRecord, *Error) {
	ob := &e.clipboard.observation
	if ob.epoch == o.Epoch && ob.last != nil && ob.last.seq == o.Sequence {
		if ob.last.params != params {
			return nil, newErr(CodeConflict, "that sequence number was used for another observation")
		}
		return ob.last, nil
	}
	newEpoch := ob.epoch != o.Epoch
	switch {
	case newEpoch && (o.Mode != ObserveBaseline || o.Sequence != 1):
		return nil, newErr(CodeInvalidArgument, "a new epoch starts with a baseline at sequence 1")
	case !newEpoch && o.Sequence <= ob.seq:
		return nil, newErr(CodeConflict, "stale sequence number")
	case !newEpoch && o.Mode == ObserveBaseline:
		return nil, newErr(CodeInvalidArgument, "only the first observation of an epoch is a baseline")
	case e.lifecycle.life != LifecycleRunning:
		return nil, newErr(CodeInvalidState, "the engine is not running")
	case o.Mode != ObserveBaseline && e.lifecycle.runtime == RuntimeSuspended:
		return nil, newErr(CodeSuspended, "the host suspended networking; start a new epoch when resuming")
	}
	return nil, nil
}

func (e *Engine) startObservationSubmissionLocked(ctx context.Context, o Observation, c *contentObj, record *obsRecord) (*obsRecord, *Error) {
	req := submissionCommand{
		requestID:     RequestID("obs:" + string(e.instance) + ":" + o.Epoch + ":" + strconv.FormatUint(o.Sequence, 10)),
		leaseID:       o.LeaseID,
		origin:        OriginClipboard,
		localOnly:     o.LocalOnly,
		userInitiated: o.UserInitiated,
	}
	lifetime := context.Background()
	if o.CancelOnContext {
		lifetime = ctx
	}
	entry, err := e.startSubmissionLocked(lifetime, req)
	if err != nil {
		return nil, err
	} // no admission, so this sequence remains retryable
	sy := e.settings.value.Sync
	if !o.LocalOnly && directoryReference(c) && sy.Enabled && sy.Files && sy.Automatic && sy.Directories.Automatic {
		record.directoryCancel = entry.cancel
	}
	if t := e.clipboard.application.active; t != nil {
		t.dirty = true
	}
	e.clipboard.observation.epoch, e.clipboard.observation.seq, e.clipboard.observation.last = o.Epoch, o.Sequence, record
	e.lifecycle.opWG.Add(1) // admission and Stop share e.mu, including this watcher
	go e.finishObservation(o.Epoch, record, entry)
	return record, nil
}

func (e *Engine) finishObservation(epoch string, record *obsRecord, entry *submissionEntry) {
	defer e.lifecycle.opWG.Done()
	<-entry.done
	result := ObservationResult{HistoryID: entry.history}
	var failure *Error
	var resultCode Code
	legacy := entry.legacyErr()
	if legacy != nil {
		resultCode = legacy.Code
	}
	switch {
	case entry.localOnly && entry.err == nil:
		result.Disposition = DispLocalOnly
	case resultCode == "":
		result.Disposition, result.OperationID = DispSubmitted, entry.id
	case resultCode == CodeNoTargets:
		result.Disposition = DispNoTargets
	case resultCode == CodeSyncDisabled:
		result.Disposition = DispDisabled
	case resultCode == CodeLimitExceeded:
		result.Disposition = DispTooLarge
	default:
		failure = legacy
	}
	e.mu.Lock()
	record.result, record.err, record.finished = result, failure, true
	if failure == nil && e.clipboard.observation.epoch == epoch && e.clipboard.observation.seq == record.seq && e.clipboard.observation.last == record && e.lifecycle.life == LifecycleRunning && e.lifecycle.runtime == RuntimeActive {
		e.clipboard.observation.baseline, e.clipboard.observation.baselineCopyID = record.key, record.copyID
		e.clipboard.observation.baselinePeerEcho = entry.localOnly && !record.localOnly
	}
	close(record.done)
	e.mu.Unlock()
}

func waitObservation(ctx context.Context, record *obsRecord) (ObservationResult, error) {
	select {
	case <-record.done:
		if record.err != nil {
			return record.result, cloneError(record.err)
		}
		return record.result, nil
	case <-ctx.Done():
		return ObservationResult{}, ctxErr(ctx.Err())
	}
}

// ---- application ----

// killTicketLocked marks the application in progress as void and frees its
// receipt. The host still has to report an outcome to free the slot. e.mu held.
func (e *Engine) killTicketLocked() {
	t := e.clipboard.application.invalidate()
	if t == nil {
		return
	}
	e.auditFinishApply(t, ApplyFailed, CodeCancelled)
	e.commitLocked(EventApply, EventReceived)
	e.rescheduleRecvLocked()
}

// killReceivedTicketLocked invalidates a received application when sync is
// paused. A historical application can continue with its local content.
func (e *Engine) killReceivedTicketLocked() {
	if t := e.clipboard.application.active; t != nil && t.history == "" {
		e.killTicketLocked()
	}
}

func (e *Engine) checkApplyHostLocked(suspendedMessage string) *Error {
	switch {
	case e.lifecycle.life != LifecycleRunning:
		return newErr(CodeInvalidState, "the engine is not running")
	case e.lifecycle.runtime == RuntimeSuspended:
		return newErr(CodeSuspended, suspendedMessage)
	}
	switch e.host.Apply {
	case AbilityAvailable:
		return nil
	case AbilityPermissionRequired:
		return newErr(CodePermissionDenied, "the system denies writing the clipboard")
	case AbilityUnavailable:
		return retryable(newErr(CodeUnavailable, "the host cannot write the clipboard now"))
	default:
		return newErr(CodeUnsupported, "the host cannot write the clipboard")
	}
}

func (e *Engine) checkApplySlotLocked(expectedEpoch string, expectedSequence uint64) *Error {
	if e.clipboard.application.active != nil {
		return newErr(CodeInUse, "another application is under way")
	}
	if expectedEpoch != e.clipboard.observation.epoch || (expectedEpoch != "" && expectedSequence != e.clipboard.observation.seq) {
		return newErr(CodeConflict, "the clipboard changed since the last observation")
	}
	return nil
}

// issueApplyTicketLocked occupies the shared slot and publishes its change.
// The caller has checked the slot and holds both clipboard locks.
func (e *Engine) issueApplyTicketLocked(c *contentObj, t *applyTicket) ApplyTicket {
	t.started = time.Now()
	t.kind = diagnosticKind(c)
	t.token = ApplyToken(e.newID())
	t.content = c.id
	t.lease = e.newLease(c)
	e.auditBeginApply(t, c)
	e.clipboard.application.start(t)
	if t.rc != nil {
		e.commitLocked(EventApply, EventReceived)
	} else {
		e.commitLocked(EventApply)
	}
	return ApplyTicket{Token: t.token, ContentID: t.content, LeaseID: t.lease}
}

// BeginApply starts putting received content on the host's clipboard. It
// checks the receipt, the sync settings, the host's abilities and that the
// clipboard did not move on since the host's last observation. Only one
// application can be under way; the receipt cannot be evicted meanwhile.
func (e *Engine) BeginApply(ctx context.Context, req ApplyRequest) (ApplyTicket, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return ApplyTicket{}, gerr
	}
	defer release()
	e.clipboard.admissionMu.Lock()
	e.mu.Lock()

	unlock := func() {
		e.mu.Unlock()
		e.clipboard.admissionMu.Unlock()
	}
	if err := e.checkApplyHostLocked("the host suspended networking"); err != nil {
		unlock()
		return ApplyTicket{}, err
	}
	if !e.settings.value.Sync.Enabled {
		unlock()
		return ApplyTicket{}, newErr(CodeSyncDisabled, "sync is paused")
	}
	if err := e.checkApplySlotLocked(req.ExpectedEpoch, req.ExpectedSequence); err != nil {
		unlock()
		return ApplyTicket{}, err
	}
	_, rc := e.receives.find(req.ReceiptID)
	if rc == nil || !time.Now().Before(rc.expires) {
		unlock()
		return ApplyTicket{}, newErr(CodeNotFound, "no such received content (it may have expired)")
	}
	if req.Automatic && e.deferCatchupApplicationLocked(rc) {
		unlock()
		return ApplyTicket{}, newErr(CodeConflict, "reconnect catch-up cannot replace the current clipboard")
	}
	if req.Automatic && e.autoApplySupersededLocked(rc, time.Now()) {
		unlock()
		return ApplyTicket{}, newErr(CodeConflict, "a newer send from this device takes precedence")
	}
	if !e.appliable(rc.c, e.policyLocked(rc.backend)) {
		unlock()
		return ApplyTicket{}, newErr(CodeUnsupported, "nothing in this content can be applied here")
	}
	parentTrace := rc.traceCtx
	t := &applyTicket{receipt: rc.ReceiptID, rc: rc, automatic: req.Automatic}
	out := e.issueApplyTicketLocked(rc.c, t)
	unlock()
	if parentTrace == nil {
		parentTrace = context.Background()
	}
	_, endTrace := e.startSpan(parentTrace, TraceSpanSpec{Name: "unic.apply", ContentKind: t.kind})
	e.attachApplyTrace(t, t.kind, endTrace)
	return out, nil
}

// appliable reports whether some part can be written by this host under the
// current sync settings. e.mu held.
func (e *Engine) appliable(c *contentObj, sy BackendSyncPolicy) bool {
	for _, p := range c.parts {
		switch {
		case p.desc.Kind == PartFile || p.desc.MIME == directory.MIME:
			if sy.Files && e.host.WriteFiles {
				return true
			}
		case isImageRepresentation(p.desc.MIME):
			if sy.Images && contains(e.host.WriteFormats, p.desc.MIME) {
				return true
			}
		default:
			if sy.Text && contains(e.host.WriteFormats, p.desc.MIME) {
				return true
			}
		}
	}
	return false
}

// ReportApplyResult closes an application. Applied moves the observation
// baseline to what the host read back, so the write is not mistaken for a
// local copy. It conflicts if the clipboard changed meanwhile (the host then
// re-reads the clipboard and observes it as it is) or if the engine voided the
// ticket (suspend, stop, abilities gone). Failed and deferred never move the
// baseline. Reporting the same result again succeeds.
func (e *Engine) ReportApplyResult(ctx context.Context, r ApplyResult) error {
	var diagnostic *DiagnosticRecord
	var endTrace func(TraceSpanFinish)
	var restored bool
	var remoteApplication ProductEvent
	var sourceKind string
	defer func() {
		if restored {
			e.productEvent(ctx, ProductEvent{Name: "history_applied", Result: "succeeded", SourceKind: sourceKind})
		}
		if remoteApplication.Name != "" {
			e.productEvent(ctx, remoteApplication)
		}
		if endTrace != nil && diagnostic != nil {
			endTrace(TraceSpanFinish{Result: diagnostic.Result, Code: diagnostic.Code, ContentKind: diagnostic.ContentKind})
		}
		if diagnostic != nil {
			e.diagnostic(ctx, *diagnostic)
			if e.log != nil {
				e.log.DebugContext(ctx, "pipeline.completed", "stage", "apply", "result", string(diagnostic.Result))
			}
		}
	}()
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	var usedHistory HistoryID
	defer func() {
		if usedHistory != "" {
			e.recordHistoryUsed(usedHistory)
		}
	}()
	switch r.Outcome {
	case ApplyOutcomeApplied, ApplyOutcomeFailed, ApplyOutcomeDeferred:
	default:
		return newErr(CodeInvalidArgument, "unknown outcome")
	}
	if r.Token == "" || len(r.ErrorCode) > 64 || len(r.CopyID) > 128 || (r.CopyID != "" && r.Outcome != ApplyOutcomeApplied) {
		return newErr(CodeInvalidArgument, "invalid apply result")
	}
	e.clipboard.admissionMu.Lock()
	defer e.clipboard.admissionMu.Unlock()
	params := sha256.Sum256([]byte(string(r.Outcome) + "\x00" + string(r.BaselineLeaseID) + "\x00" + r.Epoch + "\x00" +
		strconv.FormatUint(r.Sequence, 10) + "\x00" + r.ErrorCode + "\x00" + r.CopyID))

	e.mu.Lock()
	t := e.clipboard.application.active
	if t == nil || t.token != r.Token {
		defer e.mu.Unlock()
		if e.clipboard.application.completed.token == r.Token && e.clipboard.application.completed.params == params {
			return nil
		}
		return newErr(CodeConflict, "that apply token is not current")
	}
	e.mu.Unlock()

	var key string
	if r.Outcome == ApplyOutcomeApplied {
		c, lerr := e.contentOf(r.BaselineLeaseID)
		if lerr != nil {
			return lerr
		}
		key = contentKey(c)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	finish := func(state ApplyState) {
		result := DiagnosticResult("succeeded")
		code := Code("")
		switch state {
		case ApplyFailed:
			result = "failed"
			code = Code(r.ErrorCode)
			if code == "" {
				code = CodeInternal
			}
		case ApplyDeferred:
			result = "deferred"
			code = Code(r.ErrorCode)
		}
		if t.dead {
			result = "cancelled"
			code = CodeCancelled
		} else {
			e.auditFinishApply(t, state, code)
		}
		diagnostic, endTrace = e.claimApplyDiagnosticLocked(t, result, code)
		restored = t.userRestore && !t.dead && state == ApplyApplied
		sourceKind = t.sourceKind
		if t.rc != nil && t.rc.PeerID != "" && t.rc.ChannelID == "" && !t.dead && state == ApplyApplied {
			remoteApplication = ProductEvent{
				Name:        "remote_content_applied",
				Result:      "succeeded",
				ContentKind: t.kind,
				SourceKind:  "remote",
			}
		}
		e.clipboard.application.complete(state, params)
		e.commitLocked(EventApply, EventReceived)
		e.rescheduleRecvLocked()
	}
	switch r.Outcome {
	case ApplyOutcomeFailed:
		finish(ApplyFailed)
	case ApplyOutcomeDeferred:
		finish(ApplyDeferred)
	default:
		// A host that does not observe the clipboard has no baseline to move.
		observing := e.clipboard.observation.epoch != ""
		if t.dirty || t.dead || r.Epoch != e.clipboard.observation.epoch || (observing && r.Sequence <= e.clipboard.observation.seq) {
			r.ErrorCode = string(CodeConflict)
			finish(ApplyFailed)
			return newErr(CodeConflict, "the clipboard changed while the content was being applied")
		}
		if observing {
			e.clipboard.observation.seq, e.clipboard.observation.baseline, e.clipboard.observation.baselineCopyID, e.clipboard.observation.last = r.Sequence, key, r.CopyID, nil
			e.clipboard.observation.baselinePeerEcho = false
		}
		e.clipboard.recordAutomaticApply(t)
		finish(ApplyApplied)
		if observing {
			e.deferCatchupApplicationsLocked()
		}
		if t.history != "" {
			usedHistory = t.history
			e.notifyObservers(plugin.EventPasted, string(t.history)) // used through the host's UI
		}
	}
	return nil
}
