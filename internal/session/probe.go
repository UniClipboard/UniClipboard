package session

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/syncdiag"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	defaultProbeTimeout = 4 * time.Second
	discoProbeTimeout   = 3 * time.Second
	sendProbeIdle       = 5 * time.Second
	sendProbeBudget     = time.Second
	// recentActivityWindow matches the bulk body idle timeout: a probe must not
	// kill a transfer before the body deadline itself would.
	recentActivityWindow  = bodyIdleTimeout
	connectingGraceWindow = 35 * time.Second
	maxConnectingAttempts = 2
	maxProbeConcurrency   = 8
	maxPingIDBytes        = 64
	largeFileDirectBytes  = 64 << 20
	largeFileDirectWait   = 4 * time.Second
)

type dialStatus struct {
	owner             *dialer
	inFlight          bool
	attempts          int
	activeUntil       time.Time
	visibleConnecting bool
}

// dialConnectingLocked reports whether a disconnected peer should be displayed
// as "connecting". Only initial startup, unexpected session drops, and explicit
// manual refreshes open a visible connecting window; background retries and
// network-change resets preserve an already-settled disconnected state.
func (b *Backend) dialConnectingLocked(peerID string, now time.Time) bool {
	if b.run == nil || b.connectedLocked(peerID) {
		return false
	}
	ds := b.dialing[peerID]
	return ds.visibleConnecting && ds.attempts < maxConnectingAttempts && now.Before(ds.activeUntil)
}

type peerLinkCache struct {
	path          string
	latencyMs     int64
	lastCheckedMs int64
}

func (b *Backend) probeBudget() time.Duration {
	if b.cfg.ProbeTimeout > 0 {
		return b.cfg.ProbeTimeout
	}
	return defaultProbeTimeout
}

func (b *Backend) notifyLinkChanged(peerID string) {
	b.mu.Lock()
	cb := b.onLinkChange
	b.mu.Unlock()
	if cb == nil || peerID == "" {
		return
	}
	defer func() { _ = recover() }()
	cb(peerID)
}

// SetLinkStatusChanged registers an optional in-process callback invoked when a
// peer's non-session link state (such as connecting/probed metadata) changes.
func (b *Backend) SetLinkStatusChanged(fn func(peerID string)) {
	b.mu.Lock()
	b.onLinkChange = fn
	b.mu.Unlock()
}

// SetPeerPongHandler registers an in-process callback for matched probe replies.
func (b *Backend) SetPeerPongHandler(fn func(peerID, connID string)) {
	b.mu.Lock()
	b.onPeerPong = fn
	b.mu.Unlock()
}

// CheckSendSession checks an idle session before a queued send starts.
func (b *Backend) CheckSendSession(ctx context.Context, peerID, connID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// A send triggered by the connected event can run before that session is
	// published here. Let normal dispatch wait for publication in that case.
	if !b.publication.TryRLock() {
		return nil
	}
	b.mu.Lock()
	s := b.sessions[peerID]
	b.mu.Unlock()
	b.publication.RUnlock()
	if s == nil || s.connID != connID || s.isDone() {
		return net.ErrClosed
	}
	if s.probeProtectedSince(time.Now().Add(-sendProbeIdle)) {
		return nil
	}
	_, err := s.probe(ctx, sendProbeBudget)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		b.mu.Lock()
		current := b.sessions[peerID] == s
		b.mu.Unlock()
		if current && !s.isDone() {
			return nil
		}
		return net.ErrClosed
	}
	if errors.Is(err, net.ErrClosed) {
		return net.ErrClosed
	}
	if reason(err) == "timeout" {
		return context.DeadlineExceeded
	}
	return rpc.NewError(rpc.CodeUnavailable)
}

func (s *session) acquireWrite(ctx context.Context) bool {
	if s.wlock == nil {
		return !s.isDone() && ctx.Err() == nil
	}
	select {
	case s.wlock <- struct{}{}:
		return true
	case <-s.done:
		return false
	case <-ctx.Done():
		return false
	}
}

func (s *session) releaseWrite() {
	if s.wlock != nil {
		<-s.wlock
	}
}

func (s *session) markRx() {
	s.lastRxUnixNs.Store(time.Now().UnixNano())
}

func (s *session) markTx() {
	s.lastTxUnixNs.Store(time.Now().UnixNano())
}

