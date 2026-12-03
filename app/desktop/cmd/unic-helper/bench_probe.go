//go:build bench_probe

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

func init() {
	startBenchProbe = func(ctx context.Context) {
		if dir := os.Getenv("UNIC_BENCH_METRICS_DIR"); dir != "" {
			go sampleTrayRuntime(ctx, dir)
		}
	}
}

func sampleTrayRuntime(ctx context.Context, dir string) {
	path := filepath.Join(dir, fmt.Sprintf("helper-%d.runtime.jsonl", os.Getpid()))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	started := time.Now()
	encoder := json.NewEncoder(file)
	for {
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		if err := encoder.Encode(map[string]any{
			"utc_millis": time.Now().UnixMilli(), "elapsed_sec": time.Since(started).Seconds(),
			"role": "helper", "pid": os.Getpid(), "heap_alloc": mem.HeapAlloc, "heap_inuse": mem.HeapInuse,
			"heap_sys": mem.HeapSys, "heap_released": mem.HeapReleased, "stack_inuse": mem.StackInuse,
			"num_gc": mem.NumGC, "goroutines": runtime.NumGoroutine(),
		}); err != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
