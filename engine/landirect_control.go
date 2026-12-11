package engine

import (
	"context"
	"encoding/json"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
)

const (
	lanControlLifetime = 24 * time.Hour
	lanControlLimit    = 16
)

type lanEndpointBridge interface {
	SetLANEndpointHandler(func(string, string, uint64, wire.LANEndpoint), func(string, string))
	SendLANEndpoint(context.Context, string, string, wire.LANEndpoint) error
}

type lanCandidate struct {
	wire.LANEndpoint
	revision  uint64
	bindingID string
}

type lanControlRuntime struct {
	endpoint *landirect.ControlEndpoint
	timer    *time.Timer
	ctx      context.Context
	cancel   context.CancelFunc
	wake     chan struct{}
	pending  map[string]string
	received map[string]lanIntroduction
}

type lanIntroduction struct {
	session   string
	candidate lanCandidate
}

type lanLocalConnection struct {
	peer      string
	candidate lanCandidate
	raw       net.Conn
	wire      *wire.Conn
	ctx       context.Context
	cancel    context.CancelFunc
	write     chan struct{}
	closeOnce sync.Once
	clipFiles bool // protected by lanCoordinator.mu
	incoming  bool // protected by lanCoordinator.mu
}

func (c *lanLocalConnection) close() {
	c.closeOnce.Do(func() {
		c.cancel()
		_ = c.raw.Close()
	})
}

func (c *lanLocalConnection) send(ctx context.Context, frame any) error {
	select {
	case c.write <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-c.ctx.Done():
		return landirect.ErrUnreachable
	}
	defer func() { <-c.write }()
	if c.ctx.Err() != nil {
		return landirect.ErrUnreachable
	}
	return c.writeFrame(ctx, frame)
}

func (c *lanLocalConnection) writeFrame(ctx context.Context, frame any) error {
	deadline, _ := ctx.Deadline()
	_ = c.raw.SetWriteDeadline(deadline)
	stop := context.AfterFunc(ctx, c.close)
	defer stop()
	if err := c.wire.WriteJSON(frame); err != nil {
		c.close()
		return landirect.ErrUnreachable
	}
	_ = c.raw.SetWriteDeadline(time.Time{})
	return nil
}

// reconcileLAN holds the same lock order as settings changes. Interface
// comparison ignores changes to paths that cannot serve a LAN connection.
func (e *Engine) reconcileLAN(networkChanged bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, b := range e.pluginRegistry.peerBackends {
		l := b.lan
		if l == nil || l.endpoints == nil {
			continue
		}
		enabled := e.lifecycle.life == LifecycleRunning && e.lifecycle.netUp && e.settings.value.Sync.Enabled && e.settings.value.Sync.LanDirect.Enabled
		l.mu.Lock()
		rt := l.local
		if rt != nil {
			switch {
			case !enabled || networkChanged && rt.endpoint.InterfacesChanged():
				l.stopControlLocked(true)
			case !time.Now().Before(rt.endpoint.Expires()):
				l.stopControlLocked(false)
			}
		}
		if enabled && l.local == nil {
			l.startControlLocked()
		}
		l.mu.Unlock()
	}
}

func (l *lanCoordinator) startControlLocked() {
	endpoint, err := landirect.NewControlEndpoint()
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	rt := &lanControlRuntime{endpoint: endpoint, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), pending: make(map[string]string), received: make(map[string]lanIntroduction)}
	l.local = rt
	rt.timer = time.AfterFunc(time.Until(endpoint.Expires()), func() {
		l.b.e.reconcileLAN(false)
	})
	endpoint.Serve(func(pin string) bool {
		_, _, ok := l.candidateForPin(rt, pin)
		return ok
	}, func(raw net.Conn, pin string) {
		peer, candidate, ok := l.candidateForPin(rt, pin)
		if !ok || !l.b.e.startPeerWork() {
			return
		}
		defer l.b.e.lifecycle.opWG.Done()
		conn := l.attachLocal(rt, peer, candidate, raw, true)
		if conn == nil {
			return
		}
		l.readLocal(conn, true)
	})
	l.b.e.lifecycle.opWG.Go(func() {
		for {
			select {
			case <-rt.ctx.Done():
				return
			case <-rt.wake:
				l.flushAnnouncements(rt)
			}
		}
	})
	// Existing Tailcat connections can survive a settings change or key
	// rotation. Send the replacement announcement on the same connection.
	l.b.e.lifecycle.opWG.Go(func() {
		for _, s := range l.b.liveTargets() {
			l.announceOn(rt, s.peerID, s.conn)
		}
	})
}

