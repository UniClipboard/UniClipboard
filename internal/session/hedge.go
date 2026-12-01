package session

import (
	"encoding/json"
	"time"

	"github.com/uniclipboard/unic/internal/wire"
)

func (b *Backend) SetHedgeHandler(fn func(peer, conn string, msg wire.HedgeControl)) {
	b.mu.Lock()
	b.hedgeHandler = fn
	b.mu.Unlock()
}

func (b *Backend) hedgeSession(peer, conn string) *session {
	b.mu.Lock()
	s := b.sessions[peer]
	b.mu.Unlock()
	if s == nil || s.connID != conn || !s.hedgeCap || s.isDone() {
		return nil
	}
	return s
}

func (b *Backend) HedgeAvailable(peer, conn string) bool {
	return b.hedgeSession(peer, conn) != nil
}

func (b *Backend) SendHedgeControl(peer, conn string, msg wire.HedgeControl) bool {
	s := b.hedgeSession(peer, conn)
	return s != nil && s.enqueueHedge(msg)
}

func (s *session) enqueueHedge(msg wire.HedgeControl) bool {
	msg.T = wire.HedgeControlType
	if !msg.Valid() || s.isDone() {
		return false
	}
	select {
	case s.ackQueue <- msg:
		return true
	case <-s.done:
	default:
	}
	return false
}

func (s *session) handleHedge(raw []byte) {
	if !s.hedgeCap || s.isDone() || len(raw) > 512 {
		return
	}
	var msg wire.HedgeControl
	if json.Unmarshal(raw, &msg) != nil || !msg.Valid() {
		return
	}
	if msg.State == "query" {
		now := time.Now()
		if now.Sub(s.lastHedgeQuery) < 100*time.Millisecond {
			return
		}
		s.lastHedgeQuery = now
	}
	s.b.mu.Lock()
	handle := s.b.hedgeHandler
	s.b.mu.Unlock()
	if handle != nil {
		handle(s.peerID, s.connID, msg)
	}
}
