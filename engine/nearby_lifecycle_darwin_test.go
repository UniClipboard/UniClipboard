//go:build darwin && !ios

package engine_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/procmetrics"
)

// Run this test alone. The sampler includes both Engines and the host driver.
// Use a complete warm-up to account for process-wide worker pools.
func TestNearbyFileLifecycleEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" || os.Getenv("UNIC_NEARBY_LOAD") != "1" || os.Getenv("UNIC_NEARBY_ROLE") != "" {
		t.Skip("requires an isolated macOS process and private LAN")
	}
	sampler := procmetrics.NewSampler()
	counts := func() (int, int) {
		entries, err := os.ReadDir("/dev/fd")
		if err != nil || len(entries) == 0 {
			t.Fatal("cannot count process descriptors")
		}
		return len(entries), runtime.NumGoroutine()
	}
	var baselineFD, baselineWorkers int
	for cycle := range 4 {
		if !t.Run(fmt.Sprintf("cycle-%d", cycle), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			m := &nearbyMultiRun{t: t, ctx: ctx}
			t.Cleanup(m.save)
			measure := func(phase string) {
				delta := sampler.Sample(0)
				if !delta.HasWindow || delta.SleepJumped || delta.CPUStatus != procmetrics.StatusOK || delta.MemoryStatus != procmetrics.StatusOK || delta.WakeupsStatus != procmetrics.StatusOK {
					t.Fatal("missing process counters or invalid sample window")
				}
				fd, workers := counts()
				m.record("cycle=%d phase=%s wall_ms=%.3f cpu_ms=%.3f footprint_bytes=%d wakeups=%d fd=%d workers=%d", cycle, phase, 1000*delta.WindowSeconds, 1000*delta.CPUSeconds, delta.MemoryFootprintBytes, delta.Wakeups, fd, workers)
			}
			sampler.Prime()
			time.Sleep(time.Second)
			measure("off")
			a, b := m.start("left"), m.start("right")
			window, err := a.Nearby(ctx, api.NearbyRequest{Action: "open"})
			m.check("open discovery", err)
			sampler.Prime()
			time.Sleep(time.Second)
			measure("pairing")
			_, err = a.Nearby(ctx, api.NearbyRequest{Action: "close", Window: window.Window})
			m.check("rotate discovery", err)
			m.pair(a, b)
			sampler.Prime()
			time.Sleep(time.Second)
			measure("idle")
			for _, phase := range []string{"first", "warm", "recovered"} {
				if phase == "recovered" {
					sampler.Prime()
					fresh := a.DropNearbyForTest(string(b.id), true)
					if fresh == nil {
						t.Fatal("missing primary before recovery")
					}
					m.wait("socket replacement", fresh)
					measure("reconnect")
				}
				src := a.source(t, phase, false)
				src.data = nearbyPayload(phase, 32<<20+1)
				sampler.Prime()
				m.finish(m.send(a, phase, src.input(), "", b), nil, "")
				measure(phase)
				src.check(t, 1, 1)
				got, err := os.ReadFile(filepath.Join(b.inbox, src.name))
				m.check("read published file", err)
				if !bytes.Equal(src.data, got) {
					t.Fatal("incorrect published file")
				}
			}
			if b.adopted.Load() != 3 || a.starts.Load() != 3 {
				t.Fatal("unexpected send or publication count")
			}
		}) {
			return
		}
		// Subtest cleanups closed both Engines and removed their profiles.
		runtime.GC()
		time.Sleep(time.Second)
		fd, workers := counts()
		if cycle == 0 {
			baselineFD, baselineWorkers = fd, workers
		}
		t.Logf("cycle=%d phase=closed fd=%d workers=%d fd_delta=%d workers_delta=%d", cycle, fd, workers, fd-baselineFD, workers-baselineWorkers)
		if fd > baselineFD || workers > baselineWorkers {
			t.Fatal("resource count grew after close")
		}
	}
}
