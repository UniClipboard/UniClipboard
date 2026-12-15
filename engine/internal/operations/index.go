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
type Record[R ~string, P any] interface {
	Retention() (request R, updatedMS int64, terminal bool)
	Published() bool
	Snapshot() P
}

type claim[I ~string, S any] struct {
	key       Key
	result    *S
	operation I
}

type completion[R ~string] struct {
	request R
	at      time.Time
}

// Index retains instance request claims and operation records with independent
// capacity and TTL clocks. Access is serialized by Runtime's publication lock.
type Index[R, I ~string, S any, P any] struct {
	Instance                  ids.Instance
	MaxResults, MaxOperations int
	ResultTTL, OperationTTL   time.Duration

	claims   map[R]claim[I, S]
	byID     map[I]Record[R, P]
	results  int
	finished []completion[R]
}

// NextID allocates the next instance-scoped operation identifier.
func (t *Index[R, I, S, P]) NextID() I {
	return I(t.Instance.Next())
}

// Foreign reports whether id was allocated by an earlier Engine instance.
func (t *Index[R, I, S, P]) Foreign(id I) bool {
	return t.Instance.Foreign(string(id))
}

// Match checks for an existing request claim before validating new work.
// A retained result takes precedence over an operation that may have expired.
func (t *Index[R, I, S, P]) Match(id R, key Key, now time.Time) (*S, I, *fault.Error) {
	t.PruneResults(now)
	if r := t.claims[id]; r.result == nil && r.operation != "" {
		if rec, ok := t.byID[r.operation]; ok {
			t.expire(r.operation, rec, now)
		}
	}
	return t.Replay(id, key)
}

// Replay returns an existing claim without advancing either retention clock.
func (t *Index[R, I, S, P]) Replay(id R, key Key) (*S, I, *fault.Error) {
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
func (t *Index[R, I, S, P]) AdmitResult(id R, key Key) (*S, *fault.Error) {
	if t.results >= t.MaxResults {
		if len(t.finished) == 0 {
			return nil, fault.New(api.CodeResourceExhausted, "too many submissions in progress")
		}
		t.evictResult()
	}
	result := new(S)
	t.retain(id, claim[I, S]{key: key, result: result})
	t.results++
	return result, nil
}

// Result returns the retained submission result for id, if any.
func (t *Index[R, I, S, P]) Result(id R) *S {
	return t.claims[id].result
}

// CompleteResult starts the result TTL clock at publication and links any
// created operation ID.
func (t *Index[R, I, S, P]) CompleteResult(id R, operation I, now time.Time) {
	r := t.claims[id]
	r.operation = operation
	t.claims[id] = r
	t.finished = append(t.finished, completion[R]{id, now})
}

// PruneResults evicts expired completed submission results.
func (t *Index[R, I, S, P]) PruneResults(now time.Time) {
	for len(t.finished) > 0 && now.Sub(t.finished[0].at) >= t.ResultTTL {
		t.evictResult()
	}
}

func (t *Index[R, I, S, P]) evictResult() {
	id := t.finished[0].request
	t.finished[0] = completion[R]{}
	t.finished = t.finished[1:]
	t.results--
	r := t.claims[id]
	r.result = nil
	t.retain(id, r)
}

func (t *Index[R, I, S, P]) retain(id R, r claim[I, S]) {
	if r.result == nil && r.operation == "" {
		delete(t.claims, id)
		return
	}
	if t.claims == nil {
		t.claims = make(map[R]claim[I, S])
	}
	t.claims[id] = r
}

// BindOperation links a standalone request claim (such as pairing) to an
// operation ID.
func (t *Index[R, I, S, P]) BindOperation(id R, key Key, operation I) {
	t.retain(id, claim[I, S]{key: key, operation: operation})
}

// slot selects a victim without mutating the index. Active operations are
// never evicted. An empty victim with ok=true denotes unused capacity.
func (t *Index[R, I, S, P]) slot() (victim I, ok bool) {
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
func (t *Index[R, I, S, P]) CanReserve() bool {
	_, ok := t.slot()
	return ok
}

func (t *Index[R, I, S, P]) Reserve(id I, rec Record[R, P]) bool {
	victim, ok := t.slot()
	if !ok {
		return false
	}
	if victim != "" {
		t.Drop(victim)
	}
	if t.byID == nil {
		t.byID = make(map[I]Record[R, P])
	}
	t.byID[id] = rec
	return true
}

// Drop removes an operation record and unlinks its request claim.
func (t *Index[R, I, S, P]) Drop(id I) {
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

func (t *Index[R, I, S, P]) expire(id I, rec Record[R, P], now time.Time) bool {
	_, updated, done := rec.Retention()
	if done && now.UnixMilli()-updated > t.OperationTTL.Milliseconds() {
		t.Drop(id)
		return true
	}
	return false
}

// Lookup returns an in-flight operation record without aging TTLs.
func (t *Index[R, I, S, P]) Lookup(id I) Record[R, P] {
	return t.byID[id]
}

// Retained returns the non-expired operation record for id.
func (t *Index[R, I, S, P]) Retained(id I, now time.Time) Record[R, P] {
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
func (t *Index[R, I, S, P]) Get(id I, now time.Time) (P, *fault.Error) {
	var zero P
	rec := t.Retained(id, now)
	if rec == nil || !rec.Published() {
		if t.Foreign(id) {
			return zero, fault.New(api.CodeResourceExpired, "the operation belongs to an earlier instance")
		}
		return zero, fault.New(api.CodeNotFound, "no such operation (it may have expired)")
	}
	return rec.Snapshot(), nil
}

// All yields all non-expired operation records.
func (t *Index[R, I, S, P]) All(now time.Time) (iter.Seq2[I, Record[R, P]], int) {
	return func(yield func(I, Record[R, P]) bool) {
		for id, rec := range t.byID {
			if !t.expire(id, rec, now) && !yield(id, rec) {
				return
			}
		}
	}, len(t.byID)
}

// List returns non-expired, published operation projections in unsorted slice
// form (always non-nil). Callers apply their presentation sort order.
func (t *Index[R, I, S, P]) List(now time.Time) []P {
	seq, capHint := t.All(now)
	out := make([]P, 0, capHint)
	for _, rec := range seq {
		if rec.Published() {
			out = append(out, rec.Snapshot())
		}
	}
	return out
}
