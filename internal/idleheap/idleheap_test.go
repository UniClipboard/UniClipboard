package idleheap

import (
	"context"
	"sync/atomic"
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
		var ready atomic.Bool
		var trims atomic.Int64
		go a.Run(ctx, func() uint64 { return heapRetryFootprint },
			func(context.Context) bool { return ready.Load() },
			func(stage string) {
				if stage == "trim" {
					trims.Add(1)
				}
			})
		check := func(after time.Duration, want int64) {
			t.Helper()
			time.Sleep(after)
			synctest.Wait()
			if got := trims.Load(); got != want {
				t.Fatalf("got %d collections, want %d", got, want)
			}
		}
		a.Note(engineapi.EventReceived)
		check(19*time.Second, 0)
		a.Note(engineapi.EventHistory)
		check(time.Second, 0)
		check(19*time.Second, 0)
		ready.Store(true)
		check(20*time.Second, 1)
		check(5*time.Second, 2)
		check(time.Minute, 2)
		a.Schedule()
		synctest.Wait()
		cancel()
		check(time.Minute, 2)
	})
}
