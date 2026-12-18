package landirect

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/http2"

	"github.com/uniclipboard/unic/internal/wire"
)

const (
	// DialTimeout bounds each connection direction, including TLS setup.
	DialTimeout = 1500 * time.Millisecond

	lanConnectionCount  = 4
	lanCandidateLimit   = 6
	lanCertLifetime     = 24 * time.Hour // one transfer; renew by a new authenticated offer
	lanIdleTimeout      = 45 * time.Second
	lanPingTimeout      = 8 * time.Second
	reverseBindingMagic = "UNICLAN1"
)

var (
	// ErrUnreachable reports exhaustion of the LAN-only connection attempt.
	ErrUnreachable = errors.New("LAN direct connection unavailable")
	// ErrEndpointUnavailable reports failure to prepare a local LAN endpoint.
	ErrEndpointUnavailable = errors.New("LAN direct endpoint unavailable")
	// ErrTransport reports failure after the LAN connection was established.
	ErrTransport = errors.New("LAN direct transport interrupted")

	tailnetULA = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

type lanListener struct {
	tcp    *net.TCPListener
	prefix netip.Prefix
}

type lanAddress struct {
	index  int
	name   string
	prefix netip.Prefix
}

// Endpoint owns a transfer-scoped key and listeners on local LAN addresses.
type Endpoint struct {
	cert      tls.Certificate
	listeners []lanListener
	ctx       context.Context
	cancel    context.CancelFunc
	acceptMu  sync.Mutex
	closeOnce sync.Once
}

// NewEndpoint opens bounded LAN listeners without advertising wildcard or
// overlay addresses.
func NewEndpoint() (*Endpoint, error) {
	return newEndpoint(localLANAddresses(), time.Now())
}

func newEndpoint(addrs []lanAddress, now time.Time) (*Endpoint, error) {
	if len(addrs) == 0 {
		return nil, ErrEndpointUnavailable
	}
	cert, err := makeEphemeralCert(now)
	if err != nil {
		return nil, ErrEndpointUnavailable
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Endpoint{cert: cert, ctx: ctx, cancel: cancel}
	seen := make(map[netip.Addr]bool)
	for _, candidate := range addrs {
		addr := candidate.prefix
		if seen[addr.Addr()] {
			continue
		}
		seen[addr.Addr()] = true
		listener, err := net.ListenTCP("tcp", net.TCPAddrFromAddrPort(netip.AddrPortFrom(addr.Addr(), 0)))
		if err != nil {
			continue
		}
		e.listeners = append(e.listeners, lanListener{tcp: listener, prefix: addr})
		if len(e.listeners) == lanCandidateLimit {
			break
		}
	}
	if len(e.listeners) == 0 {
		cancel()
		return nil, ErrEndpointUnavailable
	}
	return e, nil
}

func localLANAddresses() []lanAddress {
	if get := androidInterfaceGetter.Load(); get != nil {
		return androidLANAddresses((*get)())
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var candidates []lanAddress
	for _, iface := range interfaces {
		if !isLANInterface(iface) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			if candidate, ok := parseLANAddress(iface.Name, addr.String()); ok {
				candidate.index = iface.Index
				candidates = append(candidates, candidate)
			}
		}
	}
	return candidates
}

func parseLANAddress(name, address string) (lanAddress, bool) {
	prefix, err := netip.ParsePrefix(address)
	if err != nil || !DirectLANPeer(prefix, netip.AddrPortFrom(prefix.Addr(), 1)) {
		return lanAddress{}, false
	}
	return lanAddress{name: name, prefix: prefix}, true
}

func isLANInterface(iface net.Interface) bool {
	if iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 || len(iface.HardwareAddr) == 0 {
		return false
	}
	return isLANInterfaceName(iface.Name)
}

func isLANInterfaceName(name string) bool {
	if name == "" {
		return false
	}
	name = strings.ToLower(name)
	for _, overlay := range []string{"tailscale", "utun", "tun", "tap", "wg", "wireguard", "veth", "docker", "virbr", "vmenet", "vmnet", "vethernet", "awdl", "llw", "nan", "anpi", "gif", "stf"} {
		if strings.HasPrefix(name, overlay) {
			return false
		}
	}
	return true
}

func makeEphemeralCert(now time.Time) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.Add(lanCertLifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, key.Public(), key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// Addrs returns the literal listener addresses for an authenticated offer.
func (e *Endpoint) Addrs() []string {
	addrs := make([]string, 0, len(e.listeners))
	for _, listener := range e.listeners {
		addrs = append(addrs, listener.tcp.Addr().String())
	}
	return addrs
}

// Fingerprint returns the SHA-256 certificate pin for the authenticated offer.
func (e *Endpoint) Fingerprint() string {
	sum := sha256.Sum256(e.cert.Certificate[0])
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Close stops listener activity and closes connections bound to this endpoint.
func (e *Endpoint) Close() error {
	e.closeOnce.Do(func() {
		e.cancel()
		for _, listener := range e.listeners {
			_ = listener.tcp.Close()
		}
	})
	return nil
}

func decodeLANSecret(encoded string) ([]byte, bool) {
	if len(encoded) != base64.RawURLEncoding.EncodedLen(sha256.Size) {
		return nil, false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	return decoded, err == nil
}

func (e *Endpoint) pinnedTLSConfig(peerFP, protocol string, server bool) *tls.Config {
	pin, ok := decodeLANSecret(peerFP)
	if !ok {
		return nil
	}
	return e.tlsConfig(protocol, server, func(sum [sha256.Size]byte) bool {
		return subtle.ConstantTimeCompare(sum[:], pin) == 1
	})
}

func (e *Endpoint) tlsConfig(protocol string, server bool, verifyPin func([sha256.Size]byte) bool) *tls.Config {
	config := &tls.Config{
		MinVersion:             tls.VersionTLS13,
		MaxVersion:             tls.VersionTLS13,
		NextProtos:             []string{protocol},
		Certificates:           []tls.Certificate{e.cert},
		SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if state.NegotiatedProtocol != protocol || len(state.PeerCertificates) != 1 {
				return ErrUnreachable
			}
			cert := state.PeerCertificates[0]
			now := time.Now()
			if now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) || !verifyPin(sha256.Sum256(cert.Raw)) {
				return ErrUnreachable
			}
			return nil
		},
	}
	if server {
		config.ClientAuth = tls.RequireAnyClientCert
	} else {
		// The authenticated control channel pins the complete self-signed leaf.
		// VerifyConnection rejects every other certificate.
		config.InsecureSkipVerify = true
	}
	return config
}

func makeReverseBinding(transferID, token string) []byte {
	if len(transferID) != hex.EncodedLen(16) {
		return nil
	}
	id, err := hex.DecodeString(transferID)
	if err != nil {
		return nil
	}
	secret, ok := decodeLANSecret(token)
	if !ok {
		return nil
	}
	binding := append([]byte(reverseBindingMagic), id...)
	return append(binding, secret...)
}

type lanRoute struct {
	local, remote netip.AddrPort
}

// DirectLANPeer checks the same subnet restrictions for discovery and transport.
func DirectLANPeer(prefix netip.Prefix, addr netip.AddrPort) bool {
	return wire.ValidLANAddress(addr) && !tailnetULA.Contains(addr.Addr()) && prefix.Contains(addr.Addr())
}

func (e *Endpoint) routes(addrs []string) []lanRoute {
	routes := make([]lanRoute, 0, lanCandidateLimit)
	seen := make(map[netip.AddrPort]bool)
	for index, candidate := range addrs {
		if index >= wire.MaxLANAddresses || len(routes) >= lanCandidateLimit {
			break
		}
		remote, err := netip.ParseAddrPort(candidate)
		if err != nil || seen[remote] {
			continue
		}
		for _, listener := range e.listeners {
			if DirectLANPeer(listener.prefix, remote) {
				routes = append(routes, lanRoute{local: netip.AddrPortFrom(listener.prefix.Addr(), 0), remote: remote})
				seen[remote] = true
				break
			}
		}
	}
	return routes
}

func (route lanRoute) dial(ctx context.Context, config *tls.Config, confirmation string) (*tls.Conn, string) {
	dialer := tls.Dialer{NetDialer: &net.Dialer{LocalAddr: net.TCPAddrFromAddrPort(route.local)}, Config: config}
	raw, err := dialer.DialContext(ctx, "tcp", route.remote.String())
	if err != nil {
		if errors.Is(err, ErrUnreachable) {
			return nil, "tls_identity"
		}
		var op *net.OpError
		if !errors.As(err, &op) || op.Op != "dial" {
			return nil, "tls_failed"
		}
		switch {
		case errors.Is(err, syscall.ECONNREFUSED):
			return nil, "tcp_refused"
		case op.Timeout():
			return nil, "tcp_timeout"
		default:
			return nil, "tcp_failed"
		}
	}
	conn, ok := raw.(*tls.Conn)
	if !ok {
		_ = raw.Close()
		return nil, "tls_failed"
	}
	if confirmation != "" && !readLANDialConfirmation(ctx, conn, confirmation) {
		_ = conn.NetConn().Close()
		return nil, "confirmation_failed"
	}
	return conn, "connected"
}

func firstLANDial(ctx context.Context, routes []lanRoute, config *tls.Config, confirmation string) (lanRoute, *tls.Conn, string) {
	type attempt struct {
		route  lanRoute
		conn   *tls.Conn
		reason string
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan attempt, len(routes))
	for _, route := range routes {
		go func() {
			conn, reason := route.dial(ctx, config, confirmation)
			results <- attempt{route, conn, reason}
		}()
	}
	var winner attempt
	// Report mixed failures independently of completion order.
	for range routes {
		result := <-results
		if winner.conn != nil {
			if result.conn != nil {
				_ = result.conn.NetConn().Close()
			}
			continue
		}
		if result.conn != nil {
			winner = result
			cancel()
		} else if winner.reason == "" {
			winner.reason = result.reason
		} else if winner.reason != result.reason {
			winner.reason = "mixed_failure"
		}
	}
	if len(routes) == 0 {
		return lanRoute{}, nil, "no_subnet"
	}
	return winner.route, winner.conn, winner.reason
}

func (e *Endpoint) dialFour(ctx context.Context, addrs []string, peerFP string) ([]*tls.Conn, error) {
	config := e.pinnedTLSConfig(peerFP, http2.NextProtoTLS, false)
	if config == nil {
		return nil, ErrUnreachable
	}
	route, first, _ := firstLANDial(ctx, e.routes(addrs), config, "")
	if first == nil {
		return nil, ErrUnreachable
	}
	conns := []*tls.Conn{first}
	results := make(chan *tls.Conn, lanConnectionCount-1)
	for range lanConnectionCount - 1 {
		go func() {
			conn, _ := route.dial(ctx, config, "")
			results <- conn
		}()
	}
	for range lanConnectionCount - 1 {
		if conn := <-results; conn != nil {
			conns = append(conns, conn)
		}
	}
	if len(conns) != lanConnectionCount {
		closeLANConns(conns)
		return nil, ErrUnreachable
	}
	return conns, nil
}

func closeLANConns(conns []*tls.Conn) {
	for _, conn := range conns {
		// Closing the TCP transport itself also interrupts a blocked TLS write.
		_ = conn.NetConn().Close()
	}
}

func acceptLANConnection(ctx context.Context, raw *net.TCPConn, config *tls.Config, header []byte) *tls.Conn {
	conn := tls.Server(raw, config)
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	// A connected peer cannot occupy the handshake worker indefinitely.
	_ = raw.SetDeadline(time.Now().Add(DialTimeout))
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil
	}
	got := make([]byte, len(header))
	if _, err := io.ReadFull(conn, got); err != nil || subtle.ConstantTimeCompare(got, header) != 1 {
		_ = raw.Close()
		return nil
	}
	_ = raw.SetDeadline(time.Time{})
	return conn
}

func acceptLANLoop(ctx context.Context, listener lanListener, handshake func(*net.TCPConn)) {
	for ctx.Err() == nil {
		raw, err := listener.tcp.AcceptTCP()
		if err != nil {
			return
		}
		remote, ok := raw.RemoteAddr().(*net.TCPAddr)
		if !ok || !DirectLANPeer(listener.prefix, remote.AddrPort()) {
			_ = raw.Close()
			continue
		}
		handshake(raw)
	}
}

func authenticateLANConn(ctx context.Context, raw *net.TCPConn, config *tls.Config, header []byte, out chan<- *tls.Conn) {
	conn := acceptLANConnection(ctx, raw, config, header)
	if conn == nil {
		return
	}
	select {
	case out <- conn:
	case <-ctx.Done():
		_ = raw.Close()
	}
}

func (e *Endpoint) acceptFour(ctx context.Context, peerFP string, header []byte) ([]*tls.Conn, error) {
	config := e.pinnedTLSConfig(peerFP, http2.NextProtoTLS, true)
	if config == nil {
		return nil, ErrUnreachable
	}
	e.acceptMu.Lock()
	defer e.acceptMu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan *tls.Conn)
	ended := make(chan struct{})
	var listeners, handshakes sync.WaitGroup
	slots := make(chan struct{}, lanConnectionCount+lanCandidateLimit)
	handshake := func(raw *net.TCPConn) {
		select {
		case slots <- struct{}{}:
			handshakes.Go(func() {
				defer func() { <-slots }()
				authenticateLANConn(ctx, raw, config, header, results)
			})
		default:
			_ = raw.Close()
		}
	}
	for _, listener := range e.listeners {
		listeners.Go(func() { acceptLANLoop(ctx, listener, handshake) })
	}
	go func() {
		listeners.Wait()
		handshakes.Wait()
		close(ended)
	}()
	defer func() {
		cancel()
		for _, listener := range e.listeners {
			_ = listener.tcp.SetDeadline(time.Now())
		}
		<-ended
		for _, listener := range e.listeners {
			_ = listener.tcp.SetDeadline(time.Time{})
		}
	}()
	conns := make([]*tls.Conn, 0, lanConnectionCount)
	for range lanConnectionCount {
		select {
		case conn := <-results:
			conns = append(conns, conn)
		case <-ended:
			closeLANConns(conns)
			return nil, ErrUnreachable
		case <-ctx.Done():
			closeLANConns(conns)
			return nil, ErrUnreachable
		}
	}
	return conns, nil
}

func (e *Endpoint) transferContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(e.ctx, cancel)
	return ctx, func() { stop(); cancel() }
}

