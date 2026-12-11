package desktopprocess

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestCallBoundsBlockedDial(t *testing.T) {
	tests := []struct {
		name       string
		timeout    time.Duration
		deadline   time.Duration
		wantWithin time.Duration
	}{
		{name: "default call timeout", timeout: 25 * time.Millisecond, wantWithin: 500 * time.Millisecond},
		{name: "shorter caller deadline", timeout: time.Hour, deadline: 25 * time.Millisecond, wantWithin: 500 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			previousTimeout, previousDial := roleCallTimeout, dialRole
			roleCallTimeout = tt.timeout
			dialRole = func(ctx context.Context, _ string, _ Role) (net.Conn, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			defer func() {
				roleCallTimeout = previousTimeout
				dialRole = previousDial
			}()

			ctx := context.Background()
			if tt.deadline > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tt.deadline)
				defer cancel()
			}
			started := time.Now()
			err := Call(ctx, t.TempDir(), GUI, "status", nil, nil)
			elapsed := time.Since(started)
			if !errors.Is(err, ErrUnavailable) {
				t.Fatalf("Call error = %v, want ErrUnavailable", err)
			}
			if elapsed > tt.wantWithin {
				t.Fatalf("Call took %v while dial was blocked, want <= %v", elapsed, tt.wantWithin)
			}
		})
	}
}
