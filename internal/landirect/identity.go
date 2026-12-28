package landirect

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"net/netip"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
)

// ErrPeerProof distinguishes a failed identity exchange from an unavailable
// listener. Neither failure authorizes pairing or content.
var ErrPeerProof = errors.New("LAN peer proof failed")

const (
	peerProtocol   = "unic-lan-identity/1"
	inviteProtocol = "unic-lan-invite/1"
)

// PeerEndpoint deliberately hides the pin-only Dial and Serve methods.
// TLS authenticates the ephemeral keys. Neither caller receives a socket
// before the Engine proof covers this exact TLS session and its certificates.
type PeerEndpoint struct {
	inviteContext []byte
	ep            *ControlEndpoint
	local         *identity.Identity
	release       func() bool
}

// PeerAccess is a snapshot for one handshake. A dial specifies exactly one
// expected trusted key or a bounded first-contact window. Never fall back.
type PeerAccess struct {
	Local     netip.Addr // optional address of the discovery interface
	PairUntil time.Time
	PairScope <-chan struct{} // Local scan lifetime, never transmitted.
	Trusted   [][]byte
	Recognize []Relationship
}

// PeerConn proves identity only. No body is permitted before bilateral readiness.
type PeerConn struct {
	net.Conn
	Key            []byte
	Transcript     [32]byte
	Expires        time.Time
	FirstContact   bool
	PairUntil      time.Time // Local access snapshot, never transmitted.
	PairScope      <-chan struct{}
	recognized     *[32]byte
	LocalListener  uint16
	RemoteListener uint16
}

func NewPeerEndpoint(local *identity.Identity) (*PeerEndpoint, error) {
	return newPeerEndpoint(local, peerProtocol)
}
func NewInviteEndpoint(local *identity.Identity, id, purpose string) (*PeerEndpoint, error) {
	e, err := newPeerEndpoint(local, inviteProtocol)
	if err == nil {
		e.inviteContext = []byte(inviteProtocol + ":" + purpose + ":" + id)
	}
	return e, err
}
func newPeerEndpoint(local *identity.Identity, protocol string) (*PeerEndpoint, error) {
	if local == nil {
		return nil, ErrEndpointUnavailable
	}
	addrs := localLANAddresses()
	if protocol == inviteProtocol {
		addrs = inviteAddresses(addrs)
	}
	ep, err := controlOn(protocol, addrs)
	if err != nil {
		return nil, err
	}
	return &PeerEndpoint{ep: ep, local: local}, nil
}

// Invitations advertise only the first four of up to six listeners. Try one
// address per interface and subnet first. A host prefix cannot match a
// different peer in DirectLANPeer, even when its socket binds successfully.
func inviteAddresses(addrs []lanAddress) []lanAddress {
	type group struct {
		name   string
		subnet netip.Prefix
	}
	seen := make(map[group]bool)
	ordered := make([]lanAddress, 0, len(addrs))
	var extra []lanAddress
	for _, a := range addrs {
		key := group{a.name, a.prefix.Masked()}
		if a.prefix.IsSingleIP() || seen[key] {
			extra = append(extra, a)
			continue
		}
		seen[key] = true
		ordered = append(ordered, a)
	}
	return append(ordered, extra...)
}

// NewPeerEndpointOn binds one eligible local IP. Retiring its permission or
// interface generation closes even idle listeners and incomplete handshakes.
func NewPeerEndpointOn(ctx context.Context, local *identity.Identity, ip netip.Addr) (*PeerEndpoint, error) {
	if local == nil || ctx.Err() != nil || !ip.IsValid() {
		return nil, ErrEndpointUnavailable
	}
	for _, a := range localLANAddresses() {
		if a.prefix.Addr() != ip {
			continue
		}
		ep, err := controlOn(peerProtocol, []lanAddress{a})
		if err != nil {
			return nil, err
		}
		p := &PeerEndpoint{ep: ep, local: local}
		p.release = context.AfterFunc(ctx, func() { _ = ep.Close() })
		if ctx.Err() != nil {
			_ = p.Close()
			return nil, ErrEndpointUnavailable
		}
		return p, nil
	}
	return nil, ErrEndpointUnavailable
}