// Serve waits for the receiver's forward connection and serves all data
// requests until the transfer ends. A forward probe counts only after the
// HTTP/2 client preface, so racing rejected candidates consume no slots.
func (e *Endpoint) Serve(ctx context.Context, peerFP, transferID, token string, handler http.Handler) error {
	if makeReverseBinding(transferID, token) == nil || handler == nil {
		return ErrUnreachable
	}
	ctx, cancel := e.transferContext(ctx)
	defer cancel()
	conns, err := e.acceptFour(ctx, peerFP, []byte(http2.ClientPreface))
	if err != nil {
		return err
	}
	serveLANConnections(ctx, conns, handler, true)
	return nil
}

// ReverseServe dials the receiver, writes the transfer binding and then serves
// HTTP/2 over those TLS connections. Only connection setup uses DialTimeout.
func (e *Endpoint) ReverseServe(ctx context.Context, addrs []string, peerFP, transferID, token string, handler http.Handler) error {
	binding := makeReverseBinding(transferID, token)
	if binding == nil || handler == nil {
		return ErrUnreachable
	}
	ctx, cancel := e.transferContext(ctx)
	defer cancel()
	setup, cancelSetup := context.WithTimeout(ctx, DialTimeout)
	defer cancelSetup()
	conns, err := e.dialFour(setup, addrs, peerFP)
	if err != nil {
		return err
	}
	deadline, _ := setup.Deadline()
	for _, conn := range conns {
		_ = conn.SetWriteDeadline(deadline)
		if _, err := conn.Write(binding); err != nil {
			closeLANConns(conns)
			return ErrUnreachable
		}
		_ = conn.SetWriteDeadline(time.Time{})
	}
	cancelSetup()
	serveLANConnections(ctx, conns, handler, false)
	return nil
}

