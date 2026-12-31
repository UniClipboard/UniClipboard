package clipboard

import (
	"crypto/sha256"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/store"
)

func TestHandoffReceiptBoundaries(t *testing.T) {
	at := time.Now()
	in := store.HistoryItem{Kind: "image", ImageWidth: 10, ImageHeight: 10, TotalBytes: 100}
	if binaryFingerprint(&in).valid {
		t.Fatal("metadata qualified without a verified key")
	}
	in.ContentKey = make([]byte, sha256.Size)
	local := binaryFingerprint(&in)
	local.committedAt = at
	if !local.valid || local.matches(Receipt{valid: true}) {
		t.Fatal("binary and text fingerprints crossed")
	}
	var p PeerState
	r := local
	r.backend = "fixture"
	p.state.remember(r, at.Add(-echoWindow-time.Millisecond))
	p.state.remember(r, at.Add(time.Millisecond))
	// Neither a late nor an expired receipt should even trigger a trust lookup.
	if p.matchingPeerLocked(local, true) != nil {
		t.Fatal("matched a late receipt")
	}
	p.state.claimReceipts(&Record{local: local, capture: &Capture{}, pending: snapshot{copyID: "a"}})
	if p.state.recent[0].seen[0] != nil {
		t.Fatal("claimed a later receipt during staging")
	}
	p.state.ResetEchoes()
	p.state.remember(r, at.Add(-echoWindow-time.Millisecond))
	if p.matchingPeerLocked(local, true) != nil {
		t.Fatal("matched an expired receipt")
	}
}

// A full window of different receipts requires no database or payload I/O.
func BenchmarkHandoffMiss(b *testing.B) {
	var p PeerState
	now := time.Now()
	in := store.HistoryItem{Kind: "image", ContentKey: make([]byte, sha256.Size)}
	for i := range receiptLimit {
		in.ContentKey[0] = byte(i + 1)
		p.state.remember(binaryFingerprint(&in), now)
	}
	in.ContentKey[0] = 0
	b.ReportAllocs()
	for b.Loop() {
		local := binaryFingerprint(&in)
		local.committedAt = now
		if p.matchingPeerLocked(local, true) != nil {
			b.Fatal("false match")
		}
	}
}
