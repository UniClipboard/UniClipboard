// Package tcnet implements engine.Transport on top of tailcat: WireGuard
// tunnels between two devices, direct when NAT traversal succeeds and relayed
// through DERP otherwise, with no account and no control server.
//
// A device's tailcat address is the whole of its credentials: it embeds the
// WireGuard pre-shared key, so anyone who has it can connect. Treat it like a
// password.
package tcnet

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"

	"github.com/uniclipboard/unic/internal/session"
	"github.com/uniclipboard/unic/internal/tcnet/derpurl"
)

// Options configures a tailcat Transport.
type Options struct {
	// DERPMapURL optionally overrides the DERP map URL used when selecting a
	// DERP region. Plain http:// is restricted to loopback and private network
	// addresses.
	DERPMapURL string
}

// ValidateDERPMapURL uses the shared, transport-independent validator.
func ValidateDERPMapURL(raw string) (string, error) { return derpurl.ValidateDERPMapURL(raw) }

// ErrBadAddress means the text is not a tailcat address.
var ErrBadAddress = session.ErrBadAddress

// Port is the virtual TCP port the sync protocol listens on inside the tunnel.
const Port = 7777

type Transport struct {
	statusMu     sync.Mutex
	statusReady  bool
	statusClosed bool
	dir          string
	derpMapURL   string
	logf         func(string, ...any)

	startCtx    context.Context
	startCancel context.CancelFunc
	srv         *tailcat.Server
	clientSeed  [32]byte

	mu      sync.Mutex
	clients map[string]*peerClient
	addr    string
	creds   credentials
}

type peerClient struct {
	client *tailcat.Client
	users  int // in-flight dials and open connections, guarded by Transport.mu
}

// New prepares the transport with credentials kept in dir, the backend's own
// private instance directory. The three keys are made together and published
// in one atomic write, so a failure leaves either all of them or none. A
// credentials file that exists but cannot be trusted is an error: new keys are
// never generated in its place, since that would silently change the address
// every paired device has stored.
func New(dir string, logf func(string, ...any)) (*Transport, error) {
	return NewWithOptions(dir, logf, Options{})
}

// NewWithOptions prepares the transport with explicit options.
func NewWithOptions(dir string, logf func(string, ...any), opts Options) (*Transport, error) {
	derpMapURL, err := ValidateDERPMapURL(opts.DERPMapURL)
	if err != nil {
		return nil, err
	}
	startCtx, startCancel := context.WithCancel(context.Background())
	t := &Transport{dir: dir, derpMapURL: derpMapURL, logf: logf, startCtx: startCtx, startCancel: startCancel, clients: map[string]*peerClient{}}
	c, err := loadCredentials(dir)
	if err != nil {
		return nil, err
	}
	t.creds = c
	clientKey, err := parseNodeKey(c.ClientKey)
	if err != nil || clientKey.IsZero() {
		return nil, ErrBadCredentials
	}
	t.clientSeed = clientKey.Raw32()
	srvKey, err := parseNodeKey(c.ServerKey)
	if err != nil {
		return nil, ErrBadCredentials
	}
	var psk tailcat.PresharedKey
	if psk.UnmarshalText([]byte(c.PSK)) != nil {
		return nil, ErrBadCredentials
	}
	t.srv = &tailcat.Server{Key: srvKey, PresharedKey: psk, Logf: logf}

	// Pin the DERP region the address was first issued with. Without this a
	// laptop that wakes up on another network would pick another nearest
	// relay and silently change the address its peers have stored.
	if c.Addr != "" {
		if ci, err := tailcat.ParseAddr(tailcat.Addr(c.Addr)); err == nil && len(ci.Region) == 1 {
			t.srv.Region = ci.Region[0]
		}
	}
	return t, nil
}

