package session

import (
	"context"
	"encoding/json"
	"net"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	endpointUpdateType          = "endpoint_update"
	endpointPrepare             = "prepare"
	endpointReady               = "ready"
	endpointCommit              = "commit"
	endpointAck                 = "ack"
	endpointRetry               = 15 * time.Second
	endpointRestoreInitialDelay = 250 * time.Millisecond
	endpointRestoreMaxDelay     = 5 * time.Second
	endpointRestoreTimeout      = 20 * time.Second
)

// EndpointCandidate identifies the private proposed address and its probe-only listener.
type EndpointCandidate struct {
	Listener        net.Listener
	Address         string
	BusinessAddress string // optional address of a separately restored retained listener
	Generation      int64
	Committed       bool // the restored address was previously committed
	RestorePending  bool // a retained business listener still needs restoration
	RecoveryOnly    bool // a dedicated recovery ticket must authorize the uncommitted address
}

type endpointTransport interface {
	PrepareManagedDERP(context.Context) (EndpointCandidate, error)
	RestoreEndpointCandidate(context.Context) (EndpointCandidate, net.Listener, error)
	CommitEndpointCandidate(int64) (net.Listener, error)
	PendingEndpointGeneration() (int64, bool)
	AbortEndpointCandidate(int64) error
	DialEndpointProbe(context.Context, string) (net.Conn, error)
	PairingAddress() string
}

type endpointRollbackTransport interface {
	PrepareEndpointRollback(context.Context) (EndpointCandidate, error)
}

type endpointAuthority interface {
	SignEndpointUpdate(connID, token string, msg wire.EndpointUpdate) ([]byte, error)
	VerifyEndpointUpdate(connID, token string, msg wire.EndpointUpdate) error
	CommitEndpointUpdate(connID, token string, msg wire.EndpointUpdate) error
	SignEndpointProbe(peerID string, msg wire.EndpointProbe) ([]byte, error)
	VerifyEndpointProbe(peerID string, msg wire.EndpointProbe) error
}

type endpointRun struct {
	mu        sync.Mutex
	current   *endpointTransition
	business  net.Listener
	restored  bool
	restoring bool
}

type endpointTransition struct {
	candidate EndpointCandidate
	probed    map[string]string // peer ID to the active connection that proved the candidate
	committed bool
}

