package landirect

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"io"
	"maps"
	"net"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/wire"
)

const (
	controlConfirmation = "UNICLANCTL1"
	controlAcceptLimit  = 32
	controlDialLimit    = 16
)

// ControlEndpoint owns one runtime credential and the associated LAN sockets.
// Closing it interrupts both incoming and outgoing connections.
type ControlEndpoint struct {
	protocol wire.LANProtocol
	socket   *Endpoint
	addrs    map[lanAddress]struct{}
	expires  time.Time
	serving  sync.Once
	incoming chan struct{}
	outgoing chan struct{}
	mu       sync.Mutex
	conns    map[*controlConn]struct{}
}

// NewControlEndpoint binds eligible private addresses for local control.
func NewControlEndpoint() (*ControlEndpoint, error) {
	return newControlEndpoint(wire.LANControlProtocol)
}

// NewClipEndpoint isolates experimental bidirectional sessions from released
// control peers. Certificate verification requires an exact ALPN match.
func NewClipEndpoint() (*ControlEndpoint, error) {
	return newControlEndpoint(wire.LANClipProtocol)
}

func newControlEndpoint(protocol wire.LANProtocol) (*ControlEndpoint, error) {
	return controlOn(protocol, localLANAddresses())
}

func controlOn(protocol wire.LANProtocol, addrs []lanAddress) (*ControlEndpoint, error) {
	now := time.Now().Truncate(time.Second)
	socket, err := newEndpoint(addrs, now)
	if err != nil {
		return nil, err
	}
	e := &ControlEndpoint{
		protocol: protocol, socket: socket,
		addrs:    lanAddressSet(addrs),
		expires:  now.Add(lanCertLifetime),
		incoming: make(chan struct{}, controlAcceptLimit),
		outgoing: make(chan struct{}, controlDialLimit),
		conns:    make(map[*controlConn]struct{}),
	}
	go e.expire()
	return e, nil
}

func (e *ControlEndpoint) expire() {
	timer := time.NewTimer(time.Until(e.expires))
	defer timer.Stop()
	select {
	case <-timer.C:
		_ = e.Close()
	case <-e.socket.ctx.Done():
	}
}

// Protocol returns the ALPN required on every socket of this endpoint.
func (e *ControlEndpoint) Protocol() wire.LANProtocol { return e.protocol }

// Addrs returns the literal control listener addresses for the authorized exchange.
func (e *ControlEndpoint) Addrs() []string { return e.socket.Addrs() }

// Fingerprint returns the SHA-256 control certificate pin.
func (e *ControlEndpoint) Fingerprint() string { return e.socket.Fingerprint() }

// Expires returns the control certificate's expiration time.
func (e *ControlEndpoint) Expires() time.Time { return e.expires }

// InterfacesChanged reports changes to the eligible LAN interfaces and addresses.
func (e *ControlEndpoint) InterfacesChanged() bool {
	return !maps.Equal(e.addrs, lanAddressSet(localLANAddresses()))
}

func lanAddressSet(addrs []lanAddress) map[lanAddress]struct{} {
	set := make(map[lanAddress]struct{}, len(addrs))
	for _, addr := range addrs {
		set[addr] = struct{}{}
	}
	return set
}

// Serve starts accepting control connections. The callback owns work on the
// socket until it returns. The endpoint closes the socket on return.
func (e *ControlEndpoint) Serve(authorized func(pin string) bool, accept func(conn net.Conn, pin string)) {
	e.serving.Do(func() {
		config := e.socket.tlsConfig(string(e.protocol), true, func(sum [sha256.Size]byte) bool {
			return authorized(base64.RawURLEncoding.EncodeToString(sum[:]))
		})
		for _, listener := range e.socket.listeners {
			go acceptLANLoop(e.socket.ctx, listener, func(raw *net.TCPConn) {
				select {
				case e.incoming <- struct{}{}:
					if conn := e.track(tls.Server(raw, config), e.incoming); conn != nil {
						go e.accept(conn, authorized, accept)
					}
				default:
					_ = raw.Close()
				}
			})
		}
	})
}

