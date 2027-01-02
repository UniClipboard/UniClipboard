package lan

import (
	"context"
	"errors"
	"io"
	"net"
	"time"

	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type approvedSession interface {
	Socket() (*landirect.PeerConn, bool)
	Binding() (string, uint64)
	Current() bool
	ProbeGrant(context.Context) (bool, time.Duration)
}

func startApproved(ctx context.Context, session approvedSession, receiver clipReceiver) (*duplex, error) {
	raw, incoming := session.Socket()
	id, rev := session.Binding()
	if rev == 0 || !session.Current() {
		return nil, landirect.ErrUnreachable
	}
	lifetime, cancel := context.WithDeadline(ctx, raw.Expires)
	d := &duplex{
		ctx: lifetime, cancel: cancel, proof: raw, receiver: receiver, peer: identity.DeviceID(raw.Key),
		binding: Binding{ID: id, Revision: rev}, current: session.Current,
	}
	if err := d.bind(raw, incoming); err != nil {
		cancel()
		return nil, err
	}
	go func() {
		defer d.running.Done()
		defer cancel()
		d.serve()
	}()
	discovery.Remember(raw, id, rev)
	return d, nil
}

func (d *duplex) stopApproved() {
	d.mu.Lock()
	d.retired = true
	d.cancel()
	d.mu.Unlock()
	d.running.Wait()
}

// Approved carries ordinary clipboard streams on a single proven socket.
type Approved struct {
	*duplex
	sessions   *Sessions
	probeGrant func(context.Context) (bool, time.Duration)
	preferred  bool
	transcript [32]byte
}

func (a *Approved) Peer() string          { return a.peer }
func (a *Approved) Binding() Binding      { return a.binding }
func (a *Approved) Done() <-chan struct{} { return a.ctx.Done() }
func (a *Approved) Cancel()               { a.cancel() }
func (a *Approved) Stop()                 { a.stopApproved() }
func (a *Approved) StopFiles() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopFileClips()
}

func (a *Approved) Authorized() bool {
	return a.ctx.Err() == nil && !a.mux.IsClosed() && a.current()
}

// ProbeResult describes the decision at the end of the readiness race.
// PeerFaster says nothing about the eventual outcome of the LAN probe.
type ProbeResult string

const (
	ProbeConnected      ProbeResult = "connected"
	ProbePeerFaster     ProbeResult = "peer_faster"
	ProbeTimeout        ProbeResult = "probe_timeout"
	ProbeConnectionLost ProbeResult = "connection_lost"
	ProbeCancelled      ProbeResult = "cancelled"
)

// ProbeTiming separates stream readiness from the local grant recheck.
type ProbeTiming struct {
	Network, DBWait, Authorization time.Duration
}

// Reachable checks the authenticated socket before any offer. Half-close
// an empty stream: the peer releases it on EOF and returns a FIN. No
// clipboard metadata, new wire message or background heartbeat is needed.
func (a *Approved) Reachable(ctx context.Context, until time.Time, peerReady <-chan struct{}, timing *ProbeTiming) ProbeResult {
	budget := 500 * time.Millisecond
	if !until.IsZero() {
		budget = min(budget, time.Until(until))
	}
	if budget <= 0 {
		return ProbeTimeout
	}
	if ctx.Err() != nil {
		return probeFailure(ctx.Err())
	}
	a.mu.Lock()
	if a.retired || a.ctx.Err() != nil {
		a.mu.Unlock()
		return ProbeConnectionLost
	}
	a.running.Add(1)
	a.mu.Unlock()
	probe, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	deadline, _ := probe.Deadline()
	// OpenStream and CloseWrite may themselves block on a stalled TCP writer.
	start := time.Now()
	done := make(chan ProbeResult, 1)
	go func() {
		defer a.running.Done()
		done <- a.roundTrip(probe)
	}()
	var result ProbeResult
	var peerAnswered bool
	select {
	case result = <-done:
	case <-peerReady:
		// Prefer LAN on a tie. A faster peer is not evidence of LAN failure.
		peerAnswered = true
		select {
		case result = <-done:
		default:
			timing.Network = time.Since(start)
			return ProbePeerFaster
		}
	case <-probe.Done():
	}
	timing.Network = time.Since(start)
	if result == ProbeConnected && probe.Err() == nil {
		startAuth := time.Now()
		ok, wait := a.probeGrant(probe)
		timing.DBWait = wait
		timing.Authorization = time.Since(startAuth) - wait
		if err := probe.Err(); err != nil {
			return probeFailure(err)
		}
		if !time.Now().Before(deadline) {
			return ProbeTimeout
		}
		if !ok || a.ctx.Err() != nil || a.mux.IsClosed() {
			return ProbeConnectionLost
		}
		return ProbeConnected
	}
	if err := probe.Err(); err != nil {
		result = probeFailure(err)
	}
	// The competing peer winning or the caller ending the wait does not
	// retire the primary. Keep the existing retirement boundary.
	if !peerAnswered && ctx.Err() == nil {
		a.retirePrimary()
	}
	return result
}

