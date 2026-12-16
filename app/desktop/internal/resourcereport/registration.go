package resourcereport

import (
	"context"
	"os"
	"sync"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

// Registration owns the PID lease for one Desktop role. A disabled role
// retains no timer, worker, client or pending registration request here.
type Registration struct {
	mu     sync.Mutex
	stop   func()
	closed bool
}

func (r *Registration) Set(parent context.Context, client *api.Client, role string, enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || (r.stop != nil) == enabled {
		return
	}
	if !enabled {
		r.stop()
		r.stop = nil
		return
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	pid := os.Getpid()
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			req, end := context.WithTimeout(ctx, 500*time.Millisecond)
			_ = client.RegisterAuditPerfProcess(req, role, pid)
			end()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	r.stop = func() {
		cancel()
		<-done
		req, end := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer end()
		_ = client.UnregisterAuditPerfProcess(req, role, pid)
	}
}

func (r *Registration) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if r.stop != nil {
		r.stop()
		r.stop = nil
	}
}
