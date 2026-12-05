package tcnet

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"

	"tailscale.com/tailcfg"
)

// A node key has only one active connection to a DERP server. A candidate
// must not displace the active listener, including through a second DNS name.
func separateDERPEndpoints(ctx context.Context, active, candidate *tailcfg.DERPRegion, allowRetiredName bool) error {
	if active == nil || len(candidate.Nodes) != 1 {
		return ErrEndpointUnavailable
	}
	next := candidate.Nodes[0]
	for _, old := range active.Nodes {
		if old.STUNOnly || derpPort(old) != derpPort(next) {
			continue
		}
		if strings.EqualFold(strings.TrimSuffix(old.HostName, "."), strings.TrimSuffix(next.HostName, ".")) {
			return ErrEndpointOverlap
		}
		if err := compareDERPAddresses(ctx, old, next, allowRetiredName); err != nil {
			return err
		}
	}
	return nil
}

func derpPort(node *tailcfg.DERPNode) int {
	if node.DERPPort == 0 {
		return 443
	}
	return node.DERPPort
}

func compareDERPAddresses(ctx context.Context, old, next *tailcfg.DERPNode, allowRetiredName bool) error {
	oldIPs, err := resolveDERPAddresses(ctx, old, allowRetiredName)
	if err != nil {
		return err
	}
	nextIPs, err := resolveDERPAddresses(ctx, next, false)
	if err != nil {
		return err
	}
	for ip := range nextIPs {
		if _, exists := oldIPs[ip]; exists {
			return ErrEndpointOverlap
		}
	}
	return nil
}

func resolveDERPAddresses(ctx context.Context, node *tailcfg.DERPNode, allowRetiredName bool) (map[netip.Addr]struct{}, error) {
	addresses := make(map[netip.Addr]struct{})
	for _, override := range []string{node.IPv4, node.IPv6} {
		if ip, err := netip.ParseAddr(override); err == nil {
			addresses[ip.Unmap()] = struct{}{}
		}
	}
	if node.IPv4 == "" || node.IPv6 == "" {
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", node.HostName)
		if err != nil {
			// A retired old name contributes no DNS addresses. Its explicit IPs
			// still count for isolation. A resolver outage cannot establish that.
			if dnsErr, ok := errors.AsType[*net.DNSError](err); allowRetiredName && ok && dnsErr.IsNotFound {
				return addresses, nil
			}
			return nil, ErrEndpointUnavailable
		}
		for _, ip := range ips {
			ip = ip.Unmap()
			if ip.Is4() && node.IPv4 == "" || ip.Is6() && node.IPv6 == "" {
				addresses[ip] = struct{}{}
			}
		}
	}
	if len(addresses) == 0 {
		return nil, ErrEndpointUnavailable
	}
	return addresses, nil
}