func (s *session) hasRecentBodyProgress(window time.Duration) bool {
	cutoff := time.Now().Add(-window).UnixNano()
	return (s.readingBody.Load() && s.lastRxUnixNs.Load() >= cutoff) ||
		(s.bodyActive.Load() && s.lastTxUnixNs.Load() >= cutoff)
}

func (s *session) hasRxSince(since time.Time) bool {
	return s.lastRxUnixNs.Load() >= since.UnixNano()
}

func (s *session) probeProtectedSince(since time.Time) bool {
	return s.hasRxSince(since) || s.hasRecentBodyProgress(recentActivityWindow) || s.sendInFlight.Load() > 0
}

// prepareSend checks an idle or network-invalidated authenticated session
// before obtaining a content grant. A stale session can then be replaced
// before any clip is written.
func (s *session) prepareSend(ctx context.Context) error {
	cutoff := max(time.Now().Add(-recentActivityWindow).UnixNano(), s.sendProbeAfter.Load())
	if s.peerRuntimeGeneration != 0 && s.lastRxUnixNs.Load() < cutoff {
		if _, err := s.ping(ctx); err != nil {
			if ctx.Err() != nil {
				return rpc.NewError(rpc.CodeCancelled)
			}
			return rpc.NewError(rpc.CodeUnavailable)
		}
	}
	if ctx.Err() != nil {
		return rpc.NewError(rpc.CodeCancelled)
	}
	if s.isDone() {
		return rpc.NewError(rpc.CodeNotFound)
	}
	return nil
}

func (s *session) logProbeOutcome(phase, direction string, start time.Time, err error) {
	why := reason(err)
	result := "succeeded"
	switch {
	case errors.Is(err, net.ErrClosed):
		result = "closed"
	case why == "cancellation":
		result = "cancelled"
	case err != nil:
		result = "failed"
	}
	s.b.logConnection(phase, direction, result, why, time.Since(start))
}

func (s *session) handlePing(raw []byte) {
	var msg wire.Ping
	if err := json.Unmarshal(raw, &msg); err != nil || msg.ID == "" || len(msg.ID) > maxPingIDBytes {
		return
	}
	start := time.Now()
	s.b.logConnection("probe_ping_receive", "incoming", "succeeded", "unknown", 0)
	// At most one pong write queued per session to avoid goroutine build-up.
	select {
	case s.pongSem <- struct{}{}:
	default:
		s.b.logConnection("probe_pong_send", "outgoing", "superseded", "unknown", 0)
		return
	}
	s.pongWG.Add(1)
	go func(id string) {
		defer s.pongWG.Done()
		defer func() { <-s.pongSem }()
		ctx, cancel := context.WithTimeout(s.r.ctx, eventTimeout)
		defer cancel()
		if !s.acquireWrite(ctx) {
			err := ctx.Err()
			if err == nil {
				err = net.ErrClosed
			}
			s.logProbeOutcome("probe_pong_send", "outgoing", start, err)
			return
		}
		_ = s.conn.SetWriteDeadline(time.Now().Add(eventTimeout))
		err := s.w.WriteJSON(wire.Pong{T: "pong", ID: id})
		_ = s.conn.SetWriteDeadline(time.Time{})
		if err != nil {
			s.closeWith(reason(err))
		} else {
			s.markTx()
		}
		s.releaseWrite()
		s.logProbeOutcome("probe_pong_send", "outgoing", start, err)
	}(msg.ID)
}

func (s *session) handlePong(raw []byte) {
	var msg wire.Pong
	if err := json.Unmarshal(raw, &msg); err != nil || msg.ID == "" || len(msg.ID) > maxPingIDBytes {
		return
	}
	s.probeMu.Lock()
	ch := s.probes[msg.ID]
	if ch != nil {
		delete(s.probes, msg.ID)
	}
	s.probeMu.Unlock()
	result := "succeeded"
	if ch == nil {
		result = "rejected"
	} else {
		s.b.mu.Lock()
		cb := s.b.onPeerPong
		s.b.mu.Unlock()
		if cb != nil {
			cb(s.peerID, s.connID)
		}
		close(ch)
	}
	s.b.logConnection("probe_pong_receive", "incoming", result, "unknown", 0)
}

// ping verifies that the remote peer responds over this authenticated session.
// If the probe times out or fails on an idle connection, the stale session is
// closed immediately so the dialer can establish a fresh one. Active bulk body
// transfers with recent I/O progress are never falsely closed by a probe.
func (s *session) ping(ctx context.Context) (time.Duration, error) {
	return s.probe(ctx, 0)
}

