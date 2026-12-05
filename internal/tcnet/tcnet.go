// Package tcnet implements engine.Transport on top of tailcat: WireGuard
// tunnels between two devices, direct when NAT traversal succeeds and relayed
// through DERP otherwise, with no account and no control server.
//
// A device's tailcat address is the whole of its credentials: it embeds the
// WireGuard pre-shared key, so anyone who has it can connect. Treat it like a
// password.
package tcnet

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync"

	"github.com/tailscale/tailcat"
	"tailscale.com/types/key"

	"github.com/uniclipboard/unic/internal/managedderp"
	"github.com/uniclipboard/unic/internal/session"
)

// Options configures a tailcat Transport.
type Options struct {
	// DERPMapURL optionally overrides the DERP map URL used when selecting a
	// DERP region. Plain http:// is restricted to loopback and private network
	// addresses.
	DERPMapURL string

	// DiscoverManagedDERP resolves an explicitly configured self-hosted HTTPS
	// origin. A manual map overrides this discovery for the entire transport.
	DiscoverManagedDERP func(context.Context) (*managedderp.Client, error)
	DERPStatusChanged   func()
}

// ValidateDERPMapURL validates an optional DERP map URL override.
// Empty input returns ("", nil). Plain http:// is restricted to loopback and
// RFC1918/private network addresses.
func ValidateDERPMapURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("invalid derp_map_url")
	}
	switch u.Scheme {
	case "https":
		return raw, nil
	case "http":
		host := u.Hostname()
		if strings.EqualFold(host, "localhost") {
			return raw, nil
		}
		ip, err := netip.ParseAddr(host)
		if err != nil || (!ip.IsLoopback() && !ip.IsPrivate()) {
			return "", errors.New("derp_map_url http:// URL must target a loopback or private IP")
		}
		return raw, nil
	default:
		return "", errors.New("derp_map_url must use https:// or private http://")
	}
}

// ErrBadAddress means the text is not a tailcat address.
var ErrBadAddress = session.ErrBadAddress

// Port is the virtual TCP port the sync protocol listens on inside the tunnel.
const Port = 7777

type Transport struct {
	statusMu       sync.Mutex
	statusStarting bool
	statusReady    bool
	statusClosed   bool
	derpStatus     DERPStatus
	dialError      string
	dialErrorKey   key.NodePublic
	managed        *managedderp.Client
	candidate      *probeEndpoint
	rollbackProbe  *endpointListener
	candidateDone  chan struct{}
	dir            string
	opts           Options
	logf           func(string, ...any)

	startCtx          context.Context
	startCancel       context.CancelFunc
	srv               *tailcat.Server
	clientSeed        [32]byte
	keepPinnedAddress bool

	mu      sync.Mutex
	clients map[string]*peerClient
	addr    string
	creds   credentials
}

type peerClient struct {
	client          *tailcat.Client
	users           int // in-flight dials and open connections, guarded by Transport.mu
	stopMaintenance context.CancelFunc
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
	c, err := loadCredentials(dir)
	if err != nil {
		return nil, err
	}
	opts.DERPMapURL = derpMapURL
	if derpMapURL != "" {
		opts.DiscoverManagedDERP = nil
	}
	t := &Transport{dir: dir, opts: opts, logf: logf, clients: map[string]*peerClient{}}
	t.creds = c
	clientKey, err := parseNodeKey(c.ClientKey)
	if err != nil || clientKey.IsZero() {
		return nil, ErrBadCredentials
	}
	t.clientSeed = clientKey.Raw32()
	srvKey, err := parseNodeKey(c.ServerKey)
	if err != nil || srvKey.IsZero() {
		return nil, ErrBadCredentials
	}
	var psk tailcat.PresharedKey
	if psk.UnmarshalText([]byte(c.PSK)) != nil || psk.IsZero() {
		return nil, ErrBadCredentials
	}
	t.srv = &tailcat.Server{Key: srvKey, PresharedKey: psk, Logf: logf}

	// Pin the DERP region the address was first issued with. Without this a
	// laptop that wakes up on another network would pick another nearest
	// relay and silently change the address its peers have stored.
	if c.Addr != "" {
		if ci, err := tailcat.ParseAddr(tailcat.Addr(c.Addr)); err == nil && len(ci.Region) == 1 &&
			ci.ServerPublic.NodePublic == srvKey.Public() && ci.PresharedKey == psk {
			t.srv.Region = ci.Region[0]
			t.keepPinnedAddress = ci.ServerDiscoPublic.Equal(tailcat.DiscoPublicForNode(srvKey))
		}
	}
	t.startCtx, t.startCancel = context.WithCancel(context.Background())
	t.derpStatus = t.initialDERPStatus(c.ManagedDERPOrigin != "")
	return t, nil
}

