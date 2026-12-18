package landirect

import (
	"net"
	"net/netip"
)

// PairingLink chooses one eligible link for a foreground pairing window.
// Prefer IPv4 when both address families are available.
func PairingLink() (*net.Interface, netip.Prefix, error) {
	candidates := localLANAddresses()
	for _, v4 := range []bool{true, false} {
		for _, a := range candidates {
			if a.prefix.Addr().Is4() != v4 {
				continue
			}
			// Android sandboxed processes cannot query netlink. Reuse the
			// permitted interface snapshot for both multicast and unicast.
			if a.index > 0 {
				return &net.Interface{Name: a.name, Index: a.index, Flags: net.FlagUp | net.FlagMulticast}, a.prefix, nil
			}
		}
	}
	return nil, netip.Prefix{}, ErrEndpointUnavailable
}

func HasNativeBrowser() bool { return browser.Load() != nil }

// StopAccepting retires the first-contact listener without interrupting
// the selected TLS connection. Close still owns all tracked sockets.
func (e *PeerEndpoint) StopAccepting() {
	for _, l := range e.ep.socket.listeners {
		_ = l.tcp.Close()
	}
}