func (s *session) probe(ctx context.Context, totalBudget time.Duration) (time.Duration, error) {
	if s.isDone() {
		return 0, net.ErrClosed
	}
	budget := s.b.probeBudget()
	probeStart := time.Now()
	// Background probes give each phase its own budget. Send-time probes
	// share one deadline across the writer slot, write and pong wait.
	phaseDeadline := func() time.Time {
		if totalBudget > 0 {
			return probeStart.Add(totalBudget)
		}
		return time.Now().Add(budget)
	}
	wctx, wcancel := context.WithDeadline(ctx, phaseDeadline())
	defer wcancel()

	locked := s.acquireWrite(wctx)
	if locked && (wctx.Err() != nil || s.isDone()) {
		s.releaseWrite()
		locked = false
	}
	if !locked {
		if s.isDone() {
			s.logProbeOutcome("probe_ping_send", "outgoing", probeStart, net.ErrClosed)
			return 0, net.ErrClosed
		}
		if err := ctx.Err(); err != nil {
			s.b.logConnection("probe_ping_send", "outgoing", "cancelled", reason(err), time.Since(probeStart))
			return 0, err
		}
		if s.probeProtectedSince(probeStart) {
			s.b.mu.Lock()
			cached := s.link
			s.b.mu.Unlock()
			s.b.logConnection("probe_ping_send", "outgoing", "superseded", "timeout", time.Since(probeStart))
			return time.Duration(cached.latencyMs) * time.Millisecond, nil
		}
		s.logProbeOutcome("probe_ping_send", "outgoing", probeStart, context.DeadlineExceeded)
		s.closeWith("timeout")
		return 0, context.DeadlineExceeded
	}

	id := randHex(8)
	ch := make(chan struct{})
	s.probeMu.Lock()
	if s.probes == nil {
		s.probes = map[string]chan struct{}{}
	}
	s.probes[id] = ch
	s.probeMu.Unlock()
	defer func() {
		s.probeMu.Lock()
		delete(s.probes, id)
		s.probeMu.Unlock()
	}()

	start := time.Now()
	err := s.conn.SetWriteDeadline(phaseDeadline())
	if err == nil {
		err = s.w.WriteJSON(wire.Ping{T: "ping", ID: id})
	}
	_ = s.conn.SetWriteDeadline(time.Time{})
	s.releaseWrite()
	if err != nil {
		s.logProbeOutcome("probe_ping_send", "outgoing", probeStart, err)
		if !s.isDone() {
			s.closeWith(reason(err))
		}
		return 0, err
	}
	s.markTx()
	s.logProbeOutcome("probe_ping_send", "outgoing", probeStart, nil)

	pctx, cancel := context.WithDeadline(ctx, phaseDeadline())
	defer cancel()
	select {
	case <-ch:
		return time.Since(start), nil
	case <-s.done:
		s.logProbeOutcome("probe_pong_wait", "incoming", start, net.ErrClosed)
		return 0, net.ErrClosed
	case <-ctx.Done():
		err := ctx.Err()
		s.b.logConnection("probe_pong_wait", "incoming", "cancelled", reason(err), time.Since(start))
		return 0, err
	case <-pctx.Done():
		if err := ctx.Err(); err != nil {
			s.b.logConnection("probe_pong_wait", "incoming", "cancelled", reason(err), time.Since(start))
			return 0, err
		}
		// A large incoming body may delay the peer's pong frame; if inbound
		// traffic progressed during the wait, the session is demonstrably alive.
		// A clip still awaiting its receipt is bounded by the ack timeout, and
		// the peer may be busy ingesting it, so the probe leaves it alone.
		if s.probeProtectedSince(probeStart) {
			s.b.mu.Lock()
			cached := s.link
			s.b.mu.Unlock()
			s.b.logConnection("probe_pong_wait", "incoming", "superseded", "timeout", time.Since(start))
			return time.Duration(cached.latencyMs) * time.Millisecond, nil
		}
		s.logProbeOutcome("probe_pong_wait", "incoming", start, context.DeadlineExceeded)
		s.closeWith("timeout")
		return 0, context.DeadlineExceeded
	}
}

