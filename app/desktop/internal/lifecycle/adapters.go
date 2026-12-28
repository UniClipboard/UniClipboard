package lifecycle

import (
	"context"
	"errors"
	"net/http"
	"sync"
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
		err := a.awaitClipboard(startup, a.enableClipboard(client, host.ClipboardUnsupported))
		endClipboard(err)
		if ClipboardRefused(err) || err != nil && startup.Err() != nil {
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

// enableClipboard asks unicd for clipboard access until it has a final answer,
// and returns the first one. unicd is healthy while it waits for the clipboard,
// so a slow or failed answer never ends this generation.
func (a *Adapters) enableClipboard(client *api.Client, unsupported func()) <-chan error {
	first := make(chan error, 1)
	a.tasks.Go(func() {
		for delay := supervisePollInterval; ; delay = min(delay*2, superviseRetryMax) {
			err := client.EnableDesktopClipboard(a.Context)
			noSupport := api.ReasonOf(err) == api.ReasonClipboardUnsupported
			if noSupport && unsupported != nil {
				unsupported()
			}
			select {
			case first <- err:
			default:
			}
			if err == nil || noSupport || ClipboardRefused(err) {
				return
			}
			select {
			case <-a.Context.Done():
				return
			case <-time.After(delay):
			}
		}
	})
	return first
}

func (a *Adapters) awaitClipboard(startup context.Context, first <-chan error) error {
	ctx, cancel := context.WithTimeout(startup, clipboardGrace)
	defer cancel()
	select {
	case err := <-first:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ClipboardRefused reports a service generation that never accepts Desktop,
// because it is retiring or belongs to a CLI command.
func ClipboardRefused(err error) bool {
	failure, ok := errors.AsType[*api.Error](err)
	return ok && failure.Status == http.StatusConflict
}

func (a *Adapters) Stop() {
	a.cancel()
	a.tasks.Wait()
}
