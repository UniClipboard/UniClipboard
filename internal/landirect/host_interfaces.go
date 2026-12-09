package landirect

import (
	"net/netip"
	"sync/atomic"
)

// AndroidLANInterface supplies addresses for Wi-Fi and Ethernet links reported
// by Android's ConnectivityManager. Apps cannot inspect link hardware via netlink.
type AndroidLANInterface struct {
	Name      string
	Addresses []string
}

var androidInterfaceGetter atomic.Pointer[func() []AndroidLANInterface]

// RegisterAndroidLANInterfaces installs the native Android LAN link query.
func RegisterAndroidLANInterfaces(get func() []AndroidLANInterface) {
	androidInterfaceGetter.Store(&get)
}

func androidLANPrefixes(interfaces []AndroidLANInterface) []netip.Prefix {
	var prefixes []netip.Prefix
	seen := make(map[netip.Addr]bool)
	for _, iface := range interfaces {
		if !isLANInterfaceName(iface.Name) {
			continue
		}
		for _, address := range iface.Addresses {
			prefix, err := netip.ParsePrefix(address)
			if err != nil || !directLANPeer(prefix, netip.AddrPortFrom(prefix.Addr(), 1)) || seen[prefix.Addr()] {
				continue
			}
			seen[prefix.Addr()] = true
			prefixes = append(prefixes, prefix)
		}
	}
	return prefixes
}