func (e *PeerEndpoint) Close() error {
	if e.release != nil {
		e.release()
	}
	return e.ep.Close()
}
func (e *PeerEndpoint) Addrs() []string { return e.ep.Addrs() }

func (e *PeerEndpoint) Serve(access func() PeerAccess, accept func(*PeerConn)) {
	e.ep.Serve(func(string) bool { return true }, func(c net.Conn, _ string) {
		p, err := e.prove(c, access(), true)
		if err == nil {
			accept(p)
		}
	})
}

func (e *PeerEndpoint) Dial(ctx context.Context, hints []string, access PeerAccess) (*PeerConn, error) {
	if !access.canDial() {
		return nil, ErrUnreachable
	}
	cfg := e.ep.socket.tlsConfig(e.ep.protocol, false, func([32]byte) bool { return true })
	routes := e.ep.socket.routes(hints)
	if access.Local.IsValid() {
		for _, route := range routes {
			if route.local.Addr() != access.Local {
				return nil, ErrUnreachable
			}
		}
	}
	if e.inviteContext != nil && len(routes) > 1 {
		routes = routes[:1]
	}
	c, _ := e.ep.dialRoutes(ctx, routes, cfg)
	if c == nil {
		return nil, ErrUnreachable
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	p, err := e.prove(c, access, false)
	if !stop() || err != nil || ctx.Err() != nil {
		_ = c.Close()
		if err != nil && ctx.Err() == nil {
			return nil, ErrPeerProof
		}
		return nil, ErrUnreachable
	}
	return p, nil
}

// Fixed-width v1 hello: version, capability, first-contact flag, challenge,
// optional public key. Known peers omit keys and verify against local trust.
type peerHello [3 + 32 + ed25519.PublicKeySize]byte

func (e *PeerEndpoint) prove(c net.Conn, access PeerAccess, server bool) (*PeerConn, error) {
	if e.inviteContext != nil && (len(access.Trusted) != 1 || !access.PairUntil.IsZero() || access.Recognize != nil) {
		return nil, ErrPeerProof
	}
	raw, ok := c.(*controlConn)
	if !ok {
		return nil, ErrUnreachable
	}
	_ = c.SetDeadline(time.Now().Add(DialTimeout))
	state := raw.ConnectionState()
	exporter, err := state.ExportKeyingMaterial("EXPORTER-unic-lan-identity-v1", e.inviteContext, 32)
	if err != nil {
		return nil, ErrUnreachable
	}
	local := e.local.Public()
	own, other, err := exchangeHello(c, local, access, server)
	if err != nil {
		return nil, err
	}
	var recognized *[32]byte
	keys := access.Trusted
	if own[0] == 2 {
		peer, err := recognize(c, server, access.Recognize, own, other, exporter)
		if err != nil {
			return nil, err
		}
		keys = [][]byte{peer.Public}
		recognized = &peer.Secret
	}
	if own[2] == 1 {
		keys = [][]byte{other[35:]}
	}
	a, b := sha256.Sum256(e.ep.socket.cert.Certificate[0]), sha256.Sum256(state.PeerCertificates[0].Raw)
	if server {
		a, b = b, a
	}
	var sig [ed25519.SignatureSize]byte
	if server {
		_, err = io.ReadFull(c, sig[:])
	}
	if err != nil {
		return nil, ErrUnreachable
	}
	for _, key := range keys {
		if len(key) != ed25519.PublicKeySize || subtle.ConstantTimeCompare(local, key) == 1 {
			continue
		}
		var t [32]byte
		if server {
			t = peerTranscript(other, own, key, local, a, b, exporter)
			if identity.VerifyProof(key, identity.RoleInitiator, t, sig[:]) != nil {
				continue
			}
			if _, err := c.Write(e.local.Prove(identity.RoleResponder, t)); err != nil {
				return nil, ErrUnreachable
			}
		} else {
			t = peerTranscript(own, other, local, key, a, b, exporter)
			if err := e.proveAsInitiator(c, key, t); err != nil {
				return nil, err
			}
		}
		if own[2] == 1 && !time.Now().Before(access.PairUntil) {
			return nil, ErrUnreachable
		}
		_ = c.SetDeadline(time.Time{})
		expires := e.ep.expires
		if state.PeerCertificates[0].NotAfter.Before(expires) {
			expires = state.PeerCertificates[0].NotAfter
		}
		addr := c.LocalAddr().(*net.TCPAddr).AddrPort().Addr()
		for _, listener := range e.ep.socket.listeners {
			localAddr := listener.tcp.Addr().(*net.TCPAddr).AddrPort()
			if localAddr.Addr() == addr {
				return &PeerConn{Conn: c, Key: append([]byte(nil), key...), Transcript: t, Expires: expires, FirstContact: own[2] == 1, PairUntil: access.PairUntil, PairScope: access.PairScope, recognized: recognized, LocalListener: localAddr.Port()}, nil
			}
		}
		return nil, ErrUnreachable
	}
	return nil, ErrUnreachable
}

func (e *PeerEndpoint) proveAsInitiator(c net.Conn, key []byte, transcript [32]byte) error {
	if _, err := c.Write(e.local.Prove(identity.RoleInitiator, transcript)); err != nil {
		return ErrUnreachable
	}
	var sig [ed25519.SignatureSize]byte
	if _, err := io.ReadFull(c, sig[:]); err != nil || identity.VerifyProof(key, identity.RoleResponder, transcript, sig[:]) != nil {
		return ErrUnreachable
	}
	return nil
}

func isZeroKey(key []byte) bool {
	var zero [ed25519.PublicKeySize]byte
	return subtle.ConstantTimeCompare(key, zero[:]) == 1
}

func peerTranscript(i, r peerHello, ik, rk []byte, a, b [32]byte, exporter []byte) [32]byte {
	h := sha256.New()
	for _, field := range [][]byte{[]byte("unic/lan/identity/v1\x00"), {'I'}, i[:], ik, a[:], {'R'}, r[:], rk, b[:], exporter} {
		h.Write(field)
	}
	return [32]byte(h.Sum(nil))
}

func exchangeHello(c net.Conn, local []byte, access PeerAccess, server bool) (own, other peerHello, failure error) {

	own[0], own[1] = 1, 1
	_, _ = rand.Read(own[3:35])
	if server {
		if _, err := io.ReadFull(c, other[:]); err != nil || !validHello(other) {
			return own, other, ErrUnreachable
		}
		own[0], own[2] = other[0], other[2]
	} else if access.Recognize != nil {
		own[0] = 2
	} else if len(access.Trusted) == 0 {
		own[2] = 1
	}
	if own[2] == 1 {
		if !time.Now().Before(access.PairUntil) {
			return own, other, ErrUnreachable
		}
		copy(own[35:], local)
	} else if !access.supports(own[0]) {
		return own, other, ErrUnreachable
	}
	if _, err := c.Write(own[:]); err != nil {
		return own, other, ErrUnreachable
	}
	if !server {
		if _, err := io.ReadFull(c, other[:]); err != nil || other[0] != own[0] || other[1] != 1 || other[2] != own[2] {
			return own, other, ErrUnreachable
		}
	}
	if other[2] == 0 && !isZeroKey(other[35:]) {
		return own, other, ErrUnreachable
	}
	return own, other, nil
}

func validHello(h peerHello) bool {
	return h[1] == 1 && ((h[0] == 1 && h[2] <= 1) || (h[0] == 2 && h[2] == 0))
}

func (a PeerAccess) supports(version byte) bool {
	if version == 2 {
		return len(a.Recognize) > 0 && len(a.Recognize) <= MaxRelationships
	}
	return len(a.Trusted) > 0 && len(a.Trusted) <= MaxRelationships
}

func (a PeerAccess) canDial() bool {
	if a.Recognize != nil {
		return a.supports(2) && len(a.Trusted) == 0 && a.PairUntil.IsZero()
	}
	return len(a.Trusted) == 1 || len(a.Trusted) == 0 && time.Now().Before(a.PairUntil)
}

// Fingerprint binds the optional negotiated introduction to this listener.
// It cannot replace the signed device proof.
func (e *PeerEndpoint) Fingerprint() string { return e.ep.Fingerprint() }
