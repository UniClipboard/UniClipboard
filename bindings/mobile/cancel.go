package mobile

import (
	"context"
	"sync"
)

// CancelToken bridges cancellation across the gomobile boundary.
type CancelToken struct {
	once   sync.Once
	ctx    context.Context
	cancel context.CancelFunc
}

// NewCancelToken creates a new cancellable token.
func NewCancelToken() *CancelToken {
	return &CancelToken{}
}

// Cancel marks the token as cancelled and aborts all associated active calls.
func (t *CancelToken) Cancel() {
	if t == nil {
		return
	}
	t.context()
	t.cancel()
}

func (t *CancelToken) context() context.Context {
	if t == nil {
		return context.Background()
	}
	t.once.Do(func() {
		t.ctx, t.cancel = context.WithCancel(context.Background())
	})
	return t.ctx
}

func withToken(t *CancelToken) (context.Context, context.CancelFunc) {
	return context.WithCancel(t.context())
}

func withSubmissionToken(t *CancelToken, cancelOnContext bool) (context.Context, context.CancelFunc) {
	if t != nil && cancelOnContext {
		// The host owns queued work after the bridge call returns.
		return t.context(), func() {}
	}
	return withToken(t)
}
