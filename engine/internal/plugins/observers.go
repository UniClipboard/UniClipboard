package plugins

import (
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/plugin"
)

const (
	ObserverQueue   = 64
	observerTimeout = 200 * time.Millisecond
	observerDrain   = time.Second
)

// observer delivers history notifications to one plugin, one at a
// time, from its own goroutine. Events are hints: when the plugin is slow the
// queue drops the newest rather than ever holding up the engine, and a failed
// or timed-out delivery is forgotten.
type observer struct {
	events []string
	impl   plugin.Observer
	gate   *Gate
	queue  chan plugin.Event
	stop   chan struct{}
	done   chan struct{}
}

func newObserver(events []string, impl plugin.Observer, gate *Gate) *observer {
	o := &observer{events: events, impl: impl, gate: gate,
		queue: make(chan plugin.Event, ObserverQueue), stop: make(chan struct{}), done: make(chan struct{})}
	go o.run()
	return o
}

func (o *observer) run() {
	defer close(o.done)
	for {
		select {
		case <-o.stop:
			o.drain()
			return
		case ev := <-o.queue:
			o.call(context.Background(), ev)
		}
	}
}

// Deliver pending events, including app.shutdown, within one budget.
func (o *observer) drain() {
	ctx, cancel := context.WithTimeout(context.Background(), observerDrain)
	defer cancel()
	for ctx.Err() == nil {
		select {
		case ev := <-o.queue:
			o.call(ctx, ev)
		default:
			return
		}
	}
}

func (o *observer) call(parent context.Context, ev plugin.Event) {
	ctx, release := o.gate.Enter(parent, observerTimeout)
	if release == nil {
		return
	}
	defer release()
	_ = Invoke(ctx, o.impl.OnEvent, ev)
}

func (o *observer) close() {
	close(o.stop)
	select {
	case <-o.done:
	case <-time.After(observerDrain + observerTimeout + time.Second): // a callback that ignores its context cannot hold the engine
	}
}

// Notify queues one event per ID for every subscribed observer.
// It never blocks and takes no engine lock.
func (c *Chain) Notify(kind string, ids ...string) {
	live := c.current.Load()
	if live == nil || len(live.observers) == 0 {
		return
	}
	at := time.Now().UnixMilli()
	for _, o := range live.observers {
		if len(o.events) != 0 && !slices.Contains(o.events, kind) {
			continue
		}
		for _, id := range ids {
			select {
			case o.queue <- plugin.Event{Kind: kind, ItemID: id, AtMs: at}:
			default:
			}
		}
	}
}

func (c *Chain) Drain() {
	live := c.current.Swap(nil)
	if live == nil {
		return
	}
	for _, o := range live.observers {
		o.close()
	}
}
