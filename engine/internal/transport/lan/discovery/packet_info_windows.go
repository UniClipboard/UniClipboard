package discovery

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"unsafe"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/windows"
)

// Socket errors use Winsock codes on Windows and errno values elsewhere.
const (
	socketDenied            = windows.WSAEACCES
	socketInUse             = windows.WSAEADDRINUSE
	socketUnavailable       = windows.WSAEADDRNOTAVAIL
	socketOptionUnsupported = windows.WSAENOPROTOOPT
	socketFamilyUnsupported = windows.WSAEAFNOSUPPORT
	socketOpUnsupported     = windows.WSAEOPNOTSUPP
	socketTimeout           = windows.WSAETIMEDOUT
)

// x/net does not implement SetControlMessage on Windows. Ask Winsock for
// the receiving interface, independently of the outgoing multicast route.
func (pc *multicastSocket) ipv4PacketInfo(_ *ipv4.PacketConn) error {
	return pc.windowsPacketInfo(windows.IPPROTO_IP, windows.IP_PKTINFO, unsafe.Offsetof(windows.IN_PKTINFO{}.Ifindex))
}

func (pc *multicastSocket) ipv6PacketInfo(_ *ipv6.PacketConn) error {
	return pc.windowsPacketInfo(windows.IPPROTO_IPV6, windows.IPV6_PKTINFO, unsafe.Offsetof(windows.IN6_PKTINFO{}.Ifindex))
}

func (pc *multicastSocket) windowsPacketInfo(level, option int, indexOffset uintptr) error {
	raw, err := pc.SyscallConn()
	if err != nil {
		return err
	}
	var setup error
	if err := raw.Control(func(fd uintptr) {
		setup = windows.SetsockoptInt(windows.Handle(fd), level, option, 1)
	}); err != nil {
		return err
	}
	if setup != nil {
		return setup
	}

	// This socket requests one control message. Keep the native header
	// alignment and reuse the buffer for the lifetime of its single reader.
	var msg struct {
		header windows.WSACMSGHDR
		data   [unsafe.Sizeof(windows.IN6_PKTINFO{})]byte
	}
	control := unsafe.Slice((*byte)(unsafe.Pointer(&msg)), unsafe.Sizeof(msg))
	size := unsafe.Sizeof(msg.header) + indexOffset + unsafe.Sizeof(uint32(0))
	pc.read = func(b []byte) (int, int, netip.AddrPort, error) {
		n, oobn, flags, src, err := pc.ReadMsgUDPAddrPort(b, control)
		if err != nil && !errors.Is(err, windows.WSAEMSGSIZE) {
			return 0, 0, netip.AddrPort{}, err
		}
		if err != nil || flags&(windows.MSG_TRUNC|windows.MSG_CTRUNC) != 0 ||
			uintptr(oobn) < size || msg.header.Len != size ||
			int(msg.header.Level) != level || int(msg.header.Type) != option {
			return 0, 0, netip.AddrPort{}, nil
		}
		return n, int(binary.NativeEndian.Uint32(msg.data[indexOffset:])), src, nil
	}
	return nil
}
