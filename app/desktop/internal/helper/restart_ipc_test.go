package helper

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestTrayRuntimeRestartCommandGuards(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	mgr, err := config.Open(cfgPath, nil)
	if err != nil {
		t.Fatal(err)
	}

	newRuntime := func() *trayRuntime {
		r := &trayRuntime{
			ctx:         ctx,
			cancel:      cancel,
			dir:         t.TempDir(),
			socket:      filepath.Join(t.TempDir(), "unic.sock"),
			settings:    mgr,
			nativeReady: make(chan struct{}),
		}
		close(r.nativeReady)
		return r
	}

	t.Run("retiring returns unavailable", func(t *testing.T) {
		r := newRuntime()
		r.retiring = true
		if _, err := r.handler(ctx, "restart", nil); !errors.Is(err, desktopprocess.ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
	})

	t.Run("paused returns migration error", func(t *testing.T) {
		r := newRuntime()
		r.paused = true
		if _, err := r.handler(ctx, "restart", nil); err == nil {
			t.Fatal("expected error while paused for migration")
		}
	})

	t.Run("concurrent desktop transition rejects the restart", func(t *testing.T) {
		r := newRuntime()
		r.opening.Lock()
		defer r.opening.Unlock()
		if _, err := r.handler(ctx, "restart", nil); err == nil {
			t.Fatal("expected error while another desktop transition holds the lock")
		}
	})

	t.Run("start-runtime fast path does not block on opening lock when already active", func(t *testing.T) {
		r := newRuntime()
		r.state.Ready = true
		r.adapters = &lifecycle.Adapters{}
		r.opening.Lock()
		defer r.opening.Unlock()
		if _, err := r.handler(ctx, "start-runtime", nil); err != nil {
			t.Fatalf("start-runtime = %v, want nil without waiting on opening lock", err)
		}
	})

	t.Run("start-runtime respects pause and retiring barriers", func(t *testing.T) {
		r := newRuntime()
		r.state.Ready = true
		r.adapters = &lifecycle.Adapters{}
		r.paused = true
		if r.isReadyFast() {
			t.Fatal("paused runtime must not take start-runtime fast path")
		}
		r.paused = false
		r.retiring = true
		if r.isReadyFast() {
			t.Fatal("retiring runtime must not take start-runtime fast path")
		}
		if _, err := r.handler(ctx, "start-runtime", nil); !errors.Is(err, desktopprocess.ErrUnavailable) {
			t.Fatalf("retiring start-runtime = %v, want ErrUnavailable", err)
		}
	})

	t.Run("start-runtime joins in-flight async startup without blocking on opening lock", func(t *testing.T) {
		r := newRuntime()
		attempt := &runtimeStartAttempt{done: make(chan struct{})}
		r.bgStart = attempt
		r.opening.Lock()
		defer r.opening.Unlock()
		// Hold runtimeMu to verify start-runtime waits on attempt.done rather than blocking on isReadyFast.
		r.runtimeMu.Lock()

		done := make(chan error, 1)
		go func() {
			_, err := r.handler(ctx, "start-runtime", nil)
			done <- err
		}()

		r.mu.Lock()
		r.state.Ready = true
		r.mu.Unlock()
		r.adapters = &lifecycle.Adapters{}
		r.runtimeMu.Unlock()
		close(attempt.done)

		if err := <-done; err != nil {
			t.Fatalf("start-runtime = %v, want nil", err)
		}
		r.bgStartMu.Lock()
		remaining := r.bgStart
		r.bgStartMu.Unlock()
		if remaining != nil {
			t.Fatal("completed async startup attempt was not cleared")
		}
	})

	t.Run("start-runtime surfaces failed async startup once and clears it for retry", func(t *testing.T) {
		r := newRuntime()
		boom := errors.New("boom")
		attempt := &runtimeStartAttempt{done: make(chan struct{}), err: boom}
		close(attempt.done)
		r.bgStart = attempt

		if _, err := r.handler(ctx, "start-runtime", nil); !errors.Is(err, boom) {
			t.Fatalf("start-runtime = %v, want %v", err, boom)
		}
		if joined, err := r.awaitAsyncStartup(ctx); joined || err != nil {
			t.Fatalf("second awaitAsyncStartup = (%v, %v), want (false, nil)", joined, err)
		}
	})

	t.Run("start-runtime honors context cancellation while awaiting async startup", func(t *testing.T) {
		r := newRuntime()
		attempt := &runtimeStartAttempt{done: make(chan struct{})}
		r.bgStart = attempt

		callCtx, callCancel := context.WithCancel(ctx)
		callCancel()
		if _, err := r.handler(callCtx, "start-runtime", nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("start-runtime = %v, want context.Canceled", err)
		}
		r.bgStartMu.Lock()
		stillPresent := r.bgStart == attempt
		r.bgStartMu.Unlock()
		if !stillPresent {
			t.Fatal("cancelled waiter must not clear still-running async startup")
		}
		r.pauseAdmission()
		r.bgStartMu.Lock()
		cleared := r.bgStart == nil
		r.bgStartMu.Unlock()
		if !cleared {
			t.Fatal("pauseAdmission must clear pending async startup")
		}
	})
}
