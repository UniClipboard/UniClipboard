//go:build bench_probe

package desktophost

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime/metrics"
	"sync"
	"time"
)

type desktopBenchRuntimeSample struct {
	UTCMillis    int64   `json:"utc_millis"`
	ElapsedSec   float64 `json:"elapsed_sec"`
	Role         string  `json:"role"`
	PID          int     `json:"pid"`
	HeapAlloc    uint64  `json:"heap_alloc"`
	HeapInuse    uint64  `json:"heap_inuse"`
	HeapSys      uint64  `json:"heap_sys"`
	HeapReleased uint64  `json:"heap_released"`
	StackInuse   uint64  `json:"stack_inuse"`
	NumGC        uint64  `json:"num_gc"`
	Goroutines   uint64  `json:"goroutines"`
	Cache        any     `json:"cache,omitempty"`
}

func StartBenchProbe(sampler func(string) func() any) {
	dir := os.Getenv("UNIC_BENCH_METRICS_DIR")
	if dir == "" {
		return
	}
	role := detectBenchRole(os.Args[1:])
	if role == "command" {
		return
	}
	var cache func() any
	if sampler != nil {
		cache = sampler(role)
	}
	go runDesktopBenchProbe(dir, role, cache)
}

func detectBenchRole(args []string) string {
	role := "launcher"
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--command":
			return "command"
		case "--quick-panel":
			return "quick-panel"
		case "--role":
			if i+1 < len(args) && args[i+1] != "" {
				role = args[i+1]
			}
		}
	}
	return role
}

func runDesktopBenchProbe(dir, role string, cache func() any) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	path := filepath.Join(dir, fmt.Sprintf("%s-%d.runtime.jsonl", role, os.Getpid()))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()

	start := time.Now()
	var mu sync.Mutex
	writeSample := func() {
		s := readDesktopRuntimeMetrics(start, role)
		if cache != nil {
			s.Cache = cache()
		}
		raw, merr := json.Marshal(s)
		if merr != nil {
			return
		}
		mu.Lock()
		_, _ = f.Write(append(raw, '\n'))
		mu.Unlock()
	}

	writeSample()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		writeSample()
	}
}

func readDesktopRuntimeMetrics(start time.Time, role string) desktopBenchRuntimeSample {
	samples := []metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/heap/unused:bytes"},
		{Name: "/memory/classes/heap/free:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
		{Name: "/memory/classes/heap/stacks:bytes"},
		{Name: "/gc/cycles/total:gc-cycles"},
		{Name: "/sched/goroutines:goroutines"},
	}
	metrics.Read(samples)

	get := func(i int) uint64 {
		if samples[i].Value.Kind() == metrics.KindUint64 {
			return samples[i].Value.Uint64()
		}
		return 0
	}

	heapObjects := get(0)
	heapUnused := get(1)
	heapFree := get(2)
	heapReleased := get(3)
	stackInuse := get(4)
	numGC := get(5)
	goroutines := get(6)

	return desktopBenchRuntimeSample{
		UTCMillis:    time.Now().UTC().UnixMilli(),
		ElapsedSec:   time.Since(start).Seconds(),
		Role:         role,
		PID:          os.Getpid(),
		HeapAlloc:    heapObjects,
		HeapInuse:    heapObjects + heapUnused,
		HeapSys:      heapObjects + heapUnused + heapFree + heapReleased,
		HeapReleased: heapReleased,
		StackInuse:   stackInuse,
		NumGC:        numGC,
		Goroutines:   goroutines,
	}
}

// WriteOriginalReady appends only the counters and image dimensions for the selected row.
func WriteOriginalReady(role string, seq, selSeq uint64, w, h int) {
	dir := os.Getenv("UNIC_BENCH_METRICS_DIR")
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0o700)
	ev := map[string]any{
		"event":         "selected-original-ready",
		"role":          role,
		"pid":           os.Getpid(),
		"seq":           seq,
		"selection_seq": selSeq,
		"unix_millis":   time.Now().UTC().UnixMilli(),
		"width":         w,
		"height":        h,
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	path := filepath.Join(dir, fmt.Sprintf("%s-%d.events.jsonl", role, os.Getpid()))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(raw, '\n'))
	_ = f.Close()
}