func (b *Backend) classifyPath(ctx context.Context, s *session, active bool) string {
	if active {
		if prober, ok := b.cfg.Transport.(interface {
			ProbePath(context.Context, net.Conn, bool) string
		}); ok {
			dctx, cancel := context.WithTimeout(ctx, discoProbeTimeout)
			defer cancel()
			select {
			case b.pathProbeSlots <- struct{}{}:
				defer func() { <-b.pathProbeSlots }()
			case <-dctx.Done():
				return rpc.LinkPathUnknown
			case <-s.done:
				return rpc.LinkPathUnknown
			}
			if s.isDone() {
				return rpc.LinkPathUnknown
			}
			path := safeProbePath(prober, dctx, s.conn, s.outgoing)
			if rpc.ValidLinkPath(path) {
				return path
			}
			return rpc.LinkPathUnknown
		}
	}
	if tr, ok := b.cfg.Transport.(interface{ Path(net.Conn, bool) string }); ok {
		path := safePath(tr, s.conn, s.outgoing)
		if rpc.ValidLinkPath(path) {
			return path
		}
	}
	return rpc.LinkPathUnknown
}

func safeProbePath(tr interface {
	ProbePath(context.Context, net.Conn, bool) string
}, ctx context.Context, c net.Conn, out bool) (path string) {
	path = rpc.LinkPathUnknown
	defer func() { _ = recover() }()
	return tr.ProbePath(ctx, c, out)
}

// probeAndHeal warms up a live session after sleep/wake or network change and
// tears it down quickly if the underlying tunnel/socket is half-open.
func (b *Backend) probeAndHeal(s *session) {
	if s == nil || s.isDone() {
		return
	}
	ctx := s.r.ctx
	rtt, err := s.ping(ctx)
	if err != nil {
		return
	}
	path := b.classifyPath(ctx, s, true)
	nowMs := time.Now().UnixMilli()
	rttMs := max(rtt.Milliseconds(), int64(0))
	if rtt > 0 && rttMs == 0 {
		rttMs = 1
	}
	b.mu.Lock()
	if b.sessions[s.peerID] == s && !s.isDone() {
		if path != "" && path != rpc.LinkPathUnknown {
			s.link.path = path
		}
		s.link.latencyMs = rttMs
		s.link.lastCheckedMs = nowMs
	}
	b.mu.Unlock()
	b.notifyLinkChanged(s.peerID)
}

// probeDirectAfterConnect gives a newly published tunnel a short, bounded
// chance to leave DERP. A passive direct path needs no active probe; otherwise
// the outgoing tailcat side sends DiscoPing and the incoming side advertises
// its endpoints. The session remains usable throughout these checks.
func (b *Backend) probeDirectAfterConnect(s *session) {
	for _, pause := range [...]time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
		timer := time.NewTimer(pause)
		select {
		case <-timer.C:
		case <-s.done:
			timer.Stop()
			return
		case <-s.r.ctx.Done():
			timer.Stop()
			return
		}
		b.mu.Lock()
		current := b.sessions[s.peerID] == s && !s.isDone()
		b.mu.Unlock()
		if !current {
			return
		}
		started := time.Now()
		path := b.classifyPath(s.r.ctx, s, false)
		if path != rpc.LinkPathDirect {
			path = b.classifyPath(s.r.ctx, s, true)
		}
		b.mu.Lock()
		current = b.sessions[s.peerID] == s && !s.isDone()
		if current {
			if path != rpc.LinkPathUnknown {
				s.link.path = path
			}
			s.link.lastCheckedMs = time.Now().UnixMilli()
		}
		b.mu.Unlock()
		if !current {
			return
		}
		result := "succeeded"
		if path == rpc.LinkPathUnknown {
			result = "failed"
		}
		syncdiag.LogConnection(b.cfg.Observer, syncdiag.Record{
			Phase: "direct_probe", Direction: connectionDirection(s.outgoing),
			Result: result, Reason: "unknown", Duration: time.Since(started), Path: path,
		})
		b.notifyLinkChanged(s.peerID)
		if path == rpc.LinkPathDirect {
			return
		}
	}
}