func (l *lanCoordinator) stopControlLocked(clearCandidates bool) {
	if rt := l.local; rt != nil {
		rt.timer.Stop()
		rt.cancel()
		_ = rt.endpoint.Close()
		l.local = nil
	}
	if clearCandidates {
		clear(l.candidates)
	}
	for c := range l.localConnections {
		c.close()
	}
}

func (l *lanCoordinator) announceOn(rt *lanControlRuntime, peer, session string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.local == nil || (rt != nil && l.local != rt) {
		return
	}
	rt = l.local
	rt.pending[peer] = session
	select {
	case rt.wake <- struct{}{}:
	default:
	}
}

func (l *lanCoordinator) flushAnnouncements(rt *lanControlRuntime) {
	l.mu.Lock()
	pending, received := rt.pending, rt.received
	rt.pending = make(map[string]string)
	rt.received = make(map[string]lanIntroduction)
	l.mu.Unlock()
	for peer, intro := range received {
		l.storeEndpoint(rt, peer, intro)
	}
	frame := wire.LANEndpoint{Addrs: rt.endpoint.Addrs(), CertFP: rt.endpoint.Fingerprint(), ExpiresAtMS: rt.endpoint.Expires().UnixMilli()}
	for peer, session := range pending {
		if rt.ctx.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(rt.ctx, 3*time.Second)
		_ = l.endpoints.SendLANEndpoint(ctx, peer, session, frame)
		cancel()
	}
}

func (l *lanCoordinator) receiveEndpoint(peer, session string, revision uint64, frame wire.LANEndpoint) {
	now := time.Now()
	if frame.ExpiresAtMS <= now.UnixMilli() || frame.ExpiresAtMS > now.Add(lanControlLifetime+lanClockSkew).UnixMilli() {
		return
	}
	l.b.authority.mu.Lock()
	s := l.b.authority.sessions[session]
	var bindingID string
	if s != nil && s.peerID == peer && s.trustRev == revision {
		bindingID = s.bindingID
	}
	l.b.authority.mu.Unlock()
	if bindingID == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	rt := l.local
	if rt == nil {
		return
	}
	if current, ok := l.bridge.LANDirectSession(peer); !ok || current != session {
		return
	}
	rt.received[peer] = lanIntroduction{session: session, candidate: lanCandidate{LANEndpoint: frame, revision: revision, bindingID: bindingID}}
	select {
	case rt.wake <- struct{}{}:
	default:
	}
}

func (l *lanCoordinator) storeEndpoint(rt *lanControlRuntime, peer string, intro lanIntroduction) {
	candidate := intro.candidate
	l.mu.Lock()
	old := l.candidates[peer]
	newer, pending := rt.received[peer]
	changed := l.local == rt && (!pending || newer.session == intro.session) && l.candidateAuthorized(peer, candidate) &&
		(!old.sameCredential(candidate) || old.ExpiresAtMS != candidate.ExpiresAtMS || !slices.Equal(old.Addrs, candidate.Addrs))
	if changed {
		l.candidates[peer] = candidate
		for c := range l.localConnections {
			if c.peer == peer && !c.candidate.sameCredential(candidate) {
				c.close()
			}
		}
	}
	l.mu.Unlock()
	// Reply once when a peer rotates its credential or starts a new runtime.
	// A repeated announcement has no effect.
	if changed {
		l.announceOn(rt, peer, intro.session)
	}
}

func (l *lanCoordinator) candidateAuthorized(peer string, candidate lanCandidate) bool {
	binding, rev, ok := l.b.trustedBinding(peer)
	return ok && binding.SyncEnabled && binding.ID == candidate.bindingID && rev == candidate.revision && candidate.ExpiresAtMS > time.Now().UnixMilli()
}

func (c lanCandidate) sameCredential(other lanCandidate) bool {
	return c.CertFP == other.CertFP && c.revision == other.revision && c.bindingID == other.bindingID
}

