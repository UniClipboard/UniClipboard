package procmetrics

import (
	"os"
	"runtime"
	"testing"
	"time"
)

func TestReadPIDSnapshotSelf(t *testing.T) {
	snap := ReadPIDSnapshot(os.Getpid())
	if snap.Monotonic.IsZero() {
		t.Fatal("expected non-zero monotonic timestamp")
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" || runtime.GOOS == "windows" {
		if snap.CPUStatus != StatusOK {
			t.Fatalf("expected CPUStatus ok on %s, got %q", runtime.GOOS, snap.CPUStatus)
		}
		if snap.MemoryStatus != StatusOK || snap.MemoryFootprintBytes == 0 {
			t.Fatalf("expected MemoryStatus ok with non-zero bytes on %s, got status=%q bytes=%d", runtime.GOOS, snap.MemoryStatus, snap.MemoryFootprintBytes)
		}
	}
}

func TestReadPIDSnapshotInvalid(t *testing.T) {
	snap := ReadPIDSnapshot(0)
	if snap.CPUStatus != StatusError || snap.MemoryStatus != StatusError {
		t.Fatalf("expected error statuses for pid 0, got cpu=%q mem=%q", snap.CPUStatus, snap.MemoryStatus)
	}
}

func TestSamplerCPUPercentAndSleepJump(t *testing.T) {
	s := NewSampler()
	t0 := time.Now()
	d0 := s.SampleSnapshot(Snapshot{Monotonic: t0, CPUTime: 1.0, CPUStatus: StatusOK}, 5*time.Second)
	if _, ok := d0.CPUPercent(); ok {
		t.Fatal("expected no CPU percent on initial baseline sample")
	}

	d1 := s.SampleSnapshot(Snapshot{Monotonic: t0.Add(5 * time.Second), CPUTime: 1.25, CPUStatus: StatusOK}, 5*time.Second)
	pct, ok := d1.CPUPercent()
	if !ok || pct < 4.9 || pct > 5.1 {
		t.Fatalf("expected ~5%% CPU, got pct=%.2f ok=%v", pct, ok)
	}

	// Jumping > 3*expectedInterval triggers SleepJumped and suppresses utilization.
	d2 := s.SampleSnapshot(Snapshot{Monotonic: t0.Add(30 * time.Second), CPUTime: 2.0, CPUStatus: StatusOK}, 5*time.Second)
	if !d2.SleepJumped {
		t.Fatal("expected SleepJumped=true across 25s gap with 5s interval")
	}
	if _, ok := d2.CPUPercent(); ok {
		t.Fatal("expected CPUPercent suppressed when SleepJumped=true")
	}
}
