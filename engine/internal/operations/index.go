// Package operations is the passive request-claim and operation lookup index.
// It owns only operation ID lookup, request collision checks, active capacity,
// and separate retention clocks for submission results and terminal operations.
// Domain owners (Devices, Delivery, Receive) supply their own immutable
// projections; this leaf package holds no workflow, transport, storage, or
// plugin dependencies.
package operations

import (
	"crypto/sha256"
	"iter"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
)

// Key identifies the semantic parameters of a request claim. Only the
// originating domain interprets parameters; this index only checks equality.
type Key struct {
	Kind   string
	Digest [sha256.Size]byte
}

// Record is the read-only contract every domain operation (pairing, delivery,
// receive) exposes to the passive index.
type Record interface {
	Retention() (request api.RequestID, updatedMS int64, terminal bool)
	Published() bool
	Snapshot() Operation
}

type claim struct {
	key       Key
	result    *SubmissionEntry
	operation api.OperationID
}

type completion struct {
	request api.RequestID
	at      time.Time
}

// Index retains instance request claims and operation records with independent
// capacity and TTL clocks. Access is serialized by Runtime's publication lock.
type Index struct {
	Instance                  ids.Instance
	MaxResults, MaxOperations int
	ResultTTL, OperationTTL   time.Duration

	claims   map[api.RequestID]claim
	byID     map[api.OperationID]Record
	results  int
	finished []completion
}

// NextID allocates the next instance-scoped operation identifier.
func (t *Index) NextID() api.OperationID {
	return api.OperationID(t.Instance.Next())
}

// Foreign reports whether id was allocated by an earlier Engine instance.
func (t *Index) Foreign(id api.OperationID) bool {
	return t.Instance.Foreign(string(id))
}

// Match checks for an existing request claim before validating new work.
// A retained result takes precedence over an operation that may have expired.
func (t *Index) Match(id api.RequestID, key Key, now time.Time) (*SubmissionEntry, api.OperationID, *fault.Error) {
	t.PruneResults(now)
	if r := t.claims[id]; r.result == nil && r.operation != "" {
		if rec, ok := t.byID[r.operation]; ok {
			t.expire(r.operation, rec, now)
		}
	}
	return t.Replay(id, key)
}

// Replay returns an existing claim without advancing either retention clock.
func (t *Index) Replay(id api.RequestID, key Key) (*SubmissionEntry, api.OperationID, *fault.Error) {
	r, ok := t.claims[id]
	if !ok {
		return nil, "", nil
	}
	if r.key != key {
		return nil, "", fault.New(api.CodeConflict, "this RequestID was used for a different request")
	}
	return r.result, r.operation, nil
}

// AdmitResult reserves a submission result slot after input admission.
// Only completed results can be evicted to make room.
func (t *Index) AdmitResult(id api.RequestID, key Key) (*SubmissionEntry, *fault.Error) {
	if t.results >= t.MaxResults {
		if len(t.finished) == 0 {
			return nil, fault.New(api.CodeResourceExhausted, "too many submissions in progress")
		}
		t.evictResult()
	}
	result := new(SubmissionEntry)
	t.retain(id, claim{key: key, result: result})
	t.results++
	return result, nil
}

// Result returns the retained submission result for id, if any.
func (t *Index) Result(id api.RequestID) *SubmissionEntry {
	return t.claims[id].result
}

// CompleteResult starts the result TTL clock at publication and links any
// created operation ID.
func (t *Index) CompleteResult(id api.RequestID, operation api.OperationID, now time.Time) {
	r := t.claims[id]
	r.operation = operation
	t.claims[id] = r
	t.finished = append(t.finished, completion{id, now})
}

// PruneResults evicts expired completed submission results.
func (t *Index) PruneResults(now time.Time) {
	for len(t.finished) > 0 && now.Sub(t.finished[0].at) >= t.ResultTTL {
		t.evictResult()
	}
}

