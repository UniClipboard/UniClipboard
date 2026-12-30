// Package idleheap reclaims memory after bursts of Engine activity.
package idleheap

import (
	"context"
	"os"
	"runtime"
	"runtime/debug"
	"time"

	"modernc.org/libc"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

const (
	heapQuietPeriod      = 20 * time.Second
	heapReleaseCooldown  = 25 * time.Second
	heapReleaseFootprint = 24_000_000
	heapRetryDelay       = 5 * time.Second
	heapRetryFootprint   = 25_000_000
	gcPercent            = 15
)

// ConfigureGC preserves explicit runtime settings.
func ConfigureGC() {
	if _, configured := os.LookupEnv("GOGC"); !configured {
		debug.SetGCPercent(gcPercent)
	}
}

// Activity coalesces bursts without blocking Engine event delivery.
type Activity chan struct{}

func (a Activity) Note(kind engineapi.EventKind) {
	switch kind {
	case engineapi.EventDevices, engineapi.EventOperations, engineapi.EventHistory, engineapi.EventApply, engineapi.EventReceived:
		a.Schedule()
	}
}

func (a Activity) Schedule() {
	select {
	case a <- struct{}{}:
	default:
	}
}

// Run stops with the host context. A zero measurement skips collection.
func (a Activity) Run(ctx context.Context, usage func() uint64, ready func(context.Context) bool, trace func(string)) {
	if trace == nil {
		trace = func(string) {}
	}
	timer := time.NewTimer(heapQuietPeriod)
	defer timer.Stop()
	timer.Stop()
	var tick <-chan time.Time
	var nextRelease time.Time
	var retry bool
	for {
		select {
		case <-ctx.Done():
			return
		case <-a:
			trace("reset")
			retry = false
			timer.Reset(max(heapQuietPeriod, time.Until(nextRelease)))
			tick = timer.C
		case <-tick:
			trace("tick")
			tick = nil
			bytes := usage()
			budget := uint64(heapReleaseFootprint)
			if retry {
				budget = heapRetryFootprint
			}
			if bytes < budget {
				continue
			}
			if !ready(ctx) || len(a) != 0 || ctx.Err() != nil {
				trace("busy")
				timer.Reset(heapQuietPeriod)
				tick = timer.C
				continue
			}
			// The first collection moves unused sync.Pool buffers to the
			// victim cache. FreeOSMemory collects again before scavenging.
			if !retry {
				runtime.GC()
			}
			debug.FreeOSMemory()
			// SQLite's allocator retains empty mappings outside the Go heap.
			_ = libc.MemTrim()
			trace("trim")
			nextRelease = time.Now().Add(heapReleaseCooldown)
			if !retry {
				retry = true
				timer.Reset(heapRetryDelay)
				tick = timer.C
			}
		}
	}
}
