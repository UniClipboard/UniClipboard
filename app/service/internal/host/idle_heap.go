package host

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/idleheap"
	"github.com/uniclipboard/unic/internal/procmetrics"
)

func (n *Node) startIdleHeapRelease(ctx context.Context) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return
	}
	idleheap.ConfigureGC()
	n.heapActivity = make(idleheap.Activity, 1)
	n.wg.Go(func() { n.releaseIdleHeap(ctx) })
}

func idleHeapUsage() procmetrics.Snapshot {
	if runtime.GOOS == "windows" {
		// Private commit includes pages that are not resident.
		return procmetrics.ReadPIDPerformanceSnapshot(os.Getpid())
	}
	return procmetrics.ReadPIDSnapshot(os.Getpid())
}

func (n *Node) noteHeapActivity(kind engineapi.EventKind) {
	n.heapActivity.Note(kind)
}

func (n *Node) beginHeapAuditRead() func() {
	n.heapAuditReads.Add(1)
	return func() {
		n.heapAuditReads.Add(-1)
		n.scheduleHeapRelease()
	}
}

func (n *Node) scheduleHeapRelease() {
	n.heapActivity.Schedule()
}

func (n *Node) releaseIdleHeap(ctx context.Context) {
	trace := func(stage string) {
		if os.Getenv("BENCH_HEAP_TIMING") != "1" {
			return
		}
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		fmt.Fprintf(os.Stderr, "heap3225 %d %s %d %d %d %d %d\n", time.Now().UnixMilli(), stage,
			stats.HeapAlloc, stats.HeapInuse, stats.HeapIdle-stats.HeapReleased, stats.NumGC, idleHeapUsage().MemoryFootprintBytes)
	}
	n.heapActivity.Run(ctx, func() uint64 {
		usage := idleHeapUsage()
		if usage.MemoryStatus != procmetrics.StatusOK {
			return 0
		}
		return usage.MemoryFootprintBytes
	}, n.canReleaseHeap, trace)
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
