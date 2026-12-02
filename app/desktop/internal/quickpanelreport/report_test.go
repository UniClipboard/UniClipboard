package quickpanelreport

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/observability"
)

func f64ptr(v float64) *float64 { return &v }

func TestReporterSubmitDisableAndBounds(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var got []observability.QuickPanelSample
	sentCh := make(chan struct{}, 8)
	r := New(ctx, Options{
		SendFunc: func(_ context.Context, s observability.QuickPanelSample) error {
			mu.Lock()
			got = append(got, s)
			mu.Unlock()
			sentCh <- struct{}{}
			return nil
		},
	})
	defer r.Close()

	// Disabled initially when Settings is nil: drops silently.
	r.Submit(observability.QuickPanelSample{
		Event:           "open_duration",
		Milestone:       "first_frame",
		Trigger:         "hotkey",
		Warmth:          "warm",
		DurationSeconds: f64ptr(0.05),
	})
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	if len(got) != 0 {
		t.Fatalf("expected 0 samples while disabled, got %d", len(got))
	}
	mu.Unlock()

	// Enable and submit valid + invalid samples.
	r.SetEnabled(true)
	r.Submit(observability.QuickPanelSample{Event: "invalid_event"})
	r.Submit(observability.QuickPanelSample{
		Event:           "open_duration",
		Milestone:       "input_ready",
		Trigger:         "hotkey",
		Warmth:          "warm",
		DurationSeconds: f64ptr(0.08),
	})

	select {
	case <-sentCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for enabled sample")
	}

	mu.Lock()
	if len(got) != 1 || got[0].Milestone != "input_ready" {
		t.Fatalf("unexpected received samples: %+v", got)
	}
	mu.Unlock()
}

func TestReporterDisableCancelsInFlightAndDrains(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	r := New(ctx, Options{
		SendFunc: func(callCtx context.Context, _ observability.QuickPanelSample) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-callCtx.Done()
			select {
			case canceled <- struct{}{}:
			default:
			}
			return callCtx.Err()
		},
	})
	defer r.Close()

	r.SetEnabled(true)
	for i := 0; i < queueCap+10; i++ {
		r.Submit(observability.QuickPanelSample{
			Event:           "open_stage",
			Stage:           "placement",
			Warmth:          "warm",
			DurationSeconds: f64ptr(0.01),
		})
	}

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("in-flight send never started")
	}

	r.SetEnabled(false)

	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("SetEnabled(false) did not cancel in-flight send")
	}
}
