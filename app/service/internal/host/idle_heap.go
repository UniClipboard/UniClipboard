package host

import (
	"context"
	"os"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/procmetrics"
)

const (
	heapQuietPeriod      = 20 * time.Second
	heapReleaseCooldown  = 25 * time.Second
	heapReleaseFootprint = 28_000_000
	daemonGCPercent      = 25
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

func (n *Node) noteHeapActivity(kind engine.EventKind) {
	switch kind {
	case engine.EventOperations, engine.EventHistory, engine.EventApply, engine.EventReceived:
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
	timer := time.NewTimer(heapQuietPeriod)
	defer timer.Stop()
	timer.Stop()
	var tick <-chan time.Time
	var nextRelease time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-n.heapActivity:
			timer.Reset(max(heapQuietPeriod, time.Until(nextRelease)))
			tick = timer.C
		case <-tick:
			tick = nil
			usage := procmetrics.ReadPIDSnapshot(os.Getpid())
			if usage.MemoryStatus != procmetrics.StatusOK || usage.MemoryFootprintBytes < heapReleaseFootprint {
				continue
			}
			if !n.canReleaseHeap(ctx) {
				timer.Reset(heapQuietPeriod)
				tick = timer.C
				continue
			}
			debug.FreeOSMemory()
			nextRelease = time.Now().Add(heapReleaseCooldown)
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
		if (op.Kind == engine.OperationSend || op.Kind == engine.OperationReceive) && !op.Done() {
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