// Start brings the tunnel endpoint up and records the address peers use.
// DERP region discovery runs outside statusMu with a cancellable context so
// Close can abort startup promptly without racing tailcat.Server.Start/Close.
func (t *Transport) Start() error {
	t.statusMu.Lock()
	if t.statusClosed || t.statusReady || t.statusStarting {
		t.statusMu.Unlock()
		return errors.New("start tailcat: transport active or closed")
	}
	t.statusStarting = true
	pinned := t.srv.Region
	t.statusMu.Unlock()

	plan, err := t.prepareDERP(pinned)

	t.statusMu.Lock()
	t.statusStarting = false
	if t.statusClosed || t.startCtx.Err() != nil {
		t.statusMu.Unlock()
		return errors.New("start tailcat: transport closed")
	}
	previousStatus := t.derpStatusLocked()
	if err != nil {
		t.derpStatus = plan.status
		t.notifyDERPStatus(previousStatus)
		return err
	}
	t.srv.Region = plan.region
	if err := t.srv.Start(); err != nil {
		t.srv.Region = pinned
		t.derpStatus = plan.status
		t.derpStatus.EffectiveMode = "unavailable"
		if t.derpStatus.ErrorCode == "" {
			t.derpStatus.ErrorCode = "listener_start_failed"
		}
		t.notifyDERPStatus(previousStatus)
		return errors.New("start tailcat: network unavailable")
	}

	if err := t.publishAddress(plan.origin); err != nil {
		_ = t.srv.Close()
		t.srv = &tailcat.Server{Key: t.srv.Key, PresharedKey: t.srv.PresharedKey, Region: pinned, Logf: t.logf}
		t.derpStatus = plan.status
		t.derpStatus.EffectiveMode = "unavailable"
		t.derpStatus.ErrorCode = "credentials_write_failed"
		t.notifyDERPStatus(previousStatus)
		return err
	}
	t.statusReady = true
	t.managed = plan.client
	t.derpStatus = plan.status
	if plan.maintain {
		go plan.client.Maintain(t.startCtx, t.srv.Key.Public(), managedderp.RoleListener, t.reportListenerEnrollment)
	}
	t.notifyDERPStatus(previousStatus)
	return nil
}

func (t *Transport) publishAddress(origin string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.creds
	if !t.keepPinnedAddress {
		c.Addr = string(t.srv.TailcatAddr())
	}
	c.ManagedDERPOrigin = origin
	if c != t.creds {
		if err := saveCredentials(t.dir, c); err != nil {
			return err
		}
	}
	t.addr = c.Addr
	t.creds = c
	return nil
}

func (t *Transport) Close() error {
	t.startCancel()
	t.statusMu.Lock()
	t.statusClosed = true
	t.statusReady = false
	candidate, pending := t.candidate, t.candidateDone
	t.candidate = nil
	err := t.srv.Close()
	t.statusMu.Unlock()
	if candidate != nil {
		err = errors.Join(err, candidate.close())
	}
	if pending != nil {
		<-pending
	}
	return err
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
	return t.dialTCPPort(ctx, addr, Port)
}

func (t *Transport) dialTCPPort(ctx context.Context, addr string, port uint16) (net.Conn, error) {
	ci, err := tailcat.ParseAddr(tailcat.Addr(addr))
	if err != nil {
		return nil, ErrBadAddress
	}
	managed, err := t.managedForDial(ci)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	c := t.clients[addr]
	if c == nil {
		clientKey, err := t.dialKey(addr)
		if err != nil {
			t.mu.Unlock()
			return nil, err
		}
		c = &peerClient{client: &tailcat.Client{Server: tailcat.Addr(addr), Key: clientKey, DERPMapURL: t.opts.DERPMapURL, Logf: t.logf}}
		t.clients[addr] = c
	}
	c.users++
	t.mu.Unlock()
	release := func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		c.users--
		if c.users == 0 {
			if c.stopMaintenance != nil {
				c.stopMaintenance()
			}
			// A peer restart can invalidate registration and WireGuard
			// state. The next dial starts a clean stack with the same
			// target-specific key.
			_ = c.client.Close()
			delete(t.clients, addr)
		}
	}
	if managed != nil {
		dialCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(t.startCtx, cancel)
		defer stop()
		ctx = dialCtx
		if err := t.enrollDialer(ctx, managed, c); err != nil {
			release()
			return nil, err
		}
	}
	conn, err := c.client.DialTCPPort(ctx, port)
	if err != nil {
		release()
		return nil, err
	}
	if managed != nil && t.startCtx.Err() != nil {
		_ = conn.Close()
		release()
		return nil, errors.New("dial tailcat: transport closed")
	}
	return &clientConn{Conn: conn, client: c.client, release: release}, nil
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
