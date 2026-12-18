package discovery

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/internal/landirect"
)

// Native consumes the host browser on an already permitted interface. A lost
// service retracts its own handle only. A fresh run gets a new sink generation.
type Native struct{ Interface string }

func (n Native) Run(ctx context.Context, publish func(Event)) error {
	return landirect.BrowseNative(ctx, n.Interface, func(s landirect.NativeService) {
		e := Event{Handle: s.Instance, Address: s.Address, Expires: time.Now().Add(min(s.Lifetime, maxLifetime)), Withdraw: s.Lost}
		if s.Pairing {
			e.Instance = s.Instance
		}
		publish(e)
	})
}
