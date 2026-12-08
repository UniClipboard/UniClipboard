package engine

import (
	"context"
	"errors"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/procmetrics"
)

type perfHistoryStats struct {
	id, runtime     string
	cpuSum, cpuPeak float64
	cpuCount        int
	memSum, memPeak uint64
	memCount        int
	memObserved     bool
	calls           uint64
	last            audit.PerfEntry
	lastRun         string
	carriedHost     bool
}

type perfHistoryFrame struct {
	atMs    int64
	runID   string
	seq     uint64
	kind    string
	entries []audit.PerfEntry
	gap     bool
}

type perfHistoryBucket struct {
	count            int
	gap              bool
	memoryIncomplete bool
	cpu              map[string]float64
	mem              map[string]uint64
}

func (e *Engine) scanPerfHistory(ctx context.Context, sinceMs, untilMs int64, visit func(audit.PerfSample) error) error {
	if e.audit == nil {
		return nil
	}
	cursor := ""
	for {
		batch, next, err := e.audit.QueryPerfSamples(ctx, sinceMs, untilMs, cursor, audit.PerfPageSize())
		if err != nil {
			return err
		}
		for _, sample := range batch {
			basis := procmetrics.PerformanceMemoryBasis()
			for i := range sample.Entries {
				entry := &sample.Entries[i]
				if entry.MemorySupported && (basis == "" || entry.MemoryBasis != basis) {
					entry.MemorySupported = false
					entry.MemoryBytes = 0
					entry.MemoryBasis = "legacy"
				}
			}
			if err := visit(sample); err != nil {
				return err
			}
		}
		if next == "" {
			return nil
		}
		if next == cursor {
			return errors.New("performance cursor did not advance")
		}
		cursor = next
	}
}

func currentPerfRange(q AuditBackgroundPerfQuery) (int64, int64, error) {
	if q.Limit < 0 || q.Limit > 100 {
		return 0, 0, newErr(CodeInvalidArgument, "invalid background performance limit")
	}
	if q.SinceMs < 0 || q.UntilMs < 0 || (q.SinceMs == 0) != (q.UntilMs == 0) || (q.SinceMs > 0 && q.SinceMs > q.UntilMs) {
		return 0, 0, newErr(CodeInvalidArgument, "invalid performance time range")
	}
	if q.SinceMs > 0 {
		return q.SinceMs, q.UntilMs, nil
	}
	now := time.Now().UnixMilli()
	return max(0, now-int64(90*24*time.Hour/time.Millisecond)), now, nil
}

// GetAuditBackgroundPerf returns stored GUI-free intervals and their exact
// summaries from the retained raw process readings.
func (e *Engine) GetAuditBackgroundPerf(ctx context.Context, q AuditBackgroundPerfQuery) (AuditBackgroundPerfResult, error) {
	sinceMs, untilMs, err := currentPerfRange(q)
	if err != nil {
		return AuditBackgroundPerfResult{}, err
	}
	release, enterErr := e.enter(ctx)
	if enterErr != nil {
		return AuditBackgroundPerfResult{}, enterErr
	}
	defer release()
	if e.audit == nil && q.SinceMs > 0 {
		return AuditBackgroundPerfResult{}, newErr(CodeUnavailable, "persistent performance history is disabled")
	}
	return e.backgroundPerfHistory(ctx, sinceMs, untilMs, q.Limit)
}
