// Package plugins owns plugin execution independently of Engine storage and dispatch.
package plugins

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

// A Gate serializes one plugin instance. Waiting consumes the same deadline
// as the call. A nil release means the plugin was never entered.
type Gate chan struct{}

// instanceActionConcurrency bounds simultaneous invocations on one plugin instance.
const instanceActionConcurrency = 1

func NewGate() Gate { return make(Gate, instanceActionConcurrency) }

func (g Gate) Enter(ctx context.Context, budget time.Duration) (context.Context, func()) {
	call, cancel := context.WithTimeout(ctx, budget)
	select {
	case g <- struct{}{}:
		// Both cases can be ready when a waiting caller is cancelled.
		if call.Err() == nil {
			return call, func() {
				cancel()
				<-g
			}
		}
		<-g
	case <-call.Done():
	}
	cancel()
	return nil, nil
}

// Invoke never forwards a panic value, which can contain private content.
func Invoke[T any](ctx context.Context, fn func(context.Context, T) error, input T) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("plugin failed")
		}
	}()
	return fn(ctx, input)
}

// The first failed mutation invalidates the whole invocation, even when the
// plugin ignores its return value. Sealing also stops late writers.
type invocation struct {
	mu     sync.Mutex
	sealed bool
	fault  error
}

func (i *invocation) change(expired string, apply func() error) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.sealed {
		return fault.New(api.CodeResourceExpired, expired)
	}
	if i.fault == nil {
		i.fault = apply()
	}
	return i.fault
}

// seal transfers the staged value to the caller. No writer may alter it after
// this point, even if the plugin retained its context.
func (i *invocation) seal() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.sealed = true
	return i.fault
}
