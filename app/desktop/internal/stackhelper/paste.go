// Package stackhelper applies a Floating Stack paste in the native desktop session.
package stackhelper

import (
	"context"
	"errors"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// ClipboardApplier writes one history entry to the local system clipboard
// without triggering cross-device sync.
type ClipboardApplier interface {
	ApplyLocalOnly(ctx context.Context, client *api.Client, historyID string, plain bool) (string, error)
	Matches(marker string) bool
}

// Paster keeps native target identity and the clipboard marker inside the host.
type Paster struct {
	Client    *api.Client
	Clipboard ClipboardApplier
	Platform  quickpanel.Platform
	RunOnMain func(func())
}

// Paste applies one history item locally before sending a paste to the captured target.
func (p Paster) Paste(ctx context.Context, historyID string, direct bool) error {
	clipboard, platform := p.Clipboard, p.Platform
	if clipboard == nil {
		return errors.New("floating stack: clipboard unavailable")
	}
	if platform == nil {
		return errors.New("floating stack: platform unavailable")
	}

	target, err := p.captureTarget(ctx)
	if err != nil {
		return err
	}
	if err := platform.Check(target); err != nil {
		return err
	}
	if preparer, ok := platform.(quickpanel.PastePreparer); ok {
		if err := preparer.PreparePaste(ctx); err != nil {
			return err
		}
	}

	applyCtx, cancelApply := context.WithTimeout(ctx, 5*time.Second)
	marker, err := clipboard.ApplyLocalOnly(applyCtx, p.Client, historyID, false)
	cancelApply()
	if err != nil {
		return err
	}

	paste := platform.Paste
	if dp, ok := platform.(quickpanel.DirectPaster); direct && ok {
		paste = dp.PasteDirect
	} else if err := waitReady(ctx, platform, target); err != nil {
		return err
	}
	if !clipboard.Matches(marker) {
		return quickpanel.ErrClipboard
	}
	ch := make(chan error, 1)
	p.RunOnMain(func() { ch <- paste(target) })
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p Paster) captureTarget(ctx context.Context) (quickpanel.Target, error) {
	type res struct {
		target quickpanel.Target
		err    error
	}
	ch := make(chan res, 1)
	p.RunOnMain(func() {
		t, err := p.Platform.Capture()
		ch <- res{target: t, err: err}
	})
	select {
	case r := <-ch:
		return r.target, r.err
	case <-ctx.Done():
		return quickpanel.Target{}, ctx.Err()
	}
}

func waitReady(ctx context.Context, platform quickpanel.Platform, target quickpanel.Target) error {
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		ready, err := platform.Ready(target)
		if err != nil {
			return err
		}
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return quickpanel.ErrFocus
		case <-ticker.C:
		}
	}
}
