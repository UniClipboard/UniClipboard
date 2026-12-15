package events

import (
	"errors"
	"io"
	"testing"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

func TestStreamSnapshotCapOverflowAndClose(t *testing.T) {
	var s Stream
	s.Configure(1, 2)

	sub, err := SubscribeWithSnapshot(&s, func() (uint64, error) {
		return s.Revision(), nil
	}, nil)
	if err != nil {
		t.Fatalf("SubscribeWithSnapshot: %v", err)
	}
	if sub.Snapshot() != 0 {
		t.Fatalf("snapshot = %d, want 0", sub.Snapshot())
	}

	// Second subscriber hits cap.
	if _, err := SubscribeWithSnapshot(&s, func() (uint64, error) { return 0, nil }, nil); err == nil {
		t.Fatal("expected resource_exhausted at subscription cap")
	} else if fe := fault.As(err); fe.Code != api.CodeResourceExhausted {
		t.Fatalf("cap error = %v, want resource_exhausted", fe)
	}

	// Overflow buffer (capacity 2, publish 3 events) emits one ResyncRequired then io.EOF.
	s.Publish([]api.ObjectRef{{ID: "a"}}, "k1", "k2", "k3")
	if _, err := sub.Next(t.Context()); err == nil {
		t.Fatal("expected resync_required")
	} else if fe := fault.As(err); fe.Code != api.CodeResyncRequired {
		t.Fatalf("overflow error = %v, want resync_required", fe)
	}
	if _, err := sub.Next(t.Context()); !errors.Is(err, io.EOF) {
		t.Fatalf("post-resync error = %v, want io.EOF", err)
	}

	// After resync deregistered the reader, a new subscriber succeeds.
	sub2, err := SubscribeWithSnapshot(&s, func() (uint64, error) {
		return s.Revision(), nil
	}, nil)
	if err != nil {
		t.Fatalf("resubscribe: %v", err)
	}
	if sub2.Snapshot() != 3 {
		t.Fatalf("resubscribe snapshot = %d, want 3", sub2.Snapshot())
	}
	s.Publish([]api.ObjectRef{{ID: "b"}}, "k4")
	ch, err := sub2.Next(t.Context())
	if err != nil || ch.Revision != 4 || ch.Kind != "k4" {
		t.Fatalf("Next = %+v, %v", ch, err)
	}
	s.Close()
	if _, err := sub2.Next(t.Context()); !errors.Is(err, io.EOF) {
		t.Fatalf("after stream close = %v, want io.EOF", err)
	}
}
