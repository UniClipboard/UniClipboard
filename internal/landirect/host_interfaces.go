package landirect

import "sync/atomic"

// AndroidLANInterface supplies addresses for Wi-Fi and Ethernet links reported
// by Android's ConnectivityManager. Apps cannot inspect link hardware via netlink.
type AndroidLANInterface struct {
	Name      string
	Index     int
	Addresses []string
}

var androidInterfaceGetter atomic.Pointer[func() []AndroidLANInterface]

// RegisterAndroidLANInterfaces installs the native Android LAN link query.
func RegisterAndroidLANInterfaces(get func() []AndroidLANInterface) {
	if get == nil {
		androidInterfaceGetter.Store(nil)
		return
	}
	androidInterfaceGetter.Store(&get)
}

func androidLANAddresses(interfaces []AndroidLANInterface) []lanAddress {
	var candidates []lanAddress
	for _, iface := range interfaces {
		if !isLANInterfaceName(iface.Name) {
			continue
		}
		for _, address := range iface.Addresses {
			if candidate, ok := parseLANAddress(iface.Name, address); ok {
				candidate.index = iface.Index
				candidates = append(candidates, candidate)
			}
		}
	}
	return candidates
}
