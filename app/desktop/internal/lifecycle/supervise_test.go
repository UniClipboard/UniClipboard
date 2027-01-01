package lifecycle

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

// The service can refuse the clipboard after Desktop has opened without it.
func TestSuperviseRestartsAfterLateRefusal(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var asked atomic.Int32
		client := api.NewClientWithHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path != "/v1/desktop/clipboard/enable":
				_, _ = w.Write([]byte("{}")) // The service still answers.
			case asked.Add(1) == 1:
				after(5*time.Second, answer(http.StatusConflict, ""))(w, r)
			}
		}))
		var adapters *Adapters
		starts := 0
		start := func(ctx context.Context) (err error) {
			starts++
			adapters, err = Attach(ctx, t.Context(), client, Integrations{DaemonClipboard: true})
			return err
		}
		if err := start(t.Context()); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		Supervisor{
			Client:  client,
			Current: func() (*Process, *Adapters, bool) { return nil, adapters, true },
			Pause:   func() { adapters.Stop(); adapters = nil },
			Start:   start,
		}.Run(ctx)
		if adapters != nil {
			adapters.Stop()
		}
		if starts != 2 || asked.Load() != 2 {
			t.Fatalf("started %d times and asked %d times, want 2 and 2", starts, asked.Load())
		}
	})
}

func TestTraySuperviseBacksOffAfterFailedStarts(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	r := Supervisor{
		Current: func() (*Process, *Adapters, bool) { return nil, nil, true },
	}

	var mu sync.Mutex
	var attempts []time.Time
	done := make(chan struct{})
	failCount := 3
	r.Start = func(context.Context) error {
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
		r.superviseWith(ctx, 20*time.Millisecond, 100*time.Millisecond)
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
