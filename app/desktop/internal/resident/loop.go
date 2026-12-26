// Package resident owns the Helper's native event thread and its system resources.
package resident

import (
	"runtime"
	"slices"
	"sync"
)

type Callbacks struct {
	Ready        func()
	Reopen       func()
	Notification func(string)
	Closing      func()
}

// The OS runs a single application loop in the resident process. Keep pending
// work until readiness, since the IPC endpoint is published before the loop.
var loop struct {
	sync.Mutex
	pending []func()
	running bool
	closed  bool
	done    chan struct{}
	hooks   Callbacks
	cleanup []func()
	onTheme func()
}

func init() {
	loop.done = make(chan struct{})
}

// Run returns on the event thread after native resources have been released.
func Run(hooks Callbacks) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	loop.hooks = hooks
	defer func() {
		loop.Lock()
		loop.closed = true
		loop.pending = nil
		close(loop.done)
		loop.Unlock()
		loop.hooks = Callbacks{}
	}()
	return runPlatform()
}

func ready() {
	loop.Lock()
	loop.running = true
	loop.Unlock()
	loop.hooks.Ready()
	drain()
}

// Post coalesces wakeups without making OS callbacks wait for the event loop.
func Post(fn func()) {
	loop.Lock()
	defer loop.Unlock()
	if loop.closed {
		return
	}
	loop.pending = append(loop.pending, fn)
	if loop.running && len(loop.pending) == 1 {
		wakePlatform()
	}
}

func drain() {
	for {
		loop.Lock()
		if len(loop.pending) == 0 || loop.closed {
			loop.Unlock()
			return
		}
		fn := loop.pending[0]
		loop.pending[0] = nil
		loop.pending = loop.pending[1:]
		if len(loop.pending) == 0 {
			loop.pending = nil
		}
		loop.Unlock()
		fn()
	}
}

// OnMain is synchronous. A worker waiting for a cancelled job must also
// return when the platform tears down its queue.
func OnMain(fn func()) {
	if onMainThread() {
		fn()
		return
	}
	done := make(chan struct{})
	Post(func() { defer close(done); fn() })
	select {
	case <-done:
	case <-loop.done:
	}
}

func Quit() { Post(stop) }

func stop() {
	loop.Lock()
	if loop.closed {
		loop.Unlock()
		return
	}
	loop.closed = true
	loop.Unlock()
	loop.hooks.Closing()
	for _, destroy := range slices.Backward(loop.cleanup) {
		destroy()
	}
	loop.cleanup = nil
	stopPlatform()
}

// OnWillQuit installs a main-thread destructor in reverse acquisition order.
func OnWillQuit(fn func()) { loop.cleanup = append(loop.cleanup, fn) }

func OnThemeUpdated(fn func()) func() {
	loop.onTheme = fn
	return func() { loop.onTheme = nil }
}