func (l *lanCoordinator) candidateForPin(rt *lanControlRuntime, pin string) (string, lanCandidate, bool) {
	l.mu.Lock()
	if l.local != rt {
		l.mu.Unlock()
		return "", lanCandidate{}, false
	}
	var peer string
	var candidate lanCandidate
	for id, entry := range l.candidates {
		if entry.CertFP == pin {
			if peer != "" {
				l.mu.Unlock()
				return "", lanCandidate{}, false
			}
			peer, candidate = id, entry
		}
	}
	l.mu.Unlock()
	return peer, candidate, peer != "" && l.candidateAuthorized(peer, candidate)
}

func (l *lanCoordinator) attachLocal(rt *lanControlRuntime, peer string, candidate lanCandidate, raw net.Conn, incoming bool) *lanLocalConnection {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur := l.candidates[peer]
	if l.local != rt || !cur.sameCredential(candidate) || len(l.localConnections) >= lanControlLimit {
		_ = raw.Close()
		return nil
	}
	ctx, cancel := context.WithDeadline(rt.ctx, time.UnixMilli(candidate.ExpiresAtMS))
	var stream *wire.Conn
	if l.clips != nil {
		raw, stream = l.clips.NewLANWireStream(raw)
	} else {
		stream = wire.NewConn(raw)
	}
	c := &lanLocalConnection{peer: peer, candidate: candidate, raw: raw, wire: stream, ctx: ctx, cancel: cancel, write: make(chan struct{}, 1), incoming: incoming}
	context.AfterFunc(ctx, c.close)
	l.localConnections[c] = struct{}{}
	return c
}

func (l *lanCoordinator) releaseLocal(c *lanLocalConnection) {
	c.close()
	l.mu.Lock()
	delete(l.localConnections, c)
	l.mu.Unlock()
}

func (l *lanCoordinator) dialLocal(ctx context.Context, peer string) *lanLocalConnection {
	l.mu.Lock()
	rt, candidate := l.local, l.candidates[peer]
	l.mu.Unlock()
	if rt == nil || candidate.CertFP == "" || !l.candidateAuthorized(peer, candidate) {
		return nil
	}
	raw, err := rt.endpoint.Dial(ctx, candidate.Addrs, candidate.CertFP)
	if err != nil {
		return nil
	}
	return l.attachLocal(rt, peer, candidate, raw, false)
}

func (l *lanCoordinator) readLocal(c *lanLocalConnection, incoming bool) {
	defer l.releaseLocal(c)
	if incoming {
		_ = c.raw.SetReadDeadline(time.Now().Add(lanOfferTimeout))
	}
	first := incoming
	for {
		kind, raw, err := c.wire.ReadRaw()
		if err != nil || c.ctx.Err() != nil || !l.candidateAuthorized(c.peer, c.candidate) {
			return
		}
		_ = c.raw.SetReadDeadline(time.Time{})
		if first {
			switch kind {
			case "clip":
				l.receiveClip(c, raw)
				return
			case wire.LANClipResultQueryType:
				l.replyClipResult(c, raw)
				return
			}
		}
		if !wire.IsLANControlType(kind) || len(raw) > wire.MaxLANControl {
			return
		}
		var msg wire.LANControl
		if json.Unmarshal(raw, &msg) != nil || !msg.Valid() {
			return
		}
		key := lanKey{peer: c.peer, local: c, transfer: msg.TransferID}
		if first {
			first = false
			if msg.T != wire.LANOffer && msg.T != wire.LANResultQuery {
				return
			}
		} else if msg.T == wire.LANOffer || msg.T == wire.LANResultQuery {
			return
		}
		if msg.T == wire.LANResultQuery {
			if incoming {
				l.replyFileResult(c.ctx, key)
			}
			return
		}
		l.handleFrame(key, msg)
	}
}

func validFileReceipt(raw []byte, transfer string) bool {
	var msg wire.LANControl
	return len(raw) <= wire.MaxLANControl && json.Unmarshal(raw, &msg) == nil && msg.Valid() && msg.T == wire.LANComplete && msg.TransferID == transfer
}

func (l *lanCoordinator) candidatePeers() []string {
	l.mu.Lock()
	var peers []string
	for peer, candidate := range l.candidates {
		if candidate.ExpiresAtMS > time.Now().UnixMilli() {
			peers = append(peers, peer)
		}
	}
	l.mu.Unlock()
	return peers
}