func serveLANConnections(ctx context.Context, conns []*tls.Conn, handler http.Handler, sawPreface bool) {
	stop := context.AfterFunc(ctx, func() { closeLANConns(conns) })
	defer stop()
	// The default HTTP/2 logger can include remote addresses or panic values.
	base := &http.Server{
		ErrorLog:       log.New(io.Discard, "", 0),
		MaxHeaderBytes: 8 << 10,
		IdleTimeout:    lanIdleTimeout,
		HTTP2: &http.HTTP2Config{
			MaxConcurrentStreams:      8,
			MaxReceiveBufferPerStream: 64 << 10,
			SendPingTimeout:           lanIdleTimeout,
			PingTimeout:               lanPingTimeout,
			WriteByteTimeout:          lanIdleTimeout,
		},
	}
	server := http2.Server{} //nolint:staticcheck // The standard server cannot adopt a connection after reading its HTTP/2 preface.
	var workers sync.WaitGroup
	for _, conn := range conns {
		workers.Go(func() {
			server.ServeConn(conn, &http2.ServeConnOpts{Context: ctx, BaseConfig: base, Handler: handler, SawClientPreface: sawPreface}) //nolint:staticcheck // Adopts an established TLS connection with an optional consumed preface.
		})
	}
	workers.Wait()
}

