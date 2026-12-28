package landirect

import (
	"net"
	"net/netip"
)

// PairingInterface identifies one local discovery link. The interface index
// scopes multicast and the exact prefix scopes both inbound and outbound TCP.
type PairingInterface struct {
	Index  int
	Name   string
	Prefix netip.Prefix
}

// PairingLinks uses the same eligibility filter as direct transfers. Prefer
// IPv4 per adapter, without multiplying listeners for temporary addresses.
func PairingLinks() []PairingInterface {
	candidates := localLANAddresses()
	seen := make(map[int]bool)
	var links []PairingInterface
	for _, v4 := range []bool{true, false} {
		for _, a := range candidates {
			if a.index <= 0 || seen[a.index] || a.prefix.Addr().Is4() != v4 {
				continue
			}
			seen[a.index] = true
			links = append(links, PairingInterface{Index: a.index, Name: a.name, Prefix: a.prefix})
		}
	}
	return links
}

func (l PairingInterface) Interface() *net.Interface {
	return &net.Interface{Name: l.Name, Index: l.Index, Flags: net.FlagUp | net.FlagMulticast}
}

// PairingLink is used for availability checks and single-link fixtures.
func PairingLink() (*net.Interface, netip.Prefix, error) {
	if links := PairingLinks(); len(links) > 0 {
		return links[0].Interface(), links[0].Prefix, nil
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
