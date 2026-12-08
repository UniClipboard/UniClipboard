package tcnet

import (
	"context"
	"net"
	"net/netip"
	"time"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/types/key"
)

// Path reduces a passive server or client status snapshot before it leaves this
// boundary. Server.Status is never called before Start succeeds or concurrently
// with Close; Client.Status returns nil before start or after Close.
func (t *Transport) Path(conn net.Conn, outgoing bool) string {
	if outgoing {
		return clientPath(conn)
	}
	return t.PathSnapshot()(conn, false)
}

// ProbePath actively checks an authenticated session's transport path.
// Incoming sessions map their virtual source IP to one server peer; both
// directions use bounded DiscoPing to discover a direct route, then read the
// route currently selected for data. The first ping reply may differ from that
// route. Raw endpoints and regions never leave tcnet.
func (t *Transport) ProbePath(ctx context.Context, conn net.Conn, outgoing bool) string {
	if !outgoing {
		peer, ok := t.incomingPeer(conn)
		if !ok {
			return "unknown"
		}
		res, err := t.srv.DiscoPing(ctx, peer)
		if err != nil || res == nil || res.Err != "" {
			return "unknown"
		}
		return t.Path(conn, false)
	}
	cc, ok := conn.(*clientConn)
	if !ok || cc == nil || cc.client == nil {
		return "unknown"
	}
	res, err := cc.client.DiscoPing(ctx)
	if err != nil || res == nil || res.Err != "" {
		return "unknown"
	}
	return t.Path(conn, true)
}

// incomingPeer reduces an authenticated tunnel connection's virtual source IP
// to one unambiguous Tailcat server peer. No node key leaves this boundary.
func (t *Transport) incomingPeer(conn net.Conn) (key.NodePublic, bool) {
	if conn == nil {
		return key.NodePublic{}, false
	}
	host, _, err := net.SplitHostPort(conn.RemoteAddr().String())
	if err != nil {
		return key.NodePublic{}, false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return key.NodePublic{}, false
	}
	t.statusMu.Lock()
	ready := t.statusReady && !t.statusClosed && t.srv != nil
	if !ready {
		t.statusMu.Unlock()
		return key.NodePublic{}, false
	}
	status := t.srv.Status()
	t.statusMu.Unlock()
	if status == nil {
		return key.NodePublic{}, false
	}
	var peer key.NodePublic
	found := false
	for node := range status.Peer {
		if tunnelIP(node) != ip {
			continue
		}
		if found {
			return key.NodePublic{}, false
		}
		peer, found = node, true
	}
	return peer, found
}

// PathSnapshot reads server status once per collection, then retains only a
// private virtual-IP/category mapping for incoming sessions; outgoing sessions
// read their own single-peer client status in memory. Full status, node keys
// and raw endpoints never leave this function or enter the observer. Prefix
// collisions remain unknown.
func (t *Transport) PathSnapshot() func(net.Conn, bool) string {
	fallback := func(conn net.Conn, outgoing bool) string {
		if outgoing {
			return clientPath(conn)
		}
		return "unknown"
	}
	t.statusMu.Lock()
	defer t.statusMu.Unlock()
	if !t.statusReady || t.statusClosed {
		return fallback
	}
	status := t.srv.Status()
	if status == nil {
		return fallback
	}
	now := time.Now()
	paths := make(map[netip.Addr]string, len(status.Peer))
	for node, p := range status.Peer {
		ip := tunnelIP(node)
		if _, duplicate := paths[ip]; duplicate {
			paths[ip] = "unknown"
			continue
		}
		paths[ip] = classifyPeerStatus(p, now)
	}
	return func(conn net.Conn, outgoing bool) string {
		if outgoing {
			return clientPath(conn)
		}
		host, _, err := net.SplitHostPort(conn.RemoteAddr().String())
		if err != nil {
			return "unknown"
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return "unknown"
		}
		if path, ok := paths[ip]; ok {
			return path
		}
		return "unknown"
	}
}

func clientPath(conn net.Conn) string {
	cc, ok := conn.(*clientConn)
	if !ok || cc == nil || cc.client == nil {
		return "unknown"
	}
	status := cc.client.Status()
	if status == nil || len(status.Peer) != 1 {
		return "unknown"
	}
	now := time.Now()
	for _, p := range status.Peer {
		return classifyPeerStatus(p, now)
	}
	return "unknown"
}

func classifyPeerStatus(p *ipnstate.PeerStatus, now time.Time) string {
	if p == nil || !p.Active || p.LastWrite.IsZero() {
		return "unknown"
	}
	age := now.Sub(p.LastWrite)
	if age < 0 || age > 30*time.Second {
		return "unknown"
	}
	if addr, err := netip.ParseAddrPort(p.CurAddr); err == nil && addr.IsValid() {
		return "direct"
	}
	if p.PeerRelay != "" {
		return "peer_relay"
	}
	if p.CurAddr == "" && p.Relay != "" {
		return "derp"
	}
	return "unknown"
}

// v0.7.0 assigns ULA /48 + the first 80 node-key bits to netstack peers.
// Status lacks TailscaleIPs in this revision. This version-bound conversion
// matches the accepted socket's virtual IP without using private library state.
// Ambiguous prefix collisions are rejected by Path rather than guessed.
func tunnelIP(k key.NodePublic) netip.Addr {
	a := [16]byte{0xfd, 0x7a, 0x11, 0x5c, 0xa1, 0xe0}
	raw := k.Raw32() //nolint:staticcheck // pinned upstream address representation
	copy(a[6:], raw[:10])
	return netip.AddrFrom16(a)
}
