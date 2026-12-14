package plugins

import (
	"sync"
	"time"
)

// Activity records cumulative calls and execution time as a single reading.
// Sampling an idle plugin does not create a counter.
type Activity struct {
	mu   sync.Mutex
	byID map[string]execution
}

type execution struct {
	calls   uint64
	elapsed time.Duration
}

func (a *Activity) Record(id string, elapsed time.Duration) {
	if id == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.byID == nil {
		a.byID = make(map[string]execution)
	}
	v := a.byID[id]
	v.calls++
	v.elapsed += max(0, elapsed)
	a.byID[id] = v
}

func (a *Activity) Snapshot(id string) (uint64, time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := a.byID[id]
	return v.calls, v.elapsed
}