// preferDirectForLargeFile uses at most one active transport probe and a short
// wait before a large P2P body starts. DERP remains a valid path when the
// deadline expires; the current path is published for the send UI.
func (b *Backend) preferDirectForLargeFile(ctx context.Context, s *session, parts []rpc.ClipPart) error {
	if !hasLargeFileForDirect(parts) {
		return nil
	}
	if _, ok := b.cfg.Transport.(interface {
		ProbePath(context.Context, net.Conn, bool) string
	}); !ok {
		return nil
	}
	started := time.Now()
	waitCtx, cancel := context.WithTimeout(ctx, largeFileDirectWait)
	path := b.classifyPath(waitCtx, s, true)
	if path != rpc.LinkPathDirect {
		timer := time.NewTimer(time.Until(started.Add(largeFileDirectWait)))
		select {
		case <-timer.C:
		case <-s.done:
			timer.Stop()
			cancel()
			return rpc.NewError(rpc.CodeUnavailable)
		case <-ctx.Done():
			timer.Stop()
			cancel()
			return rpc.NewError(rpc.CodeCancelled)
		}
		path = b.classifyPath(ctx, s, false)
	}
	cancel()
	if ctx.Err() != nil {
		return rpc.NewError(rpc.CodeCancelled)
	}
	b.mu.Lock()
	current := b.sessions[s.peerID] == s && !s.isDone()
	if current {
		s.link.path = path
		s.link.lastCheckedMs = time.Now().UnixMilli()
	}
	b.mu.Unlock()
	if !current {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	syncdiag.LogConnection(b.cfg.Observer, syncdiag.Record{
		Phase: "direct_wait", Direction: connectionDirection(s.outgoing),
		Result: "succeeded", Reason: "unknown", Duration: time.Since(started), Path: path,
	})
	b.notifyLinkChanged(s.peerID)
	return nil
}

func hasLargeFileForDirect(parts []rpc.ClipPart) bool {
	for _, p := range parts {
		if p.Kind == "file" && p.Size >= largeFileDirectBytes {
			return true
		}
	}
	return false
}

// ProbePeers explicitly checks the requested peers (or all configured peers
// when peerIDs is empty). Live sessions get an application-layer ping/pong plus
// active transport path classification (including outgoing DiscoPing for tailcat).
// Disconnected peers immediately reset dial backoff and start reconnecting.
func (b *Backend) ProbePeers(ctx context.Context, peerIDs []string) ([]rpc.PeerLinkStatus, error) {
	b.mu.Lock()
	r := b.run
	peers := append([]rpc.StatePeer(nil), b.st.Peers...)
	b.mu.Unlock()
	if r == nil {
		return nil, rpc.NewError(rpc.CodeUnavailable)
	}

	want := make(map[string]bool, len(peerIDs))
	for _, id := range peerIDs {
		if id != "" {
			want[id] = true
		}
	}
	targets := make([]string, 0, len(peers))
	for _, p := range peers {
		if len(want) == 0 || want[p.ID] {
			targets = append(targets, p.ID)
		}
	}
	if len(targets) == 0 {
		return nil, nil
	}

	sem := make(chan struct{}, maxProbeConcurrency)
	results := make([]rpc.PeerLinkStatus, len(targets))
	var wg sync.WaitGroup
	for i, peerID := range targets {
		i, peerID := i, peerID
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[i] = b.peerStatus(peerID)
				return
			}
			results[i] = b.probeOnePeer(ctx, peerID)
		}()
	}
	wg.Wait()
	return results, nil
}

func (b *Backend) probeOnePeer(ctx context.Context, peerID string) rpc.PeerLinkStatus {
	start := time.Now()
	b.mu.Lock()
	s := b.sessions[peerID]
	b.mu.Unlock()

	nowMs := time.Now().UnixMilli()
	if s != nil && !s.isDone() {
		rtt, err := s.ping(ctx)
		if err == nil {
			path := b.classifyPath(ctx, s, true)
			rttMs := max(rtt.Milliseconds(), int64(0))
			if rtt > 0 && rttMs == 0 {
				rttMs = 1
			}
			b.mu.Lock()
			if b.sessions[peerID] == s && !s.isDone() {
				s.link = peerLinkCache{
					path:          path,
					latencyMs:     rttMs,
					lastCheckedMs: nowMs,
				}
			}
			b.mu.Unlock()
			syncdiag.LogConnection(b.cfg.Observer, syncdiag.Record{
				Phase: "manual_check", Direction: connectionDirection(s.outgoing), Result: "succeeded",
				Reason: "unknown", Duration: time.Since(start), Path: path,
			})
			b.notifyLinkChanged(peerID)
			return rpc.PeerLinkStatus{
				PeerID:        peerID,
				State:         rpc.LinkStateConnected,
				Path:          path,
				LatencyMs:     rttMs,
				LastCheckedMs: nowMs,
			}
		}
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			b.logConnection("manual_check", connectionDirection(s.outgoing), "cancelled", "cancellation", time.Since(start))
			return b.peerStatus(peerID)
		}
		b.logConnection("manual_check", connectionDirection(s.outgoing), "failed", reason(err), time.Since(start))
	}

	// Peer is disconnected or its stale session just closed: reset backoff and dial now.
	b.resetDialAndKick(peerID, nowMs)
	st := b.peerStatus(peerID)
	st.LastCheckedMs = nowMs
	return st
}

