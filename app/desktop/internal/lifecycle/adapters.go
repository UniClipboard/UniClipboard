package lifecycle

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/observability"
)

// Integrations describes which parts of the desktop session the host supplies.
type Integrations struct {
	DaemonClipboard, DaemonNotifications bool
	WatchEvents                          func(context.Context)
	RunClipboard                         func(context.Context, *api.Client)
	// ClipboardUnsupported reports a session without background clipboard access.
	ClipboardUnsupported func()
}

// Desktop opens without the clipboard after clipboardGrace. The first answer
// normally takes a fraction of a second.
const clipboardGrace = 2 * time.Second

// Adapters last for one acquired generation, including a borrowed service.
type Adapters struct {
	Context context.Context
	cancel  context.CancelFunc
	tasks   sync.WaitGroup
	failed  atomic.Bool
}

// Attach runs after acquisition. Waiting until now to open the event stream
// keeps the first clipboard event out of the stream's reconnect delay.
func Attach(startup, lifetime context.Context, client *api.Client, host Integrations) (*Adapters, error) {
	ctx, cancel := context.WithCancel(lifetime)
	a := &Adapters{Context: ctx, cancel: cancel}
	if host.WatchEvents != nil {
		go host.WatchEvents(ctx)
	}
	if host.DaemonClipboard {
		endClipboard := observability.StartupPhase(startup, "clipboard_enable")
		err := a.enableClipboard(startup, client, host.ClipboardUnsupported)
		endClipboard(err)
		if err != nil && !CanStartWithoutClipboard(err) {
			a.Stop()
			return nil, err
		}
	}
	if host.DaemonNotifications {
		// The running tray owns macOS notifications and click-to-navigate.
		_ = client.DisableDesktopNotifications(startup)
	}
	if host.RunClipboard != nil {
		a.tasks.Go(func() { host.RunClipboard(ctx, client) })
	}
	return a, nil
}

// enableClipboard asks unicd for clipboard access and waits at most
// clipboardGrace for the answer. It never asks again. unicd keeps the request
// and retries on its own, and another generation needs a new Attach. A later
// answer counts too, see Failed.
func (a *Adapters) enableClipboard(startup context.Context, client *api.Client, unsupported func()) error {
	answer := make(chan error, 1)
	a.tasks.Go(func() {
		err := client.EnableDesktopClipboard(a.Context)
		if unsupported != nil && api.ReasonOf(err) == api.ReasonClipboardUnsupported {
			unsupported()
		}
		if err != nil && !CanStartWithoutClipboard(err) && a.Context.Err() == nil {
			a.failed.Store(true)
		}
		answer <- err
	})
	select {
	case err := <-answer:
		return err
	case <-time.After(clipboardGrace):
		return errClipboardSlow
	case <-startup.Done():
		return startup.Err()
	}
}

var errClipboardSlow = errors.New("the clipboard is not ready yet")

// CanStartWithoutClipboard reports that a failed clipboard request leaves a
// healthy service. Its clipboard is not ready yet, or this session has none.
func CanStartWithoutClipboard(err error) bool {
	failure, ok := errors.AsType[*api.Error](err)
	return errors.Is(err, errClipboardSlow) ||
		ok && (failure.Status == http.StatusServiceUnavailable || failure.Reason == api.ReasonClipboardUnsupported)
}

// Failed reports that the clipboard request ended with an error that ends a
// start, although Desktop had already opened without waiting for it.
func (a *Adapters) Failed() bool { return a.failed.Load() }

func (a *Adapters) Stop() {
	a.cancel()
	a.tasks.Wait()
}
