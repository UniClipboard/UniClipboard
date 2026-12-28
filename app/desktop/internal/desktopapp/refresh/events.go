// Package refresh routes Desktop service changes to the readers that own them.
package refresh

import (
	"context"
	"sync/atomic"
	"time"

	change "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const metadata = change.Config | change.Plugins | change.Devices | change.Candidates | change.Tags

// A service config event also covers plugin start, stop and backend settings.
// A local color edit needs only the saved config. Neither implies a new page.
func event(kind string) change.Set {
	switch kind {
	case "history", "sent":
		return change.History | change.Operations
	case "received":
		return change.History
	case "operations":
		return change.Operations
	case "audit":
		return change.Audit
	case "config":
		return change.Config | change.Plugins | change.Devices
	case "peer-up", "peer-down", "pending", "code", "channel":
		return change.Devices
	case "peers":
		return change.Devices | change.Candidates
	case "candidates":
		return change.Candidates
	default:
		return 0
	}
}

// Inbox coalesces notifications without retaining event identifiers or
// losing a second owner's change while the first wake is outstanding.
type Inbox struct{ pending atomic.Uint32 }

func (i *Inbox) Notify(fields change.Set) bool {
	return fields != 0 && i.pending.Or(uint32(fields)) == 0
}

func (i *Inbox) Take() change.Set { return change.Set(i.pending.Swap(0)) }

func (i *Inbox) Follow(ctx context.Context, client *api.Client, wake func()) {
	for ctx.Err() == nil {
		_ = client.Events(ctx, func(e api.Event) {
			if i.Notify(event(e.Kind)) {
				wake()
			}
		})
		if i.Notify(change.Recovery) {
			wake()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
