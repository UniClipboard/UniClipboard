package idleheap

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestQuietPeriodAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		a := make(Activity, 1)
		ready := false
		trims := 0
		go a.Run(ctx, func() uint64 { return heapRetryFootprint },
			func(context.Context) bool { return ready },
			func(stage string) {
				if stage == "trim" {
					trims++
				}
			})
		check := func(after time.Duration, want int) {
			t.Helper()
			time.Sleep(after)
			synctest.Wait()
			if trims != want {
				t.Fatalf("got %d collections, want %d", trims, want)
			}
		}
		a.Note(engineapi.EventReceived)
		check(19*time.Second, 0)
		a.Note(engineapi.EventHistory)
		check(time.Second, 0)
		check(19*time.Second, 0)
		ready = true
		check(20*time.Second, 1)
		check(5*time.Second, 2)
		check(time.Minute, 2)
		a.Schedule()
		synctest.Wait()
		cancel()
		check(time.Minute, 2)
	})
}
