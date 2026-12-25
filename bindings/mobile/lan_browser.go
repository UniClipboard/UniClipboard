package mobile

import (
	"context"
	"encoding/hex"
	"net/netip"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/landirect"
)

// LANBrowser starts one interface-scoped browse after host permission checks.
// Each run receives a distinct sink. A nil result means unavailable.
type LANBrowser interface {
	Browse(iface string, sink *LANBrowseSink) LANBrowseOperation
}

type LANBrowseOperation interface{ Stop() }

// LANBrowseSink is the generation token. Stop retires it before native cleanup.
type LANBrowseSink struct {
	mu      sync.Mutex
	emit    func(landirect.NativeService)
	done    chan struct{}
	failure error
}

func (s *LANBrowseSink) publish(e landirect.NativeService) {
	if len(e.Instance) != 32 {
		return
	}
	if _, err := hex.DecodeString(e.Instance); err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.emit != nil {
		s.emit(e)
	}
}

func (s *LANBrowseSink) Found(instance, address string, port int, pairing bool, ttlSeconds int64) {
	ip, err := netip.ParseAddr(address)
	if err != nil || port < 1 || port > 65535 || ttlSeconds <= 0 || ttlSeconds > 4294967295 {
		return
	}
	s.publish(landirect.NativeService{Instance: instance, Address: netip.AddrPortFrom(ip, uint16(port)), Pairing: pairing, Lifetime: time.Duration(ttlSeconds) * time.Second})
}
func (s *LANBrowseSink) Lost(instance string) {
	s.publish(landirect.NativeService{Instance: instance, Lost: true})
}
func (s *LANBrowseSink) Unavailable() { s.finish(landirect.ErrEndpointUnavailable) }

// Failed retires this native operation and preserves its first error.
func (s *LANBrowseSink) Failed(code int32, denied bool) {
	s.finish(&landirect.NativeDiscoveryError{Code: code, Denied: denied})
}

func (s *LANBrowseSink) finish(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.emit != nil {
		s.emit = nil
		s.failure = err
		close(s.done)
	}
}

// RegisterLANBrowser installs a factory. Registration performs no network work.
func RegisterLANBrowser(host LANBrowser) {
	if host == nil {
		landirect.RegisterNativeBrowser(nil)
		return
	}
	landirect.RegisterNativeBrowser(func(ctx context.Context, iface string, emit func(landirect.NativeService)) error {
		sink := &LANBrowseSink{emit: emit, done: make(chan struct{})}
		op := host.Browse(iface, sink)
		if op == nil {
			sink.Unavailable()
			return sink.failure
		}
		defer op.Stop()
		defer sink.Unavailable()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-sink.done:
			return sink.failure
		}
	})
}
