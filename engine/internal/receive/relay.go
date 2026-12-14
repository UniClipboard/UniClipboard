package receive

import (
	"time"

	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/store"
)

const maxRecent = 256

type relayKey struct{ sender, transfer string }
type receipt struct {
	signature string
	expires   int64
	outcome   Outcome
}

// RelayReceipts gives live handoffs, mailbox scans and replays the same
// answer. The caller serializes access with the active assembly. A lookup
// must never expose a transaction while that assembly can still roll back.
type RelayReceipts struct {
	db        *store.Store
	ttl       time.Duration
	completed map[relayKey]receipt
	deferred  map[relayKey]time.Time
}

func NewRelayReceipts(db *store.Store, ttl time.Duration) RelayReceipts {
	return RelayReceipts{db: db, ttl: ttl, completed: make(map[relayKey]receipt), deferred: make(map[relayKey]time.Time)}
}

func (r *RelayReceipts) ResetBackoff() { clear(r.deferred) }

func (r *RelayReceipts) Recent(sender, id string, now time.Time) Outcome {
	if rec := r.completed[relayKey{sender, id}]; rec.expires > now.UnixMilli() {
		return rec.outcome
	}
	return Unconfirmed
}

func remember[T any](items map[relayKey]T, k relayKey, v T, expires func(T) int64) {
	items[k] = v
	if len(items) <= maxRecent {
		return
	}
	oldest := k
	for id, record := range items {
		if expires(record) < expires(items[oldest]) {
			oldest = id
		}
	}
	delete(items, oldest)
}

func (r *RelayReceipts) Record(env relaycrypto.Envelope, outcome Outcome) {
	remember(r.completed, relayKey{env.SenderID, env.TransferID}, receipt{env.Sig, env.ExpiresMs, outcome}, func(v receipt) int64 { return v.expires })
}

func (r *RelayReceipts) Lookup(env relaycrypto.Envelope, active bool, now time.Time) (Outcome, error) {
	rec := r.completed[relayKey{env.SenderID, env.TransferID}]
	if rec.expires > now.UnixMilli() {
		if rec.signature != env.Sig {
			return Rejected, nil
		}
		return rec.outcome, nil
	}
	if active {
		return Unconfirmed, nil
	}
	status, err := r.db.LookupRelayReceipt(env.SenderID, env.TransferID, env.Sig, now.UnixMilli(), r.ttl.Milliseconds())
	switch status {
	case store.RelayReceiptConflict:
		return Rejected, err
	case store.RelayReceiptHistory:
		return History, err
	case store.RelayReceiptTemporary:
		return Temporary, err
	case store.RelayReceiptDiscarded:
		return Discarded, err
	default:
		return Unconfirmed, err
	}
}

func (r *RelayReceipts) Delay(env relaycrypto.Envelope, until time.Time) {
	remember(r.deferred, relayKey{env.SenderID, env.TransferID}, until, time.Time.UnixMilli)
}

func (r *RelayReceipts) Delayed(env relaycrypto.Envelope, now time.Time) bool {
	return now.Before(r.deferred[relayKey{env.SenderID, env.TransferID}])
}
