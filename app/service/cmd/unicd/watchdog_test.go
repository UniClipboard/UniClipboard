package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/observability"
)

func TestHangWatchdogTriggersRateLimitsAndRedacts(t *testing.T) {
	dir := t.TempDir()
	var logged []string
	obs := observability.New(observability.Options{
		Dir: dir,
		LocalOutput: func(rec []byte) {
			logged = append(logged, string(rec))
		},
	})
	defer func() { obs.Close(context.Background()) }()

	var tick int32
	baseTime := time.Date(2026, 12, 2, 2, 0, 0, 0, time.UTC)
	var nowOffset atomic.Int64

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		runHangWatchdog(ctx, hangWatchdogOptions{
			Dir:          dir,
			Interval:     5 * time.Millisecond,
			ProbeTimeout: 20 * time.Millisecond,
			Threshold:    2,
			MinGap:       time.Hour,
			Logger:       obs.Logger(),
			Now: func() time.Time {
				return baseTime.Add(time.Duration(nowOffset.Add(1)) * time.Second)
			},
			ProbeStatus: func(context.Context) error {
				n := atomic.AddInt32(&tick, 1)
				switch n {
				case 1:
					return context.DeadlineExceeded // transient failure
				case 2:
					return nil // recovery resets consecutive counter
				case 3, 4, 5, 6:
					return context.DeadlineExceeded // sustained hang
				default:
					cancel()
					return context.DeadlineExceeded
				}
			},
			ProbeService: func(context.Context) error {
				return nil // HTTP alive, Engine deadlocked
			},
			CaptureStack: func() []byte {
				return []byte("goroutine 1 [semacquire]:\n\t" + filepath.Join(dir, "secret-path.go") + ":42\n")
			},
		})
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("watchdog did not stop in time")
	}

	entries, err := os.ReadDir(filepath.Join(dir, "logs"))
	if err != nil {
		t.Fatalf("read logs dir: %v", err)
	}
	var hangFiles []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "hang-") && strings.HasSuffix(e.Name(), ".txt") {
			hangFiles = append(hangFiles, e.Name())
		}
	}
	if len(hangFiles) != 1 {
		t.Fatalf("expected exactly 1 rate-limited hang snapshot, got %d (%v)", len(hangFiles), hangFiles)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "logs", hangFiles[0]))
	if err != nil {
		t.Fatalf("read hang snapshot: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, "service_probe=ok\n") || !strings.Contains(text, "status_probe=timeout\n") {
		t.Fatalf("missing probe status header in hang snapshot:\n%s", text)
	}
	if strings.Contains(text, dir) {
		t.Fatalf("profile path leaked into hang snapshot:\n%s", text)
	}
	if !strings.Contains(text, "<profile>") {
		t.Fatalf("expected redacted <profile> marker in hang snapshot:\n%s", text)
	}

	// Verify structured log event was emitted through observability allowlist.
	found := false
	for _, line := range logged {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err == nil && rec["msg"] == "service.hang_detected" {
			found = true
			if rec["service_probe"] != "ok" || rec["status_probe"] != "timeout" || rec["goroutines"] == "" {
				t.Fatalf("unexpected hang log attributes: %v", rec)
			}
		}
	}
	if !found {
		t.Fatalf("expected service.hang_detected log record, got %v", logged)
	}
}

func TestWriteHangSnapshotPrunesOldest(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 2, 2, 0, 0, 0, time.UTC)
	for i := 0; i < maxHangSnapshots+3; i++ {
		if err := writeHangSnapshot(dir, base.Add(time.Duration(i)*time.Second), "ok", "timeout", 10, []byte("stack\n")); err != nil {
			t.Fatalf("writeHangSnapshot %d: %v", i, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, "logs"))
	if err != nil {
		t.Fatalf("read logs dir: %v", err)
	}
	var count int
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "hang-") && strings.HasSuffix(e.Name(), ".txt") {
			count++
		}
	}
	if count != maxHangSnapshots {
		t.Fatalf("expected %d retained hang snapshots, got %d", maxHangSnapshots, count)
	}
}
