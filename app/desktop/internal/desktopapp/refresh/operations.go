package refresh

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// OperationReader follows transfer events independently of history. Each
// owner has at most one active read and one coalesced request behind it.
type OperationReader struct {
	pending    bool
	cancel     context.CancelFunc
	generation uint64
	next       time.Time
}

func (r *OperationReader) Request()            { r.pending = true }
func (r *OperationReader) Busy() bool          { return r.pending || r.cancel != nil }
func (r *OperationReader) Deadline() time.Time { return r.next }

func (r *OperationReader) Recover() {
	if r.cancel != nil {
		r.cancel()
		r.generation++
	}
	r.Request()
}

// The binding supplies the next expiry of its transient transfer indicators.
func (r *OperationReader) Schedule(now time.Time, inFlight bool, expiry time.Time) {
	r.next = expiry
	if inFlight {
		r.next = now.Add(500 * time.Millisecond)
	}
}

func (r *OperationReader) Update(ctx context.Context, client *api.Client, post func(func()), apply func([]engine.Operation)) {
	if r.cancel != nil || client == nil || ctx.Err() != nil {
		return
	}
	if !r.pending && (r.next.IsZero() || time.Now().Before(r.next)) {
		return
	}
	work, cancel := context.WithTimeout(ctx, 5*time.Second)
	generation, scheduled := r.generation, r.next
	r.cancel, r.pending, r.next = cancel, false, time.Time{}
	go func() {
		defer cancel()
		ops, err := client.Operations(work, api.OperationsFilter{})
		post(func() {
			r.cancel = nil
			if generation != r.generation || ctx.Err() != nil {
				return
			}
			if err != nil {
				r.next = scheduled
				if !r.next.After(time.Now()) {
					r.next = time.Now().Add(2 * time.Second)
				}
				return
			}
			apply(ops)
		})
	}()
}
