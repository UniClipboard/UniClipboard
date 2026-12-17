package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

// MDNS is the isolated desktop IPv4 multicast adapter. The host chooses the
// permitted interface and cancels the source on loss of permission.
type MDNS struct {
	Interface  *net.Interface
	Endpoint   netip.AddrPort
	PairUntil  time.Time
	Authorized bool
	mu         sync.Mutex
	current    announcement
}

func (m *MDNS) Instance() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current.instance
}

func (m *MDNS) rotate(pair bool) announcement {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.current = announcement{randomName(), randomName(), m.Endpoint, pair}
	return m.current
}

func (m *MDNS) Run(ctx context.Context, publish func(Event)) error {
	if m.Interface == nil || !m.Endpoint.Addr().Is4() || m.Endpoint.Port() == 0 {
		return net.ErrClosed
	}
	if !m.Authorized && !time.Now().Before(m.PairUntil) {
		return nil
	}
	group := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	socket, err := net.ListenMulticastUDP("udp4", m.Interface, group)
	if err != nil {
		return err
	}
	defer func() { _ = socket.Close() }()
	pc := ipv4.NewPacketConn(socket)
	if err := pc.SetMulticastInterface(m.Interface); err != nil {
		return err
	}
	if err := pc.SetMulticastLoopback(true); err != nil {
		return err
	}
	if err := pc.SetControlMessage(ipv4.FlagInterface, true); err != nil {
		return err
	}
	ttl := 255
	if m.Interface.Flags&net.FlagLoopback != 0 {
		ttl = 0
	}
	if err := pc.SetMulticastTTL(ttl); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = socket.SetReadDeadline(time.Now()) })
	defer stop()
	send := func(buf []byte) error {
		_ = socket.SetWriteDeadline(time.Now().Add(time.Second))
		_, err := socket.WriteToUDP(buf, group)
		return err
	}
	query := dnsmessage.Message{Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(service), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET}}}
	buf, err := query.Pack()
	if err != nil {
		return err
	}
	if err := send(buf); err != nil {
		return err
	}
	return m.browse(ctx, pc, send, publish)
}

func (m *MDNS) browse(ctx context.Context, pc *ipv4.PacketConn, send func([]byte) error, publish func(Event)) error {
	a := m.rotate(time.Now().Before(m.PairUntil))
	announce := func(ttl uint32) error {
		buf, err := a.packet(ttl)
		if err != nil {
			return err
		}
		return send(buf)
	}
	defer func() {
		_ = announce(0)
		m.mu.Lock()
		m.current = announcement{}
		m.mu.Unlock()
	}()
	var next, last time.Time
	rotate := time.Now().Add(15 * time.Minute)
	var packet [1500]byte
	for ctx.Err() == nil {
		now := time.Now()
		if !now.Before(rotate) || a.pairing && !now.Before(m.PairUntil) {
			if !m.Authorized {
				return nil
			}
			_ = announce(0)
			a = m.rotate(now.Before(m.PairUntil))
			rotate = now.Add(15 * time.Minute)
			next = now
		}
		if !now.Before(next) {
			if err := announce(120); err != nil {
				return err
			}
			last = now
			next = m.refresh(now, rotate, a.pairing)
		}
		if err := pc.SetReadDeadline(next); err != nil {
			return err
		}
		if ctx.Err() != nil {
			break
		}
		query, err := m.receive(pc, packet[:], a.instance, publish)
		if err != nil {
			return err
		}
		if query {
			respond := last.Add(time.Second)
			if respond.Before(next) {
				next = respond
			}
		}
	}
	return ctx.Err()
}

func asksForService(msg *dnsmessage.Message) bool {
	for _, q := range msg.Questions {
		if !msg.Response && q.Type == dnsmessage.TypePTR && q.Name.String() == service {
			return true
		}
	}
	return false
}

func (m *MDNS) receive(pc *ipv4.PacketConn, packet []byte, own string, publish func(Event)) (bool, error) {
	n, info, src, err := pc.ReadFrom(packet)
	if err != nil {
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			return false, nil
		}
		return false, err
	}
	if info == nil || info.IfIndex != m.Interface.Index || src.(*net.UDPAddr).Port != 5353 {
		return false, nil
	}
	var msg dnsmessage.Message
	if msg.Unpack(packet[:n]) == nil {
		if e, ok := readBundle(&msg, own); ok {
			publish(e)
		}
		return asksForService(&msg), nil
	}
	return false, nil
}

func (m *MDNS) refresh(now, rotate time.Time, pair bool) time.Time {
	next := now.Add(time.Minute)
	if pair && m.PairUntil.Before(next) {
		next = m.PairUntil
	}
	if rotate.Before(next) {
		return rotate
	}
	return next
}