func (e *ControlEndpoint) accept(conn *controlConn, authorized func(string) bool, receive func(net.Conn, string)) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(DialTimeout))
	if err := conn.HandshakeContext(e.socket.ctx); err != nil {
		return
	}
	sum := sha256.Sum256(conn.ConnectionState().PeerCertificates[0].Raw)
	pin := base64.RawURLEncoding.EncodeToString(sum[:])
	if !time.Now().Before(e.expires) || !authorized(pin) {
		return
	}
	if _, err := io.WriteString(conn, controlConfirmation); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	receive(conn, pin)
}

// Dial returns a control connection after the expected peer certifies its key
// and accepts the local certificate. The caller closes the connection.
func (e *ControlEndpoint) Dial(ctx context.Context, addrs []string, pin string) (net.Conn, string) {
	return e.dial(ctx, addrs, e.socket.pinnedTLSConfig(pin, string(e.protocol), false))
}

func (e *ControlEndpoint) dial(ctx context.Context, addrs []string, config *tls.Config) (net.Conn, string) {
	return e.dialRoutes(ctx, e.socket.routes(addrs), config)
}

func (e *ControlEndpoint) dialRoutes(ctx context.Context, routes []lanRoute, config *tls.Config) (net.Conn, string) {
	if config == nil || e.socket.ctx.Err() != nil || !time.Now().Before(e.expires) {
		return nil, "endpoint_invalid"
	}
	select {
	case e.outgoing <- struct{}{}:
	default:
		return nil, "dial_busy"
	}
	ctx, cancel := e.socket.transferContext(ctx)
	defer cancel()
	setup, stop := context.WithTimeout(ctx, DialTimeout)
	defer stop()
	_, raw, reason := firstLANDial(setup, routes, config, controlConfirmation)
	if raw == nil {
		<-e.outgoing
		return nil, reason
	}
	conn := e.track(raw, e.outgoing)
	if conn == nil {
		return nil, "endpoint_closed"
	}
	return conn, reason
}

// TLS 1.3 clients can return from the handshake before the server verifies
// their certificate. The application confirmation makes refusal observable
// before a transfer offer can be written.
func readLANDialConfirmation(ctx context.Context, conn *tls.Conn, confirmation string) bool {
	stop := context.AfterFunc(ctx, func() { _ = conn.NetConn().Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	_ = conn.SetReadDeadline(deadline)
	got := make([]byte, len(confirmation))
	_, err := io.ReadFull(conn, got)
	_ = conn.SetReadDeadline(time.Time{})
	return err == nil && string(got) == confirmation && ctx.Err() == nil
}

// Close invalidates the endpoint and interrupts all sockets it owns.
func (e *ControlEndpoint) Close() error {
	_ = e.socket.Close()
	e.mu.Lock()
	defer e.mu.Unlock()
	for conn := range e.conns {
		_ = conn.NetConn().Close()
	}
	return nil
}

type controlConn struct {
	*tls.Conn
	endpoint  *ControlEndpoint
	slots     chan struct{}
	closeOnce sync.Once
}

func (e *ControlEndpoint) track(raw *tls.Conn, slots chan struct{}) *controlConn {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.socket.ctx.Err() != nil {
		_ = raw.NetConn().Close()
		<-slots
		return nil
	}
	conn := &controlConn{Conn: raw, endpoint: e, slots: slots}
	e.conns[conn] = struct{}{}
	return conn
}

func (c *controlConn) Close() error {
	c.closeOnce.Do(func() {
		_ = c.NetConn().Close()
		c.endpoint.mu.Lock()
		delete(c.endpoint.conns, c)
		c.endpoint.mu.Unlock()
		<-c.slots
	})
	return nil
}
