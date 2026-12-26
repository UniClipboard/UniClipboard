// Package relay coordinates the upload of an already sealed Relay transfer.
package relay

import (
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/relaycrypto"
)

// Chunks tracks one envelope across HTTP batches and P2P handoffs. A commit
// attempt is enough to protect a superseded transfer, but never proves storage.
type Chunks struct {
	mu        sync.Mutex
	count     int
	attempted []byte
	state     Snapshot

	// Only a P2P-first transfer can have a window to release.
	held    []int
	release chan struct{}
}

// Snapshot is a point-in-time view for a handoff probe. Only Committed can
// be advertised to the peer as available through Relay.
type Snapshot struct {
	Committed  []byte
	Verified   []byte
	InFlight   []byte
	LastCommit time.Time
}

func NewChunks(count int) *Chunks {
	bitmap, _ := relaycrypto.NewBitmap(count)
	return &Chunks{
		count:     count,
		attempted: bitmap,
		state: Snapshot{
			Committed: make([]byte, len(bitmap)),
			Verified:  make([]byte, len(bitmap)),
			InFlight:  make([]byte, len(bitmap)),
		},
	}
}

func (c *Chunks) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Snapshot{
		Committed:  slices.Clone(c.state.Committed),
		Verified:   slices.Clone(c.state.Verified),
		InFlight:   slices.Clone(c.state.InFlight),
		LastCommit: c.state.LastCommit,
	}
}

func (s Snapshot) Covered(index int) bool {
	return relaycrypto.HasBit(s.Committed, index) || relaycrypto.HasBit(s.Verified, index)
}

// Covered returns an owned bitmap suitable for reporting progress.
func (c *Chunks) Covered() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	covered := slices.Clone(c.state.Committed)
	for i := range covered {
		covered[i] |= c.state.Verified[i]
	}
	return covered
}

// merge consumes a decoded ACK. Leave only newly verified bits in have
// so the writer can account for them after releasing the HTTP lock.
func (c *Chunks) merge(have []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, b := range have {
		have[i] &^= c.state.Verified[i]
		c.state.Verified[i] |= b
	}
}

func (c *Chunks) VerifyChunk(index int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	relaycrypto.SetBit(c.state.Verified, index)
}

func (c *Chunks) Verified() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.state.Verified)
}

func (c *Chunks) MayBeStored() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return relaycrypto.CountBits(c.attempted, c.count) == c.count
}

func (c *Chunks) clearPeer() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.state.Verified)
}

func (c *Chunks) HasCommit() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.state.LastCommit.IsZero()
}

func (c *Chunks) start(index int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state.Covered(index) || relaycrypto.HasBit(c.state.InFlight, index) {
		return false
	}
	relaycrypto.SetBit(c.state.InFlight, index)
	return true
}

func (c *Chunks) committing(index int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	relaycrypto.SetBit(c.attempted, index)
}

func (c *Chunks) finish(index int, committed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	relaycrypto.ClearBit(c.state.InFlight, index)
	if committed {
		relaycrypto.SetBit(c.state.Committed, index)
		c.state.LastCommit = time.Now()
	}
}

func (c *Chunks) PeerHas(index int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return relaycrypto.HasBit(c.state.Verified, index)
}
