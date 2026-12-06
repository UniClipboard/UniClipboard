package host

import (
	"context"
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/procmetrics"
)

const (
	heapQuietPeriod     = 20 * time.Second
	heapReleaseCooldown = time.Minute
	heapFreeThreshold   = 8 << 20
	heapProcessBudget   = 40 << 20
)

func (n *Node) startIdleHeapRelease(ctx context.Context) {
	if runtime.GOOS != "darwin" {
		return
	}
	n.heapActivity = make(chan struct{}, 1)
	n.wg.Go(func() { n.releaseIdleHeap(ctx) })
}

func (n *Node) noteHeapActivity(kind engine.EventKind) {
	if n.heapActivity == nil {
		return
	}
	switch kind {
	case engine.EventOperations, engine.EventHistory, engine.EventApply:
		select {
		case n.heapActivity <- struct{}{}:
		default:
		}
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
			if n.canReleaseHeap(ctx) && ctx.Err() == nil && len(n.heapActivity) == 0 {
				debug.FreeOSMemory()
				nextRelease = time.Now().Add(heapReleaseCooldown)
			}
		}
	}
}

func (n *Node) canReleaseHeap(ctx context.Context) bool {
	if ctx.Err() != nil || len(n.heapActivity) != 0 {
		return false
	}
	samples := []metrics.Sample{{Name: "/memory/classes/heap/free:bytes"}}
	metrics.Read(samples)
	if samples[0].Value.Uint64() < heapFreeThreshold {
		return false
	}
	usage := procmetrics.ReadPIDSnapshot(os.Getpid())
	if usage.MemoryStatus != procmetrics.StatusOK || usage.MemoryFootprintBytes < heapProcessBudget {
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
	return !n.submissions.hasPending()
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