func (t *Index) evictResult() {
	id := t.finished[0].request
	t.finished[0] = completion{}
	t.finished = t.finished[1:]
	t.results--
	r := t.claims[id]
	r.result = nil
	t.retain(id, r)
}

func (t *Index) retain(id api.RequestID, r claim) {
	if r.result == nil && r.operation == "" {
		delete(t.claims, id)
		return
	}
	if t.claims == nil {
		t.claims = make(map[api.RequestID]claim)
	}
	t.claims[id] = r
}

// BindOperation links a standalone request claim (such as pairing) to an
// operation ID.
func (t *Index) BindOperation(id api.RequestID, key Key, operation api.OperationID) {
	t.retain(id, claim{key: key, operation: operation})
}

// slot selects a victim without mutating the index. Active operations are
// never evicted. An empty victim with ok=true denotes unused capacity.
func (t *Index) slot() (victim api.OperationID, ok bool) {
	if len(t.byID) < t.MaxOperations {
		return "", true
	}
	var earliest int64
	for id, r := range t.byID {
		_, updated, done := r.Retention()
		if done && (victim == "" || updated < earliest) {
			victim, earliest = id, updated
		}
	}
	return victim, victim != ""
}

// CanReserve checks capacity before a durable write. The caller must keep
// the publication lock until Reserve.
func (t *Index) CanReserve() bool {
	_, ok := t.slot()
	return ok
}

func (t *Index) Reserve(id api.OperationID, rec Record) bool {
	victim, ok := t.slot()
	if !ok {
		return false
	}
	if victim != "" {
		t.Drop(victim)
	}
	if t.byID == nil {
		t.byID = make(map[api.OperationID]Record)
	}
	t.byID[id] = rec
	return true
}

// Drop removes an operation record and unlinks its request claim.
func (t *Index) Drop(id api.OperationID) {
	rec, ok := t.byID[id]
	if !ok {
		return
	}
	req, _, _ := rec.Retention()
	delete(t.byID, id)
	if r := t.claims[req]; r.operation == id {
		r.operation = ""
		t.retain(req, r)
	}
}

func (t *Index) expire(id api.OperationID, rec Record, now time.Time) bool {
	_, updated, done := rec.Retention()
	if done && now.UnixMilli()-updated > t.OperationTTL.Milliseconds() {
		t.Drop(id)
		return true
	}
	return false
}

// Lookup returns an in-flight operation record without aging TTLs.
func (t *Index) Lookup(id api.OperationID) Record {
	return t.byID[id]
}

// Retained returns the non-expired operation record for id.
func (t *Index) Retained(id api.OperationID, now time.Time) Record {
	rec, ok := t.byID[id]
	if !ok {
		return nil
	}
	if t.expire(id, rec, now) {
		return nil
	}
	return rec
}

// Get returns the public projection for id, enforcing unpublished hiding and
// foreign-instance vs not-found error codes.
func (t *Index) Get(id api.OperationID, now time.Time) (Operation, *fault.Error) {
	rec := t.Retained(id, now)
	if rec == nil || !rec.Published() {
		if t.Foreign(id) {
			return Operation{}, fault.New(api.CodeResourceExpired, "the operation belongs to an earlier instance")
		}
		return Operation{}, fault.New(api.CodeNotFound, "no such operation (it may have expired)")
	}
	return rec.Snapshot(), nil
}

// All yields all non-expired operation records.
func (t *Index) All(now time.Time) (iter.Seq2[api.OperationID, Record], int) {
	return func(yield func(api.OperationID, Record) bool) {
		for id, rec := range t.byID {
			if !t.expire(id, rec, now) && !yield(id, rec) {
				return
			}
		}
	}, len(t.byID)
}

// List returns non-expired, published operation projections in unsorted slice
// form (always non-nil). Callers apply their presentation sort order.
func (t *Index) List(now time.Time) []Operation {
	seq, capHint := t.All(now)
	out := make([]Operation, 0, capHint)
	for _, rec := range seq {
		if rec.Published() {
			out = append(out, rec.Snapshot())
		}
	}
	return out
}
