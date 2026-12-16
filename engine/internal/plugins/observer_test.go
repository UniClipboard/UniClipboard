package plugins

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/plugin"
)

type queueTestObserver struct {
	block   chan struct{}
	panicOn bool
	mu      sync.Mutex
	got     []plugin.Event
	seen    atomic.Int32
}

func (q *queueTestObserver) Spec() plugin.Spec {
	return plugin.Spec{ID: "test.obs", Version: "1.0.0", APIVersion: 1, Capabilities: []string{plugin.CapObserver}}
}
func (*queueTestObserver) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (*queueTestObserver) Start(context.Context) error                            { return nil }
func (*queueTestObserver) Close(context.Context) error                            { return nil }
func (q *queueTestObserver) OnEvent(_ context.Context, ev plugin.Event) error {
	if q.block != nil {
		<-q.block
	}
	q.mu.Lock()
	q.got = append(q.got, ev)
	q.mu.Unlock()
	q.seen.Add(1)
	if q.panicOn {
		panic("observer boom")
	}
	return nil
}

func TestObserverQueueDropsNewestWhenFullAndIsolatesPanics(t *testing.T) {
	slow := &queueTestObserver{block: make(chan struct{})}
	broken := &queueTestObserver{panicOn: true}
	var chain Chain
	chain.Activate(slow, slow.Spec(), nil, false, nil)
	chain.Activate(broken, broken.Spec(), nil, false, nil)
	defer chain.Drain()

	const total = 3 * ObserverQueue
	ids := make([]string, total)
	for i := range ids {
		ids[i] = fmt.Sprintf("item-%03d", i)
	}
	start := time.Now()
	chain.Notify(plugin.EventCommitted, ids...)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Notify blocked for %v on slow observer", d)
	}

	deadline := time.Now().Add(5 * time.Second)
	for broken.seen.Load() < int32(ObserverQueue) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := broken.seen.Load(); got < int32(ObserverQueue) {
		t.Fatalf("panicking observer processed %d events, want >= %d", got, ObserverQueue)
	}

	close(slow.block)
	chain.Drain()
	slow.mu.Lock()
	delivered := len(slow.got)
	slow.mu.Unlock()
	if delivered > ObserverQueue+1 {
		t.Fatalf("slow observer received %d events, want <= %d (queue cap + 1 in flight)", delivered, ObserverQueue+1)
	}
}
