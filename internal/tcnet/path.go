package tcnet

import (
	"context"
	"net"
	"net/netip"
	"time"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tstime/mono"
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

// ProbePath classifies an active session for a bounded path check.
// Incoming sessions read a fresh Server.Status snapshot;
// outgoing sessions issue one bounded Client.DiscoPing and reduce the result to
// a finite category before leaving tcnet so raw endpoints and regions never leak.
func (t *Transport) ProbePath(ctx context.Context, conn net.Conn, outgoing bool) string {
	if !outgoing {
		path := t.Path(conn, false)
		if path == "derp" {
			t.advertiseServerEndpoints()
		}
		return path
	}
	cc, ok := conn.(*clientConn)
	if !ok || cc == nil || cc.client == nil {
		return "unknown"
	}
	res, err := cc.client.DiscoPing(ctx)
	if err != nil || res == nil || res.Err != "" {
		return "unknown"
	}
	if addr, err := netip.ParseAddrPort(res.Endpoint); err == nil && addr.IsValid() {
		return "direct"
	}
	if res.PeerRelay != "" {
		return "peer_relay"
	}
	if res.DERPRegionID != 0 || res.DERPRegionCode != "" {
		return "derp"
	}
	return "unknown"
}

func (t *Transport) advertiseServerEndpoints() {
	t.statusMu.Lock()
	ready := t.statusReady && !t.statusClosed && t.srv != nil
	srv := t.srv
	t.statusMu.Unlock()
	if ready {
		srv.AdvertiseEndpoints()
	}
}

// PathSnapshot reads server status once per collection, then retains only a
// private virtual-IP/category mapping for incoming sessions; outgoing sessions
// read their own single-peer client status in memory. Full status, node keys
// and raw endpoints never leave this function or enter the observer. Prefix
// collisions remain unknown.
func (t *Transport) PathSnapshot() func(net.Conn, bool) string {
	return t.pathSnapshot(classifyPeerStatus)
}

// SendPathEvidence keeps the reason for an unknown path on the same passive
// snapshot used for routing. Only finite categories leave the transport.
func (t *Transport) SendPathEvidence(conn net.Conn, outgoing bool) string {
	if outgoing {
		return clientEvidence(conn, peerEvidence)
	}
	return t.pathSnapshot(peerEvidence)(conn, false)
}

func (t *Transport) pathSnapshot(classify func(*ipnstate.PeerStatus, time.Time) string) func(net.Conn, bool) string {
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
	now := peerStatusNow()
	paths := make(map[netip.Addr]string, len(status.Peer))
	for node, p := range status.Peer {
		ip := tunnelIP(node)
		if _, duplicate := paths[ip]; duplicate {
			paths[ip] = "unknown"
			continue
		}
		paths[ip] = classify(p, now)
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
	return clientEvidence(conn, classifyPeerStatus)
}

func clientEvidence(conn net.Conn, classify func(*ipnstate.PeerStatus, time.Time) string) string {
	cc, ok := conn.(*clientConn)
	if !ok || cc == nil || cc.client == nil {
		return "unknown"
	}
	status := cc.client.Status()
	if status == nil || len(status.Peer) != 1 {
		return "unknown"
	}
	now := peerStatusNow()
	for _, p := range status.Peer {
		return classify(p, now)
	}
	return "unknown"
}

// Magicsock exports LastWrite as lastSendExt.WallTime(). Its process-wide
// conversion can drift from the system clock across device sleep. Compare
// both timestamps on the same scale, including after an Engine restart.
func peerStatusNow() time.Time { return mono.Now().WallTime() }

func classifyPeerStatus(p *ipnstate.PeerStatus, now time.Time) string {
	switch evidence := peerEvidence(p, now); evidence {
	case "inactive", "no_write", "stale":
		return "unknown"
	default:
		return evidence
	}
}

func peerEvidence(p *ipnstate.PeerStatus, now time.Time) string {
	switch {
	case p == nil:
		return "unknown"
	case p.LastWrite.IsZero():
		return "no_write"
	case now.Before(p.LastWrite):
		return "unknown"
	case now.Sub(p.LastWrite) > 30*time.Second:
		return "stale"
	case !p.Active:
		return "inactive"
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
