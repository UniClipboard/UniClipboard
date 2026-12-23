// Package refresh routes Desktop service changes to the readers that own them.
package refresh

import (
	"context"
	"sync/atomic"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

type Set uint32

const (
	History Set = 1 << iota
	Config
	Plugins
	Devices
	Candidates
	Tags
	Operations
	Audit
	Recovery

	metadata = Config | Plugins | Devices | Candidates | Tags
)

// A service config event also covers plugin start, stop and backend settings.
// A local color edit needs only the saved config. Neither implies a new page.
func event(kind string) Set {
	switch kind {
	case "history", "sent":
		return History | Operations
	case "received":
		return History
	case "operations":
		return Operations
	case "audit":
		return Audit
	case "config":
		return Config | Plugins | Devices
	case "peer-up", "peer-down", "pending", "code", "channel":
		return Devices
	case "peers":
		return Devices | Candidates
	case "candidates":
		return Candidates
	default:
		return 0
	}
}

// Inbox coalesces notifications without retaining event identifiers or
// losing a second owner's change while the first wake is outstanding.
type Inbox struct{ pending atomic.Uint32 }

func (i *Inbox) Notify(fields Set) bool {
	return fields != 0 && i.pending.Or(uint32(fields)) == 0
}

func (i *Inbox) Take() Set { return Set(i.pending.Swap(0)) }

func (i *Inbox) Follow(ctx context.Context, client *api.Client, wake func()) {
	for ctx.Err() == nil {
		_ = client.Events(ctx, func(e api.Event) {
			if i.Notify(event(e.Kind)) {
				wake()
			}
		})
		if i.Notify(Recovery) {
			wake()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
