package engine

import (
	"context"
	"net/netip"
	"time"

	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
)

// StopNearbyListenerForTest leaves the admitted socket and grant intact.
// This method exists only on the package test binary.
func (e *Engine) StopNearbyListenerForTest(peer string) func() bool {
	e.rt.Lock()
	p := e.nearby.presence
	e.rt.Unlock()
	binding := e.deliv.Nearby.Snapshot()[peer]
	current := e.deliv.Nearby.Current(peer, binding)
	if p == nil || current == nil {
		return nil
	}
	p.Endpoint.StopAccepting()
	return func() bool { return e.deliv.Nearby.Current(peer, binding) == current }
}

// DropNearbyForTest returns a probe pinned to the original binding revision.
func (e *Engine) DropNearbyForTest(peer string, drop bool) func() bool {
	binding := e.deliv.Nearby.Snapshot()[peer]
	original := e.deliv.Nearby.Current(peer, binding)
	if original == nil {
		return nil
	}
	if drop {
		original.Cancel()
	}
	return func() bool {
		current := e.deliv.Nearby.Current(peer, binding)
		return current != nil && current != original
	}
}

// Two observations from one discovery source can name the same authenticated
// endpoint. Check the visible hint count while live and after withdrawal.
type duplicateNearbyHints struct {
	event discovery.Event
	ready chan struct{}
}

func (s duplicateNearbyHints) Run(ctx context.Context, emit func(discovery.Event)) error {
	for _, handle := range []string{"one", "two"} {
		s.event.Handle = handle
		emit(s.event)
	}
	close(s.ready)
	<-ctx.Done()
	return ctx.Err()
}

func (e *Engine) ObserveTwiceForTest(ctx context.Context, peer *Engine) (func() int, func()) {
	e.rt.Lock()
	p := e.nearby.presence
	e.rt.Unlock()
	peer.rt.Lock()
	remote := peer.nearby.presence
	peer.rt.Unlock()
	if p == nil || remote == nil {
		return nil, nil
	}
	addr, err := netip.ParseAddrPort(remote.Endpoint.Addrs()[0])
	if err != nil {
		return nil, nil
	}
	source := duplicateNearbyHints{event: discovery.Event{Address: addr, Expires: time.Now().Add(time.Minute)}, ready: make(chan struct{})}
	run, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = p.Run(run, source) }()
	stop := func() { cancel(); <-done }
	select {
	case <-source.ready:
	case <-done:
		stop()
		return nil, nil
	case <-ctx.Done():
		stop()
		return nil, nil
	}
	return func() int {
		count := 0
		for _, hint := range p.Hints() {
			if hint.Address == addr {
				count++
			}
		}
		return count
	}, stop
}
