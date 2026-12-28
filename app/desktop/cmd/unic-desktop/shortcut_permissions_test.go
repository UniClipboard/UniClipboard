package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/permissionflow"

	"github.com/uniclipboard/unic/app/desktop/internal/setuphost"
)

func TestBindDesktopShortcutPermissionsOpensGuideWhenDenied(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		status        atomic.Int32
		settingsOpens atomic.Int32
		guideOpens    atomic.Int32
		guideCloses   atomic.Int32
		refreshCalls  atomic.Int32
		focusCalls    atomic.Int32
		lastCfg       setuphost.AccessibilityGuideConfig
		closedCh      = make(chan struct{}, 4)
	)
	status.Store(int32(permissionflow.Denied))

	deps := shortcutPermissionDeps{
		goos: "darwin",
		check: func() (permissionflow.Status, error) {
			return permissionflow.Status(status.Load()), nil
		},
		openSettings: func() error {
			settingsOpens.Add(1)
			return nil
		},
		openGuide: func(cfg setuphost.AccessibilityGuideConfig) (func(), error) {
			guideOpens.Add(1)
			lastCfg = cfg
			return func() {
				guideCloses.Add(1)
				select {
				case closedCh <- struct{}{}:
				default:
				}
			}, nil
		},
		language:  func() string { return "zh-CN" },
		refresh:   func() { refreshCalls.Add(1) },
		focusHost: func() { focusCalls.Add(1) },
	}
	openAction := newDarwinShortcutPermissionOpener(ctx, deps)

	// Denied -> opens floating guide, not direct System Settings.
	if err := openAction(ctx); err != nil {
		t.Fatalf("openAction (denied): %v", err)
	}
	if guideOpens.Load() != 1 || settingsOpens.Load() != 0 {
		t.Fatalf("guideOpens=%d settingsOpens=%d, want 1 and 0", guideOpens.Load(), settingsOpens.Load())
	}
	if lastCfg.Language != "zh-CN" {
		t.Fatalf("guide language = %q, want zh-CN", lastCfg.Language)
	}

	// Opening again replaces the previous guide cleanly; stale OnClosed is ignored.
	firstCfg := lastCfg
	if err := openAction(ctx); err != nil {
		t.Fatalf("openAction (retry): %v", err)
	}
	if guideOpens.Load() != 2 || guideCloses.Load() != 1 {
		t.Fatalf("guideOpens=%d guideCloses=%d, want 2 and 1", guideOpens.Load(), guideCloses.Load())
	}
	<-closedCh
	firstCfg.OnClosed()
	if refreshCalls.Load() != 0 || focusCalls.Load() != 0 {
		t.Fatalf("stale OnClosed refresh=%d focus=%d, want 0 and 0", refreshCalls.Load(), focusCalls.Load())
	}

	// Active guide OnGranted refreshes status and focuses host.
	lastCfg.OnGranted()
	if refreshCalls.Load() != 1 || focusCalls.Load() != 1 {
		t.Fatalf("after OnGranted refresh=%d focus=%d, want 1 and 1", refreshCalls.Load(), focusCalls.Load())
	}

	// Active guide OnClosed refreshes status and focuses host.
	lastCfg.OnClosed()
	if refreshCalls.Load() != 2 || focusCalls.Load() != 2 {
		t.Fatalf("after OnClosed refresh=%d focus=%d, want 2 and 2", refreshCalls.Load(), focusCalls.Load())
	}

	// Already granted -> opens System Settings directly without floating guide.
	status.Store(int32(permissionflow.Granted))
	if err := openAction(ctx); err != nil {
		t.Fatalf("openAction (granted): %v", err)
	}
	if settingsOpens.Load() != 1 || guideOpens.Load() != 2 {
		t.Fatalf("settingsOpens=%d guideOpens=%d, want 1 and 2", settingsOpens.Load(), guideOpens.Load())
	}

	// Context cancellation closes an active guide.
	status.Store(int32(permissionflow.Denied))
	if err := openAction(ctx); err != nil {
		t.Fatalf("openAction (before cancel): %v", err)
	}
	cancel()
	select {
	case <-closedCh:
	case <-time.After(time.Second):
		t.Fatalf("guideCloses = %d after ctx cancel, want >= 2", guideCloses.Load())
	}
}
