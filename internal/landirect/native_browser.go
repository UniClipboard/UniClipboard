package landirect

import (
	"context"
	"net/netip"
	"sync/atomic"
	"time"
)

// NativeService contains no identity. The interface and generation are
// captured by the browse operation, never accepted from a late callback.
type NativeService struct {
	Instance string
	Address  netip.AddrPort
	Pairing  bool
	Lost     bool
	Lifetime time.Duration
}

// NativeBrowser runs only on explicit request for a permitted interface.
type NativeBrowser func(context.Context, string, func(NativeService)) error

var browser atomic.Pointer[NativeBrowser]

func RegisterNativeBrowser(browse NativeBrowser) {
	if browse == nil {
		browser.Store(nil)
		return
	}
	browser.Store(&browse)
}

func BrowseNative(ctx context.Context, iface string, emit func(NativeService)) error {
	b := browser.Load()
	if b == nil || iface == "" || ctx.Err() != nil {
		return ErrEndpointUnavailable
	}
	return (*b)(ctx, iface, emit)
}
