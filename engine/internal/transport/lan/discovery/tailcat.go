package discovery

import (
	"context"
	"net/netip"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/internal/wire"
)

// Tailcat consumes announcements already admitted on one negotiated session.
// Its owner cancels on disable or binding removal. An ordinary WAN loss can
// leave existing observations until their capped expiry.
type Tailcat struct {
	Peer   string
	Frames <-chan wire.LANEndpoint
}

func (s Tailcat) Run(ctx context.Context, publish func(Event)) error {
	if s.Peer == "" || s.Frames == nil {
		return context.Canceled
	}
	count := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case f, ok := <-s.Frames:
			if !ok {
				return nil
			}
			if !f.Valid() {
				continue
			}
			for i, addr := range f.Addrs {
				ap, err := netip.ParseAddrPort(addr)
				if err != nil {
					continue
				}
				publish(Event{Handle: strconv.Itoa(i), Address: ap, ExpectedID: s.Peer, Expires: time.UnixMilli(f.ExpiresAtMS)})
			}
			for i := len(f.Addrs); i < count; i++ {
				publish(Event{Handle: strconv.Itoa(i), Withdraw: true})
			}
			count = len(f.Addrs)
		}
	}
}
