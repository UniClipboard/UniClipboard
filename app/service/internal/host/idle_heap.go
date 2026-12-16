package host

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"time"

	"modernc.org/libc"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/procmetrics"
)

const (
	heapQuietPeriod      = 20 * time.Second
	heapReleaseCooldown  = 25 * time.Second
	heapReleaseFootprint = 24_000_000
	heapRetryDelay       = 5 * time.Second
	heapRetryFootprint   = 25_000_000
	daemonGCPercent      = 15
)

func (n *Node) startIdleHeapRelease(ctx context.Context) {
	if runtime.GOOS != "darwin" {
		return
	}
	if _, configured := os.LookupEnv("GOGC"); !configured {
		debug.SetGCPercent(daemonGCPercent)
	}
	n.heapActivity = make(chan struct{}, 1)
	n.wg.Go(func() { n.releaseIdleHeap(ctx) })
}

func (n *Node) noteHeapActivity(kind engineapi.EventKind) {
	switch kind {
	case engineapi.EventDevices, engineapi.EventOperations, engineapi.EventHistory, engineapi.EventApply, engineapi.EventReceived:
		n.scheduleHeapRelease()
	}
}

func (n *Node) beginHeapAuditRead() func() {
	n.heapAuditReads.Add(1)
	return func() {
		n.heapAuditReads.Add(-1)
		n.scheduleHeapRelease()
	}
}

func (n *Node) scheduleHeapRelease() {
	select {
	case n.heapActivity <- struct{}{}:
	default:
	}
}

func (n *Node) releaseIdleHeap(ctx context.Context) {
	trace := func(stage string) {
		if os.Getenv("BENCH_HEAP_TIMING") != "1" {
			return
		}
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		fmt.Fprintf(os.Stderr, "heap3225 %d %s %d %d %d %d %d\n", time.Now().UnixMilli(), stage,
			stats.HeapAlloc, stats.HeapInuse, stats.HeapIdle-stats.HeapReleased, stats.NumGC, procmetrics.ReadPIDSnapshot(os.Getpid()).MemoryFootprintBytes)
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
		case <-n.heapActivity:
			trace("reset")
			retry = false
			timer.Reset(max(heapQuietPeriod, time.Until(nextRelease)))
			tick = timer.C
		case <-tick:
			trace("tick")
			tick = nil
			usage := procmetrics.ReadPIDSnapshot(os.Getpid())
			budget := uint64(heapReleaseFootprint)
			if retry {
				budget = heapRetryFootprint
			}
			if usage.MemoryStatus != procmetrics.StatusOK || usage.MemoryFootprintBytes < budget {
				continue
			}
			if !n.canReleaseHeap(ctx) {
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

func (n *Node) canReleaseHeap(ctx context.Context) bool {
	if ctx.Err() != nil || len(n.heapActivity) != 0 || n.heapAuditReads.Load() != 0 {
		return false
	}
	ops, err := n.e.ListOperations(ctx)
	if err != nil {
		return false
	}
	for _, op := range ops {
		if (op.Kind == engineapi.OperationSend || op.Kind == engineapi.OperationReceive) && !op.Done() {
			return false
		}
	}
	return !n.submissions.hasPending() && n.heapAuditReads.Load() == 0 && len(n.heapActivity) == 0 && ctx.Err() == nil
}

func (s *submissionState) hasPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, record := range s.entries {
		if record.at.IsZero() {
			return true
		}
	}
	return false
}
