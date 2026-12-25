package discovery

import (
	"context"
	"log/slog"
	"net/netip"
	"time"

	"github.com/uniclipboard/unic/internal/landirect"
)

// Native consumes the host browser on an already permitted interface. A lost
// service retracts its own handle only. A fresh run gets a new sink generation.
type Native struct {
	Interface string
	logger    *slog.Logger
	address   netip.Addr
}

func (n Native) Run(ctx context.Context, publish func(Event)) error {
	err := landirect.BrowseNative(ctx, n.Interface, func(s landirect.NativeService) {
		if !s.Lost && n.address.IsValid() && s.Address.Addr().Is4() != n.address.Is4() {
			return
		}
		e := Event{Handle: s.Instance, Address: s.Address, Expires: time.Now().Add(min(s.Lifetime, maxLifetime)), Withdraw: s.Lost}
		if s.Pairing {
			e.Instance = s.Instance
		}
		publish(e)
	})
	logFailure(ctx, n.logger, "native_browse", n.address, err)
	return err
}
