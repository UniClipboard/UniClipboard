package engine

import (
	"context"
	"crypto/sha256"
	"time"
)

// submissionEntry holds commit metadata only. Neither the entry nor its
// waiters retain content. Engine.mu guards writes until done closes.
type submissionEntry struct {
	stage    string
	cancel   context.CancelFunc
	started  time.Time
	auditGen int64
	hash     [sha256.Size]byte
	done     chan struct{}
	item     ItemID
	history  HistoryID
	id       OperationID
	disp     SyncDisposition // set at commit; empty while processing or failed
	results  []BackendSubmissionResult
	syncErr  *Error        // only disp == SyncFailed
	effect   *ActionEffect // non-nil only for host-intent actions (e.g. open_url)
	err      *Error        // terminal failure before commit
	finished time.Time     // zero while processing; guarded by Engine.mu

	localOnly bool // final capture policy, published with done
}

// legacyErr maps the committed result back to the old SubmitContent contract:
// a commit that happened but sent nothing is still reported as an error there.
func (s *submissionEntry) legacyErr() *Error {
	switch {
	case s.err != nil:
		return cloneError(s.err)
	case s.disp == SyncQueued || s.disp == "":
		return nil
	case s.disp == SyncNoTargets:
		return newErr(CodeNoTargets, "no paired device is connected")
	case s.disp == SyncFailed:
		return cloneError(s.syncErr)
	}
	return newErr(CodeSyncDisabled, "sync is disabled for this content")
}

// result is a content-free snapshot. e.mu must be held unless entry.done is closed.
func (s *submissionEntry) result(id RequestID) SubmissionResult {
	r := SubmissionResult{Stage: s.stage, RequestID: id, Phase: SubmissionProcessing, ItemID: s.item}
	switch {
	case s.finished.IsZero():
	case s.err != nil:
		r.Phase, r.Error = SubmissionFailed, cloneError(s.err)
	default:
		r.Phase, r.HistoryID, r.SyncDisposition, r.OperationID, r.SyncError = SubmissionCommitted, s.history, s.disp, s.id, cloneError(s.syncErr)
		r.BackendResults = cloneResults(s.results)
	}
	return r
}

func (s *submissionEntry) completeEffect(effect *ActionEffect) {
	s.item = ""
	s.stage = "complete"
	s.effect = effect
	s.finished = time.Now()
}

func (s *submissionEntry) complete(history HistoryID, localOnly bool, id OperationID, disp SyncDisposition, results []BackendSubmissionResult, syncErr, failure *Error) {
	switch {
	case id != "":
		s.stage = "sending"
	case failure != nil:
		s.stage = "failed"
	default:
		s.stage = "complete"
	}
	s.history = history
	s.localOnly = localOnly
	s.id = id
	s.disp = disp
	s.results = results
	s.syncErr = syncErr
	s.err = cloneError(failure)
	s.finished = time.Now()
}

// submissionRegistry owns request retention and idempotency. Its caller holds
// Engine.mu. The result remains available to waiters after registry eviction.
type submissionRegistry struct {
	entries map[RequestID]*submissionEntry
}

func (r *submissionRegistry) get(id RequestID) *submissionEntry {
	return r.entries[id]
}

func (r *submissionRegistry) add(id RequestID, entry *submissionEntry) {
	if r.entries == nil {
		r.entries = make(map[RequestID]*submissionEntry)
	}
	r.entries[id] = entry
}

func (r *submissionRegistry) prune(now time.Time, ttl time.Duration) {
	for id, entry := range r.entries {
		if !entry.finished.IsZero() && now.Sub(entry.finished) >= ttl {
			if entry.cancel != nil {
				entry.cancel()
			}
			delete(r.entries, id)
		}
	}
}

func (r *submissionRegistry) makeRoom(maxEntries int) bool {
	if len(r.entries) < maxEntries {
		return true
	}
	var oldest RequestID
	for id, entry := range r.entries {
		if !entry.finished.IsZero() && (oldest == "" || entry.finished.Before(r.entries[oldest].finished)) {
			oldest = id
		}
	}
	if oldest == "" {
		return false
	}
	delete(r.entries, oldest)
	return true
}

func (r *submissionRegistry) find(id RequestID, hash [sha256.Size]byte) (*submissionEntry, *Error) {
	entry := r.get(id)
	if entry != nil && entry.hash != hash {
		return nil, newErr(CodeConflict, "this RequestID was used for a different request")
	}
	return entry, nil
}
