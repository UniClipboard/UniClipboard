package engine

import (
	"testing"
	"time"
)

func TestShouldSwitchToP2P(t *testing.T) {
	now := time.Now()
	chunkBytes := int64(1 << 20)

	t.Run("fast_p2p_vs_slow_relay_switches", func(t *testing.T) {
		got := shouldSwitchToP2P(
			5*time.Millisecond,
			chunkBytes,
			5,
			5*chunkBytes,
			now.Add(-400*time.Millisecond),
			now.Add(-200*time.Millisecond),
			2,
			2*chunkBytes,
			3,
			3,
		)
		if !got {
			t.Fatalf("expected fast P2P (5ms/chunk) vs slow Relay (200ms/chunk) to switch")
		}
	})

	t.Run("slow_p2p_vs_fast_relay_keeps_relay", func(t *testing.T) {
		got := shouldSwitchToP2P(
			250*time.Millisecond,
			chunkBytes,
			5,
			5*chunkBytes,
			now.Add(-60*time.Millisecond),
			now.Add(-10*time.Millisecond),
			2,
			2*chunkBytes,
			3,
			3,
		)
		if got {
			t.Fatalf("expected slow P2P (250ms/chunk) vs fast Relay (30ms/chunk) to keep Relay")
		}
	})

	t.Run("inconclusive_zero_relay_progress_before_probe_dur_keeps_relay", func(t *testing.T) {
		got := shouldSwitchToP2P(
			100*time.Millisecond,
			chunkBytes,
			5,
			5*chunkBytes,
			now.Add(-40*time.Millisecond),
			now.Add(-40*time.Millisecond),
			0,
			0,
			3,
			3,
		)
		if got {
			t.Fatalf("expected inconclusive early Relay progress to keep Relay")
		}
	})

	t.Run("below_min_remaining_threshold_keeps_relay", func(t *testing.T) {
		got := shouldSwitchToP2P(
			1*time.Millisecond,
			chunkBytes,
			1,
			chunkBytes,
			now.Add(-2*time.Second),
			now.Add(-2*time.Second),
			0,
			0,
			1,
			3,
		)
		if got {
			t.Fatalf("expected remaining work below threshold to keep Relay")
		}
	})
}
