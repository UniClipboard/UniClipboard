//go:build !windows

package discovery

import (
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// Socket errors use Winsock codes on Windows and errno values elsewhere.
const (
	socketDenied            = syscall.EACCES
	socketInUse             = syscall.EADDRINUSE
	socketUnavailable       = syscall.EADDRNOTAVAIL
	socketOptionUnsupported = syscall.ENOPROTOOPT
	socketFamilyUnsupported = syscall.EAFNOSUPPORT
	socketOpUnsupported     = syscall.EOPNOTSUPP
	socketTimeout           = syscall.ETIMEDOUT
)

func (pc *multicastSocket) ipv6PacketInfo(conn *ipv6.PacketConn) error {
	if err := conn.SetControlMessage(ipv6.FlagInterface, true); err != nil {
		return err
	}
	pc.read = func(b []byte) (int, int, netip.AddrPort, error) {
		n, cm, src, err := conn.ReadFrom(b)
		if err != nil || cm == nil {
			return 0, 0, netip.AddrPort{}, err
		}
		return n, cm.IfIndex, src.(*net.UDPAddr).AddrPort(), nil
	}
	return nil
}

func (pc *multicastSocket) ipv4PacketInfo(conn *ipv4.PacketConn) error {
	if err := conn.SetControlMessage(ipv4.FlagInterface, true); err != nil {
		return err
	}
	pc.read = func(b []byte) (int, int, netip.AddrPort, error) {
		n, cm, src, err := conn.ReadFrom(b)
		if err != nil || cm == nil {
			return 0, 0, netip.AddrPort{}, err
		}
		return n, cm.IfIndex, src.(*net.UDPAddr).AddrPort(), nil
	}
	return nil
}
