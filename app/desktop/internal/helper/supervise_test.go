package helper

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
)

func TestTraySuperviseBacksOffAfterFailedStarts(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	r := &trayRuntime{
		ctx:    ctx,
		wanted: true,
	}

	var mu sync.Mutex
	var attempts []time.Time
	done := make(chan struct{})
	failCount := 3
	startFn := func(context.Context, host.StartMode) error {
		mu.Lock()
		n := len(attempts)
		attempts = append(attempts, time.Now())
		mu.Unlock()
		// Simulate a start attempt slower than poll; a ticker would fire immediately with 0ms gap.
		time.Sleep(35 * time.Millisecond)
		if n < failCount {
			return errors.New("clipboard_enable unavailable")
		}
		cancel()
		return nil
	}

	go func() {
		defer close(done)
		r.superviseWith(20*time.Millisecond, 100*time.Millisecond, startFn)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("superviseWith did not finish")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(attempts) != 4 {
		t.Fatalf("got %d attempts, want 4", len(attempts))
	}
	// Gaps between start times include the 35ms startFn duration plus the backoff wait:
	// gap0 >= 35ms + 20ms, gap1 >= 35ms + 40ms, gap2 >= 35ms + 80ms.
	gap0 := attempts[1].Sub(attempts[0])
	gap1 := attempts[2].Sub(attempts[1])
	gap2 := attempts[3].Sub(attempts[2])
	if gap0 < 45*time.Millisecond {
		t.Fatalf("first retry fired too quickly: %v (expected >= 45ms)", gap0)
	}
	if gap1 < 65*time.Millisecond {
		t.Fatalf("second retry did not back off: %v (expected >= 65ms)", gap1)
	}
	if gap2 < 100*time.Millisecond {
		t.Fatalf("third retry did not back off: %v (expected >= 100ms)", gap2)
	}
}