// BeginEndpointTransition explicitly prepares the configured managed endpoint.
// It leaves the current listener and peer sessions active while proof is pending.
func (b *Backend) BeginEndpointTransition(ctx context.Context) error {
	transport, ok := b.cfg.Transport.(endpointTransport)
	if !ok || b.endpointAuthority() == nil {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	r := b.running()
	if r == nil {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	if err := b.waitTransport(ctx); err != nil {
		return err
	}
	if err := b.beginEndpointTransition(ctx, r, transport); err != nil {
		return err
	}
	b.wakeEndpointPeers(r)
	return nil
}

// RollbackEndpointTransition explicitly proposes the previous endpoint with a
// new generation. It follows the same proof and commit path as a migration.
func (b *Backend) RollbackEndpointTransition(ctx context.Context) error {
	transport, ok := b.cfg.Transport.(endpointTransport)
	rollback, rollbackOK := b.cfg.Transport.(endpointRollbackTransport)
	r := b.running()
	if !ok || !rollbackOK || b.endpointAuthority() == nil || r == nil {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	if err := b.waitTransport(ctx); err != nil {
		return err
	}
	if err := b.prepareEndpointRollback(ctx, r, transport, rollback); err != nil {
		return err
	}
	b.startEndpointRestore(r)
	b.wakeEndpointPeers(r)
	return nil
}

func (b *Backend) prepareEndpointRollback(ctx context.Context, r *runState, transport endpointTransport, rollback endpointRollbackTransport) error {
	r.endpoint.mu.Lock()
	defer r.endpoint.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}
	if generation, pending := transport.PendingEndpointGeneration(); pending {
		if err := transport.AbortEndpointCandidate(generation); err != nil {
			return err
		}
		if current := r.endpoint.current; current != nil && current.candidate.Generation == generation {
			_ = current.candidate.Listener.Close()
			r.endpoint.current = nil
		}
		r.endpoint.restored = false
		return nil
	}
	if err := b.restoreEndpointLocked(ctx, r, transport); err != nil {
		return err
	}
	previous := r.endpoint.current
	if previous == nil || !previous.committed {
		return rpc.NewError(rpc.CodeConflict)
	}
	candidate, err := rollback.PrepareEndpointRollback(ctx)
	if err != nil {
		return err
	}
	return b.installEndpointLocked(r, candidate, nil)
}

func (b *Backend) beginEndpointTransition(ctx context.Context, r *runState, transport endpointTransport) error {
	r.endpoint.mu.Lock()
	defer r.endpoint.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	if err := b.restoreEndpointLocked(ctx, r, transport); err != nil {
		return err
	}
	current := r.endpoint.current
	if current != nil {
		if current.committed && current.candidate.Address != b.cfg.Transport.Addr() || !current.committed && !current.candidate.RecoveryOnly {
			return nil
		}
	}
	candidate, err := transport.PrepareManagedDERP(ctx)
	if err != nil {
		return err
	}
	return b.installEndpointLocked(r, candidate, nil)
}

func (b *Backend) endpointAuthority() endpointAuthority {
	auth, _ := b.authority().(endpointAuthority)
	return auth
}

func (b *Backend) startEndpointRestore(r *runState) {
	transport, ok := b.cfg.Transport.(endpointTransport)
	if !ok || b.endpointAuthority() == nil {
		return
	}
	r.endpoint.mu.Lock()
	if r.endpoint.restored || r.endpoint.restoring {
		r.endpoint.mu.Unlock()
		return
	}
	r.endpoint.restoring = true
	if !b.spawn(r, func() { b.restoreEndpointTransition(r, transport) }) {
		r.endpoint.restoring = false
	}
	r.endpoint.mu.Unlock()
}

func (b *Backend) restoreEndpointTransition(r *runState, transport endpointTransport) {
	delay := endpointRestoreInitialDelay
	for {
		r.endpoint.mu.Lock()
		before := r.endpoint.current
		ctx, cancel := context.WithTimeout(r.ctx, endpointRestoreTimeout)
		_ = b.restoreEndpointLocked(ctx, r, transport)
		cancel()
		done := r.endpoint.restored || r.ctx.Err() != nil
		wake := r.endpoint.current != nil && (done || r.endpoint.current != before)
		if done {
			r.endpoint.restoring = false
		}
		r.endpoint.mu.Unlock()
		if wake {
			b.wakeEndpointPeers(r)
		}
		if done {
			return
		}
		timer := time.NewTimer(delay)
		select {
		case <-r.ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
		delay = min(delay*2, endpointRestoreMaxDelay)
	}
}

func (b *Backend) restoreEndpointLocked(ctx context.Context, r *runState, transport endpointTransport) error {
	if r.endpoint.restored {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	candidate, listener, err := transport.RestoreEndpointCandidate(ctx)
	if err != nil {
		return err
	}
	if listener != nil || candidate.Generation != 0 {
		if err := b.installEndpointLocked(r, candidate, listener); err != nil {
			return err
		}
	}
	r.endpoint.restored = !candidate.RestorePending
	return nil
}

func (b *Backend) installEndpointLocked(r *runState, candidate EndpointCandidate, listener net.Listener) error {
	if candidate.Address == "" || candidate.Generation <= 0 || candidate.Listener == nil {
		if candidate.Listener != nil {
			_ = candidate.Listener.Close()
		}
		if listener != nil {
			_ = listener.Close()
		}
		return rpc.NewError(rpc.CodeUnavailable)
	}
	previous := r.endpoint.current
	reuseProbe := previous != nil && previous.candidate.Listener == candidate.Listener
	if !reuseProbe && !b.serveEndpointListener(r, candidate.Listener, func() { b.acceptEndpointProbes(r, candidate.Listener) }) {
		if listener != nil {
			_ = listener.Close()
		}
		return rpc.NewError(rpc.CodeUnavailable)
	}
	if !b.installEndpointBusinessLocked(r, listener, candidate.businessAddress()) {
		_ = candidate.Listener.Close()
		return rpc.NewError(rpc.CodeUnavailable)
	}
	if reuseProbe && previous.matches(candidate.Generation, candidate.Address) {
		previous.candidate = candidate
		previous.committed = candidate.Committed
		return nil
	}
	r.endpoint.current = &endpointTransition{
		candidate: candidate, probed: make(map[string]string), committed: candidate.Committed,
	}
	if previous != nil && !reuseProbe {
		_ = previous.candidate.Listener.Close()
	}
	return nil
}

func (b *Backend) installEndpointBusinessLocked(r *runState, listener net.Listener, address string) bool {
	if listener == nil || r.endpoint.business == listener {
		return true
	}
	if !b.serveEndpointListener(r, listener, func() { b.acceptLoop(r, listener, address) }) {
		return false
	}
	if r.endpoint.business != nil {
		_ = r.endpoint.business.Close()
	}
	r.endpoint.business = listener
	return true
}

func (c EndpointCandidate) businessAddress() string {
	if c.BusinessAddress != "" {
		return c.BusinessAddress
	}
	return c.Address
}

func (b *Backend) serveEndpointListener(r *runState, listener net.Listener, accept func()) bool {
	if b.spawn(r, func() {
		stop := context.AfterFunc(r.ctx, func() { _ = listener.Close() })
		defer stop()
		defer func() { _ = listener.Close() }()
		accept()
	}) {
		return true
	}
	_ = listener.Close()
	return false
}

func (b *Backend) wakeEndpointPeers(r *runState) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.sessions {
		if s.r != r || s.endpoint == nil {
			continue
		}
		select {
		case s.endpoint.wake <- struct{}{}:
		default:
		}
	}
}

type endpointPeer struct {
	ctx          context.Context
	cancel       context.CancelFunc
	inbox        chan wire.EndpointUpdate
	wake         chan struct{}
	offered      int64
	acknowledged int64
	verified     wire.EndpointUpdate
}

func newEndpointPeer(ctx context.Context) *endpointPeer {
	ctx, cancel := context.WithCancel(ctx)
	return &endpointPeer{
		ctx: ctx, cancel: cancel, inbox: make(chan wire.EndpointUpdate, 8), wake: make(chan struct{}, 1),
	}
}

func (s *session) queueEndpointUpdate(raw []byte) {
	if s.endpoint == nil || len(raw) > rpc.MaxPeerAddress+512 {
		return
	}
	var msg wire.EndpointUpdate
	if json.Unmarshal(raw, &msg) != nil || msg.Generation <= 0 || msg.Address == "" || len(msg.Address) > rpc.MaxPeerAddress {
		return
	}
	select {
	case s.endpoint.inbox <- msg:
	default:
	}
}

func (s *session) endpointLoop() {
	p := s.endpoint
	if p == nil {
		return
	}
	timer := time.NewTimer(endpointRetry)
	timer.Stop()
	defer timer.Stop()
	var retry <-chan time.Time
	offer := func() {
		if s.offerEndpoint() {
			timer.Reset(endpointRetry)
			retry = timer.C
		}
	}
	offer() // A replacement session repeats the signed proof and any durable commit.
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-p.wake:
			offer()
		case <-retry:
			retry = nil
			offer()
		case msg := <-p.inbox:
			s.processEndpointUpdate(msg)
			if p.acknowledged != 0 && p.acknowledged == p.offered {
				timer.Stop()
				retry = nil
			}
		}
	}
}

func (s *session) offerEndpoint() bool {
	s.r.endpoint.mu.Lock()
	transition := s.r.endpoint.current
	var candidate EndpointCandidate
	if transition != nil && (!transition.candidate.RecoveryOnly || transition.committed) {
		candidate = transition.candidate
	}
	s.r.endpoint.mu.Unlock()
	if candidate.Generation == 0 || candidate.Generation <= s.endpoint.acknowledged {
		return false
	}
	msg := wire.EndpointUpdate{T: endpointUpdateType, Phase: endpointPrepare, Generation: candidate.Generation, Address: candidate.Address}
	if s.sendEndpointUpdate(msg) {
		s.endpoint.offered = candidate.Generation
	}
	return true
}

func (s *session) processEndpointUpdate(msg wire.EndpointUpdate) {
	auth := s.b.endpointAuthority()
	if auth == nil || s.endpoint.ctx.Err() != nil || auth.VerifyEndpointUpdate(s.connID, s.token, msg) != nil {
		return
	}
	p := s.endpoint
	switch msg.Phase {
	case endpointPrepare:
		if msg.Generation < p.verified.Generation || msg.Generation == p.verified.Generation && msg.Address != p.verified.Address {
			return
		}
		if msg.Generation != p.verified.Generation {
			if !s.proveEndpoint(msg) {
				return
			}
			p.verified = msg
		}
		msg.Phase = endpointReady
	case endpointReady:
		if msg.Generation != p.offered || !s.promoteEndpoint(msg) {
			return
		}
		msg.Phase = endpointCommit
	case endpointCommit:
		if msg.Generation != p.verified.Generation || msg.Address != p.verified.Address || auth.CommitEndpointUpdate(s.connID, s.token, msg) != nil {
			return
		}
		msg.Phase = endpointAck
	case endpointAck:
		if msg.Generation == p.offered && s.hasCommittedEndpoint(msg) {
			p.acknowledged = msg.Generation
		}
		return
	default:
		return
	}
	s.sendEndpointUpdate(msg)
}

func (s *session) promoteEndpoint(msg wire.EndpointUpdate) bool {
	transport, ok := s.b.cfg.Transport.(endpointTransport)
	if !ok {
		return false
	}
	r := s.r
	r.endpoint.mu.Lock()
	defer r.endpoint.mu.Unlock()
	transition := r.endpoint.current
	if !transition.matches(msg.Generation, msg.Address) || transition.candidate.RecoveryOnly && !transition.committed ||
		transition.probed[s.peerID] != s.connID || s.endpoint.ctx.Err() != nil {
		return false
	}
	return s.b.commitEndpointLocked(r, transport, transition)
}

func (b *Backend) commitEndpointLocked(r *runState, transport endpointTransport, transition *endpointTransition) bool {
	if r.ctx.Err() != nil {
		return false
	}
	if transition.committed {
		return true
	}
	listener, err := transport.CommitEndpointCandidate(transition.candidate.Generation)
	if err != nil {
		return false
	}
	if !b.installEndpointBusinessLocked(r, listener, transition.candidate.Address) {
		return false
	}
	transition.committed = true
	return true
}

func (e *endpointTransition) matches(generation int64, address string) bool {
	return e != nil && e.candidate.Generation == generation && e.candidate.Address == address
}

func (s *session) hasCommittedEndpoint(msg wire.EndpointUpdate) bool {
	s.r.endpoint.mu.Lock()
	defer s.r.endpoint.mu.Unlock()
	transition := s.r.endpoint.current
	return transition.matches(msg.Generation, msg.Address) && transition.committed
}

func (s *session) sendEndpointUpdate(msg wire.EndpointUpdate) bool {
	auth := s.b.endpointAuthority()
	if auth == nil || s.endpoint.ctx.Err() != nil {
		return false
	}
	msg.Signature = nil
	sig, err := auth.SignEndpointUpdate(s.connID, s.token, msg)
	if err != nil {
		return false
	}
	msg.Signature = sig
	ctx, cancel := context.WithTimeout(s.endpoint.ctx, eventTimeout)
	defer cancel()
	if !s.acquireWrite(ctx) {
		return false
	}
	defer s.releaseWrite()
	if ctx.Err() != nil {
		return false
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(eventTimeout))
	err = s.w.WriteJSON(msg)
	_ = s.conn.SetWriteDeadline(time.Time{})
	if err != nil {
		s.closeWith(reason(err))
		return false
	}
	s.markTx()
	return true
}