func (b *Backend) resetDialAndKick(peerID string, checkedMs int64) {
	b.mu.Lock()
	if b.run != nil {
		ds := b.dialing[peerID]
		ds.owner = nil
		ds.inFlight = false
		ds.attempts = 0
		ds.activeUntil = time.Now().Add(connectingGraceWindow)
		ds.visibleConnecting = true
		b.dialing[peerID] = ds
		if checkedMs > 0 {
			b.lastChecked[peerID] = checkedMs
		}
		if d := b.dialers[peerID]; d != nil {
			// Resetting the dialer goroutine clears any long backoff timer immediately.
			p := rpc.StatePeer{}
			for _, sp := range b.st.Peers {
				if sp.ID == peerID {
					p = sp
					break
				}
			}
			r := b.run
			if p.Address != "" {
				d.cancel()
				delete(b.dialers, peerID)
				b.mu.Unlock()
				b.logConnection("manual_check", "outgoing", "started", "unknown", 0)
				b.keepDialing(r, p)
				b.notifyLinkChanged(peerID)
				return
			}
		}
	}
	b.mu.Unlock()
	b.notifyLinkChanged(peerID)
}

func (b *Backend) peerStatus(peerID string) rpc.PeerLinkStatus {
	snaps := b.LinkSnapshots()
	if st, ok := snaps[peerID]; ok {
		return st
	}
	return rpc.PeerLinkStatus{PeerID: peerID, State: rpc.LinkStateDisconnected}
}

// LinkSnapshots returns a non-blocking snapshot of every configured peer's
// connection state, cached/passive path classification, RTT, and last check time.
func (b *Backend) LinkSnapshots() map[string]rpc.PeerLinkStatus {
	now := time.Now()
	b.mu.Lock()
	r := b.run
	peers := append([]rpc.StatePeer(nil), b.st.Peers...)
	live := make(map[string]*session, len(b.sessions))
	for id, s := range b.sessions {
		if s != nil && !s.isDone() {
			live[id] = s
		}
	}
	b.mu.Unlock()

	var passiveSnapshot func(net.Conn, bool) string
	if len(live) > 0 {
		if tr, ok := b.cfg.Transport.(interface {
			PathSnapshot() func(net.Conn, bool) string
		}); ok {
			passiveSnapshot = safePathSnapshot(tr)
		}
	}

	out := make(map[string]rpc.PeerLinkStatus, len(peers))
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, p := range peers {
		s := live[p.ID]
		if s != nil && !s.isDone() {
			path := s.link.path
			var ppath string
			if passiveSnapshot != nil {
				ppath = safePath(pathFunction(passiveSnapshot), s.conn, s.outgoing)
			} else if tr, ok := b.cfg.Transport.(interface{ Path(net.Conn, bool) string }); ok {
				ppath = safePath(tr, s.conn, s.outgoing)
			}
			if rpc.ValidLinkPath(ppath) && ppath != rpc.LinkPathUnknown {
				path = ppath
			}
			out[p.ID] = rpc.PeerLinkStatus{
				PeerID:        p.ID,
				State:         rpc.LinkStateConnected,
				Path:          path,
				LatencyMs:     s.link.latencyMs,
				LastCheckedMs: s.link.lastCheckedMs,
			}
			continue
		}
		state := rpc.LinkStateDisconnected
		if r != nil && b.dialConnectingLocked(p.ID, now) {
			state = rpc.LinkStateConnecting
		}
		out[p.ID] = rpc.PeerLinkStatus{
			PeerID:        p.ID,
			State:         state,
			LastCheckedMs: b.lastChecked[p.ID],
		}
	}
	return out
}
