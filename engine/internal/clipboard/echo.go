package clipboard

import (
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/api"
)

const (
	echoWindow   = 3 * time.Second
	receiptLimit = 128
)

// Receipt stores fingerprints, never clipboard bytes, names or readers.
// A returned copy shares only the outcome of its local submission.
type Receipt struct {
	historyID       api.HistoryID
	committedAt     time.Time
	peer            string
	revision        int64
	backend         api.PluginID // Only binary receipts use the final paired binding.
	bindingRevision uint64
	valid           bool
	key             fingerprint
	returnOf        *Capture
	seen            [2]*Capture
}

// Capture is shared by a pending observation and any crossed receipt.
// Read and publish the outcome under the runtime lock.
type Capture struct {
	failed, crossed bool
}

// Current includes admitted work. A failed capture releases any matching
// receipt and allows the host to reconsider it immediately.
func (c *Capture) Current() bool { return c != nil && !c.failed }

func (r Receipt) matches(other Receipt) bool {
	return r.valid && other.valid && r.key.matches(other.key)
}

func (r Receipt) expired(at time.Time) bool {
	return at.Sub(r.committedAt) > echoWindow
}

type echoes struct {
	recent         []Receipt
	writtenThrough time.Time
	generation     uint64
}

func (e *echoes) ResetEchoes() { *e = echoes{generation: e.generation + 1} }

// Only the current local observation may veto a returning write. An older
// local A cannot prevent delivery of a new A after the board changed to B.
func (s *State) remember(r Receipt, now time.Time) *Capture {
	if !r.valid {
		return nil
	}
	r.committedAt = now
	if current := s.latest; r.backend == "" && current != nil && current.local.valid && current.capture.Current() &&
		!current.local.expired(now) && r.key.exact == current.local.key.exact {
		current.capture.crossed = true
		r.returnOf = current.capture
	}
	s.recent = slices.DeleteFunc(s.recent, func(previous Receipt) bool { return previous.expired(now) })
	if len(s.recent) == receiptLimit {
		s.recent = slices.Delete(s.recent, 0, 1)
	}
	s.recent = append(s.recent, r)
	return r.returnOf
}

// A stable new native generation can be an intentional repeat. Consume
// each incoming representation once. A rich copy and its plain projection
// can arrive independently. Hosts without generations retain the time limit.
func (s *PeerState) matchingPeerLocked(receipts []Receipt, local Receipt, stable bool) *Receipt {
	for i := len(receipts) - 1; i >= 0; i-- {
		r := &receipts[i]
		if r.committedAt.After(local.committedAt) || r.expired(local.committedAt) || !r.matches(local) {
			continue
		}
		if stable && (!r.committedAt.After(s.state.writtenThrough) || r.returnOf.Current() || r.seen[local.representation()].Current()) {
			continue
		}
		if s.trustedReceipt(r) {
			return r
		}
	}
	return nil
}

func (r Receipt) representation() int {
	if r.key.plainOnly {
		return 1
	}
	return 0
}

// Claim at admission unless a Handoff key needs staging. A capture without
// a fingerprint can retire old receipts but can never match a returning write.
func (s *State) claimReceipts(record *Record) {
	if record.capture == nil || record.pending.copyID == "" {
		return
	}
	for i := range s.recent {
		r := &s.recent[i]
		// Binary claims run after staging. Never consume a newer receipt.
		if r.committedAt.After(record.local.committedAt) {
			continue
		}
		if r.matches(record.local) {
			slot := &r.seen[record.local.representation()]
			if !(*slot).Current() {
				*slot = record.capture
			}
		} else {
			// An intervening copy distinguishes A-B-A from a second
			// representation of the same rich-text clipboard item.
			r.seen = [2]*Capture{record.capture, record.capture}
		}
	}
}
