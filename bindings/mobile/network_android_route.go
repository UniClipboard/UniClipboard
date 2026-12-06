//go:build android

package mobile

import (
	"strings"

	"tailscale.com/net/netmon"
)

// UpdateAndroidDefaultRoute forwards Android's active non-VPN default route
// interface name and IPv4 gateway into Tailscale's netmon so tailcat can
// discover local routes and rebind cleanly when a VPN (such as Clash) is active.
func UpdateAndroidDefaultRoute(ifName, gateway string) {
	netmon.UpdateLastKnownDefaultRouteInterface(strings.TrimSpace(ifName))
	if gw := strings.TrimSpace(gateway); gw != "" {
		netmon.UpdateLastKnownDefaultGateway(gw)
	}
}
