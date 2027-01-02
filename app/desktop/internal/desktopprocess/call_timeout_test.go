package desktopprocess

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"sync/atomic"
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
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Call error = %v, want context.DeadlineExceeded", err)
			}
			if elapsed > tt.wantWithin {
				t.Fatalf("Call took %v while dial was blocked, want <= %v", elapsed, tt.wantWithin)
			}
		})
	}
}

func TestProbeReturnsCallDeadlineWhenStalledPeerCloses(t *testing.T) {
	previousTimeout := roleCallTimeout
	roleCallTimeout = 100 * time.Millisecond
	defer func() { roleCallTimeout = previousTimeout }()

	dir := t.TempDir()
	info, err := identity(dir, GUI)
	if err != nil {
		t.Fatalf("identity: %v", err)
	}
	root, err := runtimeDir(info.Profile)
	if err != nil {
		t.Fatalf("runtimeDir: %v", err)
	}
	held, err := lock(filepath.Join(root, string(GUI)+".lock"))
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	defer held.release()
	ln, err := listen(root, GUI, held)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	release := make(chan struct{})
	defer close(release)
	var accepts atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepts.Add(1)
			go func() {
				defer conn.Close()
				<-release
			}()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	started := time.Now()
	_, err = Probe(ctx, dir, GUI)
	elapsed := time.Since(started)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Probe error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > time.Second {
		t.Fatalf("Probe took %v, want one bounded attempt", elapsed)
	}
	if got := accepts.Load(); got != 1 {
		t.Fatalf("Probe made %d connection attempts, want 1", got)
	}
}
