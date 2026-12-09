package session

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// SetLANDirectHandler installs the non-blocking receiver before the session
// starts negotiating capabilities. Callbacks run on the session reader.
func (b *Backend) SetLANDirectHandler(handler func(peerID, sessionID string, frame wire.LANControl)) {
	b.mu.Lock()
	b.lanHandler = handler
	b.mu.Unlock()
}

func (b *Backend) lanSessionLocked(peerID string) *session {
	s := b.sessions[peerID]
	if s == nil || s.isDone() || b.run != s.r || b.st.Runtime != "active" {
		return nil
	}
	for _, peer := range b.st.Peers {
		if peer.ID == peerID && uint64(peer.TrustRevision) == s.trustRev {
			return s
		}
	}
	return nil
}

// LANDirectSession returns the opaque connection ID of the current approved
// session, and reports whether both ends negotiated LAN Direct on that session.
func (b *Backend) LANDirectSession(peerID string) (sessionID string, supported bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s := b.lanSessionLocked(peerID); s != nil {
		return s.connID, s.lanDirectCap && b.lanHandler != nil
	}
	return "", false
}

// LANDirectSessionDone closes on loss of the specific authenticated session.
// The successor does not inherit the transfer authorization.
func (b *Backend) LANDirectSessionDone(peerID, sessionID string) <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.lanSessionLocked(peerID)
	if s != nil && s.connID == sessionID && s.lanDirectCap && b.lanHandler != nil {
		return s.done
	}
	done := make(chan struct{})
	close(done)
	return done
}

// SendLANDirectControl writes one control frame on the exact session selected
// by the Engine. It never retries on a different session.
func (b *Backend) SendLANDirectControl(ctx context.Context, peerID, sessionID string, frame wire.LANControl) error {
	frame.V = wire.Version
	if !frame.Valid() {
		return rpc.NewError(rpc.CodeInvalidArgument)
	}
	b.mu.Lock()
	s := b.lanSessionLocked(peerID)
	configured := b.lanHandler != nil
	b.mu.Unlock()
	if s == nil || s.connID != sessionID {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	if !s.lanDirectCap || !configured {
		return rpc.NewError(rpc.CodeUnsupported)
	}
	writeCtx, cancel := context.WithTimeout(ctx, eventTimeout)
	defer cancel()
	if !s.acquireWrite(writeCtx) {
		return lanControlWriteError(writeCtx)
	}
	defer s.releaseWrite()
	b.mu.Lock()
	current := b.lanSessionLocked(peerID) == s && b.lanHandler != nil
	b.mu.Unlock()
	if !current || writeCtx.Err() != nil {
		return lanControlWriteError(writeCtx)
	}
	deadline, _ := writeCtx.Deadline()
	_ = s.conn.SetWriteDeadline(deadline)
	err := s.w.WriteJSON(frame)
	_ = s.conn.SetWriteDeadline(time.Time{})
	if err != nil {
		s.closeWith(reason(err))
		return lanControlWriteError(writeCtx)
	}
	s.markTx()
	return nil
}

func lanControlWriteError(ctx context.Context) error {
	switch err := ctx.Err(); {
	case errors.Is(err, context.Canceled):
		return rpc.NewError(rpc.CodeCancelled)
	case errors.Is(err, context.DeadlineExceeded):
		return rpc.NewError(rpc.CodeTimeout)
	default:
		return rpc.NewError(rpc.CodeUnavailable)
	}
}

func (s *session) handleLANDirectControl(raw []byte) {
	if !s.lanDirectCap || len(raw) > wire.MaxLANControl || s.isDone() {
		return
	}
	var frame wire.LANControl
	if json.Unmarshal(raw, &frame) != nil || !frame.Valid() {
		return
	}
	b := s.b
	b.mu.Lock()
	current := b.lanSessionLocked(s.peerID) == s
	handle := b.lanHandler
	b.mu.Unlock()
	if current && handle != nil {
		handle(s.peerID, s.connID, frame)
	}
}