// Client sends requests only over its four already-authenticated connections.
type Client struct {
	conns     []*http2.ClientConn //nolint:staticcheck // The adopted socket needs the HTTP/2 client Ping API for readiness.
	raw       []*tls.Conn
	next      atomic.Uint32
	stop      func() bool
	closeOnce sync.Once
}

// Dial establishes the forward HTTP/2 connection set.
func (e *Endpoint) Dial(ctx context.Context, addrs []string, peerFP string) (*Client, error) {
	ctx, cancel := e.transferContext(ctx)
	defer cancel()
	setup, cancelSetup := context.WithTimeout(ctx, DialTimeout)
	defer cancelSetup()
	conns, err := e.dialFour(setup, addrs, peerFP)
	if err != nil {
		return nil, err
	}
	return e.newClient(setup, conns)
}

// AcceptReverse accepts the reversed connection set from the sender.
func (e *Endpoint) AcceptReverse(ctx context.Context, peerFP, transferID, token string) (*Client, error) {
	binding := makeReverseBinding(transferID, token)
	if binding == nil {
		return nil, ErrUnreachable
	}
	ctx, cancel := e.transferContext(ctx)
	defer cancel()
	setup, cancelSetup := context.WithTimeout(ctx, DialTimeout)
	defer cancelSetup()
	conns, err := e.acceptFour(setup, peerFP, binding)
	if err != nil {
		return nil, err
	}
	return e.newClient(setup, conns)
}