func probeFailure(err error) ProbeResult {
	if errors.Is(err, context.Canceled) {
		return ProbeCancelled
	}
	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() {
		return ProbeTimeout
	}
	return ProbeConnectionLost
}

func (a *Approved) roundTrip(ctx context.Context) ProbeResult {
	stream, err := a.mux.OpenStream()
	if err != nil {
		return probeFailure(err)
	}
	defer func() { _ = stream.Close() }()
	if ctx.Err() != nil {
		return probeFailure(ctx.Err())
	}
	if err := stream.CloseWrite(); err != nil {
		return probeFailure(err)
	}
	deadline, _ := ctx.Deadline()
	_ = stream.SetReadDeadline(deadline)
	var b [1]byte
	_, err = stream.Read(b[:])
	if errors.Is(err, io.EOF) {
		return ProbeConnected
	}
	return probeFailure(err)
}

func (a *Approved) SendClip(ctx context.Context, msg rpc.Send, src plugin.SendSource, authorized func() bool, ready func()) (rpc.SendResult, error) {
	result, err := a.send(ctx, msg, src, ready)
	if err == nil || errors.Is(err, ErrImageUnsupported) || ctx.Err() != nil || !authorized() || a.sessions == nil {
		return result, err
	}
	if result.ReceiptStage != rpc.ReceiptLocalWritten && a.Authorized() {
		return result, err
	}
	query, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	next := a.replacement(query)
	if next == nil {
		return result, err
	}
	confirmed := next.confirmClip(query, msg.Clip)
	// A simultaneous dial can retire the first replacement between selection
	// and stream admission. Follow the winner once, within the original deadline.
	if !confirmed && query.Err() == nil && (next.mux.IsClosed() || next.ctx.Err() != nil || a.sessions.current(a.peer) != next) {
		if winner := next.replacement(query); winner != nil && winner != a {
			confirmed = winner.confirmClip(query, msg.Clip)
		}
	}
	if confirmed {
		result.ReceiptStage = rpc.ReceiptRemoteReceived
		return result, nil
	}
	return result, err
}

func (a *Approved) retirePrimary() {
	s := a.sessions
	// Fence this generation only. Existing transfers may still finish.
	s.mu.Lock()
	if s.active[a.peer] == a {
		delete(s.active, a.peer)
		s.retire(a)
	}
	s.mu.Unlock()
}

// Only a distinct, freshly authenticated session under the same grant can
// recover a receipt. The original payload is never passed to the new stream.
func (a *Approved) replacement(ctx context.Context) *Approved {
	a.retirePrimary()
	s := a.sessions
	for ctx.Err() == nil {
		s.mu.Lock()
		next := s.active[a.peer]
		if next != nil && next != a {
			s.mu.Unlock()
			if next.Binding() != a.Binding() || !next.Authorized() {
				return nil
			}
			return next
		}
		if s.changed == nil {
			s.changed = make(chan struct{})
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
		}
	}
	return nil
}

func (a *Approved) confirmClip(ctx context.Context, clip rpc.Clip) bool {
	c := a.open(ctx)
	if c == nil {
		return false
	}
	defer a.running.Done()
	defer c.release()
	return c.confirm(ctx, clip.WireID, &clip.Hash)
}
