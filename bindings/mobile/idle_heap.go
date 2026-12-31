package mobile

import (
	"context"
	"runtime/metrics"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

// The app also hosts the UI and native runtimes. Count Go heap pages,
// including idle pages that have not yet been returned to the OS.
func retainedHeapBytes() uint64 {
	samples := []metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/heap/unused:bytes"},
		{Name: "/memory/classes/heap/free:bytes"},
	}
	metrics.Read(samples)
	var total uint64
	for _, sample := range samples {
		total += sample.Value.Uint64()
	}
	return total
}

func (m *Engine) canReleaseHeap(ctx context.Context) bool {
	ops, err := m.e.ListOperations(ctx)
	if err != nil {
		return false
	}
	for _, op := range ops {
		if (op.Kind == engineapi.OperationSend || op.Kind == engineapi.OperationReceive) && !op.Done() {
			return false
		}
	}
	return true
}