// OfflinePairingAddress exports the pinned address or reserves an address
// without a region. Its keys are already durable. Record the reservation
// before sharing it so a restart cannot select a different region by latency.
func (t *Transport) OfflinePairingAddress() string {
	t.statusMu.Lock()
	defer t.statusMu.Unlock()
	if t.statusClosed {
		return ""
	}
	if t.creds.Addr != "" {
		return t.creds.Addr
	}
	ci := tailcat.ConnInfo{ServerPublic: tailcat.NodePublic{NodePublic: t.srv.Key.Public()}, ServerDiscoPublic: tailcat.DiscoPublicForNode(t.srv.Key), PresharedKey: t.srv.PresharedKey}
	c := t.creds
	c.Addr = string(ci.Addr())
	if saveCredentials(t.dir, c) != nil {
		return ""
	}
	t.creds = c
	return c.Addr
}

// Both peers use the client map (no location-based server filtering).
// Rendezvous hashing keeps the choice independent of location and map order.
func (t *Transport) pairingRegion(ctx context.Context, pub tailcat.NodePublic) (*tailcfg.DERPRegion, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var opts []any
	if t.derpMapURL != "" {
		opts = append(opts, tailcat.DERPMapURL(t.derpMapURL))
	}
	dm, err := tailcat.FetchDERPMap(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("pairing relay map unavailable: %w: %w", session.ErrUnavailable, err)
	}
	var best *tailcfg.DERPRegion
	var score [32]byte
	for id, r := range dm.Regions {
		if r == nil || id <= 0 || r.NoMeasureNoHome || !slices.ContainsFunc(r.Nodes, func(n *tailcfg.DERPNode) bool { return n != nil && !n.STUNOnly }) {
			continue
		}
		sum := sha256.Sum256(binary.BigEndian.AppendUint64(pub.AppendTo(nil), uint64(id)))
		if best == nil || bytes.Compare(sum[:], score[:]) > 0 {
			best, score = r, sum
		}
	}
	if best == nil {
		return nil, fmt.Errorf("no pairing relay region: %w", session.ErrUnavailable)
	}
	return best, nil
}

// Start brings the tunnel endpoint up and records the address peers use.
// DERP region discovery runs outside statusMu with a cancellable context so
// Close can abort startup promptly without racing tailcat.Server.Start/Close.
func (t *Transport) Start() error {
	t.statusMu.Lock()
	if t.statusClosed {
		t.statusMu.Unlock()
		return errors.New("start tailcat: transport closed")
	}
	needRegion := t.srv.Region == nil
	reserved := t.creds.Addr != ""
	t.statusMu.Unlock()

	var expanded *tailcat.ConnInfo
	if needRegion && !reserved {
		ci := &tailcat.ConnInfo{RegionID: -1}
		opts := []any{tailcat.ExpandForServer}
		if t.derpMapURL != "" {
			opts = append(opts, tailcat.DERPMapURL(t.derpMapURL))
		}
		if err := ci.Expand(t.startCtx, opts...); err != nil {
			return fmt.Errorf("start tailcat: %w: %w", session.ErrUnavailable, err)
		}
		expanded = ci
	}

	t.statusMu.Lock()
	if t.statusClosed {
		t.statusMu.Unlock()
		return errors.New("start tailcat: transport closed")
	}
	// A first approval may have reserved the address during discovery.
	if t.srv.Region == nil && t.creds.Addr != "" {
		pub := tailcat.NodePublic{NodePublic: t.srv.Key.Public()}
		t.statusMu.Unlock()
		region, err := t.pairingRegion(t.startCtx, pub)
		if err != nil {
			return err
		}
		t.statusMu.Lock()
		if t.statusClosed {
			t.statusMu.Unlock()
			return errors.New("start tailcat: transport closed")
		}
		t.srv.Region = region
	} else if t.srv.Region == nil && expanded != nil && len(expanded.Region) > 0 {
		t.srv.Region = expanded.Region[0]
	}
	if err := t.srv.Start(); err != nil {
		t.statusMu.Unlock()
		return fmt.Errorf("start tailcat: %w", err)
	}
	addr := string(t.srv.TailcatAddr())
	t.statusReady = true
	defer t.statusMu.Unlock()

	t.mu.Lock()
	t.addr = addr
	if t.creds.Addr == addr {
		t.mu.Unlock()
		return nil
	}
	c := t.creds
	c.Addr = addr
	if err := saveCredentials(t.dir, c); err != nil {
		t.mu.Unlock()
		return err
	}
	t.creds = c
	t.mu.Unlock()
	return nil
}

