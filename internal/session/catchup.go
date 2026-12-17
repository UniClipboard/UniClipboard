package session

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/uniclipboard/unic/internal/clipstream"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

type catchupSession struct {
	callbacks  plugin.PeerCatchupCallbacks
	negotiated bool
	frames     chan wire.ClipboardCatchup
	seen       map[string]struct{} // session reader only
}

func (b *Backend) SetPeerCatchupCallbacks(callbacks plugin.PeerCatchupCallbacks) {
	b.mu.Lock()
	b.peerCatchup = callbacks
	b.mu.Unlock()
}

func catchupAvailable(cb plugin.PeerCatchupCallbacks) bool {
	return cb.CanQuery != nil && cb.Offer != nil && cb.Request != nil && cb.Resend != nil
}

func newCatchupSession(cb plugin.PeerCatchupCallbacks, negotiated bool) *catchupSession {
	if !catchupAvailable(cb) {
		return nil
	}
	c := &catchupSession{callbacks: cb, negotiated: negotiated}
	if negotiated {
		c.frames = make(chan wire.ClipboardCatchup, 3)
		c.seen = make(map[string]struct{}, 3)
	}
	return c
}

func (s *session) startCatchup() func() {
	if s.catchup == nil {
		return func() {}
	}
	ctx, cancel := context.WithTimeout(s.r.ctx, clipstream.EventTimeout)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		s.runCatchup(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

func (s *session) handleCatchup(raw []byte) {
	c := s.catchup
	if c == nil || !c.negotiated || len(raw) > wire.MaxClipboardCatchupControl {
		return
	}
	var frame wire.ClipboardCatchup
	if json.Unmarshal(raw, &frame) != nil || !frame.Valid() {
		return
	}
	if _, seen := c.seen[frame.T]; seen {
		return
	}
	c.seen[frame.T] = struct{}{}
	c.frames <- frame // the channel has one slot for each distinct frame type
}

func (s *session) runCatchup(ctx context.Context) {
	c := s.catchup
	start := time.Now()
	waiting := c.callbacks.CanQuery(s.peerID, s.connID, s.token)
	report := func(result string) {
		if waiting && c.callbacks.Report != nil {
			c.callbacks.Report(s.peerID, result, time.Since(start))
		}
		waiting = false
	}
	if !c.negotiated {
		report("unsupported")
		return
	}
	if waiting {
		if result := s.writeCatchup(ctx, wire.ClipboardCatchup{T: wire.ClipboardCatchupQuery}); result != "" {
			report(result)
		}
	}
	var offered plugin.PeerCatchupCandidate
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case frame := <-c.frames:
			candidate := plugin.PeerCatchupCandidate{ID: frame.ID, Sequence: frame.Sequence}
			switch frame.T {
			case wire.ClipboardCatchupQuery:
				offered = s.offerCatchup(ctx)
			case wire.ClipboardCatchupOffer:
				if waiting {
					report(s.requestCatchup(ctx, candidate))
				}
			case wire.ClipboardCatchupRequest:
				if candidate == offered && s.catchupAuthorized() && ctx.Err() == nil {
					c.callbacks.Resend(ctx, s.peerID, s.connID, s.token, candidate)
				}
			}
		}
	}
	report(catchupEndResult(ctx))
}

func (s *session) offerCatchup(ctx context.Context) plugin.PeerCatchupCandidate {
	if !s.catchupAuthorized() || ctx.Err() != nil {
		return plugin.PeerCatchupCandidate{}
	}
	candidate, result := s.catchup.callbacks.Offer(ctx, s.peerID, s.connID, s.token)
	frame := wire.ClipboardCatchup{T: wire.ClipboardCatchupOffer, ID: candidate.ID, Sequence: candidate.Sequence}
	if result != "" || !frame.Valid() {
		candidate = plugin.PeerCatchupCandidate{}
		frame = wire.ClipboardCatchup{T: wire.ClipboardCatchupOffer}
	}
	if s.writeCatchup(ctx, frame) != "" {
		return plugin.PeerCatchupCandidate{}
	}
	return candidate
}

func (s *session) requestCatchup(ctx context.Context, candidate plugin.PeerCatchupCandidate) string {
	if !s.catchupAuthorized() || ctx.Err() != nil {
		return catchupEndResult(ctx)
	}
	if candidate.ID == "" {
		return "no_candidate"
	}
	result := s.catchup.callbacks.Request(ctx, s.peerID, s.connID, s.token, candidate)
	if result != "requested" {
		return result
	}
	frame := wire.ClipboardCatchup{T: wire.ClipboardCatchupRequest, ID: candidate.ID, Sequence: candidate.Sequence}
	if result := s.writeCatchup(ctx, frame); result != "" {
		return result
	}
	return "requested"
}

func (s *session) catchupAuthorized() bool {
	s.b.mu.Lock()
	defer s.b.mu.Unlock()
	return s.b.authorizedSessionLocked(s.peerID) == s
}

func (s *session) writeCatchup(ctx context.Context, frame wire.ClipboardCatchup) string {
	if !s.acquireWrite(ctx) {
		return catchupEndResult(ctx)
	}
	defer s.releaseWrite()
	if !s.catchupAuthorized() || ctx.Err() != nil {
		return catchupEndResult(ctx)
	}
	deadline, _ := ctx.Deadline()
	_ = s.conn.SetWriteDeadline(deadline)
	err := s.w.WriteJSON(frame)
	_ = s.conn.SetWriteDeadline(time.Time{})
	if err != nil {
		s.closeWith(reason(err))
		return "write_failed"
	}
	s.markTx()
	return ""
}

func catchupEndResult(ctx context.Context) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timeout"
	}
	return "session_ended"
}
