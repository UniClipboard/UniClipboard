package clipboard

import (
	"crypto/sha256"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/devices"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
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
	if p.matchingPeerLocked(p.state.recent, local, true) != nil {
		t.Fatal("matched a late receipt")
	}
	p.state.claimReceipts(&Record{local: local, capture: &Capture{}, pending: snapshot{copyID: "a"}})
	if p.state.recent[0].seen[0] != nil {
		t.Fatal("claimed a later receipt during staging")
	}
	p.state.ResetEchoes()
	p.state.remember(r, at.Add(-echoWindow-time.Millisecond))
	if p.matchingPeerLocked(p.state.recent, local, true) != nil {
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
		if p.matchingPeerLocked(p.state.recent, local, true) != nil {
			b.Fatal("false match")
		}
	}
}

func TestHandoffStagedReceipt(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/history.db")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	key := sha256.Sum256([]byte("peer"))
	d, err := db.AddDevice("peer", key[:], "peer")
	if err != nil {
		t.Fatal(err)
	}
	d, err = db.TrustDevice(d.ID, d.Revision)
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.AddBinding("binding", d.ID, "test.a", []byte("ctx"))
	if err != nil {
		t.Fatal(err)
	}
	b, err = db.AuthorizeBinding(b.ID, b.Revision)
	if err != nil {
		t.Fatal(err)
	}
	a := store.HistoryItem{Kind: "image", ContentKey: key[:]}
	other := store.HistoryItem{Kind: "image", ContentKey: make([]byte, sha256.Size)}
	var receipt Receipt
	receipt.BindBinary(&a, "peer", "test.a", devices.Revision(d, b))
	s := Service{PeerState: NewPeerState(&lifecycle.Lifetime{}, nil, db)}
	admit := func(id string) func(*store.HistoryItem) bool {
		r := &Record{pending: snapshot{copyID: id}}
		s.state.latest = r
		return s.handoffMatcher(r)
	}
	now := time.Now()
	s.state.remember(receipt, now)
	match := admit("before-prune")
	s.state.remember(binaryFingerprint(&other), now.Add(echoWindow+time.Second))
	if !match(&a) {
		t.Fatal("pruning lost the receipt present at admission")
	}
	s.state.ResetEchoes()
	s.state.remember(receipt, time.Now())
	if admit("b")(&other) || admit("a")(&a) {
		t.Fatal("an intervening copy must retire the earlier receipt")
	}
	s.state.ResetEchoes()
	s.state.remember(receipt, time.Now())
	match = admit("before-reset")
	s.state.ResetEchoes()
	if match(&a) {
		t.Fatal("receipt survived reset")
	}
}