func (t *Transport) Close() error {
	t.startCancel()
	t.statusMu.Lock()
	defer t.statusMu.Unlock()
	t.statusClosed = true
	t.statusReady = false
	return t.srv.Close()
}

func (t *Transport) Listen(ctx context.Context) (net.Listener, error) {
	t.statusMu.Lock()
	defer t.statusMu.Unlock()
	if t.statusClosed || !t.statusReady {
		return nil, errors.New("listen tailcat: transport not started or closed")
	}
	return t.srv.Listen(ctx, "tcp", fmt.Sprintf(":%d", Port))
}

// Addr is this device's address; empty before Start.
func (t *Transport) Addr() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.addr
}

func (t *Transport) Dial(ctx context.Context, addr string) (net.Conn, error) {
	ci, err := tailcat.ParseAddr(tailcat.Addr(addr))
	if err != nil {
		return nil, ErrBadAddress
	}
	if ci.RegionID == 0 && len(ci.Region) == 0 {
		region, err := t.pairingRegion(ctx, ci.ServerPublic)
		if err != nil {
			return nil, err
		}
		ci.Region = []*tailcfg.DERPRegion{region}
		addr = string(ci.Addr())
	}
	t.mu.Lock()
	c := t.clients[addr]
	if c == nil {
		clientKey, err := t.dialKey(addr)
		if err != nil {
			t.mu.Unlock()
			return nil, err
		}
		c = &peerClient{client: &tailcat.Client{Server: tailcat.Addr(addr), Key: clientKey, DERPMapURL: t.derpMapURL, Logf: t.logf}}
		t.clients[addr] = c
	}
	c.users++
	t.mu.Unlock()
	release := func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		c.users--
		if c.users == 0 {
			// A peer restart can invalidate registration and WireGuard
			// state. The next dial starts a clean stack with the same
			// target-specific key.
			_ = c.client.Close()
			delete(t.clients, addr)
		}
	}
	conn, err := c.client.DialTCPPort(ctx, Port)
	if err != nil {
		release()
		return nil, err
	}
	return &clientConn{Conn: conn, client: c.client, release: release}, nil
}

// ResolvedPeerAddress is the actual dial target, including the region
// resolved on first contact. Only the authenticated session may persist it.
func (c *clientConn) ResolvedPeerAddress() string {
	if c.client == nil {
		return ""
	}
	return string(c.client.Server)
}

// dialKey isolates simultaneous destinations on DERP. Redialing an address
// reuses its key so the listener can reuse its existing WireGuard peer.
func (t *Transport) dialKey(addr string) (key.NodePrivate, error) {
	mac := hmac.New(sha256.New, t.clientSeed[:])
	_, _ = mac.Write([]byte("unic/tailcat/dial-key/v1\x00"))
	_, _ = mac.Write([]byte(addr))
	raw := mac.Sum(nil)
	// DERP expects clamped X25519 private keys, as generated by key.NewNode.
	raw[0] &= 248
	raw[31] &= 127
	raw[31] |= 64
	var clientKey key.NodePrivate
	if err := clientKey.UnmarshalText(hex.AppendEncode([]byte("privkey:"), raw)); err != nil {
		return key.NodePrivate{}, ErrBadCredentials
	}
	return clientKey, nil
}

// Binding is the identity protocol's context_binding for connections to the
// server at addr: a domain label and that server's node public key, which
// the dialer reads from the address and the server knows as its own. The
// address's pre-shared key is not part of it. Freshness per connection comes
// from the two nonces of the handshake, not from this value.
func (t *Transport) Binding(addr string) ([]byte, error) {
	ci, err := tailcat.ParseAddr(tailcat.Addr(addr))
	if err != nil {
		return nil, ErrBadAddress
	}
	raw := ci.ServerPublic.Raw32() //nolint:staticcheck // SA1019: no non-deprecated way to get the raw key bytes
	return append([]byte("unic/tailcat/1\x00"), raw[:]...), nil
}

func parseNodeKey(text string) (key.NodePrivate, error) {
	var k key.NodePrivate
	return k, k.UnmarshalText([]byte(text))
}
