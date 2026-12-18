package lan

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/wire"
)

// ObservePeer opts a peer into isolated discovery. No deployed host calls
// this. The session reader must never wait for the browser or the network.
func (t *Transport) ObservePeer(ctx context.Context, peer string, l *discovery.Link) <-chan error {
	done := make(chan error, 1)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.endpoints == nil || peer == "" || t.observers[peer] != nil {
		done <- context.Canceled
		return done
	}
	if t.observers == nil {
		t.observers = make(map[string]chan wire.LANEndpoint)
	}
	frames := make(chan wire.LANEndpoint, 1)
	t.observers[peer] = frames
	go func() {
		err := l.Run(ctx, discovery.Tailcat{Peer: peer, Frames: frames})
		t.mu.Lock()
		if t.observers[peer] == frames {
			delete(t.observers, peer)
		}
		t.mu.Unlock()
		done <- err
	}()
	return done
}

// Caller holds the transport lock. WAN loss does not call this path.
func (t *Transport) retireObserver(peer string) {
	if frames := t.observers[peer]; frames != nil {
		delete(t.observers, peer)
		close(frames)
	}
}