func (e *Endpoint) newClient(ctx context.Context, conns []*tls.Conn) (*Client, error) {
	client := &Client{raw: conns}
	transport, err := http2.ConfigureTransports(&http.Transport{ //nolint:staticcheck // Preserve standard flow control limits while adopting an established net.Conn.
		DisableCompression:     true,
		MaxResponseHeaderBytes: 8 << 10,
		HTTP2: &http.HTTP2Config{
			MaxReceiveBufferPerConnection: 2 << 20,
			MaxReceiveBufferPerStream:     1 << 20,
			MaxReadFrameSize:              128 << 10,
			SendPingTimeout:               lanIdleTimeout,
			PingTimeout:                   lanPingTimeout,
			WriteByteTimeout:              lanIdleTimeout,
		},
	})
	if err != nil {
		closeLANConns(conns)
		return nil, ErrUnreachable
	}
	deadline, _ := ctx.Deadline()
	for _, conn := range conns {
		_ = conn.SetDeadline(deadline)
		h2, err := transport.NewClientConn(conn) //nolint:staticcheck // The standard API cannot directly adopt this TLS connection for role reversal.
		_ = conn.SetDeadline(time.Time{})
		if err != nil {
			closeLANConns(conns)
			return nil, ErrUnreachable
		}
		client.conns = append(client.conns, h2)
	}
	if !client.ready(ctx) {
		closeLANConns(conns)
		return nil, ErrUnreachable
	}
	client.stop = context.AfterFunc(e.ctx, func() { closeLANConns(conns) })
	return client, nil
}

// NewClientConn writes the preface but can return before receiving SETTINGS.
// Verify readiness on each independent connection before distributing traffic.
func (c *Client) ready(ctx context.Context) bool {
	results := make(chan error, len(c.conns))
	for _, conn := range c.conns {
		go func() { results <- conn.Ping(ctx) }()
	}
	success := true
	for range c.conns {
		if err := <-results; err != nil {
			success = false
		}
	}
	return success
}

// Do assigns one request to an available authenticated HTTP/2 connection.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	start := int(c.next.Add(1) % uint32(len(c.conns)))
	for i := range c.conns {
		conn := c.conns[(start+i)%len(c.conns)]
		if !conn.CanTakeNewRequest() {
			continue
		}
		response, err := conn.RoundTrip(req)
		if err == nil {
			return response, nil
		}
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
		return nil, ErrTransport
	}
	return nil, ErrTransport
}

// Close cancels requests and closes the connection set.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.stop()
		closeLANConns(c.raw)
	})
	return nil
}
