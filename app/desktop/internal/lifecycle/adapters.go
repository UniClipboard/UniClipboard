package lifecycle

import (
	"context"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/observability"
)

// Integrations describes which parts of the desktop session the host supplies.
type Integrations struct {
	DaemonClipboard, DaemonNotifications bool
	WatchEvents                          func(context.Context)
	RunClipboard                         func(context.Context, *api.Client)
}

// Adapters last for one acquired generation, including a borrowed service.
type Adapters struct {
	Context              context.Context
	ClipboardUnavailable bool
	cancel               context.CancelFunc
	done                 chan struct{}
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
		err := client.EnableDesktopClipboard(startup)
		endClipboard(err)
		a.ClipboardUnavailable = api.ReasonOf(err) == api.ReasonClipboardUnsupported
		if err != nil && !a.ClipboardUnavailable {
			cancel()
			return nil, err
		}
	}
	if host.DaemonNotifications {
		// The running tray owns macOS notifications and click-to-navigate.
		_ = client.DisableDesktopNotifications(startup)
	}
	if host.RunClipboard != nil {
		a.done = make(chan struct{})
		go func() {
			defer close(a.done)
			host.RunClipboard(ctx, client)
		}()
	}
	return a, nil
}

func (a *Adapters) Stop() {
	a.cancel()
	if a.done != nil {
		<-a.done
	}
}
