package discovery

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// MDNS owns one interface and the current anonymous service. The host chooses the
// permitted interface and cancels the source on loss of permission.
type MDNS struct {
	Interface       *net.Interface
	Endpoint        netip.AddrPort
	PairUntil       time.Time
	pairingInstance string
	Authorized      bool
	logger          *slog.Logger
	mu              sync.Mutex
	current         announcement
	advertising     bool
}

func (m *MDNS) Instance() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current.instance
}

func (m *MDNS) rotate(pair bool) announcement {
	m.mu.Lock()
	defer m.mu.Unlock()
	instance := m.pairingInstance
	if !pair || instance == "" {
		instance = randomName()
	}
	m.current = announcement{instance, randomName(), m.Endpoint, pair}
	return m.current
}

// Advertise owns a responder independently of the optional browser.
// Keep answering queries when the last local browse request is canceled.
func (l *Link) Advertise(parent context.Context, m *MDNS) error {
	if parent.Err() != nil {
		return parent.Err()
	}
	if m.Endpoint.Addr() != l.prefix.Addr() || !m.Endpoint.IsValid() || m.Endpoint.Port() == 0 {
		return net.ErrClosed
	}
	m.mu.Lock()
	if m.advertising {
		m.mu.Unlock()
		return net.ErrClosed
	}
	m.advertising = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); m.advertising = false; m.mu.Unlock() }()
	ctx, cancel := context.WithCancel(l.ctx)
	stop := context.AfterFunc(parent, cancel)
	defer stop()
	defer cancel()
	return m.runPlatform(ctx, nil)
}

// Run is a browse-only Source. A host requests it via Link.Run for the
// lifetime of pairing or unresolved peers. It needs no local listener.
func (m *MDNS) Run(ctx context.Context, publish func(Event)) error {
	if publish == nil {
		return net.ErrClosed
	}
	return m.runPlatform(ctx, publish)
}

// run implements the portable multicast transport.
func (m *MDNS) run(ctx context.Context, publish func(Event)) (err error) {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !m.Authorized && !time.Now().Before(m.PairUntil) {
		return nil
	}
	stage := "link"
	defer func() { logFailure(ctx, m.logger, stage, m.Endpoint.Addr(), err) }()
	if m.Interface == nil {
		return net.ErrClosed
	}
	group := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	network := "udp4"
	if m.Endpoint.Addr().Is6() {
		network = "udp6"
		group.IP = net.ParseIP("ff02::fb")
	}
	stage = "socket"
	socket, err := net.ListenMulticastUDP(network, m.Interface, group)
	if err != nil {
		return err
	}
	defer func() { _ = socket.Close() }()
	// ListenMulticastUDP binds a wildcard address before joining on the
	// selected interface. Winsock rejects a zone on that wildcard. Scope
	// only the link-local destination used for sending.
	if network == "udp6" {
		group.Zone = m.Interface.Name
	}
	stage = "configure"
	pc, err := multicast(socket, m.Interface, network == "udp6")
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = socket.SetReadDeadline(time.Now()) })
	defer stop()
	announced := false
	send := func(buf []byte) error {
		_ = socket.SetWriteDeadline(time.Now().Add(time.Second))
		_, err := socket.WriteToUDP(buf, group)
		if err == nil && !announced && ctx.Err() == nil && m.logger != nil {
			announced = true
			family := "ipv4"
			if network == "udp6" {
				family = "ipv6"
			}
			m.logger.DebugContext(ctx, "sync.lan_discovery", "stage", stage, "family", family, "reason", "write_ok")
		}
		return err
	}
	if publish == nil {
		stage = "advertise"
		return m.respond(ctx, pc, send)
	}
	stage = "browse"
	return m.browse(ctx, pc, send, publish)
}

func (m *MDNS) browse(ctx context.Context, pc *multicastSocket, send func([]byte) error, publish func(Event)) error {
	query := dnsmessage.Message{Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(service), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET}}}
	buf, err := query.Pack()
	if err != nil {
		return err
	}
	var packet [1500]byte
	var next time.Time
	delay := time.Second
	for ctx.Err() == nil {
		now := time.Now()
		if !m.Authorized && !now.Before(m.PairUntil) {
			return nil
		}
		if !now.Before(next) {
			if err := send(buf); err != nil {
				return err
			}
			next = now.Add(delay)
			delay = min(2*delay, time.Minute)
			if !m.Authorized && m.PairUntil.Before(next) {
				next = m.PairUntil
			}
		}
		if err := pc.SetReadDeadline(next); err != nil {
			return err
		}
		if ctx.Err() != nil {
			break
		}
		if _, err := m.receive(pc, packet[:], publish); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (m *MDNS) respond(ctx context.Context, pc *multicastSocket, send func([]byte) error) error {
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
		query, err := m.receive(pc, packet[:], nil)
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

func (m *MDNS) receive(pc *multicastSocket, packet []byte, publish func(Event)) (bool, error) {
	n, index, src, err := pc.read(packet)
	if err != nil {
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			return false, nil
		}
		return false, err
	}
	if index != m.Interface.Index || src.Port() != 5353 {
		return false, nil
	}
	var msg dnsmessage.Message
	if msg.Unpack(packet[:n]) == nil {
		if publish == nil {
			return asksForService(&msg), nil
		}
		pc.cache.accept(&msg, src.Addr(), m.Instance(), func(e Event) {
			if e.Withdraw || e.Address != m.Endpoint {
				publish(e)
			}
		})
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

// One socket owns its interface, family and resolver for the entire run.
type multicastSocket struct {
	*net.UDPConn
	read  func([]byte) (int, int, netip.AddrPort, error)
	cache resolver
}

func multicast(s *net.UDPConn, iface *net.Interface, v6 bool) (*multicastSocket, error) {
	ttl := 255
	if iface.Flags&net.FlagLoopback != 0 {
		ttl = 0
	}
	pc := &multicastSocket{UDPConn: s}
	if v6 {
		conn := ipv6.NewPacketConn(s)
		if err := conn.SetMulticastInterface(iface); err != nil {
			return nil, err
		}
		if err := conn.SetMulticastLoopback(true); err != nil {
			return nil, err
		}
		if err := pc.ipv6PacketInfo(conn); err != nil {
			return nil, err
		}
		if err := conn.SetMulticastHopLimit(ttl); err != nil {
			return nil, err
		}
		return pc, nil
	}
	conn := ipv4.NewPacketConn(s)
	if err := conn.SetMulticastInterface(iface); err != nil {
		return nil, err
	}
	if err := conn.SetMulticastLoopback(true); err != nil {
		return nil, err
	}
	if err := pc.ipv4PacketInfo(conn); err != nil {
		return nil, err
	}
	if err := conn.SetMulticastTTL(ttl); err != nil {
		return nil, err
	}
	return pc, nil
}
